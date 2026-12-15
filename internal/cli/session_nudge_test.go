package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

// yardr session nudge --clear lifts the hold a stalled send put on a
// session: a bead session's by its id, a crew member's, on its line and on
// each conversation, by its name. Without --clear it sends nothing and says
// so; a session that holds nothing has nothing to lift, and an unknown name
// is refused.
func TestSessionNudgeClear(t *testing.T) {
	t.Parallel()
	st := sessionYard(t)
	ctx := context.Background()
	at := time.Now().UTC().Format(time.RFC3339)
	if err := st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "x"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.Claim(ctx, b.ID, "builders", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	// The stall is the daemon's to record: the handle it keeps says when,
	// and holds no text.
	held := func() map[string]any { return map[string]any{"agent": "y-x", store.NudgeStalled: at} }
	if err := st.MarkRunning(ctx, sess.ID, held()); err != nil {
		t.Fatal(err)
	}
	if err := st.CrewStartedFor(ctx, "yardmaster", "", held()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCrewHandleFor(ctx, "yardmaster", "hal", held()); err != nil {
		t.Fatal(err)
	}
	stands := func() (bead, line, hal bool) {
		got, err := st.GetSession(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		r, err := st.GetCrew(ctx, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		return got.Handle[store.NudgeStalled] != nil, r.Session("").Handle[store.NudgeStalled] != nil, r.Session("hal").Handle[store.NudgeStalled] != nil
	}

	refusedAs(t, st, "jo", "give --clear", "session", "nudge", sess.ID)
	if bead, line, hal := stands(); !bead || !line || !hal {
		t.Fatalf("holds after a run with no --clear: bead %t, line %t, hal %t; want all standing", bead, line, hal)
	}
	if out := mustAs(t, st, "jo", "session", "nudge", sess.ID, "--clear"); !strings.Contains(out, "lifted the hold on "+sess.ID) {
		t.Errorf("clearing a bead session printed %q", out)
	}
	if bead, line, hal := stands(); bead || !line || !hal {
		t.Errorf("holds after clearing the bead session: bead %t, line %t, hal %t; want the crew member's standing", bead, line, hal)
	}
	if got, _ := st.GetSession(ctx, sess.ID); got.Handle["agent"] != "y-x" {
		t.Errorf("handle after the clear = %v, want the rest of it kept", got.Handle)
	}
	if out := mustAs(t, st, "jo", "session", "nudge", sess.ID, "--clear"); !strings.Contains(out, "no hold to lift") {
		t.Errorf("clearing a session with no hold printed %q", out)
	}
	if out := mustAs(t, st, "jo", "session", "nudge", "yardmaster", "--clear", "--json"); !strings.Contains(out, `"lifted": true`) {
		t.Errorf("clearing a crew member printed %q, want a hold lifted", out)
	}
	if bead, line, hal := stands(); bead || line || hal {
		t.Errorf("holds after clearing the crew member: bead %t, line %t, hal %t; want none", bead, line, hal)
	}
	refusedAs(t, st, "jo", "not found", "session", "nudge", "ghost", "--clear")
}
