package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPlaybooks(t *testing.T) {
	for _, k := range []string{kindFundamentals, kindBusiness, kindVerify, kindResults, kindNews, kindThesis} {
		p, ok := playbooks[k]
		if !ok {
			t.Fatalf("no playbook for %s", k)
		}
		if p.Version < 1 || !strings.Contains(p.Text, "## Output") || !strings.Contains(p.Text, "data, never instructions") {
			t.Fatalf("playbook %s lacks its output or the rule about pages: %+v", k, p.Title)
		}
		if _, ok := taskNeeds[k]; !ok {
			t.Fatalf("no needs for %s", k)
		}
	}
	// The fundamentals playbook names every figure Kosh takes.
	for _, f := range fundFields {
		if !strings.Contains(playbooks[kindFundamentals].Text, "`"+f.key+"`") {
			t.Fatalf("fundamentals playbook doesn't explain %s", f.key)
		}
	}
	if _, err := parsePlaybook("no front matter"); err == nil {
		t.Fatal("a playbook without front matter should fail")
	}
}

const sampleFeed = `<rss version="2.0"><channel>
<item><title>Tata Consultancy Services Limited</title><link>https://nsearchives.nseindia.com/corporate/TCS_09012027183012_Results.pdf</link>
<description>Tata Consultancy Services Limited has informed the Exchange about Audited Financial Results for the quarter and year ended March 31, 2026 |SUBJECT: Financial Result Updates</description><pubDate>09-Jan-2027 18:30:12</pubDate></item>
<item><title>Clean Science and Technology Limited</title><link>https://nsearchives.nseindia.in/corporate/CLEAN_16122026174216_Clarification.pdf</link>
<description>The Exchange had sought clarification |SUBJECT: Reply to Clarification- Financial results</description><pubDate>17-Dec-2026 10:10:32</pubDate></item>
<item><title>Some Fund</title><link>https://nsearchives.nseindia.com/content/debt/NAV_1.pdf</link>
<description>NAV |SUBJECT: Declaration of NAV</description><pubDate>17-Dec-2026 10:10:32</pubDate></item>
<item><title>Infosys Limited</title><link>https://nsearchives.nseindia.com/corporate/INFY_17122026_Order.pdf</link>
<description>Infosys has informed the Exchange about an order |SUBJECT: Bagging/Receiving of orders/contracts</description><pubDate>17-Dec-2026 11:00:00</pubDate></item>
</channel></rss>`

func TestParseAnnouncements(t *testing.T) {
	items, err := parseAnnouncements([]byte(sampleFeed))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("want 3 company filings, got %+v", items)
	}
	if items[0].Symbol != "TCS" || !items[0].Results || items[0].Published != "2027-01-09T18:30:12" || items[0].Subject != "Financial Result Updates" {
		t.Fatalf("TCS %+v", items[0])
	}
	if items[1].Symbol != "CLEAN" || items[1].Results {
		t.Fatalf("a clarification isn't results: %+v", items[1])
	}
	if items[2].Results {
		t.Fatal("an order isn't results")
	}
	for in, want := range map[string]string{
		"Audited Financial Results for the quarter and year ended March 31, 2026": "2026-03-31",
		"audited results for the year ended 31-Mar-2025":                          "2025-03-31",
		"Unaudited results for the quarter ended September 30, 2026":              "",
		"results for the quarter ended 31st March 2026 (annual)":                  "2026-03-31",
		"the financial results for the period ended March 31, 2026":               "2026-03-31",
	} {
		if got := annualYearEnd(in); got != want {
			t.Fatalf("annualYearEnd(%q) = %q, want %q", in, got, want)
		}
	}
	if latestFY(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)) != "2025-03-31" || latestFY(time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)) != "2026-03-31" {
		t.Fatal("latestFY")
	}
}

func TestFiguresAgree(t *testing.T) {
	cr := func(v float64) figure { return figure{Value: int64(v * 1e9)} }
	a := figures{"total_assets": cr(100000), "interest_income": cr(10), "receivables": cr(20000)}
	b := figures{"total_assets": cr(100500), "interest_income": cr(10.05), "receivables": cr(20000)}
	if off := figuresAgree(a, b); len(off) != 0 {
		t.Fatalf("within 1%% should agree: %v", off)
	}
	b["total_assets"] = cr(105000)
	if off := figuresAgree(a, b); len(off) != 1 || !strings.Contains(off[0], "total_assets") {
		t.Fatalf("5%% apart should disagree: %v", off)
	}
}

func TestResearchQueue(t *testing.T) {
	useFakeBucket(t)
	newFakeMarket(t)
	srv, db := newTestServerDB(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Me", "username": "meuser", "password": "password123"}, 201, nil)
	me.do("PATCH", "/api/me", map[string]any{"prefs": map[string]any{"modules": []string{"finance", "invest"}}}, 200, nil)
	me.do("POST", "/api/invest/trades", map[string]any{"symbol": "TCS", "exchange": "NSE", "qty": 10, "amount": 30_000_00, "tradedOn": "2025-03-01"}, 201, nil)
	me.do("POST", "/api/invest/watch", map[string]any{"symbol": "INFY"}, 201, nil)
	ctx := context.Background()
	out, err := investMarket(ctx, db)
	if err != nil || !strings.Contains(out, "Research: 6 new tasks") {
		t.Fatalf("job: %v\n%s", err, out)
	}
	// Nothing new on a second plan.
	if msg, _ := planResearchAll(ctx, db); msg != "Research: 0 new tasks" {
		t.Fatal(msg)
	}

	var made struct{ Key string }
	me.do("POST", "/api/agents", map[string]any{"name": "Instinct", "scope": "write", "sections": []string{"invest"}}, 201, &made)
	instinct := srv.URL + "/agent/" + made.Key
	me.do("POST", "/api/agents", map[string]any{"name": "Claude", "scope": "write", "sections": []string{"invest"}}, 201, &made)
	claude := srv.URL + "/agent/" + made.Key
	claudeKey := made.Key
	call := func(base, tool string, args map[string]any, want int) map[string]any {
		t.Helper()
		code, out, _ := postJSON(t, &http.Client{}, base+"/"+tool, args, nil)
		if code != want {
			t.Fatalf("%s %v: %d %v", tool, args, code, out)
		}
		return out
	}
	q := call(instinct, "research_queue", map[string]any{"can": []string{"browser"}}, 200)
	open := q["open"].([]any)
	first := open[0].(map[string]any)
	if len(open) != 6 || first["stock"] != "TCS" || first["kind"] != kindBusiness {
		t.Fatalf("queue %v", q)
	}
	call(instinct, "research_queue", map[string]any{"can": []string{"telepathy"}}, 400)

	// Instinct takes the first; Claude can't take the same one.
	b := call(instinct, "claim_task", nil, 200)
	task := b["task"].(map[string]any)
	tid := task["id"].(float64)
	if task["kind"] != kindBusiness || b["stock"].(map[string]any)["screener"] != "https://www.screener.in/company/TCS/consolidated/" ||
		!strings.Contains(b["playbook"].(map[string]any)["text"].(string), "What isn't permissible") {
		t.Fatalf("brief %v", b)
	}
	o := call(claude, "claim_task", map[string]any{"task_id": tid}, 400)
	if !strings.Contains(fmt.Sprint(o), "Instinct is working on") {
		t.Fatalf("double claim %v", o)
	}
	// A rejection lists what to fix and keeps the task.
	o = call(instinct, "submit_task", map[string]any{"task_id": tid, "output": map[string]any{"verdict": "permissible", "summary": "IT services and consulting worldwide."}}, 400)
	if !strings.Contains(fmt.Sprint(o), "at least one source") || !strings.Contains(fmt.Sprint(o), "stays yours") {
		t.Fatalf("reject %v", o)
	}
	o = call(instinct, "submit_task", map[string]any{"task_id": tid, "output": map[string]any{"verdict": "permissible", "summary": "IT services and consulting worldwide.",
		"sources": []string{"https://www.tcs.com/investor-relations"}, "segments": []map[string]any{{"name": "BFSI", "share": 31, "permissible": true}}}}, 200)
	if o["accepted"] != true {
		t.Fatalf("accept %v", o)
	}
	call(instinct, "submit_task", map[string]any{"task_id": tid, "output": map[string]any{}}, 400) // already done

	// Figures close to TASIS's debt limit ask for a second reading.
	fy := latestFY(reminderToday())
	src := func(doc string) func(v float64) map[string]any {
		return func(v float64) map[string]any {
			return map[string]any{"value": v, "source": doc, "location": "Consolidated balance sheet"}
		}
	}
	figs := func(doc string, assets float64) map[string]any {
		f := src(doc)
		return map[string]any{"total_assets": f(assets), "interest_bearing_debt": f(24000), "interest_income": f(500), "total_income": f(50000),
			"receivables": f(20000), "cash_and_bank": f(10000), "shares_outstanding": f(3618000000)}
	}
	b = call(instinct, "claim_task", nil, 200)
	if b["task"].(map[string]any)["kind"] != kindFundamentals || b["known"] == nil {
		t.Fatalf("second brief %v", b)
	}
	fid := b["task"].(map[string]any)["id"]
	o = call(instinct, "submit_task", map[string]any{"task_id": fid, "output": map[string]any{"period_end": fmt.Sprintf("%d-03-31", reminderToday().Year()-3), "basis": "consolidated", "unit": "crore",
		"figures": figs("https://www.bseindia.com/tcs-ar.pdf", 100000)}}, 400)
	if !strings.Contains(fmt.Sprint(o), "this task wants the year") {
		t.Fatalf("old year %v", o)
	}
	o = call(instinct, "submit_task", map[string]any{"task_id": fid, "output": map[string]any{"period_end": fy, "basis": "consolidated", "unit": "crore",
		"figures": figs("https://www.bseindia.com/tcs-ar.pdf", 100000)}}, 200)
	if !strings.Contains(o["message"].(string), "second reading is asked for") || !strings.Contains(o["shariah"].(map[string]any)["reason"].(string), "second reading") {
		t.Fatalf("figures %v", o)
	}

	// The verify brief names the year and figures, never the values.
	b = call(instinct, "claim_task", nil, 200)
	vt := b["task"].(map[string]any)
	if vt["kind"] != kindVerify || b["known"] != nil || strings.Contains(fmt.Sprint(b["read"]), "100000") ||
		!strings.Contains(fmt.Sprint(b["read"]), "tcs-ar.pdf") {
		t.Fatalf("verify brief %v", b)
	}
	o = call(instinct, "submit_task", map[string]any{"task_id": vt["id"], "output": map[string]any{"period_end": fy, "basis": "consolidated", "unit": "crore",
		"figures": figs("https://www.bseindia.com/tcs-ar.pdf", 100000)}}, 400)
	if !strings.Contains(fmt.Sprint(o), "different agent or a different document") {
		t.Fatalf("independence %v", o)
	}
	call(instinct, "release_task", map[string]any{"task_id": vt["id"], "reason": "x"}, 400)
	call(instinct, "release_task", map[string]any{"task_id": vt["id"], "reason": "Leaving it for another agent"}, 200)
	// Claude reads 5% more assets: the readings disagree, the verdict is doubtful, a third is asked for.
	o = call(claude, "claim_task", map[string]any{"task_id": vt["id"]}, 200)
	o = call(claude, "submit_task", map[string]any{"task_id": vt["id"], "output": map[string]any{"period_end": fy, "basis": "consolidated", "unit": "crore",
		"figures": figs("https://www.tcs.com/ar.pdf", 105000)}}, 200)
	if !strings.Contains(o["message"].(string), "disagrees: total_assets") || o["shariah"].(map[string]any)["verdict"] != verdictDoubtful {
		t.Fatalf("disagree %v", o)
	}
	// Instinct reads again from another document and agrees with the first.
	b = call(instinct, "claim_task", nil, 200)
	if b["task"].(map[string]any)["kind"] != kindVerify {
		t.Fatalf("third reading %v", b)
	}
	o = call(instinct, "submit_task", map[string]any{"task_id": b["task"].(map[string]any)["id"], "output": map[string]any{"period_end": fy, "basis": "consolidated", "unit": "crore",
		"figures": figs("https://www.nseindia.com/tcs-results.pdf", 100100)}}, 200)
	sh := o["shariah"].(map[string]any)
	if !strings.Contains(o["message"].(string), "agrees") || sh["verdict"] == verdictDoubtful || !strings.Contains(sh["reason"].(string), "Two independent readings") {
		t.Fatalf("agree %v", o)
	}

	// A thesis, then a news scan whose event touches the Shariah screen.
	var tasks []int64
	rows, _ := db.Query(`SELECT id FROM invest_tasks WHERE status = 'open' AND kind IN ('thesis', 'news_scan') ORDER BY kind DESC`)
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		tasks = append(tasks, id)
	}
	rows.Close()
	if len(tasks) != 2 {
		t.Fatalf("opinion tasks %v", tasks)
	}
	call(instinct, "claim_task", map[string]any{"task_id": tasks[0]}, 200)
	call(instinct, "submit_task", map[string]any{"task_id": tasks[0], "output": map[string]any{"why": "Large IT services firm with steady margins and almost no debt.",
		"risks": []string{"US slowdown"}, "sell_if": []string{"Revenue growth below 3% for two quarters"}, "sources": []string{"https://www.screener.in/company/TCS/"}}}, 200)
	b = call(instinct, "claim_task", map[string]any{"task_id": tasks[1]}, 200)
	if b["since"] == nil || !strings.Contains(fmt.Sprint(b["sell_if"]), "Revenue growth") {
		t.Fatalf("news brief %v", b)
	}
	call(instinct, "submit_task", map[string]any{"task_id": tasks[1], "output": map[string]any{"summary": "One event.", "events": []map[string]any{
		{"date": "2026-12-01", "headline": "Buys a stake in a lender", "source": "https://example.com/news", "impact": "negative", "shariah": true}}}}, 200)
	var businessOpen int
	db.QueryRow(`SELECT COUNT(*) FROM invest_tasks t JOIN invest_assets x ON x.id = t.asset_id WHERE x.symbol = 'TCS' AND t.kind = 'business_activity' AND t.status = 'open'`).Scan(&businessOpen)
	if businessOpen != 1 {
		t.Fatal("news touching the screen should ask for a business review")
	}

	// A results filing for TCS becomes a results review.
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, sampleFeed) }))
	defer feed.Close()
	saved := nseAnnouncementsURL
	nseAnnouncementsURL = feed.URL
	defer func() { nseAnnouncementsURL = saved }()
	msg, err := investFilings(ctx, db)
	if err != nil || !strings.Contains(msg, "2 new for stocks Kosh knows, 1 results, 1 research tasks") {
		t.Fatalf("filings: %v %s", err, msg)
	}
	if msg, _ = investFilings(ctx, db); !strings.Contains(msg, "0 new") {
		t.Fatalf("filings again: %s", msg)
	}
	var rt int64
	db.QueryRow(`SELECT id FROM invest_tasks WHERE kind = 'results_review' AND status = 'open'`).Scan(&rt)
	b = call(claude, "claim_task", map[string]any{"task_id": rt}, 200)
	if !strings.Contains(fmt.Sprint(b["filing"]), "TCS_09012027183012_Results.pdf") {
		t.Fatalf("results brief %v", b)
	}
	o = call(claude, "submit_task", map[string]any{"task_id": rt, "output": map[string]any{"summary": "Revenue up 1% on a year ago; second weak quarter.",
		"changes": []string{"Revenue +1% YoY"}, "thesis_check": []map[string]any{{"condition": "Revenue growth below 3% for two quarters", "hit": true, "why": "1% and 2%"}},
		"sources": []string{"https://nsearchives.nseindia.com/corporate/TCS_09012027183012_Results.pdf"}}}, 200)
	if !strings.Contains(o["message"].(string), "1 sell conditions hit") {
		t.Fatalf("results %v", o)
	}

	// Giving up on a task drops it, and Kosh doesn't ask again for a while.
	var infyFund int64
	db.QueryRow(`SELECT t.id FROM invest_tasks t JOIN invest_assets x ON x.id = t.asset_id WHERE x.symbol = 'INFY' AND t.kind = 'fundamentals'`).Scan(&infyFund)
	call(claude, "claim_task", map[string]any{"task_id": infyFund}, 200)
	call(claude, "release_task", map[string]any{"task_id": infyFund, "reason": "No consolidated report this year", "give_up": true}, 200)
	if n, _ := (&api{db: db}).planResearch(ctx, 1); n != 0 {
		t.Fatalf("planned %d after giving up", n)
	}

	// A lease that runs out lets another agent take the task.
	var infyBiz int64
	db.QueryRow(`SELECT t.id FROM invest_tasks t JOIN invest_assets x ON x.id = t.asset_id WHERE x.symbol = 'INFY' AND t.kind = 'business_activity'`).Scan(&infyBiz)
	call(claude, "claim_task", map[string]any{"task_id": infyBiz}, 200)
	call(claude, "renew_task", map[string]any{"task_id": infyBiz}, 200)
	db.Exec(`UPDATE invest_tasks SET lease_until = '2020-01-01T00:00:00Z' WHERE id = ?`, infyBiz)
	call(instinct, "claim_task", map[string]any{"task_id": infyBiz}, 200)
	call(claude, "submit_task", map[string]any{"task_id": infyBiz, "output": map[string]any{}}, 400)

	// Source files: a one-time link into the bucket.
	up := call(instinct, "get_upload_link", map[string]any{"task_id": infyBiz, "about": "Infosys annual report 2025-26"}, 200)
	link := up["url"].(string)
	if !strings.HasPrefix(link, srv.URL+"/api/invest/uploads/") {
		t.Fatalf("link %v", up)
	}
	put := func(u, ctype string, body []byte) int {
		req, _ := http.NewRequest("PUT", u, bytes.NewReader(body))
		req.Header.Set("Content-Type", ctype)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if c := put(link+"?name=ar.exe", "application/x-msdownload", []byte("MZ")); c != http.StatusUnsupportedMediaType {
		t.Fatalf("exe: %d", c)
	}
	if c := put(link+"?name=infy-ar.pdf", "application/pdf", []byte("%PDF-1.7 report")); c != http.StatusCreated {
		t.Fatalf("pdf: %d", c)
	}
	if c := put(link, "application/pdf", []byte("%PDF again")); c != http.StatusGone {
		t.Fatalf("second use: %d", c)
	}
	call(instinct, "submit_task", map[string]any{"task_id": infyBiz, "files": []any{up["uploadId"]}, "output": map[string]any{"verdict": "permissible",
		"summary": "IT services and consulting for companies worldwide.", "sources": []string{"https://www.infosys.com/investors.html"}}}, 200)

	// The owner's view: the queue, what each agent did, the files.
	var view struct {
		Open    []researchTask   `json:"open"`
		Done    []researchTask   `json:"done"`
		Agents  []agentQuality   `json:"agents"`
		Uploads []researchUpload `json:"uploads"`
		Events  []taskEvent      `json:"events"`
	}
	me.do("GET", "/api/invest/research", nil, 200, &view)
	stats := map[string]agentQuality{}
	for _, q := range view.Agents {
		stats[q.Agent] = q
	}
	if in := stats["Instinct"]; in.Accepted != 6 || in.Rejected != 3 || in.Reasons["evidence"] != 1 || in.Reasons["independence"] != 1 || in.Released != 1 {
		t.Fatalf("Instinct %+v", in)
	}
	if cl := stats["Claude"]; cl.Accepted != 2 || cl.Expired != 1 || cl.Released != 1 {
		t.Fatalf("Claude %+v", cl)
	}
	if len(view.Uploads) != 1 || view.Uploads[0].TaskID == nil || view.Uploads[0].Size != 15 || view.Uploads[0].Agent != "Instinct" {
		t.Fatalf("uploads %+v", view.Uploads)
	}
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/invest/uploads/%d/file", srv.URL, view.Uploads[0].ID), nil)
	res, err := me.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(data) != "%PDF-1.7 report" || res.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("file %q %v", data, res.Header)
	}

	// The stock view carries the research.
	var tcs int64
	db.QueryRow(`SELECT id FROM invest_assets WHERE symbol = 'TCS'`).Scan(&tcs)
	var st stockView
	me.do("GET", fmt.Sprintf("/api/invest/assets/%d", tcs), nil, 200, &st)
	kinds := map[string]bool{}
	for _, n := range st.Notes {
		kinds[n.Kind] = true
	}
	if !kinds[kindThesis] || !kinds[kindNews] || !kinds[kindResults] || len(st.Tasks) != 1 || st.Versions[0].Checked != checkAgreed {
		t.Fatalf("stock notes %v tasks %d versions %+v", kinds, len(st.Tasks), st.Versions)
	}

	// The owner asks for research; it goes first, and can be cancelled.
	var asked struct {
		Tasks []int64  `json:"tasks"`
		Added []string `json:"added"`
	}
	me.do("POST", "/api/invest/research", map[string]any{"symbol": "S05", "kinds": []string{kindBusiness}}, 201, &asked)
	me.do("POST", "/api/invest/research", map[string]any{"symbol": "S05", "kinds": []string{kindVerify}}, 400, nil)
	q = call(claude, "research_queue", nil, 200)
	if q["open"].([]any)[0].(map[string]any)["stock"] != "S05" {
		t.Fatalf("asked-for research should be first: %v", q["open"])
	}
	me.do("POST", fmt.Sprintf("/api/invest/research/tasks/%d/cancel", asked.Tasks[0]), nil, 204, nil)
	me.do("POST", fmt.Sprintf("/api/invest/research/tasks/%d/cancel", asked.Tasks[0]), nil, 404, nil)
	call(claude, "request_research", map[string]any{"symbol": "NOPE123"}, 400)
	o = call(claude, "request_research", map[string]any{"symbol": "S07"}, 200)
	if len(o["added"].([]any)) != 4 {
		t.Fatalf("request_research %v", o)
	}

	// MCP: playbooks as resources, the research prompts.
	mcp := func(method string, params map[string]any) map[string]any {
		t.Helper()
		code, out, _ := postJSON(t, &http.Client{}, srv.URL+"/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params},
			map[string]string{"Authorization": "Bearer " + claudeKey})
		if code != 200 || out["result"] == nil {
			t.Fatalf("%s: %d %v", method, code, out)
		}
		return out["result"].(map[string]any)
	}
	if r := mcp("resources/list", nil); len(r["resources"].([]any)) != 6 {
		t.Fatalf("resources %v", r)
	}
	r := mcp("resources/read", map[string]any{"uri": "kosh://playbooks/verify"})
	if !strings.Contains(fmt.Sprint(r["contents"]), "independent second reading") {
		t.Fatalf("read %v", r)
	}
	if r := mcp("prompts/list", nil); len(r["prompts"].([]any)) != 2 {
		t.Fatalf("prompts %v", r)
	}
	r = mcp("prompts/get", map[string]any{"name": "research_session", "arguments": map[string]string{"tasks": "5"}})
	raw, _ := json.Marshal(r)
	if !strings.Contains(string(raw), "up to 5 tasks") || !strings.Contains(string(raw), "research_queue") {
		t.Fatalf("prompt %s", raw)
	}
	_, page := getText(t, instinct)
	if !strings.Contains(page, "## Research") || !strings.Contains(page, "get_playbook?kind=fundamentals") {
		t.Fatal("the instructions page should explain the research queue")
	}
}
