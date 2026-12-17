package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Market data for Invest, fetched by the invest-market job: closing prices
// for every NSE share and ETF (BSE's file when NSE's can't be had), fund
// NAVs from AMFI, gold and silver rates from IBJA, and the Nifty 500 list.
// All of it is public, free, and shared by everyone on this Kosh.
//
// Prices are in hundredths of a paisa (priceScale to the rupee), so a fund
// NAV like 31.9512 keeps its four decimals.

const (
	priceScale = 10_000
	// How far back prices are kept: a year and a bit, enough for a 200-day
	// average and the 52-week range.
	priceHistoryDays = 400
	marketUA         = "Kosh/1.0 (personal finance app)"
	marketBudget     = 50 * time.Second
	marketEquity     = "equity"
	marketFund       = "fund"
	indexNifty500    = "NIFTY 500"
	indexShariah500  = "NIFTY500 SHARIAH"
)

var (
	nseBhavURL   = "https://nsearchives.nseindia.com/content/cm/BhavCopy_NSE_CM_0_0_0_%s_F_0000.csv.zip"
	bseBhavURL   = "https://www.bseindia.com/download/BhavCopy/Equity/BhavCopy_BSE_CM_0_0_0_%s_F_0000.CSV"
	amfiNAVURL   = "https://portal.amfiindia.com/spages/NAVAll.txt"
	ibjaURL      = "https://ibjarates.com/"
	nifty500URL  = "https://nsearchives.nseindia.com/content/indices/ind_nifty500list.csv"
	marketClient = &http.Client{Timeout: 30 * time.Second, Transport: outsideClient.Transport, CheckRedirect: outsideClient.CheckRedirect}
)

// errNoFile: the source answered that there is no file for that day: a
// holiday, or not published yet.
var errNoFile = errors.New("no file for that day")

func marketGet(ctx context.Context, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", marketUA)
	res, err := marketClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, errNoFile
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", res.Request.URL.Host, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s sent more than %d MB", res.Request.URL.Host, limit>>20)
	}
	return b, nil
}

// toPrice reads "1234.5" as hundredths of a paisa.
func toPrice(s string) (int64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(s, ",", "")), 64)
	if err != nil || f <= 0 || math.IsInf(f, 0) || f > 1e9 {
		return 0, false
	}
	return int64(math.Round(f * priceScale)), true
}

// ---- Daily share prices ----

type bhavRow struct {
	isin, symbol, name, series string
	price, volume              int64
}

// nseSeries are the NSE series worth keeping: main board, trade-for-trade,
// and SME. Bonds, gold bonds, REIT units and the like are left out.
var nseSeries = map[string]bool{"EQ": true, "BE": true, "BZ": true, "SM": true, "ST": true}

// parseBhavcopy reads an exchange's daily file in the common (UDiFF) layout
// both NSE and BSE use since July 2024.
func parseBhavcopy(data []byte, nse bool) (string, []bhavRow, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	head, err := r.Read()
	if err != nil {
		return "", nil, fmt.Errorf("bhavcopy: %w", err)
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	for _, k := range []string{"TradDt", "FinInstrmTp", "ISIN", "TckrSymb", "SctySrs", "FinInstrmNm", "ClsPric", "TtlTradgVol"} {
		if _, ok := col[k]; !ok {
			return "", nil, fmt.Errorf("bhavcopy: no %s column; the layout has changed", k)
		}
	}
	get := func(rec []string, k string) string {
		if i := col[k]; i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	var day string
	var out []bhavRow
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, fmt.Errorf("bhavcopy: %w", err)
		}
		if get(rec, "FinInstrmTp") != "STK" {
			continue
		}
		x := bhavRow{isin: strings.ToUpper(get(rec, "ISIN")), symbol: strings.ToUpper(get(rec, "TckrSymb")), name: get(rec, "FinInstrmNm"), series: get(rec, "SctySrs")}
		if !isinRe.MatchString(x.isin) || (nse && !nseSeries[x.series]) {
			continue
		}
		var ok bool
		if x.price, ok = toPrice(get(rec, "ClsPric")); !ok {
			continue
		}
		x.volume, _ = strconv.ParseInt(strings.TrimSuffix(get(rec, "TtlTradgVol"), ".00"), 10, 64)
		if day == "" {
			day = get(rec, "TradDt")
		}
		out = append(out, x)
	}
	if _, err := time.Parse(dateLayout, day); err != nil || len(out) == 0 {
		return "", nil, errors.New("bhavcopy: no shares in the file")
	}
	return day, out, nil
}

// fetchBhav gets one day's file: NSE's, or BSE's when NSE is unreachable.
func fetchBhav(ctx context.Context, d time.Time, skipNSE bool) (day string, rows []bhavRow, source string, nseErr error, err error) {
	stamp := d.Format("20060102")
	if !skipNSE {
		var b []byte
		b, nseErr = marketGet(ctx, fmt.Sprintf(nseBhavURL, stamp), 16<<20)
		if nseErr == nil {
			var zr *zip.Reader
			zr, nseErr = zip.NewReader(bytes.NewReader(b), int64(len(b)))
			if nseErr == nil && len(zr.File) > 0 {
				var f io.ReadCloser
				if f, nseErr = zr.File[0].Open(); nseErr == nil {
					var csvData []byte
					csvData, nseErr = io.ReadAll(io.LimitReader(f, 64<<20))
					f.Close()
					if nseErr == nil {
						day, rows, nseErr = parseBhavcopy(csvData, true)
						if nseErr == nil {
							return day, rows, "NSE", nil, nil
						}
					}
				}
			} else if nseErr == nil {
				nseErr = errors.New("bhavcopy: empty zip")
			}
		}
		if errors.Is(nseErr, errNoFile) {
			return "", nil, "", nil, errNoFile
		}
	}
	b, err := marketGet(ctx, fmt.Sprintf(bseBhavURL, stamp), 32<<20)
	if err != nil {
		return "", nil, "", nseErr, err
	}
	day, rows, err = parseBhavcopy(b, false)
	return day, rows, "BSE", nseErr, err
}

func storeBhav(ctx context.Context, db *sql.DB, day, source string, rows []bhavRow) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	price, err := tx.PrepareContext(ctx, `INSERT INTO invest_prices (isin, on_date, price, volume) VALUES (?, ?, ?, ?)
		ON CONFLICT (isin, on_date) DO UPDATE SET price = excluded.price, volume = excluded.volume`)
	if err != nil {
		return err
	}
	defer price.Close()
	// NSE's names and symbols win; BSE's only fill gaps.
	listing := `INSERT INTO invest_listings (isin, symbol, name, series, exchange, last_on) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (isin) DO UPDATE SET symbol = excluded.symbol, name = excluded.name, series = excluded.series, exchange = excluded.exchange, last_on = excluded.last_on
		WHERE excluded.last_on >= invest_listings.last_on`
	if source != "NSE" {
		listing = `INSERT INTO invest_listings (isin, symbol, name, series, exchange, last_on) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (isin) DO NOTHING`
	}
	list, err := tx.PrepareContext(ctx, listing)
	if err != nil {
		return err
	}
	defer list.Close()
	for _, x := range rows {
		if _, err := price.ExecContext(ctx, x.isin, day, x.price, x.volume); err != nil {
			return err
		}
		if _, err := list.ExecContext(ctx, x.isin, x.symbol, truncateRunes(x.name, 120), x.series, source, day); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO invest_price_days (market, on_date, source, rows, fetched_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (market, on_date) DO UPDATE SET source = excluded.source, rows = excluded.rows, fetched_at = excluded.fetched_at`,
		marketEquity, day, source, len(rows), time.Now().UTC().Format(timeLayout)); err != nil {
		return err
	}
	return tx.Commit()
}

// fetchSharePrices brings the share prices up to date: today's file first,
// then the days still missing from the last priceHistoryDays, newest first,
// for as long as the time allows. Each run fills in more of the history.
func fetchSharePrices(ctx context.Context, db *sql.DB, today time.Time) (string, error) {
	from := today.AddDate(0, 0, -priceHistoryDays)
	have := map[string]bool{}
	rows, err := db.QueryContext(ctx, `SELECT on_date FROM invest_price_days WHERE market = ? AND on_date >= ?`, marketEquity, from.Format(dateLayout))
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			rows.Close()
			return "", err
		}
		have[d] = true
	}
	rows.Close()

	deadline, _ := ctx.Deadline()
	var added, holidays, failed, left int
	var latest, source, notYet string
	var lastErr, nseErr error
	skipNSE := false
	for d := today; !d.Before(from); d = d.AddDate(0, 0, -1) {
		key := d.Format(dateLayout)
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday || have[key] {
			continue
		}
		if failed >= 3 || (!deadline.IsZero() && time.Until(deadline) < 10*time.Second) {
			left++
			continue
		}
		day, list, src, nErr, err := fetchBhav(ctx, d, skipNSE)
		if nErr != nil && !skipNSE {
			// NSE refused or failed: use BSE for the rest of this run.
			skipNSE, nseErr = true, nErr
		}
		switch {
		case errors.Is(err, errNoFile):
			if today.Sub(d) >= 4*24*time.Hour {
				// Long enough ago that no file means the market was shut.
				_, err = db.ExecContext(ctx, `INSERT OR IGNORE INTO invest_price_days (market, on_date, source, rows, fetched_at) VALUES (?, ?, 'none', 0, ?)`,
					marketEquity, key, time.Now().UTC().Format(timeLayout))
				if err != nil {
					return "", err
				}
				holidays++
			} else if notYet == "" {
				notYet = key
			}
		case err != nil:
			failed++
			lastErr = err
		default:
			if day != key {
				// A file for another day: note it, and the asked-for day too
				// as closed, so it isn't fetched again.
				db.ExecContext(ctx, `INSERT OR IGNORE INTO invest_price_days (market, on_date, source, rows, fetched_at) VALUES (?, ?, 'none', 0, ?)`,
					marketEquity, key, time.Now().UTC().Format(timeLayout))
			}
			if err := storeBhav(ctx, db, day, src, list); err != nil {
				return "", err
			}
			added++
			if day > latest {
				latest, source = day, src
			}
		}
	}

	var parts []string
	switch {
	case added > 0:
		parts = append(parts, fmt.Sprintf("%d days added, latest %s from %s", added, latest, source))
	case notYet != "":
		parts = append(parts, fmt.Sprintf("%s isn't published yet", notYet))
	default:
		parts = append(parts, "up to date")
	}
	if holidays > 0 {
		parts = append(parts, fmt.Sprintf("%d market holidays", holidays))
	}
	if left > 0 {
		parts = append(parts, fmt.Sprintf("%d older days still to fetch (run again to fill in)", left))
	}
	if nseErr != nil && added > 0 {
		parts = append(parts, "NSE failed ("+nseErr.Error()+"), used BSE")
	}
	msg := "Shares: " + strings.Join(parts, "; ")
	if lastErr != nil && added == 0 {
		if nseErr != nil {
			return msg, fmt.Errorf("share prices: NSE: %v; BSE: %v", nseErr, lastErr)
		}
		return msg, fmt.Errorf("share prices: %v", lastErr)
	}
	return msg, nil
}

// ---- Fund NAVs ----

// fetchFundNAVs prices the mutual funds someone holds or watches from
// AMFI's daily file of every scheme's NAV.
func fetchFundNAVs(ctx context.Context, db *sql.DB) (string, error) {
	want := map[string]int64{}
	names := map[string]bool{}
	rows, err := db.QueryContext(ctx, `SELECT id, isin, name FROM invest_assets WHERE kind = 'fund' AND isin IS NOT NULL`)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var id int64
		var isin, name string
		if err := rows.Scan(&id, &isin, &name); err != nil {
			rows.Close()
			return "", err
		}
		want[isin] = id
		names[isin] = name != ""
	}
	rows.Close()
	if len(want) == 0 {
		return "Funds: none to price", nil
	}
	b, err := marketGet(ctx, amfiNAVURL, 16<<20)
	if err != nil {
		return "Funds: AMFI failed", fmt.Errorf("fund NAVs: %w", err)
	}
	type nav struct {
		isin, name, day string
		price           int64
	}
	var found []nav
	var header []string
	for line := range strings.SplitSeq(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(line), ";")
		if len(f) < 5 {
			continue
		}
		if header == nil {
			if strings.HasPrefix(f[0], "Scheme Code") {
				header = f
			}
			continue
		}
		if len(f) != len(header) {
			continue
		}
		var isins []string
		var name, value, day string
		for i, h := range header {
			switch {
			case strings.Contains(h, "ISIN"):
				isins = append(isins, strings.TrimSpace(f[i]))
			case h == "Scheme Name":
				name = strings.TrimSpace(f[i])
			case h == "Net Asset Value":
				value = f[i]
			case h == "Date":
				day = strings.TrimSpace(f[i])
			}
		}
		t, err := time.Parse("02-Jan-2006", day)
		if err != nil {
			continue
		}
		p, ok := toPrice(value)
		if !ok {
			continue
		}
		for _, isin := range isins {
			if _, ok := want[isin]; ok {
				found = append(found, nav{isin, name, t.Format(dateLayout), p})
			}
		}
	}
	if header == nil {
		return "Funds: AMFI's file has changed", errors.New("fund NAVs: AMFI's file has no header line")
	}
	var latest string
	for _, x := range found {
		if _, err := db.ExecContext(ctx, `INSERT INTO invest_prices (isin, on_date, price) VALUES (?, ?, ?)
			ON CONFLICT (isin, on_date) DO UPDATE SET price = excluded.price`, x.isin, x.day, x.price); err != nil {
			return "", err
		}
		if !names[x.isin] && x.name != "" {
			db.ExecContext(ctx, `UPDATE invest_assets SET name = ? WHERE id = ? AND name = ''`, truncateRunes(x.name, 120), want[x.isin])
		}
		latest = max(latest, x.day)
	}
	if latest != "" {
		db.ExecContext(ctx, `INSERT INTO invest_price_days (market, on_date, source, rows, fetched_at) VALUES (?, ?, 'AMFI', ?, ?)
			ON CONFLICT (market, on_date) DO UPDATE SET rows = excluded.rows, fetched_at = excluded.fetched_at`,
			marketFund, latest, len(found), time.Now().UTC().Format(timeLayout))
	}
	return fmt.Sprintf("Funds: %d of %d priced, NAVs of %s", len(found), len(want), cmpOr(latest, "none")), nil
}

// ---- Gold and silver ----

var (
	ibjaRate   = regexp.MustCompile(`id="lbl(Gold|Silver)999_(AM|PM)"[^>]*>\s*([0-9][0-9,.]*)`)
	ibjaLabels = regexp.MustCompile(`labels":\[([^\]]*)\]`)
)

type ibjaRates struct {
	day          string
	gold, silver int64 // paise for 1 gram of 999
}

// parseIBJA reads IBJA's page: gold for 10 grams and silver for a kilo,
// both 999 and without GST. The afternoon rate wins over the morning's.
func parseIBJA(page string, today time.Time) (ibjaRates, error) {
	out := ibjaRates{day: today.Format(dateLayout)}
	got := map[string]float64{}
	for _, m := range ibjaRate.FindAllStringSubmatch(page, -1) {
		v, err := strconv.ParseFloat(strings.ReplaceAll(m[3], ",", ""), 64)
		if err != nil || v <= 0 {
			continue
		}
		if _, seen := got[m[1]]; !seen || m[2] == "PM" {
			got[m[1]] = v
		}
	}
	if got["Gold"] == 0 || got["Silver"] == 0 {
		return out, errors.New("IBJA's page has changed: no 999 gold or silver rate on it")
	}
	out.gold = int64(math.Round(got["Gold"] * 100 / 10))
	out.silver = int64(math.Round(got["Silver"] * 100 / 1000))
	// The chart's last label is the day of the latest rate.
	if m := ibjaLabels.FindStringSubmatch(html.UnescapeString(page)); m != nil {
		labels := strings.Split(m[1], ",")
		last := strings.Trim(strings.TrimSpace(labels[len(labels)-1]), `"`)
		if t, err := time.Parse("02/01/2006", last); err == nil && !t.After(today) {
			out.day = t.Format(dateLayout)
		}
	}
	if out.gold < 1_000_00 || out.gold > 100_000_00 || out.silver < 10_00 || out.silver > 2_000_00 {
		return out, fmt.Errorf("IBJA's rates look wrong: gold ₹%.2f, silver ₹%.2f a gram", float64(out.gold)/100, float64(out.silver)/100)
	}
	return out, nil
}

func fetchMetalRates(ctx context.Context, db *sql.DB, today time.Time) (string, error) {
	b, err := marketGet(ctx, ibjaURL, 4<<20)
	if err != nil {
		return "Gold and silver: IBJA failed", fmt.Errorf("gold and silver: %w", err)
	}
	r, err := parseIBJA(string(b), today)
	if err != nil {
		return "Gold and silver: IBJA failed", err
	}
	for _, x := range []struct {
		metal string
		rate  int64
	}{{"gold", r.gold}, {"silver", r.silver}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO invest_market_rates (metal, on_date, per_gram, source) VALUES (?, ?, ?, 'IBJA')
			ON CONFLICT (metal, on_date) DO UPDATE SET per_gram = excluded.per_gram`, x.metal, r.day, x.rate); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("Gold and silver: ₹%.2f and ₹%.2f a gram on %s (IBJA)", float64(r.gold)/100, float64(r.silver)/100, r.day), nil
}

// ---- Index lists ----

type indexMember struct {
	isin, symbol, industry string
}

// saveIndexList stores a list of an index's stocks as of a day. When it is
// the same as the latest list, only that list's date moves on, so the
// history keeps one entry for each change.
func saveIndexList(ctx context.Context, db *sql.DB, uid *int64, name, asOf, source, by string, members []indexMember) (int64, bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var lastID int64
	var lastAsOf string
	err = tx.QueryRowContext(ctx, `SELECT id, as_of FROM invest_index_lists WHERE index_name = ? AND user_id IS ? ORDER BY as_of DESC, id DESC LIMIT 1`, name, uid).Scan(&lastID, &lastAsOf)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	if lastID != 0 {
		old := map[string]bool{}
		rows, err := tx.QueryContext(ctx, `SELECT isin FROM invest_index_members WHERE list_id = ?`, lastID)
		if err != nil {
			return 0, false, err
		}
		for rows.Next() {
			var s string
			rows.Scan(&s)
			old[s] = true
		}
		rows.Close()
		same := len(old) == len(members)
		for _, m := range members {
			same = same && old[m.isin]
		}
		if same {
			if asOf > lastAsOf {
				if _, err := tx.ExecContext(ctx, `UPDATE invest_index_lists SET as_of = ?, source = ?, added_by = ? WHERE id = ?`, asOf, source, by, lastID); err != nil {
					return 0, false, err
				}
			}
			return lastID, false, tx.Commit()
		}
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO invest_index_lists (user_id, index_name, as_of, source, added_by, members) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		uid, name, asOf, source, by, len(members)).Scan(&id); err != nil {
		return 0, false, err
	}
	for _, m := range members {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO invest_index_members (list_id, isin, symbol, industry) VALUES (?, ?, ?, ?)`, id, m.isin, m.symbol, m.industry); err != nil {
			return 0, false, err
		}
	}
	return id, true, tx.Commit()
}

// parseIndexCSV reads an index's stocks from a CSV: the Nifty 500 file
// (Company Name, Industry, Symbol, Series, ISIN Code), or the one NSE's index
// page downloads ("SYMBOL \n", "OPEN \n", ...). Symbols without an ISIN are
// looked up in what Kosh knows from the daily prices.
func parseIndexCSV(ctx context.Context, db *sql.DB, text string) (members []indexMember, unknown []string, err error) {
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	recs, err := r.ReadAll()
	if err != nil {
		return nil, nil, errValidation("That file isn't a CSV Kosh can read")
	}
	isinCol, symCol, indCol := -1, -1, -1
	start := 0
	for i, rec := range recs {
		for j, h := range rec {
			h = strings.ToUpper(strings.Join(strings.Fields(h), " "))
			switch {
			case strings.HasPrefix(h, "ISIN"):
				isinCol = j
			case h == "SYMBOL":
				symCol = j
			case h == "INDUSTRY":
				indCol = j
			}
		}
		if isinCol >= 0 || symCol >= 0 {
			start = i + 1
			break
		}
		if i > 5 {
			break
		}
	}
	if isinCol < 0 && symCol < 0 {
		return nil, nil, errValidation("Kosh couldn't find a Symbol or ISIN column in that file")
	}
	seen := map[string]bool{}
	cell := func(rec []string, j int) string {
		if j >= 0 && j < len(rec) {
			return strings.ToUpper(strings.TrimSpace(rec[j]))
		}
		return ""
	}
	for _, rec := range recs[start:] {
		m := indexMember{isin: cell(rec, isinCol), symbol: cell(rec, symCol)}
		if indCol >= 0 && indCol < len(rec) {
			m.industry = truncateRunes(strings.TrimSpace(rec[indCol]), 80)
		}
		if m.isin == "" && m.symbol == "" {
			continue
		}
		if !isinRe.MatchString(m.isin) {
			if m.symbol == "" || strings.Contains(m.symbol, " ") {
				// The index's own row ("NIFTY500 SHARIAH") or a stray line.
				continue
			}
			err := db.QueryRowContext(ctx, `SELECT isin FROM invest_listings WHERE symbol = ? ORDER BY exchange = 'NSE' DESC, last_on DESC LIMIT 1`, m.symbol).Scan(&m.isin)
			if errors.Is(err, sql.ErrNoRows) {
				unknown = append(unknown, m.symbol)
				continue
			}
			if err != nil {
				return nil, nil, err
			}
		}
		if !seen[m.isin] {
			seen[m.isin] = true
			members = append(members, m)
		}
	}
	return members, unknown, nil
}

// fetchNifty500 refreshes the Nifty 500 list once a week. It is the parent
// of the Nifty500 Shariah index: a stock in it but not in the Shariah list
// was screened out by TASIS.
func fetchNifty500(ctx context.Context, db *sql.DB, today time.Time) (string, error) {
	var last string
	db.QueryRowContext(ctx, `SELECT COALESCE(MAX(as_of), '') FROM invest_index_lists WHERE index_name = ? AND user_id IS NULL`, indexNifty500).Scan(&last)
	if last != "" && last > today.AddDate(0, 0, -7).Format(dateLayout) {
		return "", nil
	}
	b, err := marketGet(ctx, nifty500URL, 4<<20)
	if err != nil {
		return "Nifty 500 list: failed", fmt.Errorf("Nifty 500 list: %w", err)
	}
	members, _, err := parseIndexCSV(ctx, db, string(b))
	if err != nil || len(members) < 400 {
		return "Nifty 500 list: failed", fmt.Errorf("Nifty 500 list: the file has %d stocks, expected about 500", len(members))
	}
	_, changed, err := saveIndexList(ctx, db, nil, indexNifty500, today.Format(dateLayout), nifty500URL, "Kosh", members)
	if err != nil {
		return "", err
	}
	if changed {
		return fmt.Sprintf("Nifty 500 list: %d stocks, changed", len(members)), nil
	}
	return fmt.Sprintf("Nifty 500 list: %d stocks, no change", len(members)), nil
}

// fillISINs gives shares noted by symbol alone their ISIN, once the daily
// prices know it, so they can be priced and screened.
func fillISINs(ctx context.Context, db *sql.DB) (int64, error) {
	res, err := db.ExecContext(ctx, `UPDATE invest_assets SET
			isin = (SELECT l.isin FROM invest_listings l WHERE l.symbol = invest_assets.symbol AND l.exchange = 'NSE'),
			key = 'isin:' || (SELECT l.isin FROM invest_listings l WHERE l.symbol = invest_assets.symbol AND l.exchange = 'NSE'),
			name = CASE WHEN name = '' THEN (SELECT l.name FROM invest_listings l WHERE l.symbol = invest_assets.symbol AND l.exchange = 'NSE') ELSE name END
		WHERE isin IS NULL AND symbol <> '' AND exchange IN ('', 'NSE') AND kind <> 'fund'
			AND (SELECT COUNT(*) FROM invest_listings l WHERE l.symbol = invest_assets.symbol AND l.exchange = 'NSE') = 1
			AND NOT EXISTS (SELECT 1 FROM invest_assets o JOIN invest_listings l ON o.isin = l.isin
				WHERE l.symbol = invest_assets.symbol AND l.exchange = 'NSE')`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---- The job ----

// investMarket fetches the day's market data, then checks everyone's
// holdings and watchlist against the Shariah screens and tells them what
// changed. Schedule: CRON_TZ=Asia/Kolkata 30 19 * * 1-5
func investMarket(ctx context.Context, db *sql.DB) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, marketBudget)
	defer cancel()
	today := reminderToday()
	var out []string
	var errs []error
	note := func(msg string, err error) {
		if msg != "" {
			out = append(out, msg)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	note(fetchMetalRates(ctx, db, today))
	note(fetchFundNAVs(ctx, db))
	note(fetchNifty500(ctx, db, today))
	note(fetchSharePrices(ctx, db, today))
	// Older prices are kept only for what someone holds or watches (three
	// years of them, for AAOIFI's average market value).
	if _, err := db.ExecContext(ctx, `DELETE FROM invest_prices WHERE on_date < ? AND (on_date < ? OR isin NOT IN (SELECT isin FROM invest_assets WHERE isin IS NOT NULL))`,
		today.AddDate(0, 0, -priceHistoryDays).Format(dateLayout), today.AddDate(-3, 0, -7).Format(dateLayout)); err != nil {
		errs = append(errs, err)
	}
	if n, err := fillISINs(ctx, db); err != nil {
		errs = append(errs, err)
	} else if n > 0 {
		out = append(out, fmt.Sprintf("%d shares matched to their ISIN", n))
	}
	// The checks get their own time, after the fetching.
	checkCtx, cancel2 := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel2()
	note(checkShariahAll(checkCtx, db))
	// Then what needs researching (invest_research.go).
	note(planResearchAll(checkCtx, db))
	text := strings.Join(out, "\n")
	if len(errs) > 0 {
		return text, fmt.Errorf("%s\n%w", text, errors.Join(errs...))
	}
	return text, nil
}
