package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
)

// loadBeadPageAsks puts the asks the request's user may answer, the sign-in
// codes and held identity messages they may read, on the bead page.
func (s *Server) loadBeadPageAsks(ctx context.Context, page *BeadPage, bead, actor string) error {
	asks, taken, aside, err := s.beadAsks(ctx, bead)
	if err != nil {
		return err
	}
	if !s.isOperator(ctx) {
		for _, list := range [][]store.BeadAsk{asks, taken, aside} {
			for i := range list {
				rpc.MemberAsk(&list[i])
			}
		}
	}
	page.Asks, page.Taken, page.Aside = asks, taken, aside
	if len(asks)+len(taken)+len(aside) > 0 {
		site, err := s.cardSite(ctx)
		if err != nil {
			return err
		}
		site.Operator = s.isOperator(ctx)
		page.site = site
	}
	// A code card put aside stands as an open one does, for its login waits on
	// it still, so the yard holds its code for both.
	for _, ask := range slices.Concat(asks, aside) {
		if !ask.ShowsCode {
			continue
		}
		// A code the yard no longer holds is the card's refusal line, not
		// the page's failure.
		if shown, err := s.st.LoginCode(ctx, bead, ask.Ask, actor); err == nil {
			if page.LoginCodes == nil {
				page.LoginCodes = map[uint64]string{}
			}
			page.LoginCodes[ask.Ask] = shown.Code
		}
	}
	// The yard keeps the messages held for a mapping card while it is put aside as
	// while it is open, so its card shows them.
	for _, ask := range slices.Concat(asks, aside) {
		if ask.Identity == nil {
			continue
		}
		payloads, err := s.st.IdentityHeldPayloads(ctx, bead, ask.Ask, actor)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if len(payloads) > 0 {
			page.HeldPayloads = map[uint64][]string{ask.Ask: payloads}
		}
		break
	}
	return nil
}

// AskPage is one card at its own address: the ask put to the viewer, open or
// put aside, drawn as the bead page draws it with its form; or any other ask of
// the bead, as the words its notes read, its answers and who gave them in them.
type AskPage struct {
	Bead  string `json:"bead"`
	Title string `json:"title"`
	Ask   uint64 `json:"ask"`
	// Card is the open or put-aside ask to the viewer, nil for an ask drawn
	// read-only.
	Card *AskCard `json:"-"`
	// Words are the ask's words with its answers, "" where Card is drawn.
	Words string `json:"words,omitempty"`
}

// Self is the bead's address, which the page's head links.
func (p AskPage) Self() string { return "/beads/" + url.PathEscape(p.Bead) }

func (s *Server) handleAskPage(w http.ResponseWriter, r *http.Request) {
	d, err := s.askPage(r.Context(), r.PathValue("id"), r.PathValue("ask"), r.Host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respond(w, r, Page{Template: "askpage", Kind: "bead", Title: fmt.Sprintf("%s · ask %d", d.Title, d.Ask), Data: d})
}

// askPage reads the bead's page as the viewer reads it, with its read check
// and its 404 for a bead they may not see, and keeps the one ask: so a card
// at its own address answers, approves and gives exactly as on its bead's
// page, and shows nothing the bead's page would not. A link to it names the
// card and carries no right. The card stands away from its bead's page, with
// its about line, and its form loads the bead it lands on.
func (s *Server) askPage(ctx context.Context, id, askWord, hostport string) (*AskPage, error) {
	p, err := s.beadPage(ctx, id, hostport)
	if err != nil {
		return nil, err
	}
	gone := fmt.Errorf("bead %s has no ask %s: %w", p.Bead.ID, askWord, store.ErrNotFound)
	seq, err := strconv.ParseUint(askWord, 10, 64)
	// One address for a card: 07 and +7 are not 7.
	if err != nil || strconv.FormatUint(seq, 10) != askWord {
		return nil, gone
	}
	d := &AskPage{Bead: p.Bead.ID, Title: p.Bead.Title, Ask: seq}
	for _, list := range [][]store.BeadAsk{p.Asks, p.Taken, p.Aside} {
		if i := slices.IndexFunc(list, func(a store.BeadAsk) bool { return a.Ask == seq }); i >= 0 {
			c := p.Card(list[i])
			c.OnBead, c.Title, c.Stage, c.Topic = false, p.Bead.Title, p.Bead.Stage, beadTopic(p.Bead.Labels)
			d.Card = &c
			return d, nil
		}
	}
	if d.Words = p.AskNotes.Words(seq); d.Words == "" {
		return nil, gone
	}
	return d, nil
}
