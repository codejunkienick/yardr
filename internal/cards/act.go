package cards

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// ActCard makes the write req.Action stands for on the card req.ID, as
// actor. The card is read again first: a turn, held count or revision that
// is not the card's now is refused as stale (store.ErrConflict, `conflict`),
// and an action the card does not offer the caller is refused, so nothing
// is made that Cards would not have offered. Every ask write (answers,
// put-aside, decline, take-back, approvals and secret giving) checks the
// turn again inside its own store write; a mapping card's pick and decline
// also check its held count, and a move and a preview's decision check
// their revision. A field the action does not take is refused, including
// held on a non-mapping card.
func (s Source) ActCard(ctx context.Context, req CardAction, actor string) (*CardActionResult, error) {
	if actor == "" {
		return nil, errors.New("actor: who acts is required")
	}
	method, ok := Writes[req.Action]
	if !ok {
		return nil, errors.New("action: not one of pick, words, defer, decline, take_back, approve, give_secret, move, approve_preview, refuse_preview")
	}
	for _, f := range req.given {
		if f != "id" && f != "action" && !slices.Contains(takes[req.Action], f) {
			return nil, fmt.Errorf("req: %s takes no %s (it takes id, action, %s)", req.Action, f, strings.Join(takes[req.Action], ", "))
		}
	}
	r, err := s.reader(ctx, actor, actor)
	if err != nil {
		return nil, err
	}
	if err := r.allow(method); err != nil {
		return nil, err
	}
	c, err := r.card(req.ID)
	if errors.Is(err, store.ErrNotFound) && req.Action == "move" && req.Revision != "" {
		// A move takes its card away: a retry of it is refused as stale,
		// as every other write's retry is, where the caller sees the bead.
		if v, verr := r.view(strings.TrimPrefix(req.ID, "move:")); verr == nil && v != nil {
			return nil, fmt.Errorf("card %s stands no more: read it again: %w", req.ID, store.ErrConflict)
		}
	}
	if err != nil {
		return nil, err
	}
	stale := func(what, read, now string) error {
		return fmt.Errorf("card %s: read at %s %s, now at %s: read it again: %w", c.ID, what, read, now, store.ErrConflict)
	}
	turn, held := 0, 0
	switch c.Kind {
	case cardMove, cardPreview:
		if req.Revision == "" {
			return nil, errors.New("revision: the card's revision is required")
		}
		if req.Revision != c.Revision {
			return nil, stale("revision", req.Revision, c.Revision)
		}
	default:
		if req.Turn == nil {
			return nil, errors.New("turn: the card's turn is required")
		}
		if turn = *req.Turn; turn != c.Turn {
			return nil, stale("turn", strconv.Itoa(turn), strconv.Itoa(c.Turn))
		}
		// The held count guards what a mapping card's pick delivers and
		// its decline drops, as their writes do (DeclineAskExpected).
		// Any other card refuses held so nothing is silently ignored.
		if c.Held != nil && (req.Action == "pick" || req.Action == "decline") {
			if req.Held == nil {
				return nil, errors.New("held: the card's held count is required")
			}
			if held = *req.Held; held != *c.Held {
				return nil, stale("held", strconv.Itoa(held), strconv.Itoa(*c.Held))
			}
		} else if req.Held != nil || slices.Contains(req.given, "held") {
			return nil, fmt.Errorf("req: %s on %s takes no held", req.Action, c.ID)
		}
	}
	if c.State != store.AskOpen.String() && !slices.ContainsFunc(c.Actions, func(a CardActionSpec) bool { return a.Action == req.Action }) {
		return nil, fmt.Errorf("card %s is %s now: read it again: %w", c.ID, c.State, store.ErrConflict)
	}
	if !slices.ContainsFunc(c.Actions, func(a CardActionSpec) bool { return a.Action == req.Action }) {
		return nil, fmt.Errorf("card %s does not offer %s to %s", c.ID, req.Action, actor)
	}
	res := &CardActionResult{ID: c.ID, Action: req.Action}
	switch req.Action {
	case "pick", "words":
		err = s.Store.AnswerAskExpected(ctx, c.Bead, c.Ask, turn, req.Option, req.Words, actor, req.Weighed, held)
	case "defer":
		err = s.Store.DeferAskExpected(ctx, c.Bead, c.Ask, turn, actor)
	case "decline":
		err = s.Store.DeclineAskExpected(ctx, c.Bead, c.Ask, turn, req.Words, actor, held)
	case "take_back":
		err = s.Store.TakeBackAsk(store.ExpectAskTurn(ctx, turn), c.Bead, c.Ask, req.Words, actor)
	case "approve":
		res.Approved, err = s.Store.ApproveAsk(store.ExpectAskTurn(ctx, turn), c.Bead, c.Ask, actor, req.Weighed, req.Values)
		res.CarryPending = err == nil && res.Approved.Result == store.CarryPending
	case "give_secret":
		res.Keyed, err = s.Store.GiveSecret(store.ExpectAskTurn(ctx, turn), c.Bead, c.Ask, req.Values, actor, req.Weighed)
	case "move":
		res.Moved, err = s.Store.MoveBead(ctx, c.Bead, req.Outcome, req.To, req.Note, req.Revision, actor)
	case "approve_preview":
		res.Preview, err = s.Store.ApprovePreview(store.ExpectPreview(ctx, req.Revision), c.Title, actor)
	case "refuse_preview":
		res.Preview, err = s.Store.RefusePreview(store.ExpectPreview(ctx, req.Revision), c.Title, actor)
	}
	if err != nil {
		return nil, err
	}
	// A card that stands no more after its write (a moved bead) was
	// answered by it.
	res.State = store.AskAnswered.String()
	if after, err := r.fresh().card(c.ID); err == nil {
		res.State, res.Turn = after.State, after.Turn
	}
	return res, nil
}
