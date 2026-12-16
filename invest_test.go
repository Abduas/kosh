package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

type investOut struct {
	CanInvest int64
	Average   map[string]any
	Emergency map[string]any
	Split     []investSplit
	Goals     []investGoal
	Metals    []investMetal
	Plan      investPlan
	Zakat     zakatSummary
}

func TestInvestPlanGoldAndZakat(t *testing.T) {
	srv, db := newTestServerDB(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"finance", "invest"}}}, 200, nil)
	var hdfc, savings struct{ ID int64 }
	me.do("POST", "/api/accounts", map[string]any{"name": "HDFC", "kind": "bank", "color": "#3B82F6", "icon": "🏦"}, 201, &hdfc)
	me.do("POST", "/api/accounts", map[string]any{"name": "Savings", "kind": "savings", "color": "#22C55E", "icon": "🐷", "openingBalance": 40_000_00}, 201, &savings)

	get := func() investOut {
		t.Helper()
		var out investOut
		me.do("GET", "/api/invest", nil, 200, &out)
		return out
	}

	// Nothing yet: nothing to invest, and zakat needs a silver rate.
	out := get()
	if out.CanInvest != 0 || out.Plan.Nisab != "silver" || out.Plan.StockZakat != "market" || len(out.Plan.Buckets) != 4 || !slices.Contains(out.Zakat.RateMissing, "silver") {
		t.Fatalf("empty %+v", out)
	}

	// Two complete months of ₹50,000 in and ₹30,000 out; this month's own
	// spending doesn't count.
	now := reminderToday()
	for i := 1; i <= 2; i++ {
		day := time.Date(now.Year(), now.Month(), 5, 10, 0, 0, 0, time.UTC).AddDate(0, -i, 0).Format(localTimeLayout)
		me.do("POST", "/api/transactions", map[string]any{"kind": "income", "amount": 50_000_00, "accountId": hdfc.ID, "occurredAt": day}, 201, nil)
		me.do("POST", "/api/transactions", map[string]any{"kind": "expense", "amount": 30_000_00, "accountId": hdfc.ID, "occurredAt": day}, 201, nil)
	}
	me.do("POST", "/api/transactions", map[string]any{"kind": "expense", "amount": 1_000_00, "accountId": hdfc.ID, "occurredAt": now.Format("2006-01-02") + "T09:00"}, 201, nil)
	var rahul struct{ ID int64 }
	me.do("POST", "/api/people", map[string]any{"name": "Rahul", "color": "#F97316"}, 201, &rahul)
	me.do("POST", "/api/transactions", map[string]any{"kind": "lend", "amount": 5_000_00, "accountId": hdfc.ID, "personId": rahul.ID, "occurredAt": now.Format("2006-01-02") + "T09:30"}, 201, nil)

	// Emergency fund first: 3 months is ₹90,000, they have ₹40,000.
	me.do("PUT", "/api/invest/plan", map[string]any{"emergencyMonths": 3, "emergencyAccountId": savings.ID}, 200, &out)
	if out.CanInvest != 20_000_00 || out.Emergency["short"] != float64(50_000_00) || len(out.Split) != 5 || out.Split[0].Key != "emergency" || out.Split[0].Amount != 20_000_00 || out.Split[1].Amount != 0 {
		t.Fatalf("emergency short: %+v", out)
	}
	// Once it's full, the parts share it: 50/20/20/10.
	me.do("PUT", "/api/invest/plan", map[string]any{"emergencyMonths": 1}, 200, &out)
	amounts := []int64{}
	for _, x := range out.Split {
		amounts = append(amounts, x.Amount)
	}
	if !slices.Equal(amounts, []int64{10_000_00, 4_000_00, 4_000_00, 2_000_00}) || out.Plan.EmergencyAccountID == nil {
		t.Fatalf("split %v", amounts)
	}
	me.do("PUT", "/api/invest/plan", map[string]any{"buckets": []map[string]any{{"name": "Funds", "percent": 60}, {"name": "Gold", "percent": 30}}}, 400, nil)
	me.do("PUT", "/api/invest/plan", map[string]any{"nisab": "bronze"}, 400, nil)
	me.do("PUT", "/api/invest/plan", map[string]any{"emergencyAccountId": 9999}, 400, nil)

	// Gold: 10 g of 22K. No rate, no value.
	var chain investMetal
	me.do("POST", "/api/invest/metals", map[string]any{"metal": "gold", "name": "Chain", "grams": 10, "fineness": 916, "cost": 70_000_00}, 201, &chain)
	if chain.WeightMg != 10_000 || chain.Value != nil {
		t.Fatalf("chain %+v", chain)
	}
	me.do("POST", "/api/invest/metals", map[string]any{"metal": "gold", "grams": 5, "fineness": 917}, 400, nil)
	me.do("PUT", "/api/invest/rates", map[string]any{"metal": "gold", "perGram": 100_00}, 400, nil) // per 10 g or a typo
	me.do("PUT", "/api/invest/rates", map[string]any{"metal": "gold", "perGram": 10_000_00, "source": "IBJA"}, 200, &out)
	gold := metalValue(10_000, 916, 10_000_00)
	if out.Metals[0].Value == nil || *out.Metals[0].Value != gold || gold != 9_169_169 {
		t.Fatalf("gold value %v (want %d)", out.Metals[0].Value, gold)
	}
	if out.Zakat.Nisab != nil || out.Zakat.Zakat != 0 {
		t.Fatalf("zakat without a silver rate %+v", out.Zakat)
	}

	// With silver's rate: nisab is 612.36 g, and they're above it.
	me.do("PUT", "/api/invest/rates", map[string]any{"metal": "silver", "perGram": 150_00, "source": "IBJA"}, 200, &out)
	z := out.Zakat
	net := int64(34_000_00 + 40_000_00 + 5_000_00 + gold) // HDFC, Savings, lent to Rahul, gold
	if z.Nisab == nil || *z.Nisab != 9_185_400 || z.Net != net || z.AboveNisab == nil || !*z.AboveNisab || z.Zakat != net*250/10000 || len(z.RateMissing) != 0 {
		t.Fatalf("zakat %+v (net want %d)", z, net)
	}
	labels := []string{}
	for _, l := range z.Lines {
		labels = append(labels, l.Label)
	}
	if !slices.Contains(labels, "Money lent") || !slices.Contains(labels, "Gold") || !slices.Contains(labels, "Savings") {
		t.Fatalf("lines %v", labels)
	}

	// A sold piece no longer counts.
	me.do("PATCH", fmt.Sprintf("/api/invest/metals/%d", chain.ID), map[string]any{"soldOn": now.Format("2006-01-02")}, 200, nil)
	if get().Zakat.Net != net-gold {
		t.Fatal("sold gold still counted")
	}
	me.do("PATCH", fmt.Sprintf("/api/invest/metals/%d", chain.ID), map[string]any{"soldOn": ""}, 200, nil)

	// A goal 10 months away.
	var goal investGoal
	target := now.AddDate(0, 10, 0).Format("2006-01-02")
	me.do("POST", "/api/invest/goals", map[string]any{"name": "Hajj", "target": 5_00_000_00, "targetOn": target}, 201, &goal)
	if goal.Monthly == nil || *goal.Monthly != 50_000_00 {
		t.Fatalf("goal %+v", goal)
	}
	me.do("PATCH", fmt.Sprintf("/api/invest/goals/%d", goal.ID), map[string]any{"saved": 1_00_000_00}, 200, &goal)
	if *goal.Monthly != 40_000_00 {
		t.Fatalf("goal after saving %+v", goal)
	}

	// Zakat reminders: a week before.
	due := now.AddDate(0, 0, 5).Format("2006-01-02")
	me.do("PUT", "/api/invest/plan", map[string]any{"zakatOn": due}, 200, nil)
	a := &api{db: db}
	var uid int64
	db.QueryRow(`SELECT id FROM users`).Scan(&uid)
	list, err := a.zakatReminders(context.Background(), uid, now)
	if err != nil || len(list) != 1 || list[0].key != "zakat:"+due+":7" || !strings.Contains(list[0].body, "₹") {
		t.Fatalf("reminders %v %v", list, err)
	}
	if far, _ := a.zakatReminders(context.Background(), uid, now.AddDate(0, 0, -40)); len(far) != 0 {
		t.Fatal("reminded too early")
	}

	// Paying it: an expense in Zakat, kept with what it came from, and the
	// date moves on a lunar year.
	me.do("POST", "/api/invest/zakat/pay", map[string]any{"amount": z.Zakat, "accountId": hdfc.ID, "occurredAt": now.Format("2006-01-02") + "T11:00"}, 200, &out)
	next := now.AddDate(0, 0, 5+lunarYearDays).Format("2006-01-02")
	if out.Plan.ZakatOn == nil || *out.Plan.ZakatOn != next || len(out.Zakat.Paid) != 1 || out.Zakat.Paid[0].DueOn != due || len(out.Zakat.Paid[0].Lines) == 0 {
		t.Fatalf("after paying %+v", out.Zakat)
	}
	var cat string
	db.QueryRow(`SELECT c.name FROM transactions t JOIN categories c ON c.id = t.category_id WHERE t.amount = ?`, z.Zakat).Scan(&cat)
	if cat != "Zakat" {
		t.Fatalf("zakat category %q", cat)
	}
}

func TestInvestAgentTools(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("POST", "/api/accounts", map[string]any{"name": "HDFC", "kind": "bank", "color": "#3B82F6", "icon": "🏦", "openingBalance": 2_00_000_00}, 201, nil)
	var made struct{ Key string }
	me.do("POST", "/api/agents", map[string]any{"name": "Instinct", "scope": "write", "sections": []string{"invest", "money_summary"}}, 201, &made)
	base := srv.URL + "/agent/" + made.Key
	hc := &http.Client{}
	call := func(tool string, args map[string]any, want int) map[string]any {
		t.Helper()
		code, out, _ := postJSON(t, hc, base+"/"+tool, args, nil)
		if code != want {
			t.Fatalf("%s %v: %d %v", tool, args, code, out)
		}
		return out
	}

	call("set_metal_rate", map[string]any{"metal": "gold", "per_gram": 13000}, 400) // no source
	call("set_metal_rate", map[string]any{"metal": "gold", "per_gram": 13000, "source": "ibja.co"}, 200)
	call("set_metal_rate", map[string]any{"metal": "silver", "per_gram": 190, "source": "ibja.co"}, 200)
	g := call("add_gold", map[string]any{"grams": 8, "purity": "22K", "name": "Ring"}, 200)["saved"].(map[string]any)
	if g["fineness"] != float64(916) || g["valueToday"] == nil {
		t.Fatalf("gold %v", g)
	}
	call("save_goal", map[string]any{"name": "Bike", "target": 150000}, 200)
	if s := call("save_goal", map[string]any{"goal": "bike", "saved": 20000}, 200)["saved"].(map[string]any); s["saved"] != float64(20000) {
		t.Fatalf("goal %v", s)
	}

	o := call("invest_overview", nil, 200)
	z := o["zakat"].(map[string]any)
	// Without Money it gets totals, not which account holds what.
	if z["lines"] != nil || z["assets"] == nil || z["aboveNisab"] != true || z["zakat"].(float64) <= 0 {
		t.Fatalf("zakat %v", z)
	}
	if len(o["metals"].([]any)) != 1 || len(o["goals"].([]any)) != 1 {
		t.Fatalf("overview %v", o)
	}
	call("list_transactions", nil, 400)
	call("kosh_api", map[string]any{"method": "PUT", "path": "/api/invest/plan", "body": map[string]any{"nisab": "gold"}}, 200)
	call("kosh_api", map[string]any{"method": "POST", "path": "/api/invest/zakat/pay", "body": map[string]any{"amount": 100, "accountId": 2, "occurredAt": "2026-12-01T10:00"}}, 400)
}
