package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"yardr.dev/yardr/internal/store"
)

// tellNotes tells the live session s about a note written on its bead by
// anyone but it: the oldest one it has not been told of and not read. The
// telling is a crew member's nudge (see nudge), as its next prompt: who
// wrote the note and how to read it, never the note's text, which the
// agent reads from the yard. Text in a pane is taken as instructions, so a
// note's own words never go there.
//
// It is told when the agent is idle, and never interrupts a turn: a busy
// agent's notes wait, and one per pass is told, so each is read before the
// next is typed. A session stopped by a usage limit is told nothing until
// it recovers: a rate-limited agent cannot read the note. A
// runner with no agent to tell (exec, manual, peer) has nothing to wait
// for, as a crew member's nudge has: the note is marked told at once. If
// the session ends first, nothing is sent, and the note shows as untold.
//
// How the telling goes depends on the pane. Where it shows the prompt of
// its harness it is typed, as ever; where it shows none, or none yardr
// can read (the harness idle at a prompt herdr cannot see, a shell of its
// own, a kind whose marks are unknown), it goes through herdr, which
// submits it itself. The note_told event says which way with delivery. A
// telling neither way takes is marked untold, with why, and the yardmaster
// hears it (note_untold is of the class attention): the note then says
// "could not be told", and "will be told" is said no more. A session whose
// first prompt was given up is ended before it is told anything (see
// promptGaveUp). A telling that stalls, typed with herdr seeing the agent
// start on nothing, is no telling: the session is held (see holdStalled),
// the note stays due, and it is told once a person lifts the hold.
func (d *Dispatcher) tellNotes(ctx context.Context, r Runner, s *store.Session) error {
	notes, err := d.Store.Notes(ctx, s.Bead)
	if err != nil {
		return err
	}
	var untold *store.Note
	for i := range notes {
		if n := &notes[i]; n.Notify == s.ID && !n.Told && !n.Acked && n.Untold == "" {
			untold = n
			break
		}
	}
	if untold == nil {
		return nil
	}
	if _, ok := r.(Nudger); !ok {
		return d.Store.MarkNoteTold(ctx, s.Bead, untold.Seq, s.ID, "")
	}
	if st := d.status[s.ID]; st != "idle" && st != "done" {
		return nil
	}
	direct := !d.paneHasPrompt(ctx, r, s.Handle)
	if s.Handle[store.PendingPrompt] != nil && !direct {
		// The first prompt goes first while the harness screen is up.
		return nil
	}
	if s.Handle[harnessPrompted] != nil {
		// The reset prompt is not known taken: a nudge's Enter may answer
		// something the harness asks first (see nudge).
		return nil
	}
	if _, waits := handleTime(s.Handle, harnessResetAt); waits || quotaHeld(s.Handle) {
		// A quota-stopped agent cannot read a note, even without a known reset.
		return nil
	}
	author := noteAuthor(untold.Author)
	text := fmt.Sprintf("yardr: a note (note %d) was added to your bead by %s: read it with `yardr bead show %s`, and ack it with `yardr bead note %s --ack %d`.",
		untold.Seq, author, s.Bead, s.Bead, untold.Seq)
	told, delivery, err := d.nudgeSession(ctx, r, s, text)
	switch {
	case err != nil:
		// Neither way took it, for good: waiting changes nothing, and one
		// bad telling must not fail the pass for every other bead.
		d.Log.Warn("note could not be told", "bead", s.Bead, "note", untold.Seq, "session", s.ID, "err", err)
		return d.Store.MarkNoteUntold(ctx, s.Bead, untold.Seq, s.ID, err.Error())
	case !told:
		return nil
	default:
		return d.Store.MarkNoteTold(ctx, s.Bead, untold.Seq, s.ID, delivery)
	}
}

// paneHasPrompt reports whether the pane of handle shows the prompt of its
// harness: its screen is up, with an input to type into. A screen yardr
// cannot read (an unknown kind, no pane, one that cannot be read) says it
// does not: the telling goes through herdr, which submits it itself.
//
// Found live (yardr-1h6r): Muse draws its own hint where its input is,
// which reads as text someone left, so a telling typed into the pane of a
// kind whose marks are unknown (no muse.yaml) waits behind it for as long
// as it sits there, and no note_untold says why. A runner with no
// ScreenWatcher still says it does: a telling then goes as it did before
// yardr looked, typed with herdr's wait.
func (d *Dispatcher) paneHasPrompt(ctx context.Context, r Runner, handle map[string]any) bool {
	if sw, ok := r.(ScreenWatcher); ok {
		up, known := sw.HarnessScreen(ctx, handle)
		return known && up
	}
	return true
}

// noteAuthor is a note's author as the nudge names it: the store holds
// the writer's own word as written, so only what reads as a name (one word
// of letters, digits and "-", "_", ".", "@") is typed. Anyone else's is on
// the bead, where the agent reads it.
func noteAuthor(author string) string {
	const unnamed = "someone (the bead says who)"
	if author == "" || len(author) > 64 {
		return unnamed
	}
	for _, r := range author {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-_.@", r) {
			return unnamed
		}
	}
	return author
}

// nudgeSession sends text to the agent of the bead session s as its next
// prompt: typed where the pane shows its harness's prompt (held at a dialog
// or login screen), or submitted directly through herdr otherwise. A
// session held after a stalled send is told nothing, and a send that stalls
// holds it and is not told. d.status carries the session's runner status,
// so a held nudge is marked under "noteheld:"+id and dropped with the
// session (see forget).
func (d *Dispatcher) nudgeSession(ctx context.Context, r Runner, s *store.Session, text string) (told bool, delivery string, err error) {
	n, ok := r.(Nudger)
	if !ok {
		return true, "", nil
	}
	if s.Handle[store.NudgeStalled] != nil {
		return false, "", nil // a stalled send holds the session: told once a person lifts the hold
	}
	key := s.ID
	who := map[string]any{"session": s.ID}
	if !d.paneHasPrompt(ctx, r, s.Handle) {
		return d.nudgeDirect(ctx, r, s, text)
	}
	if held, why := d.inputHeld(ctx, r, key, s.Handle); held {
		if why.tells() {
			d.nudgeHeld(ctx, s.Bead, who, s.Handle, "a nudge", why)
		}
		return false, "", nil
	}
	stalled, err := typeText(ctx, n, s.Handle, text)
	if errors.Is(err, ErrAgentBlocked) {
		d.holdSessionNudge(ctx, s, key)
		return false, "", nil
	}
	if err != nil {
		if IsRuntime(err) {
			// herdr itself is down: the telling waits, like every
			// other delivery, and is not marked untold for it.
			return false, "", nil
		}
		return false, "", err
	}
	delete(d.status, "noteheld:"+key)
	if stalled {
		// Not seen taken, so not told: the note stays due.
		d.holdStalled(ctx, s, "a nudge")
		if _, why := d.dialogAt(ctx, r, key, s.Handle); why.tells() {
			d.nudgeHeld(ctx, s.Bead, who, s.Handle, "the nudge yardr typed", why)
		}
		return false, "", nil
	}
	return true, DeliveryTyped, nil
}

// nudgeDirect submits text to the agent of the bead session s through
// herdr, for a pane that shows no prompt of its harness. A runner with no
// direct way is nudged as ever: herdr's wait then says what the agent did
// with it, as for a pane that shows one.
func (d *Dispatcher) nudgeDirect(ctx context.Context, r Runner, s *store.Session, text string) (told bool, delivery string, err error) {
	var stalled bool
	if dn, ok := r.(DirectNudger); ok {
		err = dn.NudgeDirect(ctx, s.Handle, text)
	} else {
		n, _ := r.(Nudger)
		stalled, err = typeText(ctx, n, s.Handle, text)
	}
	if errors.Is(err, ErrAgentBlocked) {
		d.holdSessionNudge(ctx, s, s.ID)
		return false, "", nil
	} else if err != nil {
		if IsRuntime(err) {
			return false, "", nil
		}
		return false, "", err
	}
	if stalled {
		d.holdStalled(ctx, s, "a nudge")
		return false, "", nil
	}
	delete(d.status, "noteheld:"+s.ID)
	return true, DeliveryAgentPrompt, nil
}

// holdSessionNudge marks the session's nudge held at a dialog, once for as
// long as nothing is typed: at a dialog a nudge's Enter would answer, so
// it is typed once the dialog is gone.
func (d *Dispatcher) holdSessionNudge(ctx context.Context, s *store.Session, key string) {
	if held := "noteheld:" + key; d.status[held] != nudgeAtDialog {
		d.status[held] = nudgeAtDialog
		data := map[string]any{"session": s.ID, "reason": "the agent is at a dialog, so a nudge is not typed there: " +
			"its Enter would answer the dialog. It is typed once the dialog is gone. Answer it in its pane"}
		if pane, _ := s.Handle["pane"].(string); pane != "" {
			data["pane"] = pane
		}
		d.Log.Warn("a dialog in the agent's pane holds back a nudge", "session", s.ID)
		_ = d.Store.LogDispatch(ctx, s.Bead, "nudge_held", actor, data)
	}
}
