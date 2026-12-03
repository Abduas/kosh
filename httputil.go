package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

type api struct {
	db       *sql.DB
	limiter  *limiter // failed logins
	signups  *limiter // new accounts
	captures *limiter // messages from each capture link
	merges   *mergeOffers

	shareEmails    *limiter // share links sent by email: per person, per network and in all, a day
	shareEmailsAll *limiter // share emails from all of Kosh, a day
	accountLogins  *limiter // failed logins per username, from anywhere
	nudges         nudges   // telling linked friends about changes (friends.go)

	// The app's API as agents reach it (kosh_api in agent_manage.go).
	koshMuxOnce sync.Once
	koshMuxVal  *http.ServeMux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// serverError logs the real error and tells the client only that it failed.
func serverError(w http.ResponseWriter, err error) {
	log.Printf("error: %v", err)
	writeError(w, http.StatusInternalServerError, "something went wrong")
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// errValidation is returned by input checks; its message is safe to show users.
type errValidation string

func (e errValidation) Error() string { return string(e) }

// respondErr maps validation and not-found errors to 4xx, anything else to 500.
func respondErr(w http.ResponseWriter, err error) {
	var ve errValidation
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, string(ve))
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "not found")
	default:
		serverError(w, err)
	}
}

// sameOrigin rejects cross-site writes. Session cookies are SameSite=Lax too;
// this covers older browsers and same-site subdomains.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && strings.HasPrefix(r.URL.Path, "/api/") {
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !strings.EqualFold(u.Host, requestHost(r)) {
					writeError(w, http.StatusForbidden, "cross-origin request blocked")
					return
				}
			}
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		// Nothing of Kosh's is shown inside another site: no clickjacking a
		// tap on "Allow" or "Delete".
		h.Set("X-Frame-Options", "DENY")
		// The camera is for scanning QR codes here; nothing else is needed.
		h.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=(), payment=(), usb=()")
		if isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func requestHost(r *http.Request) string {
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		return strings.TrimSpace(strings.Split(h, ",")[0])
	}
	return r.Host
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// clientIP is the address Sideyard's proxy saw. It adds that as the last
// X-Forwarded-For entry; earlier ones come from the client and can be faked.
func clientIP(r *http.Request) string {
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		parts := strings.Split(xff[len(xff)-1], ",")
		if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
			return ip
		}
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return host
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
