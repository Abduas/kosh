package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

// Looking domains up: who it's registered with, when it expires, its
// nameservers and locks, from the registry's RDAP server (the JSON successor
// to WHOIS, free and without a key). IANA's bootstrap file says which server
// answers for each ending (.com, .in…).
//
// Kosh runs on a shared server in the cloud, so anything it fetches from
// outside goes through outsideClient: HTTPS on port 443 to public addresses
// only. The address is checked after the name is resolved and then dialled
// as checked, so a name can't point Kosh at the cloud's metadata service
// (169.254.169.254), at the other apps on this server (127.0.0.1) or at the
// private network, not even by changing its DNS between check and dial.

const ianaRDAPBootstrap = "https://data.iana.org/rdap/dns.json"

// blockedRanges are not reachable from the internet, or are reserved.
var blockedRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// publicAddr reports whether ip is an ordinary internet address.
func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, p := range blockedRanges {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var errBlockedAddr = errors.New("that address isn't on the public internet")

// guardedDial resolves addr's host and dials the first public address,
// refusing every other port than 443.
func guardedDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if port != "443" {
		return nil, errBlockedAddr
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
	}
	d := net.Dialer{Timeout: 6 * time.Second}
	var lastErr error = errBlockedAddr
	for _, ip := range ips {
		if !publicAddr(ip) {
			continue
		}
		c, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// outsideClient is the only way Kosh fetches from addresses it didn't choose.
var outsideClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		Proxy:                  nil,
		DialContext:            guardedDial,
		TLSHandshakeTimeout:    6 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConns:           8,
		IdleConnTimeout:        30 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" {
			return errBlockedAddr
		}
		return nil
	},
}

// ---- Domain names ----

// cleanDomain turns what someone pastes ("https://www.Shop.Client.co.in/about")
// into the registered domain ("client.co.in"), in ASCII.
func cleanDomain(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.TrimSuffix(s, ".")
	ascii, err := idna.Lookup.ToASCII(s)
	if err != nil || ascii == "" || !strings.Contains(ascii, ".") || len(ascii) > 253 {
		return "", errValidation("That doesn't look like a domain, like example.com")
	}
	if _, err := netip.ParseAddr(ascii); err == nil {
		return "", errValidation("That's an IP address, not a domain")
	}
	reg, err := publicsuffix.EffectiveTLDPlusOne(ascii)
	if err != nil {
		return "", errValidation("That doesn't look like a domain, like example.com")
	}
	return reg, nil
}

// ---- RDAP ----

type domainInfo struct {
	Domain       string   `json:"domain"`
	Registrar    string   `json:"registrar"`
	RegisteredOn string   `json:"registeredOn"`
	ExpiresOn    string   `json:"expiresOn"`
	Nameservers  []string `json:"nameservers"`
	Status       []string `json:"status"`
}

type rdapEntity struct {
	Roles    []string        `json:"roles"`
	VCard    json.RawMessage `json:"vcardArray"`
	Entities []rdapEntity    `json:"entities"`
}

type rdapDomain struct {
	LDHName string `json:"ldhName"`
	Events  []struct {
		Action string `json:"eventAction"`
		Date   string `json:"eventDate"`
	} `json:"events"`
	Status      []string `json:"status"`
	Nameservers []struct {
		LDHName string `json:"ldhName"`
	} `json:"nameservers"`
	Entities []rdapEntity `json:"entities"`
}

// vcardName reads "fn" from a jCard: ["vcard", [["fn", {}, "text", "Name"], …]].
func vcardName(raw json.RawMessage) string {
	var card []any
	if json.Unmarshal(raw, &card) != nil || len(card) < 2 {
		return ""
	}
	props, _ := card[1].([]any)
	for _, p := range props {
		f, _ := p.([]any)
		if len(f) >= 4 && f[0] == "fn" {
			s, _ := f[3].(string)
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func findRegistrar(list []rdapEntity) string {
	for _, e := range list {
		if slices.Contains(e.Roles, "registrar") {
			if n := vcardName(e.VCard); n != "" {
				return n
			}
		}
		if n := findRegistrar(e.Entities); n != "" {
			return n
		}
	}
	return ""
}

// rdapDate turns an RFC 3339 time into a date, as the registry has it (UTC).
func rdapDate(s string) string {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(dateLayout)
		}
	}
	return ""
}

func parseRDAP(body []byte, domain string) (domainInfo, error) {
	var d rdapDomain
	if err := json.Unmarshal(body, &d); err != nil {
		return domainInfo{}, fmt.Errorf("the registry's answer couldn't be read")
	}
	info := domainInfo{Domain: domain, Registrar: findRegistrar(d.Entities), Nameservers: []string{}, Status: []string{}}
	for _, e := range d.Events {
		switch strings.ToLower(e.Action) {
		case "expiration":
			info.ExpiresOn = rdapDate(e.Date)
		case "registration":
			info.RegisteredOn = rdapDate(e.Date)
		}
	}
	for _, ns := range d.Nameservers {
		if n := strings.ToLower(strings.TrimSuffix(ns.LDHName, ".")); n != "" && len(info.Nameservers) < 13 {
			info.Nameservers = append(info.Nameservers, n)
		}
	}
	for _, s := range d.Status {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" && len(info.Status) < 20 {
			info.Status = append(info.Status, s)
		}
	}
	return info, nil
}

type rdapLookup struct {
	client       *http.Client
	bootstrapURL string

	mu        sync.Mutex
	servers   map[string]string // tld -> base URL
	fetchedAt time.Time
}

var rdap = &rdapLookup{client: outsideClient, bootstrapURL: ianaRDAPBootstrap}

// errNoRDAP: the ending has no RDAP server, so the date has to be typed in.
var errNoRDAP = errValidation("Kosh can't look up this kind of domain yet. Enter its expiry date yourself.")

func (l *rdapLookup) get(ctx context.Context, u string, max int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	req.Header.Set("User-Agent", "Kosh (personal records app)")
	res, err := l.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, res.StatusCode, err
	}
	if int64(len(body)) > max {
		return nil, res.StatusCode, errors.New("answer too large")
	}
	return body, res.StatusCode, nil
}

// server finds the RDAP base URL for tld, refreshing IANA's list daily.
func (l *rdapLookup) server(ctx context.Context, tld string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.servers == nil || time.Since(l.fetchedAt) > 24*time.Hour {
		body, code, err := l.get(ctx, l.bootstrapURL, 2<<20)
		if err == nil && code != http.StatusOK {
			err = fmt.Errorf("IANA answered %d", code)
		}
		if err != nil {
			if l.servers == nil {
				return "", fmt.Errorf("couldn't reach the domain registry list: %w", err)
			}
		} else {
			var boot struct {
				Services [][][]string `json:"services"`
			}
			if err := json.Unmarshal(body, &boot); err != nil {
				return "", errors.New("the domain registry list couldn't be read")
			}
			servers := map[string]string{}
			for _, svc := range boot.Services {
				if len(svc) < 2 {
					continue
				}
				var base string
				for _, u := range svc[1] {
					if strings.HasPrefix(u, "https://") {
						base = u
						break
					}
				}
				if base == "" {
					continue
				}
				if !strings.HasSuffix(base, "/") {
					base += "/"
				}
				for _, t := range svc[0] {
					servers[strings.ToLower(t)] = base
				}
			}
			l.servers, l.fetchedAt = servers, time.Now()
		}
	}
	base, ok := l.servers[tld]
	if !ok {
		return "", errNoRDAP
	}
	return base, nil
}

// lookup asks the registry about domain (already cleaned).
func (l *rdapLookup) lookup(ctx context.Context, domain string) (domainInfo, error) {
	tld := domain[strings.LastIndex(domain, ".")+1:]
	base, err := l.server(ctx, tld)
	if err != nil {
		return domainInfo{}, err
	}
	body, code, err := l.get(ctx, base+"domain/"+url.PathEscape(domain), 1<<20)
	switch {
	case err != nil:
		return domainInfo{}, fmt.Errorf("the registry didn't answer: %w", err)
	case code == http.StatusNotFound:
		return domainInfo{}, errValidation(domain + " isn't registered, according to its registry")
	case code == http.StatusTooManyRequests:
		return domainInfo{}, errors.New("the registry is busy; try again in a while")
	case code != http.StatusOK:
		return domainInfo{}, fmt.Errorf("the registry answered %d", code)
	}
	return parseRDAP(body, domain)
}

// domainLookups limits how many lookups each person makes, so Kosh is never
// used to hammer registries.
var domainLookups = newLimiter(10*time.Minute, 40)

func (a *api) lookupDomain(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Domain string `json:"domain"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	domain, err := cleanDomain(in.Domain)
	if err != nil {
		respondErr(w, err)
		return
	}
	key := fmt.Sprint("user:", uid)
	if !domainLookups.allow(key) {
		writeError(w, http.StatusTooManyRequests, "Too many lookups. Try again in a few minutes.")
		return
	}
	domainLookups.fail(key)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := rdap.lookup(ctx, domain)
	if err != nil {
		var ve errValidation
		if errors.As(err, &ve) {
			writeError(w, http.StatusUnprocessableEntity, string(ve))
		} else {
			writeError(w, http.StatusBadGateway, "Couldn't look it up: "+err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, info)
}
