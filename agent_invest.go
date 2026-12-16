package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Agents and Invest: the plan and zakat in rupees, and tools for what an
// agent is good at here: looking up today's gold and silver rates, and
// noting gold bought or a goal the person mentions. Paying zakat moves
// money, so it's recorded in the app by the person.

func init() {
	koshRoutes = append(koshRoutes, investRoutes...)
	agentTools = append(agentTools,
		agentTool{
			name: "invest_overview",
			description: "Their investing plan: what they've saved on average each month and can invest now, how to split it (emergency fund first, then their parts), " +
				"goals, gold and silver with today's value, and zakat worked out from their records (due date, nisab, zakatable wealth and 2.5%). Start here for anything about investing, gold or zakat.",
			section: secInvest,
			run:     toolInvestOverview,
		},
		agentTool{
			name: "set_metal_rate",
			description: "Save today's price in India for 1 gram of pure (24K, 999) gold or 999 silver, which Kosh uses to value their gold and silver and work out nisab. " +
				"Look it up from a reliable Indian source (IBJA, a major jeweller or bank) and give the source. Not the 22K price and not per 10 grams.",
			section: secInvest,
			write:   true,
			params: []toolParam{
				{name: "metal", kind: "string", about: "Which", required: true, enum: []string{"gold", "silver"}},
				{name: "per_gram", kind: "number", about: "Rupees for 1 gram of 999", required: true},
				{name: "source", kind: "string", about: "Where the rate is from (site or link)", required: true},
				{name: "date", kind: "string", about: "YYYY-MM-DD the rate is for; today when left out"},
			},
			run: toolSetMetalRate,
		},
		agentTool{
			name:        "add_gold",
			description: "Note physical gold or silver they own or bought: jewellery, coins or bars, with weight and purity.",
			section:     secInvest,
			write:       true,
			params: []toolParam{
				{name: "metal", kind: "string", about: "Gold when left out", enum: []string{"gold", "silver"}},
				{name: "name", kind: "string", about: "What it is, like 'Wedding necklace' or '10 g coin'"},
				{name: "grams", kind: "number", about: "Weight in grams", required: true},
				{name: "purity", kind: "string", about: "Karat for gold (24, 22, 18) or fineness (999, 916, 750, 925 for sterling silver). 22K gold and 999 silver when left out"},
				{name: "bought_on", kind: "string", about: "YYYY-MM-DD"},
				{name: "cost", kind: "number", about: "What they paid in rupees, making charges included"},
				{name: "note", kind: "string", about: "Anything to remember, like the jeweller"},
			},
			run: toolAddGold,
		},
		agentTool{
			name:        "save_goal",
			description: "Add a savings goal (like 'Hajj' or 'Bike') or change one: target, date, how much is saved so far. Kosh works out what to set aside each month.",
			section:     secInvest,
			write:       true,
			params: []toolParam{
				{name: "goal", kind: "string", about: "To change one: its name or id (see invest_overview)"},
				{name: "name", kind: "string", about: "Name (required for a new one)"},
				{name: "target", kind: "number", about: "Rupees needed (required for a new one)"},
				{name: "target_date", kind: "string", about: "YYYY-MM-DD it's needed by"},
				{name: "saved", kind: "number", about: "Rupees saved toward it so far"},
				{name: "archived", kind: "boolean", about: "true when done or dropped"},
			},
			run: toolSaveGoal,
		},
	)
}

func toolInvestOverview(ctx context.Context, a *api, c agentCaller, _ map[string]any) (any, error) {
	s, err := a.investSummary(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	r := func(p int64) float64 { return rupees(p) }
	rp := func(p *int64) any {
		if p == nil {
			return nil
		}
		return rupees(*p)
	}

	months := []map[string]any{}
	for _, m := range s.Months {
		x := m.(map[string]any)
		months = append(months, map[string]any{"from": x["from"], "to": x["to"], "complete": x["complete"],
			"income": r(x["income"].(int64)), "spent": r(x["spent"].(int64)), "saved": r(x["saved"].(int64))})
	}
	split := []map[string]any{}
	for _, x := range s.Split {
		split = append(split, map[string]any{"part": x.Name, "percent": x.Percent, "amount": r(x.Amount)})
	}
	goals := []map[string]any{}
	for _, g := range s.Goals {
		goals = append(goals, map[string]any{"id": g.ID, "name": g.Name, "target": r(g.Target), "targetDate": g.TargetOn,
			"saved": r(g.Saved), "perMonthNeeded": rp(g.Monthly), "archived": g.Archived})
	}
	metals := []map[string]any{}
	for _, x := range s.Metals {
		metals = append(metals, map[string]any{"id": x.ID, "metal": x.Metal, "name": x.Name, "grams": float64(x.WeightMg) / 1000,
			"fineness": x.Fineness, "boughtOn": x.BoughtOn, "cost": r(x.Cost), "soldOn": x.SoldOn, "valueToday": rp(x.Value)})
	}
	rates := map[string]any{}
	for k, v := range s.Rates {
		if mr, ok := v.(metalRate); ok {
			rates[k] = map[string]any{"perGramOf999": r(mr.PerGram), "date": mr.OnDate, "daysOld": mr.DaysOld, "source": mr.Source}
		} else {
			rates[k] = nil
		}
	}

	z := s.Zakat
	zakat := map[string]any{"dueOn": z.DueOn, "daysLeft": z.DaysLeft, "nisabBasis": z.NisabBasis, "nisab": rp(z.Nisab),
		"zakatableWealth": r(z.Net), "aboveNisab": z.AboveNisab, "zakat": r(z.Zakat), "missingRates": z.RateMissing, "note": z.Note}
	if c.can(secMoney) {
		lines := []map[string]any{}
		for _, l := range z.Lines {
			lines = append(lines, map[string]any{"what": l.Label, "amount": r(l.Amount), "counts": l.Kind, "note": l.Note})
		}
		zakat["lines"] = lines
	} else {
		zakat["assets"], zakat["debts"] = r(z.Assets), r(z.Debts)
	}
	paid := []map[string]any{}
	for _, p := range z.Paid {
		paid = append(paid, map[string]any{"dueOn": p.DueOn, "paidOn": p.PaidOn, "amount": r(p.Amount)})
	}
	zakat["paidBefore"] = paid

	out := map[string]any{
		"today":    s.Today,
		"currency": "INR, amounts in rupees",
		"plan": map[string]any{"emergencyMonths": s.Plan.EmergencyMonths, "parts": s.Plan.Buckets, "zakatOn": s.Plan.ZakatOn,
			"nisab": s.Plan.Nisab, "sharesForZakat": s.Plan.StockZakat, "shariahMethod": "TASIS"},
		"months":    months,
		"canInvest": r(s.CanInvest),
		"split":     split,
		"emergency": map[string]any{"months": s.Emergency["months"], "target": r(s.Emergency["target"].(int64)), "have": anyRupees(s.Emergency["have"]),
			"short": anyRupees(s.Emergency["short"]), "account": s.Emergency["account"]},
		"goals":  goals,
		"metals": metals,
		"rates":  rates,
		"zakat":  zakat,
		"howToChange": "Plan settings: kosh_api PUT /api/invest/plan with emergencyMonths, emergencyAccountId, buckets [{name, percent}] adding up to 100, " +
			"zakatOn (YYYY-MM-DD), nisab (silver|gold), stockZakat (market|zakatable). Amounts there are paise.",
	}
	if s.Average != nil {
		out["average"] = map[string]any{"months": s.Average["months"], "income": r(s.Average["income"].(int64)),
			"spent": r(s.Average["spent"].(int64)), "saved": r(s.Average["saved"].(int64))}
	}
	return out, nil
}

func anyRupees(v any) any {
	if p, ok := v.(int64); ok {
		return rupees(p)
	}
	return nil
}

func toolSetMetalRate(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	per, err := paise(args, "per_gram")
	if err != nil {
		return nil, err
	}
	if argString(args, "source") == "" {
		return nil, errTool("give the source of the rate")
	}
	body := map[string]any{"metal": argString(args, "metal"), "perGram": per, "onDate": argString(args, "date"), "source": argString(args, "source")}
	if err := a.call(ctx, a.saveMetalRate, "PUT", "/api/invest/rates", c.uid, body, 0, nil); err != nil {
		return nil, err
	}
	return map[string]any{"saved": fmt.Sprintf("%s at ₹%s a gram (999)", argString(args, "metal"), argString(args, "per_gram")),
		"next": "invest_overview shows the new values and nisab"}, nil
}

func toolAddGold(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	metal := argString(args, "metal")
	if metal == "" {
		metal = "gold"
	}
	g, ok := argNumber(args, "grams")
	if !ok || g <= 0 {
		return nil, errTool("grams is required")
	}
	body := map[string]any{"metal": metal, "name": argString(args, "name"), "grams": g, "note": argString(args, "note")}
	if p := strings.TrimSuffix(strings.ToUpper(argString(args, "purity")), "K"); p != "" {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return nil, errTool("purity is a karat like 22 or a fineness like 916")
		}
		if karat := map[int64]int64{24: 999, 22: 916, 21: 875, 20: 833, 18: 750, 14: 585, 9: 375}[n]; karat != 0 {
			n = karat
		}
		body["fineness"] = n
	}
	if d := argString(args, "bought_on"); d != "" {
		body["boughtOn"] = d
	}
	if _, ok := argNumber(args, "cost"); ok {
		cost, err := paise(args, "cost")
		if err != nil {
			return nil, err
		}
		body["cost"] = cost
	}
	var out investMetal
	if err := a.call(ctx, a.createMetal, "POST", "/api/invest/metals", c.uid, body, 0, &out); err != nil {
		return nil, err
	}
	return map[string]any{"saved": map[string]any{"id": out.ID, "metal": out.Metal, "name": out.Name, "grams": float64(out.WeightMg) / 1000,
		"fineness": out.Fineness, "valueToday": anyRupees(derefOr(out.Value))}}, nil
}

func derefOr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func toolSaveGoal(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	body := map[string]any{}
	for arg, field := range map[string]string{"name": "name", "target_date": "targetOn"} {
		if v := argString(args, arg); v != "" {
			body[field] = v
		}
	}
	for arg, field := range map[string]string{"target": "target", "saved": "saved"} {
		if _, ok := argNumber(args, arg); ok {
			p, err := paise(args, arg)
			if err != nil {
				return nil, err
			}
			body[field] = p
		}
	}
	if _, ok := args["archived"]; ok {
		body["archived"] = argBool(args, "archived")
	}
	var out investGoal
	if which := argString(args, "goal"); which != "" {
		goals, err := a.loadGoals(ctx, c.uid, 0)
		if err != nil {
			return nil, err
		}
		g, err := pick(goals, which, "goal", func(g investGoal) int64 { return g.ID }, func(g investGoal) string { return g.Name }, func(investGoal) bool { return true })
		if err != nil {
			return nil, err
		}
		if err := a.call(ctx, a.updateGoal, "PATCH", "/api/invest/goals/x", c.uid, body, g.ID, &out); err != nil {
			return nil, err
		}
	} else if err := a.call(ctx, a.createGoal, "POST", "/api/invest/goals", c.uid, body, 0, &out); err != nil {
		return nil, err
	}
	m := map[string]any{"id": out.ID, "name": out.Name, "target": rupees(out.Target), "targetDate": out.TargetOn, "saved": rupees(out.Saved), "archived": out.Archived}
	if out.Monthly != nil {
		m["perMonthNeeded"] = rupees(*out.Monthly)
	}
	return map[string]any{"saved": m}, nil
}
