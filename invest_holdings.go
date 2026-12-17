package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Shares and funds: assets, trades, what's held, the watchlist, and the
// read-only Zerodha sync.
//
// Quantities are thousandths of a unit (fund units have three decimals);
// amounts are paise. For a broker that has been synced, the broker's own
// view of what is held wins; its trades (from a tradebook) are history.
// Everything else is worked out from trades, at average cost.

const (
	brokerOwn     = "own"
	brokerZerodha = "zerodha"
)

var (
	isinRe   = regexp.MustCompile(`^IN[A-Z0-9]{9}[0-9]$`)
	symbolRe = regexp.MustCompile(`^[A-Z0-9&_.\-]{1,30}$`)
)

var assetKinds = map[string]bool{"stock": true, "etf": true, "fund": true}

type assetRef struct {
	ISIN     string `json:"isin"`
	Symbol   string `json:"symbol"`
	Exchange string `json:"exchange"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

func (ref *assetRef) clean() error {
	ref.ISIN = strings.ToUpper(strings.TrimSpace(ref.ISIN))
	ref.Symbol = strings.ToUpper(strings.TrimSpace(ref.Symbol))
	ref.Exchange = strings.ToUpper(strings.TrimSpace(ref.Exchange))
	ref.Name = truncateRunes(strings.TrimSpace(ref.Name), 120)
	ref.Kind = strings.TrimSpace(ref.Kind)
	if ref.Kind == "" {
		ref.Kind = "stock"
	}
	if !assetKinds[ref.Kind] {
		return errValidation("Kind is stock, etf or fund")
	}
	if ref.ISIN != "" && !isinRe.MatchString(ref.ISIN) {
		return errValidation("That ISIN doesn't look right: it's 12 characters starting with IN")
	}
	if ref.Symbol != "" && !symbolRe.MatchString(ref.Symbol) {
		return errValidation("That symbol doesn't look right")
	}
	if ref.Exchange != "" && ref.Exchange != "NSE" && ref.Exchange != "BSE" {
		return errValidation("Exchange is NSE or BSE")
	}
	if ref.ISIN == "" && ref.Symbol == "" && ref.Name == "" {
		return errValidation("Give its symbol or name")
	}
	return nil
}

type queryExecRower interface {
	execer
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// assetID finds the instrument or adds it. The ISIN is the real identity:
// a symbol-only asset gains the ISIN when one turns up.
func assetID(ctx context.Context, q queryExecRower, ref assetRef) (int64, error) {
	if err := ref.clean(); err != nil {
		return 0, err
	}
	var id int64
	fill := func() error {
		_, err := q.ExecContext(ctx, `UPDATE invest_assets SET
			symbol = CASE WHEN symbol = '' THEN ? ELSE symbol END,
			exchange = CASE WHEN exchange = '' THEN ? ELSE exchange END,
			name = CASE WHEN name = '' THEN ? ELSE name END
			WHERE id = ?`, ref.Symbol, ref.Exchange, ref.Name, id)
		return err
	}
	found := func(err error) (bool, error) {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	}
	insert := func(key string) (int64, error) {
		var isin any
		if ref.ISIN != "" {
			isin = ref.ISIN
		}
		err := q.QueryRowContext(ctx, `INSERT INTO invest_assets (key, isin, symbol, exchange, name, kind) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET name = CASE WHEN invest_assets.name = '' THEN excluded.name ELSE invest_assets.name END
			RETURNING id`, key, isin, ref.Symbol, ref.Exchange, ref.Name, ref.Kind).Scan(&id)
		return id, err
	}

	switch {
	case ref.ISIN != "":
		if ok, err := found(q.QueryRowContext(ctx, `SELECT id FROM invest_assets WHERE isin = ?`, ref.ISIN).Scan(&id)); err != nil || ok {
			if ok {
				err = fill()
			}
			return id, err
		}
		if ref.Symbol != "" {
			ok, err := found(q.QueryRowContext(ctx, `SELECT id FROM invest_assets WHERE isin IS NULL AND symbol = ? AND (exchange = ? OR exchange = '' OR ? = '') ORDER BY id LIMIT 1`,
				ref.Symbol, ref.Exchange, ref.Exchange).Scan(&id))
			if err != nil {
				return 0, err
			}
			if ok {
				_, err = q.ExecContext(ctx, `UPDATE invest_assets SET isin = ?, key = ? WHERE id = ?`, ref.ISIN, "isin:"+ref.ISIN, id)
				if err == nil {
					err = fill()
				}
				return id, err
			}
		}
		return insert("isin:" + ref.ISIN)
	case ref.Symbol != "":
		ok, err := found(q.QueryRowContext(ctx, `SELECT id FROM invest_assets WHERE symbol = ? AND (exchange = ? OR exchange = '' OR ? = '') ORDER BY isin IS NULL, id LIMIT 1`,
			ref.Symbol, ref.Exchange, ref.Exchange).Scan(&id))
		if err != nil || ok {
			if ok {
				err = fill()
			}
			return id, err
		}
		return insert("sym:" + ref.Exchange + ":" + ref.Symbol)
	default:
		return insert("name:" + strings.ToLower(ref.Name))
	}
}

type investAsset struct {
	ID       int64   `json:"id"`
	ISIN     *string `json:"isin"`
	Symbol   string  `json:"symbol"`
	Exchange string  `json:"exchange"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
}

// label is how a person would name it: the symbol, else the name.
func (x investAsset) label() string {
	if x.Symbol != "" {
		return x.Symbol
	}
	return x.Name
}

// ---- Holdings ----

type holding struct {
	investAsset
	Broker   string        `json:"broker"`
	Qty      float64       `json:"qty"`
	Cost     int64         `json:"cost"`
	Value    *int64        `json:"value"`
	PricedOn *string       `json:"pricedOn"`
	Shariah  *shariahBrief `json:"shariah,omitempty"`
	qtyMilli int64
}

type brokerSync struct {
	SyncedAt string `json:"syncedAt"`
	Holdings int64  `json:"holdings"`
	Note     string `json:"note"`
}

const assetCols = `x.id, x.isin, x.symbol, x.exchange, x.name, x.kind`

func scanAsset(dest *investAsset) []any {
	return []any{&dest.ID, &dest.ISIN, &dest.Symbol, &dest.Exchange, &dest.Name, &dest.Kind}
}

func (a *api) brokerSyncs(ctx context.Context, uid int64) (map[string]brokerSync, error) {
	out := map[string]brokerSync{}
	rows, err := a.db.QueryContext(ctx, `SELECT broker, synced_at, holdings, note FROM invest_broker_syncs WHERE user_id = ?`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b string
		var s brokerSync
		if err := rows.Scan(&b, &s.SyncedAt, &s.Holdings, &s.Note); err != nil {
			return nil, err
		}
		out[b] = s
	}
	return out, rows.Err()
}

// loadHoldings is everything held now, largest first.
func (a *api) loadHoldings(ctx context.Context, uid int64) ([]holding, error) {
	synced, err := a.brokerSyncs(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := []holding{}

	// What synced brokers say is held.
	rows, err := a.db.QueryContext(ctx, `SELECT `+assetCols+`, h.broker, h.qty_milli, h.cost, h.value, h.priced_on
		FROM invest_broker_holdings h JOIN invest_assets x ON x.id = h.asset_id WHERE h.user_id = ?`, uid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var h holding
		if err := rows.Scan(append(scanAsset(&h.investAsset), &h.Broker, &h.qtyMilli, &h.Cost, &h.Value, &h.PricedOn)...); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// The rest from trades, at average cost: a sale takes its share of cost.
	type pos struct {
		holding
		order int
	}
	derived := map[[2]any]*pos{}
	rows, err = a.db.QueryContext(ctx, `SELECT `+assetCols+`, t.broker, t.side, t.qty_milli, t.amount, t.charges
		FROM invest_trades t JOIN invest_assets x ON x.id = t.asset_id WHERE t.user_id = ? ORDER BY t.traded_on, t.id`, uid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var x investAsset
		var broker, side string
		var qty, amount, charges int64
		if err := rows.Scan(append(scanAsset(&x), &broker, &side, &qty, &amount, &charges)...); err != nil {
			rows.Close()
			return nil, err
		}
		if _, ok := synced[broker]; ok {
			continue
		}
		k := [2]any{broker, x.ID}
		p := derived[k]
		if p == nil {
			p = &pos{holding: holding{investAsset: x, Broker: broker}, order: len(derived)}
			derived[k] = p
		}
		if side == "buy" {
			p.qtyMilli += qty
			p.Cost += amount + charges
		} else if p.qtyMilli > 0 {
			sold := min(qty, p.qtyMilli)
			p.Cost -= p.Cost * sold / p.qtyMilli
			p.qtyMilli -= sold
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	list := make([]*pos, 0, len(derived))
	for _, p := range derived {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].order < list[j].order })
	for _, p := range list {
		if p.qtyMilli > 0 {
			out = append(out, p.holding)
		}
	}

	// A price seen in any broker's sync values the same asset held elsewhere.
	type seen struct {
		perMilli float64
		on       *string
	}
	prices := map[int64]seen{}
	for _, h := range out {
		if h.Value != nil && h.qtyMilli > 0 {
			prices[h.ID] = seen{float64(*h.Value) / float64(h.qtyMilli), h.PricedOn}
		}
	}
	for i := range out {
		h := &out[i]
		h.Qty = float64(h.qtyMilli) / 1000
		if h.Value == nil {
			if p, ok := prices[h.ID]; ok {
				v := int64(math.Round(p.perMilli * float64(h.qtyMilli)))
				h.Value, h.PricedOn = &v, p.on
			}
		}
	}
	// The day's market price, when it's newer than the broker's.
	if err := a.priceHoldings(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func worth(h holding) int64 {
	if h.Value != nil {
		return *h.Value
	}
	return h.Cost
}

type holdingTotals struct {
	Count    int   `json:"count"`
	Cost     int64 `json:"cost"`
	Value    int64 `json:"value"` // priced ones at their price, the rest at cost
	Unpriced int   `json:"unpriced"`
	// By the last Shariah check: halal, and not halal or doubtful.
	Halal   int `json:"halal"`
	Flagged int `json:"flagged"`
}

func totalHoldings(list []holding) holdingTotals {
	t := holdingTotals{Count: len(list)}
	for _, h := range list {
		t.Cost += h.Cost
		t.Value += worth(h)
		if h.Value == nil {
			t.Unpriced++
		}
	}
	return t
}

// GET /api/invest/holdings
func (a *api) getHoldings(w http.ResponseWriter, r *http.Request, uid int64) {
	ctx := r.Context()
	list, err := a.loadHoldings(ctx, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	synced, err := a.brokerSyncs(ctx, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	key, secret := kiteKeys()
	zerodha := map[string]any{"configured": key != "" && secret != "", "sync": nil}
	if s, ok := synced[brokerZerodha]; ok {
		zerodha["sync"] = s
	}
	watch, err := a.loadWatch(ctx, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	if err := a.briefShariah(ctx, uid, list, watch); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"holdings": list, "totals": totalHoldings(list), "zerodha": zerodha, "watch": watch})
}

// ---- Trades ----

type investTrade struct {
	ID       int64       `json:"id"`
	Asset    investAsset `json:"asset"`
	Broker   string      `json:"broker"`
	Side     string      `json:"side"`
	Qty      float64     `json:"qty"`
	Amount   int64       `json:"amount"`
	Charges  int64       `json:"charges"`
	TradedOn string      `json:"tradedOn"`
	Source   string      `json:"source"`
	Note     string      `json:"note"`
}

// GET /api/invest/trades?asset=ID: newest first, at most 500.
func (a *api) listTrades(w http.ResponseWriter, r *http.Request, uid int64) {
	q := `SELECT t.id, ` + assetCols + `, t.broker, t.side, t.qty_milli, t.amount, t.charges, t.traded_on, t.source, t.note
		FROM invest_trades t JOIN invest_assets x ON x.id = t.asset_id WHERE t.user_id = ?`
	args := []any{uid}
	if s := r.URL.Query().Get("asset"); s != "" {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			respondErr(w, errValidation("asset is a number"))
			return
		}
		q += ` AND t.asset_id = ?`
		args = append(args, id)
	}
	rows, err := a.db.QueryContext(r.Context(), q+` ORDER BY t.traded_on DESC, t.id DESC LIMIT 500`, args...)
	if err != nil {
		serverError(w, err)
		return
	}
	defer rows.Close()
	out := []investTrade{}
	for rows.Next() {
		var t investTrade
		var qty int64
		if err := rows.Scan(append(append([]any{&t.ID}, scanAsset(&t.Asset)...), &t.Broker, &t.Side, &qty, &t.Amount, &t.Charges, &t.TradedOn, &t.Source, &t.Note)...); err != nil {
			serverError(w, err)
			return
		}
		t.Qty = float64(qty) / 1000
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type tradeIn struct {
	assetRef
	Side     string  `json:"side"`
	Qty      float64 `json:"qty"`
	Amount   int64   `json:"amount"` // paise, for the whole lot, before charges
	Charges  int64   `json:"charges"`
	TradedOn string  `json:"tradedOn"`
	Note     string  `json:"note"`
}

// POST /api/invest/trades: something bought or sold outside a synced
// broker, or held from before (a buy at what it cost).
func (a *api) createTrade(w http.ResponseWriter, r *http.Request, uid int64) {
	var in tradeIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Side == "" {
		in.Side = "buy"
	}
	if in.Side != "buy" && in.Side != "sell" {
		respondErr(w, errValidation("Side is buy or sell"))
		return
	}
	qty := int64(math.Round(in.Qty * 1000))
	switch {
	case qty <= 0 || in.Qty > 1e9:
		respondErr(w, errValidation("How many units?"))
		return
	case in.Amount <= 0 || in.Amount > 1e14:
		respondErr(w, errValidation("How much was it for?"))
		return
	case in.Charges < 0 || in.Charges > in.Amount:
		respondErr(w, errValidation("Charges look wrong"))
		return
	}
	if in.TradedOn == "" {
		in.TradedOn = todayStr()
	}
	if d, err := time.Parse(dateLayout, in.TradedOn); err != nil || in.TradedOn > todayStr() || d.Year() < 1990 {
		respondErr(w, errValidation("Pick the date it happened"))
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	asset, err := assetID(ctx, tx, in.assetRef)
	if err != nil {
		respondErr(w, err)
		return
	}
	if in.Side == "sell" {
		var held int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE side WHEN 'buy' THEN qty_milli ELSE -qty_milli END), 0)
			FROM invest_trades WHERE user_id = ? AND asset_id = ? AND broker = ?`, uid, asset, brokerOwn).Scan(&held); err != nil {
			serverError(w, err)
			return
		}
		if qty > held {
			respondErr(w, errValidation(fmt.Sprintf("You hold %s of it here", strconv.FormatFloat(float64(max(held, 0))/1000, 'f', -1, 64))))
			return
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO invest_trades (user_id, asset_id, broker, side, qty_milli, amount, charges, traded_on, source, note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'manual', ?)`, uid, asset, brokerOwn, in.Side, qty, in.Amount, in.Charges, in.TradedOn, truncateRunes(strings.TrimSpace(in.Note), 280))
	if err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id, "assetId": asset})
}

// DELETE /api/invest/trades/{id}
func (a *api) deleteTrade(w http.ResponseWriter, r *http.Request, uid int64) {
	a.deleteOwned(w, r, uid, "invest_trades")
}

// ---- Tradebook import ----

const maxTradebookBytes = 4 << 20

type tradebookResult struct {
	Added      int      `json:"added"`
	Duplicates int      `json:"duplicates"`
	Ignored    int      `json:"ignored"` // futures, options, currency, commodity
	Problems   []string `json:"problems"`
}

// POST /api/invest/tradebook {csv}: Zerodha Console's tradebook export.
// Rows already imported are skipped by their trade id, so importing the
// same file twice adds nothing.
func (a *api) importTradebook(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		CSV string `json:"csv"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTradebookBytes)).Decode(&in); err != nil {
		respondErr(w, errValidation("That file is too big or not a tradebook"))
		return
	}
	out, err := a.addTradebook(r.Context(), uid, in.CSV)
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) addTradebook(ctx context.Context, uid int64, text string) (tradebookResult, error) {
	out := tradebookResult{Problems: []string{}}
	cr := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	head, err := cr.Read()
	if err != nil {
		return out, errValidation("That file is empty")
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	for _, need := range []string{"symbol", "trade_date", "trade_type", "quantity", "price"} {
		if _, ok := col[need]; !ok {
			return out, errValidation("That isn't a Zerodha tradebook: download it from Console → Reports → Tradebook")
		}
	}
	get := func(row []string, k string) string {
		if i, ok := col[k]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	problem := func(line int, msg string) {
		if len(out.Problems) < 5 {
			out.Problems = append(out.Problems, fmt.Sprintf("Row %d: %s", line, msg))
		}
	}

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	line := 1
	for {
		row, err := cr.Read()
		if err == io.EOF {
			break
		}
		line++
		if err != nil {
			problem(line, "couldn't read it")
			continue
		}
		seg := strings.ToUpper(get(row, "segment"))
		if seg != "" && seg != "EQ" && seg != "MF" {
			out.Ignored++
			continue
		}
		side := strings.ToLower(get(row, "trade_type"))
		if side != "buy" && side != "sell" {
			problem(line, "trade type isn't buy or sell")
			continue
		}
		qty, err1 := strconv.ParseFloat(strings.ReplaceAll(get(row, "quantity"), ",", ""), 64)
		price, err2 := strconv.ParseFloat(strings.ReplaceAll(get(row, "price"), ",", ""), 64)
		if err1 != nil || err2 != nil || qty <= 0 || price < 0 {
			problem(line, "quantity or price isn't a number")
			continue
		}
		day, ok := parseTradeDate(get(row, "trade_date"))
		if !ok {
			problem(line, "date isn't readable")
			continue
		}
		kind := "stock"
		if seg == "MF" {
			kind = "fund"
		}
		ref := assetRef{ISIN: get(row, "isin"), Symbol: get(row, "symbol"), Exchange: get(row, "exchange"), Kind: kind}
		if ref.Exchange != "" && ref.Exchange != "NSE" && ref.Exchange != "BSE" {
			ref.Exchange = ""
		}
		if !isinRe.MatchString(strings.ToUpper(ref.ISIN)) {
			ref.ISIN = ""
		}
		if !symbolRe.MatchString(strings.ToUpper(ref.Symbol)) {
			ref.Name, ref.Symbol = ref.Symbol, ""
		}
		asset, err := assetID(ctx, tx, ref)
		if err != nil {
			problem(line, "no symbol")
			continue
		}
		ext := get(row, "trade_id")
		if ext == "" {
			ext = strings.Join([]string{"row", get(row, "symbol"), day, side, get(row, "quantity"), get(row, "price"), get(row, "order_execution_time")}, "|")
		}
		qm := int64(math.Round(qty * 1000))
		res, err := tx.ExecContext(ctx, `INSERT INTO invest_trades (user_id, asset_id, broker, side, qty_milli, amount, traded_on, source, external_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'tradebook', ?) ON CONFLICT DO NOTHING`,
			uid, asset, brokerZerodha, side, qm, int64(math.Round(qty*price*100)), day, ext)
		if err != nil {
			return out, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			out.Duplicates++
		} else {
			out.Added++
		}
	}
	if out.Added == 0 && out.Duplicates == 0 && len(out.Problems) > 0 {
		return out, errValidation("Nothing in that file could be read. " + out.Problems[0])
	}
	return out, tx.Commit()
}

func parseTradeDate(s string) (string, bool) {
	if len(s) > 10 {
		s = s[:10]
	}
	for _, layout := range []string{dateLayout, "02-01-2006", "02/01/2006", "2006/01/02"} {
		if d, err := time.Parse(layout, s); err == nil {
			return d.Format(dateLayout), true
		}
	}
	return "", false
}

// ---- Watchlist ----

type watched struct {
	investAsset
	Note    string        `json:"note"`
	AddedAt string        `json:"addedAt"`
	Price   *float64      `json:"price"` // rupees, the last close Kosh has
	PriceOn *string       `json:"priceOn"`
	Shariah *shariahBrief `json:"shariah,omitempty"`
}

func (a *api) loadWatch(ctx context.Context, uid int64) ([]watched, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT `+assetCols+`, w.note, w.created_at FROM invest_watch w JOIN invest_assets x ON x.id = w.asset_id
		WHERE w.user_id = ? ORDER BY w.created_at DESC`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []watched{}
	for rows.Next() {
		var x watched
		if err := rows.Scan(append(scanAsset(&x.investAsset), &x.Note, &x.AddedAt)...); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// POST /api/invest/watch {symbol, name, isin, exchange, kind, note}
func (a *api) addWatch(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		assetRef
		Note string `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	id, err := assetID(ctx, tx, in.assetRef)
	if err != nil {
		respondErr(w, err)
		return
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM invest_watch WHERE user_id = ?`, uid).Scan(&n); err != nil {
		serverError(w, err)
		return
	}
	if n >= 200 {
		respondErr(w, errValidation("You're watching 200 already: take some off first"))
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO invest_watch (user_id, asset_id, note) VALUES (?, ?, ?)
		ON CONFLICT(user_id, asset_id) DO UPDATE SET note = excluded.note`, uid, id, truncateRunes(strings.TrimSpace(in.Note), 280)); err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"assetId": id})
}

// DELETE /api/invest/watch/{id}: the asset id.
func (a *api) removeWatch(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `DELETE FROM invest_watch WHERE user_id = ? AND asset_id = ?`, uid, id); err != nil {
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Zerodha (Kite Connect), read only ----
//
// The owner makes a Kite Connect app and sets KITE_API_KEY and
// KITE_API_SECRET; its redirect URL is https://<kosh>/api/invest/kite/callback.
// "Sync" sends them through Kite's own login. Kosh swaps the one-time token
// for a session, reads holdings and fund holdings, then logs that session
// out: no Zerodha token is kept, and no order endpoint is ever called.

var (
	kiteLoginURL = "https://kite.zerodha.com/connect/login"
	kiteAPIURL   = "https://api.kite.trade"
	kiteClient   = &http.Client{Timeout: 20 * time.Second}
)

const kiteStateCookie = "kosh_kite_state"

func kiteKeys() (key, secret string) {
	return strings.TrimSpace(os.Getenv("KITE_API_KEY")), strings.TrimSpace(os.Getenv("KITE_API_SECRET"))
}

func kiteCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: kiteStateCookie, Value: value, Path: "/api/invest/kite", MaxAge: maxAge, HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode}
}

func kiteBack(w http.ResponseWriter, r *http.Request, q url.Values) {
	http.Redirect(w, r, "/invest/holdings?"+q.Encode(), http.StatusFound)
}

// GET /api/invest/kite/start: a page the app navigates to.
func (a *api) startKite(w http.ResponseWriter, r *http.Request) {
	if _, err := a.sessionUser(r); err != nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	key, secret := kiteKeys()
	if key == "" || secret == "" {
		kiteBack(w, r, url.Values{"kite": {"setup"}})
		return
	}
	state, err := randomURLToken()
	if err != nil {
		serverError(w, err)
		return
	}
	http.SetCookie(w, kiteCookie(r, state, 600))
	q := url.Values{"v": {"3"}, "api_key": {key}, "redirect_params": {"state=" + state}}
	http.Redirect(w, r, kiteLoginURL+"?"+q.Encode(), http.StatusFound)
}

// GET /api/invest/kite/callback?status=success&request_token=…&state=…
func (a *api) kiteCallback(w http.ResponseWriter, r *http.Request) {
	var state string
	if c, err := r.Cookie(kiteStateCookie); err == nil {
		state = c.Value
	}
	http.SetCookie(w, kiteCookie(r, "", -1))
	fail := func(msg string) { kiteBack(w, r, url.Values{"kite": {"error"}, "msg": {msg}}) }

	uid, err := a.sessionUser(r)
	if err != nil {
		fail("Sign in to Kosh, then sync again.")
		return
	}
	q := r.URL.Query()
	if q.Get("status") != "success" || q.Get("request_token") == "" {
		fail("Zerodha login was cancelled.")
		return
	}
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 {
		fail("That took too long. Try again.")
		return
	}
	key, secret := kiteKeys()
	if key == "" || secret == "" {
		kiteBack(w, r, url.Values{"kite": {"setup"}})
		return
	}
	n, err := a.syncKite(r.Context(), uid, key, secret, q.Get("request_token"))
	if err != nil {
		log.Printf("kite sync: %v", err)
		var ke kiteError
		if errors.As(err, &ke) && ke.message != "" {
			fail("Zerodha said: " + ke.message)
		} else {
			fail("Couldn't read your holdings from Zerodha. Try again.")
		}
		return
	}
	kiteBack(w, r, url.Values{"kite": {"ok"}, "n": {strconv.Itoa(n)}})
}

type kiteError struct{ message string }

func (e kiteError) Error() string { return "kite: " + e.message }

type kiteResp[T any] struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

func kiteDo[T any](ctx context.Context, req *http.Request) (T, error) {
	var out kiteResp[T]
	req.Header.Set("X-Kite-Version", "3")
	resp, err := kiteClient.Do(req.WithContext(ctx))
	if err != nil {
		return out.Data, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return out.Data, fmt.Errorf("kite %s: status %d: %w", req.URL.Path, resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK || out.Status != "success" {
		return out.Data, kiteError{truncateRunes(out.Message, 200)}
	}
	return out.Data, nil
}

type kiteHolding struct {
	Symbol       string  `json:"tradingsymbol"`
	Exchange     string  `json:"exchange"`
	ISIN         string  `json:"isin"`
	Quantity     float64 `json:"quantity"`
	T1Quantity   float64 `json:"t1_quantity"`
	AveragePrice float64 `json:"average_price"`
	LastPrice    float64 `json:"last_price"`
}

type kiteFund struct {
	Folio        string  `json:"folio"`
	Fund         string  `json:"fund"`
	Symbol       string  `json:"tradingsymbol"` // the fund's ISIN
	Quantity     float64 `json:"quantity"`
	AveragePrice float64 `json:"average_price"`
	LastPrice    float64 `json:"last_price"`
}

// syncKite swaps the request token, reads holdings and replaces the
// Zerodha snapshot. It returns how many holdings there are.
func (a *api) syncKite(ctx context.Context, uid int64, key, secret, requestToken string) (int, error) {
	sum := sha256.Sum256([]byte(key + requestToken + secret))
	form := url.Values{"api_key": {key}, "request_token": {requestToken}, "checksum": {hex.EncodeToString(sum[:])}}
	req, _ := http.NewRequest(http.MethodPost, kiteAPIURL+"/session/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	session, err := kiteDo[struct {
		AccessToken string `json:"access_token"`
	}](ctx, req)
	if err != nil {
		return 0, err
	}
	if session.AccessToken == "" {
		return 0, errors.New("kite: no access token")
	}
	defer func() {
		// Log the session out at once; it would otherwise last until 6 AM.
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		q := url.Values{"api_key": {key}, "access_token": {session.AccessToken}}
		req, _ := http.NewRequest(http.MethodDelete, kiteAPIURL+"/session/token?"+q.Encode(), nil)
		if _, err := kiteDo[bool](c, req); err != nil {
			log.Printf("kite logout: %v", err)
		}
	}()
	get := func(path string) *http.Request {
		req, _ := http.NewRequest(http.MethodGet, kiteAPIURL+path, nil)
		req.Header.Set("Authorization", "token "+key+":"+session.AccessToken)
		return req
	}
	stocks, err := kiteDo[[]kiteHolding](ctx, get("/portfolio/holdings"))
	if err != nil {
		return 0, err
	}
	note := ""
	funds, err := kiteDo[[]kiteFund](ctx, get("/mf/holdings"))
	if err != nil {
		log.Printf("kite mf holdings: %v", err)
		note = "Mutual funds couldn't be read this time."
		funds = nil
	}

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM invest_broker_holdings WHERE user_id = ? AND broker = ?`, uid, brokerZerodha); err != nil {
		return 0, err
	}
	today := todayStr()
	n := 0
	put := func(ref assetRef, qty, avg, last float64) error {
		qm := int64(math.Round(qty * 1000))
		if qm <= 0 {
			return nil
		}
		if !isinRe.MatchString(strings.ToUpper(ref.ISIN)) {
			ref.ISIN = ""
		}
		if !symbolRe.MatchString(strings.ToUpper(ref.Symbol)) {
			ref.Name, ref.Symbol = cmpOr(ref.Name, ref.Symbol), ""
		}
		if ref.Exchange != "NSE" && ref.Exchange != "BSE" {
			ref.Exchange = ""
		}
		id, err := assetID(ctx, tx, ref)
		if err != nil {
			return err
		}
		var value any
		if last > 0 {
			value = int64(math.Round(qty * last * 100))
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO invest_broker_holdings (user_id, broker, asset_id, qty_milli, cost, value, priced_on) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(user_id, broker, asset_id) DO UPDATE SET qty_milli = qty_milli + excluded.qty_milli, cost = cost + excluded.cost,
				value = CASE WHEN value IS NULL OR excluded.value IS NULL THEN NULL ELSE value + excluded.value END`,
			uid, brokerZerodha, id, qm, int64(math.Round(qty*avg*100)), value, today)
		if err == nil {
			n++
		}
		return err
	}
	for _, h := range stocks {
		if err := put(assetRef{ISIN: h.ISIN, Symbol: h.Symbol, Exchange: h.Exchange, Kind: "stock"}, h.Quantity+h.T1Quantity, h.AveragePrice, h.LastPrice); err != nil {
			return 0, err
		}
	}
	for _, f := range funds {
		if err := put(assetRef{ISIN: f.Symbol, Name: f.Fund, Kind: "fund"}, f.Quantity, f.AveragePrice, f.LastPrice); err != nil {
			return 0, err
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM invest_broker_holdings WHERE user_id = ? AND broker = ?`, uid, brokerZerodha).Scan(&count); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO invest_broker_syncs (user_id, broker, synced_at, holdings, note) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(user_id, broker) DO UPDATE SET synced_at = excluded.synced_at, holdings = excluded.holdings, note = excluded.note`,
		uid, brokerZerodha, time.Now().UTC().Format(timeLayout), count, note); err != nil {
		return 0, err
	}
	return count, tx.Commit()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

var holdingRoutes = []koshRoute{
	{"GET /api/invest/holdings", func(a *api) authedHandler { return a.getHoldings }},
	{"GET /api/invest/trades", func(a *api) authedHandler { return a.listTrades }},
	{"POST /api/invest/trades", func(a *api) authedHandler { return a.createTrade }},
	{"DELETE /api/invest/trades/{id}", func(a *api) authedHandler { return a.deleteTrade }},
	{"POST /api/invest/tradebook", func(a *api) authedHandler { return a.importTradebook }},
	{"POST /api/invest/watch", func(a *api) authedHandler { return a.addWatch }},
	{"DELETE /api/invest/watch/{id}", func(a *api) authedHandler { return a.removeWatch }},
}
