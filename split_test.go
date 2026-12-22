package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// One ₹1,000 bill paid ₹800 in cash and ₹200 from the bank.
func TestPaidFromSeveralAccounts(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	cash := signUp(t, me, "Abdullah")
	var bank, card account
	me.do("POST", "/api/accounts", map[string]any{"name": "HDFC", "kind": "bank", "color": "#3B82F6", "icon": "🏦", "openingBalance": 5_000_00}, 201, &bank)
	me.do("POST", "/api/accounts", map[string]any{"name": "Card", "kind": "bank", "color": "#3B82F6", "icon": "💳"}, 201, &card)
	balances := func() map[int64]int64 {
		t.Helper()
		var boot struct {
			Accounts []account `json:"accounts"`
		}
		me.do("GET", "/api/bootstrap", nil, 200, &boot)
		out := map[int64]int64{}
		for _, a := range boot.Accounts {
			out[a.ID] = a.Balance
		}
		return out
	}
	start := balances()

	body := func(amount int64, parts ...[2]int64) map[string]any {
		ps := []map[string]any{}
		for _, p := range parts {
			ps = append(ps, map[string]any{"accountId": p[0], "amount": p[1]})
		}
		return map[string]any{"kind": "expense", "amount": amount, "accountId": parts[0][0], "note": "Groceries", "occurredAt": "2026-12-18T10:00", "parts": ps}
	}

	// What can't be saved.
	me.do("POST", "/api/transactions", body(1000_00, [2]int64{cash, 800_00}, [2]int64{bank.ID, 100_00}), 400, nil) // adds up to 900
	me.do("POST", "/api/transactions", body(1000_00, [2]int64{cash, 800_00}, [2]int64{cash, 200_00}), 400, nil)    // same account twice
	me.do("POST", "/api/transactions", body(1000_00, [2]int64{cash, 1000_00}, [2]int64{bank.ID, 0}), 400, nil)     // a part of nothing
	inc := body(1000_00, [2]int64{cash, 800_00}, [2]int64{bank.ID, 200_00})
	inc["kind"] = "income"
	me.do("POST", "/api/transactions", inc, 400, nil)
	other := newClient(t, srv)
	theirs := signUp(t, other, "Stranger")
	me.do("POST", "/api/transactions", body(1000_00, [2]int64{cash, 800_00}, [2]int64{theirs, 200_00}), 400, nil)

	var tx transaction
	me.do("POST", "/api/transactions", body(1000_00, [2]int64{cash, 800_00}, [2]int64{bank.ID, 200_00}), 201, &tx)
	if tx.SplitID == nil || *tx.SplitID != tx.ID || len(tx.Parts) != 2 || tx.Parts[0].AccountID != cash || tx.Parts[1].Amount != 200_00 || tx.Amount != 800_00 {
		t.Fatalf("created: %+v", tx)
	}
	b := balances()
	if b[cash] != start[cash]-800_00 || b[bank.ID] != start[bank.ID]-200_00 {
		t.Fatalf("balances: %v, were %v", b, start)
	}

	// Both parts are listed, each knowing the whole; an account lists its own.
	var page struct {
		Items []transaction `json:"items"`
	}
	me.do("GET", "/api/transactions", nil, 200, &page)
	if len(page.Items) != 2 || page.Items[0].SplitID == nil || len(page.Items[0].Parts) != 2 {
		t.Fatalf("list: %+v", page.Items)
	}
	me.do("GET", "/api/transactions?account="+itoa(bank.ID), nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].Amount != 200_00 {
		t.Fatalf("bank's list: %+v", page.Items)
	}
	me.do("GET", "/api/transactions?q=1000", nil, 200, &page)
	if len(page.Items) != 2 {
		t.Fatalf("found by total: %d", len(page.Items))
	}

	// Editing a part edits the whole: the note reaches both, while the
	// amount can't change without saying how it was paid.
	second := tx.Parts[1].ID
	me.do("PATCH", "/api/transactions/"+itoa(second), map[string]any{"note": "Vegetables"}, 200, &tx)
	if tx.ID != *tx.SplitID || tx.Note != "Vegetables" {
		t.Fatalf("edit through a part: %+v", tx)
	}
	me.do("GET", "/api/transactions?account="+itoa(bank.ID), nil, 200, &page)
	if page.Items[0].Note != "Vegetables" {
		t.Fatalf("note not on every part: %+v", page.Items[0])
	}
	me.do("PATCH", "/api/transactions/"+itoa(tx.ID), map[string]any{"amount": 1200_00}, 400, nil)

	// Three accounts now, then just one.
	me.do("PATCH", "/api/transactions/"+itoa(tx.ID), body(1200_00, [2]int64{cash, 500_00}, [2]int64{bank.ID, 500_00}, [2]int64{card.ID, 200_00}), 200, &tx)
	if len(tx.Parts) != 3 {
		t.Fatalf("three parts: %+v", tx.Parts)
	}
	b = balances()
	if b[cash] != start[cash]-500_00 || b[bank.ID] != start[bank.ID]-500_00 || b[card.ID] != start[card.ID]-200_00 {
		t.Fatalf("balances after edit: %v", b)
	}
	one := body(1200_00, [2]int64{bank.ID, 1200_00})
	one["parts"] = []any{}
	one["accountId"] = bank.ID
	me.do("PATCH", "/api/transactions/"+itoa(tx.ID), one, 200, &tx)
	if tx.SplitID != nil || tx.Parts != nil || tx.Amount != 1200_00 || tx.AccountID != bank.ID {
		t.Fatalf("back to one account: %+v", tx)
	}
	me.do("GET", "/api/transactions", nil, 200, &page)
	if len(page.Items) != 1 {
		t.Fatalf("other parts left behind: %+v", page.Items)
	}

	// Split again; deleting any part deletes the payment.
	me.do("PATCH", "/api/transactions/"+itoa(tx.ID), body(1200_00, [2]int64{cash, 700_00}, [2]int64{bank.ID, 500_00}), 200, &tx)
	var ins struct {
		Largest []transaction `json:"largest"`
	}
	me.do("GET", "/api/insights?from=2026-12-01&to=2026-12-31", nil, 200, &ins)
	if len(ins.Largest) != 1 || ins.Largest[0].ID != tx.ID {
		t.Fatalf("insights lists the payment once: %+v", ins.Largest)
	}
	other.do("DELETE", "/api/transactions/"+itoa(tx.Parts[1].ID), nil, 204, nil)
	me.do("GET", "/api/transactions", nil, 200, &page)
	if len(page.Items) != 2 {
		t.Fatalf("someone else deleted it: %d", len(page.Items))
	}
	me.do("DELETE", "/api/transactions/"+itoa(tx.Parts[1].ID), nil, 204, nil)
	me.do("GET", "/api/transactions", nil, 200, &page)
	if len(page.Items) != 0 {
		t.Fatalf("parts left: %+v", page.Items)
	}
	if b := balances(); b[cash] != start[cash] || b[bank.ID] != start[bank.ID] {
		t.Fatalf("balances after delete: %v", b)
	}
}

// splitSetup is someone with Cash and a bank who can pay from both.
type splitSetup struct {
	me         *client
	cash, bank int64
}

func newSplitSetup(t *testing.T, srv *httptest.Server) splitSetup {
	t.Helper()
	me := newClient(t, srv)
	s := splitSetup{me: me, cash: signUp(t, me, "Abdullah")}
	var bank idResp
	me.do("POST", "/api/accounts", map[string]any{"name": "HDFC", "kind": "bank", "color": "#3B82F6", "icon": "🏦", "last4": "4521"}, 201, &bank)
	s.bank = bank.ID
	return s
}

// pay saves ₹1,000: ₹800 in cash, ₹200 from the bank.
func (s splitSetup) pay(at string, more map[string]any) transaction {
	body := map[string]any{"kind": "expense", "amount": 1000_00, "accountId": s.cash, "occurredAt": at, "note": "Bill",
		"parts": []map[string]any{{"accountId": s.cash, "amount": 800_00}, {"accountId": s.bank, "amount": 200_00}}}
	for k, v := range more {
		body[k] = v
	}
	var tx transaction
	s.me.do("POST", "/api/transactions", body, 201, &tx)
	return tx
}

func (s splitSetup) list(q string) []transaction {
	var page struct {
		Items []transaction `json:"items"`
	}
	s.me.do("GET", "/api/transactions"+q, nil, 200, &page)
	return page.Items
}

// spent is what every row adds up to.
func (s splitSetup) spent() (total int64, rows int) {
	for _, t := range s.list("") {
		total += t.Amount
		rows++
	}
	return total, rows
}

// A vehicle's cost paid from two accounts, changed and deleted from the
// garage, never leaves one account's part behind.
func TestSplitVehicleCost(t *testing.T) {
	s := newSplitSetup(t, newTestServer(t))
	var bike idResp
	s.me.do("POST", "/api/vehicles", map[string]any{"kind": "bike", "name": "Pulsar", "color": "#3B82F6"}, 201, &bike)
	link := map[string]any{"vehicle": map[string]any{"vehicleId": bike.ID, "kind": "service", "title": "Chain"}}
	s.pay("2026-12-18T10:00", link)
	logs := func() []vehicleLog {
		var g garage
		s.me.do("GET", "/api/vehicles", nil, 200, &g)
		return g.Logs
	}
	log := logs()[0]
	if log.Amount != 1000_00 {
		t.Fatalf("the garage says %d", log.Amount)
	}
	path := "/api/vehicle-logs/" + itoa(log.ID)

	// A new date and note reach both parts.
	s.me.do("PATCH", path, map[string]any{"occurredOn": "2026-12-17", "accountId": s.cash, "note": "front"}, 200, nil)
	for _, x := range s.list("") {
		if x.OccurredAt[:10] != "2026-12-17" || !strings.Contains(x.Note, "front") || len(x.Parts) != 2 {
			t.Fatalf("part not changed: %+v", x)
		}
	}
	// The amount can't change without saying who paid what.
	s.me.do("PATCH", path, map[string]any{"amount": 1200_00}, 400, nil)
	if total, rows := s.spent(); total != 1000_00 || rows != 2 {
		t.Fatalf("after a refused change: %d in %d rows", total, rows)
	}
	// Paid from the bank after all: all of it.
	s.me.do("PATCH", path, map[string]any{"accountId": s.bank}, 200, nil)
	if l := s.list(""); len(l) != 1 || l[0].Amount != 1000_00 || l[0].AccountID != s.bank || l[0].SplitID != nil {
		t.Fatalf("one account: %+v", l)
	}
	s.me.do("DELETE", path, nil, 204, nil)

	// Deleting the log, or saying it wasn't paid from an account, takes both.
	s.pay("2026-12-18T10:00", link)
	s.me.do("DELETE", "/api/vehicle-logs/"+itoa(logs()[0].ID), nil, 204, nil)
	if total, rows := s.spent(); rows != 0 {
		t.Fatalf("left after delete: %d in %d rows", total, rows)
	}
	s.pay("2026-12-18T10:00", link)
	s.me.do("PATCH", "/api/vehicle-logs/"+itoa(logs()[0].ID), map[string]any{"accountId": nil}, 200, nil)
	if total, rows := s.spent(); rows != 0 {
		t.Fatalf("left after unpaying: %d in %d rows", total, rows)
	}
}

// An insurance paid from two accounts counts in full for the vehicle.
func TestSplitVehicleDocument(t *testing.T) {
	s := newSplitSetup(t, newTestServer(t))
	var bike, doc idResp
	s.me.do("POST", "/api/vehicles", map[string]any{"kind": "bike", "name": "Pulsar", "color": "#3B82F6"}, 201, &bike)
	s.me.do("POST", "/api/vehicle-documents", map[string]any{"vehicleId": bike.ID, "type": "insurance", "issuedOn": "2026-12-01", "expiresOn": "2027-11-30", "amount": 1000_00, "accountId": s.cash}, 201, &doc)
	s.me.do("PATCH", "/api/transactions/"+itoa(s.list("")[0].ID), map[string]any{
		"parts": []map[string]any{{"accountId": s.cash, "amount": 800_00}, {"accountId": s.bank, "amount": 200_00}}}, 200, nil)
	s.me.do("PATCH", "/api/vehicle-documents/"+itoa(doc.ID), map[string]any{"issuer": "Acko"}, 200, nil)
	var g garage
	s.me.do("GET", "/api/vehicles", nil, 200, &g)
	if len(g.Logs) != 1 || g.Logs[0].Amount != 1000_00 {
		t.Fatalf("logs %+v", g.Logs)
	}
	if total, rows := s.spent(); total != 1000_00 || rows != 2 {
		t.Fatalf("%d in %d rows", total, rows)
	}
}

// The bank's message about its ₹200 is matched to the bank's part, and stays
// matched when the payment is edited.
func TestSplitKeepsBankMessage(t *testing.T) {
	srv, db := newTestServerDB(t)
	s := newSplitSetup(t, srv)
	tx := s.pay("2026-12-18T10:00", nil)
	bankPart := tx.Parts[1].ID
	if _, err := db.Exec(`UPDATE transactions SET ref = '531712345678' WHERE id = ?`, bankPart); err != nil {
		t.Fatal(err)
	}
	s.me.do("PATCH", "/api/transactions/"+itoa(tx.ID), map[string]any{"note": "Rice", "amount": 1100_00,
		"parts": []map[string]any{{"accountId": s.cash, "amount": 900_00}, {"accountId": s.bank, "amount": 200_00}}}, 200, &tx)
	l := s.list("?account=" + itoa(s.bank))
	if len(l) != 1 || l[0].ID != bankPart || l[0].Ref != "531712345678" || l[0].Note != "Rice" {
		t.Fatalf("bank's part %+v", l)
	}
}

func TestSplitCountsOnce(t *testing.T) {
	s := newSplitSetup(t, newTestServer(t))
	s.pay("2026-12-18T10:00", nil)
	var ins struct {
		Totals, Counts map[string]int64
		Categories     []categoryTotal
	}
	s.me.do("GET", "/api/insights?from=2026-12-01&to=2026-12-31", nil, 200, &ins)
	if ins.Totals["expense"] != 1000_00 || ins.Counts["expense"] != 1 || len(ins.Categories) != 1 || ins.Categories[0].Count != 1 {
		t.Fatalf("insights %+v", ins)
	}
	// Another app has it as one ₹1,000 entry: not new.
	var p importPreviewResp
	s.me.do("POST", "/api/import/preview", map[string]any{"csv": "Date,Note,Amount,Category,Type\n2026-12-18 04:30:00 +0000,Bill,1000.00,Food,Expense\n", "timezone": "Asia/Kolkata"}, 200, &p)
	if p.Similar != 1 || p.New != 0 {
		t.Fatalf("import %+v", p)
	}
}

// A loan you let go is an expense no account paid.
func TestSplitNotForWriteOff(t *testing.T) {
	s := newSplitSetup(t, newTestServer(t))
	var p idResp
	s.me.do("POST", "/api/people", map[string]any{"name": "Rahul", "color": "#0072BC"}, 201, &p)
	s.me.do("POST", "/api/transactions", map[string]any{"kind": "lend", "amount": 1000_00, "accountId": s.cash, "personId": p.ID, "occurredAt": "2026-12-01T10:00"}, 201, nil)
	s.me.do("POST", "/api/people/"+itoa(p.ID)+"/write-off", map[string]any{"amount": 1000_00}, 200, nil)
	s.me.do("PATCH", "/api/transactions/"+itoa(s.list("?kind=expense")[0].ID), map[string]any{
		"parts": []map[string]any{{"accountId": s.cash, "amount": 800_00}, {"accountId": s.bank, "amount": 200_00}}}, 400, nil)
}

// An AI agent sees what each part belongs to and can edit the payment.
func TestSplitAgent(t *testing.T) {
	srv := newTestServer(t)
	s := newSplitSetup(t, srv)
	tx := s.pay("2026-12-18T10:00", nil)
	var made struct{ Key string }
	s.me.do("POST", "/api/agents", map[string]any{"name": "Instinct", "scope": "write"}, 201, &made)
	call := func(args map[string]any, want int) map[string]any {
		t.Helper()
		code, out, _ := postJSON(t, &http.Client{}, srv.URL+"/agent/"+made.Key+"/update_transaction", args, nil)
		if code != want {
			t.Fatalf("%v: %d %v", args, code, out)
		}
		return out
	}
	// Through either part.
	for _, p := range tx.Parts {
		saved := call(map[string]any{"id": p.ID, "note": "Rice"}, 200)["saved"].(map[string]any)
		if saved["amount"] != float64(800) || saved["partOfPayment"] != float64(1000) || saved["note"] != "Rice" {
			t.Fatalf("saved %v", saved)
		}
	}
	call(map[string]any{"id": tx.ID, "amount": 1200}, 400)
	if total, rows := s.spent(); total != 1000_00 || rows != 2 {
		t.Fatalf("%d in %d rows", total, rows)
	}
}
