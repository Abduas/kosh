package main

import (
	"context"
	"database/sql"
	"encoding/xml"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

// Company filings. NSE's announcements feed (public, on its archives host,
// like the daily prices) carries the last ten hours or so of filings, so
// the invest-filings job reads it every hour through the day. Filings for
// stocks Kosh knows are kept; a results filing for a stock someone holds or
// watches becomes a results_review task (and, for the year's audited
// results, a fundamentals task).

var nseAnnouncementsURL = "https://nsearchives.nseindia.com/content/RSS/Online_announcements.xml"

type filingItem struct {
	Company   string
	Link      string
	About     string
	Subject   string
	Published string // YYYY-MM-DDTHH:MM:SS, India time
	Symbol    string
	Results   bool
}

var filingSymbolRe = regexp.MustCompile(`^[A-Z0-9&-]{1,20}$`)

// parseAnnouncements reads NSE's feed. The symbol is the start of the
// attachment's file name (TCS_17122026…pdf).
func parseAnnouncements(raw []byte) ([]filingItem, error) {
	var feed struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			PubDate     string `xml:"pubDate"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(raw, &feed); err != nil {
		return nil, fmt.Errorf("NSE's announcements feed: %w", err)
	}
	var out []filingItem
	for _, it := range feed.Items {
		u, err := url.Parse(strings.TrimSpace(it.Link))
		if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), "nseindia.com") && !strings.HasSuffix(u.Hostname(), "nseindia.in") ||
			!strings.Contains(u.Path, "/corporate/") {
			continue
		}
		sym, _, _ := strings.Cut(path.Base(u.Path), "_")
		sym = strings.ToUpper(sym)
		if !filingSymbolRe.MatchString(sym) {
			continue
		}
		t, err := time.Parse("02-Jan-2006 15:04:05", strings.TrimSpace(it.PubDate))
		if err != nil {
			continue
		}
		about, subject, _ := strings.Cut(it.Description, "|SUBJECT:")
		f := filingItem{Company: strings.TrimSpace(it.Title), Link: u.String(), About: strings.TrimSpace(about), Subject: strings.TrimSpace(subject),
			Published: t.Format("2006-01-02T15:04:05"), Symbol: sym}
		f.Results = isResults(f.Subject, f.About)
		out = append(out, f)
	}
	return out, nil
}

// isResults: a filing of financial results (not a clarification about them).
func isResults(subject, about string) bool {
	s, a := strings.ToLower(subject), strings.ToLower(about)
	switch {
	case strings.Contains(s, "clarification"):
		return false
	case strings.Contains(s, "financial result"):
		return true
	case strings.Contains(s, "integrated filing") && strings.Contains(s, "financial"):
		return true
	case strings.Contains(s, "outcome of board meeting") && strings.Contains(a, "financial result"):
		return true
	}
	return false
}

// annualYearEnd: the financial year a results filing closes, from
// "…quarter and year ended March 31, 2026" or "31-Mar-2026". Results to 31
// March are filed with the year's audited accounts.
var yearEndRe = regexp.MustCompile(`(?i)(?:31(?:st)?[ -]mar(?:ch)?[ ,-]*|mar(?:ch)? 31(?:st)?,? *)(20\d\d)`)

func annualYearEnd(about string) string {
	m := yearEndRe.FindStringSubmatch(about)
	if m == nil {
		return ""
	}
	return m[1] + "-03-31"
}

func investFilings(ctx context.Context, db *sql.DB) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	raw, err := marketGet(ctx, nseAnnouncementsURL, 8<<20)
	if err != nil {
		return "", fmt.Errorf("NSE's announcements: %w", err)
	}
	items, err := parseAnnouncements(raw)
	if err != nil {
		return "", err
	}
	// Only stocks Kosh knows (someone holds, watches or asked about them).
	known := map[string]int64{}
	rows, err := db.QueryContext(ctx, `SELECT id, symbol FROM invest_assets WHERE kind = 'stock' AND symbol <> ''`)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var id int64
		var sym string
		if err := rows.Scan(&id, &sym); err != nil {
			rows.Close()
			return "", err
		}
		known[sym] = id
	}
	rows.Close()
	users, err := investUsers(ctx, db)
	if err != nil {
		return "", err
	}
	a := &api{db: db}
	tracked := map[int64]map[int64]bool{} // user → assets held or watched
	heldBy := map[int64]map[int64]bool{}
	for _, uid := range users {
		assets, held, err := a.tracked(ctx, uid)
		if err != nil {
			return "", err
		}
		tracked[uid], heldBy[uid] = map[int64]bool{}, held
		for _, x := range assets {
			tracked[uid][x.ID] = true
		}
	}
	var kept, results, tasks int
	for _, f := range items {
		assetID, ok := known[f.Symbol]
		if !ok {
			continue
		}
		res, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO invest_filings (symbol, company, subject, about, link, results, published) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			f.Symbol, truncateRunes(f.Company, 200), truncateRunes(f.Subject, 200), truncateRunes(f.About, 2000), f.Link, f.Results, f.Published)
		if err != nil {
			return "", err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // seen in an earlier run
		}
		kept++
		if !f.Results {
			continue
		}
		results++
		filingID, _ := res.LastInsertId()
		day := fmtDay(f.Published[:10])
		for _, uid := range users {
			if !tracked[uid][assetID] {
				continue
			}
			held := heldBy[uid][assetID]
			_, added, err := openTask(ctx, db, uid, taskSpec{assetID: assetID, kind: kindResults, refID: filingID,
				why: "Results filed on " + day + ": " + truncateRunes(f.About, 160), priority: taskPriority(kindResults, held, false)})
			if err != nil {
				return "", err
			}
			if added {
				tasks++
			}
			if fy := annualYearEnd(f.About); fy != "" {
				var have string
				db.QueryRowContext(ctx, `SELECT COALESCE(MAX(period_end), '') FROM invest_fundamentals WHERE user_id = ? AND asset_id = ?`, uid, assetID).Scan(&have)
				if have < fy {
					_, added, err := openTask(ctx, db, uid, taskSpec{assetID: assetID, kind: kindFundamentals, periodEnd: fy,
						why: "The year to " + fmtDay(fy) + " was filed on " + day, priority: taskPriority(kindFundamentals, held, false)})
					if err != nil {
						return "", err
					}
					if added {
						tasks++
					}
				}
			}
		}
	}
	return fmt.Sprintf("Filings: %d in NSE's feed, %d new for stocks Kosh knows, %d results, %d research tasks", len(items), kept, results, tasks), nil
}
