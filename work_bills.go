package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Making bills ahead of time, reminders, the calendar and the daily checks.
//
// A bill is made billAhead days before it's due, so it shows up in time to
// ask for it. An AMC's bill is due on its date; a renewal you charge for is
// due collect_days before the thing expires, so the client's money comes in
// before you pay. Each cycle's bill is unique (work_bills_cycle), so making
// them is safe to repeat: on every load, from the daily job, or both at once.

const billAhead = 30

// syncBills makes the bills uid has coming within billAhead days.
func syncBills(ctx context.Context, db *sql.DB, uid int64, today string) error {
	horizon := addDays(today, billAhead)
	rate, err := gstRate(ctx, db, uid)
	if err != nil {
		return err
	}
	// Cheap check first: most loads have nothing to make.
	var n int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM work_plans WHERE user_id = ? AND active = 1 AND next_on <= ?) +
		(SELECT COUNT(*) FROM work_items i WHERE i.user_id = ? AND i.archived = 0 AND i.billing = 'bill' AND i.charge > 0
			AND i.client_id IS NOT NULL AND i.expires_on IS NOT NULL AND date(i.expires_on, '-' || i.collect_days || ' days') <= ?
			AND NOT EXISTS (SELECT 1 FROM work_bills b WHERE b.user_id = i.user_id AND b.source = 'item' AND b.source_id = i.id AND b.period = i.expires_on))`,
		uid, horizon, uid, horizon).Scan(&n); err != nil || n == 0 {
		return err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// AMCs: one bill per cycle up to the horizon, moving next_on along.
	// A plan started in the past bills its missed cycles too, at most two
	// years' worth.
	rows, err := tx.QueryContext(ctx, `SELECT id, client_id, project_id, title, amount, every_months, next_on FROM work_plans
		WHERE user_id = ? AND active = 1 AND next_on <= ?`, uid, horizon)
	if err != nil {
		return err
	}
	plans, err := scanAll(rows, nil, func(r *sql.Rows) (p workPlan, err error) {
		err = r.Scan(&p.ID, &p.ClientID, &p.ProjectID, &p.Title, &p.Amount, &p.EveryMonths, &p.NextOn)
		return
	})
	if err != nil {
		return err
	}
	for _, p := range plans {
		next := p.NextOn
		for i := 0; next <= horizon && i < 24; i++ {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO work_bills (user_id, client_id, project_id, source, source_id, period, title, amount, tax, due_on)
				VALUES (?, ?, ?, 'plan', ?, ?, ?, ?, ?, ?)`,
				uid, p.ClientID, p.ProjectID, p.ID, next, p.Title, p.Amount, taxOn(p.Amount, rate), next); err != nil {
				return err
			}
			next = addMonthsClamped(next, p.EveryMonths)
		}
		if next <= horizon { // more than two years behind: skip ahead
			for next <= horizon {
				next = addMonthsClamped(next, p.EveryMonths)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work_plans SET next_on = ? WHERE id = ? AND user_id = ?`, next, p.ID, uid); err != nil {
			return err
		}
	}

	// Renewals you charge for: the cycle is the expiry date it renews.
	rows, err = tx.QueryContext(ctx, `SELECT id, kind, name, client_id, project_id, charge, expires_on, collect_days FROM work_items
		WHERE user_id = ? AND archived = 0 AND billing = 'bill' AND charge > 0 AND client_id IS NOT NULL AND expires_on IS NOT NULL
		AND date(expires_on, '-' || collect_days || ' days') <= ?`, uid, horizon)
	if err != nil {
		return err
	}
	items, err := scanAll(rows, nil, func(r *sql.Rows) (it workItem, err error) {
		err = r.Scan(&it.ID, &it.Kind, &it.Name, &it.ClientID, &it.ProjectID, &it.Charge, &it.ExpiresOn, &it.CollectDays)
		return
	})
	if err != nil {
		return err
	}
	for _, it := range items {
		title := itemKinds[it.Kind] + " renewal · " + it.Name
		if it.Kind == "domain" {
			title = "Domain renewal · " + it.Name
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO work_bills (user_id, client_id, project_id, source, source_id, period, title, amount, tax, due_on)
			VALUES (?, ?, ?, 'item', ?, ?, ?, ?, ?, ?)`,
			uid, *it.ClientID, it.ProjectID, it.ID, *it.ExpiresOn, title, it.Charge, taxOn(it.Charge, rate), addDays(*it.ExpiresOn, -int(it.CollectDays))); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- Reminders ----

// workReminders lists what uid should hear about their work today: things
// about to expire, bills to ask for and bills overdue. days is how soon, for
// ordering with the vehicle reminders.
func (a *api) workReminders(ctx context.Context, uid int64, today time.Time) ([]rankedReminder, error) {
	todayS := today.Format(dateLayout)
	if err := syncBills(ctx, a.db, uid, todayS); err != nil {
		return nil, err
	}
	clients, err := a.loadWorkClients(ctx, uid, 0)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for _, c := range clients {
		names[c.ID] = c.Name
	}
	items, err := a.loadWorkItems(ctx, uid, 0)
	if err != nil {
		return nil, err
	}
	var out []rankedReminder
	for _, it := range items {
		if it.Archived || it.ExpiresOn == nil {
			continue
		}
		exp, err := time.Parse(dateLayout, *it.ExpiresOn)
		if err != nil {
			continue
		}
		days := int(exp.Sub(today).Hours() / 24)
		var bucket, when string
		switch {
		case days < 0 && -days/7 <= 4:
			bucket = fmt.Sprintf("expired-%d", -days/7)
			when = fmt.Sprintf("expired %s ago", plural(int64(-days), "day", "days"))
		case days < 0:
			continue
		case days == 0:
			bucket, when = "0", "expires today"
		case days == 1:
			bucket, when = "1", "expires tomorrow"
		case days <= 7:
			bucket, when = "7", fmt.Sprintf("expires in %d days, on %s", days, shortDate(*it.ExpiresOn))
		case days <= 30 && !it.AutoRenew:
			bucket, when = "30", fmt.Sprintf("expires in %d days, on %s", days, shortDate(*it.ExpiresOn))
		default:
			continue
		}
		subject := it.Name
		if it.Kind != "domain" {
			subject = itemKinds[it.Kind] + " · " + it.Name
		}
		body := "Renew it, then tap Renewed in Kosh."
		switch {
		case it.AutoRenew:
			body = "It renews by itself. Check the card on file works."
		case it.Billing == "client":
			body = "The client pays for this one. Remind them."
		case days < 0 && it.Kind == "domain":
			body = "Renew it soon: after the grace period it costs much more to get back, or someone else can take it."
		}
		out = append(out, rankedReminder{reminder{
			key:   fmt.Sprintf("work-item:%d:%s:%s", it.ID, *it.ExpiresOn, bucket),
			title: fmt.Sprintf("%s %s", subject, when),
			body:  body,
			url:   fmt.Sprintf("/work/items/%d", it.ID),
			on:    *it.ExpiresOn,
		}, days})
	}

	bills, err := a.loadWorkBills(ctx, uid, 0)
	if err != nil {
		return nil, err
	}
	for _, b := range bills {
		if b.Status != "open" {
			continue
		}
		due, err := time.Parse(dateLayout, b.DueOn)
		if err != nil {
			continue
		}
		days := int(due.Sub(today).Hours() / 24)
		client := names[b.ClientID]
		total := moneyText(b.Amount + b.Tax)
		var bucket, title string
		switch {
		case days < 0 && -days/7 <= 8: // weekly for two months
			bucket = fmt.Sprintf("late-%d", -days/7)
			title = fmt.Sprintf("%s hasn't paid %s, due %s", client, total, shortDate(b.DueOn))
		case days < 0:
			continue
		case days == 0:
			bucket, title = "0", fmt.Sprintf("%s is due from %s today", total, client)
		case days <= 7 && b.RequestedOn == nil:
			bucket, title = "7", fmt.Sprintf("Ask %s for %s by %s", client, total, shortDate(b.DueOn))
		default:
			continue
		}
		out = append(out, rankedReminder{reminder{
			key:   fmt.Sprintf("work-bill:%d:%s:%s", b.ID, b.DueOn, bucket),
			title: title,
			body:  b.Title + ". Send them a payment request from Kosh.",
			url:   "/work/bills",
			on:    b.DueOn,
		}, days})
	}
	return out, nil
}

// moneyText is "₹8,000" or "₹1,250.50" from paise, Indian grouping.
func moneyText(paise int64) string {
	rupees, rest := paise/100, paise%100
	s := formatKm(rupees)
	s = strings.TrimSuffix(s, " km")
	if rest != 0 {
		return fmt.Sprintf("₹%s.%02d", s, rest)
	}
	return "₹" + s
}

// ---- Daily checks ----

// workChecks looks every domain up once a day: expiry, registrar, locks. A
// run stops after checkBudget and leaves the rest to the next, so it's safe
// to retry and never runs long. Suggested schedule: daily,
// "CRON_TZ=Asia/Kolkata 0 8 * * *".
const checkBudget = 45 * time.Second

func workChecks(ctx context.Context, db *sql.DB) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, checkBudget)
	defer cancel()
	stale := time.Now().Add(-20 * time.Hour).UTC().Format(timeLayout)
	rows, err := db.QueryContext(ctx, `SELECT user_id, id FROM work_items WHERE kind = 'domain' AND archived = 0 AND (checked_at IS NULL OR checked_at < ?)
		ORDER BY checked_at IS NOT NULL, checked_at LIMIT 300`, stale)
	if err != nil {
		return "", err
	}
	type job struct{ uid, id int64 }
	jobs, err := scanAll(rows, nil, func(r *sql.Rows) (j job, err error) {
		err = r.Scan(&j.uid, &j.id)
		return
	})
	if err != nil {
		return "", err
	}
	a := &api{db: db}
	var mu sync.Mutex
	var done, failed int
	work := make(chan job)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				err := a.checkItem(ctx, j.uid, j.id)
				mu.Lock()
				if err != nil {
					failed++
				} else {
					done++
				}
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		select {
		case work <- j:
		case <-ctx.Done():
		}
	}
	close(work)
	wg.Wait()
	out := fmt.Sprintf("checked %d of %d domains", done, len(jobs))
	if failed > 0 {
		out += fmt.Sprintf("; %d couldn't be saved", failed)
	}
	return out, nil
}
