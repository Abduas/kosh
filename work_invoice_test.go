package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestInvoice(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	cash := signUp(t, me, "Abdullah")
	today := todayStr()
	prefix := invoicePrefix(today)

	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"businessName": "Abdullah Web Studio",
		"businessAddress": "2nd Floor, MG Road\nKochi, Kerala 682016\n+91 98470 12345", "upiId": "abdullah@okaxis"}}, 200, nil)
	var ahmed workClient
	me.do("POST", "/api/work/clients", map[string]any{"name": "Ahmed", "company": "Ahmed Traders", "phone": "+91 98765 43210",
		"address": "Broadway, Ernakulam", "color": "#7C5CFF"}, 201, &ahmed)
	if ahmed.Address != "Broadway, Ernakulam" {
		t.Fatalf("address not kept: %+v", ahmed)
	}
	var domain workItem
	me.do("POST", "/api/work/items", map[string]any{"kind": "domain", "name": "ahmedtraders.in", "clientId": ahmed.ID,
		"expiresOn": addDays(today, 20), "billing": "bill", "charge": 150000, "collectDays": 10}, 201, &domain)
	var w workResp
	me.do("GET", "/api/work", nil, 200, &w)
	if len(w.Bills) != 1 || w.Bills[0].InvoiceNo != nil {
		t.Fatalf("bills: %+v", w.Bills)
	}
	renewal := w.Bills[0]

	// The first invoice is numbered; asking again keeps the number.
	var b1 workBill
	me.do("POST", "/api/work/bills/"+itoa(renewal.ID)+"/invoice", nil, 200, &b1)
	if b1.InvoiceNo == nil || *b1.InvoiceNo != prefix+"001" || b1.InvoicedOn == nil || *b1.InvoicedOn != today {
		t.Fatalf("first invoice: %+v", b1)
	}
	me.do("POST", "/api/work/bills/"+itoa(renewal.ID)+"/invoice", nil, 200, &b1)
	if *b1.InvoiceNo != prefix+"001" {
		t.Fatalf("number changed: %s", *b1.InvoiceNo)
	}

	// The next bill gets the next number; a waived one gets none.
	var fix, waived workBill
	me.do("POST", "/api/work/bills", map[string]any{"clientId": ahmed.ID, "title": "Contact form fix", "amount": 250050, "dueOn": addDays(today, 7)}, 201, &fix)
	me.do("POST", "/api/work/bills", map[string]any{"clientId": ahmed.ID, "title": "Favour", "amount": 100, "status": "waived"}, 201, &waived)
	me.do("POST", "/api/work/bills/"+itoa(waived.ID)+"/invoice", nil, 400, nil)

	pdf := me.get(t, "/api/work/bills/"+itoa(fix.ID)+"/invoice.pdf")
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatalf("not a PDF: %.40q", pdf)
	}
	me.do("GET", "/api/work", nil, 200, &w)
	for _, b := range w.Bills {
		if b.ID == fix.ID && (b.InvoiceNo == nil || *b.InvoiceNo != prefix+"002") {
			t.Fatalf("PDF didn't number it: %+v", b)
		}
	}
	if out := os.Getenv("INVOICE_OUT"); out != "" {
		os.WriteFile(out+"/open.pdf", pdf, 0o644)
		me.do("POST", "/api/work/bills/"+itoa(renewal.ID)+"/pay", map[string]any{"accountId": cash}, 200, nil)
		os.WriteFile(out+"/paid.pdf", me.get(t, "/api/work/bills/"+itoa(renewal.ID)+"/invoice.pdf"), 0o644)
	}

	// Someone else can't make or see it.
	other := newClient(t, srv)
	signUp(t, other, "Stranger")
	other.do("GET", "/api/work/bills/"+itoa(fix.ID)+"/invoice.pdf", nil, 404, nil)
	other.do("POST", "/api/work/bills/"+itoa(fix.ID)+"/invoice", nil, 404, nil)
	var theirs workClient
	other.do("POST", "/api/work/clients", map[string]any{"name": "Zed", "color": "#7C5CFF"}, 201, &theirs)
	var theirBill workBill
	other.do("POST", "/api/work/bills", map[string]any{"clientId": theirs.ID, "title": "Site", "amount": 100000}, 201, &theirBill)
	other.do("POST", "/api/work/bills/"+itoa(theirBill.ID)+"/invoice", nil, 200, &theirBill)
	if *theirBill.InvoiceNo != prefix+"001" {
		t.Fatalf("numbers aren't per person: %s", *theirBill.InvoiceNo)
	}
}

func (c *client) get(t *testing.T, path string) []byte {
	t.Helper()
	resp, err := c.hc.Get(c.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, data)
	}
	return data
}

func TestInvoiceWords(t *testing.T) {
	for paise, want := range map[int64]string{
		0:                "Rupees Zero Only",
		826000:           "Rupees Eight Thousand Two Hundred Sixty Only",
		250050:           "Rupees Two Thousand Five Hundred and Fifty Paise Only",
		12500000:         "Rupees One Lakh Twenty Five Thousand Only",
		1_23_45_678_99:   "Rupees One Crore Twenty Three Lakh Forty Five Thousand Six Hundred Seventy Eight and Ninety Nine Paise Only",
		1_00_000_00_0001: "Rupees One Hundred Crore and One Paise Only",
	} {
		if got := rupeesInWords(paise); got != want {
			t.Errorf("%d: %q, want %q", paise, got, want)
		}
	}
	for date, want := range map[string]string{"2026-12-18": "INV/26-27/", "2027-03-31": "INV/26-27/", "2027-04-01": "INV/27-28/", "2099-12-31": "INV/99-00/"} {
		if got := invoicePrefix(date); got != want {
			t.Errorf("%s: %s, want %s", date, got, want)
		}
	}
	if got := upiLink("me@ok axis", "A & B", 826050, "INV/26-27/001"); !strings.Contains(got, "am=8260.50") || strings.Contains(got, "+") || !strings.Contains(got, "pn=A%20%26%20B") || !strings.HasPrefix(got, "upi://pay?pa=me@ok%20axis&") {
		t.Errorf("upi link: %s", got)
	}
}
