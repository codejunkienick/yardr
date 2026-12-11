package dispatch_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

// stalledSetup is a running yardmaster with a PromptSettle of three seconds,
// one mail unread, and a clock the test moves.
func stalledSetup(t *testing.T) (s store.API, f *crewRunner, d *dispatch.Dispatcher, r *store.CrewMember, later func(time.Duration)) {
	t.Helper()
	s, f, d = crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	d.PromptSettle = 3 * time.Second
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	return s, f, d, r, func(by time.Duration) {
		t.Helper()
		now = now.Add(by)
		must(t, d.Reconcile(ctx))
	}
}

// A stalled nudge is not a delivered one: herdr did not see the agent take
// it, so the mail stays unnotified and due, and no Enter follows inside the
// stall window. Past it the pane is looked at, and the text is never typed
// a second time: one the agent took unseen is let be.
func TestStalledNudgeTakenUnseenIsNotTypedAgain(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	ctx := context.Background()
	f.stalls, f.took = true, true
	before, _ := s.GetCrew(ctx, "yardmaster")
	later(0)
	if got, _ := s.GetCrew(ctx, "yardmaster"); got.Notified != before.Notified || len(f.nudges) != 1 {
		t.Fatalf("after the stall: notified %d (was %d), nudges %q; want unchanged and one", got.Notified, before.Notified, f.nudges)
	}
	later(time.Second)
	if len(f.nudges) != 1 {
		t.Fatalf("a pass inside the stall window typed again: nudges %q", f.nudges)
	}
	later(time.Minute)
	later(time.Minute)
	if n, _ := kindCount(t, s, r.Journal, "session_prompt_typed"); len(f.nudges) != 1 || f.submits != 0 || n != 0 {
		t.Fatalf("nudges %q, Enter %d times, session_prompt_typed %d times; want the one nudge, no Enter", f.nudges, f.submits, n)
	}
	if got, _ := s.GetCrew(ctx, "yardmaster"); got.Notified == before.Notified {
		t.Fatalf("the nudge the agent took was not counted as typed: notified %d", got.Notified)
	}
	// Once before the nudge was typed (a restart may have left it in the
	// input), once at the settle.
	if len(f.typedAsked) != 2 || f.typedAsked[0] == "" || f.typedAsked[1] != f.typedAsked[0] || !strings.HasSuffix(f.nudges[0], f.typedAsked[0]) {
		t.Fatalf("the pane was asked about %q, want the nudge text %q twice", f.typedAsked, f.nudges)
	}
}

// A pane that cannot be read (herdr's input beyond its scan) does not hold
// the stall for good: it is let be, and the mail is told again on the
// renudgeAfter interval, not at once.
func TestStalledNudgeOnAnUnreadablePaneIsLetBe(t *testing.T) {
	t.Parallel()
	s, f, _, _, later := stalledSetup(t)
	f.stalls, f.typedErr = true, errors.New("beyond the read")
	later(0)
	later(time.Minute)
	later(time.Minute)
	if got, _ := s.GetCrew(context.Background(), "yardmaster"); len(f.nudges) != 1 || f.submits != 0 || got.Notified == 0 {
		t.Fatalf("nudges %q, Enter %d times, notified %d; want one nudge, no Enter, notified", f.nudges, f.submits, got.Notified)
	}
	later(5 * time.Minute)
	if len(f.nudges) != 2 {
		t.Fatalf("unread mail was not told again after renudgeAfter: nudges %q", f.nudges)
	}
}

// An agent that took a stalled nudge and worked has no stall left: mail that
// comes after is nudged at once, not swallowed as the old nudge's.
func TestStalledNudgeClearsWhenTheAgentWorks(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	ctx := context.Background()
	agent := agentOf(t, s)
	f.stalls, f.took = true, true
	later(0)
	f.set(agent, "working")
	later(time.Second)
	f.set(agent, "idle")
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	later(time.Second)
	if len(f.nudges) != 2 || !strings.Contains(f.nudges[1], "2 new") {
		t.Fatalf("new mail after the agent worked: nudges %q, want a second one about it", f.nudges)
	}
	_ = r
}

// A stall of one nudge is not the next nudge's delivery: newer mail after the
// window is typed, not counted delivered by the settling of the old text.
func TestStalledNudgeIsNotTheNewerMailsDelivery(t *testing.T) {
	t.Parallel()
	s, f, _, _, later := stalledSetup(t)
	ctx := context.Background()
	f.stalls, f.took = true, true
	later(0)
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	f.stalls = false
	later(time.Minute)
	later(time.Second)
	if len(f.nudges) != 2 || !strings.Contains(f.nudges[1], "2 new") {
		t.Fatalf("nudges %q, want the newer mail typed after the old stall settled", f.nudges)
	}
	if got, _ := s.GetCrew(ctx, "yardmaster"); got.Notified == 0 {
		t.Fatalf("notified %d", got.Notified)
	}
}

// A stalled nudge still sitting in the input is submitted with Enter once
// its window has passed, not typed again.
func TestStalledNudgeStillInTheInputIsSubmittedNotRetyped(t *testing.T) {
	t.Parallel()
	_, f, _, _, later := stalledSetup(t)
	f.stalls = true
	later(0)
	if len(f.nudges) != 1 || f.submits != 0 {
		t.Fatalf("after the stall: nudges %q, Enter %d times", f.nudges, f.submits)
	}
	f.mu.Lock()
	f.typed = true // the pane shows the nudge in the input
	f.mu.Unlock()
	later(time.Second)
	if f.submits != 0 {
		t.Fatalf("a pass inside the stall window submitted: Enter %d times", f.submits)
	}
	later(time.Minute)
	if len(f.nudges) != 1 || f.submits != 1 {
		t.Fatalf("past the window: nudges %q, Enter %d times; want no retype and one Enter", f.nudges, f.submits)
	}
}

func TestStalledNudgeWaitsForDialogToClear(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	f.stalls = true
	later(0)
	f.typed, f.dialog, f.line = true, "confirm", "Continue?"
	later(time.Minute)
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); len(f.nudges) != 1 || f.submits != 0 || n != 1 {
		t.Fatalf("at a dialog: nudges %q, Enter %d times, nudge_held %d times; want one nudge, no Enter, one hold", f.nudges, f.submits, n)
	}
	f.dialog, f.line = "", ""
	later(time.Second)
	if len(f.nudges) != 1 || f.submits != 1 {
		t.Fatalf("after the dialog: nudges %q, Enter %d times; want one nudge and one Enter", f.nudges, f.submits)
	}
}

func TestStalledNudgeFencesEnterWhenAgentStartsWorking(t *testing.T) {
	t.Parallel()
	s, f, _, crew, later := stalledSetup(t)
	agent := agentOf(t, s)
	f.stalls = true
	later(0)
	f.typed = true
	atSend := false
	f.beforeSubmit = func() {
		atSend = true
		f.set(agent, "working")
	}
	later(time.Minute)
	if !atSend || len(f.nudges) != 1 || f.submits != 0 {
		t.Fatalf("at send %t, nudges %q, Enter %d times; want one stalled nudge and a fenced Enter", atSend, f.nudges, f.submits)
	}
	got, err := s.GetCrew(context.Background(), "yardmaster")
	must(t, err)
	if got.Notified != crew.Notified {
		t.Fatalf("notified %d after a fenced Enter, want %d", got.Notified, crew.Notified)
	}
}

// A person who edits or adds to the stalled nudge in the input owns it: the
// pane no longer shows the nudge, so no Enter submits their text, and the
// nudge is let be.
func TestStalledNudgeEditedInTheInputIsNotSubmitted(t *testing.T) {
	t.Parallel()
	_, f, _, _, later := stalledSetup(t)
	f.stalls = true
	later(0)
	f.mu.Lock()
	f.typed = false // PromptTyped is exact: the nudge plus a person's words is not the nudge
	f.mu.Unlock()
	later(time.Minute)
	if len(f.nudges) != 1 || f.submits != 0 {
		t.Fatalf("nudges %q, Enter %d times; want the one nudge and no Enter", f.nudges, f.submits)
	}
}

// The input can change between the look that found the nudge in it and the
// Enter: the send fence looks again, and a changed input fences the Enter.
func TestStalledNudgeFencesEnterWhenInputChangesAtSend(t *testing.T) {
	t.Parallel()
	_, f, _, _, later := stalledSetup(t)
	f.stalls = true
	later(0)
	f.typed = true
	f.beforeSubmit = func() {
		f.mu.Lock()
		f.typed = false
		f.mu.Unlock()
	}
	later(time.Minute)
	if len(f.nudges) != 1 || f.submits != 0 || len(f.typedAsked) < 2 {
		t.Fatalf("nudges %q, Enter %d times, input asked %d times; want one nudge, a fenced Enter and a second look at the input", f.nudges, f.submits, len(f.typedAsked))
	}
}

// An edit during the fence's own safety reads is seen: the pane's snapshot is
// dropped last, just before the final look at the input, not at the fence's
// entry where the safety reads would take a new one.
func TestStalledNudgeFencesEnterWhenInputChangesDuringSafetyReads(t *testing.T) {
	t.Parallel()
	_, f, _, _, later := stalledSetup(t)
	f.stalls = true
	later(0)
	f.typed, f.cacheTyped = true, true
	f.editAtLogin = func() { f.typed = false }
	later(time.Minute)
	if len(f.nudges) != 1 || f.submits != 0 || len(f.typedAsked) < 2 {
		t.Fatalf("nudges %q, Enter %d times, input asked %d times; want one nudge, no Enter and a fresh look at the input", f.nudges, f.submits, len(f.typedAsked))
	}
}

// A notice that comes up over the unchanged nudge after the pass's first
// look is seen by the fence's safety reads: they take a fresh snapshot.
func TestStalledNudgeFencesEnterWhenANoticeAppearsAfterTheFirstLook(t *testing.T) {
	t.Parallel()
	_, f, _, _, later := stalledSetup(t)
	f.stalls = true
	later(0)
	f.typed, f.cacheDialog = true, true
	f.editAtLogin = func() { f.dialog, f.line = "notice", "Heads up" }
	later(time.Minute)
	if f.submits != 0 {
		t.Fatalf("Enter %d times with a notice up; want none", f.submits)
	}
}

func TestStalledNudgeFencesEnterWhenPaneChanges(t *testing.T) {
	t.Parallel()
	move := func(f *crewRunner) { f.paneCheckErr = errors.New("the agent moved to another pane") }
	for _, tc := range []struct {
		name   string
		atSend bool
		change func(*crewRunner)
	}{
		{name: "pane moves during stall", change: move},
		{name: "pane moves at send", atSend: true, change: move},
		{name: "dialog appears at send", atSend: true, change: func(f *crewRunner) { f.dialog = "confirm" }},
		{name: "login appears at send", atSend: true, change: func(f *crewRunner) { f.login = "Select login method:" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, f, _, _, later := stalledSetup(t)
			f.stalls = true
			later(0)
			f.typed = true
			if tc.atSend {
				f.beforeSubmit = func() { tc.change(f) }
			} else {
				tc.change(f)
			}
			later(time.Minute)
			if len(f.nudges) != 1 || f.submits != 0 {
				t.Fatalf("after the change: nudges %q, Enter %d times; want one nudge and no Enter", f.nudges, f.submits)
			}
		})
	}
}

// An agent at a dialog is typed nothing (herdr's agent_blocked): the nudge's
// Enter would answer the dialog. The nudge is held and still due, one
// nudge_held says so for as long as it is, and it is typed once the dialog
// is gone; a dialog later is said again.
func TestNudgeForAnAgentAtADialogIsHeldAndSaidOnce(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	f.atDialog = true
	for range 3 {
		later(time.Minute)
	}
	n, ev := kindCount(t, s, r.Journal, "nudge_held")
	if len(f.nudges) != 0 || f.submits != 0 || n != 1 {
		t.Fatalf("at a dialog: nudges %q, Enter %d times, nudge_held %d times, want none, none and one", f.nudges, f.submits, n)
	}
	if ev.Data["crew"] != "yardmaster" || !strings.Contains(fmt.Sprint(ev.Data["reason"]), "dialog") {
		t.Fatalf("nudge_held = %+v", ev.Data)
	}
	checkInboxShown(t, s)
	page, err := s.Inbox(context.Background(), "yardmaster", 0)
	must(t, err)
	f.atDialog = false
	later(time.Minute)
	later(time.Minute)
	if len(f.nudges) != 1 || !strings.Contains(f.nudges[0], "mail from chris: deploy freeze") {
		t.Fatalf("after the dialog: nudges %q, want the one that was due", f.nudges)
	}
	f.atDialog = true
	must(t, s.Mail(context.Background(), "yardmaster", "second", "chris"))
	later(time.Minute)
	later(time.Minute)
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 2 || len(f.nudges) != 1 {
		t.Fatalf("at a dialog again: nudge_held %d times, nudges %q", n, f.nudges)
	}
	checkInboxShown(t, s, page.Last)
}

// The dispatcher's delivery of a pending first prompt goes the same way.
// One the agent did not start on and that is in its input is submitted on
// the pass that delivered it; one for an agent at a dialog is not typed,
// not counted as a delivery and not called lost.
func TestStalledDeliveryOfAPendingPromptIsSubmittedOnTheSamePass(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	f.blocked = true
	must(t, d.Reconcile(ctx))
	agent := agentOf(t, s)
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)

	f.set(agent, "idle")
	f.atDialog = true
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	r2, _ := s.GetCrew(ctx, "yardmaster")
	if lost, _ := kindCount(t, s, r.Journal, "session_prompt_lost"); len(f.nudges) != 0 || lost != 0 ||
		r2.Handle[store.PendingPrompt] == nil || r2.Handle["prompt_sends"] != nil {
		t.Fatalf("at a dialog: nudges %q, session_prompt_lost %d times, handle %v", f.nudges, lost, r2.Handle)
	}

	f.atDialog, f.stalls = false, true
	must(t, d.Reconcile(ctx))
	typed, ev := kindCount(t, s, r.Journal, "session_prompt_typed")
	if len(f.nudges) != 1 || f.submits != 1 || typed != 1 || ev.Data["submit"] != float64(1) {
		t.Fatalf("on the pass that delivered it: nudges %q, Enter %d times, session_prompt_typed %d times (%+v)",
			f.nudges, f.submits, typed, ev.Data)
	}
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	prompted, ev := kindCount(t, s, r.Journal, "session_prompted")
	r2, _ = s.GetCrew(ctx, "yardmaster")
	if prompted != 1 || ev.Data["deliveries"] != float64(1) || ev.Data["submits"] != float64(1) ||
		r2.Handle[store.PendingPrompt] != nil || len(f.nudges) != 1 || f.submits != 1 {
		t.Fatalf("after its Enter: session_prompted %d times (%+v), handle %v, nudges %q, Enter %d times",
			prompted, ev.Data, r2.Handle, f.nudges, f.submits)
	}
}

// A stalled context-handoff nudge (not an inbox one) is held for stallRetry
// as well, and never typed again: the pane is settled when the window ends.
func TestStalledContextNudgeWaitsOutStallRetry(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	f.ctxOK, f.ctxUsed, f.stalls, f.took = true, 120000, true, true
	must(t, d.Reconcile(ctx)) // start
	must(t, d.Reconcile(ctx)) // idle at 60%: asked, stalls
	for range 3 {
		now = now.Add(time.Second)
		must(t, d.Reconcile(ctx))
	}
	if len(f.nudges) != 1 {
		t.Fatalf("passes inside the stall window typed again: nudges %q", f.nudges)
	}
	now = now.Add(time.Minute)
	must(t, d.Reconcile(ctx))
	if len(f.nudges) != 1 {
		t.Fatalf("after the window: nudges %q, want the text not typed again", f.nudges)
	}
	_ = s
}
