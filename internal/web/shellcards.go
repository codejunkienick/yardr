package web

// The Shell cards switch in the hosted web (design yardr-dstz 3.6, its
// second door): whether the yardmaster may file a shell card, one line the
// yard runs as typed once the operator approves it. The Config hub shows the
// switch to an operator beside the delegation switch, with the sentence the
// app's own row says. Turning it off narrows, and takes only the operator
// check the hub itself makes; turning it on widens, and takes the strong-card
// gate a strong card's approval takes (approve.go): a fresh sign-in by this
// operator, held in a one-use state bound to the switch and spent on the
// write, which SetSwitch takes as the person's gate (weighed). Anywhere but a
// hosted web with a gateway the row has no control, and says where the switch
// is changed, as a strong card's approval does. The sign-in returns where the
// delegation switch's does (handleDelegationFresh), told apart by the name of
// its challenge.

import (
	"fmt"
	"net/http"
	"time"

	"yardr.dev/yardr/internal/store"
)

// switchChallenge is the card a switch's sign-in is bound to in freshPending,
// followed by the switch's key, as delegationChallenge is for the delegation
// switch's step: no bead's, so no card's sign-in returns to it, and its own
// returns to no card and to no step.
const switchChallenge = "config/switch/"

// ShellCards is the Shell cards switch as the Config hub draws it, for an
// operator alone.
type ShellCards struct {
	// Switch is the switch as it stands, "on" or "off": a yard that has never
	// set it reads as off.
	Switch string `json:"switch"`
	// Elsewhere is where the switch is changed, in words, where this window
	// cannot change it, and the page then draws no control: a yard that is
	// not hosted, or a view with no gateway to prove the sign-in that turning
	// it on takes. Empty where the page draws its control.
	Elsewhere string `json:"elsewhere,omitempty"`
}

// shellCardsTerminal is what a window that cannot change the switch says of
// where it is changed, as delegationTerminal says for the delegation switch:
// in footplate's settings, or on the yard's machine. on is the state it is
// turned to.
func shellCardsTerminal(on bool) string {
	way := "off"
	if on {
		way = "on"
	}
	return fmt.Sprintf("Turn it %s in footplate's settings or on the yard's machine with yardr settings set %s %t", way, store.ShellCardsSetting, on)
}

// shellCardsHere is whether this window can change the switch: the yard is
// hosted, and the view has a gateway to prove the fresh sign-in that turning
// it on takes. Off a hosted yard the person has footplate and a terminal, as
// for any strong card.
func (s *Server) shellCardsHere(settings map[string]string) bool {
	return s.jwt != nil && settings[store.HostedSetting] == "true"
}

// shellCardsRow is the switch as the hub draws it for an operator: as it
// stands, and where it is changed where this window cannot change it.
func (s *Server) shellCardsRow(settings map[string]string) *ShellCards {
	on := settings[store.ShellCardsSetting] == "true"
	row := &ShellCards{Switch: "off"}
	if on {
		row.Switch = "on"
	}
	if !s.shellCardsHere(settings) {
		row.Elsewhere = shellCardsTerminal(!on)
	}
	return row
}

// handleShellCardsPost takes the Config hub's Shell cards form: turn the
// switch on or off, as the request's user, who must be an operator. Off is
// written at once; on is raised under a fresh sign-in. Where this window has
// no control to draw it writes nothing and says where the switch is changed.
// It is registered only on a view that acts, as the other POST routes are.
func (s *Server) handleShellCardsPost(w http.ResponseWriter, r *http.Request) {
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes shell cards changes only from its own pages: the request's origin is "+quoted(origin)+", not this view's. A page on another site cannot turn shell cards on or off as this view's user",
			http.StatusForbidden)
		return
	}
	ctx := r.Context()
	if !s.isOperator(ctx) {
		s.configAgain(w, r, "shell cards are the operator's to turn on and off")
		return
	}
	var on bool
	switch action := r.PostFormValue("action"); action {
	case "on":
		on = true
	case "off":
	case "":
		s.configAgain(w, r, "on or off: the button names the change")
		return
	default:
		s.configAgain(w, r, fmt.Sprintf("no shell cards change is named %q", action))
		return
	}
	settings, err := s.st.Settings(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	switch {
	case !s.shellCardsHere(settings):
		s.configAgain(w, r, shellCardsTerminal(on))
	case on:
		s.raiseShellCards(w, r)
	default:
		s.writeShellCards(w, r, false)
	}
}

// raiseShellCards turns the switch on under a fresh sign-in, as
// raiseDelegation raises the delegation: at once where the session's last
// authentication is already a strong re-authentication by this operator
// inside the window, else after the gateway authenticates now, the one-use
// state returning to this switch alone. Nothing is written before then.
func (s *Server) raiseShellCards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := s.acting(ctx)
	if _, since, ok := s.strongAuth(ctx, user); ok && s.freshSession(ctx, since) {
		s.writeShellCards(w, r, true)
		return
	}
	state := freshState()
	s.putFresh(state, freshChallenge{bead: switchChallenge + store.ShellCardsSetting, user: user, at: time.Now()})
	freshRedirect(w, r, "/config/delegation/fresh/"+state)
}

// writeShellCards sets the switch as the request's user, in one SetSwitch
// that sets nothing else, and lands on the hub. On says it is weighed, and
// only the two callers that hold a fresh sign-in reach it: the person's gate
// in the hosted web is that sign-in, and SetSwitch refuses on without the
// word before it writes anything. Off narrows and says none.
func (s *Server) writeShellCards(w http.ResponseWriter, r *http.Request, on bool) {
	ctx := r.Context()
	if _, err := s.st.SetSwitch(ctx, store.ShellCardsSetting, on, s.acting(ctx), on); err != nil {
		s.configAgain(w, r, err.Error())
		return
	}
	redirect(w, r, "/config")
}
