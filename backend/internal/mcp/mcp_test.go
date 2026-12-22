package mcp

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dimbo1324/chatradar/backend/internal/tools"
)

func post(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler := Handler(tools.New(nil, nil, nil, time.UTC), slog.New(slog.DiscardHandler))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
	return w
}

func TestProtocol(t *testing.T) {
	for _, c := range []struct {
		name, body string
		status     int
		contains   string
	}{
		{"initialize", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, 200, `"protocolVersion":"2025-06-18"`},
		{"notification", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, 202, ``},
		{"list", `{"jsonrpc":"2.0","id":"a","method":"tools/list"}`, 200, `"name":"search_messages"`},
		{"call", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"resolve_period","arguments":{"text":"2026-10"}}}`, 200, `2026-10-01`},
		{"mistake", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"publish","arguments":{}}}`, 200, `"isError":true`},
		{"unknown", `{"jsonrpc":"2.0","id":3,"method":"resources/list"}`, 200, `-32601`},
		{"garbage", `{`, 400, `-32700`},
	} {
		w := post(t, c.body)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.contains) {
			t.Errorf("%s: got %d %s", c.name, w.Code, w.Body)
		}
	}
}
