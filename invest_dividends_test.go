package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDividendsPurifyAndZakatableShare(t *testing.T) {
	srv, _ := newTestServerDB(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"finance", "invest"}}}, 200, nil)
	var hdfc struct{ ID int64 }
	me.do("POST", "/api/accounts", map[string]any{"name": "HDFC", "kind": "bank", "color": "#3B82F6", "icon": "🏦"}, 201, &hdfc)
	me.do("POST", "/api/invest/trades", map[string]any{"isin": "INE467B01029", "symbol": "TCS", "name": "Tata Consultancy Services Ltd", "qty": 10, "amount": 30_000_00, "tradedOn": "2025-03-01"}, 201, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"isin": "INE009A01021", "symbol": "INFY", "qty": 4, "amount": 6_000_00, "tradedOn": "2025-03-01"}, 201, nil)

	// TCS's figures: interest is 1% of its income, so 1% of dividends goes.
	f := func(v float64) map[string]any {
		return map[string]any{"value": v, "source": "https://www.bseindia.com/ar.pdf", "location": "p. 200"}
	}
	me.do("POST", "/api/invest/fundamentals", map[string]any{"isin": "INE467B01029", "periodEnd": "2026-03-31", "basis": "consolidated", "unit": "crore",
		"figures": map[string]any{"total_assets": f(100000), "interest_bearing_debt": f(0), "interest_income": f(500), "total_income": f(50000),
			"receivables": f(20000), "cash_and_bank": f(10000), "inventories": f(1000), "interest_bearing_investments": f(9000), "shares_outstanding": f(1000000000)}}, 201, nil)

	// An income already in Money that reads like a dividend.
	me.do("POST", "/api/transactions", map[string]any{"kind": "income", "amount": 1000_00, "accountId": hdfc.ID, "note": "ACH C- TCS FINAL DIV 2026", "occurredAt": "2026-07-01T10:00"}, 201, nil)
	me.do("POST", "/api/transactions", map[string]any{"kind": "income", "amount": 50000_00, "accountId": hdfc.ID, "note": "Salary", "occurredAt": "2026-07-01T10:00"}, 201, nil)
	var d dividendsOut
	me.do("GET", "/api/invest/dividends", nil, 200, &d)
	if len(d.Suggested) != 1 || d.Suggested[0].Symbol != "TCS" || d.Suggested[0].AssetID == nil {
		t.Fatalf("suggestions %+v", d.Suggested)
	}
	tcs := *d.Suggested[0].AssetID
	me.do("POST", "/api/invest/dividends", map[string]any{"assetId": tcs, "receivedOn": "2026-07-01", "amount": 1000_00, "transactionId": d.Suggested[0].TxID}, 200, &d)
	me.do("POST", "/api/invest/dividends", map[string]any{"assetId": tcs, "receivedOn": "2026-07-01", "amount": 1000_00, "transactionId": d.Dividends[0].TxID}, 400, nil)
	// By hand, into HDFC: Money gets the income too.
	me.do("POST", "/api/invest/dividends", map[string]any{"symbol": "TCS", "isin": "INE467B01029", "receivedOn": "2026-11-01", "amount": 500_00, "tds": 50_00, "accountId": hdfc.ID}, 200, &d)
	me.do("POST", "/api/invest/dividends", map[string]any{"isin": "INE009A01021", "receivedOn": "2026-10-01", "amount": 200_00}, 200, &d)
	me.do("POST", "/api/invest/dividends", map[string]any{"isin": "INE009A01021", "receivedOn": "2099-10-01", "amount": 200_00}, 400, nil)
	if len(d.Suggested) != 0 || d.Owed != 10_00+5_50 || d.UnknownCount != 1 || d.UnknownAmount != 200_00 || d.ToPurify != 15_50 {
		t.Fatalf("dividends %+v", d)
	}
	var txs struct{ Items []transaction }
	me.do("GET", "/api/transactions?limit=10", nil, 200, &txs)
	found := false
	for _, x := range txs.Items {
		if x.Note == "Dividend from TCS" && x.Amount == 500_00 && x.Kind == "income" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the hand-added dividend should be in Money: %+v", txs)
	}

	// Giving it away.
	me.do("POST", "/api/invest/purify", map[string]any{"amount": 10_00, "accountId": hdfc.ID, "occurredAt": "2026-12-01T10:00"}, 200, &d)
	if d.Given != 10_00 || d.ToPurify != 5_50 {
		t.Fatalf("after giving %+v", d)
	}
	var inv struct {
		Purify   purifySummary `json:"purify"`
		Holdings holdingTotals `json:"holdings"`
		Zakat    zakatSummary  `json:"zakat"`
	}
	me.do("GET", "/api/invest", nil, 200, &inv)
	if inv.Purify.ToPurify != 5_50 || inv.Purify.Count != 3 {
		t.Fatalf("summary %+v", inv.Purify)
	}

	// Zakat on the zakatable share: TCS at (10000+20000+1000+9000) crore over
	// 100 crore shares = ₹400 a share × 10; INFY has no figures, so at cost.
	me.do("PUT", "/api/invest/plan", map[string]any{"stockZakat": "zakatable"}, 200, nil)
	me.do("GET", "/api/invest", nil, 200, &inv)
	var line *zakatLine
	for i, l := range inv.Zakat.Lines {
		if l.Label == "Shares and funds" {
			line = &inv.Zakat.Lines[i]
		}
	}
	if line == nil || line.Amount != 4000_00+6_000_00 || !strings.Contains(line.Note, "1 of 2 at the company's zakatable share") {
		t.Fatalf("zakat line %+v", line)
	}

	// The stock's page lists its dividends.
	var st stockView
	me.do("GET", fmt.Sprintf("/api/invest/assets/%d", tcs), nil, 200, &st)
	if len(st.Dividends) != 2 || st.Dividends[0].Purify == nil || *st.Dividends[0].Purify != 5_50 {
		t.Fatalf("stock dividends %+v", st.Dividends)
	}

	// Agents: add_dividend needs Money to add the income there.
	var made struct{ Key string }
	me.do("POST", "/api/agents", map[string]any{"name": "Instinct", "scope": "write", "sections": []string{"invest"}}, 201, &made)
	code, out, _ := postJSON(t, &http.Client{}, srv.URL+"/agent/"+made.Key+"/add_dividend", map[string]any{"symbol": "TCS", "amount": 120, "received_on": "2026-12-01", "account": "HDFC"}, nil)
	if code != 400 {
		t.Fatalf("account without Money: %d %v", code, out)
	}
	code, out, _ = postJSON(t, &http.Client{}, srv.URL+"/agent/"+made.Key+"/add_dividend", map[string]any{"symbol": "TCS", "amount": 120, "received_on": "2026-12-01"}, nil)
	if code != 200 || out["purifyThisOne"] != 1.2 {
		t.Fatalf("add_dividend %d %v", code, out)
	}
	code, out, _ = postJSON(t, &http.Client{}, srv.URL+"/agent/"+made.Key+"/invest_overview", nil, nil)
	if code != 200 || out["purification"].(map[string]any)["toGiveAway"] != 6.7 {
		t.Fatalf("overview %d %v", code, out["purification"])
	}
}
