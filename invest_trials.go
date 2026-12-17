package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// The golden set: readings the owner checked by hand against the accounts.
// Before an agent reads figures for real, it reads one golden company
// without seeing the values (a trial). Matching opens figures work to it,
// for that version of the fundamentals playbook; a new version is tried
// again. An agent that misses gets one more trial on another company; after
// two misses Kosh doesn't take figures from it on that version. With no
// golden readings, figures work is open to every agent, as before.

const (
	kindTrial = "trial"

	gateOpen     = "open"     // no golden set yet
	gatePassed   = "passed"   // passed a trial on this playbook version
	gateUntested = "untested" // needs a trial first
	gateTrying   = "trying"   // a trial is under way
	gateFailed   = "failed"   // missed twice

	maxTrialMisses = 2
)

func init() {
	taskNeeds[kindTrial] = "browser"
	kindOrder[kindTrial] = -10
}

// playbookFor: a trial is read by the fundamentals playbook.
func playbookFor(kind string) playbook {
	if kind == kindTrial {
		return playbooks[kindFundamentals]
	}
	return playbooks[kind]
}

type trialGate struct {
	State  string
	Next   *fundRecord // golden reading for the next trial
	TaskID int64       // a trial under way
	Misses int
}

func (a *api) figuresGate(ctx context.Context, c agentCaller) (trialGate, error) {
	pb := playbooks[kindFundamentals].tag()
	// Golden readings this agent didn't send itself.
	rows, err := a.db.QueryContext(ctx, `SELECT id FROM invest_fundamentals WHERE user_id = ? AND golden = 1 AND (connection_id IS NULL OR connection_id != ?) ORDER BY id`, c.uid, c.connID)
	golden, err := scanAll(rows, err, func(r *sql.Rows) (id int64, err error) { err = r.Scan(&id); return })
	if err != nil {
		return trialGate{}, err
	}
	if len(golden) == 0 {
		return trialGate{State: gateOpen}, nil
	}
	type trial struct {
		fundID int64
		taskID sql.NullInt64
		passed sql.NullBool
	}
	// A trial whose task was cancelled (given up, or by the owner) doesn't count.
	rows, err = a.db.QueryContext(ctx, `SELECT r.fundamentals_id, r.task_id, r.passed FROM invest_trials r LEFT JOIN invest_tasks t ON t.id = r.task_id
		WHERE r.user_id = ? AND r.connection_id = ? AND r.playbook = ? AND (r.passed IS NOT NULL OR t.status IN ('open', 'claimed')) ORDER BY r.id`, c.uid, c.connID, pb)
	trials, err := scanAll(rows, err, func(r *sql.Rows) (t trial, err error) { err = r.Scan(&t.fundID, &t.taskID, &t.passed); return })
	if err != nil {
		return trialGate{}, err
	}
	g := trialGate{State: gateUntested}
	tried := map[int64]bool{}
	for _, t := range trials {
		tried[t.fundID] = true
		switch {
		case !t.passed.Valid:
			g.State, g.TaskID = gateTrying, t.taskID.Int64
		case t.passed.Bool:
			return trialGate{State: gatePassed}, nil
		default:
			g.Misses++
		}
	}
	if g.State == gateTrying {
		return g, nil
	}
	if g.Misses >= maxTrialMisses {
		g.State = gateFailed
		return g, nil
	}
	for _, id := range golden {
		if !tried[id] {
			f, err := a.figuresByID(ctx, c.uid, id)
			if err != nil {
				return g, err
			}
			g.Next = f
			return g, nil
		}
	}
	// Every golden reading tried, none passed.
	if g.Misses > 0 {
		g.State = gateFailed
	}
	return g, nil
}

// startTrial opens a trial task for this agent, already claimed by it.
func (a *api) startTrial(ctx context.Context, c agentCaller, f *fundRecord) (int64, error) {
	x, err := a.loadAsset(ctx, f.AssetID)
	if err != nil {
		return 0, err
	}
	id, made, err := openTask(ctx, a.db, c.uid, taskSpec{assetID: x.ID, kind: kindTrial, refID: f.ID, periodEnd: f.PeriodEnd, createdBy: "kosh",
		why: fmt.Sprintf("A trial before figures work: the owner checked %s's figures by hand. Read them as the fundamentals playbook says; Kosh compares.", x.label())})
	if err != nil {
		return 0, err
	}
	if !made {
		return 0, errTool("Another agent is on its trial for this company right now. Try again in half an hour.")
	}
	if _, err := a.db.ExecContext(ctx, `INSERT INTO invest_trials (user_id, connection_id, agent, playbook, fundamentals_id, task_id) VALUES (?, ?, ?, ?, ?, ?)`,
		c.uid, c.connID, truncateRunes(c.name, 60), playbooks[kindFundamentals].tag(), f.ID, id); err != nil {
		return 0, err
	}
	return id, nil
}

// gateFigures decides whether this agent may take a figures task. It
// returns the trial to do first (a task id), or an error to show.
func (a *api) gateFigures(ctx context.Context, c agentCaller) (int64, error) {
	g, err := a.figuresGate(ctx, c)
	if err != nil {
		return 0, err
	}
	switch g.State {
	case gateOpen, gatePassed:
		return 0, nil
	case gateTrying:
		return g.TaskID, nil
	case gateFailed:
		return 0, errTool(fmt.Sprintf("Kosh doesn't take figures from you on %s: your trial readings didn't match the figures the owner checked by hand. "+
			"Other kinds of research are still open to you.", playbooks[kindFundamentals].tag()))
	}
	return a.startTrial(ctx, c, g.Next)
}

func (a *api) trialOwner(ctx context.Context, uid, taskID int64) int64 {
	var conn int64
	a.db.QueryRowContext(ctx, `SELECT connection_id FROM invest_trials WHERE user_id = ? AND task_id = ?`, uid, taskID).Scan(&conn)
	return conn
}

// submitTrial compares the agent's reading with the golden one. Nothing is
// saved as figures. A malformed reading is sent back to fix; a wrong one
// is a missed trial.
func (a *api) submitTrial(ctx context.Context, c agentCaller, t researchTask, out map[string]any) (int64, string, string, error) {
	if t.RefID == nil {
		return 0, "", "", errTool("This trial has nothing to compare with; release it.")
	}
	gold, err := a.figuresByID(ctx, c.uid, *t.RefID)
	if err != nil {
		return 0, "", "", err
	}
	in := fundamentalsIn{assetRef: t.Asset.ref(), By: c.name}
	in.PeriodEnd, in.Basis, in.Unit, in.Note = argString(out, "period_end"), argString(out, "basis"), argString(out, "unit"), argString(out, "note")
	raw, _ := json.Marshal(out["figures"])
	if err := json.Unmarshal(raw, &in.Figures); err != nil || len(in.Figures) == 0 {
		return 0, "", "", errTool("output.figures is required: each figure as {value, source, location, quote}, keyed by name (see the playbook)")
	}
	if in.PeriodEnd != gold.PeriodEnd || in.Basis != gold.Basis {
		return 0, "", "", errValidation(fmt.Sprintf("Not saved: this trial is the year to %s, %s. Send that year and basis.", gold.PeriodEnd, gold.Basis))
	}
	isin := ""
	if t.Asset.ISIN != nil {
		isin = *t.Asset.ISIN
	}
	fig, problems := a.fundProblems(ctx, c.uid, t.Asset.ID, isin, in)
	if len(problems) > 0 {
		return 0, "", "", errValidation("Not saved. Fix these and send again: " + strings.Join(problems, "; ") + ".")
	}
	off := figuresAgree(fig, gold.Figures) // the agent's, then the owner's
	var missing []string
	for k := range gold.Figures {
		if !fig.has(k) {
			missing = append(missing, k)
		}
	}
	passed := len(off) == 0 && len(missing) == 0
	ownerDetail := "matched the owner's figures"
	var keys []string
	if !passed {
		for _, o := range off {
			keys = append(keys, strings.Fields(o)[0])
		}
		keys = append(keys, missing...)
		ownerDetail = "missed (sent vs yours): " + strings.Join(append(off, prefixAll("not sent: ", missing)...), "; ")
	}
	var trialID int64
	err = a.db.QueryRowContext(ctx, `UPDATE invest_trials SET passed = ?, detail = ?, done_at = ? WHERE user_id = ? AND task_id = ? AND connection_id = ? RETURNING id`,
		passed, truncateRunes(ownerDetail, 1000), nowUTC(), c.uid, t.ID, c.connID).Scan(&trialID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", "", errTool("This trial is another agent's.")
	}
	if err != nil {
		return 0, "", "", err
	}
	if passed {
		return trialID, "trial: passed", "Passed: your reading matches the figures the owner checked. Figures tasks are open to you now.", nil
	}
	msg := "Your reading differs from the figures the owner checked on: " + strings.Join(keys, ", ") + ". Re-read the playbook's definitions for those."
	g, err := a.figuresGate(ctx, c)
	if err == nil && g.State == gateUntested {
		msg += " You get one more trial, on another company, next time you claim figures work."
	} else {
		msg += " Kosh won't take figures from you on this playbook version; other research is still open to you."
	}
	return trialID, "trial: missed (" + strings.Join(keys, ", ") + ")", msg, nil
}

func prefixAll(p string, list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = p + s
	}
	return out
}

// ---- The owner's side ----

type trialView struct {
	Agent    string  `json:"agent"`
	Symbol   string  `json:"symbol"`
	Playbook string  `json:"playbook"`
	Passed   *bool   `json:"passed"`
	Stopped  bool    `json:"stopped"` // its task was cancelled before it finished
	Detail   string  `json:"detail"`
	At       string  `json:"at"`
	DoneAt   *string `json:"doneAt"`
}

func (a *api) trialsFor(ctx context.Context, uid int64) ([]trialView, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT r.agent, COALESCE(NULLIF(x.symbol, ''), x.name), r.playbook, r.passed, r.passed IS NULL AND COALESCE(t.status, 'cancelled') = 'cancelled',
		r.detail, r.created_at, COALESCE(r.done_at, t.done_at)
		FROM invest_trials r JOIN invest_fundamentals f ON f.id = r.fundamentals_id JOIN invest_assets x ON x.id = f.asset_id LEFT JOIN invest_tasks t ON t.id = r.task_id
		WHERE r.user_id = ? ORDER BY r.id DESC LIMIT 20`, uid)
	list, err := scanAll(rows, err, func(r *sql.Rows) (v trialView, err error) {
		err = r.Scan(&v.Agent, &v.Symbol, &v.Playbook, &v.Passed, &v.Stopped, &v.Detail, &v.At, &v.DoneAt)
		return
	})
	if list == nil {
		list = []trialView{}
	}
	return list, err
}

// POST /api/invest/fundamentals/{id}/golden {golden}: the owner checked a
// reading by hand against the accounts (or takes that back).
func (a *api) markGolden(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var in struct {
		Golden bool `json:"golden"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	var assetID int64
	var q string
	if in.Golden {
		q = `UPDATE invest_fundamentals SET golden = 1, checked = 'agreed', check_note = 'checked by you against the accounts' WHERE id = ? AND user_id = ? RETURNING asset_id`
	} else {
		q = `UPDATE invest_fundamentals SET golden = 0, check_note = CASE WHEN check_note = 'checked by you against the accounts' THEN '' ELSE check_note END WHERE id = ? AND user_id = ? RETURNING asset_id`
	}
	if err := a.db.QueryRowContext(ctx, q, id, uid).Scan(&assetID); err != nil {
		respondErr(w, err)
		return
	}
	x, err := a.loadAsset(ctx, assetID)
	if err != nil {
		serverError(w, err)
		return
	}
	v, err := a.stock(ctx, uid, x)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
