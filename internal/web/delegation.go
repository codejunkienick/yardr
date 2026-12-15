package web

// The delegation switch and records in the hosted web (design yardr-m90n
// 3.1, 3.4, with its steps by design yardr-xdg5 3.1). The Config hub shows the
// switch to an operator with a button for each step it does not stand at.
// Lowering the step narrows, and takes only the operator check the hub itself
// makes; raising it widens, and takes the strong-card gate a strong card's
// approval takes (approve.go): a fresh sign-in by this operator, held in a
// one-use state bound to the toggle and its step and spent on the write.
// Anywhere but a hosted web with a gateway, raising it stays a terminal's, as
// a strong card does. The Shell cards switch (shellcards.go) returns through
// the same route, told apart by the name of its challenge. A delegated
// record's page and the list of them are an operator's alone, as the store's
// reads of them are.

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

// delegationTerminal is why a window with no gateway to prove a fresh
// sign-in cannot raise the step to step.
func delegationTerminal(step store.DelegationStep) string {
	return fmt.Sprintf("raising the yardmaster's delegation takes a fresh sign-in, which this window cannot prove: raise it at a terminal on the yard's machine (yardr settings set %s %s)", store.DelegationSetting, step)
}

// delegationChallenge is the card a toggle's sign-in is bound to in
// freshPending, followed by the step it was raised for: no bead's, so no
// card's sign-in returns to it and its own returns to no card.
const delegationChallenge = "config/delegation/"

// delegationStepNamed is the step the form's action names, ok false for a word
// that names none: the store reads "banana" as off, and a typo must not.
func delegationStepNamed(name string) (store.DelegationStep, bool) {
	for _, step := range []store.DelegationStep{store.StepOff, store.StepMail, store.StepTimed} {
		if step.String() == name {
			return step, true
		}
	}
	return store.StepOff, false
}

// delegationStep is the switch as it reads: as set, else as hosted reads, as
// the store reads it.
func delegationStep(settings map[string]string) store.DelegationStep {
	v, ok := settings[store.DelegationSetting]
	if !ok {
		v = settings[store.HostedSetting]
	}
	return store.DelegationStepOf(v)
}

// delegationSwitch is the switch as it reads, the name of its step.
func delegationSwitch(settings map[string]string) string {
	return delegationStep(settings).String()
}

// handleDelegationPost takes the Config hub's delegation form: set the switch
// to a step, as the request's user, who must be an operator. A step at or
// below the one it stands at is written at once; a higher one is raised under
// a fresh sign-in. It is registered only on a view that acts, as the other
// POST routes are.
func (s *Server) handleDelegationPost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes delegation changes only from its own pages: the request's origin is "+quoted(origin)+", not this view's. A page on another site cannot switch the yardmaster's delegation as this view's user",
			http.StatusForbidden)
		return
	}
	ctx := r.Context()
	if !s.isOperator(ctx) {
		s.configAgain(w, r, "the yardmaster's delegation is the operator's to switch")
		return
	}
	action := r.PostFormValue("action")
	step, named := delegationStepNamed(action)
	if !named {
		if action == "" {
			s.configAgain(w, r, "off, mail or timed: the button names the step")
		} else {
			s.configAgain(w, r, fmt.Sprintf("no delegation step is named %q", action))
		}
		return
	}
	settings, err := s.st.Settings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if step <= delegationStep(settings) {
		s.writeDelegation(w, r, step)
		return
	}
	s.raiseDelegation(w, r, step, settings)
}

// raiseDelegation raises the switch to step under a fresh sign-in, as
// approveStrong approves a strong card: at once where the session's last
// authentication is already a strong re-authentication by this operator
// inside the window, else after the gateway authenticates now, the one-use
// state returning to this toggle alone. Nothing is written before then.
func (s *Server) raiseDelegation(w http.ResponseWriter, r *http.Request, step store.DelegationStep, settings map[string]string) {
	ctx := r.Context()
	user := s.acting(ctx)
	if s.jwt == nil || settings[store.HostedSetting] != "true" {
		s.configAgain(w, r, delegationTerminal(step))
		return
	}
	if _, since, ok := s.strongAuth(ctx, user); ok && s.freshSession(ctx, since) {
		s.writeDelegation(w, r, step)
		return
	}
	state := freshState()
	s.putFresh(state, freshChallenge{bead: delegationChallenge + step.String(), user: user, at: time.Now()})
	freshRedirect(w, r, "/config/delegation/fresh/"+state)
}

// freshReturn is what a toggle's sign-in does on its return, by the challenge
// its state was raised under: the words that say to raise the toggle again,
// why a window that cannot prove a fresh sign-in cannot raise it, and the
// write. A state no toggle raised, or none at all, has the words alone and
// names both toggles, since a state that is spent or was never minted cannot
// say whose it was.
type freshReturn struct {
	again    string
	terminal string
	write    func()
}

// sentence is the words that say to raise the toggle again, as a sentence of
// their own.
func (f freshReturn) sentence() string { return strings.ToUpper(f.again[:1]) + f.again[1:] }

// freshReturnOf is what the state raised under challenge does on its return
// to the request r, ok false for a challenge that neither toggle raised: a
// card's, the pairing's, or none.
func (s *Server) freshReturnOf(w http.ResponseWriter, r *http.Request, challenge string) (back freshReturn, ok bool) {
	if name, found := strings.CutPrefix(challenge, delegationChallenge); found {
		if step, named := delegationStepNamed(name); named {
			return freshReturn{"raise delegation again", delegationTerminal(step), func() { s.writeDelegation(w, r, step) }}, true
		}
	}
	if key, found := strings.CutPrefix(challenge, switchChallenge); found && key == store.ShellCardsSetting {
		return freshReturn{"turn shell cards on again", shellCardsTerminal(true), func() { s.writeShellCards(w, r, true) }}, true
	}
	return freshReturn{again: "raise delegation or turn shell cards on again"}, false
}

// handleDelegationFresh takes the gateway's return after a toggle's
// sign-in, the delegation switch's or the Shell cards switch's: it spends the
// one-use state and does what the toggle was raised for, which its challenge
// names, raising the delegation to the step or turning shell cards on, or
// re-reads the hub with why it did not.
func (s *Server) handleDelegationFresh(w http.ResponseWriter, r *http.Request) {
	state := r.PathValue("state")
	s.freshMu.Lock()
	ch, ok := s.freshPending[state]
	s.freshMu.Unlock()
	ctx := r.Context()
	user := s.acting(ctx)
	back, bound := s.freshReturnOf(w, r, ch.bead)
	switch {
	case !ok:
		s.configAgain(w, r, "that sign-in was used already, expired, or never started: "+back.again)
	case !bound || ch.user != user:
		s.configAgain(w, r, "that sign-in was raised for something else: "+back.again)
	case !s.freshSession(ctx, ch.at):
		s.configAgain(w, r, "that sign-in is not fresh: the gateway authenticated before the toggle's challenge, or outside its window. "+back.sentence())
	case !s.consumeFresh(state, ch, user, jwtIdentityOf(ctx).authTime):
		s.configAgain(w, r, "that sign-in was used already, expired, or never started: "+back.again)
	default:
		settings, err := s.st.Settings(ctx)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if settings[store.HostedSetting] != "true" {
			s.configAgain(w, r, back.terminal)
			return
		}
		back.write()
	}
}

// writeDelegation sets the switch to step as the request's user, in one store
// write that sets nothing else, and lands on the hub.
func (s *Server) writeDelegation(w http.ResponseWriter, r *http.Request, step store.DelegationStep) {
	ctx := r.Context()
	if err := s.st.SetSetting(ctx, store.DelegationSetting, step.String(), s.acting(ctx)); err != nil {
		s.configAgain(w, r, err.Error())
		return
	}
	redirect(w, r, "/config")
}

// configAgain re-reads the Config hub after a POST that wrote nothing,
// with the reason on the redrawn page.
func (s *Server) configAgain(w http.ResponseWriter, r *http.Request, why string) {
	s.config(w, r, why)
}

// DelegationPage is a delegated record's page (/delegations/{id}). Its
// record is the view, whose JSON carries a pack apply's objects whole under
// plan; the template reads the merged record's fields through it.
type DelegationPage struct {
	Record *store.DelegationView `json:"record"`
	// Member is the yardmaster the record names as /crew has it, for the
	// conversation's head the record stands under; absent where it has left
	// the crew.
	Member *CrewRow `json:"member,omitempty"`
}

// Party is the conversation's head the record stands under: the yardmaster's
// name and, where it is still a crew member, its state.
func (d DelegationPage) Party() TalkHead {
	head := TalkHead{Name: d.Record.Yardmaster, Member: d.Member}
	if d.Member != nil {
		member := d.Member.CrewMember
		// The row accounts for a lost daemon; the stored session may still say
		// running even though the page must not show its stale status.
		member.State, member.Status = d.Member.State, d.Member.Status
		head.State = memberStatus(member)
	}
	return head
}

// Day is the words of the day the record's letter stands under.
func (d DelegationPage) Day() string { return dayWords(d.Record.At, time.Now(), time.Local) }

// PackNoun names the record's line, connector or frame for page labels.
func (d DelegationPage) PackNoun() string {
	if d.Record.Import != nil {
		return pack.RecordNoun(*d.Record.Import)
	}
	if !strings.Contains(d.Record.Of, " in depot ") {
		for _, o := range d.Record.DelegatedBody.Objects {
			if o.Kind == "source" {
				return "connector"
			}
		}
	}
	return "line"
}

// DelegationList is the delegated records' page (/delegations): the records
// newest first, as yardr delegation list --json prints them. No record's blob
// is read for it: a record kept in one carries its ref and no body.
type DelegationList struct {
	Records []store.Delegation `json:"records"`
}

// Line is the stage head's line under the title.
func (d DelegationList) Line() string {
	return countWords(len(d.Records), "record", "records") + ", the newest first"
}

// delegationNotFound answers a delegated record's page, or the list of them,
// to anyone who may not read it: a page that is not there, whether or not any
// record is.
func (s *Server) delegationNotFound(w http.ResponseWriter, r *http.Request) {
	s.respond(w, r, Page{Status: http.StatusNotFound, Template: "error", Title: "Not found",
		Data: errorData{Error: "no such delegated record"}})
}

// handleDelegations serves the delegated records to an operator, any
// operator's, and answers anyone else not found, as the store's read does.
func (s *Server) handleDelegations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.isOperator(ctx) {
		s.delegationNotFound(w, r)
		return
	}
	recs, err := s.st.Delegations(ctx, s.acting(ctx), 0)
	if errors.Is(err, store.ErrNotFound) {
		s.delegationNotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respond(w, r, Page{Template: "delegations", Kind: "table", Title: "Delegated records", Data: DelegationList{Records: recs}})
}

// handleDelegation serves the delegated record id to an operator, the
// one it was for or another, and answers anyone else not found, as the
// store's read does.
func (s *Server) handleDelegation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 || !s.isOperator(ctx) {
		s.delegationNotFound(w, r)
		return
	}
	rec, err := s.st.Delegation(ctx, id, s.acting(ctx))
	if errors.Is(err, store.ErrNotFound) {
		s.delegationNotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	if rec.Blob != nil {
		body, err := s.st.DelegationBlob(ctx, id, s.acting(ctx))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		rec.DelegatedBody = *body
	}
	// The member the record names, for the head: the row stands open in Crew's
	// list where it is still one, and none does where it has left.
	rows, err := s.crewRows(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page := DelegationPage{Record: store.ViewDelegation(rec)}
	if i := slices.IndexFunc(rows, func(r CrewRow) bool { return r.Name == rec.Yardmaster }); i >= 0 {
		page.Member = &rows[i]
	}
	s.respond(w, r, Page{Template: "delegation", Kind: "talk", Title: fmt.Sprintf("Delegated record %d", id), Data: page, crew: rows, with: rec.Yardmaster})
}
