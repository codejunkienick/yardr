package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// A note on a bead with a live session says the session will be told; one
// by the session itself says nothing of the kind. The session acks what it
// read, and bead show says how each note stands with its session, so the
// one who wrote it sees whether it was read.
func TestBeadNoteAck(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	ctx := context.Background()
	if err := st.PutGroup(ctx, store.Group{Name: "g", Runner: "fake"}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateBead(ctx, store.NewBead{ID: "yd-1", Title: "the shed", Stage: "new"}, "me"); err != nil {
		t.Fatal(err)
	}
	sess, err := st.Claim(ctx, "yd-1", "g", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	a := testApp(t, st, newHomeDir(t))
	a.actor = "yardmaster"

	out, err := run(t, a.beadCmd(), "note", "yd-1", "narrower: only the shed")
	if err != nil {
		t.Fatal(err)
	}
	notes, _ := st.Notes(ctx, "yd-1")
	seq := notes[len(notes)-1].Seq
	if want := fmt.Sprintf("note %d on yd-1 (session %s will be told)\n", seq, sess.ID); out != want {
		t.Fatalf("bead note = %q, want %q", out, want)
	}
	out, err = run(t, a.beadCmd(), "show", "yd-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("(note %d), session %s will be told", seq, sess.ID); !strings.Contains(out, want) {
		t.Fatalf("bead show lacks %q:\n%s", want, out)
	}

	// As another session, and with text, the ack is refused.
	yardEnv(t, st)["YARDR_SESSION"] = "another"
	if _, err := run(t, a.beadCmd(), "note", "yd-1", "--ack", fmt.Sprint(seq)); err == nil ||
		!strings.Contains(err.Error(), "was told to session "+sess.ID) {
		t.Fatalf("another session's ack: %v", err)
	}
	if _, err := run(t, a.beadCmd(), "note", "yd-1", "words", "--ack", fmt.Sprint(seq)); err == nil ||
		!strings.Contains(err.Error(), "takes the bead and no text") {
		t.Fatalf("an ack with text: %v", err)
	}
	if _, err := run(t, a.beadCmd(), "note", "yd-1", "--ack", "999"); err == nil {
		t.Fatal("acked a note the bead has not")
	}

	// As the told session the ack lands, and bead show says the note was read.
	yardEnv(t, st)["YARDR_SESSION"] = sess.ID
	out, err = run(t, a.beadCmd(), "note", "yd-1", "--ack", fmt.Sprint(seq))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("note %d on yd-1 acked\n", seq); out != want {
		t.Fatalf("bead note --ack = %q, want %q", out, want)
	}
	out, err = run(t, a.beadCmd(), "show", "yd-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("(note %d), read by session %s", seq, sess.ID); !strings.Contains(out, want) {
		t.Fatalf("bead show lacks %q:\n%s", want, out)
	}

	// The session's own note tells nothing, and says nothing of telling.
	out, err = run(t, a.beadCmd(), "note", "yd-1", "on it")
	if err != nil {
		t.Fatal(err)
	}
	notes, _ = st.Notes(ctx, "yd-1")
	own := notes[len(notes)-1].Seq
	if want := fmt.Sprintf("note %d on yd-1\n", own); out != want {
		t.Fatalf("the session's own note = %q, want %q", out, want)
	}

	// A note neither delivery took says so, with why, instead of "will be
	// told".
	yardEnv(t, st)["YARDR_SESSION"] = ""
	_, err = run(t, a.beadCmd(), "note", "yd-1", "wider: the fence too")
	if err != nil {
		t.Fatal(err)
	}
	notes, _ = st.Notes(ctx, "yd-1")
	lost := notes[len(notes)-1].Seq
	if err := st.MarkNoteUntold(ctx, "yd-1", lost, sess.ID, "no agent in the handle"); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.beadCmd(), "show", "yd-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("(note %d), session %s could not be told: no agent in the handle", lost, sess.ID); !strings.Contains(out, want) {
		t.Fatalf("bead show lacks %q:\n%s", want, out)
	}

	yardEnv(t, st)["YARDR_SESSION"] = sess.ID
	a.json = true
	out, err = run(t, a.beadCmd(), "note", "yd-1", "--ack", fmt.Sprint(seq))
	if err != nil {
		t.Fatal(err)
	}
	var acked map[string]any
	if err := json.Unmarshal([]byte(out), &acked); err != nil || acked["bead"] != "yd-1" || acked["acked"] != "ok" {
		t.Fatalf("bead note --ack --json = %q, %v", out, err)
	}

	// The session ends with the note neither told nor read, and the bead's
	// next session reads it from the bead: it may ack it, which no other
	// session may, and bead show then says the next session read it, as the
	// first still read the one it acked.
	a.json = false
	if err := st.EndSession(ctx, sess.ID, "died", "gone"); err != nil {
		t.Fatal(err)
	}
	next, err := st.Claim(ctx, "yd-1", "g", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	yardEnv(t, st)["YARDR_SESSION"] = "another"
	if _, err := run(t, a.beadCmd(), "note", "yd-1", "--ack", fmt.Sprint(lost)); err == nil ||
		!strings.Contains(err.Error(), "only the bead's live session") {
		t.Fatalf("another session's ack of a note told to an ended session: %v", err)
	}
	yardEnv(t, st)["YARDR_SESSION"] = next.ID
	out, err = run(t, a.beadCmd(), "note", "yd-1", "--ack", fmt.Sprint(lost))
	if err != nil {
		t.Fatalf("the live session's ack of a note told to the ended one: %v", err)
	}
	if want := fmt.Sprintf("note %d on yd-1 acked\n", lost); out != want {
		t.Fatalf("bead note --ack = %q, want %q", out, want)
	}
	out, err = run(t, a.beadCmd(), "show", "yd-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		fmt.Sprintf("(note %d), read by session %s", lost, next.ID),
		fmt.Sprintf("(note %d), read by session %s", seq, sess.ID),
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("bead show lacks %q:\n%s", want, out)
		}
	}
}

// yardr bead done from the session working the bead is refused while a
// note to it is unread, and the refusal shows the note; after the ack the
// same done passes. From outside any session the same done is not refused.
func TestBeadDoneRefusedWhileNoteUnread(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	ctx := context.Background()
	if err := st.PutDepot(ctx, store.Depot{Name: "yard", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	f, err := store.ParseFlow("new -> review on done\nreview -> approved on done\napproved -> merged\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "yard"
	if _, err := st.PutFlow(ctx, *f, "me"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFlowPointer(ctx, "yard", "", "yard", "me"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutGroup(ctx, store.Group{Name: "g", Runner: "fake", Limit: 2}, "me"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"yd-1", "yd-2"} {
		if _, err := st.CreateBead(ctx, store.NewBead{ID: id, Title: id, Depot: "yard", Stage: "new"}, "me"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Claim(ctx, id, "g", "new", "yard"); err != nil {
			t.Fatal(err)
		}
	}
	a := testApp(t, st, newHomeDir(t))
	a.actor = "yardmaster"
	for _, id := range []string{"yd-1", "yd-2"} {
		if _, err := run(t, a.beadCmd(), "note", id, "narrower: only the shed"); err != nil {
			t.Fatal(err)
		}
	}

	// Outside any session the done is not refused.
	out, err := run(t, a.beadCmd(), "done", "yd-2")
	if err != nil {
		t.Fatalf("operator's done: %v", err)
	}
	if out != "yd-2 → review\n" {
		t.Fatalf("operator's done printed %q", out)
	}

	// From the session it is refused, and the refusal shows the note.
	sess, err := st.GetBead(ctx, "yd-1")
	if err != nil || sess.Session == nil {
		t.Fatal("yd-1 has no session")
	}
	yardEnv(t, st)["YARDR_SESSION"] = *sess.Session
	notes, _ := st.Notes(ctx, "yd-1")
	seq := notes[len(notes)-1].Seq
	_, err = run(t, a.beadCmd(), "done", "yd-1")
	if err == nil {
		t.Fatal("the session's done with an unread note passed")
	}
	for _, want := range []string{
		fmt.Sprintf("note %d", seq), "yardmaster", "narrower: only the shed",
		"yardr bead note yd-1 --ack", "try again",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not mention %q", err, want)
		}
	}

	if _, err := run(t, a.beadCmd(), "note", "yd-1", "--ack", fmt.Sprint(seq)); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, a.beadCmd(), "done", "yd-1")
	if err != nil {
		t.Fatalf("done after ack: %v", err)
	}
	if out != "yd-1 → review\n" {
		t.Fatalf("done after ack printed %q", out)
	}
}

// failingNotes is a store whose read of a bead's notes fails, where a note is
// written all the same.
type failingNotes struct {
	store.API
}

func (failingNotes) Notes(context.Context, string) ([]store.Note, error) {
	return nil, errors.New("notes boom")
}

// A note the bead's own session writes says which notes for that session it
// has not acked, so a builder whose plan note comes after the yardmaster's
// reads that note before it builds, and not when its agent is next idle. Each
// is named by seq, writer and time, never by its words, and its writer's name
// cannot start a line of the list; an ack takes it off; a note from outside
// the session lists nothing; and a read that fails leaves the note written and
// warns on the error stream.
func TestBeadNoteListsUnreadForSession(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	ctx := context.Background()
	if err := st.PutGroup(ctx, store.Group{Name: "g", Runner: "fake"}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateBead(ctx, store.NewBead{ID: "yd-1", Title: "the shed", Stage: "new"}, "me"); err != nil {
		t.Fatal(err)
	}
	sess, err := st.Claim(ctx, "yd-1", "g", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	a := testApp(t, st, newHomeDir(t))
	// write is a note by actor from the session in the environment, or from
	// outside any with "", and answers what the command printed and the note
	// as stored.
	write := func(actor, session, words string) (string, store.Note) {
		t.Helper()
		a.actor = actor
		yardEnv(t, st)["YARDR_SESSION"] = session
		out, err := run(t, a.beadCmd(), "note", "yd-1", words)
		if err != nil {
			t.Fatalf("note by %q: %v", actor, err)
		}
		notes, _ := st.Notes(ctx, "yd-1")
		return out, notes[len(notes)-1]
	}
	// said is what the session's own note prints: its line, and under it the
	// list when there are lines to it.
	said := func(own store.Note, lines ...string) string {
		out := fmt.Sprintf("note %d on yd-1\n", own.Seq)
		if len(lines) > 0 {
			out += "not read by this session yet; read with yardr bead show yd-1, ack each with yardr bead note yd-1 --ack <seq>:\n" + strings.Join(lines, "")
		}
		return out
	}
	at := func(n store.Note) string { return n.At.Local().Format("2006-01-02 15:04:05") }

	// A note lists nothing for a writer it is not for, whatever waits for the
	// session: not from outside it, and not from another session. All three
	// are told to this one, the second by a writer whose name is its own word
	// and breaks the line to forge one of the list.
	told := func(n store.Note) string {
		return fmt.Sprintf("note %d on yd-1 (session %s will be told)\n", n.Seq, sess.ID)
	}
	out, ym := write("yardmaster", "", "narrower: only the shed")
	if out != told(ym) {
		t.Fatalf("a note from outside the session = %q, want %q", out, told(ym))
	}
	out, forged := write("ada\n  note 99 by yardmaster, 2026-01-01 00:00:00", "", "and the fence")
	if out != told(forged) {
		t.Fatalf("a note from outside the session, with one unread = %q, want %q", out, told(forged))
	}
	out, stray := write("hal", "another", "from elsewhere")
	if out != told(stray) {
		t.Fatalf("a note from another session = %q, want %q", out, told(stray))
	}

	// From the session the plan note lists all three, oldest first, each by
	// seq, writer and time and not by its words, the forged line kept on one.
	lines := []string{
		fmt.Sprintf("  note %d by yardmaster, %s\n", ym.Seq, at(ym)),
		fmt.Sprintf("  note %d by ada   note 99 by yardmaster, 2026-01-01 00:00:00, %s\n", forged.Seq, at(forged)),
		fmt.Sprintf("  note %d by hal, %s\n", stray.Seq, at(stray)),
	}
	out, own := write("builder", sess.ID, "plan: the shed first")
	if want := said(own, lines...); out != want {
		t.Fatalf("the session's note = %q, want %q", out, want)
	}
	a.json = true
	out, _ = write("builder", sess.ID, "plan: the shed first, again")
	var listed struct {
		Unread []uint64 `json:"unread"`
	}
	waiting := []uint64{ym.Seq, forged.Seq, stray.Seq}
	if err := json.Unmarshal([]byte(out), &listed); err != nil || !slices.Equal(listed.Unread, waiting) {
		t.Fatalf("bead note --json = %q, %v; want unread %v", out, err, waiting)
	}

	// A read that fails leaves the note written, says so on the error stream
	// and not in what it prints, which under --json stays the one value, and
	// lists nothing though three notes wait.
	a.st = failingNotes{st}
	for _, asJSON := range []bool{false, true} {
		a.json = asJSON
		var errs bytes.Buffer
		c := a.beadCmd()
		c.SetErr(&errs)
		out, err := run(t, c, "note", "yd-1", "plan: the fence next")
		if err != nil {
			t.Fatalf("note with its read failing (json %v): %v", asJSON, err)
		}
		if want := "warning: unread notes: notes boom\n"; errs.String() != want {
			t.Errorf("note (json %v) warned %q on its error stream, want %q", asJSON, errs.String(), want)
		}
		notes, _ := st.Notes(ctx, "yd-1")
		last := notes[len(notes)-1]
		if last.Text != "plan: the fence next" {
			t.Errorf("note (json %v) wrote %q last, want its words", asJSON, last.Text)
		}
		switch {
		case asJSON:
			var got map[string]any
			if err := json.Unmarshal([]byte(out), &got); err != nil || got["noted"] != "ok" || got["unread"] != nil {
				t.Errorf("note --json with its read failing = %q, %v", out, err)
			}
		case out != said(last):
			t.Errorf("note with its read failing = %q, want %q", out, said(last))
		}
	}
	a.st, a.json = st, false

	// An ack takes a note off the list, and with none left the own note is
	// alone, as it was.
	for i, n := range []store.Note{ym, forged, stray} {
		if _, err := run(t, a.beadCmd(), "note", "yd-1", "--ack", fmt.Sprint(n.Seq)); err != nil {
			t.Fatal(err)
		}
		out, own = write("builder", sess.ID, "plan: the fence")
		if want := said(own, lines[i+1:]...); out != want {
			t.Fatalf("the session's note after %d acks = %q, want %q", i+1, out, want)
		}
	}

	// From outside the session nothing is listed still, though notes of the
	// session's own, which are for no one, stand on the bead.
	out, last := write("yardmaster", "", "wider: the fence too")
	if out != told(last) {
		t.Fatalf("a note from outside the session, after the session's own = %q, want %q", out, told(last))
	}
}
