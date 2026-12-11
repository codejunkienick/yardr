package dispatch_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

func kindCount(t *testing.T, s store.API, bead, kind string) (n int, last store.Event) {
	t.Helper()
	evs, err := s.Events(context.Background(), bead, 200)
	must(t, err)
	for _, e := range evs {
		if e.Kind == kind {
			n++
			last = e
		}
	}
	return n, last
}

// cacheMenuLine is the first line of Kimi Code's question to a session that
// sat idle past its model's cache.
const cacheMenuLine = "This session has been idle for 44m and is ~198k tokens."

// A dialog of the harness is told of on the pass that finds it, once for as
// long as it is open, and is typed nothing; one that opens later is told of again.
func TestADialogInPlaceOfTheInputIsToldOfAtOnceAndOnce(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	menu := func(on bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.dialog, f.line = "", ""
		if on {
			f.dialog, f.line = "cache_menu", cacheMenuLine
		}
	}

	menu(true)
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	must(t, d.Reconcile(ctx))
	n, ev := kindCount(t, s, r.Journal, "nudge_held")
	if n != 1 || ev.Data["reason"] != "dialog" || ev.Data["dialog"] != "cache_menu" || ev.Data["text"] != cacheMenuLine ||
		ev.Data["crew"] != "yardmaster" || !strings.Contains(fmt.Sprint(ev.Data["hint"]), "yardr leaves this dialog to you") {
		t.Fatalf("at menu: nudge_held %d times: %+v", n, ev.Data)
	}
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	for range 3 {
		now = now.Add(6 * time.Minute)
		must(t, d.Reconcile(ctx))
	}
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 1 || len(f.nudges) != 0 || f.submits != 0 {
		t.Fatalf("with menu open: nudge_held %d, nudges %q, submits %d", n, f.nudges, f.submits)
	}

	menu(false)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 1 {
		t.Fatalf("nudges after menu cleared = %q, want 1", f.nudges)
	}
	menu(true)
	must(t, s.Mail(ctx, "yardmaster", "third", "chris"))
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 2 || len(f.nudges) != 1 {
		t.Fatalf("at second menu: nudge_held %d, nudges %q", n, f.nudges)
	}
	menu(false)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 2 {
		t.Fatalf("nudges after second menu = %q, want 2", f.nudges)
	}
	menu(true)
	now = now.Add(6 * time.Minute)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 2 || f.submits != 0 {
		t.Fatalf("at third menu: nudges %q, submits %d", f.nudges, f.submits)
	}
	menu(false)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 3 {
		t.Fatalf("nudges after third menu = %q, want 3", f.nudges)
	}
}

// A dialog that answers the nudge yardr just typed is told of on that pass.
func TestADialogThatAnswersTheNudgeIsToldOfOnThePassThatTypedIt(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)

	f.asks, f.line = "cache_menu", cacheMenuLine
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	must(t, d.Reconcile(ctx))
	n, ev := kindCount(t, s, r.Journal, "nudge_held")
	if n != 1 || ev.Data["reason"] != "dialog" || ev.Data["dialog"] != "cache_menu" || ev.Data["text"] != cacheMenuLine || len(f.nudges) != 1 {
		t.Fatalf("on pass that typed nudge: nudge_held %d (%+v), nudges %q", n, ev.Data, f.nudges)
	}
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 1 || len(f.nudges) != 1 || f.submits != 0 {
		t.Fatalf("behind menu: nudge_held %d, nudges %q, submits %d", n, f.nudges, f.submits)
	}
}

// A bead session's first prompt waits for a dialog in place of the input.
func TestPendingPromptAtADialogIsToldOfAtOnce(t *testing.T) {
	t.Parallel()
	s, r, d, b := nudgeSetup(t)
	ctx := context.Background()
	r.status, r.dialog = "idle", "cache_menu"
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	n, ev := kindCount(t, s, b.ID, "nudge_held")
	if n != 1 || ev.Data["session"] == nil || ev.Data["reason"] != "dialog" || ev.Data["text"] != cacheMenuLine {
		t.Fatalf("nudge_held %d times: %+v", n, ev.Data)
	}
	if h := handleOf(t, s, b.ID); len(r.nudges) != 0 || r.submits != 0 || h[store.PendingPrompt] != "read your brief" {
		t.Fatalf("prompt typed into dialog: nudges %q, submits %d, handle %v", r.nudges, r.submits, h)
	}
	r.dialog = ""
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if h := handleOf(t, s, b.ID); len(r.nudges) != 1 || h[store.PendingPrompt] != nil {
		t.Fatalf("after dialog: nudges %q, handle %v", r.nudges, h)
	}
}
