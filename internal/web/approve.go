package web

// A weighty card's approval in the hosted web (design yardr-2nb1 5.1): the
// bead page approves run cards, weight first with the yard's
// sentences, and a weighty card — any class in its stored weight — is
// approved only under a fresh sign-in. Approving one starts the gateway
// re-authentication unless the session's last authentication was a
// weighty-card re-authentication by this user inside the window,
// whichever weighty card started it; a standing login, however recent,
// never counts. The return state is one-use and bound to its card,
// consumed only for it, and the store takes the approval only with the
// request's fresh witness. Anywhere but the hosted web a weighty card
// stays terminal-only, in footplate or at a terminal.
//
// A secret card's giving on its bead's page rides the same sign-in: the
// typed values wait in a secret challenge for its short bound, and the
// return gives them with the same witness. StrongWeight is untouched:
// a secret ask weighs credential, never trust or code.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"yardr.dev/yardr/internal/store"
)

// freshPendingTTL bounds a challenge left at the gateway: one never
// finished is dropped after the hour, past any window it could have been
// used in.
const freshPendingTTL = time.Hour

// secretPendingTTL bounds a challenge that carries typed secret values, a
// secret ask's: the gateway's fresh window, far shorter than an approval's hour, since
// the values wait in this view's memory alone until the sign-in returns.
// Past it the challenge and its values are dropped, on the next save,
// lookup or spend, whether or not another challenge ever comes.
const secretPendingTTL = 15 * time.Minute

// challengeTTL is how long ch may wait at the gateway: the short bound
// for one holding typed secret values (a secret ask's), any other's hour.
func challengeTTL(ch freshChallenge) time.Duration {
	if ch.secret {
		return secretPendingTTL
	}
	return freshPendingTTL
}

// freshChallenge is a sign-in waiting at the gateway: the card it was
// raised for and who raised it, when, and what it carries back (a weighty
// card's approval: a run's values; or, where secret is set, a secret ask's typed values, given on
// the return instead of approved; or, where mapping is set, a mapping
// card's pick, its option and words with the revision its form was drawn
// from, picked on the return instead of either).
type freshChallenge struct {
	bead   string
	ask    uint64
	user   string
	at     time.Time
	option int
	picks  []int
	values map[string]string
	secret bool
	// pick says the challenge carries a weighted option pick, with its
	// choices, words and form revision. It holds no typed secret value, so
	// it waits freshPendingTTL as an approval does.
	pick  bool
	words string
	rev   string
	// turn and held are the mapping ask's turn and held count as its
	// form read them, which its guarded pick names on the return.
	turn int
	held int
	// shown is how many of the card's follow-ons its form showed, which
	// the approval or the pick names on the return.
	shown int
	// pairing marks a challenge the pairing pages raised (pairing.go): only
	// their return spends it, and the bead's return spends none of theirs.
	pairing bool
}

// approvalDoor is the page a weighty card's approval was asked from, which
// its sign-in returns to: the bead's own page, or the pairing pages, which
// read no bead to the viewer and link to none (pairingDoor). The approval is
// the same through either.
type approvalDoor struct {
	// again redraws the door's page with why the approval did not go on.
	again func(w http.ResponseWriter, r *http.Request, why string)
	// back is the path the sign-in returns to, the one-use state after it.
	back string
	// bead is the bead the pairing's answer names, "" on the pairing pages.
	bead string
	// landing is where an approval that opened no pairing lands.
	landing string
	pairing bool
}

// beadDoor is the bead page's door for its ask.
func (s *Server) beadDoor(id string, ask uint64) approvalDoor {
	return approvalDoor{
		again:   func(w http.ResponseWriter, r *http.Request, why string) { s.beadAgain(w, r, id, why) },
		back:    "/beads/" + url.PathEscape(id) + "/fresh/" + strconv.FormatUint(ask, 10) + "/",
		bead:    id,
		landing: "/beads/" + url.PathEscape(id),
	}
}

// approved answers an approval through door: with the pairing's answer
// where it opened one (pairingApproved), else at the door's landing.
func (s *Server) approved(w http.ResponseWriter, r *http.Request, door approvalDoor, done *store.AskApproved) {
	if done != nil && done.Pairing != nil {
		s.pairingApproved(w, r, door.bead, done.Pairing)
		return
	}
	redirect(w, r, door.landing)
}

// freshAuth is what a consumed challenge returned: the authentication time
// the gateway's token carried, and the challenge it answered. One fresh
// sign-in witnesses several weighty cards inside the window, so a later
// card whose token carries the same time approves without a new sign-in.
type freshAuth struct {
	auth  time.Time
	since time.Time
}

// freshState mints one-use return state for a challenge: 256 random bits,
// base64url, carrying nothing itself.
func freshState() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// putFresh saves ch under state, first dropping every challenge past its
// own bound (challengeTTL): a secret challenge's values go with it, so a
// typed value waits no longer than its short bound even where no return
// ever comes for it.
func (s *Server) putFresh(state string, ch freshChallenge) {
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	for st, old := range s.freshPending {
		if time.Since(old.at) > challengeTTL(old) {
			delete(s.freshPending, st)
		}
	}
	s.freshPending[state] = ch
}

// lookupFresh is the challenge waiting under state, spent where it is
// past its bound: an expired secret challenge's values are dropped with
// it here, whether or not another challenge comes.
func (s *Server) lookupFresh(state string) (freshChallenge, bool) {
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	ch, ok := s.freshPending[state]
	if ok && time.Since(ch.at) > challengeTTL(ch) {
		delete(s.freshPending, state)
		return freshChallenge{}, false
	}
	return ch, ok
}

// freshRedirect sends the browser to the gateway's re-authentication,
// returning to returnTo, the view's own path: a 303, except for a request
// htmx made (the bead page's forms), which is answered 200 with
// HX-Redirect so the browser navigates whole, as approveStrong's step has
// always been. The re-authentication is the edge's, at the root of its
// host, so it takes no base path; the page it returns to does.
func freshRedirect(w http.ResponseWriter, r *http.Request, returnTo string) {
	reauth := "/edge/reauth?return_to=" + url.QueryEscape(at(r.Context(), returnTo))
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", reauth)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, reauth, http.StatusSeeOther)
}

// beadApprove approves the run card ask, as the request's user. A
// routine card is approved as it always was, asking for no witness; a
// weighty card goes through its sign-in (approveStrong).
func (s *Server) beadApprove(w http.ResponseWriter, r *http.Request, b *store.Bead, ask store.BeadAsk) {
	ctx := r.Context()
	user := s.acting(ctx)
	values, ok := s.approveParams(w, r, b, ask)
	if !ok {
		return
	}
	if !store.Weighty(ask.Weight) {
		done, err := s.approveNow(ctx, b.ID, ask, values, formShown(r), user, store.FreshWitness{}, false)
		if err != nil {
			s.beadAgain(w, r, b.ID, err.Error())
			return
		}
		s.approved(w, r, s.beadDoor(b.ID, ask.Ask), done)
		return
	}
	s.approveStrong(w, r, b.ID, ask, values, s.beadDoor(b.ID, ask.Ask))
}

// pairingOwn reports whether ask is a device pair card asked of user
// themselves: the one strong card a member approves in the hosted web
// without being an operator, for their own first device, under the
// same fresh sign-in (design yardr-6maq 3.4, question 3). Its fresh
// witness is judged as an operator's is, without the operator's
// session the fresh gate otherwise stands on (freshSession).
func pairingOwn(ask store.BeadAsk, user string) bool {
	return ask.To == user && ask.Run != nil && store.IsDevicePairRun(ask.Run.Argv) && ask.Run.Argv[3] == user
}

// userkeyOwn reports whether ask is a user key card for user's own
// address in a source, asked of user themselves: the weighty card a
// member approves in the hosted web beside their own pairing, as
// their own first-device pairing is approved there, under the same
// fresh sign-in. The card's user (its argv's, store.IsUserKeyRun)
// must be the user the card is asked of and the user acting.
func userkeyOwn(ask store.BeadAsk, user string) bool {
	return ask.To == user && ask.Run != nil && store.IsUserKeyRun(ask.Run.Argv) && ask.Run.Argv[2] == user
}

// ownCard reports whether ask is a card user may approve as their own
// in the hosted web without being an operator: their own device
// pairing, or their own user key.
func ownCard(ask store.BeadAsk, user string) bool {
	return pairingOwn(ask, user) || userkeyOwn(ask, user)
}

// freshFor is the fresh sign-in's word for ask as user: the operator's
// (freshSession), or the named user's own on their own pairing or
// user key card.
func (s *Server) freshFor(ctx context.Context, ask store.BeadAsk, user string, since time.Time) bool {
	if s.freshSession(ctx, since) {
		return true
	}
	if s.jwt == nil || !ownCard(ask, user) {
		return false
	}
	return jwtIdentityOf(ctx).freshAt(time.Now(), s.jwt.privilegedSessionMaxAge, since)
}

// approveParams reads the approval the form posts for ask: a run's values
// where the card asks for any. An ask that proposes no command is refused
// with the page redrawn.
func (s *Server) approveParams(w http.ResponseWriter, r *http.Request, b *store.Bead, ask store.BeadAsk) (values map[string]string, ok bool) {
	if ask.Run == nil {
		s.beadAgain(w, r, b.ID, fmt.Sprintf("ask %d is answered, not approved: pick an option, answer with words, put it aside, or decline it", ask.Ask))
		return nil, false
	}
	for _, name := range ask.Run.Ask {
		if values == nil {
			values = map[string]string{}
		}
		values[name] = r.PostFormValue("value-" + name)
	}
	return values, true
}

// approveStrong approves a weighty card under a fresh sign-in. Anywhere but
// the hosted web — no gateway, or a yard that is not hosted — the card
// stays terminal-only, in footplate or at a terminal. Where the session's
// last authentication is already a weighty-card re-authentication by this
// user inside the window, the card approves at once; otherwise the gateway
// authenticates now, and the one-use state returns to this card alone. The
// step to the gateway is a 303, except for a request htmx made (the bead
// page's forms), which is answered 200 with HX-Redirect so the browser
// navigates whole. A non-operator's click on a card that is not their own
// pairing or user key is refused here, after the gateless refusals and
// before any sign-in round trip: an operator's sign-in is what the page
// takes for a weighty card that is not the clicker's own. door says which
// page a refusal redraws and where the sign-in returns; the bead is the
// card's, never a request's.
func (s *Server) approveStrong(w http.ResponseWriter, r *http.Request, bead string, ask store.BeadAsk, values map[string]string, door approvalDoor) {
	ctx := r.Context()
	user := s.acting(ctx)
	terminal := fmt.Sprintf("ask %d is %s: a weighty card is not approved in this window. Approve it in footplate, or at a terminal on the yard's machine: yardr bead answer %s %d --approve",
		ask.Ask, store.WeightyWords(ask.Weight), bead, ask.Ask)
	if s.jwt == nil {
		door.again(w, r, terminal)
		return
	}
	settings, err := s.st.Settings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if settings[store.HostedSetting] != "true" {
		door.again(w, r, terminal)
		return
	}
	if !s.isOperator(ctx) && !ownCard(ask, user) {
		door.again(w, r, fmt.Sprintf("ask %d is %s: an operator's sign-in is what this page takes for a weighty card that is not your own. Approve it in footplate, or at a terminal on the yard's machine: yardr bead answer %s %d --approve",
			ask.Ask, store.WeightyWords(ask.Weight), bead, ask.Ask))
		return
	}
	if auth, since, ok := s.strongAuth(ctx, user); ok && s.freshFor(ctx, ask, user, since) {
		fw := store.FreshWitness{User: user, AuthTime: auth}
		done, err := s.approveNow(ctx, bead, ask, values, formShown(r), user, fw, true)
		if err != nil {
			door.again(w, r, err.Error())
			return
		}
		s.approved(w, r, door, done)
		return
	}
	state := freshState()
	s.putFresh(state, freshChallenge{bead: bead, ask: ask.Ask, user: user, at: time.Now(), values: values, shown: formShown(r), pairing: door.pairing})
	to := door.back + state
	// htmx follows a 303 as an XHR, and the sign-in page it reaches has no
	// #bead for the form's hx-select to take: the bead's contents are
	// swapped for nothing, the card and its form vanish, and the person
	// never gets to the sign-in. HX-Redirect makes htmx navigate to the URL
	// as a whole page (freshRedirect).
	freshRedirect(w, r, to)
}

// strongAuth is the authentication time the acting user's last consumed
// challenge returned, with the challenge it answered: ok false
// where no challenge has returned one for them on this view, or the
// request's token carries another time. A standing login, however recent,
// is never one a challenge returned.
func (s *Server) strongAuth(ctx context.Context, user string) (auth, since time.Time, ok bool) {
	id := jwtIdentityOf(ctx)
	if id.authTime.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	st, ok := s.freshStrong[user]
	if !ok || !st.auth.Equal(id.authTime) {
		return time.Time{}, time.Time{}, false
	}
	return st.auth, st.since, true
}

// handleFresh takes the gateway's return after a weighty card's sign-in:
// the one-use state the approve minted, bound to its card. It consumes
// the state and approves the card with the request's fresh witness, and
// lands on the bead; a replayed or foreign state, a stale sign-in, or a
// card that moved on re-reads the bead with the reason.
func (s *Server) handleFresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, err := strconv.ParseUint(r.PathValue("ask"), 10, 64)
	if err != nil || n == 0 {
		s.beadAgain(w, r, id, "that sign-in names no ask: approve the card again")
		return
	}
	state := r.PathValue("state")
	ch, ok := s.lookupFresh(state)
	if !ok {
		s.beadAgain(w, r, id, "that sign-in was used already, expired, or never started: approve the card again")
		return
	}
	ctx := r.Context()
	user := s.acting(ctx)
	if ch.bead != id || ch.ask != n || ch.user != user || ch.pairing {
		s.beadAgain(w, r, id, "that sign-in was raised for another card: approve this one again")
		return
	}
	// The card may have moved while its operator signed in: approve what
	// stands now, as the bead's page reads it, and let the store judge the
	// rest.
	asks, err := s.openBeadAsks(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ask *store.BeadAsk
	for i := range asks {
		if asks[i].Ask == ch.ask {
			ask = &asks[i]
		}
	}
	if ask == nil {
		s.beadAgain(w, r, id, fmt.Sprintf("ask %d on bead %s is answered already, or asked of another; read it again", ch.ask, id))
		return
	}
	if ch.secret {
		s.giveFreshSecret(w, r, state, ch, *ask, user)
		return
	}
	if ch.pick {
		s.pickFresh(w, r, state, ch, *ask, user)
		return
	}
	s.approveFresh(w, r, state, ch, *ask, user, s.beadDoor(id, ch.ask))
}

// approveFresh approves ask on a sign-in's return, through door: under the
// return's fresh sign-in alone, spending the one-use state first, on the
// bead the challenge stored.
func (s *Server) approveFresh(w http.ResponseWriter, r *http.Request, state string, ch freshChallenge, ask store.BeadAsk, user string, door approvalDoor) {
	ctx := r.Context()
	if !s.freshFor(ctx, ask, user, ch.at) {
		door.again(w, r, "that sign-in is not fresh: the gateway authenticated before the card's challenge, or outside its window. Approve the card again")
		return
	}
	auth := jwtIdentityOf(ctx).authTime
	if !s.consumeFresh(state, ch, user, auth) {
		door.again(w, r, "that sign-in was used already, expired, or never started: approve the card again")
		return
	}
	fw := store.FreshWitness{User: user, AuthTime: auth}
	done, err := s.approveNow(ctx, ch.bead, ask, ch.values, ch.shown, user, fw, true)
	if err != nil {
		door.again(w, r, err.Error())
		return
	}
	s.approved(w, r, door, done)
}

// giveFreshSecret is handleFresh for a secret challenge: it gives the
// values the challenge held, under the return's fresh sign-in, and lands
// on the bead. It stands on the operator's fresh session alone (a member
// gives no secret in the hosted web), spends the one-use state before it
// gives, and clears the held values whatever the giving does. No error
// it shows carries a value: the store's refusals name no value, and the
// redrawn page's fields stand empty.
func (s *Server) giveFreshSecret(w http.ResponseWriter, r *http.Request, state string, ch freshChallenge, ask store.BeadAsk, user string) {
	ctx := r.Context()
	id := ch.bead
	if ask.Secret == nil {
		s.beadAgain(w, r, id, fmt.Sprintf("ask %d asks for no secret: give the secret again", ch.ask))
		return
	}
	if !s.freshSession(ctx, ch.at) {
		s.beadAgain(w, r, id, "that sign-in is not fresh: the gateway authenticated before the card's challenge, or outside its window. Give the secret again")
		return
	}
	auth := jwtIdentityOf(ctx).authTime
	if !s.consumeFresh(state, ch, user, auth) {
		s.beadAgain(w, r, id, "that sign-in was used already, expired, or never started: give the secret again")
		return
	}
	values := ch.values
	_, err := s.st.GiveSecret(store.WithFreshWitness(ctx, user, auth), id, ch.ask, values, user, true)
	for name := range values {
		delete(values, name)
	}
	ch.values = nil
	if err != nil {
		s.beadAgain(w, r, id, err.Error())
		return
	}
	redirect(w, r, "/beads/"+url.PathEscape(id))
}

// pickFresh is handleFresh for a weighted option challenge: it picks the
// options the challenge held, under the return's fresh sign-in, and lands
// on the bead. It stands on the operator's fresh session alone (freshFor,
// which a mapping card takes as an operator's), spends the one-use state
// before it picks, and keeps the revision the pick's form was drawn from:
// a bead that moved while its operator signed in is read again instead
// of picked. The pick says its person saw the weight (weighed) only here,
// where the handler has just taken the fresh sign-in, and carries the
// fresh witness the store judges and records on the answer. No error it
// shows carries the pick's words: they ride the challenge alone, and the
// store's refusals name no more of them than a terminal pick's do.
func (s *Server) pickFresh(w http.ResponseWriter, r *http.Request, state string, ch freshChallenge, ask store.BeadAsk, user string) {
	ctx := r.Context()
	id := ch.bead
	if ask.Identity == nil && len(ask.Follows) == 0 {
		s.beadAgain(w, r, id, fmt.Sprintf("ask %d maps nobody and carries no follow-ons: pick it again", ch.ask))
		return
	}
	if !s.freshFor(ctx, ask, user, ch.at) {
		s.beadAgain(w, r, id, "that sign-in is not fresh: the gateway authenticated before the card's challenge, or outside its window. Pick it again")
		return
	}
	auth := jwtIdentityOf(ctx).authTime
	if !s.consumeFresh(state, ch, user, auth) {
		s.beadAgain(w, r, id, "that sign-in was used already, expired, or never started: pick it again")
		return
	}
	b, err := s.st.GetBead(ctx, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if ch.rev == "" || ch.rev != b.Revision {
		s.beadAgain(w, r, id, fmt.Sprintf("bead %s is at revision %s, not %s; read it again", b.ID, b.Revision, revOrNone(ch.rev)))
		return
	}
	if err := s.st.AnswerAskExpected(store.WithFreshWitness(ctx, user, auth), id, ch.ask, ch.turn, ch.option, ch.words, user, true, ch.held, ch.picks, ch.shown); err != nil {
		s.beadAgain(w, r, id, err.Error())
		return
	}
	redirect(w, r, "/beads/"+url.PathEscape(id))
}

// consumeFresh atomically spends the one-use return state and remembers the
// authentication it returned. Two callbacks racing on the same state cannot
// both carry that sign-in to an approval.
func (s *Server) consumeFresh(state string, challenge freshChallenge, user string, auth time.Time) bool {
	s.freshMu.Lock()
	defer s.freshMu.Unlock()
	current, ok := s.freshPending[state]
	if !ok || current.bead != challenge.bead || current.ask != challenge.ask ||
		current.user != challenge.user || current.user != user || !current.at.Equal(challenge.at) {
		return false
	}
	if time.Since(current.at) > challengeTTL(current) {
		delete(s.freshPending, state)
		return false
	}
	delete(s.freshPending, state)
	s.freshStrong[user] = freshAuth{auth: auth, since: current.at}
	return true
}

// approveNow approves the run card ask with the store, saying the person's
// word where the card is weighty, and carrying the fresh witness where the
// sign-in is fresh. The store judges the card again in the write. The
// approval's return is the approving call's alone: where it carries a
// pairing, the caller answers with it in that response instead of the
// redirect to the bead (pairingApproved).
func (s *Server) approveNow(ctx context.Context, id string, ask store.BeadAsk, values map[string]string, shown int, user string, fw store.FreshWitness, fresh bool) (*store.AskApproved, error) {
	if fresh {
		ctx = store.WithFreshWitness(ctx, fw.User, fw.AuthTime)
	}
	return s.st.ApproveAsk(ctx, id, ask.Ask, user, len(ask.Weight) > 0, values, shown)
}

// formShown is how many follow-ons the card's form showed: the number it
// posts beside them, 0 for a card that drew none.
func formShown(r *http.Request) int {
	n, _ := strconv.Atoi(r.PostFormValue("shown"))
	return n
}
