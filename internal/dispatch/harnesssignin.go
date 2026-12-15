package dispatch

import (
	"context"
	"maps"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// The operator's device starts a sign-in from Providers (ProviderStep's
// sign_in step) for a kind nothing may run yet, or one whose sessions lost
// their sign-in: no crew member need be marked not logged in to seat the
// lead. The server files the first ask, "How should <label> sign in?", on the
// providers journal, with one option per way of the kind alone, and marks it
// on the journal's metadata (store.JournalLoginAskKey) as a crew session's
// handle carries HarnessLoginAskKey. The daemon takes the lead up from that
// mark, as adoptLead takes up a seat's after a restart, and leads it as it
// leads a seat's: the same page, code, input, check and key asks, on the
// journal, and the same restarts once the login is made, of every session of
// the kind not logged in, which may be none.

// providersJournal is the bead the yard asks the provider steps on.
const providersJournal = "yard-providers"

// journalSeat is the seat of a sign-in asked for from Providers: the
// providers journal alone, with no crew member and the kind fixed.
func journalSeat(kind string) loginSeat {
	return loginSeat{journal: providersJournal, kind: kind}
}

// journalLogins takes up each sign-in the providers journal marks that no
// lead here carries: one asked for since the last pass, or one whose daemon
// stopped. It is carried at once, so an answer given while no daemon ran is
// acted on in this pass. Only the yard's own journal, and an ask on it the
// yard wrote, is taken up: any agent may write a bead's metadata. A kind
// whose login is led for a crew seat already has the journal's ask taken
// back: one login runs per kind, and ProviderStep hands out the seat's ask.
func (d *Dispatcher) journalLogins(ctx context.Context, rs []store.CrewMember) {
	b, err := d.Store.GetBead(ctx, providersJournal)
	if err != nil || b.Type != store.TypeJournal || b.CreatedBy == nil || *b.CreatedBy != actor {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(b.Metadata)) {
		kind, ok := strings.CutPrefix(key, store.HarnessLoginAskKey+":")
		mark, _ := b.Metadata[key].(map[string]any)
		if !ok || mark == nil {
			continue
		}
		seat := journalSeat(kind)
		mark = maps.Clone(mark)
		mark["journal"] = providersJournal
		if l := d.leads[kind]; l != nil {
			if l.seat.member == "" {
				continue
			}
			if state, _ := d.askState(ctx, providersJournal, markSeq(mark)); state == store.AskOpen || state == store.AskAside {
				_ = d.Store.TakeBackAsk(ctx, providersJournal, markSeq(mark), store.LoginEndedPrefix+"the yard leads this login for "+l.seat.who()+" already, on its journal", actor)
			}
			d.markLeadAsk(ctx, seat, nil)
			continue
		}
		if !d.yardAsked(ctx, kind, mark) {
			d.markLeadAsk(ctx, seat, nil)
			continue
		}
		if d.adoptLead(ctx, seat, mark) {
			d.carryLead(ctx, d.leads[kind], rs)
		}
	}
}

// yardAsked reports whether the ask a journal's mark names is one the yard
// wrote on that journal.
func (d *Dispatcher) yardAsked(ctx context.Context, kind string, mark map[string]any) bool {
	notes, err := d.Store.Notes(ctx, providersJournal)
	if err != nil {
		return false
	}
	return agents.IsProviderSignInAsk(kind, mark, notes)
}

// markSeq is the ask a login's mark names: a number as JSON read it back, or
// as this process wrote it.
func markSeq(mark map[string]any) uint64 {
	switch n := mark["ask"].(type) {
	case float64:
		return uint64(n)
	case uint64:
		return n
	}
	return 0
}

// markLeadAsk keeps the ask l waits on on its seat, or takes the mark off
// for nil: on the handle of a crew seat's session, and on the providers
// journal's metadata for the journal's seat.
func (d *Dispatcher) markLeadAsk(ctx context.Context, seat loginSeat, l *harnessLead) {
	var mark map[string]any
	if l != nil && l.ask != 0 {
		mark = map[string]any{"journal": l.seat.journal, "ask": l.ask, "step": l.step, "kind": l.kind}
	}
	if seat.member == "" {
		d.markJournalAsk(ctx, seat, mark)
		return
	}
	r, err := d.Store.GetCrew(ctx, seat.member)
	if err != nil {
		return
	}
	h := maps.Clone(r.Session(seat.user).Handle)
	if h == nil {
		h = map[string]any{}
	}
	if mark == nil {
		if h[HarnessLoginAskKey] == nil {
			return
		}
		delete(h, HarnessLoginAskKey)
	} else {
		h[HarnessLoginAskKey] = mark
	}
	if err := d.Store.SetCrewHandleFor(ctx, seat.member, seat.user, h); err != nil {
		d.Log.Warn("mark the login's ask on the crew session", "crew", seat.member, "err", err)
	}
}

// markJournalAsk keeps a journal seat's mark under its kind's key of the
// journal's metadata; nil leaves the key null, which marks nothing.
func (d *Dispatcher) markJournalAsk(ctx context.Context, seat loginSeat, mark map[string]any) {
	key := store.JournalLoginAskKey(seat.kind)
	b, err := d.Store.GetBead(ctx, seat.journal)
	if err != nil || (mark == nil && b.Metadata[key] == nil) {
		return
	}
	var v any
	if mark != nil {
		v = mark
	}
	if _, err := d.Store.UpdateBead(ctx, seat.journal, store.BeadPatch{Metadata: map[string]any{key: v}}, store.Expect{}, actor); err != nil {
		d.Log.Warn("mark the sign-in's ask on the providers journal", "kind", seat.kind, "err", err)
	}
}

// keyRestart says, on the ask for a key, which sessions start again on it.
func (s loginSeat) keyRestart() string {
	if s.member == "" {
		return "The yard starts every session not logged in on your login again on it at once."
	}
	return "The yard starts " + s.member + ", and every other session not logged in on your login, again on it at once."
}
