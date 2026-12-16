package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseIBJA(t *testing.T) {
	page := `<td><span id="lblGold999_AM">125211</span></td><td><span id="lblGold999_PM">124896</span></td>
		<span id="lblSilver999_AM">146767</span><span id="lblSilver999_PM">145902</span>
		<input type="hidden" id="HdnSilver" value="{&quot;labels&quot;:[&quot;14/12/2026&quot;,&quot;15/12/2026&quot;],&quot;silverRate&quot;:[1,2]}" />`
	r, err := parseIBJA(page, time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if r.gold != 12489_60 || r.silver != 145_90 || r.day != "2026-12-15" {
		t.Fatalf("got %+v", r)
	}
	if _, err := parseIBJA("<html>changed</html>", time.Now()); err == nil {
		t.Fatal("a page without rates should fail")
	}
}

func TestScreens(t *testing.T) {
	cr := func(v float64) figure { return figure{Value: int64(v * 1e9)} }
	f := figures{"total_assets": cr(1000), "interest_bearing_debt": cr(250), "interest_income": cr(10), "total_income": cr(400),
		"receivables": cr(500), "cash_and_bank": cr(400), "shares_outstanding": {Value: 1_000_000_000}}
	s := tasisScreen(f)
	if s.Pass == nil || !*s.Pass || s.Ratios[0].Value != 25 || s.Ratios[1].Value != 2.5 || s.Ratios[2].Value != 90 {
		t.Fatalf("TASIS at its limits should pass: %+v", s)
	}
	f["interest_income"] = cr(10.1)
	if s := tasisScreen(f); *s.Pass {
		t.Fatalf("interest over 2.5%% should fail: %+v", s)
	}
	// AAOIFI: ₹100 a share × 100 crore shares = ₹10,000 crore market value.
	a := aaoifiScreen(f, 100*priceScale, 60)
	if a.Pass == nil || a.Ratios[0].Value != 2.5 || a.Ratios[1].Value != 4 || !*a.Pass {
		t.Fatalf("AAOIFI %+v", a)
	}
	if a := aaoifiScreen(f, 100*priceScale, 5); a.Pass != nil {
		t.Fatal("too few prices should leave AAOIFI undecided")
	}
	delete(f, "receivables")
	if s := tasisScreen(f); s.Pass != nil {
		t.Fatal("missing figures should leave TASIS undecided")
	}
}

func TestComputeIndicators(t *testing.T) {
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	var pts []pricePoint
	for i := range 300 {
		pts = append(pts, pricePoint{start.AddDate(0, 0, i).Format(dateLayout), int64(100+i) * priceScale})
	}
	x := computeIndicators(pts)
	if x.Price != 399 || x.SMA50 == nil || *x.SMA50 != 374.5 || x.SMA200 == nil || *x.RSI14 != 100 || *x.FromHigh != 0 || x.High52 == nil || *x.High52 != 399 {
		t.Fatalf("%+v", x)
	}
	if computeIndicators(pts[:10]).SMA50 != nil {
		t.Fatal("no 50-day average from 10 days")
	}
}

// fakeMarket serves NSE, BSE, AMFI, IBJA and the Nifty 500 list.
type fakeMarket struct {
	srv      *httptest.Server
	today    time.Time
	holiday  string // YYYYMMDD with no file
	nseDown  atomic.Bool
	nseCalls atomic.Int64
}

func synthISIN(i int) string { return fmt.Sprintf("INE%05dA010", i) }

func (m *fakeMarket) bhav(stamp, src string) []byte {
	d, _ := time.Parse("20060102", stamp)
	n := float64(d.Sub(m.today.AddDate(-2, 0, 0)).Hours() / 24)
	var b strings.Builder
	b.WriteString("TradDt,BizDt,Sgmt,Src,FinInstrmTp,FinInstrmId,ISIN,TckrSymb,SctySrs,XpryDt,FininstrmActlXpryDt,StrkPric,OptnTp,FinInstrmNm,OpnPric,HghPric,LwPric,ClsPric,LastPric,PrvsClsgPric,UndrlygPric,SttlmPric,OpnIntrst,ChngInOpnIntrst,TtlTradgVol,TtlTrfVal,TtlNbOfTxsExctd,SsnId,NewBrdLotQty,Rmks,Rsvd1,Rsvd2,Rsvd3,Rsvd4\n")
	row := func(isin, sym, series, name string, close float64) {
		fmt.Fprintf(&b, "%s,%s,CM,%s,STK,1,%s,%s,%s,,,,,%s,1,1,1,%.2f,1,1,,1,,,1000,1,1,F1,1,,,,,\n", d.Format(dateLayout), d.Format(dateLayout), src, isin, sym, series, name, close)
	}
	row("INE467B01029", "TCS", "EQ", "TATA CONSULTANCY SERV LT", 3000+n+20*math.Sin(n/5))
	row("INE009A01021", "INFY", "EQ", "INFOSYS LIMITED", 1500)
	row("IN0020200104", "SGBJUN28", "GB", "2.5%GOLDBONDS2028SR-III", 12500)
	for i := 1; i <= 40; i++ {
		row(synthISIN(i), fmt.Sprintf("S%02d", i), "EQ", fmt.Sprintf("SYNTH %d LTD", i), 100)
	}
	return []byte(b.String())
}

func newFakeMarket(t *testing.T) *fakeMarket {
	m := &fakeMarket{today: reminderToday()}
	m.holiday = m.today.AddDate(0, 0, -10).Format("20060102")
	for d := m.today.AddDate(0, 0, -10); d.Weekday() == time.Saturday || d.Weekday() == time.Sunday; d = d.AddDate(0, 0, -1) {
		m.holiday = d.AddDate(0, 0, -1).Format("20060102")
	}
	mux := http.NewServeMux()
	stampOf := func(r *http.Request) string { return r.PathValue("stamp") }
	closed := func(stamp string) bool { return stamp == m.holiday || stamp == m.today.Format("20060102") }
	mux.HandleFunc("GET /nse/{stamp}", func(w http.ResponseWriter, r *http.Request) {
		m.nseCalls.Add(1)
		if m.nseDown.Load() {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		if closed(stampOf(r)) {
			http.NotFound(w, r)
			return
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		f, _ := zw.Create("BhavCopy_NSE_CM_0_0_0_" + stampOf(r) + "_F_0000.csv")
		f.Write(m.bhav(stampOf(r), "NSE"))
		zw.Close()
		w.Write(buf.Bytes())
	})
	mux.HandleFunc("GET /bse/{stamp}", func(w http.ResponseWriter, r *http.Request) {
		if closed(stampOf(r)) {
			http.NotFound(w, r)
			return
		}
		w.Write(m.bhav(stampOf(r), "BSE"))
	})
	mux.HandleFunc("GET /amfi", func(w http.ResponseWriter, r *http.Request) {
		day := m.today.AddDate(0, 0, -1).Format("02-Jan-2006")
		fmt.Fprintf(w, "Scheme Code;ISIN Div Payout/ ISIN Growth;ISIN Div Reinvestment;Scheme Name;Plan;Option;Net Asset Value;Date\r\n \r\nOpen Ended Schemes(Equity)\r\n \r\n"+
			"135762;INF846K01WO1;-;Axis Children's Fund;Direct Plan;Growth Option;31.9512;%s\r\n135765;INF846K01WP8;-;Other;Direct Plan;IDCW;29.43;%s\r\n", day, day)
	})
	mux.HandleFunc("GET /ibja", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<span id="lblGold999_PM">124896</span><span id="lblSilver999_PM">145902</span>`)
	})
	mux.HandleFunc("GET /nifty500", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "Company Name,Industry,Symbol,Series,ISIN Code\nTata Consultancy Services Ltd.,Information Technology,TCS,EQ,INE467B01029\nInfosys Ltd.,Information Technology,INFY,EQ,INE009A01021\n")
		for i := 1; i <= 460; i++ {
			fmt.Fprintf(w, "Synth %d,Capital Goods,S%02d,EQ,%s\n", i, i, synthISIN(i))
		}
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)

	saved := []string{nseBhavURL, bseBhavURL, amfiNAVURL, ibjaURL, nifty500URL}
	savedClient := marketClient
	nseBhavURL, bseBhavURL = m.srv.URL+"/nse/%s", m.srv.URL+"/bse/%s"
	amfiNAVURL, ibjaURL, nifty500URL = m.srv.URL+"/amfi", m.srv.URL+"/ibja", m.srv.URL+"/nifty500"
	marketClient = m.srv.Client()
	t.Cleanup(func() {
		nseBhavURL, bseBhavURL, amfiNAVURL, ibjaURL, nifty500URL = saved[0], saved[1], saved[2], saved[3], saved[4]
		marketClient = savedClient
	})
	return m
}

func TestInvestMarketJobAndShariah(t *testing.T) {
	m := newFakeMarket(t)
	srv, db := newTestServerDB(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"finance", "invest"}}}, 200, nil)
	// TCS noted by symbol alone; a fund by ISIN; INFY watched.
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "TCS", "exchange": "NSE", "qty": 10, "amount": 30_000_00, "tradedOn": "2025-03-01"}, 201, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"isin": "INF846K01WO1", "kind": "fund", "qty": 100, "amount": 3000_00, "tradedOn": "2025-03-01"}, 201, nil)
	me.do("POST", "/api/invest/watch", map[string]any{"symbol": "INFY"}, 201, nil)

	ctx := context.Background()
	out, err := investMarket(ctx, db)
	if err != nil {
		t.Fatalf("job: %v\n%s", err, out)
	}
	for _, want := range []string{"days added", "1 market holidays", "Funds: 1 of 1 priced", "Gold and silver: ₹12489.60", "Nifty 500 list: 462 stocks", "2 shares matched"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	// A second run fetches only today's file, which isn't out yet.
	before := m.nseCalls.Load()
	out, err = investMarket(ctx, db)
	if err != nil || m.nseCalls.Load()-before != 1 || !strings.Contains(out, "isn't published yet") {
		t.Fatalf("second run: %v, %d calls\n%s", err, m.nseCalls.Load()-before, out)
	}
	var bonds int
	db.QueryRow(`SELECT COUNT(*) FROM invest_prices WHERE isin = 'IN0020200104'`).Scan(&bonds)
	if bonds != 0 {
		t.Fatal("gold bonds should be left out")
	}

	// Holdings are valued at the latest prices; the gold rate comes from IBJA.
	var h holdingsOut
	me.do("GET", "/api/invest/holdings", nil, 200, &h)
	var tcsID int64
	for _, x := range h.Holdings {
		if x.Value == nil {
			t.Fatalf("%s has no value", x.Symbol)
		}
		if x.Symbol == "TCS" {
			tcsID = x.ID
			if x.ISIN == nil || *x.ISIN != "INE467B01029" {
				t.Fatal("TCS should have its ISIN now")
			}
		} else if *x.Value != 3195_12 {
			t.Fatalf("fund value %d", *x.Value)
		}
	}
	var inv struct {
		Rates map[string]*metalRate `json:"rates"`
	}
	me.do("GET", "/api/invest", nil, 200, &inv)
	if g := inv.Rates["gold"]; g == nil || g.PerGram != 12489_60 || !strings.Contains(g.Source, "IBJA") {
		t.Fatalf("gold rate %+v", g)
	}

	// No Shariah list yet.
	var st stockView
	me.do("GET", fmt.Sprintf("/api/invest/assets/%d", tcsID), nil, 200, &st)
	if st.Shariah.Verdict != verdictUnknown || st.Indicators == nil || st.Indicators.SMA200 == nil || st.Indicators.High52 == nil {
		t.Fatalf("stock %+v %+v", st.Shariah, st.Indicators)
	}

	// The Shariah list: TCS and 35 others, not INFY.
	syms := []string{"TCS", "NIFTY500 SHARIAH"}
	for i := 1; i <= 35; i++ {
		syms = append(syms, fmt.Sprintf("S%02d", i))
	}
	me.do("POST", "/api/invest/index-lists", map[string]any{"symbols": syms[:10]}, 400, nil) // too few
	var listRes struct {
		Members int  `json:"members"`
		Changed bool `json:"changed"`
	}
	me.do("POST", "/api/invest/index-lists", map[string]any{"csv": "\"SYMBOL \n\",\"OPEN \n\"\n" + strings.Join(syms, ",1\n") + ",1\n", "source": "https://www.nseindia.com/"}, 201, &listRes)
	if listRes.Members != 36 || !listRes.Changed {
		t.Fatalf("list %+v", listRes)
	}
	me.do("GET", "/api/invest/holdings", nil, 200, &h)
	var verdicts = map[string]string{}
	var raw struct {
		Holdings []struct {
			Symbol  string        `json:"symbol"`
			Shariah *shariahBrief `json:"shariah"`
		} `json:"holdings"`
		Watch []struct {
			Symbol  string        `json:"symbol"`
			Price   *float64      `json:"price"`
			Shariah *shariahBrief `json:"shariah"`
		} `json:"watch"`
	}
	me.do("GET", "/api/invest/holdings", nil, 200, &raw)
	for _, x := range raw.Holdings {
		verdicts[x.Symbol] = x.Shariah.Verdict
	}
	for _, x := range raw.Watch {
		verdicts[x.Symbol] = x.Shariah.Verdict
		if x.Price == nil || *x.Price != 1500 {
			t.Fatalf("watched price %v", x.Price)
		}
	}
	if verdicts["TCS"] != verdictHalal || verdicts["INFY"] != verdictNotHalal {
		t.Fatalf("verdicts %v", verdicts)
	}
	msg, err := checkShariahAll(ctx, db)
	if err != nil || !strings.Contains(msg, "3 stocks checked, 0 changes") {
		t.Fatalf("first check: %v %s", err, msg)
	}

	// Figures for TCS with too much debt: Kosh's own TASIS ratios fail it.
	src := map[string]any{"source": "https://www.bseindia.com/ar2026.pdf", "location": "Consolidated balance sheet, p. 210"}
	fig := func(v float64) map[string]any {
		m := map[string]any{"value": v}
		for k, x := range src {
			m[k] = x
		}
		return m
	}
	figs := map[string]any{"total_assets": fig(100000), "interest_bearing_debt": fig(30000), "interest_income": fig(1000), "total_income": fig(50000),
		"receivables": fig(80000), "cash_and_bank": fig(30000), "shares_outstanding": fig(3618000000)}
	body := map[string]any{"symbol": "TCS", "periodEnd": m.today.AddDate(0, -9, 0).Format(dateLayout), "basis": "consolidated", "unit": "crore", "figures": figs}
	var bad struct{ Error string }
	me.do("POST", "/api/invest/fundamentals", body, 400, &bad)
	if !strings.Contains(bad.Error, "receivables plus cash") {
		t.Fatalf("bad figures: %s", bad.Error)
	}
	figs["receivables"] = fig(20000)
	figs["cash_and_bank"] = map[string]any{"value": 10000.0}
	me.do("POST", "/api/invest/fundamentals", body, 400, &bad)
	if !strings.Contains(bad.Error, "cash_and_bank: source") {
		t.Fatalf("no source: %s", bad.Error)
	}
	figs["cash_and_bank"] = fig(10000)
	var saved struct {
		Shariah shariahStatus `json:"shariah"`
	}
	me.do("POST", "/api/invest/fundamentals", body, 201, &saved)
	if saved.Shariah.Verdict != verdictNotHalal || !strings.Contains(saved.Shariah.Reason, "30.00%, over TASIS's 25%") ||
		!strings.Contains(saved.Shariah.Disagreement, "on the Nifty500 Shariah list") || saved.Shariah.AAOIFI == nil || saved.Shariah.AAOIFI.Pass == nil {
		t.Fatalf("after figures %+v", saved.Shariah)
	}
	msg, err = checkShariahAll(ctx, db)
	if err != nil || !strings.Contains(msg, "1 changes") {
		t.Fatalf("second check: %v %s", err, msg)
	}
	var v string
	db.QueryRow(`SELECT verdict FROM invest_screens WHERE asset_id = ?`, tcsID).Scan(&v)
	if v != verdictNotHalal {
		t.Fatalf("stored verdict %q", v)
	}

	// A business review needs sources.
	me.do("POST", "/api/invest/business", map[string]any{"symbol": "INFY", "verdict": "permissible", "summary": "IT services and consulting for companies worldwide."}, 400, nil)

	// The agent's view.
	var made struct{ Key string }
	me.do("POST", "/api/agents", map[string]any{"name": "Instinct", "scope": "write", "sections": []string{"invest"}}, 201, &made)
	base := srv.URL + "/agent/" + made.Key
	call := func(tool string, args map[string]any, want int) map[string]any {
		t.Helper()
		code, out, _ := postJSON(t, &http.Client{}, base+"/"+tool, args, nil)
		if code != want {
			t.Fatalf("%s %v: %d %v", tool, args, code, out)
		}
		return out
	}
	o := call("get_stock", map[string]any{"symbol": "TCS"}, 200)
	if o["shariah"].(map[string]any)["verdict"] != verdictNotHalal || !strings.Contains(fmt.Sprint(o["needs"]), "review of its business") {
		t.Fatalf("get_stock %v", o)
	}
	o = call("get_stock", map[string]any{"symbol": "S05"}, 200) // known from prices only
	if o["shariah"].(map[string]any)["verdict"] != verdictHalal {
		t.Fatalf("S05 %v", o["shariah"])
	}
	call("get_stock", map[string]any{"symbol": "NOPE"}, 400)
	o = call("submit_business_review", map[string]any{"symbol": "INFY", "verdict": "permissible", "summary": "IT services and consulting for companies worldwide.",
		"sources": []string{"https://www.infosys.com/investors.html"}, "segments": []map[string]any{{"name": "Financial services", "share": 28}}}, 200)
	if o["verdict"] != verdictNotHalal { // the list still says it was screened out
		t.Fatalf("business %v", o)
	}
	call("submit_index_list", map[string]any{"symbols": syms, "as_of": m.today.Format(dateLayout), "source": "not a link"}, 400)
	o = call("submit_fundamentals", map[string]any{"symbol": "INFY", "period_end": "2026-03-31", "basis": "consolidated", "unit": "crore", "figures": map[string]any{}}, 400)
	if !strings.Contains(fmt.Sprint(o), "figures is required") {
		t.Fatalf("empty figures %v", o)
	}
	l := call("list_holdings", nil, 200)
	if !strings.Contains(fmt.Sprint(l["holdings"]), "not_halal") {
		t.Fatalf("list_holdings %v", l["holdings"])
	}

	// When NSE refuses, BSE's file is used.
	m.nseDown.Store(true)
	yesterday := m.today.AddDate(0, 0, -1)
	for yesterday.Weekday() == time.Saturday || yesterday.Weekday() == time.Sunday || yesterday.Format("20060102") == m.holiday {
		yesterday = yesterday.AddDate(0, 0, -1)
	}
	db.Exec(`DELETE FROM invest_price_days WHERE on_date = ?`, yesterday.Format(dateLayout))
	if _, err := fetchSharePrices(ctx, db, m.today); err != nil {
		t.Fatal(err)
	}
	var source string
	db.QueryRow(`SELECT source FROM invest_price_days WHERE on_date = ?`, yesterday.Format(dateLayout)).Scan(&source)
	if source != "BSE" {
		t.Fatalf("source %q", source)
	}
}
