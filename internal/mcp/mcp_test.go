package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/model"
)

type fakeBackend struct {
	items   []model.Item
	content map[string][]byte
}

func (f *fakeBackend) Recent(_ context.Context, _ string, limit int, _ *time.Time, _ string) ([]model.Item, error) {
	if len(f.items) < limit {
		limit = len(f.items)
	}
	return f.items[:limit], nil
}

func (f *fakeBackend) Search(_ context.Context, _ string, _ string, limit int) ([]model.Item, error) {
	return f.Recent(context.Background(), "", limit, nil, "")
}

func (f *fakeBackend) Get(_ context.Context, _ string, itemID string) (model.Item, error) {
	for _, it := range f.items {
		if it.ID == itemID {
			return it, nil
		}
	}
	return model.Item{}, context.Canceled
}

func (f *fakeBackend) Content(_ context.Context, _ string, itemID string) ([]byte, error) {
	return f.content[itemID], nil
}

func (f *fakeBackend) TouchSeen(_ context.Context, _ string, _ []string) error { return nil }

func newTestServer(t *testing.T) (*Server, *fakeBackend) {
	t.Helper()
	long := strings.Repeat("今天看到的一个项目。", 2000) // 远超 8KB
	content := map[string][]byte{
		"itm_1": []byte("short body"),
		"itm_2": []byte(long),
	}
	be := &fakeBackend{
		items: []model.Item{
			{ID: "itm_1", Kind: "link", Title: "一个链接", Bytes: 10,
				CapturedAt: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)},
			{ID: "itm_2", Kind: "text", Title: "长文", Bytes: 48000,
				CapturedAt: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)},
		},
		content: content,
	}
	return &Server{
		Backend: be,
		Version: "test",
		ContentURL: func(_, itemID string) string {
			return "https://example.test/v1/items/" + itemID + "/content?exp=1&sig=x"
		},
	}, be
}

func call(t *testing.T, srv *Server, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req = req.WithContext(WithPrincipal(req.Context(), model.Principal{TenantID: "t1", DeviceID: "d1"}))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("response is not JSON: %v\n%s", err, rec.Body.String())
		}
	}
	return rec, out
}

func TestInitializeNegotiatesKnownVersion(t *testing.T) {
	srv, _ := newTestServer(t)
	_, out := call(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)

	res := out["result"].(map[string]any)
	if got := res["protocolVersion"]; got != "2025-06-18" {
		t.Fatalf("protocolVersion = %v, want 2025-06-18", got)
	}
	caps := res["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Fatal("missing tools capability")
	}
}

func TestInitializeFallsBackForUnknownVersion(t *testing.T) {
	srv, _ := newTestServer(t)
	_, out := call(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	res := out["result"].(map[string]any)
	if res["protocolVersion"] != knownVersions[0] {
		t.Fatalf("expected fallback %s, got %v", knownVersions[0], res["protocolVersion"])
	}
}

func TestToolsList(t *testing.T) {
	srv, _ := newTestServer(t)
	_, out := call(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)

	tools := out["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 5 {
		t.Fatalf("tool count = %d, want 5", len(tools))
	}
	names := map[string]bool{}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		names[tool["name"].(string)] = true
		if tool["description"] == "" || tool["description"] == nil {
			t.Fatalf("tool %v has no description", tool["name"])
		}
	}
	for _, want := range []string{"recent", "get", "search", "materialize", "mark_seen"} {
		if !names[want] {
			t.Fatalf("missing tool %q", want)
		}
	}
}

func TestRecentReturnsCards(t *testing.T) {
	srv, _ := newTestServer(t)
	_, out := call(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"recent","arguments":{"limit":2}}}`)

	res := out["result"].(map[string]any)
	if res["isError"].(bool) {
		t.Fatalf("unexpected tool error: %v", res)
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "itm_1") || !strings.Contains(text, "itm_2") {
		t.Fatalf("cards missing ids:\n%s", text)
	}
}

func TestGetPagesLongContent(t *testing.T) {
	srv, _ := newTestServer(t)

	_, first := call(t, srv, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get","arguments":{"id":"itm_2"}}}`)
	page1 := decodeToolPayload(t, first)
	if page1["truncated"] != true {
		t.Fatal("expected truncated=true for long content")
	}
	cursor, _ := page1["next_cursor"].(string)
	if cursor == "" {
		t.Fatal("expected a next_cursor")
	}

	body := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get","arguments":{"id":"itm_2","cursor":"` + cursor + `"}}}`
	_, second := call(t, srv, body)
	page2 := decodeToolPayload(t, second)
	if page2["text"] == page1["text"] {
		t.Fatal("second page returned the same text")
	}
}

func TestGetMarksContentUntrusted(t *testing.T) {
	srv, _ := newTestServer(t)
	_, out := call(t, srv, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get","arguments":{"id":"itm_1"}}}`)
	payload := decodeToolPayload(t, out)
	if payload["trust"] != "untrusted" {
		t.Fatalf("trust = %v, want untrusted", payload["trust"])
	}
}

func TestUnknownMethod(t *testing.T) {
	srv, _ := newTestServer(t)
	_, out := call(t, srv, `{"jsonrpc":"2.0","id":7,"method":"does/not/exist"}`)

	e := out["error"].(map[string]any)
	if int(e["code"].(float64)) != -32601 {
		t.Fatalf("code = %v, want -32601", e["code"])
	}
}

func TestNotificationGets202(t *testing.T) {
	srv, _ := newTestServer(t)
	rec, _ := call(t, srv, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", rec.Code)
	}
}

func TestUnauthenticated(t *testing.T) {
	srv, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["error"] == nil {
		t.Fatal("expected an error for a request without a principal")
	}
}

func TestResourceRead(t *testing.T) {
	srv, _ := newTestServer(t)
	_, out := call(t, srv, `{"jsonrpc":"2.0","id":8,"method":"resources/read","params":{"uri":"item://itm_1"}}`)
	contents := out["result"].(map[string]any)["contents"].([]any)
	first := contents[0].(map[string]any)
	if first["text"] != "short body" {
		t.Fatalf("text = %v", first["text"])
	}
}

func decodeToolPayload(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	res := out["result"].(map[string]any)
	if res["isError"] == true {
		t.Fatalf("tool error: %v", res["content"])
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	var payload map[string]any
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("tool payload is not JSON: %v\n%s", err, text)
	}
	return payload
}
