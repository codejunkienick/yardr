package web

import (
	"context"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// Home's feed keeps what a person wants on a phone and leaves the rest one
// tap away behind "All activity": the kinds, without the store. A move needs
// the routes and the event beside it, so moves are tried over HTTP
// (homefeed_test.go).
func TestHomeKeepsKinds(t *testing.T) {
	t.Parallel()
	rd := readerOf(nil, nil, false)
	ctx := context.Background()
	for _, c := range []struct {
		kind string
		data map[string]any
		want bool
	}{
		// Kept: a fault arriving and lifting, a prompt waiting and
		// answered, failures, a landing or a close, words, a release, a
		// reopen, a firing timer. An ask stands as its note.
		{"held", nil, true},
		{"unheld", nil, true},
		{"session_blocked", nil, true},
		{"session_unblocked", nil, true},
		{"gave_up", nil, true},
		{"crew_gave_up", nil, true},
		{"resident_gave_up", nil, true},
		{"session_harness_error", nil, true},
		{"session_harness_dialog", nil, true},
		{"session_failed", nil, true},
		{"session_died", nil, true},
		{"closed", nil, true},
		{"noted", nil, true},
		{"released", nil, true},
		{"reopened", nil, true},
		{"timer", nil, true},
		// Left out: the yard breathing, and bookkeeping whose place is
		// the bead's page. A crew member's turn is /crew's even at a
		// prompt, and a stalled or refused session stays the panel's.
		{"created", nil, false},
		{"claimed", nil, false},
		{"started", nil, false},
		{"updated", nil, false},
		{"dep_added", nil, false},
		{"subscribed", nil, false},
		{"workspace_removed", nil, false},
		{"daemon_replaced", nil, false},
		{"server_replaced", nil, false},
		{"crew_started", nil, false},
		{"crew_stopped", nil, false},
		{"crew_rotation_asked", nil, false},
		{"crew_context_asked", nil, false},
		{"crew_login", map[string]any{"login_screen": true, "login_led": false}, false},
		{"crew_status", map[string]any{"status": "blocked", "was": "working"}, false},
		{"crew_status", map[string]any{"status": "idle", "was": "blocked"}, false},
		{"resident_status", map[string]any{"status": "blocked", "was": "working"}, false},
		{"session_prompted", nil, false},
		{"session_idle", nil, false},
		{"session_stalled", nil, false},
		{"session_prompt_gave_up", nil, false},
		{"move_refused", nil, false},
		{"unrouted", nil, false},
		{"stranded", nil, false},
		{"no_runner", nil, false},
		{"crew_blocked", nil, false},
		{"waited", nil, false},
		{"nudge_held", nil, false},
		{"mail", map[string]any{"to": "jo"}, false},
		{"mail", map[string]any{"to": "jo", "timer": "t1"}, false},
		{"timer_set", nil, false},
	} {
		if got := inHomeFeed(ctx, rd, store.Event{Kind: c.kind, Data: c.data}); got != c.want {
			t.Errorf("%s: kept %v, want %v", c.kind, got, c.want)
		}
	}
}

// Home's feed keeps a note by a user or a crew member and leaves out one by
// the bead's own agent (<bead>-<stage>), and the yard's quiet note: its noted
// with no note in it, which only tells clients to read the queue again. A
// note-less noted of anyone else stands. A script group's (the landing's)
// needs the groups, so it is tried over HTTP (homefeed_test.go).
func TestHomeKeepsNotes(t *testing.T) {
	t.Parallel()
	rd := readerOf(nil, nil, false)
	ctx := context.Background()
	bead := "b-1"
	for _, c := range []struct {
		actor string
		data  map[string]any
		want  bool
	}{
		{"me", nil, true},
		{"yardmaster", nil, true},
		{"b-1-new", nil, false},
		{"b-1-review", nil, false},
		{"yard", nil, false},
		{"yard", map[string]any{"ask": 3}, false},
		{"yard", map[string]any{"note": 7}, true},
		{"me", map[string]any{"ask": 3}, true},
		{"ada@harbor", map[string]any{"ask": 3}, true},
	} {
		e := store.Event{Kind: "noted", Bead: &bead, Actor: c.actor, Data: c.data}
		if got := inHomeFeed(ctx, rd, e); got != c.want {
			t.Errorf("noted by %s with %v: kept %v, want %v", c.actor, c.data, got, c.want)
		}
	}
}

// The event beside another is read past the yard's quiet notes of the same
// bead, as many as maxQuiet of them, and past no other: the pair a landing is
// read from stands across them. The reader holds every event the walk meets,
// so it needs no store.
func TestNextOfPastQuietNotes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	bead, other := "b-1", "b-2"
	// across is a move, quiet notes after it, and the close that follows them.
	across := func(quiet int, b *string, actor string) []store.Event {
		evs := []store.Event{{Seq: 1, Kind: "advanced", Bead: &bead}}
		for i := range quiet {
			evs = append(evs, store.Event{Seq: uint64(i) + 2, Kind: "noted", Bead: b, Actor: actor, Data: map[string]any{"ask": i}})
		}
		return append(evs, store.Event{Seq: uint64(quiet) + 2, Kind: "closed", Bead: &bead})
	}
	seq := func(e *store.Event) uint64 {
		if e == nil {
			return 0
		}
		return e.Seq
	}
	for _, c := range []struct {
		name      string
		evs       []store.Event
		fwd, back uint64
	}{
		{"nothing between", across(0, &bead, "yard"), 2, 1},
		{"a quiet note", across(1, &bead, "yard"), 3, 1},
		{"as many as it steps over", across(maxQuiet, &bead, "yard"), maxQuiet + 2, 1},
		{"one more", across(maxQuiet+1, &bead, "yard"), 0, 0},
		// The note of another bead, and a note-less noted of a person, are the
		// events beside it as they are.
		{"a quiet note of another bead", across(1, &other, "yard"), 2, 2},
		{"a note-less noted of a person", across(1, &bead, "me"), 2, 2},
	} {
		rd := readerOf(nil, c.evs, false)
		first, last := c.evs[0], c.evs[len(c.evs)-1]
		if got := seq(rd.nextOf(ctx, first, rd.after)); got != c.fwd {
			t.Errorf("%s: the event after the move is %d, want %d", c.name, got, c.fwd)
		}
		if got := seq(rd.nextOf(ctx, last, rd.before)); got != c.back {
			t.Errorf("%s: the event before the close is %d, want %d", c.name, got, c.back)
		}
	}
}
