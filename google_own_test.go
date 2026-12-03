package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// fakeGoogle answers the token and userinfo endpoints, checking what Kosh sends.
func fakeGoogle(t *testing.T, wantRedirect string, challenge *string) {
	t.Helper()
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			r.ParseForm()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "good-code" || r.Form.Get("client_secret") != "shh" ||
				r.Form.Get("redirect_uri") != wantRedirect || base64.RawURLEncoding.EncodeToString(sum[:]) != *challenge {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"access_token": "at"})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer at" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"sub": "108000000000000000001", "email": "me@example.com", "email_verified": true, "name": "Me"})
		}
	}))
	t.Cleanup(g.Close)
	oldAuth, oldToken, oldInfo := googleAuthURL, googleTokenURL, googleUserInfoURL
	googleAuthURL, googleTokenURL, googleUserInfoURL = g.URL+"/auth", g.URL+"/token", g.URL+"/userinfo"
	t.Cleanup(func() { googleAuthURL, googleTokenURL, googleUserInfoURL = oldAuth, oldToken, oldInfo })
}

func TestOwnGoogleSignIn(t *testing.T) {
	t.Setenv("GOOGLE_CLIENT_ID", "kosh-client")
	t.Setenv("GOOGLE_CLIENT_SECRET", "shh")
	srv, db := newTestServerDB(t)
	var challenge string
	fakeGoogle(t, srv.URL+"/auth/callback", &challenge)

	var status AuthStatusResp
	c := newClient(t, srv)
	c.do("GET", "/api/auth/status", nil, http.StatusOK, &status)
	if !status.Google {
		t.Fatal("Google sign-in should be offered when the own client is set")
	}

	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := hc.Get(srv.URL + "/auth/google")
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	q := loc.Query()
	if loc.Path != "/auth" || q.Get("client_id") != "kosh-client" || q.Get("redirect_uri") != srv.URL+"/auth/callback" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected Google URL %s", loc)
	}
	challenge = q.Get("code_challenge")

	// A forged state is refused.
	resp, _ = hc.Get(srv.URL + "/auth/callback?code=good-code&state=forged")
	if got := resp.Header.Get("Location"); got == "/?signedIn=1" {
		t.Fatal("forged state signed in")
	}

	// Start again (the state is single-use) and finish properly.
	resp, _ = hc.Get(srv.URL + "/auth/google")
	loc, _ = url.Parse(resp.Header.Get("Location"))
	challenge = loc.Query().Get("code_challenge")
	resp, err = hc.Get(srv.URL + "/auth/callback?code=good-code&state=" + url.QueryEscape(loc.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Header.Get("Location"); got != "/?signedIn=1" {
		t.Fatalf("callback redirected to %q", got)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM identities WHERE provider = 'google' AND provider_id = '108000000000000000001'`).Scan(&n)
	if n != 1 {
		t.Fatalf("identities = %d, want 1", n)
	}
}

type AuthStatusResp struct {
	Google bool `json:"google"`
}

func TestPrivacyPage(t *testing.T) {
	t.Setenv("CONTACT_EMAIL", "help@example.com")
	srv := newTestServer(t)
	resp, err := http.Get(srv.URL + "/privacy")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "mailto:help@example.com") {
		t.Fatalf("privacy page: %d %.200s", resp.StatusCode, body)
	}
}
