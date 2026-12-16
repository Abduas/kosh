package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// Invest, part one (docs/plans/invest.md, phase 1): how much they can put
// away each month and where it goes, their physical gold and silver, and
// zakat. Everything here is worked out from their own records; nothing is
// fetched from markets yet, so metal rates are entered by them or an agent.
//
// Amounts are paise like the rest of the app; metal weights are milligrams,
// and fineness is parts per thousand (999 for 24K, 916 for 22K, 750 for 18K,
// 925 for sterling silver).

const (
	nisabGoldMg   = 87_480  // 87.48 g of gold
	nisabSilverMg = 612_360 // 612.36 g of silver
	lunarYearDays = 354
	zakatRateBP   = 250 // 2.5%, in basis points
)

type investBucket struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Percent int64  `json:"percent"`
}

var defaultBuckets = []investBucket{
	{"funds", "Shariah funds", 50},
	{"stocks", "Halal stocks", 20},
	{"gold", "Gold", 20},
	{"goals", "Goals", 10},
}

type investPlan struct {
	EmergencyMonths    int64          `json:"emergencyMonths"`
	EmergencyAccountID *int64         `json:"emergencyAccountId"`
	Buckets            []investBucket `json:"buckets"`
	ZakatOn            *string        `json:"zakatOn"`    // next zakat day, YYYY-MM-DD
	Nisab              string         `json:"nisab"`      // silver or gold
	StockZakat         string         `json:"stockZakat"` // market (full value) or zakatable (the company's zakatable share)
}

type investGoal struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Target   int64   `json:"target"`
	TargetOn *string `json:"targetOn"`
	Saved    int64   `json:"saved"`
	Archived bool    `json:"archived"`
	// Worked out: what to set aside each month to reach it in time.
	Monthly *int64 `json:"monthly"`
}

type investMetal struct {
	ID        int64   `json:"id"`
	Metal     string  `json:"metal"` // gold or silver
	Name      string  `json:"name"`
	WeightMg  int64   `json:"weightMg"`
	Fineness  int64   `json:"fineness"`
	BoughtOn  *string `json:"boughtOn"`
	Cost      int64   `json:"cost"` // what they paid, making charges included
	SoldOn    *string `json:"soldOn"`
	Note      string  `json:"note"`
	CreatedAt string  `json:"createdAt"`
	// Worked out from the latest rate, when there is one.
	Value *int64 `json:"value"`
}

type metalRate struct {
	Metal   string `json:"metal"`
	PerGram int64  `json:"perGram"` // paise per gram of 999
	OnDate  string `json:"onDate"`
	Source  string `json:"source"`
	DaysOld int64  `json:"daysOld"`
}

// ---- Plan ----

func (a *api) loadInvestPlan(ctx context.Context, uid int64) (investPlan, error) {
	p := investPlan{EmergencyMonths: 6, Buckets: defaultBuckets, Nisab: "silver", StockZakat: "market"}
	var buckets string
	err := a.db.QueryRowContext(ctx, `SELECT emergency_months, emergency_account_id, buckets, zakat_on, nisab, stock_zakat FROM invest_plans WHERE user_id = ?`, uid).
		Scan(&p.EmergencyMonths, &p.EmergencyAccountID, &buckets, &p.ZakatOn, &p.Nisab, &p.StockZakat)
	if err == sql.ErrNoRows {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	var list []investBucket
	if json.Unmarshal([]byte(buckets), &list) == nil && len(list) > 0 {
		p.Buckets = list
	}
	return p, nil
}

func checkBuckets(list []investBucket) error {
	if len(list) == 0 || len(list) > 8 {
		return errValidation("Use 1 to 8 parts")
	}
	var sum int64
	seen := map[string]bool{}
	for i := range list {
		name, err := cleanName(list[i].Name, "Each part's name", 30)
		if err != nil {
			return err
		}
		list[i].Name = name
		if list[i].Key == "" {
			list[i].Key = strings.ToLower(strings.Join(strings.Fields(name), "-"))
		}
		if seen[list[i].Key] {
			return errValidation("Two parts have the same name")
		}
		seen[list[i].Key] = true
		if list[i].Percent < 0 || list[i].Percent > 100 {
			return errValidation("Each part is 0 to 100%")
		}
		sum += list[i].Percent
	}
	if sum != 100 {
		return errValidation(fmt.Sprintf("The parts add up to %d%%; make them 100%%", sum))
	}
	return nil
}

// PUT /api/invest/plan: change any of the plan's settings. A field left out
// stays; emergencyAccountId and zakatOn can be set to null.
func (a *api) saveInvestPlan(w http.ResponseWriter, r *http.Request, uid int64) {
	var in map[string]json.RawMessage
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	p, err := a.loadInvestPlan(ctx, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	bad := func(msg string) { respondErr(w, errValidation(msg)) }
	if raw, ok := in["emergencyMonths"]; ok {
		if json.Unmarshal(raw, &p.EmergencyMonths) != nil || p.EmergencyMonths < 0 || p.EmergencyMonths > 24 {
			bad("Keep 0 to 24 months of spending for emergencies")
			return
		}
	}
	if raw, ok := in["emergencyAccountId"]; ok {
		var id *int64
		if json.Unmarshal(raw, &id) != nil || (id != nil && !a.ownsAccount(ctx, uid, *id)) {
			bad("Pick the account your emergency fund is in")
			return
		}
		p.EmergencyAccountID = id
	}
	if raw, ok := in["buckets"]; ok {
		var list []investBucket
		if json.Unmarshal(raw, &list) != nil {
			bad("Parts are a list")
			return
		}
		if err := checkBuckets(list); err != nil {
			respondErr(w, err)
			return
		}
		p.Buckets = list
	}
	if raw, ok := in["zakatOn"]; ok {
		var d *string
		if json.Unmarshal(raw, &d) != nil {
			bad("Pick your zakat date")
			return
		}
		if d != nil {
			if _, err := time.Parse(dateLayout, *d); err != nil {
				bad("Pick your zakat date")
				return
			}
		}
		p.ZakatOn = d
	}
	if raw, ok := in["nisab"]; ok {
		if json.Unmarshal(raw, &p.Nisab) != nil || (p.Nisab != "silver" && p.Nisab != "gold") {
			bad("Nisab is by silver or gold")
			return
		}
	}
	if raw, ok := in["stockZakat"]; ok {
		if json.Unmarshal(raw, &p.StockZakat) != nil || (p.StockZakat != "market" && p.StockZakat != "zakatable") {
			bad("Pick how shares count for zakat")
			return
		}
	}
	buckets, _ := json.Marshal(p.Buckets)
	if _, err := a.db.ExecContext(ctx, `INSERT INTO invest_plans (user_id, emergency_months, emergency_account_id, buckets, zakat_on, nisab, stock_zakat, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET emergency_months = excluded.emergency_months, emergency_account_id = excluded.emergency_account_id,
			buckets = excluded.buckets, zakat_on = excluded.zakat_on, nisab = excluded.nisab, stock_zakat = excluded.stock_zakat, updated_at = excluded.updated_at`,
		uid, p.EmergencyMonths, p.EmergencyAccountID, string(buckets), p.ZakatOn, p.Nisab, p.StockZakat, time.Now().UTC().Format(timeLayout)); err != nil {
		serverError(w, err)
		return
	}
	a.getInvest(w, r, uid)
}

// ---- Months ----

type monthTotal struct {
	From, To      string
	Complete      bool
	Income, Spent int64
}

// monthTotals is income and spending for the current month and the n-1
// before it, newest first, using their month start day.
func (a *api) monthTotals(ctx context.Context, uid int64, n int) ([]monthTotal, error) {
	u, err := a.loadUser(ctx, uid)
	if err != nil {
		return nil, err
	}
	var prefs struct {
		MonthStart int `json:"monthStart"`
	}
	json.Unmarshal(u.Prefs, &prefs)
	start := max(prefs.MonthStart, 1)
	now := reminderToday()
	from := time.Date(now.Year(), now.Month(), start, 0, 0, 0, 0, time.UTC)
	if now.Day() < start {
		from = from.AddDate(0, -1, 0)
	}
	out := make([]monthTotal, 0, n)
	for i := range n {
		f := from.AddDate(0, -i, 0)
		t := f.AddDate(0, 1, -1)
		var res struct {
			Totals map[string]int64 `json:"totals"`
		}
		q := "/api/insights?from=" + f.Format(dateLayout) + "&to=" + t.Format(dateLayout)
		if err := a.call(ctx, a.insights, http.MethodGet, q, uid, nil, 0, &res); err != nil {
			return nil, err
		}
		out = append(out, monthTotal{From: f.Format(dateLayout), To: t.Format(dateLayout), Complete: i > 0,
			Income: res.Totals["income"], Spent: res.Totals["expense"]})
	}
	return out, nil
}

// ---- Rates ----

func (a *api) latestRates(ctx context.Context, uid int64) (map[string]metalRate, error) {
	out := map[string]metalRate{}
	rows, err := a.db.QueryContext(ctx, `SELECT metal, per_gram, on_date, source FROM invest_rates r
		WHERE user_id = ? AND on_date = (SELECT MAX(on_date) FROM invest_rates WHERE user_id = r.user_id AND metal = r.metal)`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	today := reminderToday()
	for rows.Next() {
		var x metalRate
		if err := rows.Scan(&x.Metal, &x.PerGram, &x.OnDate, &x.Source); err != nil {
			return nil, err
		}
		if d, err := time.Parse(dateLayout, x.OnDate); err == nil {
			x.DaysOld = int64(today.Sub(d).Hours() / 24)
		}
		out[x.Metal] = x
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// IBJA's rate from the invest-market job, when it's newer than theirs.
	rows, err = a.db.QueryContext(ctx, `SELECT metal, per_gram, on_date, source FROM invest_market_rates r
		WHERE on_date = (SELECT MAX(on_date) FROM invest_market_rates WHERE metal = r.metal)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x metalRate
		if err := rows.Scan(&x.Metal, &x.PerGram, &x.OnDate, &x.Source); err != nil {
			return nil, err
		}
		if own, ok := out[x.Metal]; ok && own.OnDate >= x.OnDate {
			continue
		}
		x.Source = "IBJA, 999 without GST"
		if d, err := time.Parse(dateLayout, x.OnDate); err == nil {
			x.DaysOld = int64(today.Sub(d).Hours() / 24)
		}
		out[x.Metal] = x
	}
	return out, rows.Err()
}

// PUT /api/invest/rates: today's (or a given day's) price per gram of pure
// (999) gold or silver.
func (a *api) saveMetalRate(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Metal   string `json:"metal"`
		PerGram int64  `json:"perGram"`
		OnDate  string `json:"onDate"`
		Source  string `json:"source"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Metal != "gold" && in.Metal != "silver" {
		respondErr(w, errValidation("Gold or silver?"))
		return
	}
	// Guard against a rate for 10 g or for 22K typed as per gram of 24K.
	lo, hi := int64(1_000_00), int64(100_000_00)
	if in.Metal == "silver" {
		lo, hi = 10_00, 2_000_00
	}
	if in.PerGram < lo || in.PerGram > hi {
		respondErr(w, errValidation(fmt.Sprintf("That doesn't look like a price for 1 gram of %s; Kosh expects ₹%d to ₹%d", in.Metal, lo/100, hi/100)))
		return
	}
	if in.OnDate == "" {
		in.OnDate = todayStr()
	}
	if d, err := time.Parse(dateLayout, in.OnDate); err != nil || d.After(reminderToday()) {
		respondErr(w, errValidation("Pick the day of this rate"))
		return
	}
	in.Source = truncateRunes(strings.TrimSpace(in.Source), 200)
	if _, err := a.db.ExecContext(r.Context(), `INSERT INTO invest_rates (user_id, metal, on_date, per_gram, source) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (user_id, metal, on_date) DO UPDATE SET per_gram = excluded.per_gram, source = excluded.source`,
		uid, in.Metal, in.OnDate, in.PerGram, in.Source); err != nil {
		serverError(w, err)
		return
	}
	a.getInvest(w, r, uid)
}

// metalValue is the worth of a piece's pure metal at a 999 rate.
func metalValue(weightMg, fineness, perGram int64) int64 {
	return int64(math.Round(float64(weightMg) / 1000 * float64(fineness) / 999 * float64(perGram)))
}

// ---- Gold and silver ----

func (a *api) loadMetals(ctx context.Context, uid int64, onlyID int64) ([]investMetal, error) {
	q := `SELECT id, metal, name, weight_mg, fineness, bought_on, cost, sold_on, note, created_at FROM invest_metals WHERE user_id = ?`
	args := []any{uid}
	if onlyID != 0 {
		q += ` AND id = ?`
		args = append(args, onlyID)
	}
	rows, err := a.db.QueryContext(ctx, q+` ORDER BY sold_on IS NOT NULL, COALESCE(bought_on, created_at) DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []investMetal{}
	for rows.Next() {
		var x investMetal
		if err := rows.Scan(&x.ID, &x.Metal, &x.Name, &x.WeightMg, &x.Fineness, &x.BoughtOn, &x.Cost, &x.SoldOn, &x.Note, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

var finenessOK = map[string][]int64{
	"gold":   {999, 995, 916, 875, 833, 750, 585, 375},
	"silver": {999, 958, 925, 900, 800},
}

type metalIn struct {
	Metal    string   `json:"metal"`
	Name     string   `json:"name"`
	Grams    *float64 `json:"grams"`
	Fineness *int64   `json:"fineness"`
	BoughtOn *string  `json:"boughtOn"`
	Cost     *int64   `json:"cost"`
	SoldOn   *string  `json:"soldOn"`
	Note     *string  `json:"note"`
}

func checkMetal(x *investMetal) error {
	if x.Metal != "gold" && x.Metal != "silver" {
		return errValidation("Gold or silver?")
	}
	name, err := cleanName(x.Name, "Name", 60)
	if err != nil {
		return err
	}
	x.Name = name
	if x.WeightMg <= 0 || x.WeightMg > 100_000_000 {
		return errValidation("Enter its weight in grams")
	}
	ok := false
	for _, f := range finenessOK[x.Metal] {
		ok = ok || f == x.Fineness
	}
	if !ok {
		return errValidation("Pick its purity")
	}
	if x.Cost < 0 || x.Cost > maxAmount {
		return errValidation("Enter what you paid")
	}
	for _, d := range []*string{x.BoughtOn, x.SoldOn} {
		if d != nil {
			if _, err := time.Parse(dateLayout, *d); err != nil {
				return errValidation("Pick a date")
			}
		}
	}
	x.Note = truncateRunes(strings.TrimSpace(x.Note), 280)
	return nil
}

func (in metalIn) apply(x *investMetal) {
	if in.Metal != "" {
		x.Metal = in.Metal
	}
	if in.Name != "" {
		x.Name = in.Name
	}
	if in.Grams != nil {
		x.WeightMg = int64(math.Round(*in.Grams * 1000))
	}
	if in.Fineness != nil {
		x.Fineness = *in.Fineness
	}
	if in.BoughtOn != nil {
		x.BoughtOn = nilIfEmpty(*in.BoughtOn)
	}
	if in.Cost != nil {
		x.Cost = *in.Cost
	}
	if in.SoldOn != nil {
		x.SoldOn = nilIfEmpty(*in.SoldOn)
	}
	if in.Note != nil {
		x.Note = *in.Note
	}
}

func nilIfEmpty(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

// POST /api/invest/metals
func (a *api) createMetal(w http.ResponseWriter, r *http.Request, uid int64) {
	var in metalIn
	if !readJSON(w, r, &in) {
		return
	}
	x := investMetal{Fineness: 999}
	if in.Metal == "gold" {
		x.Fineness = 916 // most jewellery
	}
	in.apply(&x)
	if x.Name == "" {
		x.Name = map[string]string{"gold": "Gold", "silver": "Silver"}[x.Metal]
	}
	if err := checkMetal(&x); err != nil {
		respondErr(w, err)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO invest_metals (user_id, metal, name, weight_mg, fineness, bought_on, cost, sold_on, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, uid, x.Metal, x.Name, x.WeightMg, x.Fineness, x.BoughtOn, x.Cost, x.SoldOn, x.Note)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	a.sendMetal(w, r, uid, id, http.StatusCreated)
}

// PATCH /api/invest/metals/{id}: change it, or mark it sold (soldOn).
func (a *api) updateMetal(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var in metalIn
	if !readJSON(w, r, &in) {
		return
	}
	list, err := a.loadMetals(r.Context(), uid, id)
	if err != nil {
		serverError(w, err)
		return
	}
	if len(list) == 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	x := list[0]
	in.apply(&x)
	if err := checkMetal(&x); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE invest_metals SET metal = ?, name = ?, weight_mg = ?, fineness = ?, bought_on = ?, cost = ?, sold_on = ?, note = ?
		WHERE id = ? AND user_id = ?`, x.Metal, x.Name, x.WeightMg, x.Fineness, x.BoughtOn, x.Cost, x.SoldOn, x.Note, id, uid); err != nil {
		serverError(w, err)
		return
	}
	a.sendMetal(w, r, uid, id, http.StatusOK)
}

func (a *api) sendMetal(w http.ResponseWriter, r *http.Request, uid, id int64, status int) {
	list, err := a.loadMetals(r.Context(), uid, id)
	if err != nil || len(list) == 0 {
		serverError(w, fmt.Errorf("metal %d: %v", id, err))
		return
	}
	rates, err := a.latestRates(r.Context(), uid)
	if err != nil {
		serverError(w, err)
		return
	}
	x := list[0]
	if rate, ok := rates[x.Metal]; ok {
		v := metalValue(x.WeightMg, x.Fineness, rate.PerGram)
		x.Value = &v
	}
	writeJSON(w, status, x)
}

// DELETE /api/invest/metals/{id}
func (a *api) deleteMetal(w http.ResponseWriter, r *http.Request, uid int64) {
	a.deleteOwned(w, r, uid, "invest_metals")
}

// ---- Goals ----

func (a *api) loadGoals(ctx context.Context, uid int64, onlyID int64) ([]investGoal, error) {
	q := `SELECT id, name, target, target_on, saved, archived FROM invest_goals WHERE user_id = ?`
	args := []any{uid}
	if onlyID != 0 {
		q += ` AND id = ?`
		args = append(args, onlyID)
	}
	rows, err := a.db.QueryContext(ctx, q+` ORDER BY archived, COALESCE(target_on, '9999'), id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []investGoal{}
	today := reminderToday()
	for rows.Next() {
		var g investGoal
		if err := rows.Scan(&g.ID, &g.Name, &g.Target, &g.TargetOn, &g.Saved, &g.Archived); err != nil {
			return nil, err
		}
		if left := g.Target - g.Saved; g.TargetOn != nil && left > 0 && !g.Archived {
			if d, err := time.Parse(dateLayout, *g.TargetOn); err == nil {
				months := (d.Year()-today.Year())*12 + int(d.Month()-today.Month())
				m := left / int64(max(months, 1))
				g.Monthly = &m
			}
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

type goalIn struct {
	Name     *string `json:"name"`
	Target   *int64  `json:"target"`
	TargetOn *string `json:"targetOn"`
	Saved    *int64  `json:"saved"`
	Archived *bool   `json:"archived"`
}

func (in goalIn) apply(g *investGoal) error {
	if in.Name != nil {
		g.Name = *in.Name
	}
	if in.Target != nil {
		g.Target = *in.Target
	}
	if in.TargetOn != nil {
		g.TargetOn = nilIfEmpty(*in.TargetOn)
	}
	if in.Saved != nil {
		g.Saved = *in.Saved
	}
	if in.Archived != nil {
		g.Archived = *in.Archived
	}
	name, err := cleanName(g.Name, "Name", 60)
	if err != nil {
		return err
	}
	g.Name = name
	if g.Target <= 0 || g.Target > maxAmount {
		return errValidation("Enter how much you need")
	}
	if g.Saved < 0 || g.Saved > maxAmount {
		return errValidation("Enter how much you've saved")
	}
	if g.TargetOn != nil {
		if _, err := time.Parse(dateLayout, *g.TargetOn); err != nil {
			return errValidation("Pick when you need it")
		}
	}
	return nil
}

// POST /api/invest/goals
func (a *api) createGoal(w http.ResponseWriter, r *http.Request, uid int64) {
	var in goalIn
	if !readJSON(w, r, &in) {
		return
	}
	var g investGoal
	if err := in.apply(&g); err != nil {
		respondErr(w, err)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO invest_goals (user_id, name, target, target_on, saved, archived) VALUES (?, ?, ?, ?, ?, ?)`,
		uid, g.Name, g.Target, g.TargetOn, g.Saved, g.Archived)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	a.sendGoal(w, r, uid, id, http.StatusCreated)
}

// PATCH /api/invest/goals/{id}
func (a *api) updateGoal(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var in goalIn
	if !readJSON(w, r, &in) {
		return
	}
	list, err := a.loadGoals(r.Context(), uid, id)
	if err != nil {
		serverError(w, err)
		return
	}
	if len(list) == 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	g := list[0]
	if err := in.apply(&g); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE invest_goals SET name = ?, target = ?, target_on = ?, saved = ?, archived = ? WHERE id = ? AND user_id = ?`,
		g.Name, g.Target, g.TargetOn, g.Saved, g.Archived, id, uid); err != nil {
		serverError(w, err)
		return
	}
	a.sendGoal(w, r, uid, id, http.StatusOK)
}

func (a *api) sendGoal(w http.ResponseWriter, r *http.Request, uid, id int64, status int) {
	list, err := a.loadGoals(r.Context(), uid, id)
	if err != nil || len(list) == 0 {
		serverError(w, fmt.Errorf("goal %d: %v", id, err))
		return
	}
	writeJSON(w, status, list[0])
}

// DELETE /api/invest/goals/{id}
func (a *api) deleteGoal(w http.ResponseWriter, r *http.Request, uid int64) {
	a.deleteOwned(w, r, uid, "invest_goals")
}

func (a *api) deleteOwned(w http.ResponseWriter, r *http.Request, uid int64, table string) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	res, err := a.db.ExecContext(r.Context(), `DELETE FROM `+table+` WHERE id = ? AND user_id = ?`, id, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
