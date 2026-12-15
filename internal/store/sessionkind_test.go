package store_test

import (
	"context"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// A claim records the harness kind and model the session starts with, on the
// session and in the claimed event: the bead's model where named, else the
// group's, plus the yard's default_kind for a herdr group whose config names
// none, and neither for a manual group.
func TestClaimRecordsTheBeadsOwnModel(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SetSetting(ctx, "default_kind", "codex", "me"))
	must(s.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 3, Config: map[string]any{"kind": "kimi", "model": "k3"}}, "me"))
	must(s.PutGroup(ctx, store.Group{Name: "defaulters", Runner: "herdr"}, "me"))
	must(s.PutGroup(ctx, store.Group{Name: "people", Runner: "manual"}, "me"))

	claim := func(t *testing.T, group string, metadata map[string]any) (*store.Session, store.Event) {
		t.Helper()
		b, err := s.CreateBead(ctx, store.NewBead{Title: "work of " + group, Metadata: metadata}, "me")
		if err != nil {
			t.Fatal(err)
		}
		sess, err := s.Claim(ctx, b.ID, group, "new", "yard")
		if err != nil {
			t.Fatal(err)
		}
		evs, err := s.Events(ctx, b.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		return sess, evs[len(evs)-1]
	}

	sess, ev := claim(t, "builders", nil)
	if sess.Kind != "kimi" || sess.Model != "k3" {
		t.Fatalf("builders' session = %+v", sess)
	}
	if ev.Kind != "claimed" || ev.Data["kind"] != "kimi" || ev.Data["model"] != "k3" {
		t.Fatalf("builders' claimed event = %+v", ev)
	}

	for _, tc := range []struct {
		name     string
		metadata map[string]any
		want     string
	}{
		{name: "bead model", metadata: map[string]any{"model": "sonnet"}, want: "sonnet"},
		{name: "empty bead model", metadata: map[string]any{"model": ""}, want: "k3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, ev := claim(t, "builders", tc.metadata)
			if sess.Kind != "kimi" || sess.Model != tc.want {
				t.Fatalf("builders' session = %+v, want kind kimi and model %q", sess, tc.want)
			}
			if ev.Kind != "claimed" || ev.Data["kind"] != "kimi" || ev.Data["model"] != tc.want {
				t.Fatalf("builders' claimed event = %+v, want kind kimi and model %q", ev, tc.want)
			}
		})
	}

	sess, ev = claim(t, "defaulters", nil)
	if sess.Kind != "codex" || sess.Model != "" {
		t.Fatalf("defaulters' session = %+v", sess)
	}
	if ev.Data["kind"] != "codex" || ev.Data["model"] != nil {
		t.Fatalf("defaulters' claimed event = %+v", ev)
	}

	sess, ev = claim(t, "people", nil)
	if sess.Kind != "" || sess.Model != "" {
		t.Fatalf("people's session = %+v", sess)
	}
	if _, ok := ev.Data["kind"]; ok {
		t.Fatalf("people's claimed event has kind: %+v", ev.Data)
	}
	if _, ok := ev.Data["model"]; ok {
		t.Fatalf("people's claimed event has model: %+v", ev.Data)
	}
}
