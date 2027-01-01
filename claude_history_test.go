package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func (h *claudeHarness) history(query string) usageHistory {
	h.t.Helper()
	response := h.call(http.MethodGet, "/api/claude/history?"+query, "")
	var history usageHistory
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &history) != nil {
		h.t.Fatalf("history: %d %s", response.Code, response.Body)
	}
	return history
}

func TestClaudeHistoryRecordsPlanReadings(t *testing.T) {
	h := newClaudeHarness(t)
	if empty := h.history("range=24h"); len(empty.Points) != 0 || empty.RemainingPercent != nil {
		t.Fatalf("history before sign-in: %+v", empty)
	}
	h.signIn()
	h.server.claude.sampleAll(context.Background())
	h.server.claude.sampler.Wait()

	weekly := h.history("range=week")
	if weekly.Provider != "claude" || weekly.WindowID != "seven_day" || len(weekly.Windows) != 2 ||
		weekly.RemainingPercent == nil || *weekly.RemainingPercent != 86 || weekly.Stale {
		t.Fatalf("weekly history: %+v", weekly)
	}
	// Without a window the five-hour history comes along; asking for one returns only it.
	for _, query := range []string{"range=24h", "range=week", "range=period"} {
		both := h.history(query)
		five := both.FiveHour
		if both.WindowID != "seven_day" || five == nil || five.WindowID != "five_hour" ||
			five.RemainingPercent == nil || *five.RemainingPercent != 70 ||
			len(five.Points) == 0 || five.FiveHour != nil || five.PeriodStart != both.PeriodStart {
			t.Fatalf("%s: both windows: %+v %+v", query, both, five)
		}
	}
	for _, query := range []string{"range=24h&window_id=seven_day", "range=24h&window_id=five_hour"} {
		if one := h.history(query); one.FiveHour != nil {
			t.Fatalf("%s: unexpected companion: %+v", query, one.FiveHour)
		}
	}
	session := h.history("range=24h&window_id=five_hour")
	if session.RemainingPercent == nil || *session.RemainingPercent != 70 || len(session.Points) == 0 {
		t.Fatalf("five-hour history: %+v", session)
	}
	if usage := h.status().Usage; usage == nil || usage.FiveHour == nil || usage.FiveHour.UsedPercent != 30 {
		t.Fatalf("status usage: %+v", usage)
	}
	for _, query := range []string{"", "range=year", "range=24h&window_id=other", "range=24h&x=1"} {
		if code := h.call(http.MethodGet, "/api/claude/history?"+query, "").Code; code != 400 {
			t.Errorf("%q: %d", query, code)
		}
	}

	// Another Daemon account never sees these readings.
	other := &claudeHarness{t: t, server: h.server}
	response := other.call(http.MethodPost, "/api/auth/register",
		`{"username":"otheruser","password":"correct horse battery"}`)
	other.cookies = response.Result().Cookies()
	if history := other.history("range=week"); len(history.Points) != 0 {
		t.Fatalf("leaked history: %+v", history)
	}

	response = h.call(http.MethodPost, "/api/claude/disconnect",
		`{"password":"correct horse battery"}`)
	if response.Code != 200 {
		t.Fatalf("disconnect: %d %s", response.Code, response.Body)
	}
	h.server.claude.sampleAll(context.Background())
	if history := h.history("range=week"); len(history.Points) != 0 {
		t.Fatalf("history while signed out: %+v", history)
	}
}

func TestParseClaudeUsage(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	usage, err := parseClaudeUsage([]byte(`{"type":"system"}
{"usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":0,"resets_at":null},`+
		`{"kind":"weekly_all","percent":14,"resets_at":"2027-01-03T21:00:00.4+00:00"},`+
		`{"kind":"weekly_other","percent":99,"resets_at":null}]}}}`), now)
	if err != nil || usage.FiveHour == nil || usage.FiveHour.ResetsAt != 0 ||
		usage.SevenDay == nil || usage.SevenDay.UsedPercent != 14 || usage.SevenDay.ResetsAt%60 != 0 {
		t.Fatalf("%+v %v", usage, err)
	}
	if _, err = parseClaudeUsage([]byte(`{"type":"result","result":"hello"}`), now); err == nil {
		t.Fatal("output without a usage report was accepted")
	}
}
