package main

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"rsc.io/qr"
)

// Invoices: a plain A4 PDF made from a bill, to print or send the client.
//
// A bill gets its invoice number the first time an invoice is made from it,
// numbered per Indian financial year (April to March): INV/26-27/001. The
// number and date then stay, so the same invoice can be printed again; its
// amounts follow the bill if it's edited. Until it's paid the invoice
// carries a UPI QR code for the exact amount.

//go:embed fonts/NotoSans-Regular.ttf
var invoiceFontRegular []byte

//go:embed fonts/NotoSans-Bold.ttf
var invoiceFontBold []byte

// invoicePrefix is "INV/26-27/" for the financial year date falls in.
func invoicePrefix(date string) string {
	t, err := time.Parse(dateLayout, date)
	if err != nil {
		t = reminderToday()
	}
	start := t.Year()
	if t.Month() < time.April {
		start--
	}
	return fmt.Sprintf("INV/%02d-%02d/", start%100, (start+1)%100)
}

// issueInvoice gives bill id its invoice number and date, unless it has
// them. One statement, so two phones asking at once can't get one number.
func (a *api) issueInvoice(ctx context.Context, uid, id int64) (workBill, error) {
	list, err := a.loadWorkBills(ctx, uid, id)
	if err != nil {
		return workBill{}, err
	}
	if len(list) == 0 {
		return workBill{}, sql.ErrNoRows
	}
	b := list[0]
	if b.InvoiceNo != nil {
		return b, nil
	}
	if b.Status == "waived" {
		return b, errValidation("This bill is waived: open it again to make an invoice")
	}
	today := todayStr()
	prefix := invoicePrefix(today)
	if _, err := a.db.ExecContext(ctx, `UPDATE work_bills SET
		invoice_no = ? || printf('%03d', 1 + COALESCE((SELECT MAX(CAST(substr(x.invoice_no, ?) AS INTEGER)) FROM work_bills x
			WHERE x.user_id = ? AND x.invoice_no LIKE ? || '%'), 0)),
		invoiced_on = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ? AND user_id = ? AND invoice_no IS NULL`,
		prefix, len(prefix)+1, uid, prefix, today, id, uid); err != nil {
		return b, err
	}
	list, err = a.loadWorkBills(ctx, uid, id)
	if err != nil {
		return b, err
	}
	if len(list) == 0 {
		return b, sql.ErrNoRows
	}
	return list[0], nil
}

// issueWorkInvoice numbers a bill's invoice without making the PDF: for
// agents, and for an invoice number to quote before sending.
func (a *api) issueWorkInvoice(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	b, err := a.issueInvoice(r.Context(), uid, id)
	if err != nil {
		respondErr(w, err)
		return
	}
	respondOne(w, []workBill{b}, nil, http.StatusOK)
}

// invoiceData is everything printed on one invoice.
type invoiceData struct {
	Bill     workBill
	Client   workClient
	Project  string
	Period   string // "12 Jan 2027 – 12 Jan 2028", for AMCs and renewals
	From     string // your business name
	FromAddr string
	GSTIN    string
	GSTRate  int64 // basis points
	UPI      string
}

func (a *api) loadInvoice(ctx context.Context, uid int64, b workBill) (invoiceData, error) {
	d := invoiceData{Bill: b}
	clients, err := a.loadWorkClients(ctx, uid, b.ClientID)
	if err != nil {
		return d, err
	}
	if len(clients) == 0 {
		return d, sql.ErrNoRows
	}
	d.Client = clients[0]
	if b.ProjectID != nil {
		if err := a.db.QueryRowContext(ctx, `SELECT name FROM work_projects WHERE id = ? AND user_id = ?`, *b.ProjectID, uid).Scan(&d.Project); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return d, err
		}
	}
	// The cycle a bill is for: a renewal runs from the expiry it renews, an
	// AMC from the cycle's start, each for its number of months.
	if b.SourceID != nil && b.Period != "" {
		var months int64
		var err error
		switch b.Source {
		case "item":
			err = a.db.QueryRowContext(ctx, `SELECT every_months FROM work_items WHERE id = ? AND user_id = ?`, *b.SourceID, uid).Scan(&months)
			if err == nil {
				d.Period = longDate(b.Period) + " – " + longDate(addMonthsClamped(b.Period, months))
			}
		case "plan":
			err = a.db.QueryRowContext(ctx, `SELECT every_months FROM work_plans WHERE id = ? AND user_id = ?`, *b.SourceID, uid).Scan(&months)
			if err == nil {
				d.Period = longDate(b.Period) + " – " + longDate(addDays(addMonthsClamped(b.Period, months), -1))
			}
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return d, err
		}
	}
	var name, raw string
	if err := a.db.QueryRowContext(ctx, `SELECT name, prefs FROM users WHERE id = ?`, uid).Scan(&name, &raw); err != nil {
		return d, err
	}
	var p struct {
		BusinessName    string `json:"businessName"`
		BusinessAddress string `json:"businessAddress"`
		UPIID           string `json:"upiId"`
		GSTOn           bool   `json:"gstOn"`
		GSTIN           string `json:"gstin"`
	}
	json.Unmarshal([]byte(raw), &p)
	d.From = strings.TrimSpace(p.BusinessName)
	if d.From == "" {
		d.From = name
	}
	d.FromAddr = strings.TrimSpace(p.BusinessAddress)
	d.UPI = strings.TrimSpace(p.UPIID)
	if p.GSTOn && p.GSTIN != "" {
		d.GSTIN = p.GSTIN
	}
	if d.GSTRate, err = gstRate(ctx, a.db, uid); err != nil {
		return d, err
	}
	return d, nil
}

// workInvoicePDF makes the bill's invoice, numbering it the first time.
func (a *api) workInvoicePDF(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	ctx := r.Context()
	b, err := a.issueInvoice(ctx, uid, id)
	if err != nil {
		respondErr(w, err)
		return
	}
	d, err := a.loadInvoice(ctx, uid, b)
	if err != nil {
		respondErr(w, err)
		return
	}
	var buf bytes.Buffer
	if err := renderInvoice(&buf, d); err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("X-Invoice-No", *b.InvoiceNo)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, invoiceFileName(*b.InvoiceNo)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(buf.Bytes())
}

// invoiceFileName is "Invoice INV-26-27-001.pdf".
func invoiceFileName(no string) string {
	return "Invoice " + strings.ReplaceAll(no, "/", "-") + ".pdf"
}

// longDate is "12 Jan 2027".
func longDate(date string) string {
	t, err := time.Parse(dateLayout, date)
	if err != nil {
		return date
	}
	return t.Format("2 Jan 2006")
}

// ---- Drawing ----

const (
	pageW   = 210.0
	pageH   = 297.0
	margin  = 18.0
	inner   = pageW - 2*margin
	lineGap = 0.4
)

type rgb struct{ r, g, b int }

var (
	inkDark  = rgb{17, 17, 17}
	inkGray  = rgb{102, 102, 102}
	inkLight = rgb{150, 150, 150}
	inkPaid  = rgb{22, 135, 75}
	rule     = rgb{221, 221, 221}
	band     = rgb{244, 244, 245}
)

type invoicePDF struct{ *fpdf.Fpdf }

func (p invoicePDF) font(bold bool, size float64, c rgb) {
	style := ""
	if bold {
		style = "B"
	}
	p.SetFont("Noto", style, size)
	p.SetTextColor(c.r, c.g, c.b)
}

// lineH is a comfortable line height in mm for the current font size.
func (p invoicePDF) lineH() float64 {
	pt, _ := p.GetFontSize()
	return pt*0.3528*1.35 + lineGap
}

// lines writes text wrapped to w at x from y, and returns the y below it.
func (p invoicePDF) lines(x, y, w float64, text, align string) float64 {
	h := p.lineH()
	for _, para := range strings.Split(text, "\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		for _, l := range p.SplitText(para, w) {
			p.SetXY(x, y)
			p.CellFormat(w, h, l, "", 0, align, false, 0, "")
			y += h
		}
	}
	return y
}

func (p invoicePDF) hr(y float64) {
	p.SetDrawColor(rule.r, rule.g, rule.b)
	p.SetLineWidth(0.25)
	p.Line(margin, y, pageW-margin, y)
}

// label is a small grey heading in capitals.
func (p invoicePDF) label(x, y, w float64, text, align string) float64 {
	p.font(true, 7.5, inkLight)
	p.SetXY(x, y)
	p.CellFormat(w, 4, strings.ToUpper(text), "", 0, align, false, 0, "")
	return y + 5
}

func renderInvoice(out *bytes.Buffer, d invoiceData) error {
	b := d.Bill
	f := fpdf.New("P", "mm", "A4", "")
	f.AddUTF8FontFromBytes("Noto", "", invoiceFontRegular)
	f.AddUTF8FontFromBytes("Noto", "B", invoiceFontBold)
	f.SetMargins(margin, margin, margin)
	f.SetAutoPageBreak(false, margin)
	f.SetCellMargin(0)
	no := *b.InvoiceNo
	f.SetTitle("Invoice "+no, true)
	f.SetAuthor(d.From, true)
	f.SetCreator("Kosh", true)
	if t, err := time.Parse(dateLayout, *b.InvoicedOn); err == nil {
		f.SetCreationDate(t)
	}
	f.AddPage()
	p := invoicePDF{f}
	total := b.Amount + b.Tax
	paid := b.Status == "paid"

	// ---- Who it's from, and the invoice's number and dates ----
	right := 70.0
	leftW := inner - right - 8
	p.font(true, 16, inkDark)
	ly := p.lines(margin, margin, leftW, d.From, "L")
	ly += 1
	p.font(false, 9, inkGray)
	if d.FromAddr != "" {
		ly = p.lines(margin, ly, leftW, d.FromAddr, "L")
	}
	if d.GSTIN != "" {
		ly = p.lines(margin, ly, leftW, "GSTIN "+d.GSTIN, "L")
	}

	rx := pageW - margin - right
	p.font(true, 20, inkDark)
	p.SetXY(rx, margin-1)
	p.CellFormat(right, 9, "INVOICE", "", 0, "R", false, 0, "")
	ry := margin + 11
	due := longDate(b.DueOn)
	if b.DueOn <= *b.InvoicedOn {
		due = "On receipt"
	}
	for _, kv := range [][2]string{{"Invoice no.", no}, {"Date", longDate(*b.InvoicedOn)}, {"Due date", due}} {
		p.font(false, 9, inkGray)
		p.SetXY(rx, ry)
		p.CellFormat(28, 5, kv[0], "", 0, "L", false, 0, "")
		p.font(true, 9, inkDark)
		p.SetXY(rx+28, ry)
		p.CellFormat(right-28, 5, kv[1], "", 0, "R", false, 0, "")
		ry += 5.4
	}

	y := max(ly, ry) + 7
	p.hr(y)
	y += 7

	// ---- Who it's to, and what's due ----
	top := y
	y = p.label(margin, y, leftW, "Bill to", "L")
	p.font(true, 11, inkDark)
	y = p.lines(margin, y, leftW, d.Client.Name, "L")
	p.font(false, 9, inkGray)
	if d.Client.Company != "" && d.Client.Company != d.Client.Name {
		y = p.lines(margin, y, leftW, d.Client.Company, "L")
	}
	if d.Client.Address != "" {
		y = p.lines(margin, y, leftW, d.Client.Address, "L")
	}
	if d.Client.Phone != "" {
		y = p.lines(margin, y, leftW, d.Client.Phone, "L")
	}
	if d.Client.Email != "" {
		y = p.lines(margin, y, leftW, d.Client.Email, "L")
	}

	if paid {
		ry = p.label(rx, top, right, "Amount paid", "R")
		p.font(true, 18, inkPaid)
	} else {
		ry = p.label(rx, top, right, "Amount due", "R")
		p.font(true, 18, inkDark)
	}
	p.SetXY(rx, ry)
	p.CellFormat(right, 8, moneyText(total), "", 0, "R", false, 0, "")
	ry += 9
	p.font(false, 9, inkGray)
	p.SetXY(rx, ry)
	switch {
	case paid && b.PaidOn != nil:
		p.CellFormat(right, 5, "in full on "+longDate(*b.PaidOn), "", 0, "R", false, 0, "")
	case due == "On receipt":
		p.CellFormat(right, 5, "on receipt", "", 0, "R", false, 0, "")
	case !paid:
		p.CellFormat(right, 5, "by "+due, "", 0, "R", false, 0, "")
	}
	ry += 5

	y = max(y, ry) + 9

	// ---- What it's for ----
	numW, amtW := 10.0, 38.0
	descW := inner - numW - amtW
	p.SetFillColor(band.r, band.g, band.b)
	p.Rect(margin, y, inner, 8, "F")
	p.font(true, 8, inkGray)
	p.SetXY(margin+2, y)
	p.CellFormat(numW-2, 8, "#", "", 0, "L", false, 0, "")
	p.CellFormat(descW, 8, "DESCRIPTION", "", 0, "L", false, 0, "")
	p.CellFormat(amtW-2, 8, "AMOUNT", "", 0, "R", false, 0, "")
	y += 11

	p.font(false, 10, inkDark)
	p.SetXY(margin+2, y)
	p.CellFormat(numW-2, p.lineH(), "1", "", 0, "L", false, 0, "")
	p.SetXY(margin+numW+descW, y)
	p.CellFormat(amtW-2, p.lineH(), moneyText(b.Amount), "", 0, "R", false, 0, "")
	y = p.lines(margin+numW, y, descW-4, b.Title, "L")
	p.font(false, 8.5, inkGray)
	if d.Period != "" {
		y = p.lines(margin+numW, y+0.5, descW-4, "Period: "+d.Period, "L")
	}
	if d.Project != "" && !strings.Contains(b.Title, d.Project) {
		y = p.lines(margin+numW, y+0.5, descW-4, "Project: "+d.Project, "L")
	}
	y += 4
	p.hr(y)
	y += 5

	// ---- Totals, and the total in words ----
	tx, tw := pageW-margin-80, 80.0
	row := func(label, value string, bold bool, c rgb) {
		p.font(bold, 9.5, inkGray)
		if bold {
			p.font(true, 11, inkDark)
		}
		p.SetXY(tx, y)
		p.CellFormat(tw/2, 6, label, "", 0, "L", false, 0, "")
		p.font(bold, 9.5, c)
		if bold {
			p.font(true, 11, c)
		}
		p.SetXY(tx+tw/2, y)
		p.CellFormat(tw/2-2, 6, value, "", 0, "R", false, 0, "")
		y += 6.5
	}
	wordsY := y
	if b.Tax > 0 {
		row("Subtotal", moneyText(b.Amount), false, inkDark)
		row(gstLabel(b, d.GSTRate), moneyText(b.Tax), false, inkDark)
		p.SetDrawColor(rule.r, rule.g, rule.b)
		p.Line(tx, y, pageW-margin, y)
		y += 1.5
	}
	row("Total", moneyText(total), true, inkDark)
	if paid {
		row("Paid", "−"+moneyText(total), false, inkPaid)
		row("Balance due", moneyText(0), true, inkDark)
	}

	p.label(margin, wordsY, tx-margin-10, "Amount in words", "L")
	p.font(false, 9, inkDark)
	wy := p.lines(margin, wordsY+5, tx-margin-10, rupeesInWords(total), "L")
	y = max(y, wy) + 8

	// ---- How to pay ----
	if !paid && d.UPI != "" && y < pageH-margin-60 {
		p.hr(y)
		y += 7
		size := 30.0
		upi := upiLink(d.UPI, d.From, total, no)
		if code, err := qr.Encode(upi, qr.M); err == nil {
			drawQR(p, code, margin, y, size)
		}
		x := margin + size + 6
		p.label(x, y+1, 100, "Pay by UPI", "L")
		p.font(true, 11, inkDark)
		p.SetXY(x, y+6)
		p.CellFormat(110, 6, d.UPI, "", 0, "L", false, 0, "")
		p.font(false, 9, inkGray)
		p.lines(x, y+13, 110, "Scan the code with any UPI app: GPay, PhonePe, Paytm or your bank's. "+
			"It fills in "+moneyText(total)+" and the invoice number.", "L")
		y += size + 6
	}

	// ---- Footer ----
	p.font(false, 8, inkLight)
	fy := pageH - margin - 8
	p.SetXY(margin, fy)
	p.CellFormat(inner, 4, "Thank you for your business.", "", 0, "C", false, 0, "")
	p.SetXY(margin, fy+4)
	p.CellFormat(inner, 4, "This is a computer-generated invoice and needs no signature.", "", 0, "C", false, 0, "")

	return f.Output(out)
}

// gstLabel is "GST @ 18%" when the bill's GST is your rate, else "GST".
func gstLabel(b workBill, rate int64) string {
	if rate > 0 && taxOn(b.Amount, rate) == b.Tax {
		pct := fmt.Sprintf("%.2f", float64(rate)/100)
		pct = strings.TrimSuffix(strings.TrimRight(pct, "0"), ".")
		return "GST @ " + pct + "%"
	}
	return "GST"
}

// upiLink is a UPI payment link for the exact amount, as UPI apps read
// from a QR code: pa first and its @ left as it is, as banks print them.
func upiLink(vpa, name string, paise int64, note string) string {
	esc := func(s string) string {
		return strings.NewReplacer("+", "%20", "%40", "@", "%2F", "/").Replace(url.QueryEscape(s))
	}
	return fmt.Sprintf("upi://pay?pa=%s&pn=%s&am=%d.%02d&cu=INR&tn=%s", esc(vpa), esc(name), paise/100, paise%100, esc(note))
}

func drawQR(p invoicePDF, code *qr.Code, x, y, size float64) {
	m := size / float64(code.Size)
	p.SetFillColor(0, 0, 0)
	for j := range code.Size {
		// Runs of black in a row as one rectangle: a smaller file, no seams.
		for i := 0; i < code.Size; {
			if !code.Black(i, j) {
				i++
				continue
			}
			start := i
			for i < code.Size && code.Black(i, j) {
				i++
			}
			p.Rect(x+float64(start)*m, y+float64(j)*m, float64(i-start)*m, m+0.01, "F")
		}
	}
}

// ---- Amount in words, the Indian way ----

var (
	wordsOnes = []string{"", "One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine", "Ten",
		"Eleven", "Twelve", "Thirteen", "Fourteen", "Fifteen", "Sixteen", "Seventeen", "Eighteen", "Nineteen"}
	wordsTens = []string{"", "", "Twenty", "Thirty", "Forty", "Fifty", "Sixty", "Seventy", "Eighty", "Ninety"}
)

// below100 is 0 < n < 100 in words.
func below100(n int64) string {
	if n < 20 {
		return wordsOnes[n]
	}
	if n%10 == 0 {
		return wordsTens[n/10]
	}
	return wordsTens[n/10] + " " + wordsOnes[n%10]
}

// numberWords is n in words with crore, lakh and thousand: 1,25,000 is
// "One Lakh Twenty Five Thousand".
func numberWords(n int64) string {
	if n == 0 {
		return "Zero"
	}
	var parts []string
	if n >= 1_00_00_000 {
		parts = append(parts, numberWords(n/1_00_00_000)+" Crore")
		n %= 1_00_00_000
	}
	for _, u := range []struct {
		v    int64
		name string
	}{{1_00_000, "Lakh"}, {1_000, "Thousand"}, {100, "Hundred"}} {
		if n >= u.v {
			parts = append(parts, below100(n/u.v)+" "+u.name)
			n %= u.v
		}
	}
	if n > 0 {
		parts = append(parts, below100(n))
	}
	return strings.Join(parts, " ")
}

// rupeesInWords is "Rupees Eight Thousand Two Hundred Sixty and Fifty Paise Only".
func rupeesInWords(paise int64) string {
	s := "Rupees " + numberWords(paise/100)
	if p := paise % 100; p > 0 {
		s += " and " + below100(p) + " Paise"
	}
	return s + " Only"
}
