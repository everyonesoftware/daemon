package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestClaudeHelperProcess is a stand-in for the Claude Code executable.
func TestClaudeHelperProcess(t *testing.T) {
	if os.Getenv("FAKE_CLAUDE") != "1" {
		return
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	args = args[1:]
	signedIn := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "fake-login")
	flag := func(name string) string {
		for i, a := range args {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	emit := func(value any) {
		data, _ := json.Marshal(value)
		fmt.Println(string(data))
	}
	command := strings.Join(args, " ")
	switch {
	case command == "auth status":
		if _, err := os.Stat(signedIn); err != nil {
			emit(map[string]any{"loggedIn": false, "authMethod": "none"})
			os.Exit(1)
		}
		emit(map[string]any{"loggedIn": true, "authMethod": "claude.ai", "email": "person@example.com", "subscriptionType": "pro"})
	case command == "auth logout":
		_ = os.Remove(signedIn)
	case command == "auth login --claudeai":
		fmt.Print("Opening browser to sign in\nIf the browser didn't open, visit:\nhttps://claude.ai/oauth/authorize?code=true&state=test\nPaste code here if prompted > ")
		input := bufio.NewScanner(os.Stdin)
		for input.Scan() {
			if !strings.Contains(input.Text(), "#") {
				fmt.Print("That doesn't look like the full code. Copy all of it.\nPaste code here if prompted > ")
				continue
			}
			_ = os.WriteFile(signedIn, nil, 0o600)
			os.Exit(0)
		}
		os.Exit(1)
	case len(args) > 1 && args[0] == "-p" && args[1] == "/usage":
		// The real command ignores /usage when slash commands are disabled.
		if strings.Contains(command, "--disable-slash-commands") {
			os.Exit(4)
		}
		emit(map[string]any{"type": "assistant", "usage_report": map[string]any{"rate_limits": map[string]any{"limits": []any{
			map[string]any{"kind": "session", "percent": 30, "resets_at": time.Now().Add(2 * time.Hour).Format(time.RFC3339Nano)},
			map[string]any{"kind": "weekly_all", "percent": 14, "resets_at": time.Now().Add(72 * time.Hour).Format(time.RFC3339Nano)},
		}}}})
	case len(args) > 0 && args[0] == "-p":
		if os.Getenv("ANTHROPIC_API_KEY") != "" {
			os.Exit(3)
		}
		var message struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		line, _ := bufio.NewReader(os.Stdin).ReadBytes('\n')
		_ = json.Unmarshal(line, &message)
		tools := []string{}
		if allowed := flag("--allowedTools"); allowed != "" {
			tools = strings.Split(allowed, ",")
		}
		if strings.Contains(message.Message.Content, "EXTRA_TOOL") {
			tools = append(tools, "Bash")
		}
		emit(map[string]any{"type": "system", "subtype": "init", "tools": tools, "apiKeySource": "none"})
		reply := "echo: " + message.Message.Content
		if path := flag("--mcp-config"); path != "" {
			reply = fakeClaudeSearch(path)
		}
		emit(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "allowed", "unifiedWindows": map[string]any{"five_hour": map[string]any{"utilization": 0.25, "resetsAt": time.Now().Add(time.Hour).Unix()}, "seven_day": map[string]any{"utilization": 0.5, "resetsAt": time.Now().Add(-time.Hour).Unix()}}}})
		emit(map[string]any{"type": "result", "subtype": "success", "result": reply, "usage": map[string]any{"input_tokens": 3, "cache_read_input_tokens": 4, "output_tokens": 5}})
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

func fakeClaudeSearch(path string) string {
	var config struct {
		Servers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	data, _ := os.ReadFile(path)
	_ = json.Unmarshal(data, &config)
	server := config.Servers["daemon"]
	request, _ := http.NewRequest(http.MethodPost, server.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"web_search","arguments":{"query":"weather"}}}`))
	request.Header.Set("Authorization", server.Headers["Authorization"])
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "tool transport failed"
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return "tool said " + string(body)
}

type claudeHarness struct {
	t       *testing.T
	server  *applicationServer
	cookies []*http.Cookie
}

func newClaudeHarness(t *testing.T) *claudeHarness {
	t.Helper()
	t.Setenv("APP_DATA_DIR", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "must-not-reach-claude")
	server := newServer().(*applicationServer)
	t.Cleanup(server.close)
	server.claude.supported = func() bool { return true }
	server.claude.executable = func(context.Context) (string, error) { return os.Args[0], nil }
	server.claude.command = func(ctx context.Context, dir string, args ...string) *exec.Cmd {
		cmd := claudeCommand(ctx, dir, args...)
		cmd.Path, cmd.Err = os.Args[0], nil
		cmd.Args = append([]string{os.Args[0], "-test.run=^TestClaudeHelperProcess$", "--"}, args...)
		cmd.Env = append(cmd.Env, "FAKE_CLAUDE=1")
		return cmd
	}
	h := &claudeHarness{t: t, server: server}
	response := h.call(http.MethodPost, "/api/auth/register", `{"username":"claudeuser","password":"correct horse battery"}`)
	if response.Code >= 300 {
		t.Fatalf("register: %d %s", response.Code, response.Body)
	}
	h.cookies = response.Result().Cookies()
	return h
}

func (h *claudeHarness) call(method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	for _, c := range h.cookies {
		request.AddCookie(c)
	}
	response := httptest.NewRecorder()
	h.server.ServeHTTP(response, request)
	return response
}

func (h *claudeHarness) status() claudeStatus {
	h.t.Helper()
	response := h.call(http.MethodGet, "/api/claude/status", "")
	var status claudeStatus
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &status) != nil {
		h.t.Fatalf("status: %d %s", response.Code, response.Body)
	}
	return status
}

func (h *claudeHarness) await(state string) claudeStatus {
	h.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		status := h.status()
		if status.State == state {
			return status
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("state %q, want %q (%s)", status.State, state, status.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (h *claudeHarness) signIn() {
	h.t.Helper()
	if response := h.call(http.MethodPost, "/api/claude/signin", `{}`); response.Code != 200 {
		h.t.Fatalf("signin: %d %s", response.Code, response.Body)
	}
	waiting := h.await("awaiting_code")
	if !strings.HasPrefix(waiting.LoginURL, "https://claude.ai/oauth/authorize?") {
		h.t.Fatalf("login URL %q", waiting.LoginURL)
	}
	h.call(http.MethodPost, "/api/claude/code", `{"attempt_id":"`+waiting.AttemptID+`","code":"partial"}`)
	rejected := h.await("awaiting_code")
	if rejected.Error == "" {
		h.t.Fatal("a partial code was not reported")
	}
	h.call(http.MethodPost, "/api/claude/code", `{"attempt_id":"`+waiting.AttemptID+`","code":"full#code"}`)
	h.await("connected")
}

func TestClaudeConnectionLifecycle(t *testing.T) {
	h := newClaudeHarness(t)
	if s := h.status(); s.State != "disconnected" || s.Active {
		t.Fatalf("initial status %+v", s)
	}
	if r := h.call(http.MethodPost, "/api/claude/active", `{"active":true}`); r.Code != 409 {
		t.Fatalf("activate while signed out: %d", r.Code)
	}
	h.signIn()
	status := h.status()
	if !status.Active || status.Email != "person@example.com" || status.Plan != "pro" || status.Usage != nil {
		t.Fatalf("connected status %+v", status)
	}

	models := h.call(http.MethodGet, "/api/models", "")
	if !strings.Contains(models.Body.String(), `"sonnet"`) {
		t.Fatalf("models: %s", models.Body)
	}
	chat := h.call(http.MethodPost, "/api/chat", `{"messages":[{"role":"user","content":"my colour is teal"},{"role":"assistant","content":"noted"},{"role":"user","content":"which colour?"}]}`)
	if chat.Code != 200 || !strings.Contains(chat.Body.String(), "teal") || !strings.Contains(chat.Body.String(), "which colour?") {
		t.Fatalf("chat: %d %s", chat.Code, chat.Body)
	}
	usage := h.status().Usage
	if usage == nil || usage.FiveHour == nil || usage.FiveHour.UsedPercent != 25 || usage.SevenDay != nil {
		t.Fatalf("usage must keep current windows and drop reset ones: %+v", usage)
	}
	extra := h.call(http.MethodPost, "/api/chat", `{"messages":[{"role":"user","content":"EXTRA_TOOL"}]}`)
	if extra.Code == 200 {
		t.Fatal("an unexpected Claude Code tool was accepted")
	}
	unknown := h.call(http.MethodPost, "/api/chat", `{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
	if unknown.Code != 400 {
		t.Fatalf("unknown model: %d %s", unknown.Code, unknown.Body)
	}

	if r := h.call(http.MethodPost, "/api/claude/disconnect", `{"password":"wrong"}`); r.Code != 401 {
		t.Fatalf("disconnect with wrong password: %d", r.Code)
	}
	if !h.status().Connected {
		t.Fatal("wrong password disconnected Claude")
	}
	if r := h.call(http.MethodPost, "/api/claude/disconnect", `{"password":"correct horse battery"}`); r.Code != 200 {
		t.Fatalf("disconnect: %d %s", r.Code, r.Body)
	}
	if s := h.status(); s.Connected || s.Active || s.Usage != nil {
		t.Fatalf("after disconnect %+v", s)
	}
}

func TestClaudeSignedOutDoesNotFallBack(t *testing.T) {
	h := newClaudeHarness(t)
	h.signIn()
	user, _ := h.server.claude.accounts.userForToken(h.cookies[0].Value)
	account, _ := h.server.claude.account(user)
	_ = os.Remove(filepath.Join(account.dir, "config", "fake-login"))
	account.checkedAt = time.Time{}
	response := h.call(http.MethodPost, "/api/chat", `{"messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != 401 || !strings.Contains(response.Body.String(), "Reconnect Claude") {
		t.Fatalf("chat: %d %s", response.Code, response.Body)
	}
}

func TestClaudeToolCallWaitsForDaemon(t *testing.T) {
	h := newClaudeHarness(t)
	h.signIn()
	user, _ := h.server.claude.accounts.userForToken(h.cookies[0].Value)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := newClaudeModelSession(ctx, &claudeProvider{h.server.claude, user}, []chatMessage{{Role: "user", Content: "search"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer session.close()
	tools := researchToolSet(true, false, false)
	turn, err := session.step(ctx, tools)
	if err != nil || len(turn.Calls) != 1 || turn.Calls[0].Name != "web_search" || !strings.Contains(turn.Calls[0].Arguments, "weather") {
		t.Fatalf("tool turn %+v %v", turn, err)
	}
	if err := session.result(turn.Calls[0], "sunny"); err != nil {
		t.Fatal(err)
	}
	turn, err = session.step(ctx, tools)
	if err != nil || !strings.Contains(turn.Text, "sunny") || turn.Usage == nil || turn.Usage.TotalTokens != 12 {
		t.Fatalf("final turn %+v %v", turn, err)
	}
}

func TestClaudeRoutesRejectCrossSiteAndUnsupportedHosts(t *testing.T) {
	h := newClaudeHarness(t)
	request := httptest.NewRequest(http.MethodPost, "/api/claude/signin", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	for _, c := range h.cookies {
		request.AddCookie(c)
	}
	response := httptest.NewRecorder()
	h.server.ServeHTTP(response, request)
	if response.Code != 403 {
		t.Fatalf("cross-site: %d", response.Code)
	}
	h.server.claude.supported = func() bool { return false }
	if s := h.status(); s.Supported {
		t.Fatal("unsupported host reported as supported")
	}
	if r := h.call(http.MethodPost, "/api/claude/signin", `{}`); r.Code != 503 {
		t.Fatalf("unsupported sign-in: %d", r.Code)
	}
}

func TestClaudeDownloadResumesAndVerifies(t *testing.T) {
	payload := []byte("pretend executable")
	half := len(payload) / 2
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			_, _ = w.Write(payload[:half])
			return
		}
		if r.Header.Get("Range") != "" && r.Header.Get("Range") != fmt.Sprintf("bytes=%d-", half) {
			t.Errorf("range %q", r.Header.Get("Range"))
		}
		if r.Header.Get("Range") == "" {
			_, _ = w.Write(payload)
			return
		}
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[half:])
	}))
	defer server.Close()
	target := filepath.Join(t.TempDir(), "claude")
	const checksum = "5b8958316e1fd66ed40005728f3bb8bc2533241144eebdae9c33f3ac11d16ad7"
	if err := downloadVerified(context.Background(), server.Client(), server.URL, checksum, target, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); !bytes.Equal(got, payload) {
		t.Fatalf("got %q", got)
	}
	bad := filepath.Join(t.TempDir(), "claude")
	if err := downloadVerified(context.Background(), server.Client(), server.URL, strings.Repeat("0", 64), bad, nil); err == nil {
		t.Fatal("accepted a bad checksum")
	}
	if _, err := os.Stat(bad); err == nil {
		t.Fatal("installed an unverified file")
	}
}

func TestClaudeDownloadProgressEstimates(t *testing.T) {
	now := time.Unix(1000, 0)
	progress := &claudeProgress{now: func() time.Time { return now }}
	if progress.snapshot() != nil {
		t.Fatal("reported a download before one began")
	}
	// Resumed at 100 of 1000; the earlier part doesn't count toward the speed.
	progress.begin(100, 1000)
	progress.add(300)
	if got := *progress.snapshot(); got != (claudeDownload{400, 1000, 0, 0}) {
		t.Fatalf("estimated too early: %+v", got)
	}
	now = now.Add(2 * time.Second)
	if got := *progress.snapshot(); got != (claudeDownload{400, 1000, 150, 4}) {
		t.Fatalf("got %+v", got)
	}
	progress.add(600)
	if got := progress.snapshot(); got.ReceivedBytes != 1000 || got.SecondsLeft != 0 {
		t.Fatalf("finished: %+v", got)
	}
	progress.reset()
	if progress.snapshot() != nil {
		t.Fatal("kept a finished download")
	}
}

func TestClaudeDownloadReportsResumedProgress(t *testing.T) {
	payload := []byte("pretend executable")
	half := len(payload) / 2
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(payload)-half))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[half:])
	}))
	defer server.Close()
	target := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(target+".partial", payload[:half], 0o600); err != nil {
		t.Fatal(err)
	}
	progress := &claudeProgress{}
	err := resumeDownload(context.Background(), server.Client(), server.URL, target+".partial", progress)
	if err != nil {
		t.Fatal(err)
	}
	got := progress.snapshot()
	if got.ReceivedBytes != int64(len(payload)) || got.TotalBytes != int64(len(payload)) {
		t.Fatalf("got %+v", got)
	}
}
