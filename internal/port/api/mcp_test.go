package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/beacon/internal/domain/campaign"
	"github.com/luminyra/dock/httptools/httptoolstest"
)

// Every admin route has a tool, so that an AI can do what Deck can, or a reason
// to have none.
func TestEveryAdminRouteHasATool(t *testing.T) {
	// The operations that /v1/admin/{action} stands for.
	routes := []string{"POST /v1/admin/campaigns", "POST /v1/admin/channels", "POST /v1/admin/placements", "POST /v1/admin/links", "POST /v1/admin/funnel"}
	for route := range new(server).routes() {
		if _, path, _ := strings.Cut(route, " "); strings.HasPrefix(path, "/v1/admin/") {
			routes = append(routes, route)
		}
	}
	httptoolstest.Complete(t, routes, tools(), map[string]string{
		"GET /v1/admin/state":     "the whole catalog at once, which Deck does not read: list_catalog has it in pages",
		"POST /v1/admin/{action}": "stands for the kinds and the funnel, and answers 404 to the rest",
	})
}

type mcpResult struct {
	Structured map[string]any `json:"structuredContent"`
	Content    []struct {
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// callTool calls a tool as deck-mcp does.
func callTool(t *testing.T, h http.Handler, auth, name string, args map[string]any) mcpResult {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	if err != nil {
		t.Fatal(err)
	}
	w := doReq(h, http.MethodPost, mcpPath, auth, string(body), map[string]string{
		"Content-Type": "application/json", "MCP-Protocol-Version": "2025-11-25", "User-Agent": "deck-mcp (an-assistant)"})
	var out struct{ Result mcpResult }
	if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != http.StatusOK || err != nil || len(out.Result.Content) == 0 {
		t.Fatalf("%s: %d %s", name, w.Code, w.Body)
	}
	return out.Result
}

// captureLog collects what is logged while the test runs.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	logs, before := &bytes.Buffer{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return logs
}

func TestMCPRefusesWhoDeckRefuses(t *testing.T) {
	_, h := setupAPI(t)
	for auth, want := range map[string]int{"": http.StatusUnauthorized, "Bearer forged": http.StatusUnauthorized, "Bearer user": http.StatusForbidden, "Bearer op": http.StatusOK, "Bearer prov": http.StatusOK} {
		w := doReq(h, http.MethodPost, mcpPath, auth, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, map[string]string{"Content-Type": "application/json", "MCP-Protocol-Version": "2025-11-25"})
		if w.Code != want || strings.Contains(w.Body.String(), "save_link") != (want == http.StatusOK) {
			t.Errorf("%q: %d %s", auth, w.Code, w.Body)
		}
	}
}

func TestMCPCallsTheAdminAPI(t *testing.T) {
	store, h := setupAPI(t)
	logs := captureLog(t)
	scope := func(more map[string]any) map[string]any {
		out := map[string]any{"app_id": "demo", "env": "prod"}
		maps.Copy(out, more)
		return out
	}

	if got := callTool(t, h, "Bearer op", "get_summary", scope(nil)); got.IsError || got.Structured["channels"] != 1.0 {
		t.Fatalf("summary %+v", got)
	}
	if logs.Len() > 0 {
		t.Fatalf("reading is logged: %s", logs)
	}

	// The same key makes the same channel, as the header does.
	channel := scope(map[string]any{"name": "secret plan", "idempotency_key": "k1"})
	first, again := callTool(t, h, "Bearer op", "save_channel", channel), callTool(t, h, "Bearer op", "save_channel", channel)
	if first.IsError || first.Structured["name"] != "secret plan" || first.Structured["id"] != again.Structured["id"] {
		t.Fatalf("channel %+v, again %+v", first, again)
	}
	for _, want := range []string{"operator=u-op", "via=mcp", `client="deck-mcp (an-assistant)"`, `route="POST /v1/admin/channels"`, "status=200"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log lacks %s: %s", want, logs)
		}
	}
	if strings.Contains(logs.String(), "secret") || strings.Contains(logs.String(), "Bearer") {
		t.Errorf("the log tells more than it may: %s", logs)
	}

	// A change of the rules is recorded with the operator, and the refusals are
	// those of the API.
	rules := scope(map[string]any{"revision": "0", "destinations": []string{"https://www.example.org/new"}, "attribution": "first", "window_days": 7,
		"events": []string{"landing"}, "conversions": []string{}})
	if got := callTool(t, h, "Bearer op", "save_settings", rules); !got.IsError || got.Structured["error"] != "forbidden" {
		t.Fatalf("a campaign manager changes the rules: %+v", got)
	}
	store.using = []campaign.Campaign{{ID: "c1", Name: "Spring", Destination: "https://www.example.org/start"}}
	if got := callTool(t, h, "Bearer set", "save_settings", rules); !got.IsError || len(got.Structured["campaigns"].([]any)) != 1 {
		t.Fatalf("a destination in use: %+v", got)
	}
	store.using = nil
	if got := callTool(t, h, "Bearer set", "save_settings", rules); got.IsError || got.Structured["revision"] != "1" {
		t.Fatalf("rules %+v", got)
	}
	if n := len(store.changes); n != 1 || store.changes[0].Actor != "u-set" || !strings.Contains(logs.String(), "operator=u-set") {
		t.Fatalf("changes %+v, log %s", store.changes, logs)
	}
	if got := callTool(t, h, "Bearer set", "save_settings", rules); !got.IsError || got.Structured["error"] != campaign.ErrChanged.Error() {
		t.Fatalf("a save over another: %+v", got)
	}
	if got := callTool(t, h, "Bearer prov", "enroll_app", map[string]any{"app_id": "shop"}); got.IsError || got.Structured["enabled"] != true {
		t.Fatalf("enroll %+v", got)
	}
	if got := callTool(t, h, "Bearer op", "query_funnel", scope(map[string]any{"steps": []string{"redirect"}, "startTime": "2026-12-01T00:00:00Z", "endTime": "2026-12-02T00:00:00Z"})); got.IsError {
		t.Fatalf("funnel %+v", got)
	}
}
