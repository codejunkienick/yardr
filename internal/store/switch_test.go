package store_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
)

// A paired device of the operator turns shell_cards on, saying its person
// passed its gate, and off without that; each write is the operator's,
// marked with the device, and answers the switch as it was and is. On
// without weighed, a key that is no switch, a member and a bead's agent's
// pane (whoever it names) are refused, and the setting stands as it was.
func TestSetSwitch(t *testing.T) {
	t.Parallel()
	s, b := paneYard(t)
	ctx := context.Background()
	if _, err := s.AddUser(ctx, "sam", "jo"); err != nil {
		t.Fatal(err)
	}
	phone := store.WithVia(ctx, "jo", "phone")
	shellCards := func() string {
		t.Helper()
		settings, err := s.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return settings[store.ShellCardsSetting]
	}
	head, err := s.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changes := func() []store.Event {
		t.Helper()
		evs, err := s.EventsSince(ctx, head, 1000)
		if err != nil {
			t.Fatal(err)
		}
		var out []store.Event
		for _, e := range evs {
			if e.Kind == "setting_changed" {
				out = append(out, e)
			}
		}
		return out
	}

	for _, c := range []struct {
		name, key, actor string
		on, weighed      bool
		want             string
	}{
		{"on without weighed", store.ShellCardsSetting, "jo", true, false, `turning shell_cards on is weighty (code): a client sends "weighed": true once its person has passed its gate`},
		{"general_cards", "general_cards", "jo", true, true, `no switch "general_cards"; there is: shell_cards`},
		{"operator", store.OperatorSetting, "jo", false, true, `no switch "operator"; there is: shell_cards`},
		{"a member", store.ShellCardsSetting, "sam", true, true, "may change a setting"},
	} {
		if got, err := s.SetSwitch(phone, c.key, c.on, c.actor, c.weighed); err == nil || !strings.Contains(err.Error(), c.want) || got != nil {
			t.Errorf("SetSwitch %s = %+v, %v, want it refused saying %q", c.name, got, err, c.want)
		}
	}
	// A bead's agent cannot turn it on by naming the operator: from its pane
	// the actor is the pane's before the rule is read.
	sess, err := s.Claim(ctx, b.ID, "builders", "new", "jo")
	if err != nil {
		t.Fatal(err)
	}
	me := os.Getpid()
	handle := map[string]any{"pid": me}
	if ps, err := peer.Describe(me); err == nil {
		handle["start"] = ps.Start
	}
	if err := s.MarkRunning(ctx, sess.ID, handle); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"jo", sess.ID} {
		if _, err := s.SetSwitch(store.WithCaller(ctx, me), store.ShellCardsSetting, true, actor, true); err == nil || !strings.Contains(err.Error(), "may change a setting") {
			t.Errorf("SetSwitch from a session's pane as %s = %v, want it refused", actor, err)
		}
	}
	if got := shellCards(); got != "" {
		t.Fatalf("shell_cards reads %q after the refusals, want it unset", got)
	}
	if evs := changes(); len(evs) != 0 {
		t.Fatalf("the refusals wrote %+v", evs)
	}

	for _, c := range []struct {
		on, weighed bool
		want        store.SwitchChange
		reads       string
	}{
		{true, true, store.SwitchChange{Key: store.ShellCardsSetting, Was: false, Is: true}, "true"},
		{true, true, store.SwitchChange{Key: store.ShellCardsSetting, Was: true, Is: true}, "true"},
		{false, false, store.SwitchChange{Key: store.ShellCardsSetting, Was: true, Is: false}, "false"},
	} {
		got, err := s.SetSwitch(phone, store.ShellCardsSetting, c.on, "jo", c.weighed)
		if err != nil || *got != c.want {
			t.Fatalf("SetSwitch on=%v weighed=%v = %+v, %v, want %+v", c.on, c.weighed, got, err, c.want)
		}
		if shellCards() != c.reads {
			t.Errorf("after SetSwitch on=%v shell_cards reads %q, want %q", c.on, shellCards(), c.reads)
		}
	}
	evs := changes()
	if len(evs) != 3 {
		t.Fatalf("setting_changed since the refusals = %+v, want the three writes", evs)
	}
	for _, e := range evs {
		if e.Actor != "jo" || store.Via(e) != "phone" || e.Data["key"] != store.ShellCardsSetting {
			t.Errorf("setting_changed %d = %s via %q, %v, want jo via phone, shell_cards", e.Seq, e.Actor, store.Via(e), e.Data)
		}
	}
}
