package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

// Shariah screening, and everything Kosh knows about one stock.
//
// Agents gather, Kosh decides. Figures from a company's accounts come in
// with a source for each one (submit_fundamentals), a review of its business
// with sources (submit_business_review), and the Nifty500 Shariah list from
// an agent or an upload. Kosh works out TASIS's and AAOIFI's ratios and a
// verdict, and always shows the numbers behind it. It's not a fatwa.
//
// TASIS (Nifty's Shariah indices, on annual consolidated figures):
// interest-bearing debt ≤ 25% of total assets; interest income, with returns
// from interest-bearing investments, ≤ 2.5% of total income; receivables
// plus cash and bank ≤ 90% of total assets. AAOIFI (Standard 21): debt and
// interest-bearing deposits each under 30% of market value, and income that
// isn't permissible under 5% of income.

const (
	verdictHalal    = "halal"
	verdictNotHalal = "not_halal"
	verdictDoubtful = "doubtful"
	verdictUnknown  = "unknown"
)

type fundField struct {
	key, label, about string
	shares, required  bool
}

var fundFields = []fundField{
	{key: "total_assets", label: "Total assets", required: true, about: "From the balance sheet"},
	{key: "interest_bearing_debt", label: "Interest-bearing debt", required: true,
		about: "Long-term and short-term borrowings, with current maturities of long-term debt. Leave lease liabilities out, or say in the note that they're in"},
	{key: "interest_income", label: "Interest income", required: true,
		about: "Interest income plus returns from interest-bearing investments (fixed deposits, bonds, debt funds), usually in the note on other income"},
	{key: "total_income", label: "Total income", required: true, about: "Revenue from operations plus other income"},
	{key: "receivables", label: "Receivables", required: true, about: "Trade receivables, current and non-current"},
	{key: "cash_and_bank", label: "Cash and bank balances", required: true, about: "Cash and cash equivalents plus other bank balances"},
	{key: "inventories", label: "Inventories", about: "Inventories from the balance sheet, zero if none (for zakat on the zakatable share)"},
	{key: "interest_bearing_investments", label: "Interest-bearing investments",
		about: "Fixed deposits, bonds, debt mutual funds and loans given (for AAOIFI)"},
	{key: "other_non_permissible_income", label: "Other income that isn't permissible",
		about: "Income from lines that aren't permissible, apart from interest (for AAOIFI and purification)"},
	{key: "shares_outstanding", label: "Shares outstanding", shares: true,
		about: "Number of equity shares at the period end, as a plain count (not in crore); for AAOIFI's market value"},
}

func fundFieldByKey(k string) (fundField, bool) {
	for _, f := range fundFields {
		if f.key == k {
			return f, true
		}
	}
	return fundField{}, false
}

var fundUnits = map[string]float64{"crore": 1e7, "lakh": 1e5, "million": 1e6, "thousand": 1e3, "rupees": 1}

// figure is one number from the accounts and where it was read.
type figure struct {
	Value    int64  `json:"value"` // paise; a plain count for shares
	Source   string `json:"source"`
	Location string `json:"location,omitempty"`
	Quote    string `json:"quote,omitempty"`
}

type figures map[string]figure

func (f figures) has(k string) bool { _, ok := f[k]; return ok }
func (f figures) v(k string) int64  { return f[k].Value }

// ---- Ratios ----

type screenRatio struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Value float64 `json:"value"` // percent
	Limit float64 `json:"limit"`
	Pass  bool    `json:"pass"`
}

type screenResult struct {
	Method string        `json:"method"`
	Pass   *bool         `json:"pass"` // nil: not enough to tell
	Ratios []screenRatio `json:"ratios"`
	Note   string        `json:"note,omitempty"`
}

func pct(a, b int64) float64 {
	if b <= 0 {
		return math.Inf(1)
	}
	return math.Round(float64(a)/float64(b)*10000) / 100
}

func finish(s screenResult) screenResult {
	pass := true
	for _, r := range s.Ratios {
		pass = pass && r.Pass
	}
	s.Pass = &pass
	return s
}

func tasisScreen(f figures) screenResult {
	s := screenResult{Method: "tasis", Ratios: []screenRatio{}}
	for _, k := range []string{"total_assets", "interest_bearing_debt", "interest_income", "total_income", "receivables", "cash_and_bank"} {
		if !f.has(k) {
			s.Note = "Kosh needs total assets, debt, interest income, total income, receivables and cash to work these out."
			return s
		}
	}
	ta := f.v("total_assets")
	add := func(key, label string, value, limit float64) {
		s.Ratios = append(s.Ratios, screenRatio{key, label, value, limit, value <= limit})
	}
	add("debt", "Interest-bearing debt to total assets", pct(f.v("interest_bearing_debt"), ta), 25)
	add("interest", "Interest income to total income", pct(f.v("interest_income"), f.v("total_income")), 2.5)
	add("liquid", "Receivables and cash to total assets", pct(f.v("receivables")+f.v("cash_and_bank"), ta), 90)
	return finish(s)
}

// aaoifiScreen uses market value: shares times the average closing price
// over the prices Kosh has (up to three years).
func aaoifiScreen(f figures, avgPrice int64, sessions int) screenResult {
	s := screenResult{Method: "aaoifi", Ratios: []screenRatio{}}
	if !f.has("shares_outstanding") || !f.has("interest_bearing_debt") || !f.has("total_income") || !f.has("interest_income") {
		s.Note = "Kosh needs the number of shares, debt and income to work these out."
		return s
	}
	if sessions < 20 {
		s.Note = "Kosh needs at least a month of prices for its market value."
		return s
	}
	mcap := int64(math.Round(float64(f.v("shares_outstanding")) * float64(avgPrice) / priceScale * 100))
	add := func(key, label string, value, limit float64) {
		s.Ratios = append(s.Ratios, screenRatio{key, label, value, limit, value < limit})
	}
	add("debt", "Interest-bearing debt to market value", pct(f.v("interest_bearing_debt"), mcap), 30)
	add("deposits", "Cash and interest-bearing investments to market value", pct(f.v("cash_and_bank")+f.v("interest_bearing_investments"), mcap), 30)
	add("income", "Income that isn't permissible to total income", pct(f.v("interest_income")+f.v("other_non_permissible_income"), f.v("total_income")), 5)
	s.Note = fmt.Sprintf("Market value from the average price over %d trading days.", sessions)
	return finish(s)
}

// ---- What Kosh holds about a stock ----

type fundRecord struct {
	ID        int64   `json:"id"`
	AssetID   int64   `json:"-"`
	PeriodEnd string  `json:"periodEnd"`
	Basis     string  `json:"basis"`
	Figures   figures `json:"figures"`
	By        string  `json:"by"`
	Note      string  `json:"note"`
	At        string  `json:"at"`
	// A second reading: "" (none needed yet), pending, agreed or disagreed.
	Checked   string `json:"checked,omitempty"`
	CheckNote string `json:"checkNote,omitempty"`
	ReadingOf *int64 `json:"readingOf,omitempty"`
	// How it compared with a Screener export sent with it.
	FileCheck string `json:"fileCheck,omitempty"`
	// The owner checked it by hand: one of the golden set.
	Golden bool `json:"golden,omitempty"`
	connID *int64
}

type businessSegment struct {
	Name        string   `json:"name"`
	Share       *float64 `json:"share"` // percent of revenue
	Permissible *bool    `json:"permissible"`
}

type businessRecord struct {
	ID       int64             `json:"id"`
	AssetID  int64             `json:"-"`
	Verdict  string            `json:"verdict"`
	Summary  string            `json:"summary"`
	Segments []businessSegment `json:"segments"`
	Sources  []string          `json:"sources"`
	By       string            `json:"by"`
	At       string            `json:"at"`
}

type indexView struct {
	Name     string `json:"name"`
	AsOf     string `json:"asOf"`
	Member   bool   `json:"member"`
	Industry string `json:"industry,omitempty"`
}

type shariahStatus struct {
	Verdict      string          `json:"verdict"`
	Reason       string          `json:"reason"`
	Index        *indexView      `json:"index"`
	TASIS        *screenResult   `json:"tasis"`
	AAOIFI       *screenResult   `json:"aaoifi"`
	Figures      *fundRecord     `json:"figures"`
	Business     *businessRecord `json:"business"`
	Purify       *float64        `json:"purify"` // percent of dividends to give away
	Disagreement string          `json:"disagreement,omitempty"`
}

// shariahBrief is what a list shows.
type shariahBrief struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}

// indexes are the lists a verdict can lean on: the Nifty 500 Kosh fetches,
// and the latest Nifty500 Shariah list Kosh or this person has.
type indexes struct {
	parent        map[string]string // ISIN → industry
	parentChanged string            // day the Nifty 500 last changed
	shariah       map[string]bool
	shariahAsOf   string
	shariahSource string
	shariahBy     string
}

func loadIndexes(ctx context.Context, db *sql.DB, uid int64) (indexes, error) {
	out := indexes{parent: map[string]string{}, shariah: map[string]bool{}}
	var parentID, shariahID int64
	err := db.QueryRowContext(ctx, `SELECT id, substr(created_at, 1, 10) FROM invest_index_lists WHERE index_name = ? AND user_id IS NULL ORDER BY as_of DESC, id DESC LIMIT 1`,
		indexNifty500).Scan(&parentID, &out.parentChanged)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	err = db.QueryRowContext(ctx, `SELECT id, as_of, source, added_by FROM invest_index_lists WHERE index_name = ? AND (user_id IS NULL OR user_id = ?)
		ORDER BY as_of DESC, id DESC LIMIT 1`, indexShariah500, uid).Scan(&shariahID, &out.shariahAsOf, &out.shariahSource, &out.shariahBy)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	rows, err := db.QueryContext(ctx, `SELECT list_id, isin, industry FROM invest_index_members WHERE list_id IN (?, ?)`, parentID, shariahID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var isin, industry string
		if err := rows.Scan(&id, &isin, &industry); err != nil {
			return out, err
		}
		if id == parentID {
			out.parent[isin] = industry
		}
		if id == shariahID {
			out.shariah[isin] = true
		}
	}
	return out, rows.Err()
}

func idList(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

// latestFigures is the newest period's figures for each asset, consolidated
// before standalone, the latest version of each.
func (a *api) latestFigures(ctx context.Context, uid int64, ids []int64) (map[int64]*fundRecord, error) {
	out := map[int64]*fundRecord{}
	if len(ids) == 0 {
		return out, nil
	}
	in, args := idList(ids)
	rows, err := a.db.QueryContext(ctx, `SELECT id, asset_id, period_end, basis, figures, submitted_by, note, created_at, checked, check_note, reading_of, connection_id, file_check, golden
		FROM invest_fundamentals WHERE user_id = ? AND asset_id IN (`+in+`) ORDER BY asset_id, period_end DESC, basis = 'consolidated' DESC, id DESC`, append([]any{uid}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x fundRecord
		var raw string
		if err := rows.Scan(&x.ID, &x.AssetID, &x.PeriodEnd, &x.Basis, &raw, &x.By, &x.Note, &x.At, &x.Checked, &x.CheckNote, &x.ReadingOf, &x.connID, &x.FileCheck, &x.Golden); err != nil {
			return nil, err
		}
		if out[x.AssetID] != nil {
			continue
		}
		json.Unmarshal([]byte(raw), &x.Figures)
		out[x.AssetID] = &x
	}
	return out, rows.Err()
}

func (a *api) latestBusiness(ctx context.Context, uid int64, ids []int64) (map[int64]*businessRecord, error) {
	out := map[int64]*businessRecord{}
	if len(ids) == 0 {
		return out, nil
	}
	in, args := idList(ids)
	rows, err := a.db.QueryContext(ctx, `SELECT id, asset_id, verdict, summary, segments, sources, submitted_by, created_at FROM invest_business
		WHERE user_id = ? AND asset_id IN (`+in+`) ORDER BY asset_id, id DESC`, append([]any{uid}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x businessRecord
		var segs, srcs string
		if err := rows.Scan(&x.ID, &x.AssetID, &x.Verdict, &x.Summary, &segs, &srcs, &x.By, &x.At); err != nil {
			return nil, err
		}
		if out[x.AssetID] != nil {
			continue
		}
		json.Unmarshal([]byte(segs), &x.Segments)
		json.Unmarshal([]byte(srcs), &x.Sources)
		out[x.AssetID] = &x
	}
	return out, rows.Err()
}

// averagePrice is the mean close over the last three years of what Kosh has.
func (a *api) averagePrice(ctx context.Context, isin string) (int64, int, error) {
	var avg sql.NullFloat64
	var n int
	err := a.db.QueryRowContext(ctx, `SELECT AVG(price), COUNT(*) FROM invest_prices WHERE isin = ? AND on_date >= ?`,
		isin, reminderToday().AddDate(-3, 0, 0).Format(dateLayout)).Scan(&avg, &n)
	return int64(math.Round(avg.Float64)), n, err
}

func fmtDay(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return d
	}
	return t.Format("2 Jan 2006")
}

// shariahFor works out the verdict for each asset.
func (a *api) shariahFor(ctx context.Context, uid int64, assets []investAsset) (map[int64]*shariahStatus, error) {
	out := map[int64]*shariahStatus{}
	if len(assets) == 0 {
		return out, nil
	}
	idx, err := loadIndexes(ctx, a.db, uid)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(assets))
	for i, x := range assets {
		ids[i] = x.ID
	}
	figs, err := a.latestFigures(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	biz, err := a.latestBusiness(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	for _, x := range assets {
		s := &shariahStatus{Figures: figs[x.ID], Business: biz[x.ID]}
		isin := ""
		if x.ISIN != nil {
			isin = *x.ISIN
		}
		if s.Figures != nil {
			t := tasisScreen(s.Figures.Figures)
			s.TASIS = &t
			var avg int64
			var n int
			if isin != "" {
				if avg, n, err = a.averagePrice(ctx, isin); err != nil {
					return nil, err
				}
			}
			aa := aaoifiScreen(s.Figures.Figures, avg, n)
			s.AAOIFI = &aa
			f := s.Figures.Figures
			if f.has("total_income") && f.v("total_income") > 0 {
				p := pct(f.v("interest_income")+f.v("other_non_permissible_income"), f.v("total_income"))
				s.Purify = &p
			}
		}
		industry, inParent := idx.parent[isin]
		if isin != "" && inParent && idx.shariahAsOf != "" {
			s.Index = &indexView{Name: "Nifty500 Shariah", AsOf: idx.shariahAsOf, Member: idx.shariah[isin], Industry: industry}
		}
		decide(s, x, idx, isin, inParent)
		out[x.ID] = s
	}
	return out, nil
}

// decide sets the verdict and the reason in plain words. TASIS is the
// method; the business review and the Nifty500 Shariah list fill in what
// the figures can't say.
func decide(s *shariahStatus, x investAsset, idx indexes, isin string, inParent bool) {
	set := func(v, reason string) { s.Verdict, s.Reason = v, reason }
	if x.Kind == "fund" || x.Kind == "etf" {
		set(verdictUnknown, "Kosh doesn't look inside funds yet. A Shariah fund is screened by its own Shariah board; check that this is one.")
		return
	}
	b := s.Business
	if b != nil && b.Verdict == "not_permissible" {
		set(verdictNotHalal, "Its business isn't permissible: "+b.Summary)
		return
	}
	// A member stock is one TASIS passed. A stock in the Nifty 500 and not in
	// the list was screened out, unless the Nifty 500 changed after the list.
	listSays := ""
	if s.Index != nil {
		switch {
		case s.Index.Member:
			listSays = verdictHalal
		case idx.parentChanged <= idx.shariahAsOf:
			listSays = verdictNotHalal
		default:
			listSays = verdictDoubtful
		}
	}
	tasis := s.TASIS
	switch {
	case tasis != nil && tasis.Pass != nil && !*tasis.Pass:
		var why []string
		for _, r := range tasis.Ratios {
			if !r.Pass {
				why = append(why, fmt.Sprintf("%s is %.2f%%, over TASIS's %g%%", strings.ToLower(r.Label[:1])+r.Label[1:], r.Value, r.Limit))
			}
		}
		set(verdictNotHalal, upperFirst(strings.Join(why, "; "))+".")
	case tasis != nil && tasis.Pass != nil:
		period := fmtDay(s.Figures.PeriodEnd)
		switch {
		case b != nil && b.Verdict == "permissible":
			set(verdictHalal, "Passes TASIS's ratios on figures for the year to "+period+", and its business is permissible.")
		case b != nil:
			set(verdictDoubtful, "Passes TASIS's ratios, but its business is doubtful: "+b.Summary)
		case listSays == verdictHalal:
			set(verdictHalal, "Passes TASIS's ratios on figures for the year to "+period+", and it's on the Nifty500 Shariah list.")
		case listSays != "":
			set(verdictDoubtful, "Its ratios pass TASIS, but it isn't on the Nifty500 Shariah list of "+fmtDay(idx.shariahAsOf)+", maybe for its business. An agent can review the business.")
		default:
			set(verdictDoubtful, "Its ratios pass TASIS; its business hasn't been reviewed yet.")
		}
	case listSays == verdictHalal:
		set(verdictHalal, "On the Nifty500 Shariah list of "+fmtDay(idx.shariahAsOf)+", screened by TASIS.")
		if b != nil && b.Verdict == "doubtful" {
			set(verdictDoubtful, "On the Nifty500 Shariah list, but its business is doubtful: "+b.Summary)
		}
	case listSays == verdictNotHalal:
		set(verdictNotHalal, "In the Nifty 500 but not on its Shariah list of "+fmtDay(idx.shariahAsOf)+": TASIS screened it out.")
	case listSays == verdictDoubtful:
		set(verdictDoubtful, "Not on the Nifty500 Shariah list of "+fmtDay(idx.shariahAsOf)+", but the Nifty 500 has changed since; a newer list will tell.")
	case b != nil && b.Verdict == "doubtful":
		set(verdictDoubtful, "Its business is doubtful: "+b.Summary)
	case isin == "" && x.Symbol != "":
		set(verdictUnknown, "Kosh hasn't matched "+x.Symbol+" to its ISIN yet; the evening price job does that, if it's an NSE symbol.")
	case isin == "":
		set(verdictUnknown, "Kosh needs its ISIN or NSE symbol to check it.")
	case inParent:
		set(verdictUnknown, "Kosh doesn't have the Nifty500 Shariah list yet. An agent can fetch it, or upload it in Holdings.")
	default:
		set(verdictUnknown, "Not in the Nifty 500, so no Shariah list covers it. An agent can find its figures.")
	}

	// Where the sources disagree, say so.
	var dis []string
	if tasis != nil && tasis.Pass != nil && (listSays == verdictHalal || listSays == verdictNotHalal) && *tasis.Pass != (listSays == verdictHalal) {
		if *tasis.Pass {
			dis = append(dis, "Kosh's TASIS ratios pass, but it isn't on the Nifty500 Shariah list")
		} else {
			dis = append(dis, "Kosh's TASIS ratios fail, but it's on the Nifty500 Shariah list")
		}
	}
	if tasis != nil && tasis.Pass != nil && s.AAOIFI != nil && s.AAOIFI.Pass != nil && *tasis.Pass != *s.AAOIFI.Pass {
		if *s.AAOIFI.Pass {
			dis = append(dis, "AAOIFI's ratios pass where TASIS's fail")
		} else {
			dis = append(dis, "AAOIFI's ratios fail where TASIS's pass")
		}
	}
	if len(dis) > 0 {
		s.Disagreement = strings.Join(dis, "; ") + "."
	}
	// Figures that decide the verdict count fully once a second reading
	// agrees. Two readings that disagree leave it doubtful.
	if f := s.Figures; f != nil && s.Verdict != verdictUnknown && (b == nil || b.Verdict != "not_permissible") {
		switch f.Checked {
		case checkDisagreed:
			set(verdictDoubtful, "Two readings of the figures for the year to "+fmtDay(f.PeriodEnd)+" disagree: "+f.CheckNote+". A third reading will settle it.")
		case checkPending:
			s.Reason += " The figures are close to a limit, so a second reading from another source is on its way."
		case checkAgreed:
			if f.Golden {
				s.Reason += " You checked the figures against the accounts yourself."
			} else {
				s.Reason += " Two independent readings of the figures agree."
			}
		}
	}
	if s.Figures != nil && s.Figures.PeriodEnd < reminderToday().AddDate(0, -18, 0).Format(dateLayout) {
		s.Reason += " The figures are for the year to " + fmtDay(s.Figures.PeriodEnd) + "; newer ones would help."
	}
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ---- Prices and indicators ----

type pricePoint struct {
	day   string
	price int64
}

// latestPrices is the last price Kosh has for each ISIN.
func (a *api) latestPrices(ctx context.Context, isins []string) (map[string]pricePoint, error) {
	out := map[string]pricePoint{}
	for _, isin := range isins {
		var p pricePoint
		err := a.db.QueryRowContext(ctx, `SELECT on_date, price FROM invest_prices WHERE isin = ? ORDER BY on_date DESC LIMIT 1`, isin).Scan(&p.day, &p.price)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[isin] = p
	}
	return out, nil
}

// priceHoldings values each holding at the latest market price, when that
// is newer than what the broker said.
func (a *api) priceHoldings(ctx context.Context, list []holding) error {
	var isins []string
	for _, h := range list {
		if h.ISIN != nil {
			isins = append(isins, *h.ISIN)
		}
	}
	prices, err := a.latestPrices(ctx, isins)
	if err != nil {
		return err
	}
	for i := range list {
		h := &list[i]
		if h.ISIN == nil {
			continue
		}
		p, ok := prices[*h.ISIN]
		if !ok || (h.PricedOn != nil && len(*h.PricedOn) >= 10 && (*h.PricedOn)[:10] > p.day) {
			continue
		}
		v := int64(math.Round(float64(h.qtyMilli) * float64(p.price) / 1000 / priceScale * 100))
		day := p.day
		h.Value, h.PricedOn = &v, &day
	}
	sort.SliceStable(list, func(i, j int) bool { return worth(list[i]) > worth(list[j]) })
	return nil
}

// briefShariah adds each holding's and watched stock's verdict, and the
// watched ones' last price.
func (a *api) briefShariah(ctx context.Context, uid int64, list []holding, watch []watched) error {
	var assets []investAsset
	var isins []string
	for _, h := range list {
		assets = append(assets, h.investAsset)
	}
	for _, x := range watch {
		assets = append(assets, x.investAsset)
		if x.ISIN != nil {
			isins = append(isins, *x.ISIN)
		}
	}
	st, err := a.shariahFor(ctx, uid, assets)
	if err != nil {
		return err
	}
	prices, err := a.latestPrices(ctx, isins)
	if err != nil {
		return err
	}
	for i := range list {
		if s := st[list[i].ID]; s != nil {
			list[i].Shariah = &shariahBrief{s.Verdict, s.Reason}
		}
	}
	for i := range watch {
		if s := st[watch[i].ID]; s != nil {
			watch[i].Shariah = &shariahBrief{s.Verdict, s.Reason}
		}
		if watch[i].ISIN != nil {
			if p, ok := prices[*watch[i].ISIN]; ok {
				v, d := float64(p.price)/priceScale, p.day
				watch[i].Price, watch[i].PriceOn = &v, &d
			}
		}
	}
	return nil
}

type indicators struct {
	Price      float64  `json:"price"` // rupees
	OnDate     string   `json:"onDate"`
	Sessions   int      `json:"sessions"`
	Change     *float64 `json:"change"` // percent since the day before
	SMA50      *float64 `json:"sma50"`
	SMA200     *float64 `json:"sma200"`
	RSI14      *float64 `json:"rsi14"`
	High52     *float64 `json:"high52"`
	Low52      *float64 `json:"low52"`
	FromHigh   *float64 `json:"fromHigh"`   // percent below the 52-week high
	Volatility *float64 `json:"volatility"` // annualised, percent
	Return1Y   *float64 `json:"return1y"`   // percent
}

func round2(f float64) *float64 {
	v := math.Round(f*100) / 100
	return &v
}

// computeIndicators reads closes, oldest first.
func computeIndicators(points []pricePoint) *indicators {
	n := len(points)
	if n == 0 {
		return nil
	}
	px := make([]float64, n)
	for i, p := range points {
		px[i] = float64(p.price) / priceScale
	}
	last := points[n-1]
	out := &indicators{Price: px[n-1], OnDate: last.day, Sessions: n}
	if n >= 2 {
		out.Change = round2((px[n-1]/px[n-2] - 1) * 100)
	}
	sma := func(k int) *float64 {
		if n < k {
			return nil
		}
		var s float64
		for _, v := range px[n-k:] {
			s += v
		}
		return round2(s / float64(k))
	}
	out.SMA50, out.SMA200 = sma(50), sma(200)
	if n > 14 {
		// Wilder's RSI over 14 sessions.
		var gain, loss float64
		for i := 1; i <= 14; i++ {
			d := px[i] - px[i-1]
			gain += max(d, 0)
			loss += max(-d, 0)
		}
		gain, loss = gain/14, loss/14
		for i := 15; i < n; i++ {
			d := px[i] - px[i-1]
			gain = (gain*13 + max(d, 0)) / 14
			loss = (loss*13 + max(-d, 0)) / 14
		}
		if loss == 0 {
			out.RSI14 = round2(100)
		} else {
			out.RSI14 = round2(100 - 100/(1+gain/loss))
		}
	}
	yearAgo := ""
	if t, err := time.Parse(dateLayout, last.day); err == nil {
		yearAgo = t.AddDate(-1, 0, 0).Format(dateLayout)
	}
	start := 0
	for start < n && points[start].day < yearAgo {
		start++
	}
	if n-start >= 20 {
		hi, lo := px[start], px[start]
		for _, v := range px[start:] {
			hi, lo = max(hi, v), min(lo, v)
		}
		out.High52, out.Low52 = round2(hi), round2(lo)
		out.FromHigh = round2((1 - px[n-1]/hi) * 100)
		// Daily log returns over the year, annualised.
		var rets []float64
		for i := max(start, 1); i < n; i++ {
			rets = append(rets, math.Log(px[i]/px[i-1]))
		}
		var mean, ss float64
		for _, r := range rets {
			mean += r
		}
		mean /= float64(len(rets))
		for _, r := range rets {
			ss += (r - mean) * (r - mean)
		}
		out.Volatility = round2(math.Sqrt(ss/float64(len(rets)-1)) * math.Sqrt(252) * 100)
		if start > 0 {
			// The year's starting price: the last close on or before a year ago.
			out.Return1Y = round2((px[n-1]/px[start-1] - 1) * 100)
		}
	}
	return out
}

func (a *api) priceHistory(ctx context.Context, isin string) ([]pricePoint, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT on_date, price FROM invest_prices WHERE isin = ? AND on_date >= ? ORDER BY on_date`,
		isin, reminderToday().AddDate(0, 0, -priceHistoryDays).Format(dateLayout))
	if err != nil {
		return nil, err
	}
	return scanAll(rows, nil, func(r *sql.Rows) (p pricePoint, err error) {
		err = r.Scan(&p.day, &p.price)
		return
	})
}

// ---- One stock ----

type stockView struct {
	Asset      investAsset    `json:"asset"`
	Listing    *listingView   `json:"listing"`
	Indicators *indicators    `json:"indicators"`
	Shariah    *shariahStatus `json:"shariah"`
	Versions   []fundVersion  `json:"versions"`
	Held       *holding       `json:"held"`
	Watched    bool           `json:"watched"`
	Chart      []chartPoint   `json:"chart"`
	// Research: the latest note of each kind, and tasks still open.
	Notes []researchNote `json:"notes"`
	Tasks []researchTask `json:"tasks"`
	// Dividends received from it, with the share to give away.
	Dividends []dividend `json:"dividends"`
	// How it counts for zakat: "" (the plan's choice), long or trade.
	ZakatAs string `json:"zakatAs"`
}

type listingView struct {
	Symbol   string `json:"symbol"`
	Name     string `json:"name"`
	Series   string `json:"series"`
	Exchange string `json:"exchange"`
	LastOn   string `json:"lastOn"`
}

type fundVersion struct {
	ID        int64  `json:"id"`
	PeriodEnd string `json:"periodEnd"`
	Basis     string `json:"basis"`
	By        string `json:"by"`
	At        string `json:"at"`
	Checked   string `json:"checked,omitempty"`
}

type chartPoint struct {
	Day   string  `json:"d"`
	Price float64 `json:"p"`
}

func (a *api) loadAsset(ctx context.Context, id int64) (investAsset, error) {
	var x investAsset
	err := a.db.QueryRowContext(ctx, `SELECT `+assetCols+` FROM invest_assets x WHERE x.id = ?`, id).Scan(scanAsset(&x)...)
	return x, err
}

func (a *api) stock(ctx context.Context, uid int64, x investAsset) (stockView, error) {
	out := stockView{Asset: x, Versions: []fundVersion{}, Chart: []chartPoint{}, Notes: []researchNote{}, Tasks: []researchTask{}, Dividends: []dividend{}}
	if x.ISIN != nil {
		var l listingView
		err := a.db.QueryRowContext(ctx, `SELECT symbol, name, series, exchange, last_on FROM invest_listings WHERE isin = ?`, *x.ISIN).
			Scan(&l.Symbol, &l.Name, &l.Series, &l.Exchange, &l.LastOn)
		if err == nil {
			out.Listing = &l
		} else if !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		points, err := a.priceHistory(ctx, *x.ISIN)
		if err != nil {
			return out, err
		}
		out.Indicators = computeIndicators(points)
		for _, p := range points {
			out.Chart = append(out.Chart, chartPoint{p.day, float64(p.price) / priceScale})
		}
	}
	st, err := a.shariahFor(ctx, uid, []investAsset{x})
	if err != nil {
		return out, err
	}
	out.Shariah = st[x.ID]
	rows, err := a.db.QueryContext(ctx, `SELECT id, period_end, basis, submitted_by, created_at, checked FROM invest_fundamentals WHERE user_id = ? AND asset_id = ? ORDER BY period_end DESC, id DESC`, uid, x.ID)
	if err != nil {
		return out, err
	}
	out.Versions, err = scanAll(rows, nil, func(r *sql.Rows) (v fundVersion, err error) {
		err = r.Scan(&v.ID, &v.PeriodEnd, &v.Basis, &v.By, &v.At, &v.Checked)
		return
	})
	if err != nil {
		return out, err
	}
	if x.ID != 0 {
		if out.Notes, err = a.notesFor(ctx, uid, x.ID); err != nil {
			return out, err
		}
		now := nowUTC()
		rows, err := a.db.QueryContext(ctx, `SELECT `+taskCols+` FROM invest_tasks t JOIN invest_assets x ON x.id = t.asset_id
			WHERE t.user_id = ? AND t.asset_id = ? AND t.status IN ('open', 'claimed') ORDER BY t.priority, t.id`, uid, x.ID)
		tasks, err := scanAll(rows, err, func(r *sql.Rows) (researchTask, error) { return scanTask(r) })
		if err != nil {
			return out, err
		}
		for i := range tasks {
			tasks[i].live(now)
		}
		if tasks != nil {
			out.Tasks = tasks
		}
		if out.Dividends, err = a.dividendsFor(ctx, uid, x.ID); err != nil {
			return out, err
		}
		a.db.QueryRowContext(ctx, `SELECT zakat FROM invest_asset_prefs WHERE user_id = ? AND asset_id = ?`, uid, x.ID).Scan(&out.ZakatAs)
	}
	held, err := a.loadHoldings(ctx, uid)
	if err != nil {
		return out, err
	}
	for _, h := range held {
		if h.ID == x.ID {
			out.Held = &h
			break
		}
	}
	err = a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM invest_watch WHERE user_id = ? AND asset_id = ?)`, uid, x.ID).Scan(&out.Watched)
	return out, err
}

// GET /api/invest/assets/{id}
func (a *api) getStock(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		respondErr(w, sql.ErrNoRows)
		return
	}
	x, err := a.loadAsset(r.Context(), id)
	if err != nil {
		respondErr(w, err)
		return
	}
	out, err := a.stock(r.Context(), uid, x)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- Submissions ----

func checkSourceURL(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && len(s) <= 1000
}

type figureIn struct {
	Value    *float64 `json:"value"`
	Source   string   `json:"source"`
	Location string   `json:"location"`
	Quote    string   `json:"quote"`
}

type fundamentalsIn struct {
	assetRef
	PeriodEnd string              `json:"periodEnd"`
	Basis     string              `json:"basis"`
	Unit      string              `json:"unit"`
	Figures   map[string]figureIn `json:"figures"`
	Note      string              `json:"note"`
	By        string              `json:"by"`
}

// fundProblems checks a submission and lists every mistake, each one
// something the sender can fix.
func (a *api) fundProblems(ctx context.Context, uid, assetID int64, isin string, in fundamentalsIn) (figures, []string) {
	var p []string
	fig := figures{}
	unit, ok := fundUnits[in.Unit]
	if !ok {
		p = append(p, "unit must be crore, lakh, million, thousand or rupees")
		unit = 1
	}
	end, err := time.Parse(dateLayout, in.PeriodEnd)
	switch {
	case err != nil:
		p = append(p, "periodEnd must be the last day of the financial year, as YYYY-MM-DD")
	case end.After(reminderToday()):
		p = append(p, "periodEnd is in the future")
	case end.Before(reminderToday().AddDate(-6, 0, 0)):
		p = append(p, "periodEnd is more than six years ago")
	}
	if in.Basis != "consolidated" && in.Basis != "standalone" {
		p = append(p, "basis must be consolidated or standalone (TASIS uses consolidated)")
	}
	keys := make([]string, 0, len(in.Figures))
	for k := range in.Figures {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f := in.Figures[k]
		def, ok := fundFieldByKey(k)
		if !ok {
			var names []string
			for _, d := range fundFields {
				names = append(names, d.key)
			}
			p = append(p, fmt.Sprintf("%s isn't a figure Kosh takes; it takes %s", k, strings.Join(names, ", ")))
			continue
		}
		if f.Value == nil || *f.Value < 0 || math.IsNaN(*f.Value) || math.IsInf(*f.Value, 0) || *f.Value > 1e15 {
			p = append(p, k+": value must be a number, zero or more")
			continue
		}
		if !checkSourceURL(f.Source) {
			p = append(p, k+": source must be the link it was read from")
		}
		if strings.TrimSpace(f.Location) == "" && strings.TrimSpace(f.Quote) == "" {
			p = append(p, k+": say where on that page it is (location), or quote the line as printed")
		}
		x := figure{Source: strings.TrimSpace(f.Source), Location: truncateRunes(strings.TrimSpace(f.Location), 200), Quote: truncateRunes(strings.TrimSpace(f.Quote), 300)}
		if def.shares {
			x.Value = int64(math.Round(*f.Value))
			if x.Value < 1000 {
				p = append(p, "shares_outstanding is the plain number of shares (like 3618000000), not in crore")
			}
		} else {
			x.Value = int64(math.Round(*f.Value * unit * 100))
		}
		fig[k] = x
	}
	for _, d := range fundFields {
		if d.required && !fig.has(d.key) && in.Figures[d.key].Value == nil {
			p = append(p, d.key+" is missing ("+d.about+")")
		}
	}
	if len(p) > 0 {
		return fig, p
	}

	// The figures have to make sense together.
	cr := func(v int64) string { return fmt.Sprintf("₹%.2f crore", float64(v)/1e9) }
	ta := fig.v("total_assets")
	if ta <= 0 {
		p = append(p, "total_assets can't be zero")
	}
	if fig.v("total_income") <= 0 {
		p = append(p, "total_income can't be zero")
	}
	if ta > 0 && float64(fig.v("receivables")+fig.v("cash_and_bank")) > float64(ta)*1.02 {
		p = append(p, fmt.Sprintf("receivables plus cash (%s) come to more than total assets (%s): check the lines and the unit", cr(fig.v("receivables")+fig.v("cash_and_bank")), cr(ta)))
	}
	if ta > 0 && fig.has("inventories") && float64(fig.v("receivables")+fig.v("cash_and_bank")+fig.v("inventories")) > float64(ta)*1.02 {
		p = append(p, fmt.Sprintf("receivables, cash and inventories come to more than total assets (%s): check the lines and the unit", cr(ta)))
	}
	if fig.v("interest_income") > fig.v("total_income") {
		p = append(p, "interest_income is more than total_income")
	}
	if ta > 0 && fig.v("interest_bearing_debt") > 3*ta {
		p = append(p, fmt.Sprintf("interest_bearing_debt (%s) is more than three times total assets (%s): check the unit", cr(fig.v("interest_bearing_debt")), cr(ta)))
	}
	// Units: what the market says the company is worth against its assets.
	if fig.has("shares_outstanding") && isin != "" && ta > 0 {
		if prices, err := a.latestPrices(ctx, []string{isin}); err == nil {
			if pp, ok := prices[isin]; ok {
				mcap := float64(fig.v("shares_outstanding")) * float64(pp.price) / priceScale * 100
				if r := mcap / float64(ta); r < 0.005 || r > 1000 {
					p = append(p, fmt.Sprintf("at its last price the company is worth %s but total assets are %s: check the unit (crore or lakh?) and the number of shares", cr(int64(mcap)), cr(ta)))
				}
			}
		}
	}
	// Continuity: a big jump from the period before needs a word.
	var prevRaw, prevEnd string
	err = a.db.QueryRowContext(ctx, `SELECT figures, period_end FROM invest_fundamentals WHERE user_id = ? AND asset_id = ? AND basis = ? AND period_end < ?
		ORDER BY period_end DESC, id DESC LIMIT 1`, uid, assetID, in.Basis, in.PeriodEnd).Scan(&prevRaw, &prevEnd)
	if err == nil && strings.TrimSpace(in.Note) == "" {
		var prev figures
		json.Unmarshal([]byte(prevRaw), &prev)
		if old := prev.v("total_assets"); old > 0 && ta > 0 {
			if r := float64(ta) / float64(old); r > 3 || r < 1.0/3 {
				p = append(p, fmt.Sprintf("total assets went from %s (year to %s) to %s: if that's right (a merger, a demerger), say so in the note; else check the unit", cr(old), fmtDay(prevEnd), cr(ta)))
			}
		}
	}
	return fig, p
}

// submitMeta is where a submission came from: the agent connection, the
// playbook it followed and, for a second reading, the figures it checks.
type submitMeta struct {
	connID    int64
	playbook  string
	readingOf int64
	// check, when set, sees the figures before they're saved: it returns
	// a note to keep with them, or an error that sends them back.
	check func(figures) (string, error)
}

// POST /api/invest/fundamentals: one year's figures for a stock, each with
// where it was read. Nothing is overwritten; a correction is a new version.
func (a *api) addFundamentals(w http.ResponseWriter, r *http.Request, uid int64) {
	var in fundamentalsIn
	if !readJSON(w, r, &in) {
		return
	}
	res, err := a.saveFundamentals(r.Context(), uid, in, submitMeta{})
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (a *api) saveFundamentals(ctx context.Context, uid int64, in fundamentalsIn, meta submitMeta) (shariahRes, error) {
	var res shariahRes
	if in.Kind == "" {
		in.Kind = "stock"
	}
	if in.Kind != "stock" {
		return res, errValidation("Kosh screens shares, not funds")
	}
	if err := in.assetRef.clean(); err != nil {
		return res, err
	}
	if in.ISIN == "" && in.Symbol == "" {
		return res, errValidation("Say which stock: its ISIN or NSE symbol")
	}
	id, err := assetID(ctx, a.db, in.assetRef)
	if err != nil {
		return res, err
	}
	x, err := a.loadAsset(ctx, id)
	if err != nil {
		return res, err
	}
	isin := ""
	if x.ISIN != nil {
		isin = *x.ISIN
	}
	fig, problems := a.fundProblems(ctx, uid, id, isin, in)
	if len(problems) > 0 {
		return res, errValidation("Not saved. Fix these and send again: " + strings.Join(problems, "; ") + ".")
	}
	var fileCheck string
	if meta.check != nil {
		if fileCheck, err = meta.check(fig); err != nil {
			return res, err
		}
	}
	raw, _ := json.Marshal(fig)
	var conn, readingOf any
	if meta.connID != 0 {
		conn = meta.connID
	}
	if meta.readingOf != 0 {
		readingOf = meta.readingOf
	}
	err = a.db.QueryRowContext(ctx, `INSERT INTO invest_fundamentals (user_id, asset_id, period_end, basis, figures, submitted_by, note, connection_id, reading_of, playbook, file_check)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		uid, id, in.PeriodEnd, in.Basis, string(raw), truncateRunes(cmpOr(strings.TrimSpace(in.By), "You"), 60), truncateRunes(strings.TrimSpace(in.Note), 1000),
		conn, readingOf, meta.playbook, truncateRunes(fileCheck, 1000)).Scan(&res.ID)
	if err != nil {
		return res, err
	}
	res.AssetID = id
	st, err := a.shariahFor(ctx, uid, []investAsset{x})
	if err != nil {
		return res, err
	}
	res.Shariah = st[id]
	return res, nil
}

type businessIn struct {
	assetRef
	Verdict  string            `json:"verdict"`
	Summary  string            `json:"summary"`
	Segments []businessSegment `json:"segments"`
	Sources  []string          `json:"sources"`
	By       string            `json:"by"`
}

// POST /api/invest/business: a review of what the company does.
func (a *api) addBusiness(w http.ResponseWriter, r *http.Request, uid int64) {
	var in businessIn
	if !readJSON(w, r, &in) {
		return
	}
	res, err := a.saveBusiness(r.Context(), uid, in, submitMeta{})
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (a *api) saveBusiness(ctx context.Context, uid int64, in businessIn, meta submitMeta) (shariahRes, error) {
	var res shariahRes
	in.Kind = "stock"
	if err := in.assetRef.clean(); err != nil {
		return res, err
	}
	var p []string
	if in.ISIN == "" && in.Symbol == "" {
		p = append(p, "say which stock: its ISIN or NSE symbol")
	}
	if in.Verdict != "permissible" && in.Verdict != "doubtful" && in.Verdict != "not_permissible" {
		p = append(p, "verdict must be permissible, doubtful or not_permissible")
	}
	in.Summary = strings.TrimSpace(in.Summary)
	if len([]rune(in.Summary)) < 20 {
		p = append(p, "summary must say what the company does and why it is or isn't permissible")
	}
	var sources []string
	for _, s := range in.Sources {
		if checkSourceURL(s) {
			sources = append(sources, strings.TrimSpace(s))
		} else {
			p = append(p, "each source must be a link")
		}
	}
	if len(sources) == 0 {
		p = append(p, "give at least one source (the annual report, an exchange filing, the company's site)")
	}
	var total float64
	for i, s := range in.Segments {
		in.Segments[i].Name = truncateRunes(strings.TrimSpace(s.Name), 100)
		if in.Segments[i].Name == "" {
			p = append(p, "each segment needs a name")
		}
		if s.Share != nil {
			if *s.Share < 0 || *s.Share > 100 {
				p = append(p, "a segment's share is a percent of revenue, 0 to 100")
			}
			total += *s.Share
		}
	}
	if total > 101 {
		p = append(p, fmt.Sprintf("segment shares add up to %.0f%%, more than 100", total))
	}
	if len(in.Segments) > 30 || len(sources) > 20 {
		p = append(p, "at most 30 segments and 20 sources")
	}
	if len(p) > 0 {
		return res, errValidation("Not saved. Fix these and send again: " + strings.Join(p, "; ") + ".")
	}
	id, err := assetID(ctx, a.db, in.assetRef)
	if err != nil {
		return res, err
	}
	if in.Segments == nil {
		in.Segments = []businessSegment{}
	}
	segs, _ := json.Marshal(in.Segments)
	srcs, _ := json.Marshal(sources)
	var conn any
	if meta.connID != 0 {
		conn = meta.connID
	}
	if err := a.db.QueryRowContext(ctx, `INSERT INTO invest_business (user_id, asset_id, verdict, summary, segments, sources, submitted_by, connection_id, playbook)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		uid, id, in.Verdict, truncateRunes(in.Summary, 1500), string(segs), string(srcs), truncateRunes(cmpOr(strings.TrimSpace(in.By), "You"), 60),
		conn, meta.playbook).Scan(&res.ID); err != nil {
		return res, err
	}
	res.AssetID = id
	x, err := a.loadAsset(ctx, id)
	if err != nil {
		return res, err
	}
	st, err := a.shariahFor(ctx, uid, []investAsset{x})
	if err != nil {
		return res, err
	}
	res.Shariah = st[id]
	return res, nil
}

type indexListIn struct {
	Index   string   `json:"index"`
	AsOf    string   `json:"asOf"`
	Source  string   `json:"source"`
	CSV     string   `json:"csv"`
	Symbols []string `json:"symbols"`
	By      string   `json:"by"`
}

// POST /api/invest/index-lists: the Nifty500 Shariah list, as a CSV from
// NSE's index page or as symbols and ISINs.
func (a *api) addIndexList(w http.ResponseWriter, r *http.Request, uid int64) {
	var in indexListIn
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	if err := dec.Decode(&in); err != nil {
		respondErr(w, errValidation("That list is too big or isn't JSON"))
		return
	}
	ctx := r.Context()
	if in.Index == "" {
		in.Index = indexShariah500
	}
	if in.Index != indexShariah500 {
		respondErr(w, errValidation("Kosh takes the NIFTY500 SHARIAH list"))
		return
	}
	if in.AsOf == "" {
		in.AsOf = todayStr()
	}
	d, err := time.Parse(dateLayout, in.AsOf)
	if err != nil || d.After(reminderToday()) || d.Before(reminderToday().AddDate(-1, 0, 0)) {
		respondErr(w, errValidation("asOf must be the day of the list, within the last year"))
		return
	}
	text := in.CSV
	if text == "" {
		text = "SYMBOL\n" + strings.Join(in.Symbols, "\n")
	}
	members, unknown, err := parseIndexCSV(ctx, a.db, text)
	if err != nil {
		respondErr(w, err)
		return
	}
	if len(members) < 30 || len(members) > 500 {
		respondErr(w, errValidation(fmt.Sprintf("Kosh found %d stocks Kosh knows in that list; the Nifty500 Shariah has a couple of hundred", len(members))))
		return
	}
	if len(unknown)*10 > len(members)+len(unknown) {
		respondErr(w, errValidation(fmt.Sprintf("Kosh doesn't know %d of those symbols (%s); prices have to be fetched first, or the list is off",
			len(unknown), strings.Join(unknown[:min(len(unknown), 8)], ", "))))
		return
	}
	idx, err := loadIndexes(ctx, a.db, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	var outside []string
	for _, m := range members {
		if _, ok := idx.parent[m.isin]; len(idx.parent) > 0 && !ok {
			outside = append(outside, cmpOr(m.symbol, m.isin))
		}
	}
	source := strings.TrimSpace(in.Source)
	if source != "" && !checkSourceURL(source) {
		source = truncateRunes(source, 200)
	}
	_, changed, err := saveIndexList(ctx, a.db, &uid, indexShariah500, in.AsOf, source, truncateRunes(cmpOr(strings.TrimSpace(in.By), "You"), 60), members)
	if err != nil {
		serverError(w, err)
		return
	}
	if unknown == nil {
		unknown = []string{}
	}
	if outside == nil {
		outside = []string{}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"members": len(members), "changed": changed, "unknown": unknown, "notInNifty500": outside})
}

// GET /api/invest/index-lists: which lists Kosh has.
func (a *api) getIndexLists(w http.ResponseWriter, r *http.Request, uid int64) {
	out := map[string]any{"nifty500": nil, "shariah": nil}
	type list struct {
		AsOf    string `json:"asOf"`
		Members int    `json:"members"`
		Source  string `json:"source"`
		By      string `json:"by"`
	}
	for key, q := range map[string]string{
		"nifty500": `SELECT as_of, members, source, added_by FROM invest_index_lists WHERE index_name = ? AND user_id IS NULL ORDER BY as_of DESC, id DESC LIMIT 1`,
		"shariah":  `SELECT as_of, members, source, added_by FROM invest_index_lists WHERE index_name = ? AND (user_id IS NULL OR user_id = ?) ORDER BY as_of DESC, id DESC LIMIT 1`,
	} {
		var l list
		name := indexNifty500
		args := []any{name}
		if key == "shariah" {
			args = []any{indexShariah500, uid}
		}
		err := a.db.QueryRowContext(r.Context(), q, args...).Scan(&l.AsOf, &l.Members, &l.Source, &l.By)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			serverError(w, err)
			return
		}
		out[key] = l
	}
	var day sql.NullString
	a.db.QueryRowContext(r.Context(), `SELECT MAX(on_date) FROM invest_price_days WHERE market = ? AND rows > 0`, marketEquity).Scan(&day)
	out["pricesOn"] = day.String
	writeJSON(w, http.StatusOK, out)
}

// ---- The nightly check ----

// tracked is what a person holds and watches.
func (a *api) tracked(ctx context.Context, uid int64) (assets []investAsset, held map[int64]bool, err error) {
	held = map[int64]bool{}
	list, err := a.loadHoldings(ctx, uid)
	if err != nil {
		return nil, nil, err
	}
	seen := map[int64]bool{}
	for _, h := range list {
		held[h.ID] = true
		if !seen[h.ID] {
			seen[h.ID] = true
			assets = append(assets, h.investAsset)
		}
	}
	watch, err := a.loadWatch(ctx, uid)
	if err != nil {
		return nil, nil, err
	}
	for _, x := range watch {
		if !seen[x.ID] {
			seen[x.ID] = true
			assets = append(assets, x.investAsset)
		}
	}
	return assets, held, nil
}

// worthTelling: a verdict that changed, or a first look that finds a
// problem with something held.
func worthTelling(old, now string, held bool) bool {
	switch {
	case old == now, now == verdictUnknown:
		return false
	case old == "" || old == verdictUnknown:
		return held && now != verdictHalal
	default:
		return true
	}
}

func verdictWords(v string) string {
	switch v {
	case verdictHalal:
		return "halal"
	case verdictNotHalal:
		return "not halal"
	case verdictDoubtful:
		return "doubtful"
	}
	return "not checked"
}

// checkShariah works out the verdicts for one person's stocks, saves them,
// and returns what's worth telling them.
func (a *api) checkShariah(ctx context.Context, uid int64) (checked int, changes []string, err error) {
	assets, held, err := a.tracked(ctx, uid)
	if err != nil || len(assets) == 0 {
		return 0, nil, err
	}
	st, err := a.shariahFor(ctx, uid, assets)
	if err != nil {
		return 0, nil, err
	}
	old := map[int64]string{}
	rows, err := a.db.QueryContext(ctx, `SELECT asset_id, verdict FROM invest_screens WHERE user_id = ?`, uid)
	if err != nil {
		return 0, nil, err
	}
	for rows.Next() {
		var id int64
		var v string
		rows.Scan(&id, &v)
		old[id] = v
	}
	rows.Close()
	now := time.Now().UTC().Format(timeLayout)
	for _, x := range assets {
		s := st[x.ID]
		if _, err := a.db.ExecContext(ctx, `INSERT INTO invest_screens (user_id, asset_id, verdict, reason, since, checked_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, asset_id) DO UPDATE SET reason = excluded.reason, checked_at = excluded.checked_at,
				since = CASE WHEN invest_screens.verdict = excluded.verdict THEN invest_screens.since ELSE excluded.since END, verdict = excluded.verdict`,
			uid, x.ID, s.Verdict, s.Reason, now, now); err != nil {
			return 0, nil, err
		}
		if worthTelling(old[x.ID], s.Verdict, held[x.ID]) {
			if o := old[x.ID]; o != "" && o != verdictUnknown {
				changes = append(changes, fmt.Sprintf("%s is now %s (was %s)", x.label(), verdictWords(s.Verdict), verdictWords(o)))
			} else {
				changes = append(changes, fmt.Sprintf("%s: %s", x.label(), s.Reason))
			}
		}
	}
	return len(assets), changes, nil
}

func checkShariahAll(ctx context.Context, db *sql.DB) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, prefs FROM users WHERE id IN (
		SELECT user_id FROM invest_trades UNION SELECT user_id FROM invest_broker_holdings UNION SELECT user_id FROM invest_watch)`)
	if err != nil {
		return "", err
	}
	type person struct {
		id    int64
		prefs string
	}
	people, err := scanAll(rows, nil, func(r *sql.Rows) (p person, err error) {
		err = r.Scan(&p.id, &p.prefs)
		return
	})
	if err != nil {
		return "", err
	}
	a := &api{db: db}
	var stocks, changed, told int
	var failed []string
	for _, p := range people {
		var prefs struct {
			Modules []string `json:"modules"`
		}
		json.Unmarshal([]byte(p.prefs), &prefs)
		if !slices.Contains(prefs.Modules, "invest") {
			continue
		}
		n, changes, err := a.checkShariah(ctx, p.id)
		if err != nil {
			return "", err
		}
		stocks += n
		changed += len(changes)
		if len(changes) == 0 {
			continue
		}
		body := changes[0]
		if len(changes) > 1 {
			body = fmt.Sprintf("%d changes: %s", len(changes), strings.Join(changes, "; "))
		}
		if _, err := sendPush(ctx, db, p.id, notice{Title: "Shariah check", Body: truncateRunes(body, 300), URL: "/invest/holdings", Tag: "invest-shariah"}); err != nil {
			failed = append(failed, err.Error())
		} else {
			told++
		}
	}
	msg := fmt.Sprintf("Shariah: %d stocks checked, %d changes, %d people told", stocks, changed, told)
	if len(failed) > 0 {
		msg += " (" + failed[0] + ")"
	}
	return msg, nil
}

var screenRoutes = []koshRoute{
	{"GET /api/invest/assets/{id}", func(a *api) authedHandler { return a.getStock }},
	{"POST /api/invest/fundamentals", func(a *api) authedHandler { return a.addFundamentals }},
	{"POST /api/invest/business", func(a *api) authedHandler { return a.addBusiness }},
	{"GET /api/invest/index-lists", func(a *api) authedHandler { return a.getIndexLists }},
	{"POST /api/invest/index-lists", func(a *api) authedHandler { return a.addIndexList }},
}
