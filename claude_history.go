package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Claude plan readings share the ChatGPT observation tables under this profile ID, so ranges,
// lifetime averages and sessions behave the same way.
const claudeHistoryProfile = "claude"

const claudeSampleInterval = 5 * time.Minute

// Readings further apart than this are not drawn as continuous.
const claudeHistoryGap = 3*claudeSampleInterval + time.Minute

var claudeHistoryWindows = []struct {
	id, label string
	minutes   int64
}{{"five_hour", "5-hour window", 300}, {"seven_day", "Weekly window", 10080}}

func claudeHistoryScope(userID, email string) []any {
	sum := sha256.Sum256([]byte(strings.ToLower(email)))
	return []any{userID, claudeHistoryProfile, claudeHistoryProfile, hex.EncodeToString(sum[:])}
}

// Reset times from the two sources differ by fractions of a second.
func claudeResetMinute(at int64) int64 { return (at + 30) / 60 * 60 }

// recordClaudeUsage stores one plan reading for the signed-in Claude account.
func (s *usageService) recordClaudeUsage(ctx context.Context, userID, email string, usage claudeUsage) error {
	if s == nil || s.historyErr != nil || email == "" {
		return errUsageHistoryUnavailable
	}
	tx, err := s.accounts.db.BeginTx(ctx, nil)
	if err != nil {
		return errUsageHistoryUnavailable
	}
	defer tx.Rollback()
	readings := map[string]*claudeWindow{"five_hour": usage.FiveHour, "seven_day": usage.SevenDay}
	for _, window := range claudeHistoryWindows {
		reading := readings[window.id]
		if reading == nil || (reading.ResetsAt > 0 && reading.ResetsAt <= usage.CheckedAt) {
			continue
		}
		key := append(claudeHistoryScope(userID, email), window.id)
		p := lifetimeSample{at: usage.CheckedAt, minutes: window.minutes,
			balance: math.Max(0, math.Min(100, 100-reading.UsedPercent))}
		if reading.ResetsAt > 0 {
			p.reset = claudeResetMinute(reading.ResetsAt)
		}
		if err = insertUsageObservation(ctx, tx, key, window.label, p); err != nil {
			return errUsageHistoryUnavailable
		}
	}
	if tx.Commit() != nil {
		return errUsageHistoryUnavailable
	}
	return nil
}

// claudeHistory returns one window's history. Without a windowID that is the weekly window,
// with the five-hour window beside it so that clients can chart both.
func (s *usageService) claudeHistory(userID, email, rangeID, windowID string) (usageHistory, error) {
	h, err := s.claudeWindowHistory(userID, email, rangeID, windowID, 0)
	if err != nil || windowID != "" || h.WindowID != "seven_day" {
		return h, err
	}
	for _, window := range h.Windows {
		if window.ID != "five_hour" {
			continue
		}
		session, err := s.claudeWindowHistory(userID, email, rangeID, window.ID, h.PeriodStart)
		if err != nil {
			return h, err
		}
		h.FiveHour = &session
	}
	return h, nil
}

func (s *usageService) claudeWindowHistory(userID, email, rangeID, windowID string,
	periodStart int64) (usageHistory, error) {
	h := usageHistory{Provider: "claude", Scope: "Claude", Points: []usageHistoryPoint{},
		Stale: true, GapSeconds: int64(claudeHistoryGap / time.Second)}
	if _, err := historyRangeStart(rangeID, s.now(), 0); err != nil {
		return h, err
	}
	if s.historyErr != nil {
		return h, errUsageHistoryUnavailable
	}
	if email == "" {
		return h, nil
	}
	args := claudeHistoryScope(userID, email)
	args, start, err := s.readObservations(&h, args, rangeID, windowID, periodStart)
	if err != nil || h.WindowID == "" {
		return h, err
	}
	h.Stale = s.now().Unix()-h.ObservedAt > h.GapSeconds ||
		(h.ResetAt > 0 && h.ResetAt <= s.now().Unix())
	return h, s.historySessions(&h, args, start)
}

// parseClaudeUsage reads the report that "claude -p /usage" prints. That command is answered
// by Claude Code itself: it makes no model request and uses no plan allowance.
func parseClaudeUsage(output []byte, now time.Time) (claudeUsage, error) {
	usage := claudeUsage{CheckedAt: now.Unix()}
	for _, line := range strings.Split(string(output), "\n") {
		var event struct {
			Report *struct {
				RateLimits struct {
					Limits []struct {
						Kind     string   `json:"kind"`
						Percent  *float64 `json:"percent"`
						ResetsAt *string  `json:"resets_at"`
					} `json:"limits"`
				} `json:"rate_limits"`
			} `json:"usage_report"`
		}
		if json.Unmarshal([]byte(line), &event) != nil || event.Report == nil {
			continue
		}
		for _, limit := range event.Report.RateLimits.Limits {
			if limit.Percent == nil || *limit.Percent < 0 {
				continue
			}
			window := &claudeWindow{UsedPercent: math.Min(*limit.Percent, 100)}
			// A window that has not started has no reset time.
			if limit.ResetsAt != nil {
				at, err := time.Parse(time.RFC3339Nano, *limit.ResetsAt)
				if err != nil {
					continue
				}
				window.ResetsAt = claudeResetMinute(at.Unix())
			}
			switch limit.Kind {
			case "session":
				usage.FiveHour = window
			case "weekly_all":
				usage.SevenDay = window
			}
		}
	}
	if usage.FiveHour == nil && usage.SevenDay == nil {
		return usage, errors.New("Claude Code reported no plan limits")
	}
	return usage, nil
}

// sample asks Claude Code for one account's plan usage and records it.
func (s *claudeService) sample(ctx context.Context, user authUser) error {
	a, err := s.account(user)
	if err != nil {
		return err
	}
	a.mu.Lock()
	err = s.refreshIdentity(ctx, a, claudeSampleInterval-time.Second)
	identity, checked, signingIn := a.identity, a.checkedAt, a.attempt != nil
	a.mu.Unlock()
	if err != nil || !identity.Connected || signingIn {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	executable, err := s.executable(ctx)
	if err != nil {
		return err
	}
	// No --disable-slash-commands here: it would turn /usage into a model prompt.
	output, err := s.process(ctx, executable, a.dir, "-p", "/usage",
		"--output-format", "stream-json", "--verbose", "--tools", "", "--strict-mcp-config",
		"--setting-sources", "", "--permission-mode", "dontAsk", "--no-session-persistence").Output()
	if err != nil {
		return err
	}
	usage, err := parseClaudeUsage(output, time.Now())
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// A disconnect or new sign-in while the command ran makes this reading someone else's.
	if a.attempt != nil || a.identity != identity || a.checkedAt != checked {
		return nil
	}
	a.saveUsage(usage)
	return s.history.recordClaudeUsage(ctx, user.ID, identity.Email, usage)
}

// startSampler records plan usage in the background for accounts that signed in to Claude.
func (s *claudeService) startSampler(first, interval time.Duration) {
	if s == nil || !s.supported() {
		return
	}
	s.sampler.Add(1)
	go func() {
		defer s.sampler.Done()
		timer := time.NewTimer(first)
		defer timer.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-timer.C:
				s.sampleAll(s.ctx)
				timer.Reset(interval)
			}
		}
	}()
}

func (s *claudeService) sampleAll(ctx context.Context) {
	rows, err := s.accounts.db.QueryContext(ctx, `SELECT id FROM users ORDER BY id LIMIT 128`)
	if err != nil {
		return
	}
	var users []authUser
	for rows.Next() {
		var user authUser
		if rows.Scan(&user.ID) != nil {
			break
		}
		users = append(users, user)
	}
	rows.Close()
	for _, user := range users {
		if ctx.Err() != nil {
			return
		}
		if user.ID == "" || user.ID == "." || user.ID == ".." ||
			strings.ContainsAny(user.ID, "/\\") {
			continue
		}
		// Only accounts that have started a sign-in; this never creates or downloads anything.
		used := filepath.Join(s.accounts.dataDir, "account-data", user.ID, "claude", "used")
		if _, err := os.Stat(used); err != nil {
			continue
		}
		// A failed reading leaves a gap in the history, which is what happened.
		_ = s.sample(ctx, user)
	}
}

func (s *claudeService) historyHandler(w http.ResponseWriter, r *http.Request, user authUser) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	for key, values := range query {
		if (key != "range" && key != "window_id") || len(values) != 1 {
			err = errors.New("unexpected query")
		}
	}
	if err != nil || query.Get("range") == "" {
		writeChatError(w, http.StatusBadRequest, "Choose 24h, week, or period.")
		return
	}
	status, err := s.status(r.Context(), user)
	if err != nil {
		writeChatError(w, http.StatusServiceUnavailable, "Claude storage is unavailable.")
		return
	}
	h, err := s.history.claudeHistory(user.ID, status.Email,
		query.Get("range"), query.Get("window_id"))
	if errors.Is(err, errUsageHistoryUnavailable) {
		writeChatError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		writeChatError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeChatJSON(w, http.StatusOK, h)
}
