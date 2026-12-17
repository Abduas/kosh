package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"time"
)

// jobs are run by Sideyard on the schedules set in the dashboard's Jobs tab:
// it calls POST /_jobs/<name> with the app's SIDEYARD_TOKEN. To add one,
// write a function here, deploy, then create the job in the dashboard.
// A returned error fails the run; the returned text is shown as its output.
var jobs = map[string]func(ctx context.Context, db *sql.DB) (string, error){
	"cleanup-sessions": cleanupSessions,
	// Push reminders for papers, services, renewals and bills. Schedule: CRON_TZ=Asia/Kolkata 0 9 * * *
	"vehicle-reminders": vehicleReminders,
	// Looks every domain up: expiry, registrar, locks. Schedule: CRON_TZ=Asia/Kolkata 0 8 * * *
	"work-checks": workChecks,
	// Tells people what linked friends added or changed, if the app didn't
	// already (friends.go). Schedule: */15 * * * *
	"friend-updates": friendUpdates,
	// Share prices, fund NAVs, gold and silver rates and the Nifty 500 list,
	// then the Shariah check of everyone's stocks (invest_market.go).
	// Schedule: CRON_TZ=Asia/Kolkata 30 19 * * 1-5
	"invest-market": investMarket,
	// NSE's announcements: results filed for stocks someone holds or watches
	// become research tasks (invest_filings.go). The feed holds about ten
	// hours, so hourly through the day.
	// Schedule: CRON_TZ=Asia/Kolkata 5 7-23 * * *
	"invest-filings": investFilings,
}

// cleanupSessions deletes expired sign-ins. Suggested schedule: daily.
func cleanupSessions(ctx context.Context, db *sql.DB) (string, error) {
	res, err := db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, time.Now().UTC().Format(timeLayout))
	if err != nil {
		return "", err
	}
	n, _ := res.RowsAffected()
	cleanupOAuth(ctx, db)
	return fmt.Sprintf("deleted %d expired sessions", n), nil
}

func jobHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := os.Getenv("SIDEYARD_TOKEN")
		got := r.Header.Get("Authorization")
		if token == "" || subtle.ConstantTimeCompare([]byte(got), []byte("Bearer "+token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		job, ok := jobs[r.PathValue("name")]
		if !ok {
			http.Error(w, "no such job", http.StatusNotFound)
			return
		}
		out, err := job(r.Context(), db)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, out)
	}
}
