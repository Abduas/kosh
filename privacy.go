package main

import (
	"html/template"
	"net/http"
	"os"
)

// privacyPage is the public privacy policy that Google's sign-in screen links
// to. CONTACT_EMAIL, if set, is shown as the address for privacy questions.
var privacyPage = template.Must(template.New("privacy").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Privacy · Kosh</title>
<style>
  :root { color-scheme: light dark; }
  body { font: 16px/1.6 -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; max-width: 640px; margin: 0 auto; padding: 32px 20px 64px; }
  h1 { font-size: 28px; margin: 0 0 4px; }
  h2 { font-size: 18px; margin: 28px 0 6px; }
  p, li { margin: 6px 0; }
  .muted { opacity: .65; font-size: 14px; }
  a { color: inherit; }
</style>
</head>
<body>
<h1>Privacy</h1>
<p class="muted">Kosh · last updated 3 December 2026</p>

<p>Kosh is a personal app for keeping track of your money, vehicles and client work. Your data is yours: it is never sold, never used for ads, and never shared except as described below.</p>

<h2>What Kosh stores</h2>
<ul>
  <li>Your account: name, username and a hashed password if you set one.</li>
  <li>If you sign in with Google: your Google account ID, email address and name. Kosh asks Google for nothing else, and can't see your Gmail, Drive or contacts.</li>
  <li>What you enter: accounts, transactions, budgets, people you lend to or borrow from, vehicles and their papers, clients, renewals and bills.</li>
  <li>Bank messages your phone sends to Kosh, if you turn on auto-capture.</li>
  <li>Files you upload, such as vehicle papers.</li>
  <li>What's needed to run the app: sign-in sessions and, if you turn them on, notification subscriptions.</li>
</ul>

<h2>Where it's kept</h2>
<p>On the server that runs Kosh, in its own database. Kosh has no ads or tracking scripts.</p>

<h2>Who else is involved</h2>
<ul>
  <li><strong>Google</strong>, only when you choose to sign in with Google.</li>
  <li><strong>Apple or Google push services</strong>, to deliver reminders if you turn notifications on.</li>
  <li><strong>Domain registries</strong>, which Kosh asks for the expiry date of a client's domain when you add one.</li>
  <li><strong>AI assistants you connect yourself</strong> (such as Claude or ChatGPT). They can read and change your Kosh data only after you approve them, and you can disconnect them at any time.</li>
  <li>Reading text from scanned papers happens on your phone; the reading software is downloaded from a public code server.</li>
</ul>

<h2>Your choices</h2>
<ul>
  <li>Export everything as a spreadsheet from Settings at any time.</li>
  <li>Disconnect Google, AI assistants or auto-capture in the app.</li>
  <li>Ask for your account and all its data to be deleted{{if .Contact}} by writing to <a href="mailto:{{.Contact}}">{{.Contact}}</a>{{else}} by asking the person who runs this Kosh{{end}}. It's removed within 30 days.</li>
</ul>

<p class="muted"><a href="/">Back to Kosh</a></p>
</body>
</html>
`))

func servePrivacy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	privacyPage.Execute(w, struct{ Contact string }{os.Getenv("CONTACT_EMAIL")})
}
