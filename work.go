package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Work: freelance and client work. Clients, their projects, the accounts
// things are registered under (never passwords), everything that renews
// (domains, hosting, SSL, email…), AMCs, and the bills that come of them.
//
// A renewable item is billed on its own schedule: a domain bought in 2024
// and hosting bought in 2025 for the same site each have their own expiry,
// cost and charge. Bills are made ahead of time (work_bills.go) so the client
// pays before you have to: a domain billed 30 days before it expires.
//
// Paying links into Money as in vehicles.go: a bill marked paid into an
// account is income there, a renewal paid from an account is an expense.

type workClient struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Company   string `json:"company"`
	Phone     string `json:"phone"`
	Email     string `json:"email"`
	Address   string `json:"address"`
	Note      string `json:"note"`
	Color     string `json:"color"`
	Archived  bool   `json:"archived"`
	CreatedAt string `json:"createdAt"`
}

type workProject struct {
	ID        int64   `json:"id"`
	ClientID  *int64  `json:"clientId"`
	Name      string  `json:"name"`
	URL       string  `json:"url"`
	Status    string  `json:"status"`
	StartedOn *string `json:"startedOn"`
	Note      string  `json:"note"`
	CreatedAt string  `json:"createdAt"`
}

type workLogin struct {
	ID        int64  `json:"id"`
	Provider  string `json:"provider"`
	Username  string `json:"username"`
	Owner     string `json:"owner"`
	ClientID  *int64 `json:"clientId"`
	SavedIn   string `json:"savedIn"`
	TwoFactor bool   `json:"twoFactor"`
	Note      string `json:"note"`
	CreatedAt string `json:"createdAt"`
}

type workItem struct {
	ID           int64    `json:"id"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	ProjectID    *int64   `json:"projectId"`
	ClientID     *int64   `json:"clientId"`
	Provider     string   `json:"provider"`
	LoginID      *int64   `json:"loginId"`
	ExpiresOn    *string  `json:"expiresOn"`
	AutoRenew    bool     `json:"autoRenew"`
	EveryMonths  int64    `json:"everyMonths"`
	Cost         int64    `json:"cost"`
	Billing      string   `json:"billing"`
	Charge       int64    `json:"charge"`
	CollectDays  int64    `json:"collectDays"`
	CheckedAt    *string  `json:"checkedAt"`
	CheckNote    string   `json:"checkNote"`
	Registrar    string   `json:"registrar"`
	Nameservers  []string `json:"nameservers"`
	DomainStatus []string `json:"domainStatus"`
	RegisteredOn *string  `json:"registeredOn"`
	Note         string   `json:"note"`
	Archived     bool     `json:"archived"`
	CreatedAt    string   `json:"createdAt"`
	UpdatedAt    string   `json:"updatedAt"`
}

type workRenewal struct {
	ID            int64   `json:"id"`
	ItemID        int64   `json:"itemId"`
	RenewedOn     string  `json:"renewedOn"`
	FromDate      *string `json:"fromDate"`
	ToDate        string  `json:"toDate"`
	Amount        int64   `json:"amount"`
	TransactionID *int64  `json:"transactionId"`
	AccountID     *int64  `json:"accountId"`
	Source        string  `json:"source"`
}

type workPlan struct {
	ID          int64  `json:"id"`
	ClientID    int64  `json:"clientId"`
	ProjectID   *int64 `json:"projectId"`
	Title       string `json:"title"`
	Amount      int64  `json:"amount"`
	EveryMonths int64  `json:"everyMonths"`
	NextOn      string `json:"nextOn"`
	Active      bool   `json:"active"`
	Note        string `json:"note"`
	CreatedAt   string `json:"createdAt"`
}

type workBill struct {
	ID            int64   `json:"id"`
	ClientID      int64   `json:"clientId"`
	ProjectID     *int64  `json:"projectId"`
	Source        string  `json:"source"`
	SourceID      *int64  `json:"sourceId"`
	Period        string  `json:"period"`
	Title         string  `json:"title"`
	Amount        int64   `json:"amount"`
	Tax           int64   `json:"tax"`
	DueOn         string  `json:"dueOn"`
	Status        string  `json:"status"`
	RequestedOn   *string `json:"requestedOn"`
	PaidOn        *string `json:"paidOn"`
	TransactionID *int64  `json:"transactionId"`
	AccountID     *int64  `json:"accountId"`
	Note          string  `json:"note"`
	InvoiceNo     *string `json:"invoiceNo"`  // set the first time an invoice is made
	InvoicedOn    *string `json:"invoicedOn"` // the invoice's date
	CreatedAt     string  `json:"createdAt"`
}

var (
	projectStatuses = map[string]bool{"building": true, "live": true, "paused": true, "handed_over": true, "closed": true}
	itemKinds       = map[string]string{
		"domain": "Domain", "hosting": "Hosting", "ssl": "SSL certificate", "email": "Email", "server": "Server",
		"app_store": "App store account", "software": "Software", "other": "Renewal",
	}
	billingKinds = map[string]bool{"mine": true, "bill": true, "client": true, "amc": true}
	phoneRe      = regexp.MustCompile(`^\+?[0-9][0-9 \-]{5,18}$`)
	gstinRe      = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)
)

// ---- Checks shared by the forms ----

func cleanPhone(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !phoneRe.MatchString(s) {
		return "", errValidation("That phone number doesn't look right")
	}
	return s, nil
}

func cleanEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 120 {
		return "", errValidation("That email doesn't look right")
	}
	return s, nil
}

// cleanURL accepts "client.com" or "https://client.com/shop"; only web links.
func cleanURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(s) > 300 || u.User != nil {
		return "", errValidation("That link doesn't look right")
	}
	return u.String(), nil
}

func checkMoney(v int64, field string) error {
	if v < 0 || v > maxAmount {
		return errValidation(field + " doesn't look right")
	}
	return nil
}

func checkMonths(v int64) error {
	if v < 1 || v > 120 {
		return errValidation("Pick how often it repeats")
	}
	return nil
}

// addMonthsClamped moves a date by whole months, keeping it in the month it
// lands in: 31 Jan + 1 month is 28 Feb, not 3 Mar.
func addMonthsClamped(date string, months int64) string {
	t, err := time.Parse(dateLayout, date)
	if err != nil {
		return date
	}
	first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, int(months), 0)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1).Format(dateLayout)
}

func addDays(date string, days int) string {
	t, err := time.Parse(dateLayout, date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, days).Format(dateLayout)
}

func todayStr() string { return reminderToday().Format(dateLayout) }

// refs checks that every id given belongs to uid. Tables are never user input.
func (a *api) refs(ctx context.Context, uid int64, checks ...ref) error {
	for _, c := range checks {
		if c.id == nil {
			continue
		}
		ok, err := a.owned(ctx, c.table, *c.id, uid)
		if err != nil {
			return err
		}
		if !ok {
			return errValidation("Pick a " + c.what)
		}
	}
	return nil
}

type ref struct {
	table string
	id    *int64
	what  string
}

// ---- Loading ----

func scanAll[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (a *api) loadWorkClients(ctx context.Context, uid, onlyID int64) ([]workClient, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id, name, company, phone, email, address, note, color, archived, created_at FROM work_clients
		WHERE user_id = ? AND (? = 0 OR id = ?) ORDER BY archived, name COLLATE NOCASE, id`, uid, onlyID, onlyID)
	return scanAll(rows, err, func(r *sql.Rows) (c workClient, err error) {
		err = r.Scan(&c.ID, &c.Name, &c.Company, &c.Phone, &c.Email, &c.Address, &c.Note, &c.Color, &c.Archived, &c.CreatedAt)
		return
	})
}

func (a *api) loadWorkProjects(ctx context.Context, uid, onlyID int64) ([]workProject, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id, client_id, name, url, status, started_on, note, created_at FROM work_projects
		WHERE user_id = ? AND (? = 0 OR id = ?) ORDER BY status = 'closed', name COLLATE NOCASE, id`, uid, onlyID, onlyID)
	return scanAll(rows, err, func(r *sql.Rows) (p workProject, err error) {
		err = r.Scan(&p.ID, &p.ClientID, &p.Name, &p.URL, &p.Status, &p.StartedOn, &p.Note, &p.CreatedAt)
		return
	})
}

func (a *api) loadWorkLogins(ctx context.Context, uid, onlyID int64) ([]workLogin, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id, provider, username, owner, client_id, saved_in, two_factor, note, created_at FROM work_logins
		WHERE user_id = ? AND (? = 0 OR id = ?) ORDER BY provider COLLATE NOCASE, username, id`, uid, onlyID, onlyID)
	return scanAll(rows, err, func(r *sql.Rows) (l workLogin, err error) {
		err = r.Scan(&l.ID, &l.Provider, &l.Username, &l.Owner, &l.ClientID, &l.SavedIn, &l.TwoFactor, &l.Note, &l.CreatedAt)
		return
	})
}

func splitList(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

const workItemColumns = `id, kind, name, project_id, client_id, provider, login_id, expires_on, auto_renew, every_months, cost, billing, charge, collect_days,
	checked_at, check_note, registrar, nameservers, domain_status, registered_on, note, archived, created_at, updated_at`

func scanWorkItem(r interface{ Scan(...any) error }) (it workItem, err error) {
	var ns, st string
	err = r.Scan(&it.ID, &it.Kind, &it.Name, &it.ProjectID, &it.ClientID, &it.Provider, &it.LoginID, &it.ExpiresOn, &it.AutoRenew, &it.EveryMonths,
		&it.Cost, &it.Billing, &it.Charge, &it.CollectDays, &it.CheckedAt, &it.CheckNote, &it.Registrar, &ns, &st, &it.RegisteredOn,
		&it.Note, &it.Archived, &it.CreatedAt, &it.UpdatedAt)
	it.Nameservers, it.DomainStatus = splitList(ns), splitList(st)
	return
}

func (a *api) loadWorkItems(ctx context.Context, uid, onlyID int64) ([]workItem, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT `+workItemColumns+` FROM work_items
		WHERE user_id = ? AND (? = 0 OR id = ?) ORDER BY archived, expires_on IS NULL, expires_on, id`, uid, onlyID, onlyID)
	return scanAll(rows, err, func(r *sql.Rows) (workItem, error) { return scanWorkItem(r) })
}

func (a *api) loadWorkRenewals(ctx context.Context, uid int64) ([]workRenewal, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT w.id, w.item_id, w.renewed_on, w.from_date, w.to_date, w.amount, w.transaction_id, t.account_id, w.source
		FROM work_renewals w LEFT JOIN transactions t ON t.id = w.transaction_id
		WHERE w.user_id = ? ORDER BY w.to_date DESC, w.id DESC`, uid)
	return scanAll(rows, err, func(r *sql.Rows) (x workRenewal, err error) {
		err = r.Scan(&x.ID, &x.ItemID, &x.RenewedOn, &x.FromDate, &x.ToDate, &x.Amount, &x.TransactionID, &x.AccountID, &x.Source)
		return
	})
}

func (a *api) loadWorkPlans(ctx context.Context, uid, onlyID int64) ([]workPlan, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id, client_id, project_id, title, amount, every_months, next_on, active, note, created_at FROM work_plans
		WHERE user_id = ? AND (? = 0 OR id = ?) ORDER BY active DESC, next_on, id`, uid, onlyID, onlyID)
	return scanAll(rows, err, func(r *sql.Rows) (p workPlan, err error) {
		err = r.Scan(&p.ID, &p.ClientID, &p.ProjectID, &p.Title, &p.Amount, &p.EveryMonths, &p.NextOn, &p.Active, &p.Note, &p.CreatedAt)
		return
	})
}

func (a *api) loadWorkBills(ctx context.Context, uid, onlyID int64) ([]workBill, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT b.id, b.client_id, b.project_id, b.source, b.source_id, b.period, b.title, b.amount, b.tax, b.due_on, b.status,
		b.requested_on, b.paid_on, b.transaction_id, t.account_id, b.note, b.invoice_no, b.invoiced_on, b.created_at
		FROM work_bills b LEFT JOIN transactions t ON t.id = b.transaction_id
		WHERE b.user_id = ? AND (? = 0 OR b.id = ?) ORDER BY b.status != 'open', b.due_on, b.id`, uid, onlyID, onlyID)
	return scanAll(rows, err, func(r *sql.Rows) (b workBill, err error) {
		err = r.Scan(&b.ID, &b.ClientID, &b.ProjectID, &b.Source, &b.SourceID, &b.Period, &b.Title, &b.Amount, &b.Tax, &b.DueOn, &b.Status,
			&b.RequestedOn, &b.PaidOn, &b.TransactionID, &b.AccountID, &b.Note, &b.InvoiceNo, &b.InvoicedOn, &b.CreatedAt)
		return
	})
}

// listWork returns all of it at once: it's small, and the screens work out
// what's due from everything. Bills that have come due are made first.
func (a *api) listWork(w http.ResponseWriter, r *http.Request, uid int64) {
	ctx := r.Context()
	if err := syncBills(ctx, a.db, uid, todayStr()); err != nil {
		serverError(w, err)
		return
	}
	out := map[string]any{"today": todayStr()}
	var err error
	if out["clients"], err = a.loadWorkClients(ctx, uid, 0); err == nil {
		if out["projects"], err = a.loadWorkProjects(ctx, uid, 0); err == nil {
			if out["logins"], err = a.loadWorkLogins(ctx, uid, 0); err == nil {
				if out["items"], err = a.loadWorkItems(ctx, uid, 0); err == nil {
					if out["renewals"], err = a.loadWorkRenewals(ctx, uid); err == nil {
						if out["plans"], err = a.loadWorkPlans(ctx, uid, 0); err == nil {
							out["bills"], err = a.loadWorkBills(ctx, uid, 0)
						}
					}
				}
			}
		}
	}
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// respondOne sends back the row just saved, or 404 when it isn't uid's.
func respondOne[T any](w http.ResponseWriter, list []T, err error, status int) {
	if err != nil {
		serverError(w, err)
		return
	}
	if len(list) == 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, status, list[0])
}

// deleteWork removes one of uid's rows from table (never user input).
func (a *api) deleteWork(table string) authedHandler {
	return func(w http.ResponseWriter, r *http.Request, uid int64) {
		id, ok := pathID(r)
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		res, err := a.db.ExecContext(r.Context(), `DELETE FROM `+table+` WHERE id = ? AND user_id = ?`, id, uid)
		if err != nil {
			serverError(w, err)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---- Clients ----

type workClientInput struct {
	Name     *string `json:"name"`
	Company  *string `json:"company"`
	Phone    *string `json:"phone"`
	Email    *string `json:"email"`
	Address  *string `json:"address"` // for invoices
	Note     *string `json:"note"`
	Color    *string `json:"color"`
	Archived *bool   `json:"archived"`
}

func (in workClientInput) apply(c *workClient) (err error) {
	if in.Name != nil {
		c.Name = *in.Name
	}
	if c.Name, err = cleanName(c.Name, "Name", 60); err != nil {
		return
	}
	if in.Company != nil {
		if c.Company, err = cleanText(*in.Company, "Company", 80); err != nil {
			return
		}
	}
	if in.Phone != nil {
		if c.Phone, err = cleanPhone(*in.Phone); err != nil {
			return
		}
	}
	if in.Email != nil {
		if c.Email, err = cleanEmail(*in.Email); err != nil {
			return
		}
	}
	if in.Address != nil {
		if c.Address, err = cleanText(*in.Address, "Address", 300); err != nil {
			return
		}
	}
	if in.Note != nil {
		if c.Note, err = cleanText(*in.Note, "Note", 1000); err != nil {
			return
		}
	}
	if in.Color != nil {
		c.Color = *in.Color
	}
	if err = checkColor(c.Color); err != nil {
		return
	}
	if in.Archived != nil {
		c.Archived = *in.Archived
	}
	return nil
}

func (a *api) createWorkClient(w http.ResponseWriter, r *http.Request, uid int64) {
	var in workClientInput
	if !readJSON(w, r, &in) {
		return
	}
	var c workClient
	if err := in.apply(&c); err != nil {
		respondErr(w, err)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO work_clients (user_id, name, company, phone, email, address, note, color, archived) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		uid, c.Name, c.Company, c.Phone, c.Email, c.Address, c.Note, c.Color, c.Archived)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	list, err := a.loadWorkClients(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusCreated)
}

func (a *api) updateWorkClient(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in workClientInput
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	list, err := a.loadWorkClients(r.Context(), uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	c := list[0]
	if err := in.apply(&c); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE work_clients SET name = ?, company = ?, phone = ?, email = ?, address = ?, note = ?, color = ?, archived = ? WHERE id = ? AND user_id = ?`,
		c.Name, c.Company, c.Phone, c.Email, c.Address, c.Note, c.Color, c.Archived, id, uid); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkClients(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// ---- Projects ----

type workProjectInput struct {
	ClientID  optID   `json:"clientId"`
	Name      *string `json:"name"`
	URL       *string `json:"url"`
	Status    *string `json:"status"`
	StartedOn *string `json:"startedOn"`
	Note      *string `json:"note"`
}

func (in workProjectInput) apply(p *workProject) (err error) {
	if in.ClientID.Set {
		p.ClientID = in.ClientID.V
	}
	if in.Name != nil {
		p.Name = *in.Name
	}
	if p.Name, err = cleanName(p.Name, "Name", 80); err != nil {
		return
	}
	if in.URL != nil {
		if p.URL, err = cleanURL(*in.URL); err != nil {
			return
		}
	}
	if in.Status != nil {
		p.Status = *in.Status
	}
	if p.Status == "" {
		p.Status = "live"
	}
	if !projectStatuses[p.Status] {
		return errValidation("Pick where the project is")
	}
	if in.StartedOn != nil {
		if p.StartedOn, err = optDate(in.StartedOn, "start date"); err != nil {
			return
		}
	}
	if in.Note != nil {
		if p.Note, err = cleanText(*in.Note, "Note", 1000); err != nil {
			return
		}
	}
	return nil
}

func (a *api) createWorkProject(w http.ResponseWriter, r *http.Request, uid int64) {
	var in workProjectInput
	if !readJSON(w, r, &in) {
		return
	}
	var p workProject
	if err := in.apply(&p); err != nil {
		respondErr(w, err)
		return
	}
	if err := a.refs(r.Context(), uid, ref{"work_clients", p.ClientID, "client"}); err != nil {
		respondErr(w, err)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO work_projects (user_id, client_id, name, url, status, started_on, note) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		uid, p.ClientID, p.Name, p.URL, p.Status, p.StartedOn, p.Note)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	list, err := a.loadWorkProjects(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusCreated)
}

func (a *api) updateWorkProject(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in workProjectInput
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	list, err := a.loadWorkProjects(r.Context(), uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	p := list[0]
	if err := in.apply(&p); err != nil {
		respondErr(w, err)
		return
	}
	if err := a.refs(r.Context(), uid, ref{"work_clients", p.ClientID, "client"}); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE work_projects SET client_id = ?, name = ?, url = ?, status = ?, started_on = ?, note = ? WHERE id = ? AND user_id = ?`,
		p.ClientID, p.Name, p.URL, p.Status, p.StartedOn, p.Note, id, uid); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkProjects(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// ---- Logins: which account something is under ----

type workLoginInput struct {
	Provider  *string `json:"provider"`
	Username  *string `json:"username"`
	Owner     *string `json:"owner"`
	ClientID  optID   `json:"clientId"`
	SavedIn   *string `json:"savedIn"`
	TwoFactor *bool   `json:"twoFactor"`
	Note      *string `json:"note"`
}

func (in workLoginInput) apply(l *workLogin) (err error) {
	if in.Provider != nil {
		l.Provider = *in.Provider
	}
	if l.Provider, err = cleanName(l.Provider, "Provider", 60); err != nil {
		return
	}
	if in.Username != nil {
		if l.Username, err = cleanText(*in.Username, "Login", 120); err != nil {
			return
		}
	}
	if in.Owner != nil {
		l.Owner = *in.Owner
	}
	if l.Owner == "" {
		l.Owner = "me"
	}
	if l.Owner != "me" && l.Owner != "client" {
		return errValidation("Pick whose account it is")
	}
	if in.ClientID.Set {
		l.ClientID = in.ClientID.V
	}
	if in.SavedIn != nil {
		if l.SavedIn, err = cleanText(*in.SavedIn, "Where it's saved", 120); err != nil {
			return
		}
	}
	if in.TwoFactor != nil {
		l.TwoFactor = *in.TwoFactor
	}
	if in.Note != nil {
		if l.Note, err = cleanText(*in.Note, "Note", 500); err != nil {
			return
		}
	}
	return nil
}

func (a *api) createWorkLogin(w http.ResponseWriter, r *http.Request, uid int64) {
	var in workLoginInput
	if !readJSON(w, r, &in) {
		return
	}
	var l workLogin
	if err := in.apply(&l); err != nil {
		respondErr(w, err)
		return
	}
	if err := a.refs(r.Context(), uid, ref{"work_clients", l.ClientID, "client"}); err != nil {
		respondErr(w, err)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO work_logins (user_id, provider, username, owner, client_id, saved_in, two_factor, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		uid, l.Provider, l.Username, l.Owner, l.ClientID, l.SavedIn, l.TwoFactor, l.Note)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	list, err := a.loadWorkLogins(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusCreated)
}

func (a *api) updateWorkLogin(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in workLoginInput
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	list, err := a.loadWorkLogins(r.Context(), uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	l := list[0]
	if err := in.apply(&l); err != nil {
		respondErr(w, err)
		return
	}
	if err := a.refs(r.Context(), uid, ref{"work_clients", l.ClientID, "client"}); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE work_logins SET provider = ?, username = ?, owner = ?, client_id = ?, saved_in = ?, two_factor = ?, note = ? WHERE id = ? AND user_id = ?`,
		l.Provider, l.Username, l.Owner, l.ClientID, l.SavedIn, l.TwoFactor, l.Note, id, uid); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkLogins(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// ---- Things that renew ----

type workItemInput struct {
	Kind        *string `json:"kind"`
	Name        *string `json:"name"`
	ProjectID   optID   `json:"projectId"`
	ClientID    optID   `json:"clientId"`
	Provider    *string `json:"provider"`
	LoginID     optID   `json:"loginId"`
	ExpiresOn   *string `json:"expiresOn"`
	AutoRenew   *bool   `json:"autoRenew"`
	EveryMonths *int64  `json:"everyMonths"`
	Cost        *int64  `json:"cost"`
	Billing     *string `json:"billing"`
	Charge      *int64  `json:"charge"`
	CollectDays *int64  `json:"collectDays"`
	Note        *string `json:"note"`
	Archived    *bool   `json:"archived"`
	// On create: fill in the registrar and dates from the registry now.
	Lookup bool `json:"lookup"`
}

func (in workItemInput) apply(it *workItem) (err error) {
	if in.Kind != nil {
		it.Kind = *in.Kind
	}
	if _, ok := itemKinds[it.Kind]; !ok {
		return errValidation("Pick what it is")
	}
	if in.Name != nil {
		it.Name = *in.Name
	}
	if it.Kind == "domain" {
		if it.Name, err = cleanDomain(it.Name); err != nil {
			return
		}
	} else if it.Name, err = cleanName(it.Name, "Name", 80); err != nil {
		return
	}
	if in.ProjectID.Set {
		it.ProjectID = in.ProjectID.V
	}
	if in.ClientID.Set {
		it.ClientID = in.ClientID.V
	}
	if in.Provider != nil {
		if it.Provider, err = cleanText(*in.Provider, "Provider", 80); err != nil {
			return
		}
	}
	if in.LoginID.Set {
		it.LoginID = in.LoginID.V
	}
	if in.ExpiresOn != nil {
		if it.ExpiresOn, err = optDate(in.ExpiresOn, "expiry date"); err != nil {
			return
		}
	}
	if in.AutoRenew != nil {
		it.AutoRenew = *in.AutoRenew
	}
	if in.EveryMonths != nil {
		it.EveryMonths = *in.EveryMonths
	}
	if it.EveryMonths == 0 {
		it.EveryMonths = 12
	}
	if err = checkMonths(it.EveryMonths); err != nil {
		return
	}
	if in.Cost != nil {
		it.Cost = *in.Cost
	}
	if err = checkMoney(it.Cost, "What it costs"); err != nil {
		return
	}
	if in.Billing != nil {
		it.Billing = *in.Billing
	}
	if it.Billing == "" {
		it.Billing = "mine"
	}
	if !billingKinds[it.Billing] {
		return errValidation("Pick who pays for it")
	}
	if in.Charge != nil {
		it.Charge = *in.Charge
	}
	if err = checkMoney(it.Charge, "What you charge"); err != nil {
		return
	}
	if in.CollectDays != nil {
		it.CollectDays = *in.CollectDays
	} else if it.ID == 0 && it.CollectDays == 0 {
		it.CollectDays = 30
	}
	if it.CollectDays < 0 || it.CollectDays > 180 {
		return errValidation("Bill it between 0 and 180 days before")
	}
	if it.Billing == "bill" && it.Charge <= 0 {
		return errValidation("Enter what you charge the client for it")
	}
	if in.Note != nil {
		if it.Note, err = cleanText(*in.Note, "Note", 1000); err != nil {
			return
		}
	}
	if in.Archived != nil {
		it.Archived = *in.Archived
	}
	return nil
}

// settleItemRefs checks the links and fills the client in from the project.
func (a *api) settleItemRefs(ctx context.Context, uid int64, it *workItem) error {
	if err := a.refs(ctx, uid, ref{"work_projects", it.ProjectID, "project"}, ref{"work_clients", it.ClientID, "client"}, ref{"work_logins", it.LoginID, "login"}); err != nil {
		return err
	}
	if it.ClientID == nil && it.ProjectID != nil {
		var cid *int64
		if err := a.db.QueryRowContext(ctx, `SELECT client_id FROM work_projects WHERE id = ? AND user_id = ?`, *it.ProjectID, uid).Scan(&cid); err != nil {
			return err
		}
		it.ClientID = cid
	}
	if it.Billing == "bill" && it.ClientID == nil {
		return errValidation("Pick the client to bill")
	}
	return nil
}

func (a *api) createWorkItem(w http.ResponseWriter, r *http.Request, uid int64) {
	var in workItemInput
	if !readJSON(w, r, &in) {
		return
	}
	it := workItem{}
	if err := in.apply(&it); err != nil {
		respondErr(w, err)
		return
	}
	ctx := r.Context()
	if err := a.settleItemRefs(ctx, uid, &it); err != nil {
		respondErr(w, err)
		return
	}
	res, err := a.db.ExecContext(ctx, `INSERT INTO work_items (user_id, kind, name, project_id, client_id, provider, login_id, expires_on, auto_renew, every_months,
		cost, billing, charge, collect_days, note, archived) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		uid, it.Kind, it.Name, it.ProjectID, it.ClientID, it.Provider, it.LoginID, it.ExpiresOn, it.AutoRenew, it.EveryMonths,
		it.Cost, it.Billing, it.Charge, it.CollectDays, it.Note, it.Archived)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	// A domain's dates come from its registry. A failed lookup still saves
	// the domain; the note says why, and the daily check tries again.
	if in.Lookup && it.Kind == "domain" {
		key := fmt.Sprint("user:", uid)
		if domainLookups.allow(key) {
			domainLookups.fail(key)
			lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			a.checkItem(lctx, uid, id)
			cancel()
		}
	}
	list, err := a.loadWorkItems(ctx, uid, id)
	respondOne(w, list, err, http.StatusCreated)
}

func (a *api) updateWorkItem(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in workItemInput
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	ctx := r.Context()
	list, err := a.loadWorkItems(ctx, uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	it := list[0]
	before := it.ExpiresOn
	nameBefore := it.Name
	if err := in.apply(&it); err != nil {
		respondErr(w, err)
		return
	}
	if err := a.settleItemRefs(ctx, uid, &it); err != nil {
		respondErr(w, err)
		return
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	// A renamed domain is a different domain: forget what was looked up.
	resetCheck := it.Kind == "domain" && it.Name != nameBefore
	if _, err := tx.ExecContext(ctx, `UPDATE work_items SET kind = ?, name = ?, project_id = ?, client_id = ?, provider = ?, login_id = ?, expires_on = ?, auto_renew = ?,
		every_months = ?, cost = ?, billing = ?, charge = ?, collect_days = ?, note = ?, archived = ?,
		checked_at = CASE WHEN ? THEN NULL ELSE checked_at END, check_note = CASE WHEN ? THEN '' ELSE check_note END,
		updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ? AND user_id = ?`,
		it.Kind, it.Name, it.ProjectID, it.ClientID, it.Provider, it.LoginID, it.ExpiresOn, it.AutoRenew,
		it.EveryMonths, it.Cost, it.Billing, it.Charge, it.CollectDays, it.Note, it.Archived, resetCheck, resetCheck, id, uid); err != nil {
		serverError(w, err)
		return
	}
	// Correcting the date (not renewing) moves its open bill with it, so the
	// same cycle isn't billed twice.
	if err := moveOpenBill(ctx, tx, uid, it, before); err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkItems(ctx, uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// moveOpenBill re-dates the unpaid bill made for an item's old expiry.
func moveOpenBill(ctx context.Context, tx *sql.Tx, uid int64, it workItem, before *string) error {
	if before == nil || it.ExpiresOn == nil || *before == *it.ExpiresOn {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE work_bills SET period = ?, due_on = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE user_id = ? AND source = 'item' AND source_id = ? AND period = ? AND status = 'open'
		AND NOT EXISTS (SELECT 1 FROM work_bills x WHERE x.user_id = ? AND x.source = 'item' AND x.source_id = ? AND x.period = ?)`,
		*it.ExpiresOn, addDays(*it.ExpiresOn, -int(it.CollectDays)), uid, it.ID, *before, uid, it.ID, *it.ExpiresOn)
	return err
}

// renewWorkItem records a renewal: the new expiry, and what it cost, paid
// from an account (an expense in Money) or not.
func (a *api) renewWorkItem(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in struct {
		ExpiresOn *string `json:"expiresOn"` // default: a cycle after the old expiry
		Amount    *int64  `json:"amount"`    // default: its cost
		AccountID *int64  `json:"accountId"` // paid from; leave out if not tracked
		Date      *string `json:"date"`      // paid on, default today
	}
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	ctx := r.Context()
	list, err := a.loadWorkItems(ctx, uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	it := list[0]
	today := todayStr()
	from := today
	if it.ExpiresOn != nil {
		from = *it.ExpiresOn
	}
	to := addMonthsClamped(from, it.EveryMonths)
	if in.ExpiresOn != nil {
		if to, err = cleanDate(*in.ExpiresOn, "new expiry date"); err != nil {
			respondErr(w, err)
			return
		}
	}
	if it.ExpiresOn != nil && to <= *it.ExpiresOn {
		respondErr(w, errValidation("The new expiry date has to be after "+shortDate(*it.ExpiresOn)))
		return
	}
	paidOn := today
	if in.Date != nil {
		if paidOn, err = cleanDate(*in.Date, "date"); err != nil {
			respondErr(w, err)
			return
		}
	}
	amount := it.Cost
	if in.Amount != nil {
		amount = *in.Amount
	}
	if err := checkMoney(amount, "Amount"); err != nil {
		respondErr(w, err)
		return
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	var txID *int64
	if in.AccountID != nil && amount > 0 {
		t, err := a.recordMoney(ctx, tx, uid, "expense", *in.AccountID, amount, paidOn, "Renewed "+it.Name, "Domains & hosting", "🌐", "#0EA5E9")
		if err != nil {
			respondErr(w, err)
			return
		}
		txID = &t
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO work_renewals (user_id, item_id, renewed_on, from_date, to_date, amount, transaction_id, source) VALUES (?, ?, ?, ?, ?, ?, ?, 'manual')`,
		uid, id, paidOn, it.ExpiresOn, to, amount, txID); err != nil {
		serverError(w, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE work_items SET expires_on = ?, check_note = '', updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ? AND user_id = ?`, to, id, uid); err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkItems(ctx, uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// checkWorkItem looks a domain up now.
func (a *api) checkWorkItem(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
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
	if err := a.checkItem(ctx, uid, id); err != nil {
		respondErr(w, err)
		return
	}
	list, err := a.loadWorkItems(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// checkItem asks the registry about one domain and saves what it says. A
// lookup that fails is saved as the item's note, not returned as an error.
//
// A later expiry from the registry is a renewal. One that appears on or
// after the old expiry may be the registry's automatic one-year extension,
// which .com and others apply before the registrar has been paid (and can
// take back within 45 days), so it's saved with a note to confirm.
func (a *api) checkItem(ctx context.Context, uid, id int64) error {
	list, err := a.loadWorkItems(ctx, uid, id)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return sql.ErrNoRows
	}
	it := list[0]
	if it.Kind != "domain" {
		return errValidation("Only domains can be looked up")
	}
	info, lerr := rdap.lookup(ctx, it.Name)
	if lerr != nil {
		if ctx.Err() != nil {
			return ctx.Err() // out of time: not the domain's fault
		}
		note := "Couldn't check: " + lerr.Error()
		var ve errValidation
		if errors.As(lerr, &ve) {
			note = string(ve)
		}
		_, err := a.db.ExecContext(context.WithoutCancel(ctx), `UPDATE work_items SET check_note = ? WHERE id = ? AND user_id = ?`, note, id, uid)
		return err
	}
	return applyLookup(context.WithoutCancel(ctx), a.db, uid, it, info, todayStr())
}

func applyLookup(ctx context.Context, db *sql.DB, uid int64, it workItem, info domainInfo, today string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	note := ""
	expires := it.ExpiresOn
	if info.ExpiresOn != "" && (it.ExpiresOn == nil || *it.ExpiresOn != info.ExpiresOn) {
		renewed := it.CheckedAt != nil && it.ExpiresOn != nil && info.ExpiresOn > *it.ExpiresOn
		if renewed {
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_renewals (user_id, item_id, renewed_on, from_date, to_date, amount, source) VALUES (?, ?, ?, ?, ?, 0, 'lookup')`,
				uid, it.ID, today, it.ExpiresOn, info.ExpiresOn); err != nil {
				return err
			}
			if *it.ExpiresOn <= today {
				note = "The registry extended it on its expiry date, which can happen before the registrar is paid. Check it's really renewed."
			}
		} else {
			// The first lookup, or a correction: the open bill moves with it.
			moved := it
			moved.ExpiresOn = &info.ExpiresOn
			if err := moveOpenBill(ctx, tx, uid, moved, it.ExpiresOn); err != nil {
				return err
			}
		}
		expires = &info.ExpiresOn
	}
	provider := it.Provider
	if provider == "" {
		provider = info.Registrar
	}
	var registered *string
	if info.RegisteredOn != "" {
		registered = &info.RegisteredOn
	}
	_, err = tx.ExecContext(ctx, `UPDATE work_items SET expires_on = ?, provider = ?, registrar = ?, nameservers = ?, domain_status = ?, registered_on = ?,
		checked_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), check_note = ? WHERE id = ? AND user_id = ?`,
		expires, provider, info.Registrar, strings.Join(info.Nameservers, ","), strings.Join(info.Status, ","), registered, note, it.ID, uid)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ---- AMCs and other recurring charges ----

type workPlanInput struct {
	ClientID    *int64  `json:"clientId"`
	ProjectID   optID   `json:"projectId"`
	Title       *string `json:"title"`
	Amount      *int64  `json:"amount"`
	EveryMonths *int64  `json:"everyMonths"`
	NextOn      *string `json:"nextOn"`
	Active      *bool   `json:"active"`
	Note        *string `json:"note"`
}

func (in workPlanInput) apply(p *workPlan) (err error) {
	if in.ClientID != nil {
		p.ClientID = *in.ClientID
	}
	if p.ClientID == 0 {
		return errValidation("Pick the client")
	}
	if in.ProjectID.Set {
		p.ProjectID = in.ProjectID.V
	}
	if in.Title != nil {
		p.Title = *in.Title
	}
	if p.Title == "" {
		p.Title = "AMC"
	}
	if p.Title, err = cleanName(p.Title, "Title", 80); err != nil {
		return
	}
	if in.Amount != nil {
		p.Amount = *in.Amount
	}
	if p.Amount <= 0 {
		return errValidation("Enter the amount")
	}
	if err = checkMoney(p.Amount, "Amount"); err != nil {
		return
	}
	if in.EveryMonths != nil {
		p.EveryMonths = *in.EveryMonths
	}
	if p.EveryMonths == 0 {
		p.EveryMonths = 12
	}
	if err = checkMonths(p.EveryMonths); err != nil {
		return
	}
	if in.NextOn != nil {
		p.NextOn = *in.NextOn
	}
	if p.NextOn, err = cleanDate(p.NextOn, "next bill date"); err != nil {
		return
	}
	if in.Active != nil {
		p.Active = *in.Active
	}
	if in.Note != nil {
		if p.Note, err = cleanText(*in.Note, "Note", 1000); err != nil {
			return
		}
	}
	return nil
}

func (a *api) createWorkPlan(w http.ResponseWriter, r *http.Request, uid int64) {
	var in workPlanInput
	if !readJSON(w, r, &in) {
		return
	}
	p := workPlan{Active: true}
	if err := in.apply(&p); err != nil {
		respondErr(w, err)
		return
	}
	ctx := r.Context()
	if err := a.refs(ctx, uid, ref{"work_clients", &p.ClientID, "client"}, ref{"work_projects", p.ProjectID, "project"}); err != nil {
		respondErr(w, err)
		return
	}
	res, err := a.db.ExecContext(ctx, `INSERT INTO work_plans (user_id, client_id, project_id, title, amount, every_months, next_on, active, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		uid, p.ClientID, p.ProjectID, p.Title, p.Amount, p.EveryMonths, p.NextOn, p.Active, p.Note)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	list, err := a.loadWorkPlans(ctx, uid, id)
	respondOne(w, list, err, http.StatusCreated)
}

func (a *api) updateWorkPlan(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in workPlanInput
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	ctx := r.Context()
	list, err := a.loadWorkPlans(ctx, uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	p := list[0]
	if err := in.apply(&p); err != nil {
		respondErr(w, err)
		return
	}
	if err := a.refs(ctx, uid, ref{"work_clients", &p.ClientID, "client"}, ref{"work_projects", p.ProjectID, "project"}); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(ctx, `UPDATE work_plans SET client_id = ?, project_id = ?, title = ?, amount = ?, every_months = ?, next_on = ?, active = ?, note = ? WHERE id = ? AND user_id = ?`,
		p.ClientID, p.ProjectID, p.Title, p.Amount, p.EveryMonths, p.NextOn, p.Active, p.Note, id, uid); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkPlans(ctx, uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// ---- Bills ----

type workBillInput struct {
	ClientID  *int64  `json:"clientId"`
	ProjectID optID   `json:"projectId"`
	Title     *string `json:"title"`
	Amount    *int64  `json:"amount"`
	Tax       *int64  `json:"tax"` // GST; left out, it's worked out from your settings
	DueOn     *string `json:"dueOn"`
	Status    *string `json:"status"` // open or waived; paying is /pay
	Note      *string `json:"note"`
}

func (in workBillInput) apply(b *workBill) (err error) {
	if in.ClientID != nil {
		b.ClientID = *in.ClientID
	}
	if b.ClientID == 0 {
		return errValidation("Pick the client")
	}
	if in.ProjectID.Set {
		b.ProjectID = in.ProjectID.V
	}
	if in.Title != nil {
		b.Title = *in.Title
	}
	if b.Title, err = cleanName(b.Title, "What it's for", 120); err != nil {
		return
	}
	if in.Amount != nil {
		b.Amount = *in.Amount
	}
	if b.Amount <= 0 {
		return errValidation("Enter the amount")
	}
	if err = checkMoney(b.Amount, "Amount"); err != nil {
		return
	}
	if in.Tax != nil {
		b.Tax = *in.Tax
	}
	if err = checkMoney(b.Tax, "GST"); err != nil {
		return
	}
	if in.DueOn != nil {
		b.DueOn = *in.DueOn
	}
	if b.DueOn, err = cleanDate(b.DueOn, "due date"); err != nil {
		return
	}
	if in.Status != nil {
		if *in.Status != "open" && *in.Status != "waived" {
			return errValidation("Mark it paid with the Paid button")
		}
		if b.Status == "paid" {
			return errValidation("Undo the payment first")
		}
		b.Status = *in.Status
	}
	if in.Note != nil {
		if b.Note, err = cleanText(*in.Note, "Note", 1000); err != nil {
			return
		}
	}
	return nil
}

func (a *api) createWorkBill(w http.ResponseWriter, r *http.Request, uid int64) {
	var in workBillInput
	if !readJSON(w, r, &in) {
		return
	}
	b := workBill{Status: "open", DueOn: todayStr()}
	if err := in.apply(&b); err != nil {
		respondErr(w, err)
		return
	}
	ctx := r.Context()
	if err := a.refs(ctx, uid, ref{"work_clients", &b.ClientID, "client"}, ref{"work_projects", b.ProjectID, "project"}); err != nil {
		respondErr(w, err)
		return
	}
	if in.Tax == nil {
		rate, err := gstRate(ctx, a.db, uid)
		if err != nil {
			serverError(w, err)
			return
		}
		b.Tax = taxOn(b.Amount, rate)
	}
	res, err := a.db.ExecContext(ctx, `INSERT INTO work_bills (user_id, client_id, project_id, source, title, amount, tax, due_on, status, note) VALUES (?, ?, ?, 'manual', ?, ?, ?, ?, ?, ?)`,
		uid, b.ClientID, b.ProjectID, b.Title, b.Amount, b.Tax, b.DueOn, b.Status, b.Note)
	if err != nil {
		serverError(w, err)
		return
	}
	id, _ := res.LastInsertId()
	list, err := a.loadWorkBills(ctx, uid, id)
	respondOne(w, list, err, http.StatusCreated)
}

func (a *api) updateWorkBill(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in workBillInput
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	ctx := r.Context()
	list, err := a.loadWorkBills(ctx, uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	b := list[0]
	if err := in.apply(&b); err != nil {
		respondErr(w, err)
		return
	}
	if err := a.refs(ctx, uid, ref{"work_clients", &b.ClientID, "client"}, ref{"work_projects", b.ProjectID, "project"}); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := a.db.ExecContext(ctx, `UPDATE work_bills SET client_id = ?, project_id = ?, title = ?, amount = ?, tax = ?, due_on = ?, status = ?, note = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ? AND user_id = ?`,
		b.ClientID, b.ProjectID, b.Title, b.Amount, b.Tax, b.DueOn, b.Status, b.Note, id, uid); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkBills(ctx, uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// payWorkBill marks a bill paid; paid into an account, it's income in Money.
func (a *api) payWorkBill(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	var in struct {
		AccountID *int64  `json:"accountId"`
		Date      *string `json:"date"`
		Amount    *int64  `json:"amount"` // what came in; default the bill with GST
	}
	if !ok || !readJSON(w, r, &in) {
		if !ok {
			writeError(w, http.StatusNotFound, "not found")
		}
		return
	}
	ctx := r.Context()
	list, err := a.loadWorkBills(ctx, uid, id)
	if err != nil || len(list) == 0 {
		respondErr(w, cmpErr(err, sql.ErrNoRows))
		return
	}
	b := list[0]
	if b.Status == "paid" {
		respondErr(w, errValidation("This bill is already paid"))
		return
	}
	paidOn := todayStr()
	if in.Date != nil {
		if paidOn, err = cleanDate(*in.Date, "date"); err != nil {
			respondErr(w, err)
			return
		}
	}
	amount := b.Amount + b.Tax
	if in.Amount != nil {
		amount = *in.Amount
	}
	if amount <= 0 || amount > maxAmount {
		respondErr(w, errValidation("Enter what was paid"))
		return
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	var txID *int64
	if in.AccountID != nil {
		var client string
		if err := tx.QueryRowContext(ctx, `SELECT name FROM work_clients WHERE id = ? AND user_id = ?`, b.ClientID, uid).Scan(&client); err != nil {
			serverError(w, err)
			return
		}
		t, err := a.recordMoney(ctx, tx, uid, "income", *in.AccountID, amount, paidOn, b.Title+" · "+client, "Client work", "💼", "#7C5CFF")
		if err != nil {
			respondErr(w, err)
			return
		}
		txID = &t
	}
	res, err := tx.ExecContext(ctx, `UPDATE work_bills SET status = 'paid', paid_on = ?, transaction_id = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE id = ? AND user_id = ? AND status != 'paid'`, paidOn, txID, id, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		respondErr(w, errValidation("This bill is already paid"))
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	list, err = a.loadWorkBills(ctx, uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// unpayWorkBill reopens a bill marked paid by mistake, removing its income.
func (a *api) unpayWorkBill(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	var txID *int64
	if err := tx.QueryRowContext(ctx, `SELECT transaction_id FROM work_bills WHERE id = ? AND user_id = ? AND status = 'paid'`, id, uid).Scan(&txID); err != nil {
		respondErr(w, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE work_bills SET status = 'open', paid_on = NULL, transaction_id = NULL, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ? AND user_id = ?`, id, uid); err != nil {
		serverError(w, err)
		return
	}
	if txID != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE id = ? AND user_id = ?`, *txID, uid); err != nil {
			serverError(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	list, err := a.loadWorkBills(ctx, uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// requestedWorkBill notes that you asked the client for it today.
func (a *api) requestedWorkBill(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE work_bills SET requested_on = ? WHERE id = ? AND user_id = ?`, todayStr(), id, uid); err != nil {
		serverError(w, err)
		return
	}
	list, err := a.loadWorkBills(r.Context(), uid, id)
	respondOne(w, list, err, http.StatusOK)
}

// ---- Money ----

// ensureCategoryKind finds your category of kind with this name, or adds it.
func ensureCategoryKind(ctx context.Context, tx queryExecer, uid int64, kind, name, icon, color string) (int64, error) {
	if kind == "expense" {
		return ensureCategory(ctx, tx, uid, name, icon, color)
	}
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM categories WHERE user_id = ? AND kind = ? AND name = ? COLLATE NOCASE ORDER BY archived, id LIMIT 1`, uid, kind, name).Scan(&id)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO categories (user_id, kind, name, icon, color, sort_order)
		VALUES (?, ?, ?, ?, ?, (SELECT COALESCE(MAX(sort_order), -1) + 1 FROM categories WHERE user_id = ? AND kind = ?))`, uid, kind, name, icon, color, uid, kind)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// recordMoney adds an income or expense to Money and returns its id.
func (a *api) recordMoney(ctx context.Context, tx *sql.Tx, uid int64, kind string, accountID, amount int64, date, note, category, icon, color string) (int64, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE id = ? AND user_id = ?`, accountID, uid).Scan(&n); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, errValidation("Pick an account")
	}
	if amount <= 0 || amount > maxAmount {
		return 0, errValidation("Enter the amount")
	}
	if utf8.RuneCountInString(note) > 280 {
		note = string([]rune(note)[:280])
	}
	cat, err := ensureCategoryKind(ctx, tx, uid, kind, category, icon, color)
	if err != nil {
		return 0, err
	}
	at := date + "T12:00"
	if date == todayStr() {
		at = date + "T" + time.Now().In(reminderZone).Format("15:04")
	}
	res, err := insertTx(ctx, tx, uid, transaction{Kind: kind, Amount: amount, AccountID: accountID, CategoryID: &cat, Note: note, OccurredAt: at, Source: "manual"})
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ---- GST ----

// gstRate is uid's GST rate in basis points (1800 = 18%), or 0 when they
// don't charge GST. Only a registered business (with a GSTIN) may.
func gstRate(ctx context.Context, db *sql.DB, uid int64) (int64, error) {
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT prefs FROM users WHERE id = ?`, uid).Scan(&raw); err != nil {
		return 0, err
	}
	var p struct {
		GSTOn   bool    `json:"gstOn"`
		GSTIN   string  `json:"gstin"`
		GSTRate float64 `json:"gstRate"`
	}
	json.Unmarshal([]byte(raw), &p)
	if !p.GSTOn || p.GSTIN == "" {
		return 0, nil
	}
	return int64(p.GSTRate*100 + 0.5), nil
}

// taxOn is GST on amount at rate basis points, rounded to the paisa, split
// so that even the largest amount can't overflow.
func taxOn(amount, rate int64) int64 {
	return (amount/10000)*rate + ((amount%10000)*rate+5000)/10000
}

// workRoutes are the app's Work API; agents reach the same through kosh_api
// (agent_work.go).
var workRoutes = []koshRoute{
	{"POST /api/work/clients", func(a *api) authedHandler { return a.createWorkClient }},
	{"PATCH /api/work/clients/{id}", func(a *api) authedHandler { return a.updateWorkClient }},
	{"DELETE /api/work/clients/{id}", func(a *api) authedHandler { return a.deleteWork("work_clients") }},
	{"POST /api/work/projects", func(a *api) authedHandler { return a.createWorkProject }},
	{"PATCH /api/work/projects/{id}", func(a *api) authedHandler { return a.updateWorkProject }},
	{"DELETE /api/work/projects/{id}", func(a *api) authedHandler { return a.deleteWork("work_projects") }},
	{"POST /api/work/logins", func(a *api) authedHandler { return a.createWorkLogin }},
	{"PATCH /api/work/logins/{id}", func(a *api) authedHandler { return a.updateWorkLogin }},
	{"DELETE /api/work/logins/{id}", func(a *api) authedHandler { return a.deleteWork("work_logins") }},
	{"POST /api/work/items", func(a *api) authedHandler { return a.createWorkItem }},
	{"PATCH /api/work/items/{id}", func(a *api) authedHandler { return a.updateWorkItem }},
	{"DELETE /api/work/items/{id}", func(a *api) authedHandler { return a.deleteWork("work_items") }},
	{"POST /api/work/items/{id}/renew", func(a *api) authedHandler { return a.renewWorkItem }},
	{"POST /api/work/items/{id}/check", func(a *api) authedHandler { return a.checkWorkItem }},
	{"POST /api/work/plans", func(a *api) authedHandler { return a.createWorkPlan }},
	{"PATCH /api/work/plans/{id}", func(a *api) authedHandler { return a.updateWorkPlan }},
	{"DELETE /api/work/plans/{id}", func(a *api) authedHandler { return a.deleteWork("work_plans") }},
	{"POST /api/work/bills", func(a *api) authedHandler { return a.createWorkBill }},
	{"PATCH /api/work/bills/{id}", func(a *api) authedHandler { return a.updateWorkBill }},
	{"DELETE /api/work/bills/{id}", func(a *api) authedHandler { return a.deleteWork("work_bills") }},
	{"POST /api/work/bills/{id}/pay", func(a *api) authedHandler { return a.payWorkBill }},
	{"POST /api/work/bills/{id}/unpay", func(a *api) authedHandler { return a.unpayWorkBill }},
	{"POST /api/work/bills/{id}/requested", func(a *api) authedHandler { return a.requestedWorkBill }},
	{"POST /api/work/bills/{id}/invoice", func(a *api) authedHandler { return a.issueWorkInvoice }},
}
