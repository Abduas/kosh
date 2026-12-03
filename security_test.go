package main

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// Guessing one account's password from many addresses stops after 20 tries.
func TestLoginLimitPerAccount(t *testing.T) {
	srv := newTestServer(t)
	me := newClient(t, srv)
	me.do("POST", "/api/auth/signup", map[string]string{"name": "Abdullah", "username": "abdullah", "password": "password123"}, 201, nil)

	login := func(ip, password string) int {
		body := fmt.Sprintf(`{"username":"Abdullah","password":%q}`, password)
		req, _ := http.NewRequest("POST", srv.URL+"/api/auth/login", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", ip)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for i := range 20 {
		if got := login(fmt.Sprintf("203.0.%d.%d", i/4, i), "wrong password"); got != 401 {
			t.Fatalf("try %d: got %d", i, got)
		}
	}
	if got := login("198.51.100.7", "password123"); got != 429 {
		t.Fatalf("after 20 wrong passwords from many places, got %d, want 429", got)
	}
}

func TestPlainName(t *testing.T) {
	for in, want := range map[string]string{
		"Abdullah Abdul Samad":                    "Abdullah Abdul Samad",
		"WIN ₹1 LAKH visit https://scam.link/now": "WIN ₹1 LAKH visit",
		"Free money at bad-site.xyz today":         "Free money at today",
		"Line\r\nBcc: someone":                     "Line Bcc: someone",
		"www.example.com":                          "Someone",
		strings.Repeat("a", 60):                    strings.Repeat("a", 40),
	} {
		if got := plainName(in); got != want {
			t.Errorf("plainName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	srv := newTestServer(t)
	res, err := http.Get(srv.URL + "/api/auth/status")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	for k, want := range map[string]string{"X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff"} {
		if got := res.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if res.Header.Get("Strict-Transport-Security") != "" {
		t.Error("HSTS sent over plain http")
	}
}
