package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Sections: which parts of their records an agent connection may see. A
// connection with no sections set (NULL) sees everything, as every
// connection did before sections existed. A research agent can be given,
// say, only Invest and the monthly totals: no transactions, payees, people
// or notes.
//
// Every tool names its section; a tool marked sectionAny sorts out what it
// shows itself (get_overview, get_lists) or checks per call (delete,
// kosh_api). alsoNeeds names arguments that reach into another section,
// like paid_from on a vehicle log, which also records the cost in Money.

const (
	secMoney        = "money"         // accounts, transactions, categories, people and loans, budgets, interest
	secMoneySummary = "money_summary" // monthly income, spending and savings totals only
	secVehicles     = "vehicles"
	secWork         = "work"
	secInvest       = "invest"
	sectionAny      = "any"
)

var allSections = []string{secMoney, secMoneySummary, secVehicles, secWork, secInvest}

var sectionNames = map[string]string{
	secMoney:        "Money (accounts, transactions, people and loans, budgets)",
	secMoneySummary: "Monthly totals of income, spending and savings",
	secVehicles:     "Vehicles",
	secWork:         "Client work",
	secInvest:       "Invest",
}

// can reports whether the connection may see a section. Full Money covers
// its own monthly totals.
func (c agentCaller) can(s string) bool {
	if c.sections == nil {
		return true
	}
	if slices.Contains(c.sections, s) {
		return true
	}
	return s == secMoneySummary && slices.Contains(c.sections, secMoney)
}

func (c agentCaller) seesAll() bool { return c.sections == nil }

func noSection(s string) errTool {
	return errTool("this connection can't see " + strings.ToLower(strings.SplitN(sectionNames[s], " (", 2)[0]) +
		"; the person can allow it in Kosh → Settings → AI agents")
}

// listed reports whether a tool is shown to the connection at all.
func (c agentCaller) listed(t agentTool) bool {
	if t.write && c.scope != "write" {
		return false
	}
	if t.section != sectionAny {
		return c.can(t.section)
	}
	switch t.name {
	case "kosh_api":
		for _, r := range koshRoutes {
			if s := routeSection(r.pattern); s != "" && c.can(s) {
				return true
			}
		}
		return false
	case "delete", "get_lists":
		return c.can(secMoney) || c.can(secVehicles)
	}
	return true
}

// allowTool checks the tool's section and the sections its arguments reach.
func (c agentCaller) allowTool(t agentTool, args map[string]any) error {
	if t.section != sectionAny && !c.can(t.section) {
		return noSection(t.section)
	}
	if t.section == sectionAny && !c.listed(t) {
		return errTool("this connection can't use " + t.name + " with the parts of Kosh it can see; the person decides that in Kosh → Settings → AI agents")
	}
	for arg, s := range t.alsoNeeds {
		if argString(args, arg) != "" && !c.can(s) {
			return noSection(s)
		}
	}
	return nil
}

// routeSection is the section of one of the app's API routes for kosh_api.
// "" means the route spans everything (bootstrap) and needs a connection
// that sees all.
func routeSection(pattern string) string {
	_, path, _ := strings.Cut(pattern, " ")
	switch {
	case path == "/api/bootstrap":
		return ""
	case strings.HasPrefix(path, "/api/work"):
		return secWork
	case strings.HasPrefix(path, "/api/vehicle"), strings.HasPrefix(path, "/api/service-rules"):
		return secVehicles
	case strings.HasPrefix(path, "/api/invest"):
		return secInvest
	}
	return secMoney
}

// allowRoute checks a kosh_api call: the route's section, and Money or
// Vehicles too when the body links into them (an account a vehicle cost
// was paid from, a vehicle an expense was for).
func (c agentCaller) allowRoute(pattern string, body []byte) error {
	if c.seesAll() {
		return nil
	}
	s := routeSection(pattern)
	if s == "" {
		return errTool(strings.TrimPrefix(pattern, "GET ") + " covers all their records, and this connection sees only part of them; use the tools instead")
	}
	if !c.can(s) {
		return noSection(s)
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return nil
	}
	for k, v := range m {
		if v == nil {
			continue
		}
		k = strings.ToLower(k)
		if s != secMoney && (strings.Contains(k, "account") || strings.Contains(k, "transaction") || strings.HasPrefix(k, "paid")) && !c.can(secMoney) {
			return noSection(secMoney)
		}
		if s == secMoney && strings.Contains(k, "vehicle") && !c.can(secVehicles) {
			return noSection(secVehicles)
		}
	}
	return nil
}

// parseSections reads the stored column: NULL is everything.
func parseSections(v *string) []string {
	if v == nil {
		return nil
	}
	out := []string{}
	for _, s := range strings.Split(*v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// cleanSections checks a list from the app and stores it in a fixed order.
// Full Money already covers the monthly totals.
func cleanSections(in []string) (*string, error) {
	if in == nil {
		return nil, nil
	}
	out := []string{}
	for _, s := range allSections {
		if slices.Contains(in, s) && !(s == secMoneySummary && slices.Contains(in, secMoney)) {
			out = append(out, s)
		}
	}
	for _, s := range in {
		if !slices.Contains(allSections, s) {
			return nil, errValidation("Unknown section " + s)
		}
	}
	if len(out) == 0 {
		return nil, errValidation("Let it see at least one part of Kosh")
	}
	v := strings.Join(out, ",")
	return &v, nil
}

// sectionsNote tells an agent what it can see, for its instructions.
func sectionsNote(c agentCaller) string {
	if c.seesAll() {
		return ""
	}
	names := []string{}
	for _, s := range c.sections {
		names = append(names, sectionNames[s])
	}
	return "This connection can see only: " + strings.Join(names, "; ") + ". Tools for other parts of Kosh aren't available to it, and the person decides that in Kosh → Settings → AI agents."
}

// ---- Monthly totals ----

func init() {
	agentTools = append(agentTools, agentTool{
		name: "monthly_totals",
		description: "Income, spending and what was saved in each recent month, with averages. Totals only: no transactions, payees or categories. " +
			"Use it to see how much they can set aside or invest.",
		section: secMoneySummary,
		params:  []toolParam{{name: "months", kind: "number", about: "How many months back, 1-24 (6 when left out); the current month comes first and is not yet complete"}},
		run:     toolMonthlyTotals,
	})
}

func toolMonthlyTotals(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	n := 6
	if v, ok := argNumber(args, "months"); ok {
		n = min(max(int(v), 1), 24)
	}
	u, err := a.loadUser(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	var prefs struct {
		MonthStart int `json:"monthStart"`
	}
	json.Unmarshal(u.Prefs, &prefs)
	start := max(prefs.MonthStart, 1)
	now := time.Now().In(reminderZone)
	from := time.Date(now.Year(), now.Month(), start, 0, 0, 0, 0, time.UTC)
	if now.Day() < start {
		from = from.AddDate(0, -1, 0)
	}
	months := []map[string]any{}
	var inSum, outSum int64
	full := 0
	for i := range n {
		f := from.AddDate(0, -i, 0)
		t := f.AddDate(0, 1, -1)
		var res struct {
			Totals map[string]int64 `json:"totals"`
		}
		q := "/api/insights?from=" + f.Format(dateLayout) + "&to=" + t.Format(dateLayout)
		if err := a.call(ctx, a.insights, http.MethodGet, q, c.uid, nil, 0, &res); err != nil {
			return nil, err
		}
		in, out := res.Totals["income"], res.Totals["expense"]
		months = append(months, map[string]any{
			"from": f.Format(dateLayout), "to": t.Format(dateLayout), "complete": i > 0,
			"income": rupees(in), "spent": rupees(out), "saved": rupees(in - out),
		})
		if i > 0 {
			inSum += in
			outSum += out
			full++
		}
	}
	out := map[string]any{"currency": "INR, amounts in rupees", "months": months,
		"note": "Spending is expenses only; transfers between their own accounts and money lent or borrowed are left out."}
	if full > 0 {
		out["averageOfCompleteMonths"] = map[string]any{
			"months": full, "income": rupees(inSum / int64(full)), "spent": rupees(outSum / int64(full)),
			"saved": rupees((inSum - outSum) / int64(full)),
		}
	}
	return out, nil
}
