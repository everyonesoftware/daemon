package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed page.html
var page []byte

type app struct {
	tools   *toolServer
	mu      sync.Mutex
	signIn  *login
	busy    bool
	history []message
	report  *runReport
	failure string
}

func main() {
	if err := prepareDirs(); err != nil {
		log.Fatal(err)
	}
	tools, err := startToolServer()
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "fetch":
			if err := ensureClaude(); err != nil {
				log.Fatal(err)
			}
		case "probe": // one chat run from the command line, for lockdown checks
			report, err := runChat(context.Background(), tools.config, nil, "Say hello.")
			out, _ := json.MarshalIndent(report, "", "  ")
			log.Printf("%s\nexit: %v", out, err)
		}
		return
	}
	a := &app{tools: tools}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /state", a.state)
	mux.HandleFunc("POST /signin", a.startSignIn)
	mux.HandleFunc("POST /code", a.code)
	mux.HandleFunc("POST /cancel", func(w http.ResponseWriter, _ *http.Request) { a.cancel() })
	mux.HandleFunc("POST /disconnect", a.disconnect)
	mux.HandleFunc("POST /chat", a.chat)
	mux.HandleFunc("POST /approve", func(w http.ResponseWriter, r *http.Request) { a.tools.decide(r.URL.Query().Get("allow") == "1") })
	log.Print("prototype on :8099")
	log.Fatal((&http.Server{Addr: ":8099", Handler: localOnly(mux), ReadHeaderTimeout: 10 * time.Second}).ListenAndServe())
}

// localOnly rejects other hosts (DNS rebinding) and cross-site requests. The
// container port must also be published on 127.0.0.1 only.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		origin := r.Header.Get("Origin")
		if err != nil || (host != "localhost" && host != "127.0.0.1") || (r.Method == http.MethodPost && origin != "http://"+r.Host) {
			http.Error(w, "local use only", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *app) state(w http.ResponseWriter, _ *http.Request) {
	status := map[string]any{}
	if _, err := os.Stat(claudePath); err == nil {
		status = authStatus()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	url := ""
	output := ""
	if a.signIn != nil {
		output = a.signIn.text()
		url = signInURL.FindString(output)
		select {
		case <-a.signIn.done:
			a.signIn, url = nil, ""
		default:
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": status, "signing_in": a.signIn != nil, "url": url,
		"code_rejected": strings.Contains(output, "look like the full code"),
		"busy":          a.busy, "pending_search": a.tools.pending(),
		"history": a.history, "report": a.report, "failure": a.failure,
	})
}

func (a *app) startSignIn(w http.ResponseWriter, _ *http.Request) {
	if err := ensureClaude(); err != nil {
		a.fail(w, err.Error())
		return
	}
	a.cancel()
	l, err := startLogin()
	if err != nil {
		a.fail(w, err.Error())
		return
	}
	a.mu.Lock()
	a.signIn, a.failure = l, ""
	a.mu.Unlock()
}

func (a *app) fail(w http.ResponseWriter, message string) {
	a.mu.Lock()
	a.failure = message
	a.mu.Unlock()
	http.Error(w, message, http.StatusBadGateway)
}

// code hands the pasted code straight to Claude Code; it is never logged or kept.
func (a *app) code(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	code := strings.TrimSpace(string(body))
	a.mu.Lock()
	l := a.signIn
	a.mu.Unlock()
	if err != nil || l == nil || code == "" || strings.ContainsAny(code, "\r\n") {
		http.Error(w, "no sign-in waiting for a code", http.StatusBadRequest)
		return
	}
	if _, err := io.WriteString(l.stdin, code+"\n"); err != nil {
		a.fail(w, "Claude Code stopped waiting for the code")
	}
}

func (a *app) cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.signIn != nil {
		a.signIn.cancel()
		a.signIn = nil
	}
}

func (a *app) disconnect(w http.ResponseWriter, r *http.Request) {
	a.cancel()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := claudeCommand(ctx, "auth", "logout").Run(); err != nil {
		a.fail(w, "sign-out failed")
		return
	}
	a.mu.Lock()
	a.history, a.report, a.failure = nil, nil, ""
	a.mu.Unlock()
}

func (a *app) chat(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	latest := strings.TrimSpace(string(body))
	a.mu.Lock()
	if err != nil || latest == "" || a.busy {
		a.mu.Unlock()
		http.Error(w, "busy or empty", http.StatusConflict)
		return
	}
	a.busy, a.failure = true, ""
	history := append([]message(nil), a.history...)
	a.mu.Unlock()
	go func() {
		report, err := runChat(context.Background(), a.tools.config, history, latest)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.busy, a.report = false, &report
		if err != nil || report.Error {
			a.failure = "Claude Code reported a failure; see the details below"
			return
		}
		a.history = append(a.history, message{"user", latest}, message{"assistant", report.Reply})
	}()
}
