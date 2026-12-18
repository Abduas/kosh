package main

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Agents and Work: a few named tools that take names and rupees for what
// people say most ("add domain client.com for Ahmed, I charge 1500 a year",
// "Ahmed paid the AMC"), and kosh_api for the rest of /api/work.

func init() {
	koshRoutes = append(koshRoutes,
		koshRoute{"GET /api/work", func(a *api) authedHandler { return a.listWork }},
		koshRoute{"POST /api/work/lookup", func(a *api) authedHandler { return a.lookupDomain }},
	)
	koshRoutes = append(koshRoutes, workRoutes...)

	itemKindNames := make([]string, 0, len(itemKinds))
	for _, k := range []string{"domain", "hosting", "ssl", "email", "server", "app_store", "software", "other"} {
		itemKindNames = append(itemKindNames, k)
	}

	agentTools = append(agentTools,
		agentTool{
			name:    "work_status",
			section: secWork,
			description: "Their client work: clients, projects, everything that renews (domains, hosting, SSL, email…) with expiry dates, which account each is under, " +
				"AMCs, and bills (open ones first). Use it before changing anything in Work.",
			params: []toolParam{{name: "client", kind: "string", about: "Only this client (name or id)"}},
			run:    toolWorkStatus,
		},
		agentTool{
			name:        "add_client",
			section:     secWork,
			description: "Add a client they do work for.",
			write:       true,
			params: []toolParam{
				{name: "name", kind: "string", about: "Person or business name", required: true},
				{name: "company", kind: "string", about: "Company, if different"},
				{name: "phone", kind: "string", about: "WhatsApp number, for payment requests"},
				{name: "email", kind: "string", about: "Email"},
				{name: "note", kind: "string", about: "Anything to remember"},
			},
			run: toolAddClient,
		},
		agentTool{
			name:        "add_project",
			section:     secWork,
			description: "Add a project (a website or app) for a client, or their own with no client.",
			write:       true,
			params: []toolParam{
				{name: "name", kind: "string", about: "Project name", required: true},
				{name: "client", kind: "string", about: "Client name or id; leave out for their own project"},
				{name: "url", kind: "string", about: "Live link"},
				{name: "status", kind: "string", about: "Where it is (live when left out)", enum: []string{"building", "live", "paused", "handed_over", "closed"}},
			},
			run: toolAddProject,
		},
		agentTool{
			name:    "add_renewal",
			section: secWork,
			description: "Track something that renews: a domain, hosting, SSL, email, server, app store account or software. A domain's registrar and expiry are " +
				"looked up from its registry automatically, so expires_on can be left out for domains. Each item is billed on its own, so a site's domain and hosting are two items.",
			write: true,
			params: []toolParam{
				{name: "kind", kind: "string", about: "What it is", required: true, enum: itemKindNames},
				{name: "name", kind: "string", about: "The domain (client.com) or a name like 'Hostinger Business'", required: true},
				{name: "client", kind: "string", about: "Client it's for (name or id)"},
				{name: "project", kind: "string", about: "Project it's for (name or id)"},
				{name: "provider", kind: "string", about: "Who it's bought from: GoDaddy, Hostinger…"},
				{name: "expires_on", kind: "string", about: "YYYY-MM-DD"},
				{name: "auto_renew", kind: "boolean", about: "Renews by itself"},
				{name: "every_months", kind: "number", about: "Renewal cycle in months (12 when left out)"},
				{name: "cost", kind: "number", about: "What a renewal costs them, rupees"},
				{name: "billing", kind: "string", about: "mine: they pay, nobody is billed; bill: they pay, then bill the client `charge`; client: the client pays the provider; amc: covered by the client's AMC",
					enum: []string{"mine", "bill", "client", "amc"}},
				{name: "charge", kind: "number", about: "What they charge the client per renewal, rupees (billing=bill)"},
				{name: "collect_days", kind: "number", about: "Bill the client this many days before it expires (30 when left out)"},
			},
			run: toolAddRenewal,
		},
		agentTool{
			name:        "renew_item",
			section:     secWork,
			alsoNeeds:   map[string]string{"paid_from": secMoney},
			description: "Record that something was renewed: its new expiry and what it cost, optionally as an expense from an account.",
			write:       true,
			params: []toolParam{
				{name: "item", kind: "string", about: "The domain or item name, or id", required: true},
				{name: "new_expiry", kind: "string", about: "YYYY-MM-DD; one cycle on when left out"},
				{name: "amount", kind: "number", about: "What it cost, rupees (its usual cost when left out)"},
				{name: "paid_from", kind: "string", about: "Account paid from; leave out to not record an expense"},
				{name: "date", kind: "string", about: "Paid on, YYYY-MM-DD (today when left out)"},
			},
			run: toolRenewItem,
		},
		agentTool{
			name:        "add_amc",
			section:     secWork,
			description: "Add an AMC, retainer or any recurring charge to a client. Kosh makes a bill for each cycle a month ahead and reminds them to collect.",
			write:       true,
			params: []toolParam{
				{name: "client", kind: "string", about: "Client name or id", required: true},
				{name: "amount", kind: "number", about: "Rupees per cycle, before GST", required: true},
				{name: "next_bill_on", kind: "string", about: "When the next payment is due, YYYY-MM-DD", required: true},
				{name: "title", kind: "string", about: "Like 'Website AMC' (AMC when left out)"},
				{name: "every_months", kind: "number", about: "12 for yearly (default), 1 monthly, 3 quarterly"},
				{name: "project", kind: "string", about: "Project it covers (name or id)"},
			},
			run: toolAddAMC,
		},
		agentTool{
			name:        "add_bill",
			section:     secWork,
			description: "Bill a client for one-off work (a new page, a fix, the balance of a website build).",
			write:       true,
			params: []toolParam{
				{name: "client", kind: "string", about: "Client name or id", required: true},
				{name: "title", kind: "string", about: "What it's for", required: true},
				{name: "amount", kind: "number", about: "Rupees, before GST", required: true},
				{name: "due_on", kind: "string", about: "YYYY-MM-DD (today when left out)"},
			},
			run: toolAddBill,
		},
		agentTool{
			name:        "mark_bill_paid",
			section:     secWork,
			alsoNeeds:   map[string]string{"paid_into": secMoney},
			description: "Mark a client's bill paid. With paid_into it's also recorded as income in that account.",
			write:       true,
			params: []toolParam{
				{name: "bill", kind: "string", about: "Bill id, or words from its title (the client's only open bill when left out)"},
				{name: "client", kind: "string", about: "Client name or id"},
				{name: "paid_into", kind: "string", about: "Account it came into; leave out to only mark it paid"},
				{name: "amount", kind: "number", about: "Rupees received (the bill with GST when left out)"},
				{name: "date", kind: "string", about: "YYYY-MM-DD (today when left out)"},
			},
			run: toolMarkBillPaid,
		},
	)
}

type workData struct {
	clients  []workClient
	projects []workProject
	logins   []workLogin
	items    []workItem
	plans    []workPlan
	bills    []workBill
}

func (a *api) loadWork(ctx context.Context, uid int64) (*workData, error) {
	if err := syncBills(ctx, a.db, uid, todayStr()); err != nil {
		return nil, err
	}
	d := &workData{}
	var err error
	if d.clients, err = a.loadWorkClients(ctx, uid, 0); err != nil {
		return nil, err
	}
	if d.projects, err = a.loadWorkProjects(ctx, uid, 0); err != nil {
		return nil, err
	}
	if d.logins, err = a.loadWorkLogins(ctx, uid, 0); err != nil {
		return nil, err
	}
	if d.items, err = a.loadWorkItems(ctx, uid, 0); err != nil {
		return nil, err
	}
	if d.plans, err = a.loadWorkPlans(ctx, uid, 0); err != nil {
		return nil, err
	}
	d.bills, err = a.loadWorkBills(ctx, uid, 0)
	return d, err
}

func (d *workData) client(what string) (workClient, error) {
	return pick(d.clients, what, "client", func(c workClient) int64 { return c.ID }, func(c workClient) string { return c.Name }, func(c workClient) bool { return !c.Archived })
}

func (d *workData) project(what string) (workProject, error) {
	return pick(d.projects, what, "project", func(p workProject) int64 { return p.ID }, func(p workProject) string { return p.Name }, func(workProject) bool { return true })
}

func (d *workData) item(what string) (workItem, error) {
	return pick(d.items, what, "item", func(i workItem) int64 { return i.ID }, func(i workItem) string { return i.Name }, func(i workItem) bool { return !i.Archived })
}

func (d *workData) clientName(id *int64) string {
	if id == nil {
		return ""
	}
	for _, c := range d.clients {
		if c.ID == *id {
			return c.Name
		}
	}
	return ""
}

func agentDate(args map[string]any, k string) (*string, error) {
	s := argString(args, k)
	if s == "" {
		return nil, nil
	}
	if !dateRe.MatchString(s) {
		return nil, errTool(k + " must be YYYY-MM-DD")
	}
	s = s[:10]
	return &s, nil
}

func daysUntil(date string) int {
	t, err := time.Parse(dateLayout, date)
	if err != nil {
		return 0
	}
	return int(t.Sub(reminderToday()).Hours() / 24)
}

func toolWorkStatus(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	var only *int64
	if w := argString(args, "client"); w != "" {
		cl, err := d.client(w)
		if err != nil {
			return nil, err
		}
		only = &cl.ID
	}
	match := func(id *int64) bool { return only == nil || (id != nil && *id == *only) }
	logins := map[int64]workLogin{}
	for _, l := range d.logins {
		logins[l.ID] = l
	}

	clients := []map[string]any{}
	for _, cl := range d.clients {
		if cl.Archived || !match(&cl.ID) {
			continue
		}
		clients = append(clients, map[string]any{"id": cl.ID, "name": cl.Name, "company": cl.Company, "phone": cl.Phone})
	}
	projects := []map[string]any{}
	for _, p := range d.projects {
		if match(p.ClientID) {
			projects = append(projects, map[string]any{"id": p.ID, "name": p.Name, "client": d.clientName(p.ClientID), "url": p.URL, "status": p.Status})
		}
	}
	items := []map[string]any{}
	for _, it := range d.items {
		if it.Archived || !match(it.ClientID) {
			continue
		}
		m := map[string]any{"id": it.ID, "kind": it.Kind, "name": it.Name, "client": d.clientName(it.ClientID), "provider": it.Provider,
			"autoRenew": it.AutoRenew, "billing": it.Billing, "costRupees": rupees(it.Cost)}
		if it.ExpiresOn != nil {
			m["expiresOn"], m["daysLeft"] = *it.ExpiresOn, daysUntil(*it.ExpiresOn)
		}
		if it.Billing == "bill" {
			m["chargeRupees"] = rupees(it.Charge)
		}
		if l, ok := logins[derefID(it.LoginID)]; ok {
			m["account"] = map[string]any{"provider": l.Provider, "login": l.Username, "owner": l.Owner, "passwordKeptIn": l.SavedIn}
		}
		if it.CheckNote != "" {
			m["note"] = it.CheckNote
		}
		items = append(items, m)
	}
	plans := []map[string]any{}
	for _, p := range d.plans {
		if match(&p.ClientID) {
			plans = append(plans, map[string]any{"id": p.ID, "client": d.clientName(&p.ClientID), "title": p.Title, "amountRupees": rupees(p.Amount),
				"everyMonths": p.EveryMonths, "nextBillOn": p.NextOn, "active": p.Active})
		}
	}
	bills := []map[string]any{}
	var open int64
	for _, b := range d.bills {
		if !match(&b.ClientID) || (b.Status != "open" && len(bills) >= 40) {
			continue
		}
		m := map[string]any{"id": b.ID, "client": d.clientName(&b.ClientID), "title": b.Title, "amountRupees": rupees(b.Amount),
			"gstRupees": rupees(b.Tax), "dueOn": b.DueOn, "status": b.Status}
		if b.Status == "open" {
			open += b.Amount + b.Tax
			m["daysLeft"] = daysUntil(b.DueOn)
		}
		if b.PaidOn != nil {
			m["paidOn"] = *b.PaidOn
		}
		if b.InvoiceNo != nil {
			m["invoiceNo"] = *b.InvoiceNo
		}
		bills = append(bills, m)
	}
	return map[string]any{
		"today": todayStr(), "clients": clients, "projects": projects, "renewals": items, "amcs": plans,
		"bills": bills, "toCollectRupees": rupees(open),
		"note": "Bills for AMCs and charged renewals are made by Kosh a month before they're due. Passwords are never stored in Kosh.",
	}, nil
}

var clientColors = []string{"#7C5CFF", "#0EA5E9", "#F97316", "#22C55E", "#EC4899", "#14B8A6"}

func derefID(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func toolAddClient(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	name := argString(args, "name")
	for _, x := range d.clients {
		if norm(x.Name) == norm(name) && !x.Archived {
			return nil, errTool(fmt.Sprintf("%s is already a client (id %d)", x.Name, x.ID))
		}
	}
	body := map[string]any{"name": name, "company": argString(args, "company"), "phone": argString(args, "phone"),
		"email": argString(args, "email"), "note": argString(args, "note"), "color": clientColors[len(d.clients)%len(clientColors)]}
	var made workClient
	if err := a.call(ctx, a.createWorkClient, "POST", "/api/work/clients", c.uid, body, 0, &made); err != nil {
		return nil, err
	}
	return map[string]any{"added": made.Name, "id": made.ID}, nil
}

func toolAddProject(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"name": argString(args, "name"), "url": argString(args, "url"), "status": argString(args, "status")}
	if w := argString(args, "client"); w != "" {
		cl, err := d.client(w)
		if err != nil {
			return nil, err
		}
		body["clientId"] = cl.ID
	}
	var made workProject
	if err := a.call(ctx, a.createWorkProject, "POST", "/api/work/projects", c.uid, body, 0, &made); err != nil {
		return nil, err
	}
	return map[string]any{"added": made.Name, "id": made.ID}, nil
}

func toolAddRenewal(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	kind := argString(args, "kind")
	body := map[string]any{"kind": kind, "name": argString(args, "name"), "provider": argString(args, "provider"),
		"autoRenew": argBool(args, "auto_renew"), "billing": argString(args, "billing"), "lookup": kind == "domain"}
	if w := argString(args, "client"); w != "" {
		cl, err := d.client(w)
		if err != nil {
			return nil, err
		}
		body["clientId"] = cl.ID
	}
	if w := argString(args, "project"); w != "" {
		p, err := d.project(w)
		if err != nil {
			return nil, err
		}
		body["projectId"] = p.ID
	}
	if exp, err := agentDate(args, "expires_on"); err != nil {
		return nil, err
	} else if exp != nil {
		body["expiresOn"] = *exp
	}
	for k, field := range map[string]string{"every_months": "everyMonths", "collect_days": "collectDays"} {
		if n, ok := argNumber(args, k); ok {
			body[field] = int64(n)
		}
	}
	for k, field := range map[string]string{"cost": "cost", "charge": "charge"} {
		v, err := paise(args, k)
		if err != nil {
			return nil, err
		}
		body[field] = v
	}
	var made workItem
	if err := a.call(ctx, a.createWorkItem, "POST", "/api/work/items", c.uid, body, 0, &made); err != nil {
		return nil, err
	}
	out := map[string]any{"added": made.Name, "id": made.ID, "kind": made.Kind, "provider": made.Provider}
	if made.ExpiresOn != nil {
		out["expiresOn"] = *made.ExpiresOn
	} else {
		out["expiresOn"] = "unknown: ask them, then set it with kosh_api PATCH /api/work/items/" + fmt.Sprint(made.ID)
	}
	if made.CheckNote != "" {
		out["lookup"] = made.CheckNote
	}
	return out, nil
}

func toolRenewItem(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	it, err := d.item(argString(args, "item"))
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if exp, err := agentDate(args, "new_expiry"); err != nil {
		return nil, err
	} else if exp != nil {
		body["expiresOn"] = *exp
	}
	if date, err := agentDate(args, "date"); err != nil {
		return nil, err
	} else if date != nil {
		body["date"] = *date
	}
	if _, ok := argNumber(args, "amount"); ok {
		v, err := paise(args, "amount")
		if err != nil {
			return nil, err
		}
		body["amount"] = v
	}
	if w := argString(args, "paid_from"); w != "" {
		l, err := a.lookups(ctx, c.uid)
		if err != nil {
			return nil, err
		}
		acc, err := l.account(w)
		if err != nil {
			return nil, err
		}
		body["accountId"] = acc.ID
	}
	var made workItem
	if err := a.call(ctx, a.renewWorkItem, "POST", "/api/work/items/{id}/renew", c.uid, body, it.ID, &made); err != nil {
		return nil, err
	}
	return map[string]any{"renewed": made.Name, "expiresOn": made.ExpiresOn}, nil
}

func toolAddAMC(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	cl, err := d.client(argString(args, "client"))
	if err != nil {
		return nil, err
	}
	amount, err := paise(args, "amount")
	if err != nil {
		return nil, err
	}
	next, err := agentDate(args, "next_bill_on")
	if err != nil {
		return nil, err
	}
	if next == nil {
		return nil, errTool("say when the next payment is due (next_bill_on)")
	}
	body := map[string]any{"clientId": cl.ID, "amount": amount, "nextOn": *next, "title": argString(args, "title")}
	if n, ok := argNumber(args, "every_months"); ok {
		body["everyMonths"] = int64(n)
	}
	if w := argString(args, "project"); w != "" {
		p, err := d.project(w)
		if err != nil {
			return nil, err
		}
		body["projectId"] = p.ID
	}
	var made workPlan
	if err := a.call(ctx, a.createWorkPlan, "POST", "/api/work/plans", c.uid, body, 0, &made); err != nil {
		return nil, err
	}
	return map[string]any{"added": made.Title, "client": cl.Name, "id": made.ID, "nextBillOn": made.NextOn, "everyMonths": made.EveryMonths}, nil
}

func toolAddBill(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	cl, err := d.client(argString(args, "client"))
	if err != nil {
		return nil, err
	}
	amount, err := paise(args, "amount")
	if err != nil {
		return nil, err
	}
	body := map[string]any{"clientId": cl.ID, "title": argString(args, "title"), "amount": amount}
	if due, err := agentDate(args, "due_on"); err != nil {
		return nil, err
	} else if due != nil {
		body["dueOn"] = *due
	}
	var made workBill
	if err := a.call(ctx, a.createWorkBill, "POST", "/api/work/bills", c.uid, body, 0, &made); err != nil {
		return nil, err
	}
	return map[string]any{"added": made.Title, "client": cl.Name, "id": made.ID, "amountRupees": rupees(made.Amount), "gstRupees": rupees(made.Tax), "dueOn": made.DueOn}, nil
}

func toolMarkBillPaid(ctx context.Context, a *api, c agentCaller, args map[string]any) (any, error) {
	d, err := a.loadWork(ctx, c.uid)
	if err != nil {
		return nil, err
	}
	var open []workBill
	var clientID *int64
	if w := argString(args, "client"); w != "" {
		cl, err := d.client(w)
		if err != nil {
			return nil, err
		}
		clientID = &cl.ID
	}
	for _, b := range d.bills {
		if b.Status == "open" && (clientID == nil || b.ClientID == *clientID) {
			open = append(open, b)
		}
	}
	label := func(b workBill) string { return d.clientName(&b.ClientID) + ": " + b.Title }
	var bill workBill
	if w := argString(args, "bill"); w != "" {
		if bill, err = pick(open, w, "open bill", func(b workBill) int64 { return b.ID }, label, func(workBill) bool { return true }); err != nil {
			return nil, err
		}
	} else if len(open) == 1 {
		bill = open[0]
	} else if len(open) == 0 {
		return nil, errTool("no open bills" + map[bool]string{true: " for that client", false: ""}[clientID != nil])
	} else {
		names := make([]string, len(open))
		for i, b := range open {
			names[i] = fmt.Sprintf("%d (%s, %s)", b.ID, label(b), moneyText(b.Amount+b.Tax))
		}
		return nil, errTool("say which bill: " + strings.Join(names, "; "))
	}
	body := map[string]any{}
	if date, err := agentDate(args, "date"); err != nil {
		return nil, err
	} else if date != nil {
		body["date"] = *date
	}
	if _, ok := argNumber(args, "amount"); ok {
		v, err := paise(args, "amount")
		if err != nil {
			return nil, err
		}
		body["amount"] = v
	}
	if w := argString(args, "paid_into"); w != "" {
		l, err := a.lookups(ctx, c.uid)
		if err != nil {
			return nil, err
		}
		acc, err := l.account(w)
		if err != nil {
			return nil, err
		}
		body["accountId"] = acc.ID
	}
	var paid workBill
	if err := a.call(ctx, a.payWorkBill, "POST", "/api/work/bills/{id}/pay", c.uid, body, bill.ID, &paid); err != nil {
		return nil, err
	}
	if paid.TransactionID != nil {
		a.markAgent(ctx, c, *paid.TransactionID)
	}
	return map[string]any{"paid": label(paid), "on": paid.PaidOn, "recordedAsIncome": paid.TransactionID != nil}, nil
}
