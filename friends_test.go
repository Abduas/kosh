package main

import (
	"strings"
	"testing"
)

type friendSetup struct {
	me, friend         *client
	myBank, theirBank  int64
	rahul              int64 // the friend, in my Kosh
	link, token        string
	myPerson, theirOne int64
}

// newFriends signs up two people, each with a bank account; I have Rahul in
// my People and share him a link.
func newFriends(t *testing.T) friendSetup {
	srv := newTestServer(t)
	var f friendSetup
	f.me, f.friend = newClient(t, srv), newClient(t, srv)
	f.me.do("POST", "/api/auth/signup", map[string]string{"name": "Abdullah", "username": "abdullah", "password": "password123"}, 201, nil)
	f.friend.do("POST", "/api/auth/signup", map[string]string{"name": "Rahul K", "username": "rahulk", "password": "password123"}, 201, nil)
	var bank idResp
	f.me.do("POST", "/api/accounts", map[string]any{"name": "Bank", "kind": "bank", "color": "#0072BC", "icon": "🏦"}, 201, &bank)
	f.myBank = bank.ID
	f.friend.do("POST", "/api/accounts", map[string]any{"name": "SBI", "kind": "bank", "color": "#0072BC", "icon": "🏦"}, 201, &bank)
	f.theirBank = bank.ID
	var p idResp
	f.me.do("POST", "/api/people", map[string]any{"name": "Rahul", "color": "#0072BC"}, 201, &p)
	f.rahul = p.ID
	var share struct{ Link string }
	f.me.do("POST", "/api/people/"+itoa(f.rahul)+"/share", nil, 200, &share)
	f.link = share.Link
	f.token = share.Link[strings.LastIndex(share.Link, "/s/")+3:]
	return f
}

func (f friendSetup) lend(c *client, kind string, amount int64, at string) int64 {
	var x idResp
	acct, person := f.myBank, f.rahul
	if c == f.friend {
		acct, person = f.theirBank, f.theirOne
	}
	c.do("POST", "/api/transactions", map[string]any{"kind": kind, "amount": amount, "accountId": acct, "personId": person, "occurredAt": at, "note": "dinner"}, 201, &x)
	return x.ID
}

type inbox struct {
	Items []struct {
		Type   string
		Theirs *loanEntry
		Mine   *loanEntry
		Match  *loanEntry

		Free    int
		Differs bool
	}
}

func (f friendSetup) inbox(c *client) inbox {
	var b inbox
	c.do("GET", "/api/friends", nil, 200, &b)
	return b
}

func TestShareLinkAndLinking(t *testing.T) {
	f := newFriends(t)
	// Same link every time until reset.
	var again struct{ Link string }
	f.me.do("POST", "/api/people/"+itoa(f.rahul)+"/share", nil, 200, &again)
	if again.Link != f.link {
		t.Fatalf("link changed: %s -> %s", f.link, again.Link)
	}
	f.lend(f.me, "lend", 50000, "2026-11-01T10:00")
	f.lend(f.me, "collect", 20000, "2026-11-05T10:00")

	// Anyone with the link sees it from their side, no sign-in.
	anon := newClient(t, f.me.srv)
	var view struct {
		From    string
		Balance int64
		Entries []shareEntry
		Linked  bool
		Viewer  *shareViewer
	}
	anon.do("GET", "/api/share/"+f.token, nil, 200, &view)
	if view.From != "Abdullah" || view.Balance != 30000 || len(view.Entries) != 2 || view.Viewer != nil || view.Linked {
		t.Fatalf("anonymous view %+v", view)
	}
	if view.Entries[0].Kind != "repay" || view.Entries[1].Kind != "borrow" {
		t.Fatalf("entries from their side: %+v", view.Entries)
	}

	// My own link can't be linked to myself.
	f.me.do("POST", "/api/share/"+f.token+"/link", map[string]any{}, 400, nil)

	// Rahul signs in and links, adding me as a new person.
	f.friend.do("GET", "/api/share/"+f.token, nil, 200, &view)
	if view.Viewer == nil || view.Viewer.Self || view.Viewer.Linked != nil {
		t.Fatalf("signed-in view %+v", view.Viewer)
	}
	var linked struct{ PersonID int64 }
	f.friend.do("POST", "/api/share/"+f.token+"/link", map[string]any{}, 200, &linked)
	f.theirOne = linked.PersonID
	var boot struct{ People []person }
	f.friend.do("GET", "/api/bootstrap", nil, 200, &boot)
	if len(boot.People) != 1 || boot.People[0].Name != "Abdullah" || boot.People[0].Linked == nil || boot.People[0].Linked.Username != "abdullah" {
		t.Fatalf("their people %+v", boot.People)
	}
	if tb := boot.People[0].TheirBalance; tb == nil || *tb != -30000 {
		t.Fatalf("their view of my balance %v", tb)
	}
	// Linking again is harmless; a third person can't take the link.
	f.friend.do("POST", "/api/share/"+f.token+"/link", map[string]any{}, 200, nil)
	other := newClient(t, f.me.srv)
	other.do("POST", "/api/auth/signup", map[string]string{"name": "Sam", "username": "sam", "password": "password123"}, 201, nil)
	other.do("POST", "/api/share/"+f.token+"/link", map[string]any{}, 409, nil)

	// A new link stops the old one; turning it off stops it too.
	var fresh struct{ Link string }
	f.me.do("POST", "/api/people/"+itoa(f.rahul)+"/share", map[string]any{"reset": true}, 200, &fresh)
	if fresh.Link == f.link {
		t.Fatal("reset kept the same link")
	}
	anon.do("GET", "/api/share/"+f.token, nil, 404, nil)
	f.me.do("DELETE", "/api/people/"+itoa(f.rahul)+"/share", nil, 200, nil)
	anon.do("GET", "/api/share/"+fresh.Link[strings.LastIndex(fresh.Link, "/s/")+3:], nil, 404, nil)

	// Still linked without a share link; unlinking ends it on both sides.
	f.me.do("GET", "/api/bootstrap", nil, 200, &boot)
	if boot.People[0].Shared || boot.People[0].Linked == nil || boot.People[0].Linked.Name != "Rahul K" {
		t.Fatalf("my person %+v", boot.People[0])
	}
	f.friend.do("DELETE", "/api/people/"+itoa(f.theirOne)+"/link", nil, 200, nil)
	f.me.do("GET", "/api/bootstrap", nil, 200, &boot)
	if boot.People[0].Linked != nil || boot.People[0].TheirBalance != nil {
		t.Fatalf("still linked %+v", boot.People[0])
	}
}

func TestFriendUpdates(t *testing.T) {
	f := newFriends(t)
	// Rahul already noted the first loan himself before linking.
	var p idResp
	f.friend.do("POST", "/api/people", map[string]any{"name": "Abdul", "color": "#0072BC"}, 201, &p)
	f.theirOne = p.ID
	theirCopy := f.lend(f.friend, "borrow", 50000, "2026-11-02T09:00")
	f.friend.do("POST", "/api/share/"+f.token+"/link", map[string]any{"personId": p.ID}, 200, nil)

	first := f.lend(f.me, "lend", 50000, "2026-11-01T10:00")
	second := f.lend(f.me, "lend", 12000, "2026-11-03T10:00")

	// Rahul sees both; the first one looks like the one he has.
	box := f.inbox(f.friend)
	if len(box.Items) != 2 {
		t.Fatalf("inbox %+v", box)
	}
	for _, it := range box.Items {
		if it.Type != "new" || it.Theirs.Kind != "borrow" {
			t.Fatalf("item %+v", it)
		}
		if it.Theirs.ID == first && (it.Match == nil || it.Match.ID != theirCopy) {
			t.Fatalf("no match offered: %+v", it)
		}
		if it.Theirs.AccountID != 0 {
			t.Fatal("my account leaked to the friend")
		}
	}
	// I don't see my own entries as news; I see his unmatched one.
	if box := f.inbox(f.me); len(box.Items) != 1 || box.Items[0].Theirs.ID != theirCopy || box.Items[0].Theirs.Kind != "lend" {
		t.Fatalf("my inbox %+v", box)
	}

	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "match", "theirId": first, "mineId": theirCopy}, 204, nil)
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "add", "theirId": second, "accountId": f.myBank}, 400, nil) // not his account
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "add", "theirId": second, "accountId": f.theirBank}, 204, nil)
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "add", "theirId": second, "accountId": f.theirBank}, 409, nil)
	if n := len(f.inbox(f.friend).Items); n != 0 {
		t.Fatalf("friend inbox not empty: %d", n)
	}
	if n := len(f.inbox(f.me).Items); n != 0 {
		t.Fatalf("my inbox not empty: %d", n)
	}
	var boot struct{ People []person }
	f.friend.do("GET", "/api/bootstrap", nil, 200, &boot)
	if boot.People[0].Balance != -62000 || *boot.People[0].TheirBalance != -62000 {
		t.Fatalf("balances %+v", boot.People[0])
	}

	// I change the amount: only Rahul hears of it, and updates his copy.
	f.me.do("PATCH", "/api/transactions/"+itoa(second), map[string]any{"amount": 15000, "personId": f.rahul}, 200, nil)
	if n := len(f.inbox(f.me).Items); n != 0 {
		t.Fatalf("my own change in my inbox: %d", n)
	}
	box = f.inbox(f.friend)
	if len(box.Items) != 1 || box.Items[0].Type != "changed" || box.Items[0].Theirs.Amount != 15000 || box.Items[0].Mine.Amount != 12000 {
		t.Fatalf("changed %+v", box)
	}
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "update", "mineId": box.Items[0].Mine.ID}, 409, nil) // changes are found by their entry
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "update", "theirId": second}, 204, nil)
	if n := len(f.inbox(f.friend).Items); n != 0 {
		t.Fatalf("after update: %d", n)
	}

	// I delete the first: Rahul is told and keeps his.
	f.me.do("DELETE", "/api/transactions/"+itoa(first), nil, 204, nil)
	box = f.inbox(f.friend)
	if len(box.Items) != 1 || box.Items[0].Type != "removed" || box.Items[0].Mine.ID != theirCopy {
		t.Fatalf("removed %+v", box)
	}
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "keep", "mineId": theirCopy}, 204, nil)
	// Now his is one I don't have; I say it's not right.
	box = f.inbox(f.me)
	if len(box.Items) != 1 || box.Items[0].Type != "new" || box.Items[0].Theirs.ID != theirCopy {
		t.Fatalf("my inbox %+v", box)
	}
	f.me.do("POST", "/api/friends/resolve", map[string]any{"action": "dismiss", "theirId": theirCopy}, 204, nil)
	if n := len(f.inbox(f.me).Items); n != 0 {
		t.Fatalf("after dismiss: %d", n)
	}
	// He changes it: it comes back.
	f.friend.do("PATCH", "/api/transactions/"+itoa(theirCopy), map[string]any{"amount": 40000, "personId": f.theirOne}, 200, nil)
	if n := len(f.inbox(f.me).Items); n != 1 {
		t.Fatalf("changed after dismiss: %d", n)
	}
}

func TestFriendWriteOff(t *testing.T) {
	f := newFriends(t)
	var linked struct{ PersonID int64 }
	f.friend.do("POST", "/api/share/"+f.token+"/link", map[string]any{}, 200, &linked)
	f.theirOne = linked.PersonID
	loan := f.lend(f.me, "lend", 100000, "2026-10-01T10:00")
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "add", "theirId": loan, "accountId": f.theirBank}, 204, nil)

	// I write off ₹400 of the ₹1,000: my loan is now ₹600 plus a ₹400 expense.
	f.me.do("POST", "/api/people/"+itoa(f.rahul)+"/write-off", map[string]any{"amount": 40000}, 200, nil)
	box := f.inbox(f.friend)
	if len(box.Items) != 2 {
		t.Fatalf("inbox %+v", box)
	}
	var forgiven int64
	for _, it := range box.Items {
		switch it.Type {
		case "changed":
			f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "update", "theirId": it.Theirs.ID}, 204, nil)
		case "new":
			if it.Theirs.Kind != "forgiven" || it.Theirs.Amount != 40000 || it.Theirs.Note != "" {
				t.Fatalf("forgiven %+v", it.Theirs)
			}
			forgiven = it.Theirs.ID
		}
	}
	f.friend.do("POST", "/api/friends/resolve", map[string]any{"action": "add", "theirId": forgiven, "accountId": f.theirBank}, 204, nil)
	if n := len(f.inbox(f.friend).Items); n != 0 {
		t.Fatalf("left: %d", n)
	}
	var boot struct {
		People   []person
		Accounts []account
	}
	f.friend.do("GET", "/api/bootstrap", nil, 200, &boot)
	// He owes ₹600, and his bank still shows the ₹1,000 that came in.
	var sbi account
	for _, a := range boot.Accounts {
		if a.ID == f.theirBank {
			sbi = a
		}
	}
	if boot.People[0].Balance != -60000 || *boot.People[0].TheirBalance != -60000 || sbi.Balance != 100000 {
		t.Fatalf("after write-off: %+v %+v", boot.People[0], sbi)
	}
}

// You owed Rahul ₹1,750 and gave it back. He noted "got back"; you noted
// "lent". It's one payment, so you're asked if it's the same, not told to
// add it again.
func TestFriendSamePaymentOtherName(t *testing.T) {
	f := newFriends(t)
	var linked struct{ PersonID int64 }
	f.friend.do("POST", "/api/share/"+f.token+"/link", map[string]any{}, 200, &linked)
	f.theirOne = linked.PersonID
	loan := f.lend(f.friend, "lend", 175000, "2026-12-16T10:00")
	f.me.do("POST", "/api/friends/resolve", map[string]any{"action": "add", "theirId": loan, "accountId": f.myBank}, 204, nil)

	mine := f.lend(f.me, "lend", 175000, "2026-12-17T20:00")
	theirs := f.lend(f.friend, "collect", 175000, "2026-12-17T21:00")

	// Both are asked, and either one's yes settles it for both.
	box := f.inbox(f.friend)
	if len(box.Items) != 1 || box.Items[0].Match == nil || box.Items[0].Match.ID != theirs {
		t.Fatalf("friend inbox %+v", box)
	}
	box = f.inbox(f.me)
	if len(box.Items) != 1 || box.Items[0].Theirs.Kind != "repay" || box.Items[0].Match == nil || box.Items[0].Match.ID != mine {
		t.Fatalf("my inbox %+v", box)
	}
	f.me.do("POST", "/api/friends/resolve", map[string]any{"action": "match", "theirId": theirs, "mineId": mine}, 204, nil)
	if a, b := len(f.inbox(f.me).Items), len(f.inbox(f.friend).Items); a != 0 || b != 0 {
		t.Fatalf("still asking: me %d, friend %d", a, b)
	}
	var boot struct{ People []person }
	f.me.do("GET", "/api/bootstrap", nil, 200, &boot)
	if boot.People[0].Balance != 0 || *boot.People[0].TheirBalance != 0 {
		t.Fatalf("balances %+v", boot.People[0])
	}

	// Paired, a changed amount still shows, only to the other side.
	f.friend.do("PATCH", "/api/transactions/"+itoa(theirs), map[string]any{"amount": 170000, "personId": f.theirOne}, 200, nil)
	if box := f.inbox(f.me); len(box.Items) != 1 || box.Items[0].Type != "changed" {
		t.Fatalf("after change %+v", box)
	}
	if n := len(f.inbox(f.friend).Items); n != 0 {
		t.Fatalf("their own change in their inbox: %d", n)
	}
}

func TestCompareLoansGuesses(t *testing.T) {
	at := func(id int64, kind, day string) loanEntry {
		return loanEntry{ID: id, Kind: kind, Amount: 175000, OccurredAt: day + "T10:00"}
	}
	// match is which of mine is offered for each of theirs.
	match := func(mine, theirs []loanEntry) map[int64]int64 {
		got := map[int64]int64{}
		for _, it := range compareLoans(1, mine, theirs, nil) {
			if it.Match != nil {
				got[it.Theirs.ID] = it.Match.ID
			}
		}
		return got
	}
	// The same kind wins over the same money under another name, even when
	// the other name is nearer or comes up first.
	got := match(
		[]loanEntry{at(1, "lend", "2026-12-17")},
		[]loanEntry{at(11, "borrow", "2026-12-18"), at(10, "collect", "2026-12-17")})
	if len(got) != 1 || got[11] != 1 {
		t.Fatalf("same kind first: %v", got)
	}
	// Money the other way is never the same payment.
	if got := match([]loanEntry{at(1, "borrow", "2026-12-17")}, []loanEntry{at(10, "collect", "2026-12-17")}); len(got) != 0 {
		t.Fatalf("opposite way: %v", got)
	}
	// Another name from weeks away isn't offered; the same kind is.
	if got := match([]loanEntry{at(1, "lend", "2026-11-01")}, []loanEntry{at(10, "collect", "2026-12-17")}); len(got) != 0 {
		t.Fatalf("weeks apart: %v", got)
	}
	if got := match([]loanEntry{at(1, "lend", "2026-11-01")}, []loanEntry{at(10, "borrow", "2026-12-17")}); got[10] != 1 {
		t.Fatalf("same kind, weeks apart: %v", got)
	}
}

// Rahul noted ₹1,700 and you ₹1,750. Kosh can't guess that's one payment,
// so you pick yours, and then both are asked which amount is right.
func TestFriendPickOwnEntry(t *testing.T) {
	f := newFriends(t)
	var linked struct{ PersonID int64 }
	f.friend.do("POST", "/api/share/"+f.token+"/link", map[string]any{}, 200, &linked)
	f.theirOne = linked.PersonID
	paired := f.lend(f.friend, "lend", 170000, "2026-12-15T10:00")
	f.me.do("POST", "/api/friends/resolve", map[string]any{"action": "add", "theirId": paired, "accountId": f.myBank}, 204, nil)
	otherWay := f.lend(f.me, "borrow", 170000, "2026-12-17T10:00")
	far := f.lend(f.me, "lend", 90000, "2026-12-17T10:00")
	mine := f.lend(f.me, "lend", 175000, "2026-12-10T20:00")
	theirs := f.lend(f.friend, "collect", 170000, "2026-12-17T21:00")

	box := f.inbox(f.me)
	if len(box.Items) != 1 || box.Items[0].Match != nil || box.Items[0].Free != 3 {
		t.Fatalf("my inbox %+v", box)
	}
	// Likeliest first; the one already paired isn't offered.
	var choices struct{ Entries []loanEntry }
	f.me.do("GET", "/api/friends/"+itoa(theirs)+"/choices", nil, 200, &choices)
	if e := choices.Entries; len(e) != 3 || e[0].ID != mine || e[1].ID != far || e[2].ID != otherWay {
		t.Fatalf("choices %+v", e)
	}
	// Nobody else gets anything from it.
	other := newClient(t, f.me.srv)
	other.do("POST", "/api/auth/signup", map[string]string{"name": "Sam", "username": "sam", "password": "password123"}, 201, nil)
	other.do("GET", "/api/friends/"+itoa(theirs)+"/choices", nil, 200, &choices)
	if len(choices.Entries) != 0 {
		t.Fatalf("a stranger sees %+v", choices.Entries)
	}

	f.me.do("POST", "/api/friends/resolve", map[string]any{"action": "match", "theirId": theirs, "mineId": mine}, 204, nil)
	box = f.inbox(f.me)
	if len(box.Items) != 1 || box.Items[0].Type != "changed" || !box.Items[0].Differs || box.Items[0].Mine.ID != mine {
		t.Fatalf("which is right, me: %+v", box)
	}
	var asked bool
	for _, it := range f.inbox(f.friend).Items {
		asked = asked || (it.Type == "changed" && it.Differs && it.Theirs.ID == mine)
	}
	if !asked {
		t.Fatal("the friend isn't asked which is right")
	}
	f.me.do("POST", "/api/friends/resolve", map[string]any{"action": "update", "theirId": theirs}, 204, nil)
	if n := len(f.inbox(f.me).Items); n != 0 {
		t.Fatalf("after update: %d", n)
	}
	// Agreed now, so a later edit is a change, not a difference.
	f.friend.do("PATCH", "/api/transactions/"+itoa(theirs), map[string]any{"amount": 160000, "personId": f.theirOne}, 200, nil)
	if box := f.inbox(f.me); len(box.Items) != 1 || box.Items[0].Type != "changed" || box.Items[0].Differs {
		t.Fatalf("after a change %+v", box)
	}
}
