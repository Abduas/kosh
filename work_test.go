package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type workResp struct {
	Today    string        `json:"today"`
	Clients  []workClient  `json:"clients"`
	Projects []workProject `json:"projects"`
	Logins   []workLogin   `json:"logins"`
	Items    []workItem    `json:"items"`
	Renewals []workRenewal `json:"renewals"`
	Plans    []workPlan    `json:"plans"`
	Bills    []workBill    `json:"bills"`
}

func signUp(t *testing.T, c *client, name string) int64 {
	t.Helper()
	c.do("POST", "/api/auth/signup", map[string]string{"name": name, "username": strings.ToLower(name), "password": "password123"}, 201, nil)
	var boot struct {
		Accounts []account `json:"accounts"`
	}
	c.do("GET", "/api/bootstrap", nil, 200, &boot)
	return boot.Accounts[0].ID
}

func TestWorkFlow(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	cash := signUp(t, me, "Abdullah")
	today := todayStr()

	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"finance", "vehicles", "work"}}}, 200, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"work", "boats"}}}, 400, nil)

	// A client and their project.
	me.do("POST", "/api/work/clients", map[string]any{"name": "", "color": "#7C5CFF"}, 400, nil)
	me.do("POST", "/api/work/clients", map[string]any{"name": "Ahmed", "color": "#7C5CFF", "email": "not an email"}, 400, nil)
	var ahmed workClient
	me.do("POST", "/api/work/clients", map[string]any{"name": "Ahmed", "company": "Ahmed Traders", "phone": "+91 98765 43210", "color": "#7C5CFF"}, 201, &ahmed)
	me.do("POST", "/api/work/projects", map[string]any{"name": "Shop", "url": "javascript:alert(1)"}, 400, nil)
	var shop workProject
	me.do("POST", "/api/work/projects", map[string]any{"name": "Shop site", "clientId": ahmed.ID, "url": "ahmedtraders.in"}, 201, &shop)
	if shop.URL != "https://ahmedtraders.in" || shop.Status != "live" {
		t.Fatalf("project: %+v", shop)
	}

	// Which account the hosting is under; never a password.
	var login workLogin
	me.do("POST", "/api/work/logins", map[string]any{"provider": "Hostinger", "username": "me@example.com", "owner": "me", "savedIn": "Bitwarden"}, 201, &login)

	// Hosting billed to the client, expiring in 20 days: its bill is due
	// 10 days before, so it's made straight away. The client comes from
	// the project.
	exp := addDays(today, 20)
	me.do("POST", "/api/work/items", map[string]any{"kind": "hosting", "name": "Hostinger Business", "projectId": shop.ID, "billing": "bill"}, 400, nil) // no charge
	var hosting workItem
	me.do("POST", "/api/work/items", map[string]any{"kind": "hosting", "name": "Hostinger Business", "projectId": shop.ID, "loginId": login.ID,
		"expiresOn": exp, "cost": 300000, "billing": "bill", "charge": 450000, "collectDays": 10}, 201, &hosting)
	if hosting.ClientID == nil || *hosting.ClientID != ahmed.ID {
		t.Fatalf("client not taken from the project: %+v", hosting)
	}
	// A domain bought separately, paid by you and not billed.
	var domain workItem
	me.do("POST", "/api/work/items", map[string]any{"kind": "domain", "name": "https://www.AhmedTraders.in/about", "clientId": ahmed.ID, "expiresOn": addDays(today, 200)}, 201, &domain)
	if domain.Name != "ahmedtraders.in" {
		t.Fatalf("domain not cleaned: %q", domain.Name)
	}

	// An AMC that started a year ago and hasn't been billed: both missed
	// cycles are billed (it moves on to next year).
	var amc workPlan
	me.do("POST", "/api/work/plans", map[string]any{"clientId": ahmed.ID, "title": "Website AMC", "amount": 800000, "everyMonths": 12, "nextOn": addDays(today, -370)}, 201, &amc)

	var w workResp
	me.do("GET", "/api/work", nil, 200, &w)
	if len(w.Bills) != 3 {
		t.Fatalf("want 3 bills (hosting + 2 AMC cycles), got %d: %+v", len(w.Bills), w.Bills)
	}
	// Loading again, as a job and the app would, never bills twice.
	me.do("GET", "/api/work", nil, 200, &w)
	if len(w.Bills) != 3 {
		t.Fatalf("bills made twice: %d", len(w.Bills))
	}
	var hostingBill *workBill
	for i, b := range w.Bills {
		if b.Source == "item" {
			hostingBill = &w.Bills[i]
		}
	}
	if hostingBill == nil || hostingBill.DueOn != addDays(exp, -10) || hostingBill.Amount != 450000 || hostingBill.Tax != 0 {
		t.Fatalf("hosting bill: %+v", hostingBill)
	}
	for _, p := range w.Plans {
		if p.ID == amc.ID && p.NextOn <= addDays(today, billAhead) {
			t.Fatalf("plan didn't move on: %s", p.NextOn)
		}
	}

	// Correcting the hosting's date moves its open bill; no second bill.
	me.do("PATCH", fmt.Sprintf("/api/work/items/%d", hosting.ID), map[string]any{"expiresOn": addDays(today, 22)}, 200, nil)
	me.do("GET", "/api/work", nil, 200, &w)
	if len(w.Bills) != 3 {
		t.Fatalf("correcting a date made another bill: %d", len(w.Bills))
	}

	// Paid into cash: income in Money. Undo takes it back out.
	var paid workBill
	me.do("POST", fmt.Sprintf("/api/work/bills/%d/pay", hostingBill.ID), map[string]any{"accountId": cash}, 200, &paid)
	if paid.Status != "paid" || paid.TransactionID == nil || paid.AccountID == nil || *paid.AccountID != cash {
		t.Fatalf("paid: %+v", paid)
	}
	me.do("POST", fmt.Sprintf("/api/work/bills/%d/pay", hostingBill.ID), map[string]any{"accountId": cash}, 400, nil)
	var txs struct {
		Items []transaction `json:"items"`
	}
	me.do("GET", "/api/transactions?kind=income", nil, 200, &txs)
	if len(txs.Items) != 1 || txs.Items[0].Amount != 450000 {
		t.Fatalf("income: %+v", txs.Items)
	}
	me.do("POST", fmt.Sprintf("/api/work/bills/%d/unpay", hostingBill.ID), nil, 200, &paid)
	me.do("GET", "/api/transactions?kind=income", nil, 200, &txs)
	if paid.Status != "open" || len(txs.Items) != 0 {
		t.Fatalf("unpay: %+v, %d incomes", paid, len(txs.Items))
	}

	// Renewing: the new expiry is a cycle on; the cost is an expense.
	var renewed workItem
	me.do("POST", fmt.Sprintf("/api/work/items/%d/renew", hosting.ID), map[string]any{"accountId": cash}, 200, &renewed)
	if *renewed.ExpiresOn != addMonthsClamped(addDays(today, 22), 12) {
		t.Fatalf("renewed to %v", *renewed.ExpiresOn)
	}
	me.do("POST", fmt.Sprintf("/api/work/items/%d/renew", hosting.ID), map[string]any{"expiresOn": today}, 400, nil)
	me.do("GET", "/api/work", nil, 200, &w)
	if len(w.Renewals) != 1 || w.Renewals[0].Amount != 300000 || w.Renewals[0].TransactionID == nil {
		t.Fatalf("renewals: %+v", w.Renewals)
	}

	// GST: off without a GSTIN, whatever the switch says.
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"gstin": "not-a-gstin"}}, 400, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"gstRate": 41}}, 400, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"gstOn": true, "gstRate": 18}}, 200, nil)
	var b workBill
	me.do("POST", "/api/work/bills", map[string]any{"clientId": ahmed.ID, "title": "New page", "amount": 100000}, 201, &b)
	if b.Tax != 0 {
		t.Fatalf("GST charged without a GSTIN: %d", b.Tax)
	}
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"gstin": "32ABCDE1234F1Z5"}}, 200, nil)
	me.do("POST", "/api/work/bills", map[string]any{"clientId": ahmed.ID, "title": "Logo", "amount": 100050}, 201, &b)
	if b.Tax != 18009 {
		t.Fatalf("GST: %d", b.Tax)
	}
	me.do("PATCH", fmt.Sprintf("/api/work/bills/%d", b.ID), map[string]any{"status": "paid"}, 400, nil)
	me.do("PATCH", fmt.Sprintf("/api/work/bills/%d", b.ID), map[string]any{"status": "waived"}, 200, &b)
	if b.Status != "waived" {
		t.Fatal("not waived")
	}

	// Deleting the client takes its AMCs and bills; Money keeps its entries.
	me.do("DELETE", fmt.Sprintf("/api/work/clients/%d", ahmed.ID), nil, 204, nil)
	me.do("GET", "/api/work", nil, 200, &w)
	if len(w.Bills) != 0 || len(w.Plans) != 0 || len(w.Items) != 2 || w.Items[0].ClientID != nil {
		t.Fatalf("after deleting the client: %d bills, %d plans, items %+v", len(w.Bills), len(w.Plans), w.Items)
	}
}

// Nobody can read, change or point at someone else's Work.
func TestWorkIsolation(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	signUp(t, me, "Abdullah")
	other := newClient(t, srv)
	otherCash := signUp(t, other, "Mallory")

	var cl workClient
	me.do("POST", "/api/work/clients", map[string]any{"name": "Ahmed", "color": "#7C5CFF"}, 201, &cl)
	var it workItem
	me.do("POST", "/api/work/items", map[string]any{"kind": "hosting", "name": "VPS", "clientId": cl.ID, "expiresOn": addDays(todayStr(), 5), "billing": "bill", "charge": 1000}, 201, &it)
	var w workResp
	me.do("GET", "/api/work", nil, 200, &w)
	bill := w.Bills[0]

	other.do("GET", "/api/work", nil, 200, &w)
	if len(w.Clients)+len(w.Items)+len(w.Bills) != 0 {
		t.Fatal("someone else's work is visible")
	}
	other.do("PATCH", fmt.Sprintf("/api/work/clients/%d", cl.ID), map[string]any{"name": "x"}, 404, nil)
	other.do("PATCH", fmt.Sprintf("/api/work/items/%d", it.ID), map[string]any{"name": "x"}, 404, nil)
	other.do("POST", fmt.Sprintf("/api/work/items/%d/renew", it.ID), map[string]any{}, 404, nil)
	other.do("POST", fmt.Sprintf("/api/work/bills/%d/pay", bill.ID), map[string]any{"accountId": otherCash}, 404, nil)
	other.do("POST", fmt.Sprintf("/api/work/bills/%d/unpay", bill.ID), nil, 404, nil)
	other.do("DELETE", fmt.Sprintf("/api/work/bills/%d", bill.ID), nil, 404, nil)
	other.do("DELETE", fmt.Sprintf("/api/work/clients/%d", cl.ID), nil, 404, nil)
	// Pointing at someone else's client from your own rows.
	other.do("POST", "/api/work/projects", map[string]any{"name": "Mine", "clientId": cl.ID}, 400, nil)
	other.do("POST", "/api/work/plans", map[string]any{"clientId": cl.ID, "amount": 100, "nextOn": todayStr()}, 400, nil)
	other.do("POST", "/api/work/bills", map[string]any{"clientId": cl.ID, "title": "x", "amount": 100}, 400, nil)

	// And you can't be paid into someone else's account.
	me.do("POST", fmt.Sprintf("/api/work/bills/%d/pay", bill.ID), map[string]any{"accountId": otherCash}, 400, nil)
	me.do("GET", "/api/work", nil, 200, &w)
	if w.Bills[0].Status != "open" {
		t.Fatal("paid into someone else's account")
	}
}

func TestCleanDomain(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":                         "example.com",
		"https://www.Example.COM/path?x=1":    "example.com",
		"shop.client.co.in":                   "client.co.in",
		"user:pass@example.org:8443":          "example.org",
		"example.com.":                        "example.com",
		"münchen.de":                          "xn--mnchen-3ya.de",
		"https://blog.example.github.io/post": "example.github.io",
	} {
		got, err := cleanDomain(in)
		if err != nil || got != want {
			t.Errorf("cleanDomain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "localhost", "127.0.0.1", "com", "co.in", "not a domain"} {
		if got, err := cleanDomain(in); err == nil {
			t.Errorf("cleanDomain(%q) = %q, want an error", in, got)
		}
	}
}

func TestAddMonthsClamped(t *testing.T) {
	for _, c := range [][3]string{
		{"2027-01-31", "1", "2027-02-28"},
		{"2028-01-31", "1", "2028-02-29"},
		{"2027-03-15", "12", "2028-03-15"},
		{"2027-11-30", "3", "2028-02-29"},
	} {
		var n int64
		fmt.Sscan(c[1], &n)
		if got := addMonthsClamped(c[0], n); got != c[2] {
			t.Errorf("addMonthsClamped(%s, %d) = %s, want %s", c[0], n, got, c[2])
		}
	}
	if taxOn(100050, 1800) != 18009 || taxOn(maxAmount, 4000) <= 0 {
		t.Error("taxOn")
	}
}

// Kosh never fetches from private, loopback or cloud metadata addresses, or
// any port but 443.
func TestOutsideAddressGuard(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0",
		"::1", "fe80::1", "fc00::1", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "64:ff9b::a9fe:a9fe", "224.0.0.1"} {
		if publicAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s counted as public", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !publicAddr(netip.MustParseAddr(s)) {
			t.Errorf("%s counted as private", s)
		}
	}
	ctx := context.Background()
	for _, addr := range []string{"127.0.0.1:443", "169.254.169.254:443", "localhost:443", "[::1]:443", "1.1.1.1:80", "1.1.1.1:22"} {
		if c, err := guardedDial(ctx, "tcp", addr); err == nil {
			c.Close()
			t.Errorf("dialled %s", addr)
		}
	}
	if _, err := outsideClient.Get("http://example.com/"); err == nil {
		t.Error("plain http allowed")
	}
}

const rdapFixture = `{
  "objectClassName": "domain",
  "ldhName": "EXAMPLE.COM",
  "status": ["client transfer prohibited", "Client Delete Prohibited"],
  "events": [
    {"eventAction": "registration", "eventDate": "1995-08-14T04:00:00Z"},
    {"eventAction": "expiration", "eventDate": "%s"},
    {"eventAction": "last update of RDAP database", "eventDate": "2026-12-01T10:00:00Z"}
  ],
  "nameservers": [{"ldhName": "A.IANA-SERVERS.NET."}, {"ldhName": "b.iana-servers.net"}],
  "entities": [{"roles": ["registrar"], "vcardArray": ["vcard", [["version", {}, "text", "4.0"], ["fn", {}, "text", "Example Registrar, Inc."]]]}]
}`

func TestRDAPParse(t *testing.T) {
	info, err := parseRDAP([]byte(fmt.Sprintf(rdapFixture, "2027-08-13T04:00:00Z")), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if info.ExpiresOn != "2027-08-13" || info.RegisteredOn != "1995-08-14" || info.Registrar != "Example Registrar, Inc." ||
		strings.Join(info.Nameservers, ",") != "a.iana-servers.net,b.iana-servers.net" || len(info.Status) != 2 || info.Status[1] != "client delete prohibited" {
		t.Fatalf("parsed: %+v", info)
	}
	if _, err := parseRDAP([]byte("<html>"), "example.com"); err == nil {
		t.Fatal("parsed HTML")
	}
}

// A fake registry: the lookup fills a new domain in, and a later expiry
// shows up as a renewal.
func TestDomainLookup(t *testing.T) {
	expiry := "2027-08-13T04:00:00Z"
	var registry *httptest.Server
	registry = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/dns.json":
			fmt.Fprintf(w, `{"services": [[["com", "net"], ["%s/rdap/"]]]}`, registry.URL)
		case r.URL.Path == "/rdap/domain/example.com":
			fmt.Fprintf(w, rdapFixture, expiry)
		default:
			http.NotFound(w, r)
		}
	}))
	defer registry.Close()
	old := rdap
	rdap = &rdapLookup{client: registry.Client(), bootstrapURL: registry.URL + "/dns.json"}
	t.Cleanup(func() { rdap = old })

	srv, db := newTestServerDB(t)
	me := newClient(t, srv)
	signUp(t, me, "Abdullah")

	var info domainInfo
	me.do("POST", "/api/work/lookup", map[string]any{"domain": "www.example.com"}, 200, &info)
	if info.ExpiresOn != "2027-08-13" {
		t.Fatalf("lookup: %+v", info)
	}
	me.do("POST", "/api/work/lookup", map[string]any{"domain": "nobody.com"}, 422, nil)
	me.do("POST", "/api/work/lookup", map[string]any{"domain": "example.zz"}, 422, nil)

	var it workItem
	me.do("POST", "/api/work/items", map[string]any{"kind": "domain", "name": "example.com", "lookup": true}, 201, &it)
	if it.ExpiresOn == nil || *it.ExpiresOn != "2027-08-13" || it.Provider != "Example Registrar, Inc." || it.CheckedAt == nil || len(it.Nameservers) != 2 {
		t.Fatalf("looked up: %+v", it)
	}

	// Renewed at the registrar: the daily check sees the new date.
	expiry = "2028-08-13T04:00:00Z"
	db.Exec(`UPDATE work_items SET checked_at = '2000-01-01T00:00:00Z'`)
	if out, err := workChecks(context.Background(), db); err != nil || !strings.Contains(out, "checked 1 of 1") {
		t.Fatalf("job: %q, %v", out, err)
	}
	var w workResp
	me.do("GET", "/api/work", nil, 200, &w)
	if *w.Items[0].ExpiresOn != "2028-08-13" || len(w.Renewals) != 1 || w.Renewals[0].Source != "lookup" || w.Items[0].CheckNote != "" {
		t.Fatalf("renewal not seen: %+v, %+v", w.Items[0], w.Renewals)
	}
	// Run again: nothing is due for a check, nothing changes.
	if out, _ := workChecks(context.Background(), db); !strings.Contains(out, "of 0") {
		t.Fatalf("checked again: %q", out)
	}
}

func TestWorkReminders(t *testing.T) {
	srv, db := newTestServerDB(t)
	me := newClient(t, srv)
	signUp(t, me, "Abdullah")
	var uid int64
	db.QueryRow(`SELECT id FROM users`).Scan(&uid)
	today := todayStr()

	var cl workClient
	me.do("POST", "/api/work/clients", map[string]any{"name": "Ahmed", "color": "#7C5CFF"}, 201, &cl)
	me.do("POST", "/api/work/items", map[string]any{"kind": "domain", "name": "ahmed.in", "clientId": cl.ID, "expiresOn": addDays(today, 6)}, 201, nil)
	me.do("POST", "/api/work/items", map[string]any{"kind": "ssl", "name": "Wildcard", "expiresOn": addDays(today, 90)}, 201, nil)
	me.do("POST", "/api/work/plans", map[string]any{"clientId": cl.ID, "amount": 500000, "nextOn": addDays(today, -15)}, 201, nil)

	a := &api{db: db}
	day, _ := time.Parse(dateLayout, today)
	list, err := a.workReminders(context.Background(), uid, day)
	if err != nil {
		t.Fatal(err)
	}
	got := sortReminders(list)
	if len(got) != 2 || !strings.Contains(got[0].title, "hasn't paid ₹5,000") || !strings.Contains(got[1].title, "ahmed.in expires in 6 days") {
		var titles []string
		for _, r := range got {
			titles = append(titles, r.title)
		}
		t.Fatalf("reminders: %q", titles)
	}
}
