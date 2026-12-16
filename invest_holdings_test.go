package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

type holdingsOut struct {
	Holdings []struct {
		ID     int64   `json:"id"`
		Symbol string  `json:"symbol"`
		Name   string  `json:"name"`
		ISIN   *string `json:"isin"`
		Kind   string  `json:"kind"`
		Broker string  `json:"broker"`
		Qty    float64 `json:"qty"`
		Cost   int64   `json:"cost"`
		Value  *int64  `json:"value"`
	}
	Totals  holdingTotals
	Zerodha struct {
		Configured bool        `json:"configured"`
		Sync       *brokerSync `json:"sync"`
	}
	Watch []struct {
		Symbol string `json:"symbol"`
	}
}

func TestHoldingsTradesAndTradebook(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)

	// Held from before, noted by hand: 10 TCS for ₹35,000.
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "tcs", "exchange": "NSE", "qty": 10, "amount": 35_000_00, "tradedOn": "2025-03-01"}, 201, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "TCS", "side": "sell", "qty": 4, "amount": 16_000_00, "tradedOn": "2025-06-01"}, 201, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "TCS", "side": "sell", "qty": 10, "amount": 40_000_00}, 400, nil) // only 6 left
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "TCS", "qty": 1, "amount": 100, "tradedOn": "2999-01-01"}, 400, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"isin": "US0378331005", "qty": 1, "amount": 100}, 400, nil) // not an Indian ISIN

	// A Zerodha tradebook: two equity trades, one F&O row, one bad row.
	book := "symbol,isin,trade_date,exchange,segment,series,trade_type,auction,quantity,price,trade_id,order_id,order_execution_time\n" +
		"INFY,INE009A01021,2024-01-10,NSE,EQ,EQ,buy,false,5.000000,1500.00,T1,O1,2024-01-10T10:00:00\n" +
		"INFY,INE009A01021,2024-05-10,NSE,EQ,EQ,sell,false,2.000000,1600.00,T2,O2,2024-05-10T10:00:00\n" +
		"NIFTY24JANFUT,,2024-01-10,NFO,FO,,buy,false,50,21000,T3,O3,2024-01-10T10:00:00\n" +
		"BAD,,someday,NSE,EQ,EQ,buy,false,1,1,T4,O4,\n"
	var res tradebookResult
	me.do("POST", "/api/invest/tradebook", map[string]string{"csv": book}, 200, &res)
	if res.Added != 2 || res.Ignored != 1 || len(res.Problems) != 1 {
		t.Fatalf("tradebook %+v", res)
	}
	me.do("POST", "/api/invest/tradebook", map[string]string{"csv": book}, 200, &res)
	if res.Added != 0 || res.Duplicates != 2 {
		t.Fatalf("second import %+v", res)
	}
	me.do("POST", "/api/invest/tradebook", map[string]string{"csv": "date,amount\n2024-01-01,5\n"}, 400, nil)

	var h holdingsOut
	me.do("GET", "/api/invest/holdings", nil, 200, &h)
	if len(h.Holdings) != 2 || h.Zerodha.Configured || h.Zerodha.Sync != nil {
		t.Fatalf("holdings %+v", h)
	}
	byName := map[string]int{}
	for i, x := range h.Holdings {
		byName[x.Symbol] = i
	}
	tcs, infy := h.Holdings[byName["TCS"]], h.Holdings[byName["INFY"]]
	if tcs.Qty != 6 || tcs.Cost != 21_000_00 || tcs.Value != nil || tcs.Broker != brokerOwn {
		t.Fatalf("tcs %+v", tcs)
	}
	if infy.Qty != 3 || infy.Cost != 4_500_00 || infy.Broker != brokerZerodha {
		t.Fatalf("infy %+v", infy)
	}
	if h.Totals.Value != 25_500_00 || h.Totals.Unpriced != 2 {
		t.Fatalf("totals %+v", h.Totals)
	}

	// Watchlist.
	me.do("POST", "/api/invest/watch", map[string]any{"symbol": "HCLTECH", "note": "IT, low debt"}, 201, nil)
	me.do("POST", "/api/invest/watch", map[string]any{"symbol": "HCLTECH"}, 201, nil) // again: no duplicate
	me.do("GET", "/api/invest/holdings", nil, 200, &h)
	if len(h.Watch) != 1 {
		t.Fatalf("watch %+v", h.Watch)
	}

	// Zakat counts them.
	var s investSummary
	me.do("GET", "/api/invest", nil, 200, &s)
	found := false
	for _, l := range s.Zakat.Lines {
		if l.Label == "Shares and funds" && l.Amount == 25_500_00 && strings.Contains(l.Note, "counted at what you paid") {
			found = true
		}
	}
	if !found || s.Holdings.Count != 2 {
		t.Fatalf("zakat lines %+v holdings %+v", s.Zakat.Lines, s.Holdings)
	}
}

func TestKiteSync(t *testing.T) {
	var loggedOut atomic.Int32
	kite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-Kite-Version") != "3" {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"status":"error","message":"version"}`)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/session/token":
			r.ParseForm()
			sum := sha256.Sum256([]byte("key1" + r.Form.Get("request_token") + "secret1"))
			if r.Form.Get("checksum") != hex.EncodeToString(sum[:]) || r.Form.Get("request_token") != "rt-good" {
				w.WriteHeader(403)
				fmt.Fprint(w, `{"status":"error","message":"Token is invalid or has expired."}`)
				return
			}
			fmt.Fprint(w, `{"status":"success","data":{"access_token":"at1","user_id":"AB1234"}}`)
		case r.Method == "DELETE" && r.URL.Path == "/session/token":
			if r.URL.Query().Get("access_token") == "at1" {
				loggedOut.Add(1)
			}
			fmt.Fprint(w, `{"status":"success","data":true}`)
		case r.Header.Get("Authorization") != "token key1:at1":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"status":"error","message":"Incorrect api_key or access_token."}`)
		case r.URL.Path == "/portfolio/holdings":
			fmt.Fprint(w, `{"status":"success","data":[
				{"tradingsymbol":"TCS","exchange":"NSE","isin":"INE467B01029","quantity":8,"t1_quantity":2,"average_price":3400,"last_price":3600.5},
				{"tradingsymbol":"SBIN","exchange":"BSE","isin":"INE062A01020","quantity":16,"t1_quantity":0,"average_price":801.78125,"last_price":762.45}]}`)
		case r.URL.Path == "/mf/holdings":
			fmt.Fprint(w, `{"status":"success","data":[{"folio":"123","fund":"Tata Ethical Fund Direct Growth","tradingsymbol":"INF277K01Z77","quantity":120.512,"average_price":350.25,"last_price":402.1}]}`)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"status":"error","message":"not found"}`)
		}
	}))
	defer kite.Close()
	oldLogin, oldAPI := kiteLoginURL, kiteAPIURL
	kiteLoginURL, kiteAPIURL = kite.URL+"/connect/login", kite.URL
	defer func() { kiteLoginURL, kiteAPIURL = oldLogin, oldAPI }()

	srv := newTestServer(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "TCS", "qty": 1, "amount": 3000_00}, 201, nil) // held outside Zerodha
	noFollow := &http.Client{Jar: me.hc.Jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	location := func(path string) *url.URL {
		t.Helper()
		resp, err := noFollow.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
		u, _ := url.Parse(resp.Header.Get("Location"))
		return u
	}

	// Not set up yet.
	if u := location("/api/invest/kite/start"); u.Query().Get("kite") != "setup" {
		t.Fatalf("no keys: %s", u)
	}
	t.Setenv("KITE_API_KEY", "key1")
	t.Setenv("KITE_API_SECRET", "secret1")

	start := func() string {
		u := location("/api/invest/kite/start")
		if !strings.HasPrefix(u.String(), kite.URL+"/connect/login") || u.Query().Get("api_key") != "key1" {
			t.Fatalf("start went to %s", u)
		}
		params, _ := url.ParseQuery(u.Query().Get("redirect_params"))
		return params.Get("state")
	}

	// A forged state is refused, and the state is single-use.
	state := start()
	if u := location("/api/invest/kite/callback?status=success&request_token=rt-good&state=forged"); u.Query().Get("kite") != "error" {
		t.Fatalf("forged: %s", u)
	}
	if u := location("/api/invest/kite/callback?status=success&request_token=rt-good&state=" + state); u.Query().Get("kite") != "error" {
		t.Fatalf("reused state: %s", u)
	}
	// Zerodha's own refusal reaches the person.
	state = start()
	if u := location("/api/invest/kite/callback?status=success&request_token=rt-bad&state=" + state); !strings.Contains(u.Query().Get("msg"), "expired") {
		t.Fatalf("bad token: %s", u)
	}
	// Someone else's browser, with no Kosh session, gets nothing.
	other := newClient(t, srv)
	otherNoFollow := &http.Client{Jar: other.hc.Jar, CheckRedirect: noFollow.CheckRedirect}
	resp, _ := otherNoFollow.Get(srv.URL + "/api/invest/kite/callback?status=success&request_token=rt-good&state=" + state)
	resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Location"), "kite=error") {
		t.Fatalf("no session: %s", resp.Header.Get("Location"))
	}

	state = start()
	u := location("/api/invest/kite/callback?status=success&request_token=rt-good&state=" + state)
	if u.Path != "/invest/holdings" || u.Query().Get("kite") != "ok" || u.Query().Get("n") != "3" {
		t.Fatalf("sync: %s", u)
	}
	if loggedOut.Load() < 1 {
		t.Fatal("the Zerodha session was not logged out")
	}

	var h holdingsOut
	me.do("GET", "/api/invest/holdings", nil, 200, &h)
	if h.Zerodha.Sync == nil || h.Zerodha.Sync.Holdings != 3 || !h.Zerodha.Configured {
		t.Fatalf("sync %+v", h.Zerodha)
	}
	var zTCS, ownTCS, fund bool
	for _, x := range h.Holdings {
		switch {
		case x.Symbol == "TCS" && x.Broker == brokerZerodha:
			// 8 settled + 2 at T1, at ₹3,400 cost and ₹3,600.50 now.
			zTCS = x.Qty == 10 && x.Cost == 34_000_00 && x.Value != nil && *x.Value == 36_005_00 && x.ISIN != nil
		case x.Symbol == "TCS" && x.Broker == brokerOwn:
			// The same company, held elsewhere, is valued at Zerodha's price.
			ownTCS = x.Value != nil && *x.Value == 3_600_50
		case x.Kind == "fund":
			fund = x.Qty == 120.512 && x.Name == "Tata Ethical Fund Direct Growth" && x.Value != nil
		}
	}
	if !zTCS || !ownTCS || !fund || len(h.Holdings) != 4 {
		t.Fatalf("holdings after sync %+v", h.Holdings)
	}

	// A second sync replaces, never adds to, the snapshot.
	state = start()
	location("/api/invest/kite/callback?status=success&request_token=rt-good&state=" + state)
	me.do("GET", "/api/invest/holdings", nil, 200, &h)
	if len(h.Holdings) != 4 {
		t.Fatalf("after resync %d holdings", len(h.Holdings))
	}
}

func TestHoldingsAgentTools(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "TCS", "isin": "INE467B01029", "qty": 2, "amount": 7000_00}, 201, nil)
	var made struct{ Key string }
	me.do("POST", "/api/agents", map[string]any{"name": "Instinct", "scope": "write", "sections": []string{"invest"}}, 201, &made)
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
	call("watch_stock", map[string]any{"symbol": "WIPRO", "note": "Check debt"}, 200)
	call("watch_stock", map[string]any{"isin": "not-an-isin"}, 400)
	out := call("list_holdings", nil, 200)
	holdings := out["holdings"].([]any)
	if len(holdings) != 1 || holdings[0].(map[string]any)["cost"] != float64(7000) || len(out["watching"].([]any)) != 1 {
		t.Fatalf("list_holdings %v", out)
	}
	call("watch_stock", map[string]any{"symbol": "wipro", "remove": true}, 200)
	call("watch_stock", map[string]any{"symbol": "wipro", "remove": true}, 400)
	o := call("invest_overview", nil, 200)
	if o["holdings"].(map[string]any)["count"] != float64(1) {
		t.Fatalf("overview holdings %v", o["holdings"])
	}
}
