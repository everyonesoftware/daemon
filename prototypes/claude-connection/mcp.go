package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"time"
)

// A loopback-only MCP server standing in for Daemon's permission-checked search.
// The search is fake: the point is whether a tool call can wait for approval.
type toolServer struct {
	token, config string
	mu            sync.Mutex
	query         string
	answer        chan bool
}

func startToolServer() (*toolServer, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	t := &toolServer{token: hex.EncodeToString(raw)}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"daemon": map[string]any{
		"type": "http", "url": "http://" + listener.Addr().String() + "/mcp",
		"headers": map[string]string{"Authorization": "Bearer " + t.token},
	}}})
	t.config = string(config)
	go func() { _ = http.Serve(listener, t) }()
	return t, nil
}

func (t *toolServer) pending() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.query
}

func (t *toolServer) decide(allow bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.answer != nil {
		t.answer <- allow
		t.answer, t.query = nil, ""
	}
}

func (t *toolServer) ask(ctx context.Context, query string) bool {
	answer := make(chan bool, 1)
	t.mu.Lock()
	t.query, t.answer = query, answer
	t.mu.Unlock()
	select {
	case allow := <-answer:
		return allow
	case <-ctx.Done():
	case <-time.After(10 * time.Minute):
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.answer == answer {
		t.answer, t.query = nil, ""
	}
	return false
}

func (t *toolServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+t.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ProtocolVersion string `json:"protocolVersion"`
			Arguments       struct {
				Query string `json:"query"`
			} `json:"arguments"`
		} `json:"params"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if request.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch request.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": request.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "daemon", "version": "0"}}
	case "tools/list":
		result = map[string]any{"tools": []any{map[string]any{"name": "web_search", "description": "Search the public web. Daemon asks the user before running it.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}, "required": []string{"query"}}}}}
	case "tools/call":
		text := "The user declined this search."
		if t.ask(r.Context(), request.Params.Arguments.Query) {
			text = "Prototype result (not a real search): the code word is MARMALADE."
		}
		result = map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}}
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32601, "message": "unknown method"}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
}
