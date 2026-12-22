// Command app is Kosh, a personal finance app: one Go binary that serves a
// JSON API and the React frontend embedded from web/dist. It runs on Sideyard
// or anywhere else as a plain binary.
package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

//go:embed all:web/dist
var webDist embed.FS

func main() {
	// Sideyard sets these. The fallbacks are for running locally.
	port := env("PORT", "3100")
	host := env("HOST", "127.0.0.1")
	dataDir := env("DATA_DIR", "data")
	dbPath := env("DATABASE_PATH", filepath.Join(dataDir, "app.db"))

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		log.Fatal(err)
	}
	db, err := openDB(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// 127.0.0.1 by default: Sideyard's proxy is the public entry point.
	srv := &http.Server{Addr: host + ":" + port, Handler: newServer(db), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("listening on http://%s", srv.Addr)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	// Sideyard sends SIGTERM when a new release takes over. Finish in-flight
	// requests, then exit.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	srv.Shutdown(shutdownCtx)
}

// newServer wires every route. It's separate from main so tests can run the
// whole API against a temporary database.
func newServer(db *sql.DB) http.Handler {
	a := &api{db: db, limiter: newLoginLimiter(), signups: newSignupLimiter(), captures: newCaptureLimiter(), merges: newMergeOffers(), shareEmails: newLimiter(24*time.Hour, 10), accountLogins: newLimiter(time.Hour, 20), shareEmailsAll: newLimiter(24*time.Hour, 200)}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /privacy", servePrivacy)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})

	// Auth
	mux.HandleFunc("GET /api/auth/status", a.authStatus)
	mux.HandleFunc("POST /api/auth/signup", a.signup)
	mux.HandleFunc("POST /api/auth/setup", a.signup) // the old name, for app versions still open on phones
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("POST /api/auth/logout", a.logout)

	// Sign in with Google, through Sideyard. Browser navigations, not API calls.
	mux.HandleFunc("GET /auth/google", a.startGoogle)
	mux.HandleFunc("GET /auth/callback", a.googleCallback)

	// Everything below needs a signed-in user.
	mux.HandleFunc("GET /api/bootstrap", a.authed(a.bootstrap))
	mux.HandleFunc("PATCH /api/me", a.authed(a.updateMe))
	mux.HandleFunc("DELETE /api/me/google", a.authed(a.unlinkGoogle))
	mux.HandleFunc("POST /api/me/erase", a.authed(a.eraseMe))
	mux.HandleFunc("GET /api/merge/{token}", a.authed(a.getMerge))
	mux.HandleFunc("POST /api/merge/{token}", a.authed(a.doMerge))

	// The owner sees who has signed up and can remove accounts.
	mux.HandleFunc("GET /api/members", a.ownerOnly(a.listMembers))
	mux.HandleFunc("DELETE /api/members/{id}", a.ownerOnly(a.deleteMember))

	mux.HandleFunc("POST /api/accounts", a.authed(a.createAccount))
	mux.HandleFunc("PATCH /api/accounts/{id}", a.authed(a.updateAccount))
	mux.HandleFunc("DELETE /api/accounts/{id}", a.authed(a.deleteAccount))
	mux.HandleFunc("PUT /api/accounts/order", a.authed(a.reorderAccounts))

	mux.HandleFunc("POST /api/categories", a.authed(a.createCategory))
	mux.HandleFunc("PATCH /api/categories/{id}", a.authed(a.updateCategory))
	mux.HandleFunc("DELETE /api/categories/{id}", a.authed(a.deleteCategory))

	mux.HandleFunc("POST /api/people", a.authed(a.createPerson))
	mux.HandleFunc("PATCH /api/people/{id}", a.authed(a.updatePerson))
	mux.HandleFunc("DELETE /api/people/{id}", a.authed(a.deletePerson))
	mux.HandleFunc("POST /api/people/{id}/write-off", a.authed(a.writeOffLoan))

	// Friends (friends.go): share links, linking with a friend's Kosh, and
	// what a linked friend has that you don't. /api/share/{token} needs no
	// sign-in: it's the page behind the link.
	mux.HandleFunc("POST /api/people/{id}/share", a.authed(a.sharePerson))
	mux.HandleFunc("DELETE /api/people/{id}/share", a.authed(a.stopSharing))
	mux.HandleFunc("POST /api/people/{id}/share/email", a.authed(a.emailShare))
	mux.HandleFunc("DELETE /api/people/{id}/link", a.authed(a.unlinkPerson))
	mux.HandleFunc("GET /api/share/{token}", a.viewShare)
	mux.HandleFunc("POST /api/share/{token}/link", a.authed(a.linkShare))
	mux.HandleFunc("GET /api/friends", a.authed(a.listFriendUpdates))
	mux.HandleFunc("GET /api/friends/{id}/choices", a.authed(a.friendChoices))
	mux.HandleFunc("POST /api/friends/resolve", a.authed(a.resolveFriendUpdate))

	mux.HandleFunc("GET /api/transactions", a.authed(a.listTransactions))
	mux.HandleFunc("POST /api/transactions", a.authed(a.createTransaction))
	mux.HandleFunc("POST /api/transactions/batch", a.authed(a.createTransactions))
	mux.HandleFunc("PATCH /api/transactions/{id}", a.authed(a.updateTransaction))
	mux.HandleFunc("DELETE /api/transactions/{id}", a.authed(a.deleteTransaction))

	mux.HandleFunc("GET /api/payees", a.authed(a.lookupPayee))

	// Vehicles: the garage, fuel and service logs, papers and their files.
	mux.HandleFunc("GET /api/vehicles", a.authed(a.listVehicles))
	mux.HandleFunc("POST /api/vehicles", a.authed(a.createVehicle))
	mux.HandleFunc("PATCH /api/vehicles/{id}", a.authed(a.updateVehicle))
	mux.HandleFunc("DELETE /api/vehicles/{id}", a.authed(a.deleteVehicle))
	mux.HandleFunc("POST /api/vehicle-logs", a.authed(a.createVehicleLog))
	mux.HandleFunc("PATCH /api/vehicle-logs/{id}", a.authed(a.updateVehicleLog))
	mux.HandleFunc("DELETE /api/vehicle-logs/{id}", a.authed(a.deleteVehicleLog))
	mux.HandleFunc("POST /api/vehicle-documents", a.authed(a.createVehicleDoc))
	mux.HandleFunc("PATCH /api/vehicle-documents/{id}", a.authed(a.updateVehicleDoc))
	mux.HandleFunc("DELETE /api/vehicle-documents/{id}", a.authed(a.deleteVehicleDoc))
	mux.HandleFunc("PUT /api/vehicle-documents/{id}/file", a.authed(a.uploadDocFile))
	mux.HandleFunc("GET /api/vehicle-documents/{id}/file", a.authed(a.openDocFile))
	mux.HandleFunc("DELETE /api/vehicle-documents/{id}/file", a.authed(a.deleteDocFile))
	mux.HandleFunc("POST /api/service-rules", a.authed(a.createServiceRule))
	mux.HandleFunc("PATCH /api/service-rules/{id}", a.authed(a.updateServiceRule))
	mux.HandleFunc("DELETE /api/service-rules/{id}", a.authed(a.deleteServiceRule))

	// Work: clients, projects, logins, things that renew, AMCs and bills.
	mux.HandleFunc("GET /api/work", a.authed(a.listWork))
	mux.HandleFunc("POST /api/work/lookup", a.authed(a.lookupDomain))
	for _, r := range workRoutes {
		mux.HandleFunc(r.pattern, a.authed(r.h(a)))
	}
	mux.HandleFunc("GET /api/work/bills/{id}/invoice.pdf", a.authed(a.workInvoicePDF))

	// Invest: the money plan, goals, gold and silver, zakat, holdings.
	for _, r := range investRoutes {
		mux.HandleFunc(r.pattern, a.authed(r.h(a)))
	}
	// The Zerodha login is page navigation, checked by session and state.
	mux.HandleFunc("GET /api/invest/kite/start", a.startKite)
	mux.HandleFunc("GET /api/invest/kite/callback", a.kiteCallback)
	// Agents' source files: the one-time token is the key.
	mux.HandleFunc("PUT /api/invest/uploads/{token}", a.receiveUpload)
	mux.HandleFunc("POST /api/invest/uploads/{token}", a.receiveUpload)

	// Reminders: Web Push to phones, and a calendar feed (no session: the
	// calendar app has only the link).
	mux.HandleFunc("GET /api/push", a.authed(a.pushStatus))
	mux.HandleFunc("POST /api/push/subscribe", a.authed(a.subscribePush))
	mux.HandleFunc("POST /api/push/unsubscribe", a.authed(a.unsubscribePush))
	mux.HandleFunc("POST /api/push/test", a.authed(a.testPush))
	mux.HandleFunc("POST /api/calendar", a.authed(a.calendarLink))
	mux.HandleFunc("DELETE /api/calendar", a.authed(a.resetCalendar))
	mux.HandleFunc("GET /api/calendar/{token}", a.calendarFeed)

	// AI agents: Settings → AI agents, the MCP server (Grok, ChatGPT,
	// Claude) with Kosh's own OAuth sign-in, and the plain HTTP API for
	// agents with their own computer (Instinct, OpenClaw).
	mux.HandleFunc("GET /api/agents", a.authed(a.listAgents))
	mux.HandleFunc("POST /api/agents", a.authed(a.createAgentKey))
	mux.HandleFunc("PATCH /api/agents/{id}", a.authed(a.updateAgent))
	mux.HandleFunc("DELETE /api/agents/{id}", a.authed(a.deleteAgent))
	mux.HandleFunc("/mcp", a.mcp)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", a.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", a.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", a.authServerMetadata)
	mux.HandleFunc("GET /.well-known/openid-configuration", a.authServerMetadata)
	mux.HandleFunc("/oauth/register", a.registerClient)
	mux.HandleFunc("GET /oauth/authorize", a.authorize)
	mux.HandleFunc("POST /oauth/authorize", a.authorize)
	mux.HandleFunc("/oauth/token", a.token)
	mux.HandleFunc("GET /agent/{key}", a.agentEntry)
	mux.HandleFunc("/agent/{key}/{tool}", a.agentEntry)

	mux.HandleFunc("GET /api/insights", a.authed(a.insights))
	mux.HandleFunc("GET /api/insights/balance", a.authed(a.balanceHistory))

	mux.HandleFunc("GET /api/budgets", a.authed(a.listBudgets))
	mux.HandleFunc("PUT /api/budgets", a.authed(a.upsertBudget))
	mux.HandleFunc("DELETE /api/budgets/{id}", a.authed(a.deleteBudget))

	mux.HandleFunc("GET /api/export.csv", a.authed(a.exportCSV))
	mux.HandleFunc("POST /api/import/preview", a.authed(a.previewImport))
	mux.HandleFunc("POST /api/import", a.authed(a.commitImport))
	mux.HandleFunc("POST /api/statements/check", a.authed(a.checkStatement))
	mux.HandleFunc("POST /api/statements/add", a.authed(a.addStatementRows))
	mux.HandleFunc("POST /api/statements/mark-interest", a.authed(a.markInterest))
	mux.HandleFunc("GET /api/interest", a.authed(a.getInterest))
	mux.HandleFunc("POST /api/interest/give", a.authed(a.giveInterest))

	// Auto-capture: the phone posts bank messages with its link's token, no session.
	mux.HandleFunc("POST /api/capture/{token}", a.receiveCapture)
	mux.HandleFunc("POST /api/capture", a.receiveCapture) // token as "Authorization: Bearer"
	mux.HandleFunc("GET /api/captures", a.authed(a.listCaptures))
	mux.HandleFunc("POST /api/captures/{id}/dismiss", a.authed(a.dismissCapture))
	mux.HandleFunc("GET /api/captures/setup", a.authed(a.getCaptureSetup))
	mux.HandleFunc("PUT /api/captures/setup", a.authed(a.putCaptureSetup))
	mux.HandleFunc("DELETE /api/captures/setup", a.authed(a.deleteCaptureSetup))
	mux.HandleFunc("POST /api/captures/test", a.authed(a.testCapture))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.HandleFunc("POST /_jobs/{name}", jobHandler(db))
	mux.Handle("/", frontend(webDist))

	return sameOrigin(mux)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
