package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"time"
)

// The Invest page in one answer: what they can put away this month and
// how to split it, the emergency fund, goals, gold and silver, and zakat.

type zakatLine struct {
	Label  string `json:"label"`
	Amount int64  `json:"amount"`
	Kind   string `json:"kind"` // asset or debt
	Note   string `json:"note,omitempty"`
}

type zakatSummary struct {
	DueOn       *string     `json:"dueOn"`
	DaysLeft    *int64      `json:"daysLeft"`
	NisabBasis  string      `json:"nisabBasis"`
	Nisab       *int64      `json:"nisab"`
	RateMissing []string    `json:"rateMissing"`
	Lines       []zakatLine `json:"lines"`
	Assets      int64       `json:"assets"`
	Debts       int64       `json:"debts"`
	Net         int64       `json:"net"`
	AboveNisab  *bool       `json:"aboveNisab"`
	Zakat       int64       `json:"zakat"`
	Paid        []zakatPaid `json:"paid"`
	Note        string      `json:"note"`
}

type zakatPaid struct {
	ID     int64       `json:"id"`
	DueOn  string      `json:"dueOn"`
	Amount int64       `json:"amount"`
	PaidOn string      `json:"paidOn"`
	TxID   *int64      `json:"transactionId"`
	Net    int64       `json:"net"`
	Nisab  *int64      `json:"nisab"`
	Lines  []zakatLine `json:"lines"`
}

type investSplit struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Percent int64  `json:"percent"`
	Amount  int64  `json:"amount"`
}

type investSummary struct {
	Today     string         `json:"today"`
	Plan      investPlan     `json:"plan"`
	Months    []any          `json:"months"`
	Average   map[string]any `json:"average"`
	CanInvest int64          `json:"canInvest"`
	Emergency map[string]any `json:"emergency"`
	Split     []investSplit  `json:"split"`
	Goals     []investGoal   `json:"goals"`
	Metals    []investMetal  `json:"metals"`
	Rates     map[string]any `json:"rates"`
	Holdings  holdingTotals  `json:"holdings"`
	Zakat     zakatSummary   `json:"zakat"`
	Purify    purifySummary  `json:"purify"`
}

// purifySummary is the dividends' part, for the Invest tab.
type purifySummary struct {
	ToPurify     int64 `json:"toPurify"`
	Owed         int64 `json:"owed"`
	Given        int64 `json:"given"`
	UnknownCount int   `json:"unknownCount"`
	ThisYear     int64 `json:"thisYear"`
	Count        int   `json:"count"`
}

// GET /api/invest
func (a *api) getInvest(w http.ResponseWriter, r *http.Request, uid int64) {
	out, err := a.investSummary(r.Context(), uid)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// zakatableValue counts each share at its company's zakatable assets per
// share (cash and bank, receivables, inventories and interest-bearing
// investments over shares outstanding), from the latest figures. Funds, and
// stocks without figures that say all of that, count at market value.
//
// Each holding can say how it's held: "long" (the zakatable share) or
// "trade" (bought to sell, so its full value); otherwise the plan decides.
func (a *api) zakatableValue(ctx context.Context, uid int64, holdings []holding, planDefault string) (total int64, used, wanted int, err error) {
	prefs, err := a.zakatPrefs(ctx, uid)
	if err != nil {
		return 0, 0, 0, err
	}
	var ids []int64
	for _, h := range holdings {
		if h.Kind == "stock" {
			ids = append(ids, h.ID)
		}
	}
	figs, err := a.latestFigures(ctx, uid, ids)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, h := range holdings {
		share := h.Kind == "stock" && (prefs[h.ID] == zakatLong || (prefs[h.ID] == "" && planDefault == "zakatable"))
		if share {
			wanted++
		}
		f := figs[h.ID]
		if !share || f == nil || !f.Figures.has("inventories") || f.Figures.v("shares_outstanding") <= 0 {
			total += worth(h)
			continue
		}
		x := f.Figures
		perShare := float64(x.v("cash_and_bank")+x.v("receivables")+x.v("inventories")+x.v("interest_bearing_investments")) / float64(x.v("shares_outstanding"))
		total += int64(math.Round(perShare * h.Qty))
		used++
	}
	return total, used, wanted, nil
}

const (
	zakatLong  = "long"  // held long term: the zakatable share
	zakatTrade = "trade" // bought to sell: full value
)

func (a *api) zakatPrefs(ctx context.Context, uid int64) (map[int64]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT asset_id, zakat FROM invest_asset_prefs WHERE user_id = ? AND zakat != ''`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var z string
		if err := rows.Scan(&id, &z); err != nil {
			return nil, err
		}
		out[id] = z
	}
	return out, rows.Err()
}

// PUT /api/invest/assets/{id}/zakat {zakat: "" | "long" | "trade"}
func (a *api) setAssetZakat(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var in struct {
		Zakat string `json:"zakat"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Zakat != "" && in.Zakat != zakatLong && in.Zakat != zakatTrade {
		respondErr(w, errValidation("Choose long, trade, or nothing for the plan's choice"))
		return
	}
	ctx := r.Context()
	if _, err := a.loadAsset(ctx, id); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(ctx, `INSERT INTO invest_asset_prefs (user_id, asset_id, zakat) VALUES (?, ?, ?)
		ON CONFLICT (user_id, asset_id) DO UPDATE SET zakat = excluded.zakat`, uid, id, in.Zakat); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"zakat": in.Zakat})
}

func (a *api) investSummary(ctx context.Context, uid int64) (investSummary, error) {
	out := investSummary{Today: todayStr(), Months: []any{}, Split: []investSplit{}, Rates: map[string]any{"gold": nil, "silver": nil}}
	plan, err := a.loadInvestPlan(ctx, uid)
	if err != nil {
		return out, err
	}
	out.Plan = plan

	// What they've been able to save: the average of the last five
	// complete months. The current month is shown but not counted.
	months, err := a.monthTotals(ctx, uid, 6)
	if err != nil {
		return out, err
	}
	var in, spent, n int64
	for _, m := range months {
		out.Months = append(out.Months, map[string]any{"from": m.From, "to": m.To, "complete": m.Complete,
			"income": m.Income, "spent": m.Spent, "saved": m.Income - m.Spent})
		if m.Complete && (m.Income != 0 || m.Spent != 0) {
			in, spent, n = in+m.Income, spent+m.Spent, n+1
		}
	}
	var avgSpent int64
	if n > 0 {
		avgSpent = spent / n
		out.Average = map[string]any{"months": n, "income": in / n, "spent": avgSpent, "saved": (in - spent) / n}
		out.CanInvest = max((in-spent)/n, 0)
	}

	accounts, err := a.loadAccounts(ctx, uid, 0)
	if err != nil {
		return out, err
	}

	// Emergency fund first, until it's full.
	em := map[string]any{"months": plan.EmergencyMonths, "target": avgSpent * plan.EmergencyMonths, "have": nil, "short": nil, "account": nil}
	var short int64
	if plan.EmergencyAccountID != nil {
		for _, x := range accounts {
			if x.ID == *plan.EmergencyAccountID {
				short = max(avgSpent*plan.EmergencyMonths-x.Balance, 0)
				em["have"], em["short"], em["account"] = x.Balance, short, map[string]any{"id": x.ID, "name": x.Name}
			}
		}
	}
	out.Emergency = em
	rest := out.CanInvest
	if short > 0 && rest > 0 {
		e := min(short, rest)
		out.Split = append(out.Split, investSplit{Key: "emergency", Name: "Emergency fund", Amount: e})
		rest -= e
	}
	var given int64
	for i, b := range plan.Buckets {
		amt := rest * b.Percent / 100
		if i == len(plan.Buckets)-1 {
			amt = rest - given // the last part takes what rounding left
		}
		given += amt
		out.Split = append(out.Split, investSplit{Key: b.Key, Name: b.Name, Percent: b.Percent, Amount: amt})
	}

	if out.Goals, err = a.loadGoals(ctx, uid, 0); err != nil {
		return out, err
	}
	rates, err := a.latestRates(ctx, uid)
	if err != nil {
		return out, err
	}
	for k, v := range rates {
		out.Rates[k] = v
	}
	if out.Metals, err = a.loadMetals(ctx, uid, 0); err != nil {
		return out, err
	}
	for i, x := range out.Metals {
		if rate, ok := rates[x.Metal]; ok {
			v := metalValue(x.WeightMg, x.Fineness, rate.PerGram)
			out.Metals[i].Value = &v
		}
	}

	holdings, err := a.loadHoldings(ctx, uid)
	if err != nil {
		return out, err
	}
	out.Holdings = totalHoldings(holdings)
	// Verdicts as the evening check last saved them.
	held := map[int64]bool{}
	for _, h := range holdings {
		held[h.ID] = true
	}
	rows, err := a.db.QueryContext(ctx, `SELECT asset_id, verdict FROM invest_screens WHERE user_id = ?`, uid)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var id int64
		var v string
		if err := rows.Scan(&id, &v); err != nil {
			rows.Close()
			return out, err
		}
		switch {
		case !held[id]:
		case v == verdictHalal:
			out.Holdings.Halal++
		case v == verdictNotHalal || v == verdictDoubtful:
			out.Holdings.Flagged++
		}
	}
	rows.Close()

	d, err := a.loadDividends(ctx, uid)
	if err != nil {
		return out, err
	}
	out.Purify = purifySummary{ToPurify: d.ToPurify, Owed: d.Owed, Given: d.Given, UnknownCount: d.UnknownCount, ThisYear: d.ThisYear, Count: len(d.Dividends)}

	out.Zakat, err = a.zakat(ctx, uid, plan, accounts, out.Metals, rates, holdings)
	return out, err
}

// zakat works out what's owed from their records: cash and bank balances,
// money lent that's coming back, gold and silver, less what they owe now.
func (a *api) zakat(ctx context.Context, uid int64, plan investPlan, accounts []account, metals []investMetal, rates map[string]metalRate, holdings []holding) (zakatSummary, error) {
	z := zakatSummary{NisabBasis: plan.Nisab, RateMissing: []string{}, Lines: []zakatLine{}, Paid: []zakatPaid{},
		Note: "By your records in Kosh: accounts at their balance, shares and funds at market value. Not a fatwa: ask a scholar you trust when unsure."}
	if plan.StockZakat == "zakatable" {
		z.Note = "By your records in Kosh: accounts at their balance, shares at their company's zakatable share where Kosh has its figures. Not a fatwa: ask a scholar you trust when unsure."
	}
	if plan.ZakatOn != nil {
		z.DueOn = plan.ZakatOn
		if d, err := time.Parse(dateLayout, *plan.ZakatOn); err == nil {
			left := int64(d.Sub(reminderToday()).Hours() / 24)
			z.DaysLeft = &left
		}
	}
	add := func(l zakatLine) {
		z.Lines = append(z.Lines, l)
		if l.Kind == "asset" {
			z.Assets += l.Amount
		} else {
			z.Debts += l.Amount
		}
	}

	for _, x := range accounts {
		if x.Archived || x.Balance == 0 {
			continue
		}
		if x.Balance > 0 && x.Kind != "card" {
			add(zakatLine{Label: x.Name, Amount: x.Balance, Kind: "asset"})
		} else if x.Balance < 0 {
			add(zakatLine{Label: x.Name, Amount: -x.Balance, Kind: "debt", Note: "Owed now"})
		}
	}

	people, err := a.loadPeople(ctx, uid, 0)
	if err != nil {
		return z, err
	}
	var lent, owe, lentN, oweN int64
	for _, p := range people {
		switch {
		case p.Balance > 0:
			lent, lentN = lent+p.Balance, lentN+1
		case p.Balance < 0:
			owe, oweN = owe-p.Balance, oweN+1
		}
	}
	if lent > 0 {
		add(zakatLine{Label: "Money lent", Amount: lent, Kind: "asset", Note: "From " + plural(lentN, "person", "people") + ", expected back"})
	}
	if owe > 0 {
		add(zakatLine{Label: "Money you owe", Amount: owe, Kind: "debt", Note: "To " + plural(oweN, "person", "people")})
	}

	interest, err := a.interestTotals(ctx, uid)
	if err != nil {
		return z, err
	}
	if interest.ToGive > 0 {
		add(zakatLine{Label: "Interest to give away", Amount: interest.ToGive, Kind: "debt", Note: "Not yours to keep"})
	}

	for _, metal := range []string{"gold", "silver"} {
		var weight, pure, value int64
		for _, x := range metals {
			if x.Metal == metal && x.SoldOn == nil {
				weight += x.WeightMg
				pure += x.WeightMg * x.Fineness / 1000
				if x.Value != nil {
					value += *x.Value
				}
			}
		}
		if weight == 0 {
			continue
		}
		label := map[string]string{"gold": "Gold", "silver": "Silver"}[metal]
		note := fmt.Sprintf("%s g, %s g of it pure", grams(weight), grams(pure))
		if _, ok := rates[metal]; !ok {
			z.RateMissing = append(z.RateMissing, metal)
			note += "; add today's rate to value it"
		}
		add(zakatLine{Label: label, Amount: value, Kind: "asset", Note: note})
	}

	if len(holdings) > 0 {
		t := totalHoldings(holdings)
		value, used, wanted, err := a.zakatableValue(ctx, uid, holdings, plan.StockZakat)
		if err != nil {
			return z, err
		}
		note := "At market value"
		switch {
		case wanted == 0:
		case used == 0:
			note = "At full market value: the zakatable share needs each company's figures with shares and inventories (your agent can send them)"
		case used == len(holdings):
			note = "At each company's zakatable share (its cash, receivables, inventories and deposits per share)"
		default:
			note = fmt.Sprintf("%d of %d at the company's zakatable share; the rest at market value", used, len(holdings))
			if wanted > used {
				note += fmt.Sprintf(" (%d wait for their company's figures)", wanted-used)
			}
		}
		if t.Unpriced > 0 {
			note += fmt.Sprintf("; %d without a price yet, counted at what you paid", t.Unpriced)
		}
		add(zakatLine{Label: "Shares and funds", Amount: value, Kind: "asset", Note: note})
	}

	z.Net = z.Assets - z.Debts
	basis, needMg := "silver", int64(nisabSilverMg)
	if plan.Nisab == "gold" {
		basis, needMg = "gold", nisabGoldMg
	}
	if rate, ok := rates[basis]; ok {
		nisab := metalValue(needMg, 999, rate.PerGram)
		above := z.Net >= nisab
		z.Nisab, z.AboveNisab = &nisab, &above
		if above {
			z.Zakat = z.Net * zakatRateBP / 10000
		}
	} else if !slices.Contains(z.RateMissing, basis) {
		z.RateMissing = append(z.RateMissing, basis)
	}

	rows, err := a.db.QueryContext(ctx, `SELECT id, due_on, amount, paid_on, transaction_id, net, nisab, lines FROM invest_zakat WHERE user_id = ? ORDER BY due_on DESC, id DESC LIMIT 10`, uid)
	if err != nil {
		return z, err
	}
	defer rows.Close()
	for rows.Next() {
		var p zakatPaid
		var lines string
		if err := rows.Scan(&p.ID, &p.DueOn, &p.Amount, &p.PaidOn, &p.TxID, &p.Net, &p.Nisab, &lines); err != nil {
			return z, err
		}
		json.Unmarshal([]byte(lines), &p.Lines)
		z.Paid = append(z.Paid, p)
	}
	return z, rows.Err()
}

// grams shows milligrams as grams, like 11.66.
func grams(mg int64) string {
	s := fmt.Sprintf("%.3f", float64(mg)/1000)
	for s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	if s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	return s
}

// POST /api/invest/zakat/pay: record zakat given, as an expense in the
// Zakat category, keep what it was worked out from, and move the zakat
// date on a lunar year.
func (a *api) payZakat(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Amount     int64  `json:"amount"`
		AccountID  int64  `json:"accountId"`
		Note       string `json:"note"`
		OccurredAt string `json:"occurredAt"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Amount <= 0 || in.Amount > maxAmount {
		respondErr(w, errValidation("Enter how much you gave"))
		return
	}
	if !a.ownsAccount(ctx, uid, in.AccountID) {
		respondErr(w, errValidation("Pick the account it was paid from"))
		return
	}
	at, err := time.Parse(localTimeLayout, in.OccurredAt)
	if err != nil {
		respondErr(w, errValidation("Pick when you gave it"))
		return
	}
	sum, err := a.investSummary(ctx, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	due := at.Format(dateLayout)
	if sum.Plan.ZakatOn != nil {
		due = *sum.Plan.ZakatOn
	}

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	cat, err := ensureRoleCategory(ctx, tx, uid, "zakat")
	if err != nil {
		serverError(w, err)
		return
	}
	note := truncateRunes(in.Note, 280)
	if note == "" {
		note = "Zakat"
	}
	res, err := insertTx(ctx, tx, uid, transaction{Kind: "expense", Amount: in.Amount, AccountID: in.AccountID, CategoryID: &cat, Note: note, OccurredAt: in.OccurredAt, Source: "manual"})
	if err != nil {
		serverError(w, err)
		return
	}
	txID, _ := res.LastInsertId()
	lines, _ := json.Marshal(sum.Zakat.Lines)
	if _, err := tx.ExecContext(ctx, `INSERT INTO invest_zakat (user_id, due_on, amount, paid_on, transaction_id, net, nisab, lines) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		uid, due, in.Amount, at.Format(dateLayout), txID, sum.Zakat.Net, sum.Zakat.Nisab, string(lines)); err != nil {
		serverError(w, err)
		return
	}
	// The next one is a lunar year after the day it was due, not the day it
	// was paid, so the date doesn't drift with late payments.
	if sum.Plan.ZakatOn != nil {
		if d, err := time.Parse(dateLayout, *sum.Plan.ZakatOn); err == nil && !at.Before(d.AddDate(0, 0, -60)) {
			if _, err := tx.ExecContext(ctx, `UPDATE invest_plans SET zakat_on = ? WHERE user_id = ?`, d.AddDate(0, 0, lunarYearDays).Format(dateLayout), uid); err != nil {
				serverError(w, err)
				return
			}
		}
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	a.getInvest(w, r, uid)
}

// ---- Reminders ----

// zakatReminders: a month before, a week before, and on the day (until
// it's paid or the date moves).
func (a *api) zakatReminders(ctx context.Context, uid int64, today time.Time) ([]rankedReminder, error) {
	plan, err := a.loadInvestPlan(ctx, uid)
	if err != nil || plan.ZakatOn == nil {
		return nil, err
	}
	d, err := time.Parse(dateLayout, *plan.ZakatOn)
	if err != nil {
		return nil, nil
	}
	days := int(d.Sub(today).Hours() / 24)
	if days > 30 {
		return nil, nil
	}
	sum, err := a.investSummary(ctx, uid)
	if err != nil {
		return nil, err
	}
	body := "Open Kosh to see what it comes to."
	if sum.Zakat.Zakat > 0 {
		body = fmt.Sprintf("About %s by your records. Open Kosh to check it.", formatRupees(sum.Zakat.Zakat))
	} else if len(sum.Zakat.RateMissing) > 0 {
		body = "Add today's gold and silver rates in Kosh to work it out."
	}
	bucket, title := "30", fmt.Sprintf("Zakat due in %d days", days)
	switch {
	case days <= 0:
		bucket, title = "due", "Zakat is due"
		if days < 0 {
			title = "Zakat was due on " + shortDate(*plan.ZakatOn)
		}
	case days <= 7:
		bucket = "7"
	}
	if days == 1 {
		title = "Zakat due tomorrow"
	}
	return []rankedReminder{{reminder: reminder{key: "zakat:" + *plan.ZakatOn + ":" + bucket, title: title, body: body, url: "/invest", on: *plan.ZakatOn}, days: days}}, nil
}

func formatRupees(paise int64) string {
	r := paise / 100
	s := fmt.Sprint(r)
	if len(s) <= 3 {
		return "₹" + s
	}
	head, tail := s[:len(s)-3], s[len(s)-3:]
	out := ""
	for len(head) > 2 {
		out = "," + head[len(head)-2:] + out
		head = head[:len(head)-2]
	}
	return "₹" + head + out + "," + tail
}

// ---- Routes ----

var investRoutes = append([]koshRoute{
	{"GET /api/invest", func(a *api) authedHandler { return a.getInvest }},
	{"PUT /api/invest/plan", func(a *api) authedHandler { return a.saveInvestPlan }},
	{"PUT /api/invest/rates", func(a *api) authedHandler { return a.saveMetalRate }},
	{"POST /api/invest/metals", func(a *api) authedHandler { return a.createMetal }},
	{"PATCH /api/invest/metals/{id}", func(a *api) authedHandler { return a.updateMetal }},
	{"DELETE /api/invest/metals/{id}", func(a *api) authedHandler { return a.deleteMetal }},
	{"POST /api/invest/goals", func(a *api) authedHandler { return a.createGoal }},
	{"PATCH /api/invest/goals/{id}", func(a *api) authedHandler { return a.updateGoal }},
	{"DELETE /api/invest/goals/{id}", func(a *api) authedHandler { return a.deleteGoal }},
	{"POST /api/invest/zakat/pay", func(a *api) authedHandler { return a.payZakat }},
	{"PUT /api/invest/assets/{id}/zakat", func(a *api) authedHandler { return a.setAssetZakat }},
}, append(append(append(holdingRoutes, screenRoutes...), researchRoutes...), dividendRoutes...)...)
