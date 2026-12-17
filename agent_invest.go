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
		agentTool{
			name: "list_holdings",
			description: "Their shares and mutual funds: each holding with units, what it cost, today's value where known and where it's held (Zerodha sync or noted in Kosh), " +
				"and the stocks they're watching. Use it before researching or screening what they own.",
			section: secInvest,
			run:     toolListHoldings,
		},
		agentTool{
			name:        "watch_stock",
			description: "Add a stock, ETF or fund to their watchlist (things they're thinking of buying or want researched), or take one off.",
			section:     secInvest,
			write:       true,
			params: []toolParam{
				{name: "symbol", kind: "string", about: "NSE or BSE symbol, like TCS"},
				{name: "isin", kind: "string", about: "ISIN when known, like INE467B01029"},
				{name: "name", kind: "string", about: "Company or fund name"},
				{name: "kind", kind: "string", about: "stock when left out", enum: []string{"stock", "etf", "fund"}},
				{name: "note", kind: "string", about: "Why it's on the list"},
				{name: "remove", kind: "boolean", about: "true to take it off the list"},
			},
			run: toolWatchStock,
		},
		agentTool{
			name: "add_dividend",
			description: "Record a dividend they received (from a bank message or a statement). Kosh works out the share to give away from the company's figures. " +
				"With account, the income is also added to Money; check list_transactions first so it isn't added twice.",
			section:   secInvest,
			write:     true,
			alsoNeeds: map[string]string{"account": secMoney},
			params: []toolParam{
				{name: "symbol", kind: "string", about: "NSE symbol of the company that paid it", required: true},
				{name: "amount", kind: "number", about: "Rupees that reached the bank", required: true},
				{name: "received_on", kind: "string", about: "YYYY-MM-DD", required: true},
				{name: "tds", kind: "number", about: "Rupees of tax held back, if the message says"},
				{name: "account", kind: "string", about: "The account it was paid into, to add the income to Money too"},
				{name: "note", kind: "string", about: "Interim or final, per-share amount"},
			},
			run: toolAddDividend,
		},
	)
}

func toolAddDividend(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	amount, err := paise(args, "amount")
	if err != nil {
		return nil, err
	}
	tds, err := paise(args, "tds")
	if err != nil {
		return nil, err
	}
	in := dividendIn{ReceivedOn: argString(args, "received_on"), Amount: amount, TDS: tds, Note: argString(args, "note"), By: c.name}
	in.Symbol = argString(args, "symbol")
	if name := argString(args, "account"); name != "" {
		lk, err := a.lookups(ctx, c.uid)
		if err != nil {
			return nil, err
		}
		acc, err := lk.account(name)
		if err != nil {
			return nil, err
		}
		in.AccountID = acc.ID
	}
	if _, err := a.addDividend(ctx, c.uid, in); err != nil {
		return nil, toolErr(err)
	}
	d, err := a.loadDividends(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	last := d.Dividends[0]
	for _, x := range d.Dividends {
		if x.Asset.Symbol == strings.ToUpper(in.Symbol) && x.ReceivedOn == in.ReceivedOn {
			last = x
			break
		}
	}
	out := map[string]any{"saved": last.ID, "stock": last.Asset.label(), "amount": rupees(last.Amount), "toPurifyNow": rupees(d.ToPurify)}
	if last.Purify != nil {
		out["purifyThisOne"], out["purifyPercent"] = rupees(*last.Purify), last.PurifyPct
	} else {
		out["purifyThisOne"] = "Not known yet: Kosh has no figures for this company. submit_fundamentals sends them."
	}
	return out, nil
}

func holdingForAgent(h holding) map[string]any {
	m := map[string]any{"assetId": h.ID, "symbol": h.Symbol, "name": h.Name, "isin": h.ISIN, "kind": h.Kind, "heldAt": h.Broker,
		"units": h.Qty, "cost": rupees(h.Cost), "value": nil, "pricedOn": h.PricedOn}
	if h.Broker == brokerOwn {
		m["heldAt"] = "noted in Kosh"
	}
	if h.Value != nil {
		m["value"] = rupees(*h.Value)
	}
	if h.Shariah != nil {
		m["shariah"] = h.Shariah
	}
	return m
}

func toolListHoldings(ctx context.Context, a *api, c agentCaller, _ map[string]any) (any, error) {
	list, err := a.loadHoldings(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	watch, err := a.loadWatch(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	syncs, err := a.brokerSyncs(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	if err := a.briefShariah(ctx, c.uid, list, watch); err != nil {
		return nil, err
	}
	holdings := []map[string]any{}
	for _, h := range list {
		holdings = append(holdings, holdingForAgent(h))
	}
	watching := []map[string]any{}
	for _, x := range watch {
		watching = append(watching, map[string]any{"assetId": x.ID, "symbol": x.Symbol, "name": x.Name, "isin": x.ISIN, "kind": x.Kind, "note": x.Note,
			"price": x.Price, "priceOn": x.PriceOn, "shariah": x.Shariah})
	}
	t := totalHoldings(list)
	out := map[string]any{"currency": "INR, amounts in rupees", "holdings": holdings, "watching": watching,
		"totals": map[string]any{"count": t.Count, "cost": rupees(t.Cost), "value": rupees(t.Value), "withoutPrice": t.Unpriced},
		"note": "Value is units × the last price Kosh has; holdings without a price count at cost in the total. Zerodha holdings are as of the last sync, which only the owner can start. " +
			"shariah is Kosh's verdict (TASIS by default: halal, not_halal, doubtful or unknown) and why; get_stock has the numbers behind it."}
	if s, ok := syncs[brokerZerodha]; ok {
		out["zerodhaSyncedAt"] = s.SyncedAt
	}
	return out, nil
}

func toolWatchStock(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	ref := assetRef{ISIN: argString(args, "isin"), Symbol: argString(args, "symbol"), Name: argString(args, "name"), Kind: argString(args, "kind")}
	if argBool(args, "remove") {
		if err := ref.clean(); err != nil {
			return nil, errTool(err.Error())
		}
		watch, err := a.loadWatch(ctx, c.uid)
		if err != nil {
			return nil, err
		}
		for _, x := range watch {
			if (ref.ISIN != "" && x.ISIN != nil && *x.ISIN == ref.ISIN) || (ref.Symbol != "" && x.Symbol == ref.Symbol) || (ref.Symbol == "" && ref.ISIN == "" && strings.EqualFold(x.Name, ref.Name)) {
				if err := a.call(ctx, a.removeWatch, "DELETE", "/api/invest/watch/x", c.uid, nil, x.ID, nil); err != nil {
					return nil, err
				}
				return map[string]any{"removed": x.label()}, nil
			}
		}
		return nil, errTool("That isn't on their watchlist")
	}
	body := map[string]any{"isin": ref.ISIN, "symbol": ref.Symbol, "name": ref.Name, "kind": ref.Kind, "note": argString(args, "note")}
	var out map[string]int64
	if err := a.call(ctx, a.addWatch, "POST", "/api/invest/watch", c.uid, body, 0, &out); err != nil {
		return nil, err
	}
	return map[string]any{"watching": cmpOr(ref.Symbol, cmpOr(ref.Name, ref.ISIN)), "assetId": out["assetId"]}, nil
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
		"holdings": map[string]any{"count": s.Holdings.Count, "cost": r(s.Holdings.Cost), "value": r(s.Holdings.Value), "withoutPrice": s.Holdings.Unpriced,
			"halal": s.Holdings.Halal, "notHalalOrDoubtful": s.Holdings.Flagged, "more": "list_holdings for each one"},
		"purification": map[string]any{"toGiveAway": r(s.Purify.ToPurify), "owedOnDividends": r(s.Purify.Owed), "given": r(s.Purify.Given),
			"dividendsThisFinancialYear": r(s.Purify.ThisYear), "dividendsWithoutAPercentage": s.Purify.UnknownCount,
			"note": "Each dividend's share from income that isn't permissible, by its company's figures; add_dividend records one."},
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
