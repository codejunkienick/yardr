package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// declinedLine is a declined ask's end as every view shows it. Only a
// secret ask is declined without words. Who and why are one line, as
// letters only, so neither starts a line of its own where it is shown.
func declinedLine(a ResolvedAnswer) string {
	if a.Answer.Words == "" {
		return fmt.Sprintf("%s declined to give it", OneLine(a.Note.Author))
	}
	return fmt.Sprintf("%s declined to decide this: %s", OneLine(a.Note.Author), OneLine(a.Answer.Words))
}

// takenBackLine is a taken-back ask's end as every view shows it: who took
// it back and why, never as an answer of the person asked. One line, as
// letters only, so neither starts a line of its own where it is shown.
func takenBackLine(a ResolvedAnswer) string {
	return fmt.Sprintf("taken back by %s: %s", OneLine(a.Note.Author), OneLine(a.Answer.Words))
}

// TakeBackAsk ends an open or put-aside ask with an answer note by actor.
// It removes the ask from the person's open decisions and shows it as
// "taken back by <actor>: <reason>". The ask takes no further answers.
//
// The asker, the operator, or a stage ask's crew addressee may take it back.
// A bead@peer names a question another yard asked, which is taken back
// there. Copies in other yards are settled in the same write (settleCopies).
//
// From a session's or a crew member's pane, paneAuthor binds the actor to
// that session or crew member. A caller with ExpectTakeBackTurn takes back
// only the turn it read.
func (s *Store) TakeBackAsk(ctx context.Context, id string, seq uint64, reason, actor string) error {
	reason = strings.TrimSpace(reason)
	switch {
	case seq == 0:
		return fmt.Errorf("taking an ask back needs the ask: yardr bead ask --take-back %s <ask> - with why on stdin", id)
	case reason == "":
		return fmt.Errorf("taking ask %d back needs a reason, which the person reads in its place: yardr bead ask --take-back %s %d - with why on stdin", seq, id, seq)
	case strings.Contains(id, "@"):
		// A bead's handle never holds an "@" (validID).
		return fmt.Errorf("ask %d on %s was asked in another yard, and is taken back there by whoever asked it", seq, id)
	}
	return s.onAsk(ctx, id, seq, actor, "", func(w *wtx, row *beadRow, r *ResolvedAsk, actor string) error {
		expect := expectedAskTurn(ctx)
		if err := expect.check(row, r); err != nil {
			return err
		}
		switch r.State {
		case AskAnswered:
			return fmt.Errorf("ask %d is answered already: nothing is left to take back", seq)
		case AskDeclined:
			return fmt.Errorf("ask %d was declined: %s", seq, declinedLine(*r.Current))
		case AskTakenBack:
			return fmt.Errorf("ask %d is taken back already: %s", seq, takenBackLine(*r.Current))
		}
		ans := Answer{Ask: seq, Words: reason, TakeBack: true}
		text, err := json.Marshal(ans)
		if err != nil {
			return err
		}
		if _, err = w.addNoted(row, NoteAnswer, string(text), actor); err != nil {
			return err
		}
		// A mapping card taken back ends without an answer: what it
		// held goes with it, as it does when its bead closes. A settle
		// takes its cards back beside its own delivery (takeBackStage
		// in retireMappingCards), never through here.
		if r.Ask.Identity != nil {
			if err := w.dropHeld(row.UUID); err != nil {
				return err
			}
		}
		return w.settleCopies(row, ans, nil, "")
	})
}

// UseAsk records, before the act, what the asker is about to do on a limited
// pick, or writes nothing and says why no further use is allowed (pickLeft). The
// ask stays answered with the same pick: no card, queue or linked yard hears.
func (s *Store) UseAsk(ctx context.Context, id string, seq uint64, what, actor string) error {
	what = strings.TrimSpace(what)
	switch {
	case seq == 0 || what == "":
		return fmt.Errorf("a use needs the ask and what it is for: yardr bead ask --use %s <ask> - with that on stdin", id)
	case strings.Contains(id, "@"):
		return fmt.Errorf("ask %d on %s was asked in another yard, and its uses are recorded there by whoever asked it", seq, id)
	}
	return s.onAsk(ctx, id, seq, actor, fmt.Sprintf("record a use of ask %d", seq), func(w *wtx, row *beadRow, r *ResolvedAsk, actor string) error {
		if err := closedAskErr(seq, r, ""); err != nil {
			return err
		}
		if _, err := r.pickLeft(); err != nil {
			return err
		}
		text, err := json.Marshal(Answer{Ask: seq, Used: what})
		if err != nil {
			return err
		}
		_, err = w.addNoted(row, NoteAnswer, string(text), actor)
		return err
	})
}

// onAsk runs write, one of the asker's own on the ask seq of the bead id, once
// actor (paneAuthor) may take it back; does names the deed in the refusal.
func (s *Store) onAsk(ctx context.Context, id string, seq uint64, actor, does string, write func(*wtx, *beadRow, *ResolvedAsk, string) error) error {
	unlock := s.lockAsk(id, seq)
	defer unlock()
	return s.writeVia(ctx, func(w *wtx) error {
		actor, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		row, err := w.loadBead(id)
		if err != nil {
			return err
		}
		notes, err := beadNotes(w.Tx, row.UUID)
		if err != nil {
			return err
		}
		r, err := findAsk(row.ID, notes, seq, now())
		if err != nil {
			return err
		}
		if err := w.may(ctx, actor, ActTakeBackAsk, Object{Kind: KindAsk, Name: row.ID, Does: does, Seq: seq, Whose: r.Note.Author}); err != nil {
			return err
		}
		return write(w, row, r, actor)
	})
}
