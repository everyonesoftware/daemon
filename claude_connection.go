package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var errClaudeNotConnected = errors.New("Claude is not connected")

// claudeService manages each Daemon account's own Claude Code sign-in. Claude
// Code writes and refreshes its credentials itself inside that account's folder;
// Daemon never reads them, and only relays the one-time sign-in code.
type claudeService struct {
	accounts *accountStore
	runtime  *claudeRuntime
	starts   *connectionPasswordLimiter
	slots    chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc

	// Tests replace these to run a fake executable.
	supported  func() bool
	executable func(context.Context) (string, error)
	command    func(context.Context, string, ...string) *exec.Cmd

	// Plan readings are stored with the ChatGPT usage history.
	history *usageService
	sampler sync.WaitGroup

	mu    sync.Mutex
	users map[string]*claudeAccount
}

type claudeAccount struct {
	userID  string
	mu      sync.Mutex
	dir     string
	attempt *claudeAttempt
	// Cached result of "claude auth status".
	identity  claudeIdentity
	checkedAt time.Time
	lastError string
}

type claudeIdentity struct {
	Connected bool
	Email     string
	Plan      string
}

type claudeWindow struct {
	UsedPercent float64 `json:"used_percent"`
	ResetsAt    int64   `json:"resets_at"`
}

type claudeUsage struct {
	CheckedAt int64         `json:"checked_at"`
	FiveHour  *claudeWindow `json:"five_hour"`
	SevenDay  *claudeWindow `json:"seven_day"`
}

type claudeStatus struct {
	Supported bool         `json:"supported"`
	State     string       `json:"state"`
	Connected bool         `json:"connected"`
	Active    bool         `json:"active"`
	AttemptID string       `json:"attempt_id,omitempty"`
	LoginURL  string       `json:"login_url,omitempty"`
	Email     string       `json:"email,omitempty"`
	Plan      string       `json:"plan,omitempty"`
	Error     string       `json:"error,omitempty"`
	Usage     *claudeUsage `json:"usage"`
	// Present only while a sign-in waits for Claude Code to arrive.
	Download *claudeDownload `json:"download,omitempty"`
}

func newClaudeService(accounts *accountStore) *claudeService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &claudeService{
		accounts: accounts,
		runtime:  &claudeRuntime{dir: filepath.Join(accounts.dataDir, "runtime")},
		starts:   &connectionPasswordLimiter{},
		slots:    make(chan struct{}, 2),
		ctx:      ctx, cancel: cancel,
		supported: claudeSupported,
		users:     map[string]*claudeAccount{},
	}
	s.executable = s.runtime.ensure
	s.command = claudeCommand
	return s
}

// claudeCommand never inherits API keys, Claude settings or the host's home, so
// nothing can silently replace the subscription sign-in with API billing.
func claudeCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "", args...)
	home := filepath.Join(dir, "home")
	cmd.Dir = home
	cmd.WaitDelay = 5 * time.Second
	allowed := map[string]bool{"PATH": true, "SYSTEMROOT": true, "WINDIR": true, "SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true}
	for _, entry := range os.Environ() {
		if key, _, ok := strings.Cut(entry, "="); ok && allowed[strings.ToUpper(key)] {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	config := filepath.Join(dir, "config")
	cmd.Env = append(cmd.Env,
		"HOME="+home, "USERPROFILE="+home,
		"CLAUDE_CONFIG_DIR="+config, "ANTHROPIC_CONFIG_DIR="+filepath.Join(config, "anthropic"),
		"DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1",
		"CLAUDE_CODE_DISABLE_CLAUDE_MDS=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
		"CLAUDE_CODE_DISABLE_ARTIFACT=1", "CLAUDE_CODE_SKIP_PROMPT_HISTORY=1",
		"MCP_TOOL_TIMEOUT=600000",
	)
	return cmd
}

// process builds a runnable command for one account.
func (s *claudeService) process(ctx context.Context, executable, dir string, args ...string) *exec.Cmd {
	cmd := s.command(ctx, dir, args...)
	if cmd.Path == "" {
		cmd.Path, cmd.Err = executable, nil
		cmd.Args[0] = executable
	}
	return cmd
}

func (s *claudeService) account(user authUser) (*claudeAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.users[user.ID]; a != nil {
		return a, nil
	}
	if user.ID == "" {
		return nil, errClaudeNotConnected
	}
	dir := filepath.Join(s.accounts.dataDir, "account-data", user.ID, "claude")
	for _, sub := range []string{"home", "config"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	a := &claudeAccount{dir: dir, userID: user.ID}
	s.users[user.ID] = a
	return a, nil
}

// selected reports whether this account's messages go to Claude.
func (s *claudeService) selected(user authUser) bool {
	if s == nil || user.ID == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(s.accounts.dataDir, "account-data", user.ID, "claude", "selected"))
	return err == nil
}

func (a *claudeAccount) setSelected(selected bool) error {
	path := filepath.Join(a.dir, "selected")
	if selected {
		return os.WriteFile(path, []byte("claude\n"), 0o600)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// refreshIdentity asks Claude Code who is signed in. The caller holds a.mu.
func (s *claudeService) refreshIdentity(ctx context.Context, a *claudeAccount, maxAge time.Duration) error {
	if !a.checkedAt.IsZero() && time.Since(a.checkedAt) < maxAge {
		return nil
	}
	// Nothing can be signed in before Claude Code has ever been downloaded.
	if _, err := os.Stat(filepath.Join(a.dir, "used")); errors.Is(err, os.ErrNotExist) {
		a.identity, a.checkedAt = claudeIdentity{}, time.Now()
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	executable, err := s.executable(ctx)
	if err != nil {
		return err
	}
	// Exit status 1 only means signed out, so the JSON decides.
	output, runErr := s.process(ctx, executable, a.dir, "auth", "status").Output()
	var status struct {
		LoggedIn   *bool  `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
		Email      string `json:"email"`
		Plan       string `json:"subscriptionType"`
	}
	start := strings.IndexByte(string(output), '{')
	if start < 0 || json.Unmarshal(output[start:], &status) != nil || status.LoggedIn == nil {
		if runErr != nil {
			return runErr
		}
		return errClaudeRuntime
	}
	a.identity = claudeIdentity{}
	// Only a claude.ai subscription sign-in counts; never API or cloud billing.
	if *status.LoggedIn && status.AuthMethod == "claude.ai" {
		a.identity = claudeIdentity{true, safeProfileLabel(status.Email), safeProfileLabel(status.Plan)}
	}
	a.checkedAt = time.Now()
	return nil
}

func (a *claudeAccount) usage(now time.Time) *claudeUsage {
	data, err := os.ReadFile(filepath.Join(a.dir, "usage.json"))
	if err != nil {
		return nil
	}
	var usage claudeUsage
	if json.Unmarshal(data, &usage) != nil || usage.CheckedAt <= 0 {
		return nil
	}
	// A window that has since reset is unknown, not still at its old value.
	// A window with no reset time has not started yet, so its reading still holds.
	if w := usage.FiveHour; w != nil && w.ResetsAt > 0 && w.ResetsAt <= now.Unix() {
		usage.FiveHour = nil
	}
	if w := usage.SevenDay; w != nil && w.ResetsAt > 0 && w.ResetsAt <= now.Unix() {
		usage.SevenDay = nil
	}
	return &usage
}

func (a *claudeAccount) saveUsage(usage claudeUsage) {
	data, err := json.Marshal(usage)
	if err == nil {
		_ = os.WriteFile(filepath.Join(a.dir, "usage.json"), data, 0o600)
	}
}

func (s *claudeService) status(ctx context.Context, user authUser) (claudeStatus, error) {
	view := claudeStatus{Supported: s.supported(), State: "disconnected"}
	if !view.Supported {
		return view, nil
	}
	a, err := s.account(user)
	if err != nil {
		return view, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	view.Active = s.selected(user)
	view.Error = a.lastError
	if attempt := a.attempt; attempt != nil {
		state, loginURL, problem, done := attempt.snapshot()
		if !done {
			view.State, view.AttemptID, view.LoginURL, view.Error = state, attempt.id, loginURL, problem
			if state == "preparing" {
				view.Download = s.runtime.progress.snapshot()
			}
			return view, nil
		}
		a.attempt, a.checkedAt, a.lastError, view.Error = nil, time.Time{}, problem, problem
		view.Active = s.selected(user)
	}
	if err := s.refreshIdentity(ctx, a, 30*time.Second); err != nil {
		view.State, view.Error = "unavailable", "Claude Code could not be checked. Your sign-in was kept; try again."
		return view, nil
	}
	if a.identity.Connected {
		view.State, view.Connected, view.Email, view.Plan = "connected", true, a.identity.Email, a.identity.Plan
		view.Usage = a.usage(time.Now())
	}
	return view, nil
}

// ---- sign-in ----

type claudeAttempt struct {
	id     string
	cancel context.CancelFunc

	mu       sync.Mutex
	state    string // preparing, awaiting_code, verifying
	loginURL string
	problem  string
	output   []byte
	rejected int
	stdin    io.WriteCloser
	done     bool
}

var claudeSignInURL = regexp.MustCompile(`https://[^\s"'<>\x1b]+`)

const claudeRejectedCode = "look like the full code"

func validClaudeLoginURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || len(value) > 4096 {
		return false
	}
	switch u.Host {
	case "claude.ai", "claude.com", "platform.claude.com":
		return true
	}
	return false
}

func (t *claudeAttempt) snapshot() (state, loginURL, problem string, done bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state, t.loginURL, t.problem, t.done
}

// Write collects Claude Code's sign-in output; it is never logged.
func (t *claudeAttempt) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.output) < 32<<10 {
		t.output = append(t.output, p...)
	}
	text := string(t.output)
	if t.loginURL == "" {
		// Wait for the line to end so that a split write cannot truncate the URL.
		if end := strings.LastIndexByte(text, '\n'); end >= 0 {
			for _, candidate := range claudeSignInURL.FindAllString(text[:end], -1) {
				if validClaudeLoginURL(candidate) {
					t.loginURL, t.state = candidate, "awaiting_code"
					break
				}
			}
		}
		if t.loginURL == "" && strings.Contains(text, "Paste code here") {
			for _, candidate := range claudeSignInURL.FindAllString(text, -1) {
				if validClaudeLoginURL(candidate) {
					t.loginURL, t.state = candidate, "awaiting_code"
					break
				}
			}
		}
	}
	if count := strings.Count(text, claudeRejectedCode); count > t.rejected {
		t.rejected, t.state = count, "awaiting_code"
		t.problem = "That is not the full code. Copy all of it, including the # in the middle."
	}
	return len(p), nil
}

func (t *claudeAttempt) finish(problem string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.done, t.problem, t.output, t.stdin = true, problem, nil, nil
}

func (s *claudeService) startSignIn(user authUser) error {
	a, err := s.account(user)
	if err != nil {
		return err
	}
	id, err := newProfileID()
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.attempt != nil {
		a.attempt.cancel()
	}
	// The lifetime covers the first download as well as the user's approval.
	ctx, cancel := context.WithTimeout(s.ctx, 20*time.Minute)
	attempt := &claudeAttempt{id: id, cancel: cancel, state: "preparing"}
	a.attempt, a.lastError = attempt, ""
	go s.runSignIn(ctx, a, attempt)
	return nil
}

func (s *claudeService) runSignIn(ctx context.Context, a *claudeAccount, attempt *claudeAttempt) {
	defer attempt.cancel()
	executable, err := s.executable(ctx)
	if err != nil {
		attempt.finish("Claude Code could not be downloaded and verified. Check the server's internet connection and try again.")
		return
	}
	cmd := s.process(ctx, executable, a.dir, "auth", "login", "--claudeai")
	cmd.Stdout, cmd.Stderr = attempt, attempt
	stdin, err := cmd.StdinPipe()
	if err == nil {
		err = os.WriteFile(filepath.Join(a.dir, "used"), nil, 0o600)
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		attempt.finish("Claude sign-in could not start. Try again.")
		return
	}
	attempt.mu.Lock()
	attempt.stdin = stdin
	attempt.mu.Unlock()
	err = cmd.Wait()
	if ctx.Err() != nil {
		attempt.finish("Claude sign-in was cancelled or timed out.")
		return
	}
	if err != nil {
		attempt.finish("Claude sign-in did not complete. Start again and use a new code.")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.attempt != attempt {
		return
	}
	a.checkedAt = time.Time{}
	_ = os.Remove(filepath.Join(a.dir, "usage.json"))
	if err := s.refreshIdentity(s.ctx, a, 0); err != nil || !a.identity.Connected {
		attempt.finish("Claude Code did not report a subscription sign-in.")
		return
	}
	if err := a.setSelected(true); err != nil {
		attempt.finish("Signed in, but Daemon could not switch new messages to Claude.")
		return
	}
	attempt.finish("")
	// Record a first reading now rather than at the next sampling tick.
	s.sampler.Add(1)
	go func() {
		defer s.sampler.Done()
		_ = s.sample(s.ctx, authUser{ID: a.userID})
	}()
}

func (s *claudeService) submitCode(user authUser, attemptID, code string) error {
	a, err := s.account(user)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.attempt
	if t == nil || t.id != attemptID {
		return errClaudeNotConnected
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done || t.stdin == nil || t.state != "awaiting_code" {
		return errClaudeNotConnected
	}
	if _, err := io.WriteString(t.stdin, code+"\n"); err != nil {
		return err
	}
	t.state, t.problem = "verifying", ""
	return nil
}

func (s *claudeService) cancelSignIn(user authUser) error {
	a, err := s.account(user)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.attempt != nil {
		a.attempt.cancel()
		a.attempt = nil
	}
	a.lastError = ""
	return nil
}

func (s *claudeService) disconnect(ctx context.Context, user authUser) error {
	a, err := s.account(user)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.attempt != nil {
		a.attempt.cancel()
		a.attempt = nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	executable, err := s.executable(ctx)
	if err != nil {
		return err
	}
	if err := s.process(ctx, executable, a.dir, "auth", "logout").Run(); err != nil {
		return err
	}
	a.checkedAt, a.identity, a.lastError = time.Time{}, claudeIdentity{}, ""
	_ = os.Remove(filepath.Join(a.dir, "usage.json"))
	return a.setSelected(false)
}

func (s *claudeService) setActive(ctx context.Context, user authUser, active bool) error {
	a, err := s.account(user)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if active {
		if err := s.refreshIdentity(ctx, a, 30*time.Second); err != nil || !a.identity.Connected {
			return errClaudeNotConnected
		}
	}
	return a.setSelected(active)
}

// ---- routes ----

func (s *claudeService) register(mux *http.ServeMux) {
	handle := func(pattern string, handler func(http.ResponseWriter, *http.Request, authUser)) {
		mux.Handle(pattern, s.accounts.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if requestIsCrossSite(r) {
				writeChatError(w, http.StatusForbidden, "Cross-site account requests are not allowed.")
				return
			}
			user, _ := currentAuthUser(r.Context())
			if r.Method == http.MethodPost && !s.supported() {
				writeChatError(w, http.StatusServiceUnavailable, "The Claude connection requires the Linux Daemon server.")
				return
			}
			handler(w, r, user)
		})))
	}
	handle("GET /api/claude/status", s.writeStatus)
	handle("GET /api/claude/history", s.historyHandler)
	handle("POST /api/claude/signin", func(w http.ResponseWriter, r *http.Request, user authUser) {
		if !decodeClaudeRequest(w, r, &struct{}{}) {
			return
		}
		if !s.starts.allow(user.ID) {
			writeChatError(w, http.StatusTooManyRequests, "Too many Claude sign-in attempts. Try again in a minute.")
			return
		}
		if err := s.startSignIn(user); err != nil {
			writeChatError(w, http.StatusServiceUnavailable, "Claude storage is unavailable.")
			return
		}
		s.writeStatus(w, r, user)
	})
	handle("POST /api/claude/code", func(w http.ResponseWriter, r *http.Request, user authUser) {
		var body struct {
			AttemptID string `json:"attempt_id"`
			Code      string `json:"code"`
		}
		if !decodeClaudeRequest(w, r, &body) {
			return
		}
		code := strings.TrimSpace(body.Code)
		if code == "" || len(code) > 2048 || strings.IndexFunc(code, func(c rune) bool { return c <= ' ' || c > '~' }) >= 0 {
			writeChatError(w, http.StatusBadRequest, "Paste the sign-in code exactly as Claude shows it.")
			return
		}
		if err := s.submitCode(user, body.AttemptID, code); err != nil {
			writeChatError(w, http.StatusConflict, "That sign-in is no longer waiting for a code. Start again.")
			return
		}
		s.writeStatus(w, r, user)
	})
	handle("POST /api/claude/cancel", func(w http.ResponseWriter, r *http.Request, user authUser) {
		if !decodeClaudeRequest(w, r, &struct{}{}) {
			return
		}
		if err := s.cancelSignIn(user); err != nil {
			writeChatError(w, http.StatusServiceUnavailable, "Claude storage is unavailable.")
			return
		}
		s.writeStatus(w, r, user)
	})
	handle("POST /api/claude/active", func(w http.ResponseWriter, r *http.Request, user authUser) {
		var body struct {
			Active *bool `json:"active"`
		}
		if !decodeClaudeRequest(w, r, &body) {
			return
		}
		if body.Active == nil {
			writeChatError(w, http.StatusBadRequest, "Choose which connection answers new messages.")
			return
		}
		if err := s.setActive(r.Context(), user, *body.Active); err != nil {
			writeChatError(w, http.StatusConflict, "Connect Claude before using it for new messages.")
			return
		}
		s.writeStatus(w, r, user)
	})
	handle("POST /api/claude/disconnect", func(w http.ResponseWriter, r *http.Request, user authUser) {
		var body struct {
			Password string `json:"password"`
		}
		if !decodeClaudeRequest(w, r, &body) || !s.confirmPassword(w, r, user, body.Password) {
			return
		}
		if err := s.disconnect(r.Context(), user); err != nil {
			writeChatError(w, http.StatusServiceUnavailable, "Claude could not be signed out. Try again.")
			return
		}
		s.writeStatus(w, r, user)
	})
}

func (s *claudeService) writeStatus(w http.ResponseWriter, r *http.Request, user authUser) {
	view, err := s.status(r.Context(), user)
	if err != nil {
		writeChatError(w, http.StatusServiceUnavailable, "Claude storage is unavailable.")
		return
	}
	writeChatJSON(w, http.StatusOK, view)
}

func decodeClaudeRequest(w http.ResponseWriter, r *http.Request, value any) bool {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if mediaType != "application/json" || decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		writeChatError(w, http.StatusBadRequest, "Send a valid Claude connection request.")
		return false
	}
	return true
}

// confirmPassword applies the same limits as removing a ChatGPT connection.
func (s *claudeService) confirmPassword(w http.ResponseWriter, r *http.Request, user authUser, password string) bool {
	if !s.accounts.connectionPasswords.allow(user.ID) {
		w.Header().Set("Retry-After", "60")
		writeChatError(w, http.StatusTooManyRequests, "Too many password confirmations. Try again in a minute.")
		return false
	}
	if password == "" || len(password) > 72 {
		writeChatError(w, http.StatusUnauthorized, "Enter your current Daemon password.")
		return false
	}
	select {
	case connectionPasswordSlots <- struct{}{}:
		defer func() { <-connectionPasswordSlots }()
	default:
		w.Header().Set("Retry-After", "1")
		writeChatError(w, http.StatusTooManyRequests, "Password confirmation is busy. Try again.")
		return false
	}
	var hash []byte
	err := s.accounts.db.QueryRowContext(r.Context(), `SELECT password_hash FROM users WHERE id=?`, user.ID).Scan(&hash)
	if err != nil || bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil {
		writeChatError(w, http.StatusUnauthorized, "Invalid current Daemon password.")
		return false
	}
	return true
}

func (s *claudeService) close() {
	if s != nil {
		s.cancel()
		s.sampler.Wait()
	}
}
