package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Screener's "Export to Excel": ten years of a company's accounts, with a
// "Data Sheet" laid out in sections (PROFIT & LOSS, QUARTERS, BALANCE
// SHEET, CASH FLOW, PRICE, DERIVED). Each section has a "Report Date" row
// with the year ends across, then one line item a row. Amounts are in
// crore. Kosh reads the balance sheet and the yearly P&L from it, by the
// row labels, never by fixed cell positions, so a moved row still reads.

// ---- A small .xlsx reader: one sheet's cells as text ----

const maxXLSXPart = 40 << 20 // uncompressed bytes Kosh reads from one part

var errNotXLSX = errors.New("not an Excel (.xlsx) file")

// xlsxSheet returns the named sheet (case ignored) as rows of cells.
func xlsxSheet(data []byte, want string) ([][]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errNotXLSX
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[strings.TrimPrefix(f.Name, "/")] = f
	}
	read := func(name string) ([]byte, error) {
		f := files[name]
		if f == nil {
			return nil, fmt.Errorf("%s is missing", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, maxXLSXPart+1))
		if len(b) > maxXLSXPart {
			return nil, errors.New("the workbook is too large to read")
		}
		return b, err
	}

	var wb struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			RID  string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	raw, err := read("xl/workbook.xml")
	if err != nil {
		return nil, errNotXLSX
	}
	if err := xml.Unmarshal(raw, &wb); err != nil {
		return nil, errNotXLSX
	}
	var rid string
	for _, s := range wb.Sheets {
		if strings.EqualFold(strings.TrimSpace(s.Name), want) {
			rid = s.RID
		}
	}
	if rid == "" {
		return nil, nil
	}
	var rels struct {
		Rel []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if raw, err = read("xl/_rels/workbook.xml.rels"); err != nil {
		return nil, err
	}
	xml.Unmarshal(raw, &rels)
	var target string
	for _, r := range rels.Rel {
		if r.ID == rid {
			target = r.Target
		}
	}
	if strings.HasPrefix(target, "/") {
		target = strings.TrimPrefix(target, "/")
	} else {
		target = path.Clean("xl/" + target)
	}

	var shared []string
	if raw, err := read("xl/sharedStrings.xml"); err == nil {
		var sst struct {
			SI []struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"si"`
		}
		xml.Unmarshal(raw, &sst)
		for _, si := range sst.SI {
			s := si.T
			for _, r := range si.R {
				s += r.T
			}
			shared = append(shared, s)
		}
	}

	if raw, err = read(target); err != nil {
		return nil, err
	}
	var ws struct {
		Rows []struct {
			R     int `xml:"r,attr"`
			Cells []struct {
				Ref    string `xml:"r,attr"`
				Type   string `xml:"t,attr"`
				V      string `xml:"v"`
				Inline string `xml:"is>t"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal(raw, &ws); err != nil {
		return nil, fmt.Errorf("reading the sheet: %w", err)
	}
	var out [][]string
	for i, row := range ws.Rows {
		r := row.R
		if r == 0 {
			r = i + 1
		}
		if r > 5000 {
			break
		}
		for len(out) < r {
			out = append(out, nil)
		}
		cells := out[r-1]
		for j, c := range row.Cells {
			col := j
			if c.Ref != "" {
				col = colIndex(c.Ref)
			}
			if col < 0 || col > 200 {
				continue
			}
			v := c.V
			switch c.Type {
			case "s":
				if n, err := strconv.Atoi(strings.TrimSpace(c.V)); err == nil && n >= 0 && n < len(shared) {
					v = shared[n]
				}
			case "inlineStr":
				v = c.Inline
			}
			for len(cells) <= col {
				cells = append(cells, "")
			}
			cells[col] = strings.TrimSpace(v)
		}
		out[r-1] = cells
	}
	return out, nil
}

// colIndex: "C12" is column 2.
func colIndex(ref string) int {
	n := 0
	for _, ch := range ref {
		if ch < 'A' || ch > 'Z' {
			break
		}
		n = n*26 + int(ch-'A'+1)
	}
	return n - 1
}

// ---- Screener's Data Sheet ----

type screenerYear struct {
	PeriodEnd string             `json:"periodEnd"`
	Values    map[string]float64 `json:"values"` // Kosh's figure keys: rupees in crore; shares as a count
}

type screenerExport struct {
	Kind    string         `json:"kind"` // "screener"
	Company string         `json:"company"`
	Years   []screenerYear `json:"years"`
}

// The rows Kosh reads, by their label, to its figure keys. Borrowings on
// Screener include lease liabilities, so debt is compared but never
// enforced; total income is Sales plus Other Income.
var screenerBalance = map[string]string{
	"total":                "total_assets",
	"borrowings":           "interest_bearing_debt",
	"receivables":          "receivables",
	"inventory":            "inventories",
	"cash & bank":          "cash_and_bank",
	"no. of equity shares": "shares_outstanding",
}

var screenerSections = []string{"PROFIT & LOSS", "QUARTERS", "BALANCE SHEET", "CASH FLOW", "PRICE", "DERIVED"}

func screenerSection(label string) string {
	l := strings.ToUpper(strings.TrimRight(strings.TrimSpace(label), ":"))
	for _, s := range screenerSections {
		if l == s {
			return s
		}
	}
	return ""
}

var spacesRe = regexp.MustCompile(`\s+`)

func rowLabel(s string) string {
	return strings.ToLower(spacesRe.ReplaceAllString(strings.TrimSpace(s), " "))
}

// excelDay reads a date cell: an Excel serial day, or a written date.
func excelDay(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if f, err := strconv.ParseFloat(s, 64); err == nil && f > 3000 && f < 80000 {
		return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(f)).Format(dateLayout), true
	}
	for _, l := range []string{dateLayout, "2006-01-02T15:04:05", "02-01-2006", "02/01/2006", "Jan 2006", "Jan-06", "Jan-2006"} {
		if t, err := time.Parse(l, s); err == nil {
			if l == "Jan 2006" || l == "Jan-06" || l == "Jan-2006" {
				t = t.AddDate(0, 1, -1) // the month's last day
			}
			return t.Format(dateLayout), true
		}
	}
	return "", false
}

func cellNumber(s string) (float64, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// parseScreenerExport reads a Screener export. It returns nil, nil for a
// workbook that isn't one.
func parseScreenerExport(data []byte) (*screenerExport, error) {
	rows, err := xlsxSheet(data, "Data Sheet")
	if err != nil || rows == nil {
		return nil, err
	}
	cell := func(r []string, i int) string {
		if i < len(r) {
			return r[i]
		}
		return ""
	}
	out := &screenerExport{Kind: "screener"}
	years := map[string]map[string]float64{}
	var order []string
	section := ""
	var dates map[int]string // column → year end, for the current section
	seenTotal := false
	for _, r := range rows {
		label := cell(r, 0)
		if rowLabel(label) == "company name" {
			out.Company = cell(r, 1)
			continue
		}
		if s := screenerSection(label); s != "" {
			section, dates, seenTotal = s, nil, false
			continue
		}
		if section != "PROFIT & LOSS" && section != "BALANCE SHEET" {
			continue
		}
		if rowLabel(label) == "report date" {
			dates = map[int]string{}
			for i := 1; i < len(r); i++ {
				if d, ok := excelDay(r[i]); ok {
					dates[i] = d
					if years[d] == nil {
						years[d] = map[string]float64{}
						order = append(order, d)
					}
				}
			}
			continue
		}
		if dates == nil {
			continue
		}
		l := rowLabel(label)
		var key string
		switch section {
		case "BALANCE SHEET":
			key = screenerBalance[l]
			// "Total" appears twice, liabilities then assets: the same sum.
			if key == "total_assets" {
				if seenTotal {
					continue
				}
				seenTotal = true
			}
		case "PROFIT & LOSS":
			switch l {
			case "sales":
				key = "sales"
			case "other income":
				key = "other_income"
			}
		}
		if key == "" {
			continue
		}
		for i, d := range dates {
			if v, ok := cellNumber(cell(r, i)); ok {
				years[d][key] = v
			}
		}
	}
	for _, d := range order {
		v := years[d]
		if s, ok := v["sales"]; ok {
			if o, ok := v["other_income"]; ok {
				v["total_income"] = s + o
			}
		}
		delete(v, "sales")
		delete(v, "other_income")
		// Share counts are plain counts; an export showing them in crore
		// (a small number) is scaled.
		if n, ok := v["shares_outstanding"]; ok && n > 0 && n < 1e5 {
			v["shares_outstanding"] = n * 1e7
		}
		if len(v) > 0 {
			out.Years = append(out.Years, screenerYear{PeriodEnd: d, Values: v})
		}
	}
	if len(out.Years) == 0 {
		return nil, errors.New("this looks like Screener's export, but Kosh found no balance sheet years in its Data Sheet")
	}
	return out, nil
}

func (e *screenerExport) year(periodEnd string) *screenerYear {
	for i := range e.Years {
		if e.Years[i].PeriodEnd == periodEnd {
			return &e.Years[i]
		}
	}
	return nil
}

// enforced: figures that must match the export when the agent says it read
// them from Screener. Debt and income differ by definition, so they're only
// noted.
var screenerEnforced = map[string]bool{"total_assets": true, "receivables": true, "inventories": true, "cash_and_bank": true, "shares_outstanding": true}

// compareWithExport compares figures (paise; shares as a count) with one
// year of the export. It returns the figures that differ by more than 1%
// (or ₹0.05 crore), split into the ones that must match and the rest, and
// how many were compared.
func compareWithExport(f figures, y *screenerYear) (hard, soft []string, compared int) {
	for _, d := range fundFields {
		want, ok := y.Values[d.key]
		if !ok || !f.has(d.key) {
			continue
		}
		compared++
		got := float64(f.v(d.key))
		if !d.shares {
			got /= 1e9 // paise to crore
		}
		diff := math.Abs(got - want)
		if diff <= math.Max(math.Abs(got), math.Abs(want))*0.01 || (!d.shares && diff <= 0.05) {
			continue
		}
		var line string
		if d.shares {
			line = fmt.Sprintf("%s: %.0f sent, %.0f in the export", d.key, got, want)
		} else {
			line = fmt.Sprintf("%s: ₹%.2f crore sent, ₹%.2f crore in the export", d.key, got, want)
		}
		if screenerEnforced[d.key] {
			hard = append(hard, line)
		} else {
			soft = append(soft, line)
		}
	}
	return
}

// exportsSent: the Screener exports among the files an agent lists with a
// submission (its own uploads only).
func (a *api) exportsSent(ctx context.Context, c agentCaller, files []int64) ([]*screenerExport, error) {
	if len(files) == 0 {
		return nil, nil
	}
	in, args := idList(files)
	rows, err := a.db.QueryContext(ctx, `SELECT extracted FROM invest_uploads WHERE user_id = ? AND connection_id = ? AND extracted IS NOT NULL AND id IN (`+in+`)`,
		append([]any{c.uid, c.connID}, args...)...)
	return scanAll(rows, err, func(r *sql.Rows) (*screenerExport, error) {
		var raw string
		var e screenerExport
		if err := r.Scan(&raw); err != nil {
			return nil, err
		}
		return &e, json.Unmarshal([]byte(raw), &e)
	})
}

// checkAgainstExports compares a submission with the export's year. Figures
// the agent says it read from Screener must match it; otherwise a
// difference is only noted (an annual report and Screener can differ on
// basis or definition).
func checkAgainstExports(fig figures, periodEnd string, exports []*screenerExport) (string, error) {
	var y *screenerYear
	for _, e := range exports {
		if y = e.year(periodEnd); y != nil {
			break
		}
	}
	if y == nil {
		return "the Screener export sent has no year to " + fmtDay(periodEnd), nil
	}
	hard, soft, n := compareWithExport(fig, y)
	if n == 0 {
		return "", nil
	}
	fromScreener := false
	for _, f := range fig {
		if strings.Contains(sourceHost(f.Source), "screener.in") {
			fromScreener = true
		}
	}
	if fromScreener && len(hard) > 0 {
		return "", errValidation("Not saved: these figures say they're from Screener but differ from the export you sent: " + strings.Join(hard, "; ") +
			". Check the unit (Screener shows crore) and that you read the same basis (Screener's /consolidated/ page for consolidated figures).")
	}
	if len(hard)+len(soft) == 0 {
		return fmt.Sprintf("matches Screener's export on the %d figures it has", n), nil
	}
	return "differs from Screener's export: " + strings.Join(append(hard, soft...), "; "), nil
}
