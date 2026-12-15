package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
)

// The pairing pages: where a person pairs their own first device on a
// hosted yard, with no operator (design yardr-efar 3.4). Four requests,
// each the viewer's own and nothing more: the page (a form naming a
// device, and the viewer's open pairing cards), its POST (files the
// viewer's own card), a card's POST (starts its approval: the fresh
// sign-in) and the sign-in's return (approves, and answers with the
// pairing's QR code). The edge admits a member to these and to the assets
// alone, so they read the viewer no bead: a card is drawn from its ask's
// words, with no bead title, stage or topic and no link to a bead, in the
// bare shell, which counts nothing and streams nothing. A card is found in
// the viewer's own queue and must be a pairing asked of them for them
// (pairingOwn); any other number, another's card, a card that is no
// pairing or no ask at all, is answered in the same words, so a guessed
// number says nothing. The approval is the bead page's own (approveStrong,
// approveFresh) through the pairing door, on the bead the card stands on as
// the challenge stored it. Operators and members pair here alike. The pages
// exist in JWT mode alone: the signed-in session names the user they speak
// to, and no request names another.

// The pages' refusals, in the words a person is told them in.
const (
	// pairingNotHosted is why a yard that is not hosted files no card here:
	// only a hosted yard approves a weighty card on its web.
	pairingNotHosted = "Only a hosted yard pairs a first device from this page. Ask the yard's operator to pair your device."
	// pairingHasDevice is why a person with a device files no card here: the
	// page is for a first device.
	pairingHasDevice = "You have a device paired already. Pair another from it, or ask the yard's operator."
	// pairingNotYours answers every number that is not an open pairing card
	// of the viewer's own, whatever it is instead.
	pairingNotYours = "That is no open pairing card of yours. Ask for a pairing again on this page."
)

// Pairing is the pairing page: who it speaks to, whether it files a card
// for them, and their open pairing cards.
type Pairing struct {
	// As is the yard user the visitor is signed in as.
	As string `json:"as"`
	// Refused is why the page files no card for the visitor, "" where its
	// form stands.
	Refused string `json:"refused,omitempty"`
	// Asks are the visitor's open pairing cards, oldest first.
	Asks []PairingAsk `json:"asks"`
	// Error is why the last POST filed or approved nothing.
	Error string `json:"error,omitempty"`
	cards []AskCard
}

// PairingAsk is one open pairing card of the visitor's, as the page's JSON
// names it: the ask's number and question, and no bead.
type PairingAsk struct {
	Ask      uint64 `json:"ask"`
	Question string `json:"question"`
}

// Cards are the visitor's open pairing cards as the ask partial draws them.
func (p Pairing) Cards() []AskCard { return p.cards }

// pairingPage reads the pairing page for user.
func (s *Server) pairingPage(ctx context.Context, user string) (Pairing, error) {
	d := Pairing{As: user, Asks: []PairingAsk{}}
	var err error
	if d.Refused, err = s.pairingRefusal(ctx, user); err != nil {
		return Pairing{}, err
	}
	q, err := s.st.UserAsks(ctx, user, user, user)
	if err != nil {
		return Pairing{}, err
	}
	gate := s.holdsGate(ctx)
	yard := s.yardName(ctx)
	operator := s.isOperator(ctx)
	for _, o := range q.Open {
		if o.Run == nil || !store.IsDevicePairRun(o.Run.Argv) {
			continue
		}
		bead, a, ok, err := s.ownPairing(ctx, user, o.Ask)
		if err != nil {
			return Pairing{}, err
		}
		if ok {
			if !operator {
				rpc.MemberAsk(&a)
			}
			d.Asks = append(d.Asks, PairingAsk{Ask: a.Ask, Question: a.Question})
			d.cards = append(d.cards, pairingCard(bead, a, yard, gate))
		}
	}
	return d, nil
}

// pairingRefusal is why the page files no card for user, "" where it does:
// on a hosted yard alone, for a person with no device yet.
func (s *Server) pairingRefusal(ctx context.Context, user string) (string, error) {
	if !s.holdsGate(ctx) {
		return pairingNotHosted, nil
	}
	devices, err := s.st.Devices(ctx, user)
	if err != nil {
		return "", err
	}
	if len(devices) > 0 {
		return pairingHasDevice, nil
	}
	return "", nil
}

// ownPairing is ask n when it is open in user's own queue and a device
// pairing asked of them for them (pairingOwn), with the bead it stands on:
// ok false for any other number, which the pages answer alike.
func (s *Server) ownPairing(ctx context.Context, user string, n uint64) (bead string, ask store.BeadAsk, ok bool, err error) {
	q, err := s.st.UserAsks(ctx, user, user, user)
	if err != nil {
		return "", store.BeadAsk{}, false, err
	}
	for _, o := range q.Open {
		if o.Ask != n || o.Run == nil || !store.IsDevicePairRun(o.Run.Argv) {
			continue
		}
		asks, err := s.openBeadAsks(ctx, o.Bead)
		if err != nil {
			return "", store.BeadAsk{}, false, err
		}
		for _, a := range asks {
			if a.Ask == n && pairingOwn(a, user) {
				return o.Bead, a, true, nil
			}
		}
	}
	return "", store.BeadAsk{}, false, nil
}

// pairingCard is a pairing card as the pairing page draws it: the bead
// page's card from the ask's words, with no about line naming the bead and
// none of the bead page's form, since the page posts the approval itself.
func pairingCard(bead string, a store.BeadAsk, yard string, gate bool) AskCard {
	c := AskCard{Bead: bead, Ask: a.Ask, OnBead: true, Yard: yard,
		Weight: lettered(a.Weight), Question: a.Question, Age: age(time.Since(a.Since)),
		Asker: a.Asker, Context: a.Context, Says: true, User: a.To, Approve: gate}
	c.Run = &cardRun{Command: a.Run.Command, Does: a.Run.Does, Back: a.Run.Back, BackBy: a.Run.BackBy, Door: pairingDoorLine}
	return c
}

// pairingDoor is the pairing pages' approval door for ask: a refusal
// redraws the pairing page, the sign-in returns to the pairing pages'
// return, and the pairing's answer names no bead.
func (s *Server) pairingDoor(ask uint64) approvalDoor {
	return approvalDoor{
		again:   s.pairingAgain,
		back:    "/pairing/fresh/" + strconv.FormatUint(ask, 10) + "/",
		landing: "/pairing",
		pairing: true,
	}
}

// pairingAgain redraws the pairing page with why the request filed or
// approved nothing, as 200 so a form puts it in place.
func (s *Server) pairingAgain(w http.ResponseWriter, r *http.Request, why string) {
	d, err := s.pairingPage(r.Context(), s.acting(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Error = why
	s.respondPairing(w, r, d)
}

func (s *Server) respondPairing(w http.ResponseWriter, r *http.Request, d Pairing) {
	s.respond(w, r, Page{Template: "pairing", Title: "Pair a device", Data: d, bare: true})
}

// refusePairing answers a pairing request on a view that is not in JWT
// mode: the page is the signed-in visitor's, and no other view has one.
func (s *Server) refusePairing(w http.ResponseWriter, r *http.Request) {
	s.respond(w, r, Page{Status: http.StatusForbidden, Template: "error", Title: "Forbidden",
		Data: errorData{Error: "device pairing is on the signed-in view only: this view has no signed-in user to pair a device for"}})
}

// pairingPost reports whether a POST to the pairing pages may go on: in JWT
// mode, from the view's own pages. It has answered the request where not.
func (s *Server) pairingPost(w http.ResponseWriter, r *http.Request) bool {
	if s.jwt == nil {
		s.refusePairing(w, r)
		return false
	}
	if origin := r.Header.Get("Origin"); !ownOrigin(origin, r.Host) {
		http.Error(w, "yardr web takes a pairing only from its own pages: the request's origin is "+quoted(origin)+", not this view's. A page on another site cannot pair a device as this view's user",
			http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) handlePairing(w http.ResponseWriter, r *http.Request) {
	if s.jwt == nil {
		s.refusePairing(w, r)
		return
	}
	d, err := s.pairingPage(r.Context(), s.acting(r.Context()))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respondPairing(w, r, d)
}

// handlePairingPost files the visitor's own pairing card for the device
// the form names, and draws the page again with it: for the signed-in
// user alone, whatever else the request names, and only where the page
// offers its form. A card the yard asked of them already stands in its
// place (DevicePairAskOwn).
func (s *Server) handlePairingPost(w http.ResponseWriter, r *http.Request) {
	if !s.pairingPost(w, r) {
		return
	}
	ctx := r.Context()
	user := s.acting(ctx)
	why, err := s.pairingRefusal(ctx, user)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if why != "" {
		s.pairingAgain(w, r, why)
		return
	}
	device := strings.TrimSpace(r.PostFormValue("device"))
	if device == "" {
		s.pairingAgain(w, r, "Name the device to pair, in one word: phone, say.")
		return
	}
	if _, err := s.st.DevicePairAskOwn(ctx, user, device); err != nil {
		s.pairingAgain(w, r, err.Error())
		return
	}
	s.pairingAgain(w, r, "")
}

// handlePairingApprove starts the approval of the visitor's own pairing
// card: the bead page's approval, through the pairing door.
func (s *Server) handlePairingApprove(w http.ResponseWriter, r *http.Request) {
	if !s.pairingPost(w, r) {
		return
	}
	ctx := r.Context()
	user := s.acting(ctx)
	n, err := strconv.ParseUint(r.PathValue("ask"), 10, 64)
	if err != nil || n == 0 {
		s.pairingAgain(w, r, pairingNotYours)
		return
	}
	bead, ask, ok, err := s.ownPairing(ctx, user, n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok {
		s.pairingAgain(w, r, pairingNotYours)
		return
	}
	s.approveStrong(w, r, bead, ask, nil, s.pairingDoor(n))
}

// handlePairingFresh takes the gateway's return after a pairing card's
// sign-in: the one-use state its approval minted, bound to the card and
// raised by the pairing pages. It approves the card as it stands now in
// the visitor's own queue, on the bead the challenge stored, and answers
// with the pairing's QR code; a replayed, foreign or stale return, or a
// card that moved on, redraws the page with the reason.
func (s *Server) handlePairingFresh(w http.ResponseWriter, r *http.Request) {
	if s.jwt == nil {
		s.refusePairing(w, r)
		return
	}
	ctx := r.Context()
	user := s.acting(ctx)
	n, err := strconv.ParseUint(r.PathValue("ask"), 10, 64)
	if err != nil || n == 0 {
		s.pairingAgain(w, r, pairingNotYours)
		return
	}
	state := r.PathValue("state")
	ch, ok := s.lookupFresh(state)
	if !ok {
		s.pairingAgain(w, r, "that sign-in was used already, expired, or never started: approve the card again")
		return
	}
	if !ch.pairing || ch.ask != n || ch.user != user {
		s.pairingAgain(w, r, "that sign-in was raised for another card: approve this one again")
		return
	}
	bead, ask, ok, err := s.ownPairing(ctx, user, n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !ok || bead != ch.bead {
		s.pairingAgain(w, r, pairingNotYours)
		return
	}
	s.approveFresh(w, r, state, ch, ask, user, s.pairingDoor(n))
}

// handlePairingPNG answers the address of the QR image the pairing page
// once served. The QR is drawn in the approval's answer alone now, and
// served at no address: it answers 404, with that reason in its body.
func (s *Server) handlePairingPNG(w http.ResponseWriter, r *http.Request) {
	if s.jwt == nil {
		http.Error(w, "device pairing is on the signed-in view only", http.StatusForbidden)
		return
	}
	http.Error(w, "no pairing QR is served here: a pairing's QR code is drawn in its approval's answer alone", http.StatusNotFound)
}
