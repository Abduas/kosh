package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Kosh's own Google OAuth client. When GOOGLE_CLIENT_ID and
// GOOGLE_CLIENT_SECRET are set (CraftIt dashboard → Variables), Sign in with
// Google talks to Google directly, so Google's consent screen shows Kosh's
// name and domain instead of CraftIt's. Without them it goes through CraftIt
// (google.go). Both give the same Google account ID ("sub"), so accounts
// connected either way keep working.
//
// Each address Kosh is served at needs its callback listed under the client's
// "Authorized redirect URIs" in Google Cloud, e.g.
// https://kosh.abdullahas.com/auth/callback.

const signinVerifierCookie = "kosh_signin_verifier"

// Google's endpoints; variables so tests can point them at a fake.
var (
	googleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL    = "https://oauth2.googleapis.com/token"
	googleUserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
)

func ownGoogleConfigured() bool {
	return os.Getenv("GOOGLE_CLIENT_ID") != "" && os.Getenv("GOOGLE_CLIENT_SECRET") != ""
}

func googleSignInAvailable() bool {
	return ownGoogleConfigured() || sideyardConfigured()
}

func randomURLToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// googleRedirect is the callback on the address this request came in on.
func googleRedirect(r *http.Request) string {
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + requestHost(r) + "/auth/callback"
}

// ownGoogleStart returns Google's sign-in URL, with the state and PKCE
// verifier the callback must present.
func ownGoogleStart(r *http.Request) (authURL, state, verifier string, err error) {
	if state, err = randomURLToken(); err != nil {
		return
	}
	if verifier, err = randomURLToken(); err != nil {
		return
	}
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id":             {os.Getenv("GOOGLE_CLIENT_ID")},
		"redirect_uri":          {googleRedirect(r)},
		"response_type":         {"code"},
		"scope":                 {"openid email profile"},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	return googleAuthURL + "?" + q.Encode(), state, verifier, nil
}

// ownGoogleExchange trades the callback's code for who signed in.
func ownGoogleExchange(ctx context.Context, r *http.Request, code, verifier string) (signedInUser, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	form := url.Values{
		"client_id":     {os.Getenv("GOOGLE_CLIENT_ID")},
		"client_secret": {os.Getenv("GOOGLE_CLIENT_SECRET")},
		"code":          {code},
		"code_verifier": {verifier},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {googleRedirect(r)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return signedInUser{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := googleJSON(req, &tok); err != nil {
		return signedInUser{}, fmt.Errorf("token: %w", err)
	}
	if tok.AccessToken == "" {
		return signedInUser{}, fmt.Errorf("token: no access token")
	}

	// Asking Google over TLS who the token belongs to avoids verifying the
	// ID token's signature ourselves.
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, googleUserInfoURL, nil)
	if err != nil {
		return signedInUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	var info struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := googleJSON(req, &info); err != nil {
		return signedInUser{}, fmt.Errorf("userinfo: %w", err)
	}
	return signedInUser{
		Provider:      googleProvider,
		ID:            info.Sub,
		Email:         info.Email,
		EmailVerified: info.EmailVerified,
		Name:          info.Name,
		AvatarURL:     info.Picture,
	}, nil
}

func googleJSON(req *http.Request, out any) error {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		json.Unmarshal(data, &e)
		return fmt.Errorf("%s: %s %s", resp.Status, e.Error, e.Description)
	}
	return json.Unmarshal(data, out)
}
