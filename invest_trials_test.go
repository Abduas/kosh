package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// makeXLSX builds a workbook with one sheet, the way Excel writes it:
// strings in the shared table, numbers inline.
func makeXLSX(t *testing.T, sheet string, rows [][]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	put := func(name, body string) {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	put("[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`)
	put("xl/workbook.xml", `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`+
		`<sheet name="Profit &amp; Loss" sheetId="1" r:id="rId1"/><sheet name="`+sheet+`" sheetId="2" r:id="rId2"/></sheets></workbook>`)
	put("xl/_rels/workbook.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`+
		`<Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="/xl/worksheets/sheet2.xml"/></Relationships>`)
	put("xl/worksheets/sheet1.xml", `<worksheet><sheetData/></worksheet>`)
	var shared []string
	index := map[string]int{}
	var sb strings.Builder
	sb.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for i, r := range rows {
		fmt.Fprintf(&sb, `<row r="%d">`, i+1)
		for j, v := range r {
			if v == "" {
				continue
			}
			ref := string(rune('A'+j)) + strconv.Itoa(i+1)
			if _, err := strconv.ParseFloat(v, 64); err == nil {
				fmt.Fprintf(&sb, `<c r="%s"><v>%s</v></c>`, ref, v)
				continue
			}
			n, ok := index[v]
			if !ok {
				n = len(shared)
				index[v] = n
				shared = append(shared, v)
			}
			fmt.Fprintf(&sb, `<c r="%s" t="s"><v>%d</v></c>`, ref, n)
		}
		sb.WriteString(`</row>`)
	}
	sb.WriteString(`</sheetData></worksheet>`)
	put("xl/worksheets/sheet2.xml", sb.String())
	var ss strings.Builder
	ss.WriteString(`<sst>`)
	for _, s := range shared {
		ss.WriteString(`<si><t>` + strings.ReplaceAll(s, "&", "&amp;") + `</t></si>`)
	}
	ss.WriteString(`</sst>`)
	put("xl/sharedStrings.xml", ss.String())
	zw.Close()
	return buf.Bytes()
}

// A Data Sheet as Screener lays it out (two years, crore). 46112 is
// 31 March 2026 as an Excel day; 45747 is 31 March 2025.
var tcsSheet = [][]string{
	{"COMPANY NAME", "TATA CONSULTANCY SERVICES LTD"},
	{"META"},
	{"Number of shares", "361.81"},
	{"PROFIT & LOSS"},
	{"Report Date", "45747", "46112"},
	{"Sales", "255324", "259000"},
	{"Other Income", "3962", "4000"},
	{"Interest", "780", "800"},
	{"QUARTERS"},
	{"Report Date", "46000"},
	{"Sales", "65000"},
	{"BALANCE SHEET"},
	{"Report Date", "45747", "46112"},
	{"Equity Share Capital", "362", "362"},
	{"Borrowings", "8021", "9000"},
	{"Total", "146449", "155000"},
	{"Net Block", "20000", "21000"},
	{"Total", "146449", "155000"},
	{"Receivables", "48000", "52000"},
	{"Inventory", "25", "30"},
	{"Cash & Bank", "8500", "9000"},
	{"No. of Equity Shares", "3618087518", "3618087518"},
	{"CASH FLOW:"},
	{"Report Date", "46112"},
	{"Cash from Operating Activity", "40000"},
}

func TestParseScreenerExport(t *testing.T) {
	e, err := parseScreenerExport(makeXLSX(t, "Data Sheet", tcsSheet))
	if err != nil || e == nil {
		t.Fatalf("%v %v", e, err)
	}
	y := e.year("2026-03-31")
	if e.Company != "TATA CONSULTANCY SERVICES LTD" || len(e.Years) != 2 || y == nil {
		t.Fatalf("%+v", e)
	}
	want := map[string]float64{"total_assets": 155000, "interest_bearing_debt": 9000, "receivables": 52000, "inventories": 30, "cash_and_bank": 9000,
		"shares_outstanding": 3618087518, "total_income": 263000}
	for k, v := range want {
		if y.Values[k] != v {
			t.Fatalf("%s = %v, want %v (%v)", k, y.Values[k], v, y.Values)
		}
	}
	// A workbook without a Data Sheet isn't Screener's.
	if e, err := parseScreenerExport(makeXLSX(t, "Sheet1", tcsSheet)); e != nil || err != nil {
		t.Fatalf("not an export: %v %v", e, err)
	}
	if _, err := parseScreenerExport([]byte("%PDF-1.4")); err == nil {
		t.Fatal("a PDF isn't a workbook")
	}
}

func TestScreenerCheckTrialsAndZakatChoice(t *testing.T) {
	srv, db := newTestServerDB(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"finance", "invest"}}}, 200, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"isin": "INE467B01029", "symbol": "TCS", "qty": 10, "amount": 30_000_00, "tradedOn": "2025-03-01"}, 201, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"isin": "INE009A01021", "symbol": "INFY", "qty": 4, "amount": 6_000_00, "tradedOn": "2025-03-01"}, 201, nil)

	var made struct{ Key string }
	agent := func(name string) string {
		me.do("POST", "/api/agents", map[string]any{"name": name, "scope": "write", "sections": []string{"invest"}}, 201, &made)
		return srv.URL + "/agent/" + made.Key
	}
	instinct, claude, grok := agent("Instinct"), agent("Claude"), agent("Grok")
	call := func(base, tool string, args map[string]any, want int) map[string]any {
		t.Helper()
		code, out, _ := postJSON(t, &http.Client{}, base+"/"+tool, args, nil)
		if code != want {
			t.Fatalf("%s %v: %d %v", tool, args, code, out)
		}
		return out
	}
	ask := func(symbol string) {
		me.do("POST", "/api/invest/research", map[string]any{"symbol": symbol, "kinds": []string{"fundamentals"}}, 201, nil)
	}
	report := "https://www.tcs.com/annual-report-2026.pdf"
	scr := "https://www.screener.in/company/TCS/consolidated/"
	fig := func(v float64, src string) map[string]any {
		return map[string]any{"value": v, "source": src, "location": "Data Sheet"}
	}
	tcsFigures := func(src string, receivables float64) map[string]any {
		return map[string]any{"period_end": "2026-03-31", "basis": "consolidated", "unit": "crore", "figures": map[string]any{
			"total_assets": fig(155000, src), "interest_bearing_debt": fig(0, report), "interest_income": fig(2900, report), "total_income": fig(263000, src),
			"receivables": fig(receivables, src), "cash_and_bank": fig(9000, src), "inventories": fig(30, src), "interest_bearing_investments": fig(31000, report),
			"shares_outstanding": fig(3618087518, src)}}
	}

	// ---- Screener's export, read by Kosh (no bucket: only the figures kept) ----
	ask("TCS")
	task := call(instinct, "claim_task", nil, 200)["task"].(map[string]any)
	if task["kind"] != kindFundamentals {
		t.Fatalf("claimed %v", task)
	}
	tid := task["id"]
	link := call(instinct, "get_upload_link", map[string]any{"task_id": tid, "about": "TCS Screener export"}, 200)
	if link["storage"] == nil {
		t.Fatalf("without storage the link should say so: %v", link)
	}
	put := func(url string, body []byte, ctype string) (int, string) {
		req, _ := http.NewRequest("PUT", url+"?name=TCS.xlsx", bytes.NewReader(body))
		req.Header.Set("Content-Type", ctype)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(res.Body)
		return res.StatusCode, b.String()
	}
	if code, body := put(link["url"].(string), []byte("%PDF-1.4"), "application/pdf"); code != 503 {
		t.Fatalf("a PDF without storage: %d %s", code, body)
	}
	xlsxType := "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	code, body := put(link["url"].(string), makeXLSX(t, "Data Sheet", tcsSheet), xlsxType)
	if code != 201 || !strings.Contains(body, "Kosh read 2 years from Screener's export of TATA CONSULTANCY SERVICES LTD") {
		t.Fatalf("upload: %d %s", code, body)
	}
	upload := link["uploadId"]
	// Typed from Screener, but receivables mistyped: sent back.
	out := call(instinct, "submit_task", map[string]any{"task_id": tid, "output": tcsFigures(scr, 25000), "files": []any{upload}}, 400)
	if msg := fmt.Sprint(out["error"]); !strings.Contains(msg, "receivables: ₹25000.00 crore sent, ₹52000.00 crore in the export") || strings.Contains(msg, "interest_bearing_debt") {
		t.Fatalf("mismatch: %v", out)
	}
	out = call(instinct, "submit_task", map[string]any{"task_id": tid, "output": tcsFigures(scr, 52000), "files": []any{upload}}, 200)
	if !strings.Contains(fmt.Sprint(out["message"]), "differs from Screener's export: interest_bearing_debt: ₹0.00 crore sent, ₹9000.00 crore in the export") {
		t.Fatalf("accepted with a note on debt: %v", out)
	}
	var st stockView
	me.do("GET", "/api/invest/assets/1", nil, 200, &st)
	if st.Shariah == nil || st.Shariah.Figures == nil || !strings.HasPrefix(st.Shariah.Figures.FileCheck, "differs from Screener's export") {
		t.Fatalf("file check on the figures: %+v", st.Shariah)
	}
	var file struct{ Error string }
	me.do("GET", fmt.Sprintf("/api/invest/uploads/%v/file", upload), nil, 404, &file)
	if !strings.Contains(file.Error, "only the figures") {
		t.Fatal(file.Error)
	}

	// ---- The golden set ----
	goldenID := st.Shariah.Figures.ID
	me.do("POST", fmt.Sprintf("/api/invest/fundamentals/%d/golden", goldenID), map[string]any{"golden": true}, 200, &st)
	if !st.Shariah.Figures.Golden || st.Shariah.Figures.Checked != checkAgreed {
		t.Fatalf("golden: %+v", st.Shariah.Figures)
	}
	ask("INFY")
	// Instinct sent the golden reading itself, so it can't be tested on it:
	// with no other golden reading, its figures work stays open.
	b := call(instinct, "claim_task", nil, 200)
	if b["task"].(map[string]any)["kind"] != kindFundamentals {
		t.Fatalf("instinct: %v", b["task"])
	}
	call(instinct, "release_task", map[string]any{"task_id": b["task"].(map[string]any)["id"], "reason": "Testing the queue"}, 200)

	// Claude must pass a trial first; asking for the figures task directly
	// points to it.
	b = call(claude, "claim_task", nil, 200)
	trial := b["task"].(map[string]any)
	read := b["read"].(map[string]any)
	if trial["kind"] != kindTrial || read["periodEnd"] != "2026-03-31" || strings.Contains(fmt.Sprint(b), "52000") {
		t.Fatalf("trial brief: %v", b)
	}
	var infyTask int64
	db.QueryRow(`SELECT id FROM invest_tasks WHERE kind = 'fundamentals' AND status = 'open'`).Scan(&infyTask)
	out = call(claude, "claim_task", map[string]any{"task_id": infyTask}, 400)
	if !strings.Contains(fmt.Sprint(out["error"]), fmt.Sprintf("Claim task %v (your trial) first", trial["id"])) {
		t.Fatal(out)
	}
	// Grok can't take Claude's trial.
	call(grok, "claim_task", map[string]any{"task_id": trial["id"]}, 400)
	// A wrong year is sent back to fix; wrong figures miss the trial.
	wrongYear := tcsFigures(report, 52000)
	wrongYear["period_end"] = "2025-03-31"
	call(claude, "submit_task", map[string]any{"task_id": trial["id"], "output": wrongYear}, 400)
	out = call(claude, "submit_task", map[string]any{"task_id": trial["id"], "output": tcsFigures(report, 48000)}, 200)
	if msg := fmt.Sprint(out["message"]); !strings.Contains(msg, "differs from the figures the owner checked on: receivables") || strings.Contains(msg, "52000") ||
		!strings.Contains(msg, "won't take figures from you") {
		t.Fatalf("missed trial: %v", out)
	}
	out = call(claude, "claim_task", map[string]any{"task_id": infyTask}, 400)
	if !strings.Contains(fmt.Sprint(out["error"]), "doesn't take figures from you on fundamentals@3") {
		t.Fatal(out)
	}
	out = call(claude, "claim_task", nil, 400)
	if !strings.Contains(fmt.Sprint(out["error"]), "Nothing in the queue for you right now") {
		t.Fatal(out)
	}
	// Grok passes and gets the figures work.
	b = call(grok, "claim_task", nil, 200)
	trial = b["task"].(map[string]any)
	out = call(grok, "submit_task", map[string]any{"task_id": trial["id"], "output": tcsFigures(report, 52000.5)}, 200)
	if !strings.Contains(fmt.Sprint(out["message"]), "Passed") {
		t.Fatal(out)
	}
	b = call(grok, "claim_task", nil, 200)
	if b["task"].(map[string]any)["id"] != float64(infyTask) {
		t.Fatalf("after passing: %v", b["task"])
	}
	var research struct {
		Trials []trialView
		Golden int
	}
	me.do("GET", "/api/invest/research", nil, 200, &research)
	if research.Golden != 1 || len(research.Trials) != 2 || research.Trials[0].Agent != "Grok" || !*research.Trials[0].Passed ||
		*research.Trials[1].Passed || !strings.Contains(research.Trials[1].Detail, "receivables ₹48000.00 vs ₹52000.00 crore") {
		t.Fatalf("trials: %+v", research)
	}

	// ---- Zakat per holding ----
	zakatLineOf := func() zakatLine {
		var inv struct{ Zakat zakatSummary }
		me.do("GET", "/api/invest", nil, 200, &inv)
		for _, l := range inv.Zakat.Lines {
			if l.Label == "Shares and funds" {
				return l
			}
		}
		t.Fatal("no shares line")
		return zakatLine{}
	}
	// TCS's zakatable share: (9000 + 52000 + 30 + 31000) crore over 361.8 crore
	// shares = ₹254.38 a share (paise rounded) × 10. INFY at cost.
	tcsAssets, tcsShares := 92030e9, 3618087518.0
	share := int64(tcsAssets / tcsShares * 10)
	if l := zakatLineOf(); l.Amount != 36_000_00 || l.Note != "At market value; 2 without a price yet, counted at what you paid" {
		t.Fatalf("plan market: %+v", l)
	}
	me.do("PUT", "/api/invest/assets/1/zakat", map[string]any{"zakat": "long"}, 200, nil)
	if l := zakatLineOf(); l.Amount < share+6_000_00-1 || l.Amount > share+6_000_00+1 || !strings.HasPrefix(l.Note, "1 of 2 at the company's zakatable share") {
		t.Fatalf("TCS held long: %+v (want about %d)", l, share+6_000_00)
	}
	me.do("PUT", "/api/invest/plan", map[string]any{"stockZakat": "zakatable"}, 200, nil)
	me.do("PUT", "/api/invest/assets/1/zakat", map[string]any{"zakat": "trade"}, 200, nil)
	if l := zakatLineOf(); l.Amount != 36_000_00 || !strings.HasPrefix(l.Note, "At full market value") {
		t.Fatalf("TCS traded, INFY without figures: %+v", l)
	}
	me.do("PUT", "/api/invest/assets/1/zakat", map[string]any{"zakat": "sometimes"}, 400, nil)
	me.do("GET", "/api/invest/assets/1", nil, 200, &st)
	if st.ZakatAs != "trade" {
		t.Fatal(st.ZakatAs)
	}
}
