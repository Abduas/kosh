package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestEveryToolHasASection(t *testing.T) {
	for _, tool := range agentTools {
		if tool.section != sectionAny && !slices.Contains(allSections, tool.section) {
			t.Errorf("%s: section %q", tool.name, tool.section)
		}
		for arg, s := range tool.alsoNeeds {
			if !slices.Contains(allSections, s) || !slices.ContainsFunc(tool.params, func(p toolParam) bool { return p.name == arg }) {
				t.Errorf("%s: alsoNeeds %s → %s", tool.name, arg, s)
			}
		}
	}
	for _, r := range koshRoutes {
		if s := routeSection(r.pattern); s != "" && !slices.Contains(allSections, s) {
			t.Errorf("%s: section %q", r.pattern, s)
		}
	}
}

func TestAgentSections(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"finance", "vehicles", "work"}}}, 200, nil)
	me.do("POST", "/api/accounts", map[string]any{"name": "Canara", "kind": "bank", "color": "#3B82F6", "icon": "🏦", "openingBalance": 5_000_00}, 201, nil)
	me.do("POST", "/api/vehicles", map[string]any{"kind": "scooter", "name": "Activa", "regNumber": "KA05MN9876", "color": "#22C55E"}, 201, nil)
	hc := &http.Client{}

	connect := func(name, scope string, sections any) (string, int64) {
		t.Helper()
		var made struct {
			Key        string
			Message    string
			Connection agentConn
		}
		me.do("POST", "/api/agents", map[string]any{"name": name, "scope": scope, "sections": sections}, 201, &made)
		return srv.URL + "/agent/" + made.Key, made.Connection.ID
	}
	call := func(base, tool string, args map[string]any, want int) map[string]any {
		t.Helper()
		code, out, _ := postJSON(t, hc, base+"/"+tool, args, nil)
		if code != want {
			t.Fatalf("%s %v: %d %v", tool, args, code, out)
		}
		return out
	}

	// Bad lists are refused.
	me.do("POST", "/api/agents", map[string]any{"name": "X", "scope": "read", "sections": []string{"bogus"}}, 400, nil)
	me.do("POST", "/api/agents", map[string]any{"name": "X", "scope": "read", "sections": []string{}}, 400, nil)

	// A research agent: monthly totals only.
	research, rid := connect("Researcher", "read", []string{"money_summary"})
	code, md := getText(t, research)
	if code != 200 || !strings.Contains(md, "can see only") || strings.Contains(md, "list_transactions") || !strings.Contains(md, "monthly_totals") {
		t.Fatalf("instructions:\n%s", md)
	}
	out := call(research, "get_overview", nil, 200)
	if out["accounts"] != nil || out["people"] != nil || out["vehicles"] != nil || out["payApps"] != nil || out["thisMonth"] == nil || out["canSee"] == nil {
		t.Fatalf("overview %v", out)
	}
	totals := call(research, "monthly_totals", map[string]any{"months": 3}, 200)
	if months := totals["months"].([]any); len(months) != 3 {
		t.Fatalf("totals %v", totals)
	}
	for _, tool := range []string{"list_transactions", "spending_summary", "vehicle_status", "interest_summary", "work_status", "get_lists"} {
		if out := call(research, tool, map[string]any{"from": "2026-01-01", "to": "2026-01-31"}, 400); !strings.Contains(fmt.Sprint(out["error"]), "can't") {
			t.Fatalf("%s: %v", tool, out)
		}
	}
	call(research, "kosh_api", map[string]any{"method": "GET", "path": "/api/transactions"}, 400)

	// MCP lists only what it may use.
	auth := map[string]string{"Authorization": "Bearer " + strings.TrimPrefix(research, srv.URL+"/agent/")}
	_, res, _ := postJSON(t, hc, srv.URL+"/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, auth)
	names := []string{}
	for _, x := range res["result"].(map[string]any)["tools"].([]any) {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"get_overview", "monthly_totals"}) {
		t.Fatalf("mcp tools %v", names)
	}
	_, res, _ = postJSON(t, hc, srv.URL+"/mcp", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18"}}, auth)
	if !strings.Contains(fmt.Sprint(res["result"].(map[string]any)["instructions"]), "can see only") {
		t.Fatalf("initialize %v", res)
	}

	// Vehicles only, with changes: a cost paid from an account would reach Money.
	garage, _ := connect("Garage", "write", []string{"vehicles"})
	call(garage, "add_vehicle_log", map[string]any{"vehicle": "Activa", "type": "fuel", "amount": 300, "paid_from": "Canara"}, 400)
	call(garage, "add_vehicle_log", map[string]any{"vehicle": "Activa", "type": "fuel", "amount": 300}, 200)
	call(garage, "add_transaction", map[string]any{"type": "expense", "amount": 10}, 400)
	call(garage, "delete", map[string]any{"what": "transaction", "id": 1}, 400)
	call(garage, "kosh_api", map[string]any{"method": "GET", "path": "/api/vehicles"}, 200)
	call(garage, "kosh_api", map[string]any{"method": "GET", "path": "/api/bootstrap"}, 400)
	call(garage, "kosh_api", map[string]any{"method": "GET", "path": "/api/transactions"}, 400)
	call(garage, "kosh_api", map[string]any{"method": "POST", "path": "/api/vehicle-logs", "body": map[string]any{"vehicleId": 1, "kind": "fuel", "amount": 100, "accountId": 1}}, 400)
	if lists := call(garage, "get_lists", nil, 200); lists["accounts"] != nil || lists["vehicles"] == nil {
		t.Fatalf("lists %v", lists)
	}

	// The person widens the research agent to everything, then narrows it again.
	me.do("PATCH", fmt.Sprintf("/api/agents/%d", rid), map[string]any{"sections": nil}, 204, nil)
	call(research, "list_transactions", nil, 200)
	me.do("PATCH", fmt.Sprintf("/api/agents/%d", rid), map[string]any{"sections": []string{}}, 400, nil)
	me.do("PATCH", fmt.Sprintf("/api/agents/%d", rid), map[string]any{"sections": []string{"money", "money_summary", "work"}}, 204, nil)
	var conns struct{ Connections []agentConn }
	me.do("GET", "/api/agents", nil, 200, &conns)
	for _, c := range conns.Connections {
		if c.ID == rid && !slices.Equal(c.Sections, []string{"money", "work"}) {
			t.Fatalf("sections %v", c.Sections)
		}
		if c.Name == "Garage" && (c.Scope != "write" || !slices.Equal(c.Sections, []string{"vehicles"})) {
			t.Fatalf("garage %+v", c)
		}
	}
	// Scope alone leaves the sections as they are.
	me.do("PATCH", fmt.Sprintf("/api/agents/%d", rid), map[string]any{"scope": "write"}, 204, nil)
	call(research, "vehicle_status", nil, 400)
	call(research, "work_status", nil, 200)
}
