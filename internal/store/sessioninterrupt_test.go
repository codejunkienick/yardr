package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// pressHerdr is an Interrupter that records the handle it was asked about
// and answers sent, err.
type pressHerdr struct {
	sent   bool
	err    error
	handle map[string]any
	calls  int
}

func (f *pressHerdr) InterruptAgent(_ context.Context, handle map[string]any) (bool, error) {
	f.calls++
	f.handle = handle
	return f.sent, f.err
}

// InterruptSession hands a running session's handle (by id, herdr agent
// name, or crew member's name) to the runner, and answers sent; it refuses,
// sending nothing, a session that is not running, one with no pane, a
// store with no interrupter, and a runner that sent no key or failed.
func TestInterruptSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	api, st := storetest.NewOwned(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(api.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 4}, "me"))
	start := func(title string, handle map[string]any) *store.Session {
		t.Helper()
		b, err := api.CreateBead(ctx, store.NewBead{Title: title}, "me")
		must(err)
		sess, err := api.Claim(ctx, b.ID, "builders", "new", "me")
		must(err)
		must(api.MarkRunning(ctx, sess.ID, handle))
		return sess
	}
	sess := start("Paint the shed", map[string]any{"agent": "paint-new", "pane": "w1:p1"})
	ended := start("Sweep the yard", map[string]any{"agent": "sweep-new", "pane": "w1:p4"})
	must(api.EndSession(ctx, ended.ID, "died", "the runner went away"))
	paneLess := start("Oil the gate", map[string]any{"pid": 4242})
	_, err := api.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "me")
	must(err)
	must(api.CrewStarted(ctx, "yardmaster", map[string]any{"pane": "w1:p2"}))

	// A store no server owns has no runner to send with.
	if _, err := api.InterruptSession(ctx, sess.ID); err == nil || !strings.Contains(err.Error(), "no server has registered an interrupter") {
		t.Errorf("InterruptSession with no interrupter = %v, want it to name the server", err)
	}
	fake := &pressHerdr{sent: true}
	st.SetInterrupter(fake)
	for _, c := range []struct{ session, pane string }{
		{sess.ID, "w1:p1"},
		{"paint-new", "w1:p1"},
		{"yardmaster", "w1:p2"},
	} {
		got, err := api.InterruptSession(ctx, c.session)
		if err != nil || !got.Sent {
			t.Fatalf("InterruptSession(%q) = %v, %v, want sent", c.session, got, err)
		}
		if pane, _ := fake.handle["pane"].(string); pane != c.pane {
			t.Errorf("InterruptSession(%q) handed the runner pane %q, want %q", c.session, pane, c.pane)
		}
	}
	sent := fake.calls

	for _, c := range []struct{ session, want string }{
		{ended.ID, "is not running"},
		{paneLess.ID, "has no pane"},
	} {
		if _, err := api.InterruptSession(ctx, c.session); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("InterruptSession(%q) = %v, want a refusal saying %q", c.session, err, c.want)
		}
	}
	if _, err := api.InterruptSession(ctx, "nobody"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("InterruptSession of no session = %v, want not found", err)
	}
	if fake.calls != sent {
		t.Errorf("a refused InterruptSession reached the runner %d times", fake.calls-sent)
	}

	// The runner's own answer: no key sent is an error, and so is a failure.
	fake.sent = false
	if _, err := api.InterruptSession(ctx, sess.ID); err == nil || !strings.Contains(err.Error(), "sent no interrupt") {
		t.Errorf("InterruptSession where the runner sent no key = %v, want a refusal", err)
	}
	fake.err = errors.New("herdr is gone")
	if _, err := api.InterruptSession(ctx, sess.ID); err == nil || !strings.Contains(err.Error(), "herdr is gone") {
		t.Errorf("InterruptSession where the runner failed = %v, want its error", err)
	}
}

// A crew member with per-user conversation sessions is interrupted at the
// exact pane asked: the conversation's agent name, never the line
// session's, and the member's name only where one conversation is live and
// no line session is.
func TestInterruptSessionCrewConversations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	api, st := storetest.NewOwned(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fake := &pressHerdr{sent: true}
	st.SetInterrupter(fake)
	for _, user := range []string{"ann", "bob"} {
		_, err := api.AddUser(ctx, user, "me")
		must(err)
	}
	for _, name := range []string{"both", "convonly"} {
		cfg := map[string]any{"env_for_ann": "/tmp/ann.env", "env_for_bob": "/tmp/bob.env"}
		_, err := api.PutCrew(ctx, store.CrewMember{Name: name, Runner: "herdr", Config: cfg}, "me")
		must(err)
	}
	must(api.CrewStarted(ctx, "both", map[string]any{"agent": "both-line", "pane": "w1:p1"}))
	must(api.CrewStartedFor(ctx, "both", "ann", map[string]any{"agent": "both-ann", "pane": "w1:p2"}))
	must(api.CrewStartedFor(ctx, "convonly", "ann", map[string]any{"agent": "convonly-ann", "pane": "w1:p3"}))
	must(api.CrewStartedFor(ctx, "convonly", "bob", map[string]any{"agent": "convonly-bob", "pane": "w1:p4"}))

	for _, c := range []struct{ session, pane string }{
		{"both-ann", "w1:p2"},
		{"both-line", "w1:p1"},
		{"both", "w1:p1"},
		{"convonly-bob", "w1:p4"},
	} {
		if got, err := api.InterruptSession(ctx, c.session); err != nil || !got.Sent {
			t.Fatalf("InterruptSession(%q) = %v, %v, want sent", c.session, got, err)
		}
		if pane, _ := fake.handle["pane"].(string); pane != c.pane {
			t.Errorf("InterruptSession(%q) reached pane %q, want %q", c.session, pane, c.pane)
		}
	}
	// Two live conversations and no line session: named, not guessed.
	calls := fake.calls
	if _, err := api.InterruptSession(ctx, "convonly"); err == nil || !strings.Contains(err.Error(), "convonly-ann") || !strings.Contains(err.Error(), "convonly-bob") {
		t.Errorf("InterruptSession(convonly) = %v, want a refusal naming both conversations", err)
	}
	if fake.calls != calls {
		t.Errorf("an ambiguous InterruptSession reached the runner")
	}
	// One conversation live, no line session: that one.
	must(api.CrewStoppedFor(ctx, "convonly", "bob", "done"))
	if _, err := api.InterruptSession(ctx, "convonly"); err != nil {
		t.Fatal(err)
	}
	if pane, _ := fake.handle["pane"].(string); pane != "w1:p3" {
		t.Errorf("InterruptSession(convonly) reached pane %q, want w1:p3", pane)
	}
}
