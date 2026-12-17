package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Dividends and purification. A company's income that isn't permissible
// (interest, mostly) taints the same share of its dividends; that share is
// given away. Kosh keeps each dividend with the purification percentage of
// its stock (from the figures, invest_screen.go), the amount to give away,
// and what was given: expenses in the "Dividend purification" category, as
// interest given away works in Money.
//
// A dividend comes in by hand (and adds the income to Money), from an
// income already in Money that looks like one, or from an agent.

type dividend struct {
	ID         int64       `json:"id"`
	Asset      investAsset `json:"asset"`
	ReceivedOn string      `json:"receivedOn"`
	Amount     int64       `json:"amount"` // what reached the bank, paise
	TDS        int64       `json:"tds"`    // tax held back, paise
	TxID       *int64      `json:"txId"`
	PurifyPct  *float64    `json:"purifyPct"` // nil: no figures yet
	Purify     *int64      `json:"purify"`    // to give away, paise
	By         string      `json:"by"`
	Note       string      `json:"note"`
}

type dividendSuggestion struct {
	TxID       int64  `json:"txId"`
	OccurredAt string `json:"occurredAt"`
	Amount     int64  `json:"amount"`
	Text       string `json:"text"`
	AssetID    *int64 `json:"assetId"` // a held stock it names, if any
	Symbol     string `json:"symbol,omitempty"`
}

type dividendsOut struct {
	Dividends []dividend `json:"dividends"`
	// To purify: what the dividends with known percentages owe, less what
	// was given. Unknown: dividends from stocks without figures yet.
	Owed          int64                `json:"owed"`
	Given         int64                `json:"given"`
	ToPurify      int64                `json:"toPurify"`
	UnknownCount  int                  `json:"unknownCount"`
	UnknownAmount int64                `json:"unknownAmount"`
	ThisYear      int64                `json:"thisYear"` // received in the current financial year
	Suggested     []dividendSuggestion `json:"suggested"`
}

func (a *api) loadDividends(ctx context.Context, uid int64) (dividendsOut, error) {
	out := dividendsOut{Dividends: []dividend{}, Suggested: []dividendSuggestion{}}
	rows, err := a.db.QueryContext(ctx, `SELECT d.id, d.received_on, d.amount, d.tds, d.transaction_id, d.purify_bp, d.added_by, d.note, `+assetCols+`
		FROM invest_dividends d JOIN invest_assets x ON x.id = d.asset_id WHERE d.user_id = ? ORDER BY d.received_on DESC, d.id DESC`, uid)
	list, err := scanAll(rows, err, func(r *sql.Rows) (d dividend, err error) {
		var bp sql.NullInt64
		err = r.Scan(append([]any{&d.ID, &d.ReceivedOn, &d.Amount, &d.TDS, &d.TxID, &bp, &d.By, &d.Note}, scanAsset(&d.Asset)...)...)
		if bp.Valid {
			p := float64(bp.Int64) / 100
			d.PurifyPct = &p
		}
		return
	})
	if err != nil {
		return out, err
	}
	// Percentages not known when a dividend was recorded come from the
	// figures Kosh has now.
	var missing []investAsset
	seen := map[int64]bool{}
	for _, d := range list {
		if d.PurifyPct == nil && !seen[d.Asset.ID] {
			seen[d.Asset.ID] = true
			missing = append(missing, d.Asset)
		}
	}
	st, err := a.shariahFor(ctx, uid, missing)
	if err != nil {
		return out, err
	}
	fy := financialYearStart(reminderToday())
	for i := range list {
		d := &list[i]
		if d.PurifyPct == nil {
			if s := st[d.Asset.ID]; s != nil && s.Purify != nil {
				d.PurifyPct = s.Purify
			}
		}
		if d.PurifyPct != nil {
			p := int64(math.Round(float64(d.Amount+d.TDS) * *d.PurifyPct / 100))
			d.Purify = &p
			out.Owed += p
		} else {
			out.UnknownCount++
			out.UnknownAmount += d.Amount + d.TDS
		}
		if d.ReceivedOn >= fy {
			out.ThisYear += d.Amount + d.TDS
		}
	}
	out.Dividends = list
	err = a.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(t.amount), 0) FROM transactions t JOIN categories c ON c.id = t.category_id
		WHERE t.user_id = ? AND t.kind = 'expense' AND c.role = 'purify'`, uid).Scan(&out.Given)
	if err != nil {
		return out, err
	}
	out.ToPurify = max(out.Owed-out.Given, 0)
	out.Suggested, err = a.dividendSuggestions(ctx, uid)
	return out, err
}

// financialYearStart: 1 April of the Indian financial year that day is in.
func financialYearStart(t time.Time) string {
	y := t.Year()
	if t.Month() < time.April {
		y--
	}
	return fmt.Sprintf("%d-04-01", y)
}

var dividendWordRe = regexp.MustCompile(`(?i)\b(div|dividend|divd|int\s*div|final\s*div|interim)\b`)
var achRe = regexp.MustCompile(`(?i)\b(ach|nach|ecs)\b`)

// dividendSuggestions: incomes in Money from the last 400 days that look
// like dividends and aren't linked to one yet.
func (a *api) dividendSuggestions(ctx context.Context, uid int64) ([]dividendSuggestion, error) {
	out := []dividendSuggestion{}
	list, err := a.loadHoldings(ctx, uid)
	if err != nil {
		return out, err
	}
	type name struct {
		id      int64
		symbol  string
		needles []string
	}
	var names []name
	for _, h := range list {
		if h.Kind != "stock" {
			continue
		}
		n := name{id: h.ID, symbol: h.Symbol}
		if len(h.Symbol) >= 3 {
			n.needles = append(n.needles, strings.ToLower(h.Symbol))
		}
		if words := strings.Fields(strings.ToLower(h.Name)); len(words) >= 2 {
			n.needles = append(n.needles, words[0]+" "+words[1])
		}
		names = append(names, n)
	}
	since := reminderToday().AddDate(0, 0, -400).Format(dateLayout)
	rows, err := a.db.QueryContext(ctx, `SELECT t.id, t.occurred_at, t.amount, t.note, t.payee FROM transactions t LEFT JOIN categories c ON c.id = t.category_id
		WHERE t.user_id = ? AND t.kind = 'income' AND t.occurred_at >= ? AND COALESCE(c.role, '') NOT IN ('interest', 'forgiven')
		AND t.id NOT IN (SELECT transaction_id FROM invest_dividends WHERE user_id = ? AND transaction_id IS NOT NULL)
		ORDER BY t.occurred_at DESC LIMIT 500`, uid, since, uid)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var s dividendSuggestion
		var note, payee string
		if err := rows.Scan(&s.TxID, &s.OccurredAt, &s.Amount, &note, &payee); err != nil {
			return out, err
		}
		text := strings.TrimSpace(note + " " + payee)
		low := strings.ToLower(text)
		var match *name
		for i := range names {
			for _, n := range names[i].needles {
				if strings.Contains(low, n) {
					match = &names[i]
				}
			}
		}
		if !dividendWordRe.MatchString(text) && (match == nil || !achRe.MatchString(text)) {
			continue
		}
		s.Text = truncateRunes(text, 120)
		if match != nil {
			s.AssetID, s.Symbol = &match.id, match.symbol
		}
		out = append(out, s)
		if len(out) >= 20 {
			break
		}
	}
	return out, rows.Err()
}

// GET /api/invest/dividends
func (a *api) getDividends(w http.ResponseWriter, r *http.Request, uid int64) {
	out, err := a.loadDividends(r.Context(), uid)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type dividendIn struct {
	assetRef
	AssetID       int64  `json:"assetId"`
	ReceivedOn    string `json:"receivedOn"`
	Amount        int64  `json:"amount"`
	TDS           int64  `json:"tds"`
	AccountID     int64  `json:"accountId"`     // add the income to Money in this account
	TransactionID int64  `json:"transactionId"` // or link the income already there
	Note          string `json:"note"`
	By            string `json:"by"`
}

// addDividend records one dividend. With an account it also adds the
// income to Money; with a transaction it links the income already there.
func (a *api) addDividend(ctx context.Context, uid int64, in dividendIn) (int64, error) {
	var x investAsset
	var err error
	if in.AssetID != 0 {
		x, err = a.loadAsset(ctx, in.AssetID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errValidation("No such stock")
		}
	} else {
		in.Kind = "stock"
		if err := in.assetRef.clean(); err != nil {
			return 0, err
		}
		if in.ISIN == "" && in.Symbol == "" {
			return 0, errValidation("Say which stock paid it")
		}
		var id int64
		if id, err = assetID(ctx, a.db, in.assetRef); err == nil {
			x, err = a.loadAsset(ctx, id)
		}
	}
	if err != nil {
		return 0, err
	}
	if in.Amount <= 0 || in.Amount > maxAmount || in.TDS < 0 || in.TDS > maxAmount {
		return 0, errValidation("Enter the amount that reached your bank")
	}
	on, err := time.Parse(dateLayout, in.ReceivedOn)
	if err != nil || on.After(reminderToday()) {
		return 0, errValidation("Pick the day it was paid (not in the future)")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var txID any
	switch {
	case in.TransactionID != 0:
		var amount int64
		err := tx.QueryRowContext(ctx, `SELECT amount FROM transactions WHERE id = ? AND user_id = ? AND kind = 'income'`, in.TransactionID, uid).Scan(&amount)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, errValidation("That income isn't in Money")
		}
		if err != nil {
			return 0, err
		}
		cat, err := ensureRoleCategory(ctx, tx, uid, "dividend")
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE transactions SET category_id = ? WHERE id = ? AND user_id = ?`, cat, in.TransactionID, uid); err != nil {
			return 0, err
		}
		txID = in.TransactionID
	case in.AccountID != 0:
		if !a.ownsAccount(ctx, uid, in.AccountID) {
			return 0, errValidation("Pick the account it was paid into")
		}
		cat, err := ensureRoleCategory(ctx, tx, uid, "dividend")
		if err != nil {
			return 0, err
		}
		res, err := insertTx(ctx, tx, uid, transaction{Kind: "income", Amount: in.Amount, AccountID: in.AccountID, CategoryID: &cat,
			Note: "Dividend from " + x.label(), OccurredAt: in.ReceivedOn + "T12:00", Source: "manual"})
		if err != nil {
			return 0, err
		}
		id, _ := res.LastInsertId()
		txID = id
	}
	// The percentage to give away, as the figures say today.
	var bp any
	if st, err := a.shariahFor(ctx, uid, []investAsset{x}); err == nil && st[x.ID] != nil && st[x.ID].Purify != nil {
		bp = int64(math.Round(*st[x.ID].Purify * 100))
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO invest_dividends (user_id, asset_id, received_on, amount, tds, transaction_id, purify_bp, added_by, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		uid, x.ID, in.ReceivedOn, in.Amount, in.TDS, txID, bp, truncateRunes(cmpOr(strings.TrimSpace(in.By), "You"), 60), truncateRunes(strings.TrimSpace(in.Note), 280)).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, errValidation("That income is already a dividend")
		}
		return 0, err
	}
	return id, tx.Commit()
}

// POST /api/invest/dividends
func (a *api) postDividend(w http.ResponseWriter, r *http.Request, uid int64) {
	var in dividendIn
	if !readJSON(w, r, &in) {
		return
	}
	in.By = "You"
	if _, err := a.addDividend(r.Context(), uid, in); err != nil {
		respondErr(w, err)
		return
	}
	a.getDividends(w, r, uid)
}

// DELETE /api/invest/dividends/{id}: the dividend goes; its income stays in
// Money.
func (a *api) deleteDividend(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	res, err := a.db.ExecContext(r.Context(), `DELETE FROM invest_dividends WHERE id = ? AND user_id = ?`, id, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	a.getDividends(w, r, uid)
}

// POST /api/invest/purify: record giving away the tainted share, as an
// expense in Money.
func (a *api) payPurification(w http.ResponseWriter, r *http.Request, uid int64) {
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
	if _, err := time.Parse(localTimeLayout, in.OccurredAt); err != nil {
		respondErr(w, errValidation("Pick when you gave it"))
		return
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	cat, err := ensureRoleCategory(ctx, tx, uid, "purify")
	if err != nil {
		serverError(w, err)
		return
	}
	note := truncateRunes(strings.TrimSpace(in.Note), 280)
	if note == "" {
		note = "Purification of dividends"
	}
	if _, err := insertTx(ctx, tx, uid, transaction{Kind: "expense", Amount: in.Amount, AccountID: in.AccountID, CategoryID: &cat, Note: note, OccurredAt: in.OccurredAt, Source: "manual"}); err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	a.getDividends(w, r, uid)
}

// dividendsFor: one stock's dividends, for its page.
func (a *api) dividendsFor(ctx context.Context, uid, assetID int64) ([]dividend, error) {
	all, err := a.loadDividends(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := []dividend{}
	for _, d := range all.Dividends {
		if d.Asset.ID == assetID {
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReceivedOn > out[j].ReceivedOn })
	return out, nil
}

var dividendRoutes = []koshRoute{
	{"GET /api/invest/dividends", func(a *api) authedHandler { return a.getDividends }},
	{"POST /api/invest/dividends", func(a *api) authedHandler { return a.postDividend }},
	{"DELETE /api/invest/dividends/{id}", func(a *api) authedHandler { return a.deleteDividend }},
	{"POST /api/invest/purify", func(a *api) authedHandler { return a.payPurification }},
}
