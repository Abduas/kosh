package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Friends: the money between you and a Person, shared with them.
//
//   - A share link (/s/<token>) shows them the balance and every entry,
//     read-only, with no sign-in. It works until you turn it off; a new link
//     replaces the old one. It's sent on WhatsApp, by email or as a QR code.
//   - A friend who uses Kosh too opens the link and links it to the Person
//     who is you in their Kosh. Opening the link is the consent: Kosh never
//     looks anyone up by phone number or email.
//
// Linked, nothing is ever written into the other person's books. Each side
// keeps its own entries, with its own accounts. Kosh compares the two lists
// and shows each person what the other has that they don't: a new entry to
// add (or match with one they already have), one that was changed, or one
// that was removed. Entries are paired by transactions.pair_id, set on both.
//
// Only loan entries are shared: lend, borrow, collect, repay, and loans
// written off (writeoff.go), which the friend sees as forgiven. Never
// accounts, balances or anyone else.

const roleForgiven = "forgiven"

func init() {
	roleCategories[roleForgiven] = struct{ kind, name, icon, color string }{"income", "Loan forgiven", "🎁", "#10B981"}
}

// loanEntry is one entry between you and a person. Kind is lend, borrow,
// collect, repay, wrote-off (a loan you won't get back) or forgiven (a debt
// you were let off).
type loanEntry struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Amount     int64  `json:"amount"`
	OccurredAt string `json:"occurredAt"`
	Note       string `json:"note"`
	AccountID  int64  `json:"accountId,omitempty"` // only on your own entries

	pairID  *int64
	pairSig string
}

// mirrorKind is the other side of an entry: what you lent, they borrowed.
var mirrorKind = map[string]string{
	"lend": "borrow", "borrow": "lend",
	"collect": "repay", "repay": "collect",
	"wrote-off": "forgiven", "forgiven": "wrote-off",
}

// sig is what two copies of an entry must agree on. Not the day: people
// often note the same loan a day apart, and that changes no balance.
func (e loanEntry) sig() string {
	return e.Kind + "|" + strconv.FormatInt(e.Amount, 10)
}

// moneyWay is which way the money went. People name the same payment
// differently: handing back what you owed is "lent" to one and "paid back"
// to another. The balance comes out the same.
var moneyWay = map[string]string{"lend": "out", "repay": "out", "borrow": "in", "collect": "in"}

// agree tells whether two sigs say the same thing: the same amount, the same
// way. Stored sigs (pair_sig) keep the kind, so compare them with this.
func agree(a, b string) bool {
	kindA, amountA, _ := strings.Cut(a, "|")
	kindB, amountB, _ := strings.Cut(b, "|")
	return amountA == amountB && (kindA == kindB || (moneyWay[kindA] != "" && moneyWay[kindA] == moneyWay[kindB]))
}

func (e loanEntry) day() string {
	if len(e.OccurredAt) >= 10 {
		return e.OccurredAt[:10]
	}
	return e.OccurredAt
}

// mirrored is their entry as it reads in your Kosh. The note of a write-off
// is Kosh's own wording for the lender ("Lent to …, not paid back"), so it
// stays behind.
func (e loanEntry) mirrored() loanEntry {
	m := loanEntry{ID: e.ID, Kind: mirrorKind[e.Kind], Amount: e.Amount, OccurredAt: e.OccurredAt, Note: e.Note, pairID: e.pairID, pairSig: e.pairSig}
	if e.Kind == "wrote-off" || e.Kind == "forgiven" {
		m.Note = ""
	}
	return m
}

type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// loanEntries lists uid's entries with person pid, newest first.
func loanEntries(ctx context.Context, db rowsQuerier, uid, pid int64) ([]loanEntry, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,
		CASE WHEN kind IN ('lend', 'borrow', 'collect', 'repay') THEN kind WHEN kind = 'expense' THEN 'wrote-off' ELSE 'forgiven' END,
		amount, occurred_at, note, account_id, pair_id, pair_sig
		FROM transactions
		WHERE user_id = ? AND ((person_id = ? AND kind IN ('lend', 'borrow', 'collect', 'repay'))
			OR (lost_from_person_id = ? AND kind IN ('expense', 'income')))
		ORDER BY occurred_at DESC, id DESC`, uid, pid, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []loanEntry{}
	for rows.Next() {
		var e loanEntry
		if err := rows.Scan(&e.ID, &e.Kind, &e.Amount, &e.OccurredAt, &e.Note, &e.AccountID, &e.pairID, &e.pairSig); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- Comparing two linked people ----

// friendLink is one of your People linked to someone's Kosh.
type friendLink struct {
	personID    int64  // yours
	personName  string // what you call them
	theirUser   int64
	theirPerson int64 // you, in their Kosh
}

// friendItem is something in your friend's list that isn't in yours.
//
//	new      they have an entry you don't: add it, match it with one of
//	         yours (match is a guess), or dismiss it
//	changed  your copies differ: update yours, or keep it
//	removed  they deleted their copy: delete yours, or keep it
type friendItem struct {
	Type     string     `json:"type"`
	PersonID int64      `json:"personId"`
	Theirs   *loanEntry `json:"theirs,omitempty"` // as it would read in your Kosh
	Mine     *loanEntry `json:"mine,omitempty"`
	Match    *loanEntry `json:"match,omitempty"`
	// Free is how many of your entries it could be instead of the guess.
	Free int `json:"free,omitempty"`
	// Differs marks a changed one that never was the same: you said it's
	// one payment, but your copies don't agree.
	Differs bool `json:"differs,omitempty"`

	key string // what was said, for dismissing it and notifying once
}

func (it friendItem) txID() int64 {
	if it.Theirs != nil {
		return it.Theirs.ID
	}
	return it.Mine.ID
}

func (it friendItem) day() string {
	if it.Theirs != nil {
		return it.Theirs.day()
	}
	return it.Mine.day()
}

type friendState struct {
	link   friendLink
	mine   []loanEntry
	theirs []loanEntry // as they are in their Kosh, not mirrored
	free   []loanEntry // mine that aren't a copy of one of theirs
	items  []friendItem
}

// friendStates compares uid's linked people (or just onlyPerson) with their
// friends' Kosh.
func friendStates(ctx context.Context, db *sql.DB, uid, onlyPerson int64) ([]friendState, error) {
	rows, err := db.QueryContext(ctx, `SELECT p.id, p.name, lp.user_id, lp.id FROM people p
		JOIN people lp ON lp.id = p.linked_person_id
		WHERE p.user_id = ? AND (? = 0 OR p.id = ?) ORDER BY p.id`, uid, onlyPerson, onlyPerson)
	if err != nil {
		return nil, err
	}
	var links []friendLink
	for rows.Next() {
		var l friendLink
		if err := rows.Scan(&l.personID, &l.personName, &l.theirUser, &l.theirPerson); err != nil {
			rows.Close()
			return nil, err
		}
		links = append(links, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(links) == 0 {
		return nil, err
	}

	dismissed := map[int64]string{}
	drows, err := db.QueryContext(ctx, `SELECT tx_id, key FROM friend_dismissals WHERE user_id = ?`, uid)
	if err != nil {
		return nil, err
	}
	for drows.Next() {
		var id int64
		var key string
		if err := drows.Scan(&id, &key); err != nil {
			drows.Close()
			return nil, err
		}
		dismissed[id] = key
	}
	drows.Close()

	out := make([]friendState, 0, len(links))
	for _, l := range links {
		s := friendState{link: l}
		if s.mine, err = loanEntries(ctx, db, uid, l.personID); err != nil {
			return nil, err
		}
		if s.theirs, err = loanEntries(ctx, db, l.theirUser, l.theirPerson); err != nil {
			return nil, err
		}
		s.free = freeEntries(s.mine, s.theirs)
		s.items = compareLoans(l.personID, s.mine, s.theirs, dismissed)
		for i := range s.items {
			if s.items[i].Type == "new" {
				s.items[i].Free = len(s.free)
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// freeEntries is which of mine aren't the copy of one of theirs.
func freeEntries(mine, theirs []loanEntry) []loanEntry {
	copyOf := make(map[int64]int64, len(theirs)) // theirs to the one of mine they point at
	for _, t := range theirs {
		if t.pairID != nil {
			copyOf[t.ID] = *t.pairID
		}
	}
	var out []loanEntry
	for _, m := range mine {
		if m.pairID == nil || copyOf[*m.pairID] != m.ID {
			out = append(out, m)
		}
	}
	return out
}

// compareLoans lists what's in theirs and not in mine. A change shows only
// to the side that didn't make it: if their copy still says what you both
// agreed, the difference is your own edit.
func compareLoans(pid int64, mine, theirs []loanEntry, dismissed map[int64]string) []friendItem {
	mineByID := make(map[int64]*loanEntry, len(mine))
	for i := range mine {
		mineByID[mine[i].ID] = &mine[i]
	}
	theirsByID := make(map[int64]*loanEntry, len(theirs))
	for i := range theirs {
		theirsByID[theirs[i].ID] = &theirs[i]
	}
	// partner is e's copy on the other side, if both still point at each other.
	partner := func(e loanEntry, other map[int64]*loanEntry) *loanEntry {
		if e.pairID == nil {
			return nil
		}
		o := other[*e.pairID]
		if o == nil || o.pairID == nil || *o.pairID != e.ID {
			return nil
		}
		return o
	}

	// My entries whose copy on their side is gone. One may come back (they
	// deleted theirs and saved it again), so it can still be a match.
	broken := map[int64]bool{}
	used := map[int64]bool{} // my entries properly paired or offered as a match
	for _, m := range mine {
		if m.pairID != nil && partner(m, theirsByID) == nil {
			broken[m.ID] = true
		} else if m.pairID != nil {
			used[m.ID] = true
		}
	}
	var items []friendItem
	// Oldest first, so a guessed match goes to the earliest entry like it.
	for i := len(theirs) - 1; i >= 0; i-- {
		t := theirs[i]
		view := t.mirrored()
		if m := partner(t, mineByID); m != nil {
			if agree(view.sig(), m.sig()) || agree(t.sig(), t.pairSig) {
				continue
			}
			key := "c:" + view.sig() + "/" + m.sig()
			if dismissed[t.ID] != key {
				copy := *m
				items = append(items, friendItem{Type: "changed", PersonID: pid, Theirs: &view, Mine: &copy, Differs: t.pairSig == "", key: key})
			}
			continue
		}
		if t.pairID != nil {
			// You deleted your copy: that's theirs to sort out.
			continue
		}
		key := "n:" + view.sig() + "|" + view.day()
		if dismissed[t.ID] == key {
			continue
		}
		items = append(items, friendItem{Type: "new", PersonID: pid, Theirs: &view, key: key})
	}
	// Guess which new ones you already have. The same kind of entry first,
	// whenever it was; then the same money under another name, but only from
	// around the same days: a loan and its repayment can be the same amount.
	for _, sameKind := range []bool{true, false} {
		for i := range items {
			it := &items[i]
			if it.Type != "new" || it.Match != nil {
				continue
			}
			var best *loanEntry
			for j := range mine {
				m := &mine[j]
				if used[m.ID] || !agree(m.sig(), it.Theirs.sig()) {
					continue
				}
				apart := daysApart(m.day(), it.Theirs.day())
				if m.Kind != it.Theirs.Kind && (sameKind || apart > otherNameDays) {
					continue
				}
				if best == nil || apart < daysApart(best.day(), it.Theirs.day()) {
					best = m
				}
			}
			if best != nil {
				used[best.ID] = true
				match := *best
				it.Match = &match
			}
		}
	}
	for _, m := range mine {
		if broken[m.ID] && !used[m.ID] {
			copy := m
			items = append(items, friendItem{Type: "removed", PersonID: pid, Mine: &copy, key: "r:" + m.sig()})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].day() > items[j].day() })
	return items
}

// otherNameDays is how far apart two entries of different kinds can be and
// still be offered as the same payment.
const otherNameDays = 7

func daysApart(a, b string) float64 {
	ta, err1 := time.Parse("2006-01-02", a)
	tb, err2 := time.Parse("2006-01-02", b)
	if err1 != nil || err2 != nil {
		return 1e9
	}
	d := ta.Sub(tb).Hours() / 24
	if d < 0 {
		d = -d
	}
	return d
}

// ---- The inbox ----

// listFriendUpdates is everything linked friends have that you don't:
// GET /api/friends, optionally ?person=<id>.
func (a *api) listFriendUpdates(w http.ResponseWriter, r *http.Request, uid int64) {
	pid, _ := strconv.ParseInt(r.URL.Query().Get("person"), 10, 64)
	states, err := friendStates(r.Context(), a.db, uid, pid)
	if err != nil {
		serverError(w, err)
		return
	}
	items := []friendItem{}
	for _, s := range states {
		items = append(items, s.items...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// friendChoices lists which of your entries their new entry {id} could be,
// likeliest first: GET /api/friends/{id}/choices. Any that isn't already a
// copy of one of theirs can be picked, whatever it says.
func (a *api) friendChoices(w http.ResponseWriter, r *http.Request, uid int64) {
	id, _ := pathID(r)
	states, err := friendStates(r.Context(), a.db, uid, 0)
	if err != nil {
		serverError(w, err)
		return
	}
	out := []loanEntry{}
	for _, s := range states {
		for _, it := range s.items {
			if it.Type == "new" && it.Theirs.ID == id {
				out = append(out, s.free...)
				sortByLikeness(out, *it.Theirs)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out[:min(len(out), 50)]})
}

// sortByLikeness puts the entries most like e first: money the same way,
// then the nearest amount, then the nearest day.
func sortByLikeness(list []loanEntry, e loanEntry) {
	otherWay := func(x loanEntry) bool {
		return x.Kind != e.Kind && (moneyWay[x.Kind] == "" || moneyWay[x.Kind] != moneyWay[e.Kind])
	}
	off := func(x loanEntry) int64 { return max(x.Amount-e.Amount, e.Amount-x.Amount) }
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if otherWay(a) != otherWay(b) {
			return otherWay(b)
		}
		if off(a) != off(b) {
			return off(a) < off(b)
		}
		return daysApart(a.day(), e.day()) < daysApart(b.day(), e.day())
	})
}

// resolveFriendUpdate acts on one update: POST /api/friends/resolve.
//
//	add      (new) save their entry in your Kosh, from accountId
//	match    (new) it's already in your Kosh as mineId
//	update   (changed) make your copy say what theirs says
//	dismiss  (new, changed) it's not right; ignore it until it changes
//	keep     (removed) keep yours anyway
//	delete   (removed) delete yours too
func (a *api) resolveFriendUpdate(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Action    string `json:"action"`
		TheirID   int64  `json:"theirId"`
		MineID    int64  `json:"mineId"`
		AccountID int64  `json:"accountId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	// Compare inside the transaction (it takes the write lock at once), so
	// what's acted on is what's there.
	states, err := friendStates(ctx, a.db, uid, 0)
	if err != nil {
		serverError(w, err)
		return
	}
	var st *friendState
	var item *friendItem
	for i := range states {
		for j := range states[i].items {
			it := &states[i].items[j]
			if (it.Theirs != nil && it.Theirs.ID == in.TheirID && in.TheirID != 0) || (it.Theirs == nil && it.Mine.ID == in.MineID && in.MineID != 0) {
				st, item = &states[i], it
			}
		}
	}
	gone := func() { writeError(w, http.StatusConflict, "That changed just now. Pull down to refresh.") }
	if item == nil {
		gone()
		return
	}
	l := st.link

	switch {
	case in.Action == "add" && item.Type == "new":
		if ok, err := a.owned(ctx, "accounts", in.AccountID, uid); err != nil {
			serverError(w, err)
			return
		} else if !ok {
			respondErr(w, errValidation("Pick an account"))
			return
		}
		e := *item.Theirs
		t := transaction{Kind: e.Kind, Amount: e.Amount, AccountID: in.AccountID, Note: truncateRunes(e.Note, 280), OccurredAt: e.OccurredAt, Source: "friend"}
		var lostFrom *int64
		switch e.Kind {
		case "forgiven", "wrote-off":
			role, kind, note := roleForgiven, "income", l.personName+" let you off this"
			if e.Kind == "wrote-off" {
				role, kind, note = roleWrittenOff, "expense", "You let "+l.personName+" off this"
			}
			cat, err := ensureRoleCategory(ctx, tx, uid, role)
			if err != nil {
				serverError(w, err)
				return
			}
			t.Kind, t.CategoryID, t.Note, lostFrom = kind, &cat, note, &l.personID
		default:
			t.PersonID = &l.personID
		}
		res, err := insertTx(ctx, tx, uid, t)
		if err != nil {
			serverError(w, err)
			return
		}
		id, _ := res.LastInsertId()
		if _, err := tx.ExecContext(ctx, `UPDATE transactions SET lost_from_person_id = ? WHERE id = ?`, lostFrom, id); err != nil {
			serverError(w, err)
			return
		}
		if !pairEntries(ctx, tx, w, uid, id, e.sig(), l.theirUser, e.ID, e.mirrored().sig()) {
			return
		}

	case in.Action == "match" && item.Type == "new":
		var m *loanEntry
		for i := range st.free {
			if st.free[i].ID == in.MineID {
				m = &st.free[i]
			}
		}
		if m == nil {
			respondErr(w, errValidation("Pick one of your entries with "+l.personName))
			return
		}
		// If they differ, both are asked which is right.
		mineSig, theirSig := "", ""
		if agree(m.sig(), item.Theirs.sig()) {
			mineSig, theirSig = m.sig(), item.Theirs.mirrored().sig()
		}
		if !pairEntries(ctx, tx, w, uid, m.ID, mineSig, l.theirUser, item.Theirs.ID, theirSig) {
			return
		}

	case in.Action == "update" && item.Type == "changed":
		if err := copyEntry(ctx, tx, uid, l, *item.Mine, *item.Theirs); err != nil {
			serverError(w, err)
			return
		}
		// Now you agree.
		if _, err := tx.ExecContext(ctx, `UPDATE transactions SET pair_sig = CASE id WHEN ? THEN ? ELSE ? END WHERE id IN (?, ?)`,
			item.Mine.ID, item.Theirs.sig(), item.Theirs.mirrored().sig(), item.Mine.ID, item.Theirs.ID); err != nil {
			serverError(w, err)
			return
		}

	case in.Action == "dismiss" && (item.Type == "new" || item.Type == "changed"):
		if _, err := tx.ExecContext(ctx, `INSERT INTO friend_dismissals (user_id, tx_id, key) VALUES (?, ?, ?)
			ON CONFLICT (user_id, tx_id) DO UPDATE SET key = excluded.key, created_at = excluded.created_at`, uid, item.txID(), item.key); err != nil {
			serverError(w, err)
			return
		}

	case in.Action == "keep" && item.Type == "removed":
		if _, err := tx.ExecContext(ctx, `UPDATE transactions SET pair_id = NULL, pair_sig = '' WHERE id = ? AND user_id = ?`, item.Mine.ID, uid); err != nil {
			serverError(w, err)
			return
		}

	case in.Action == "delete" && item.Type == "removed":
		if _, err := tx.ExecContext(ctx, `DELETE FROM vehicle_logs WHERE transaction_id = ? AND user_id = ?`, item.Mine.ID, uid); err != nil {
			serverError(w, err)
			return
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE id = ? AND user_id = ?`, item.Mine.ID, uid); err != nil {
			serverError(w, err)
			return
		}

	default:
		respondErr(w, errValidation("That can't be done to this entry"))
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	a.nudgeFriends(uid)
	w.WriteHeader(http.StatusNoContent)
}

// pairEntries points your entry mine and their entry theirs at each other,
// each noting what it says as agreed (empty when they don't agree yet). It
// fails if theirs was paired meanwhile.
func pairEntries(ctx context.Context, tx *sql.Tx, w http.ResponseWriter, uid, mine int64, mineSig string, theirUser, theirs int64, theirSig string) bool {
	res, err := tx.ExecContext(ctx, `UPDATE transactions SET pair_id = ?, pair_sig = ? WHERE id = ? AND user_id = ? AND pair_id IS NULL`, mine, theirSig, theirs, theirUser)
	if err == nil {
		if n, _ := res.RowsAffected(); n != 1 {
			writeError(w, http.StatusConflict, "That changed just now. Pull down to refresh.")
			return false
		}
		_, err = tx.ExecContext(ctx, `UPDATE transactions SET pair_id = ?, pair_sig = ? WHERE id = ? AND user_id = ?`, theirs, mineSig, mine, uid)
	}
	if err != nil {
		serverError(w, err)
		return false
	}
	return true
}

// copyEntry makes your entry mine say what theirs (mirrored) says. It keeps
// your account, note and date.
func copyEntry(ctx context.Context, tx *sql.Tx, uid int64, l friendLink, mine, theirs loanEntry) error {
	var person, lostFrom, cat any
	kind := theirs.Kind
	switch theirs.Kind {
	case "forgiven", "wrote-off":
		role := roleForgiven
		kind = "income"
		if theirs.Kind == "wrote-off" {
			role, kind = roleWrittenOff, "expense"
		}
		id, err := ensureRoleCategory(ctx, tx, uid, role)
		if err != nil {
			return err
		}
		cat, lostFrom = id, l.personID
	default:
		person = l.personID
	}
	if mine.Kind == theirs.Kind {
		// Same kind of entry: a category you picked stays.
		_, err := tx.ExecContext(ctx, `UPDATE transactions SET amount = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ? AND user_id = ?`,
			theirs.Amount, mine.ID, uid)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE transactions SET kind = ?, amount = ?, person_id = ?, lost_from_person_id = ?, category_id = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ? AND user_id = ?`,
		kind, theirs.Amount, person, lostFrom, cat, mine.ID, uid)
	return err
}

// ---- Share links ----

func shareLink(r *http.Request, token string) string { return baseURL(r) + "/s/" + token }

// sharePerson returns the person's share link, making one if there's none:
// POST /api/people/{id}/share. {"reset": true} replaces the link, so the
// old one stops working.
func (a *api) sharePerson(w http.ResponseWriter, r *http.Request, uid int64) {
	pid, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var in struct {
		Reset bool `json:"reset"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	token, err := a.shareToken(r.Context(), uid, pid, in.Reset)
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"link": shareLink(r, token)})
}

func (a *api) shareToken(ctx context.Context, uid, pid int64, reset bool) (string, error) {
	if ok, err := a.owned(ctx, "people", pid, uid); err != nil {
		return "", err
	} else if !ok {
		return "", sql.ErrNoRows
	}
	if reset {
		if _, err := a.db.ExecContext(ctx, `DELETE FROM person_shares WHERE person_id = ? AND user_id = ?`, pid, uid); err != nil {
			return "", err
		}
	}
	token := randomKey() + randomKey()[:8]
	if _, err := a.db.ExecContext(ctx, `INSERT INTO person_shares (person_id, user_id, token) VALUES (?, ?, ?) ON CONFLICT (person_id) DO NOTHING`, pid, uid, token); err != nil {
		return "", err
	}
	err := a.db.QueryRowContext(ctx, `SELECT token FROM person_shares WHERE person_id = ? AND user_id = ?`, pid, uid).Scan(&token)
	return token, err
}

// stopSharing turns the link off: DELETE /api/people/{id}/share. A linked
// friend stays linked.
func (a *api) stopSharing(w http.ResponseWriter, r *http.Request, uid int64) {
	pid, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `DELETE FROM person_shares WHERE person_id = ? AND user_id = ?`, pid, uid); err != nil {
		serverError(w, err)
		return
	}
	a.respondPerson(w, r, uid, pid, http.StatusOK)
}

// emailShare sends the link to an address you type in:
// POST /api/people/{id}/share/email. The address isn't kept.
func (a *api) emailShare(w http.ResponseWriter, r *http.Request, uid int64) {
	pid, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(in.Email))
	if err != nil || !strings.Contains(addr.Address, ".") || len(addr.Address) > 200 {
		respondErr(w, errValidation("That email address doesn't look right"))
		return
	}
	if os.Getenv("SIDEYARD_API_URL") == "" {
		respondErr(w, errValidation("Email isn't set up on this Kosh. Send the link on WhatsApp instead."))
		return
	}
	// Anyone can sign up, so these emails could carry spam in a made-up
	// name: capped per person, per network and for all of Kosh.
	key := "share-email:" + strconv.FormatInt(uid, 10)
	ipKey := "share-email-ip:" + clientIP(r)
	if !a.shareEmails.allow(key) || !a.shareEmails.allow(ipKey) || !a.shareEmailsAll.allow("all") {
		writeError(w, http.StatusTooManyRequests, "That's a lot of emails today. Try again tomorrow, or send the link on WhatsApp.")
		return
	}
	ctx := r.Context()
	token, err := a.shareToken(ctx, uid, pid, false)
	if err != nil {
		respondErr(w, err)
		return
	}
	u, err := a.loadUser(ctx, uid)
	if err != nil {
		serverError(w, err)
		return
	}
	link := shareLink(r, token)
	name := plainName(u.Name)
	subject := name + " shared your money record on Kosh"
	text := fmt.Sprintf("Hi,\n\n%s keeps track of the money lent and borrowed between you two in Kosh, and shared it with you:\n\n%s\n\n"+
		"You can see what's owed and every entry there, no sign-up needed.\n\n"+
		"If you use Kosh too, open the link and tap \"Link to my Kosh\". Then each new entry shows up on your side to confirm, and you can both see if your records don't match.\n",
		name, link)
	a.shareEmails.fail(key)
	a.shareEmails.fail(ipKey)
	a.shareEmailsAll.fail("all")
	if err := sendEmail(ctx, []string{addr.Address}, subject, text, ""); err != nil {
		log.Printf("share email: %v", err)
		writeError(w, http.StatusBadGateway, "Couldn't send the email. Try WhatsApp or copy the link.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type shareEntry struct {
	Kind       string `json:"kind"` // as it reads for the friend
	Amount     int64  `json:"amount"`
	OccurredAt string `json:"occurredAt"`
	Note       string `json:"note"`
}

type shareViewer struct {
	Name   string          `json:"name"`
	Self   bool            `json:"self"`             // it's your own link
	Linked *int64          `json:"linkedPersonId"`   // you're already linked: your Person
	People []sharePickable `json:"people,omitempty"` // yours, to pick who they are
}

type sharePickable struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Color  string `json:"color"`
	Linked bool   `json:"linked"`
}

// viewShare is the page behind a share link: GET /api/share/{token}. No
// sign-in needed; signed in, it also says how you can link.
func (a *api) viewShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var pid, owner int64
	var from string
	var linkedTo *int64
	err := a.db.QueryRowContext(ctx, `SELECT s.person_id, s.user_id, u.name, p.linked_person_id FROM person_shares s
		JOIN users u ON u.id = s.user_id JOIN people p ON p.id = s.person_id WHERE s.token = ?`, r.PathValue("token")).Scan(&pid, &owner, &from, &linkedTo)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "This link was turned off. Ask for a new one.")
		return
	} else if err != nil {
		serverError(w, err)
		return
	}
	entries, err := loanEntries(ctx, a.db, owner, pid)
	if err != nil {
		serverError(w, err)
		return
	}
	// balance is from the friend's side: positive, they owe the owner.
	var balance int64
	list := make([]shareEntry, 0, min(len(entries), 300))
	for i, e := range entries {
		switch e.Kind {
		case "lend", "repay":
			balance += e.Amount
		case "borrow", "collect":
			balance -= e.Amount
		}
		if i < 300 {
			m := e.mirrored()
			list = append(list, shareEntry{Kind: m.Kind, Amount: m.Amount, OccurredAt: m.OccurredAt, Note: m.Note})
		}
	}
	out := map[string]any{"from": from, "balance": balance, "entries": list, "more": len(entries) > 300, "linked": linkedTo != nil}

	if uid, err := a.sessionUser(r); err == nil {
		v := shareViewer{Self: uid == owner}
		if err := a.db.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, uid).Scan(&v.Name); err != nil {
			serverError(w, err)
			return
		}
		if linkedTo != nil {
			var mine int64
			if err := a.db.QueryRowContext(ctx, `SELECT id FROM people WHERE id = ? AND user_id = ?`, *linkedTo, uid).Scan(&mine); err == nil {
				v.Linked = &mine
			}
		}
		if !v.Self && v.Linked == nil {
			rows, err := a.db.QueryContext(ctx, `SELECT id, name, color, linked_person_id IS NOT NULL FROM people WHERE user_id = ? AND archived = 0 ORDER BY name COLLATE NOCASE`, uid)
			if err != nil {
				serverError(w, err)
				return
			}
			for rows.Next() {
				var p sharePickable
				if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.Linked); err != nil {
					rows.Close()
					serverError(w, err)
					return
				}
				v.People = append(v.People, p)
			}
			rows.Close()
		}
		out["viewer"] = v
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// linkShare links the Person behind a share link with one of yours:
// POST /api/share/{token}/link, {"personId": …} or {"name": …, "color": …}
// to add them.
func (a *api) linkShare(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		PersonID int64  `json:"personId"`
		Name     string `json:"name"`
		Color    string `json:"color"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverError(w, err)
		return
	}
	defer tx.Rollback()
	var theirPerson, owner int64
	var ownerName string
	var linkedTo *int64
	err = tx.QueryRowContext(ctx, `SELECT s.person_id, s.user_id, u.name, p.linked_person_id FROM person_shares s
		JOIN users u ON u.id = s.user_id JOIN people p ON p.id = s.person_id WHERE s.token = ?`, r.PathValue("token")).Scan(&theirPerson, &owner, &ownerName, &linkedTo)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "This link was turned off. Ask for a new one.")
		return
	} else if err != nil {
		serverError(w, err)
		return
	}
	if owner == uid {
		respondErr(w, errValidation("This is your own link. Send it to the person it's for."))
		return
	}
	if linkedTo != nil {
		var mine int64
		if tx.QueryRowContext(ctx, `SELECT id FROM people WHERE id = ? AND user_id = ?`, *linkedTo, uid).Scan(&mine) == nil {
			writeJSON(w, http.StatusOK, map[string]int64{"personId": mine})
			return
		}
		writeError(w, http.StatusConflict, ownerName+" has already linked this with someone else. Ask them to unlink it, or for a new link.")
		return
	}
	var already string
	err = tx.QueryRowContext(ctx, `SELECT p.name FROM people p JOIN people lp ON lp.id = p.linked_person_id WHERE p.user_id = ? AND lp.user_id = ?`, uid, owner).Scan(&already)
	if err == nil {
		writeError(w, http.StatusConflict, "You're already linked with "+ownerName+" as "+already+".")
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		serverError(w, err)
		return
	}

	pid := in.PersonID
	if pid != 0 {
		var linked *int64
		err := tx.QueryRowContext(ctx, `SELECT linked_person_id FROM people WHERE id = ? AND user_id = ?`, pid, uid).Scan(&linked)
		if errors.Is(err, sql.ErrNoRows) {
			respondErr(w, errValidation("Pick who "+ownerName+" is"))
			return
		} else if err != nil {
			serverError(w, err)
			return
		}
		if linked != nil {
			respondErr(w, errValidation("That person is already linked with someone"))
			return
		}
	} else {
		x := person{Name: in.Name, Color: in.Color}
		if x.Name == "" {
			x.Name = ownerName
		}
		if x.Color == "" {
			x.Color = "#0EA5E9"
		}
		if err := (personInput{}).apply(&x); err != nil {
			respondErr(w, err)
			return
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO people (user_id, name, phone, note, color) VALUES (?, ?, '', '', ?)`, uid, x.Name, x.Color)
		if err != nil {
			serverError(w, err)
			return
		}
		pid, _ = res.LastInsertId()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE people SET linked_person_id = CASE id WHEN ? THEN ? ELSE ? END WHERE id IN (?, ?)`,
		pid, theirPerson, pid, pid, theirPerson); err != nil {
		serverError(w, err)
		return
	}
	if err := clearPairs(ctx, tx, pid, theirPerson); err != nil {
		serverError(w, err)
		return
	}
	var myName string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, uid).Scan(&myName); err != nil {
		serverError(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		sendPush(ctx, a.db, owner, notice{
			Title: myName + " linked with you",
			Body:  "Your entries with each other now show up on both sides to confirm.",
			URL:   "/people/" + strconv.FormatInt(theirPerson, 10),
			Tag:   "friend-link-" + strconv.FormatInt(theirPerson, 10),
		})
	}()
	writeJSON(w, http.StatusOK, map[string]int64{"personId": pid})
}

// clearPairs forgets which entries of two people were each other's copies:
// a new link starts fresh, and an old one's pairs mean nothing.
func clearPairs(ctx context.Context, tx *sql.Tx, people ...int64) error {
	for _, p := range people {
		if _, err := tx.ExecContext(ctx, `UPDATE transactions SET pair_id = NULL, pair_sig = '' WHERE pair_id IS NOT NULL AND (person_id = ? OR lost_from_person_id = ?)`, p, p); err != nil {
			return err
		}
	}
	return nil
}

// unlinkPerson ends a link, from either side: DELETE /api/people/{id}/link.
// Both keep their entries; the share link, if any, keeps working.
func (a *api) unlinkPerson(w http.ResponseWriter, r *http.Request, uid int64) {
	pid, ok := pathID(r)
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
	var other *int64
	err = tx.QueryRowContext(ctx, `SELECT linked_person_id FROM people WHERE id = ? AND user_id = ?`, pid, uid).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not found")
		return
	} else if err != nil {
		serverError(w, err)
		return
	}
	if other != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE people SET linked_person_id = NULL WHERE id IN (?, ?)`, pid, *other); err != nil {
			serverError(w, err)
			return
		}
		if err := clearPairs(ctx, tx, pid, *other); err != nil {
			serverError(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		serverError(w, err)
		return
	}
	a.respondPerson(w, r, uid, pid, http.StatusOK)
}

// ---- Telling friends ----

// friendNudgeDelay lets a burst of changes (a split bill, an edit right
// after saving) end in one notification.
var friendNudgeDelay = 4 * time.Second

type nudges struct {
	mu     sync.Mutex
	timers map[int64]*time.Timer
}

// nudgeFriends tells uid's linked friends, shortly, about what uid changed.
// The friend-updates job catches anything missed (changes from bank
// messages, a restart).
func (a *api) nudgeFriends(uid int64) {
	a.nudges.mu.Lock()
	defer a.nudges.mu.Unlock()
	if a.nudges.timers == nil {
		a.nudges.timers = map[int64]*time.Timer{}
	}
	if t, ok := a.nudges.timers[uid]; ok {
		t.Reset(friendNudgeDelay)
		return
	}
	a.nudges.timers[uid] = time.AfterFunc(friendNudgeDelay, func() {
		a.nudges.mu.Lock()
		delete(a.nudges.timers, uid)
		a.nudges.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		rows, err := a.db.QueryContext(ctx, `SELECT lp.user_id, lp.id FROM people p JOIN people lp ON lp.id = p.linked_person_id WHERE p.user_id = ?`, uid)
		if err != nil {
			return
		}
		type target struct{ uid, pid int64 }
		var targets []target
		for rows.Next() {
			var t target
			if rows.Scan(&t.uid, &t.pid) == nil {
				targets = append(targets, t)
			}
		}
		rows.Close()
		for _, t := range targets {
			if _, err := notifyFriendUpdates(ctx, a.db, t.uid, t.pid); err != nil {
				log.Printf("friend updates for %d: %v", t.uid, err)
			}
		}
	})
}

var loanPhrase = map[string]string{
	"lend": "you lent", "borrow": "you borrowed", "collect": "you got back", "repay": "you paid back",
	"forgiven": "they let you off", "wrote-off": "you let them off",
}

// notifyFriendUpdates pushes uid what's new from their linked friends (or
// just onlyPerson), once each, and returns how many updates it told of.
func notifyFriendUpdates(ctx context.Context, db *sql.DB, uid, onlyPerson int64) (int, error) {
	states, err := friendStates(ctx, db, uid, onlyPerson)
	if err != nil {
		return 0, err
	}
	told := 0
	for _, s := range states {
		var fresh []string
		var first friendItem
		for _, it := range s.items {
			key := fmt.Sprintf("friend:%d:%s", it.txID(), it.key)
			var seen int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM reminders_sent WHERE user_id = ? AND key = ?`, uid, key).Scan(&seen); err != nil {
				return told, err
			}
			if seen == 0 {
				if len(fresh) == 0 {
					first = it
				}
				fresh = append(fresh, key)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		body := fmt.Sprintf("%d updates to check", len(fresh))
		if len(fresh) == 1 {
			switch first.Type {
			case "new":
				body = "Added: " + loanPhrase[first.Theirs.Kind] + " " + inr(first.Theirs.Amount)
				if first.Theirs.Note != "" {
					body += " · " + first.Theirs.Note
				}
			case "changed":
				body = "Changed an entry: "
				if first.Differs {
					body = "Has an entry differently: "
				}
				body += loanPhrase[first.Theirs.Kind] + " " + inr(first.Theirs.Amount)
			case "removed":
				body = "Removed an entry: " + loanPhrase[first.Mine.Kind] + " " + inr(first.Mine.Amount)
			}
		}
		pid := strconv.FormatInt(s.link.personID, 10)
		if _, err := sendPush(ctx, db, uid, notice{Title: s.link.personName, Body: body, URL: "/people/" + pid, Tag: "friend-" + pid}); err != nil {
			var v errValidation
			if errors.As(err, &v) {
				return told, nil // notifications aren't set up on this Kosh
			}
			return told, err
		}
		for _, key := range fresh {
			if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO reminders_sent (user_id, key) VALUES (?, ?)`, uid, key); err != nil {
				return told, err
			}
		}
		told += len(fresh)
	}
	return told, nil
}

// friendUpdates is the friend-updates job: it tells everyone with a linked
// friend about anything not told yet. Schedule: every 15 minutes.
func friendUpdates(ctx context.Context, db *sql.DB) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT user_id FROM people WHERE linked_person_id IS NOT NULL`)
	if err != nil {
		return "", err
	}
	var users []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return "", err
		}
		users = append(users, id)
	}
	rows.Close()
	told := 0
	var failures []string
	for _, uid := range users {
		n, err := notifyFriendUpdates(ctx, db, uid, 0)
		told += n
		if err != nil {
			failures = append(failures, fmt.Sprintf("user %d: %v", uid, err))
		}
	}
	out := fmt.Sprintf("told %d people of %d updates", len(users), told)
	if len(failures) > 0 {
		return "", errors.New(out + "; failed: " + strings.Join(failures, "; "))
	}
	return out, nil
}

var linkish = regexp.MustCompile(`(?i)(https?://|www\.|\b[a-z0-9-]+\.(com|net|org|xyz|link|io|in|ru|top|info|biz|co|me|app|site|online|click)\b)`)

// plainName is a sender's name as it goes in an email someone didn't ask
// for: one line, no control characters, no web addresses, not too long.
func plainName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, name)
	var words []string
	for _, w := range strings.Fields(name) {
		if !linkish.MatchString(w) {
			words = append(words, w)
		}
	}
	name = strings.Join(words, " ")
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	if name == "" {
		return "Someone"
	}
	return name
}
