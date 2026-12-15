package dispatch_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// quotaYard is a yard with two groups that start agents, `a` of kind kimi
// (whose windows the stand-in source answers for) and `b` of kind codex,
// and one route for stage new that names first and then the further groups.
func quotaYard(t *testing.T, first string, further ...string) (store.API, *fakeRunner, *dispatch.Dispatcher, *standIn, *store.Route, *time.Time) {
	t.Helper()
	s := storetest.New(t)
	f := &fakeRunner{dead: map[string]bool{}}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": f}, Backoff: time.Nanosecond}
	t.Cleanup(func() { dispatch.WaitLimitsIdle(d) })
	now := noon()
	dispatch.SetClock(d, func() time.Time { return now })
	ctx := context.Background()
	must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Limit: 5, Config: map[string]any{"kind": "kimi"}}, "me"))
	must(t, s.PutGroup(ctx, store.Group{Name: "b", Runner: "herdr", Limit: 5, Config: map[string]any{"kind": "codex"}}, "me"))
	p := newStandIn(t, s)
	g := store.ParseRouteGroup(first)
	r := store.Route{Stage: "new", Group: g.Name, When: g.When}
	for _, e := range further {
		r.Else = append(r.Else, store.ParseRouteGroup(e))
	}
	saved, err := s.AddRoute(ctx, r, "me")
	must(t, err)
	// These tests are of what a route's reads ask: the daemon's first pass
	// would have warmed the keys already (rewarmLimits).
	dispatch.MarkLimitsWarmed(d)
	return s, f, d, p, saved, &now
}

// restarted is d replaced by a daemon on the same store, as a landing
// replaces it: what d remembered of what it said is gone, and so is its cache
// of the provider's windows, which a test primes again as it did for d. now is
// the clock the new daemon reads. d stops with the clock where it was: the
// cleanup of a daemon waits for its answers to be fresh by its clock, and a
// clock that moved on without it would leave them stale for ever, since no
// read of d stamps its scheduler's time again.
func restarted(t *testing.T, d *dispatch.Dispatcher, now *time.Time) *dispatch.Dispatcher {
	t.Helper()
	stopped := *now
	dispatch.SetClock(d, func() time.Time { return stopped })
	next := &dispatch.Dispatcher{Store: d.Store, Runners: d.Runners, Backoff: d.Backoff}
	t.Cleanup(func() { dispatch.WaitLimitsIdle(next) })
	dispatch.SetClock(next, func() time.Time { return *now })
	dispatch.MarkLimitsWarmed(next)
	return next
}

// weekly is a report with the Weekly window at week percent and the 5h
// window at five, resetting three days and one hour after noon.
func weekly(week, five float64) string {
	return fmt.Sprintf(`{"provider":"Kimi","windows":[`+
		`{"label":"5h","used_percent":%v,"resets_at":%q},{"label":"Weekly","used_percent":%v,"resets_at":%q}]}`,
		five, noon().Add(time.Hour).Format(time.RFC3339), week, noon().Add(72*time.Hour).Format(time.RFC3339))
}

// weeklyResetting is a report with the Weekly window at week percent
// resetting the given time after noon, the dispatcher's clock in these tests.
func weeklyResetting(week float64, in time.Duration) string {
	return fmt.Sprintf(`{"provider":"Kimi","windows":[{"label":"Weekly","used_percent":%v,"resets_at":%q}]}`,
		week, noon().Add(in).Format(time.RFC3339))
}

func newBead(t *testing.T, s store.API, title string) store.Bead {
	t.Helper()
	b, err := s.CreateBead(context.Background(), store.NewBead{Title: title}, "me")
	must(t, err)
	return *b
}

// claimedBy is the group that has the bead, "" for none, and its claimed
// event's data.
func claimedBy(t *testing.T, s store.API, id string) (string, map[string]any) {
	t.Helper()
	b, err := s.GetBead(context.Background(), id)
	must(t, err)
	if b.Group == nil {
		if evs := eventKinds(t, s, id, "claimed"); len(evs) != 0 {
			t.Fatalf("bead %s has no group and a claimed event: %v", id, evs)
		}
		return "", nil
	}
	evs := eventKinds(t, s, id, "claimed")
	if len(evs) != 1 {
		t.Fatalf("claimed events of %s = %v, want one", id, evs)
	}
	return *b.Group, evs[0].Data
}

// A quota condition gates on the conditioned group's own login: two groups
// of one kind on different logins read different windows, and the bead goes
// by the first group's, not the ambient answer. Each login is asked once,
// whatever the other reads.
func TestQuotaConditionGatesOnTheGroupsOwnWindows(t *testing.T) {
	// Serial: it changes process environment, which parallel tests cannot share.
	ctx := context.Background()
	t.Setenv("CODEX_HOME", "operator")
	s := storetest.New(t)
	f := &fakeRunner{dead: map[string]bool{}}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": f}, Backoff: time.Nanosecond}
	now := noon()
	dispatch.SetClock(d, func() time.Time { return now })
	aEnv := loginEnv(t, "a-login")
	must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Limit: 5,
		Config: map[string]any{"kind": "codex", "env_file": aEnv}}, "me"))
	must(t, s.PutGroup(ctx, store.Group{Name: "b", Runner: "herdr", Limit: 5,
		Config: map[string]any{"kind": "codex", "env_file": loginEnv(t, "b-login")}}, "me"))
	p := newLoginStandIn(t, s)
	p.sayAs("a-login", weekly(85, 10))
	p.sayAs("b-login", weekly(10, 10))
	p.sayAs("operator", weekly(10, 10))
	_, err := s.AddRoute(ctx, store.Route{Stage: "new", Group: "a", When: "Weekly<80",
		Else: []store.RouteGroup{{Name: "b", When: "Weekly<80"}}}, "me")
	must(t, err)

	primeGroupLimits(t, s, d, "a")
	primeGroupLimits(t, s, d, "b")
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, b.ID)
	if group != "b" {
		t.Fatalf("claimed by %q with %v, want b: a's own login is past the threshold", group, data)
	}
	passed, _ := data["passed"].([]any)
	if len(passed) != 1 {
		t.Fatalf("passed = %v, want the one group", data["passed"])
	}
	if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
		one["reason"] != "Kimi's Weekly window is 85% used, the route asks under 80" {
		t.Fatalf("passed = %v, want a passed over on its own 85%%", one)
	}
	if got, want := p.asks(), []string{"openai a-login", "openai b-login"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("asks = %v, want %v: each login read once, the ambient answer never", got, want)
	}

	// Within the five minutes the answers are kept, per login: a bead
	// more asks nothing.
	b = newBead(t, s, "y")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "b" {
		t.Fatalf("claimed by %q, want b", group)
	}
	if got := p.asks(); len(got) != 2 {
		t.Fatalf("asks = %v, want no further run within the five minutes", got)
	}

	// Changing the env_file in place changes which login this group burns,
	// so a fresh answer is needed even inside the old login's cache window.
	if err := os.WriteFile(aEnv, []byte("CODEX_HOME=a-login-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.sayAs("a-login-2", weekly(10, 10))
	primeGroupLimits(t, s, d, "a")
	b = newBead(t, s, "login changed")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "a" {
		t.Fatalf("claimed by %q, want a after the group's login changes", group)
	}
	if got, want := p.asks(), []string{"openai a-login", "openai b-login", "openai a-login-2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("asks = %v, want a fresh read under the group's new login", got)
	}

	// After them a's windows open again, and the bead goes to a on its
	// own answer, read once more.
	now = now.Add(6 * time.Minute)
	p.sayAs("a-login-2", weekly(10, 10))
	primeGroupLimits(t, s, d, "a")
	b = newBead(t, s, "z")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "a" {
		t.Fatalf("claimed by %q, want a", group)
	}
	if got, want := p.asks(), []string{"openai a-login", "openai b-login", "openai a-login-2", "openai a-login-2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("asks = %v, want %v", got, want)
	}
}

// Groups on one login read the same answer, so a route does not ask the
// provider twice for it, whichever env_file carries the login and whatever
// else that file sets. A file that sets only build caps carries no login: its
// group reads the machine's, as a group with no env_file does, and not a login
// of its own with the same numbers.
func TestQuotaMemoryIsSharedAcrossGroupsWithTheSameLogin(t *testing.T) {
	// Serial: it changes process environment, which parallel tests cannot share.
	ctx := context.Background()
	t.Setenv("CODEX_HOME", "operator")
	s := storetest.New(t)
	f := &fakeRunner{dead: map[string]bool{}}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": f}, Backoff: time.Nanosecond}
	dir := t.TempDir()
	sameLogin, caps := filepath.Join(dir, "same-login.env"), filepath.Join(dir, "caps.env")
	must(t, os.WriteFile(sameLogin, []byte("GOFLAGS=-trimpath\nCODEX_HOME=shared-login\n"), 0o600))
	must(t, os.WriteFile(caps, []byte("GOMAXPROCS=4\nGOFLAGS=-trimpath\n"), 0o600))
	groups := []struct{ name, env string }{
		{"a", loginEnv(t, "shared-login")},
		{"b", sameLogin}, // the login of a from another file, with other entries beside it
		{"c", caps},      // build caps only: the machine's login
		{"d", ""},        // no file: the machine's login
	}
	var further []store.RouteGroup
	for _, g := range groups {
		cfg := map[string]any{"kind": "codex"}
		if g.env != "" {
			cfg["env_file"] = g.env
		}
		must(t, s.PutGroup(ctx, store.Group{Name: g.name, Runner: "herdr", Limit: 5, Config: cfg}, "me"))
		if g.name != "a" {
			further = append(further, store.RouteGroup{Name: g.name, When: "Weekly<80"})
		}
	}
	p := newLoginStandIn(t, s)
	p.sayAs("shared-login", weekly(85, 10))
	p.sayAs("operator", weekly(85, 10))
	_, err := s.AddRoute(ctx, store.Route{Stage: "new", Group: "a", When: "Weekly<80", Else: further}, "me")
	must(t, err)
	for _, g := range groups {
		primeGroupLimits(t, s, d, g.name)
	}
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "" {
		t.Fatalf("claimed by %q, want every group to wait: both logins are past the threshold", group)
	}
	if got, want := p.asks(), []string{"openai shared-login", "openai operator"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("asks = %v, want one read for the shared login and one for the machine's, whoever shares them", got)
	}
}

// A group whose provider's window is past the route's threshold is passed
// over for the next group of the route, and the claimed event says by
// which route and why; under the threshold the first group takes the bead.
func TestRouteTakesTheFirstGroupWhoseQuotaConditionHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, p, r, _ := quotaYard(t, "a@Weekly<80", "b")
	p.say(weekly(85, 10))
	primeGroupLimits(t, s, d, "a")
	primeGroupLimits(t, s, d, "b")
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, b.ID)
	if group != "b" || data["group"] != "b" || data["route"] != r.ID || data["limits_unknown"] != nil {
		t.Fatalf("claimed by %q with %v, want b by route %s", group, data, r.ID)
	}
	passed, _ := data["passed"].([]any)
	if len(passed) != 1 {
		t.Fatalf("passed = %v, want the one group", data["passed"])
	}
	if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
		one["reason"] != "Kimi's Weekly window is 85% used, the route asks under 80" {
		t.Fatalf("passed = %v", one)
	}
	if evs := eventKinds(t, s, b.ID, "quota_wait"); len(evs) != 0 {
		t.Fatalf("quota_wait for a bead that started: %v", evs)
	}

	s, _, d, p, r, _ = quotaYard(t, "a@Weekly<80", "b")
	p.say(weekly(70, 10))
	primeGroupLimits(t, s, d, "a")
	b = newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, b.ID); group != "a" || data["route"] != r.ID || data["passed"] != nil || data["limits_unknown"] != nil {
		t.Fatalf("at 70%%: claimed by %q with %v, want a, nobody passed over", group, data)
	}

	// A comparison that ends in a duration holds a window past its number
	// that resets within it: a takes the bead at 90% resetting in 20 hours,
	// and the claimed event says which window was held and for what.
	s, _, d, p, r, _ = quotaYard(t, "a@Weekly<80/1d", "b")
	p.say(weeklyResetting(90, 20*time.Hour))
	primeGroupLimits(t, s, d, "a")
	b = newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, b.ID); group != "a" || data["route"] != r.ID || data["passed"] != nil || data["limits_unknown"] != nil ||
		!reflect.DeepEqual(data["held"], []any{"Weekly 90% but resets in 20h"}) {
		t.Fatalf("at 90%% resetting in 20h: claimed by %q with %v, want a, the Weekly window held", group, data)
	}

	// Three days away it is not soon: the group is passed over for its
	// number, as it would be without the duration, and nothing is held.
	s, _, d, p, r, _ = quotaYard(t, "a@Weekly<80/1d", "b")
	p.say(weekly(90, 10))
	primeGroupLimits(t, s, d, "a")
	primeGroupLimits(t, s, d, "b")
	b = newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	group, data = claimedBy(t, s, b.ID)
	if group != "b" || data["route"] != r.ID || data["held"] != nil || data["limits_unknown"] != nil {
		t.Fatalf("at 90%% resetting in 3 days: claimed by %q with %v, want b by route %s, nothing held", group, data, r.ID)
	}
	passed, _ = data["passed"].([]any)
	if len(passed) != 1 {
		t.Fatalf("passed = %v, want the one group", data["passed"])
	}
	if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
		one["reason"] != "Kimi's Weekly window is 90% used, the route asks under 80" {
		t.Fatalf("passed = %v", one)
	}

	// A window the provider said was used up stays so until it resets, and the
	// group is passed over for it when the cache has no fresh answer: the
	// answer gone stale with its refresh pending, then one whose refresh
	// failed. The reason says it is the last known. A group the cache knows
	// nothing of holds the bead until its answer lands, and so does a group
	// whose used-up window has reset, since nothing says it is open. The
	// group a bead falls to is read fresh in these rows: a bead waits for a
	// group whose limits are not known yet.
	const usedUp = "Kimi's Weekly window is 100% used, the route asks under 100"
	const lastKnown = usedUp + " (last known: used up until 13:00)"
	wantPassed := func(t *testing.T, data map[string]any, reason string) {
		t.Helper()
		passed, _ := data["passed"].([]any)
		if len(passed) != 1 {
			t.Fatalf("passed = %v, want the one group", data["passed"])
		}
		if one, _ := passed[0].(map[string]any); one["group"] != "a" || one["reason"] != reason {
			t.Fatalf("passed = %v, want a passed over with %q", one, reason)
		}
	}
	t.Run("a window used up stays so while the cache has no fresh answer", func(t *testing.T) {
		s, _, d, p, _, now := quotaYard(t, "a", "b")
		p.sayFor("moonshot", weeklyResetting(100, time.Hour))
		primeGroupLimits(t, s, d, "a")
		primeGroupLimits(t, s, d, "b")
		fresh := newBead(t, s, "fresh")
		must(t, d.Reconcile(ctx))
		group, data := claimedBy(t, s, fresh.ID)
		if group != "b" || data["limits_unknown"] != nil {
			t.Fatalf("fresh: claimed by %q with %v, want b, nothing unknown", group, data)
		}
		wantPassed(t, data, usedUp)

		// a's answer is stale with the clock and its refresh is pending; b's
		// is asked again at the new time, so the bead is not held for it.
		*now = now.Add(6 * time.Minute)
		primeGroupLimits(t, s, d, "b")
		p.hold()
		stale := newBead(t, s, "stale")
		must(t, d.Reconcile(ctx))
		group, data = claimedBy(t, s, stale.ID)
		if group != "b" || data["limits_unknown"] != nil {
			t.Fatalf("stale: claimed by %q with %v, want b, nothing unknown of its fresh answer", group, data)
		}
		wantPassed(t, data, lastKnown)

		p.fail()
		p.unhold()
		dispatch.WaitLimitsIdle(d)
		failed := newBead(t, s, "failed")
		must(t, d.Reconcile(ctx))
		group, data = claimedBy(t, s, failed.ID)
		if group != "b" || data["limits_unknown"] != nil {
			t.Fatalf("failed: claimed by %q with %v, want b past a, whose command failed", group, data)
		}
		wantPassed(t, data, lastKnown)

		// The reset has come and a's answer is stale again, with its command
		// still hanging. Nothing says the window is used up and nothing
		// fresh says it is open, so the bead is held for the answer. The
		// command's failure, when it lands, is that answer: a takes the
		// bead, and the claim says the limits were not known.
		p.hold()
		*now = noon().Add(61 * time.Minute)
		after := newBead(t, s, "after the reset")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, after.ID); group != "" || len(eventKinds(t, s, after.ID, "limits_wait")) != 1 {
			t.Fatalf("after the reset: claimed by %q, want it held with one limits_wait while a's answer is asked for", group)
		}
		p.unhold()
		dispatch.WaitLimitsIdle(d)
		must(t, d.Reconcile(ctx))
		group, data = claimedBy(t, s, after.ID)
		if unknown, _ := data["limits_unknown"].(string); group != "a" || data["passed"] != nil || !strings.Contains(unknown, "not logged in") {
			t.Fatalf("after the reset: claimed by %q with %v, want a, its limits not known: the command failed", group, data)
		}
	})
	t.Run("a fresh answer lifts it, and a key never answered holds the bead for one", func(t *testing.T) {
		s, _, d, p, _, now := quotaYard(t, "a", "b")
		p.sayFor("moonshot", weeklyResetting(100, time.Hour))
		p.hold()
		cold := newBead(t, s, "cold")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, cold.ID); group != "" || len(eventKinds(t, s, cold.ID, "limits_wait")) != 1 {
			t.Fatalf("cold: claimed by %q, want it held with one limits_wait: nothing is remembered yet", group)
		}

		// The run lands: the window is used up, and the cache keeps it past
		// its age. The bead is routed by it, b's answer being asked in turn.
		p.unhold()
		dispatch.WaitLimitsIdle(d)
		must(t, d.Reconcile(ctx))
		dispatch.WaitLimitsIdle(d)
		must(t, d.Reconcile(ctx))
		answered, claim := claimedBy(t, s, cold.ID)
		if answered != "b" || claim["limits_unknown"] != nil {
			t.Fatalf("cold, answered: claimed by %q with %v, want b, a being used up", answered, claim)
		}
		wantPassed(t, claim, usedUp)
		*now = now.Add(6 * time.Minute)
		primeGroupLimits(t, s, d, "b")
		p.hold()
		stale := newBead(t, s, "stale")
		must(t, d.Reconcile(ctx))
		group, data := claimedBy(t, s, stale.ID)
		if group != "b" {
			t.Fatalf("stale: claimed by %q with %v, want b", group, data)
		}
		wantPassed(t, data, lastKnown)

		// The provider says the window is open: the answer that lands replaces
		// what was remembered, and a takes the bead.
		p.sayFor("moonshot", kimiOpen)
		p.unhold()
		dispatch.WaitLimitsIdle(d)
		open := newBead(t, s, "open")
		must(t, d.Reconcile(ctx))
		if group, data := claimedBy(t, s, open.ID); group != "a" || data["passed"] != nil || data["limits_unknown"] != nil {
			t.Fatalf("open: claimed by %q with %v, want a: the provider says the window is open", group, data)
		}
	})
	t.Run("a group the bead falls to is held for when its own limits are not known", func(t *testing.T) {
		// a is read fresh and passed over; b has never been asked. The wait
		// names a with its reason, and says why b's limits are not known.
		s, _, d, p, r, _ := quotaYard(t, "a", "b")
		p.sayFor("moonshot", weeklyResetting(100, time.Hour))
		primeGroupLimits(t, s, d, "a")
		p.hold()
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want it held for b's answer", group)
		}
		evs := eventKinds(t, s, b.ID, "limits_wait")
		if len(evs) != 1 {
			t.Fatalf("limits_wait events = %v, want one", evs)
		}
		if reason, _ := evs[0].Data["reason"].(string); evs[0].Data["route"] != r.ID ||
			reason != "the limits of b were not known: no fresh answer yet: the limits command is being asked in the background" {
			t.Fatalf("limits_wait = %v, want the route and why b's limits are not known", evs[0].Data)
		}
		wantPassed(t, evs[0].Data, usedUp)
	})
	t.Run("a window used up until a reset ahead holds however old the report is", func(t *testing.T) {
		// Past ten minutes only that still holds: a Weekly window used up
		// until a reset ahead, last seen twenty minutes ago, passes the
		// group over with the reset it gave.
		s, _, d, _, _, now := quotaYard(t, "a", "b")
		used, reset := 100.0, noon().Add(time.Hour)
		asked := now.Add(-20 * time.Minute)
		rememberGroupLimits(t, s, d, "a", asked, &limits.Report{
			Source: "quokka", Provider: "Kimi", AskedAt: asked,
			Windows: []limits.Window{{Label: "Weekly", UsedPercent: &used, ResetsAt: &reset}},
		})
		primeGroupLimits(t, s, d, "b")
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		dispatch.WaitLimitsIdle(d)
		group, data := claimedBy(t, s, b.ID)
		if group != "b" {
			t.Fatalf("claimed by %q with %v, want b", group, data)
		}
		wantPassed(t, data, lastKnown)
	})
	// A duration on the condition is read as it is for a fresh window: what
	// was last known holds within it, and the claim says so; beyond it the
	// group is passed over.
	t.Run("a duration holds what was last known as it holds a fresh window", func(t *testing.T) {
		for name, tc := range map[string]struct {
			resets time.Duration
			group  string
		}{
			"the reset is within the duration": {20 * time.Hour, "a"},
			"the reset is beyond the duration": {72 * time.Hour, "b"},
		} {
			t.Run(name, func(t *testing.T) {
				s, _, d, p, _, now := quotaYard(t, "a@Weekly<80/1d", "b")
				p.sayFor("moonshot", weeklyResetting(100, tc.resets))
				primeGroupLimits(t, s, d, "a")
				*now = now.Add(6 * time.Minute)
				primeGroupLimits(t, s, d, "b")
				p.hold()
				b := newBead(t, s, "x")
				must(t, d.Reconcile(ctx))
				group, data := claimedBy(t, s, b.ID)
				if group != tc.group {
					t.Fatalf("claimed by %q with %v, want %s", group, data, tc.group)
				}
				if tc.group == "a" {
					if data["passed"] != nil || !reflect.DeepEqual(data["held"], []any{"Weekly 100% but resets in 19h 54m (last known)"}) {
						t.Fatalf("claimed with %v, want the Weekly window held for its reset 19h 54m on, as last known", data)
					}
					return
				}
				resets := limits.Clock(noon().Add(tc.resets), *now)
				wantPassed(t, data, "Kimi's Weekly window is 100% used, the route asks under 80 (last known: used up until "+resets+")")
				if data["held"] != nil {
					t.Fatalf("claimed with %v, want nothing held: the reset is beyond the duration", data)
				}
			})
		}
	})
}

// With no further group the bead waits for its group: it is not claimed,
// and one quota_wait event says why and when the first of the windows that
// failed resets, however many passes find it waiting and whatever the
// percentage moves to. It starts once the window is under the threshold.
func TestBeadWaitsWhileNoGroupsConditionHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, p, r, now := quotaYard(t, "a@Weekly<80,5h<50")
	p.say(weekly(85, 60))
	primeGroupLimits(t, s, d, "a")
	b := newBead(t, s, "x")
	for i := range 3 {
		must(t, d.Reconcile(ctx))
		// A later answer with other numbers is the same wait.
		*now = now.Add(6 * time.Minute)
		p.say(weekly(86+float64(i), 60))
		primeGroupLimits(t, s, d, "a")
	}
	if group, _ := claimedBy(t, s, b.ID); group != "" {
		t.Fatalf("claimed by %q, want nobody: a's windows are past the thresholds", group)
	}
	evs := eventKinds(t, s, b.ID, "quota_wait")
	if len(evs) != 1 {
		t.Fatalf("quota_wait events = %v, want one", evs)
	}
	data := evs[0].Data
	reason, _ := data["reason"].(string)
	if data["cause"] != "quota" {
		t.Fatalf("quota_wait cause = %v, want quota", data["cause"])
	}
	if data["route"] != r.ID || data["stage"] != "new" ||
		reason != "a passed over (Kimi's Weekly window is 85% used, the route asks under 80; Kimi's 5h window is 60% used, the route asks under 50)" {
		t.Fatalf("quota_wait = %v", data)
	}
	// The 5h window resets first.
	if want := noon().Add(time.Hour).UTC().Format(time.RFC3339); data["resets_at"] != want {
		t.Fatalf("resets_at = %v, want the earliest reset %s", data["resets_at"], want)
	}

	// A landing replaces the daemon, which forgets what it said. The one that
	// finds the bead still waiting reads the wait in the log and says nothing
	// of it again.
	d = restarted(t, d, now)
	primeGroupLimits(t, s, d, "a")
	must(t, d.Reconcile(ctx))
	if evs := eventKinds(t, s, b.ID, "quota_wait"); len(evs) != 1 {
		t.Fatalf("quota_wait events after a restart = %v, want still one", evs)
	}

	p.say(weekly(20, 10))
	*now = now.Add(6 * time.Minute)
	primeGroupLimits(t, s, d, "a")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "a" {
		t.Fatalf("claimed by %q once the windows opened, want a", group)
	}
	t.Run("a plain route waits while a provider window is used up", func(t *testing.T) {
		ctx := context.Background()
		s, f, d, p, r, now := quotaYard(t, "a")
		primeGroupLimits(t, s, d, "a")
		first := newBead(t, s, "no limit")
		must(t, d.Reconcile(ctx))
		if group, data := claimedBy(t, s, first.ID); group != "a" || data["route"] != r.ID || data["passed"] != nil || data["limits_unknown"] != nil {
			t.Fatalf("claimed by %q with %v, want a by the route, with nothing said of limits: the provider reports no window", group, data)
		}
		*now = now.Add(6 * time.Minute)
		p.say(weekly(100, 10))
		primeGroupLimits(t, s, d, "a")
		b := newBead(t, s, "x")
		for range 3 {
			must(t, d.Reconcile(ctx))
		}
		if group, _ := claimedBy(t, s, b.ID); group != "" || !reflect.DeepEqual(f.starts(), []string{first.ID}) {
			t.Fatalf("claimed by %q, starts %v, want nobody new: a's Weekly window is used up", group, f.starts())
		}
		evs := eventKinds(t, s, b.ID, "quota_wait")
		if len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one", evs)
		}
		reason, _ := evs[0].Data["reason"].(string)
		if evs[0].Data["route"] != r.ID || reason != "a passed over (Kimi's Weekly window is 100% used, the route asks under 100)" ||
			evs[0].Data["resets_at"] != noon().Add(72*time.Hour).UTC().Format(time.RFC3339) {
			t.Fatalf("quota_wait = %v, want the window and the Weekly window's reset", evs[0].Data)
		}

		// Just under 100% is not used up.
		*now = now.Add(6 * time.Minute)
		p.say(weekly(99.9, 10))
		primeGroupLimits(t, s, d, "a")
		must(t, d.Reconcile(ctx))
		group, data := claimedBy(t, s, b.ID)
		if group != "a" || data["route"] != r.ID || data["passed"] != nil || data["limits_unknown"] != nil {
			t.Fatalf("claimed by %q with %v, want a by the route, nobody passed over", group, data)
		}

		// A window the source says counts for one model alone holds no group
		// with no condition for a bead that names none, however far it is
		// used: a bead goes to a. A shared window used up beside it still
		// holds, and the wait names that one.
		perModel := func(week float64) string {
			return fmt.Sprintf(`{"provider":"Kimi","windows":[{"label":"Weekly","used_percent":%v},`+
				`{"label":"Weekly Fable","model":"Fable","used_percent":100}]}`, week)
		}
		*now = now.Add(6 * time.Minute)
		p.say(perModel(10))
		primeGroupLimits(t, s, d, "a")
		c := newBead(t, s, "y")
		must(t, d.Reconcile(ctx))
		if group, data := claimedBy(t, s, c.ID); group != "a" || data["route"] != r.ID || data["passed"] != nil || data["limits_unknown"] != nil {
			t.Fatalf("claimed by %q with %v, want a by the route: only a per-model window is used up", group, data)
		}
		*now = now.Add(6 * time.Minute)
		p.say(perModel(100))
		primeGroupLimits(t, s, d, "a")
		e := newBead(t, s, "z")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, e.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody: a's Weekly window is used up beside the per-model one", group)
		}
		evs = eventKinds(t, s, e.ID, "quota_wait")
		if len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one", evs)
		}
		if reason, _ := evs[0].Data["reason"].(string); reason != "a passed over (Kimi's Weekly window is 100% used, the route asks under 100)" {
			t.Fatalf("quota_wait reason = %q, want the Weekly window alone", reason)
		}
	})
	t.Run("a reset beyond the route's duration waits, one within it starts", func(t *testing.T) {
		ctx := context.Background()
		s, _, d, p, r, now := quotaYard(t, "a@Weekly<80/1d")
		p.say(weeklyResetting(90, 72*time.Hour))
		primeGroupLimits(t, s, d, "a")
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody: the Weekly window is past 80%% and resets in three days", group)
		}
		evs := eventKinds(t, s, b.ID, "quota_wait")
		if len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one", evs)
		}
		reason, _ := evs[0].Data["reason"].(string)
		if evs[0].Data["route"] != r.ID || reason != "a passed over (Kimi's Weekly window is 90% used, the route asks under 80)" ||
			evs[0].Data["resets_at"] != noon().Add(72*time.Hour).UTC().Format(time.RFC3339) {
			t.Fatalf("quota_wait = %v, want the window and its reset", evs[0].Data)
		}

		// A provider that says no reset gives the duration nothing to hold.
		*now = now.Add(6 * time.Minute)
		p.say(`{"provider":"Kimi","windows":[{"label":"Weekly","used_percent":90}]}`)
		primeGroupLimits(t, s, d, "a")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody: the report says no reset", group)
		}

		// The window now says it resets in under a day: the bead starts, and
		// its claim says the window was held, measured from the pass's clock.
		*now = now.Add(6 * time.Minute)
		p.say(weeklyResetting(90, 20*time.Hour))
		primeGroupLimits(t, s, d, "a")
		must(t, d.Reconcile(ctx))
		group, data := claimedBy(t, s, b.ID)
		if group != "a" || data["route"] != r.ID || data["passed"] != nil ||
			!reflect.DeepEqual(data["held"], []any{"Weekly 90% but resets in 19h 48m"}) {
			t.Fatalf("claimed by %q with %v, want a with the Weekly window held for its reset 19h 48m on", group, data)
		}
	})
	t.Run("a window used up keeps the bead waiting while the cache has no fresh answer", func(t *testing.T) {
		ctx := context.Background()
		s, f, d, p, r, now := quotaYard(t, "a")
		p.say(weeklyResetting(100, time.Hour))
		primeGroupLimits(t, s, d, "a")
		p.hold()
		*now = now.Add(6 * time.Minute)
		b := newBead(t, s, "x")
		for range 3 {
			must(t, d.Reconcile(ctx))
		}
		if group, _ := claimedBy(t, s, b.ID); group != "" || len(f.starts()) != 0 {
			t.Fatalf("claimed by %q, starts %v, want nobody: the window was used up until 13:00, and nothing fresh says otherwise", group, f.starts())
		}
		evs := eventKinds(t, s, b.ID, "quota_wait")
		if len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one", evs)
		}
		reason, _ := evs[0].Data["reason"].(string)
		if evs[0].Data["route"] != r.ID ||
			reason != "a passed over (Kimi's Weekly window is 100% used, the route asks under 100 (last known: used up until 13:00))" ||
			evs[0].Data["resets_at"] != noon().Add(time.Hour).UTC().Format(time.RFC3339) {
			t.Fatalf("quota_wait = %v, want the window as last known and its reset", evs[0].Data)
		}
	})
	t.Run("alternating group and quota waits report once each, across restarts too", func(t *testing.T) {
		ctx := context.Background()
		s, _, d, p, _, now := quotaYard(t, "a@Weekly<80")
		p.say(weekly(85, 10))
		primeGroupLimits(t, s, d, "a")
		pause := func(paused bool) {
			limit := 5
			if paused {
				limit = 0
			}
			_, err := s.SetGroup(ctx, "a", store.GroupEdit{Limit: &limit}, "me")
			must(t, err)
		}
		// A landing replaces the daemon between rounds, which asks the
		// provider again and has said nothing of the bead.
		land := func() {
			t.Helper()
			d = restarted(t, d, now)
			primeGroupLimits(t, s, d, "a")
		}
		b := newBead(t, s, "x")
		for i := range 3 {
			if i > 0 {
				land()
			}
			pause(true)
			must(t, d.Reconcile(ctx))
			pause(false)
			must(t, d.Reconcile(ctx))
		}
		if n := len(eventKinds(t, s, b.ID, "group_wait")); n != 1 {
			t.Fatalf("group_wait events = %d, want 1 over three alternations", n)
		}
		if n := len(eventKinds(t, s, b.ID, "quota_wait")); n != 1 {
			t.Fatalf("quota_wait events = %d, want 1 over three alternations", n)
		}

		// The bead starts once the window opens; the claim forgets its waits.
		*now = now.Add(6 * time.Minute)
		p.say(weekly(20, 10))
		primeGroupLimits(t, s, d, "a")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "a" {
			t.Fatalf("claimed by %q once the window opened, want a", group)
		}

		// Released, it waits again, and each wait reports once more, though
		// a daemon that never saw the first stay finds the waits of it in the
		// log: they are older than the claim, and the new stay is not theirs.
		_, err := s.Release(ctx, b.ID, "try again", store.Expect{}, "me")
		must(t, err)
		d = restarted(t, d, now)
		*now = now.Add(6 * time.Minute)
		p.say(weekly(85, 10))
		primeGroupLimits(t, s, d, "a")
		for i := range 2 {
			if i > 0 {
				land()
			}
			pause(true)
			must(t, d.Reconcile(ctx))
			pause(false)
			must(t, d.Reconcile(ctx))
		}
		if n := len(eventKinds(t, s, b.ID, "group_wait")); n != 2 {
			t.Fatalf("group_wait events = %d, want 2: one more after the release", n)
		}
		if n := len(eventKinds(t, s, b.ID, "quota_wait")); n != 2 {
			t.Fatalf("quota_wait events = %d, want 2: one more after the release", n)
		}
	})
	t.Run("a full first group alternating with a failed load condition reports once each", func(t *testing.T) {
		ctx := context.Background()
		s, _, d, _, _, now := quotaYard(t, "a@machine.load<80", "b@machine.load<80")
		say, _ := machineStandIn(t, s)
		// a fills its one slot, so the bead below waits for a whenever
		// the load is under the threshold, and for the load whenever
		// every group's condition fails.
		limit := 1
		_, err := s.SetGroup(ctx, "a", store.GroupEdit{Limit: &limit}, "me")
		must(t, err)
		say(loadReport(12))
		dispatch.PrimeSourceLimits(d, ctx, "machine")
		primeGroupLimits(t, s, d, "a")
		first := newBead(t, s, "first")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, first.ID); group != "a" {
			t.Fatalf("claimed by %q, want a to fill its one slot", group)
		}
		b := newBead(t, s, "x")
		pass := func(load float64) {
			t.Helper()
			*now = now.Add(6 * time.Minute)
			say(loadReport(load))
			dispatch.PrimeSourceLimits(d, ctx, "machine")
			primeGroupLimits(t, s, d, "a") // judged by <100 on its provider besides
			must(t, d.Reconcile(ctx))
		}
		for i := range 10 {
			if i%2 == 0 {
				pass(93) // over: every group's condition fails, quota_wait
			} else {
				pass(12) // under: a is chosen, but a is full, group_wait
			}
		}
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody over the ten passes", group)
		}
		if n := len(eventKinds(t, s, b.ID, "group_wait")); n != 1 {
			t.Fatalf("group_wait events = %d, want 1 over ten alternating passes", n)
		}
		if n := len(eventKinds(t, s, b.ID, "quota_wait")); n != 2 {
			t.Fatalf("quota_wait events = %d, want 2: machine_held once after a sustained machine stay", n)
		}

		// The bead starts once a has room and the load is under; the
		// claim forgets its waits, so after a release each reports
		// once more.
		limit = 5
		_, err = s.SetGroup(ctx, "a", store.GroupEdit{Limit: &limit}, "me")
		must(t, err)
		pass(12)
		if group, _ := claimedBy(t, s, b.ID); group != "a" {
			t.Fatalf("claimed by %q once a had room, want a", group)
		}
		_, err = s.Release(ctx, b.ID, "try again", store.Expect{}, "me")
		must(t, err)
		limit = 1
		_, err = s.SetGroup(ctx, "a", store.GroupEdit{Limit: &limit}, "me")
		must(t, err)
		pass(93)
		pass(12)
		if n := len(eventKinds(t, s, b.ID, "group_wait")); n != 2 {
			t.Fatalf("group_wait events = %d, want 2: one more after the release", n)
		}
		if n := len(eventKinds(t, s, b.ID, "quota_wait")); n != 3 {
			t.Fatalf("quota_wait events = %d, want 3: the old machine wait and held wait, plus one initial wait after the release", n)
		}

		// A stage change re-keys the waits: moved to a stage with the
		// same shape of route, each reports once more.
		_, err = s.AddRoute(ctx, store.Route{Stage: "later", Group: "a", When: "machine.load<80",
			Else: []store.RouteGroup{{Name: "b", When: "machine.load<80"}}}, "me")
		must(t, err)
		_, err = s.Advance(ctx, b.ID, "later", store.Expect{}, "me")
		must(t, err)
		pass(93)
		pass(12)
		if n := len(eventKinds(t, s, b.ID, "group_wait")); n != 3 {
			t.Fatalf("group_wait events = %d, want 3: one more after the stage change", n)
		}
		if n := len(eventKinds(t, s, b.ID, "quota_wait")); n != 4 {
			t.Fatalf("quota_wait events = %d, want 4: one initial, one held, one after release, and one after the stage change", n)
		}
	})
}

// A group at its limit of sessions is waited for, not passed over: only a
// quota condition sends a bead to a further group. The waiting bead gets
// one group_wait event naming the group, and none again on the next pass.
func TestGroupAtItsLimitIsWaitedForNotPassedOver(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, f, d, p, r, _ := quotaYard(t, "a@Weekly<80", "b")
	must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "kimi"}}, "me"))
	p.say(weekly(70, 10))
	primeGroupLimits(t, s, d, "a")
	one, two := newBead(t, s, "one"), newBead(t, s, "two")
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	if got := f.starts(); len(got) != 1 {
		t.Fatalf("starts = %v, want one: a is at its limit", got)
	}
	groups := []string{}
	waiting := ""
	for _, id := range []string{one.ID, two.ID} {
		g, _ := claimedBy(t, s, id)
		groups = append(groups, g)
		if g == "" {
			waiting = id
		}
	}
	if strings.Join(groups, ",") != "a," && strings.Join(groups, ",") != ",a" {
		t.Fatalf("groups of the two beads = %q, want one with a and one waiting", groups)
	}
	evs := eventKinds(t, s, waiting, "group_wait")
	if len(evs) != 1 {
		t.Fatalf("group_wait events of the waiting bead = %d, want 1 over three passes", len(evs))
	}
	data := evs[0].Data
	gs, _ := data["groups"].([]any)
	if data["stage"] != "new" || data["route"] != r.ID || len(gs) != 1 {
		t.Fatalf("group_wait = %v, want stage new, the route and the one group", data)
	}
	g, _ := gs[0].(map[string]any)
	if g["group"] != "a" || !strings.Contains(fmt.Sprint(g["reason"]), "limit (1)") {
		t.Fatalf("group_wait groups = %v, want a at its limit", gs)
	}
	started := one.ID
	if waiting == one.ID {
		started = two.ID
	}
	if evs := eventKinds(t, s, started, "group_wait"); len(evs) != 0 {
		t.Fatalf("group_wait events of the started bead = %v, want none", evs)
	}
}

// A bead whose only group is at its limit waits with one group_wait event,
// and none again on the next pass. No group is free, so the choice reports
// the wait itself instead of asking the quota.
func TestSingleGroupRouteAtItsLimitWaitsWithOneEvent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, f, d, p, r, now := quotaYard(t, "a")
	must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "kimi"}}, "me"))
	p.say(weekly(70, 10))
	primeGroupLimits(t, s, d, "a")
	one, two := newBead(t, s, "one"), newBead(t, s, "two")
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if got := f.starts(); len(got) != 1 {
		t.Fatalf("starts = %v, want one: a is at its limit", got)
	}
	waiting := one.ID
	if g, _ := claimedBy(t, s, one.ID); g != "" {
		waiting = two.ID
	}
	evs := eventKinds(t, s, waiting, "group_wait")
	if len(evs) != 1 {
		t.Fatalf("group_wait events of the waiting bead = %d, want 1 over two passes", len(evs))
	}
	data := evs[0].Data
	gs, _ := data["groups"].([]any)
	if data["stage"] != "new" || data["route"] != r.ID || len(gs) != 1 {
		t.Fatalf("group_wait = %v, want stage new, the route and the one group", data)
	}
	g, _ := gs[0].(map[string]any)
	if g["group"] != "a" || !strings.Contains(fmt.Sprint(g["reason"]), "limit (1)") {
		t.Fatalf("group_wait groups = %v, want a at its limit", gs)
	}

	// A landing replaces the daemon, which forgets what it said. The bead
	// still waits for the same group on the same route, and the one that finds
	// it so says nothing of it again.
	d = restarted(t, d, now)
	must(t, d.Reconcile(ctx))
	if evs := eventKinds(t, s, waiting, "group_wait"); len(evs) != 1 {
		t.Fatalf("group_wait events of the waiting bead after a restart = %d, want still 1", len(evs))
	}
}

// pacedStandIn replaces the yard's limits source with one whose script
// reads its stdin to the end before it answers: the yard runs the command
// with nothing to read, so a stub that waited on input would hang the
// pass. It answers with what say last set.
func pacedStandIn(t *testing.T, s store.API) (say func(string)) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "provider")
	scripttest.Write(t, script, "#!/bin/sh\ncat >/dev/null\ncat "+dir+"/answer\n")
	// newStandIn's kinds, so replacing it brings no warm-up (rewarmLimits) of
	// its own into a test of what the reads make of an answer.
	_, err := s.PutSource(context.Background(), "quokka.yaml", "name: quokka\nlimits:\n  command: ["+script+
		", \"{provider}\", --json]\n  kinds: { kimi: moonshot, codex: openai, pi: zai }\n", "me")
	must(t, err)
	return func(report string) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(dir, "answer"), []byte(report), 0o600))
	}
}

// paced is a report with the Weekly window at week percent and the 5h
// window at five; weekTarget is the Weekly window's target, "" for a
// report that gives none.
func paced(week, five float64, weekTarget string) string {
	target := ""
	if weekTarget != "" {
		target = `,"target_percent":` + weekTarget
	}
	return fmt.Sprintf(`{"provider":"Kimi","windows":[{"label":"5h","used_percent":%v},{"label":"Weekly","used_percent":%v%s}]}`,
		five, week, target)
}

// A route may pass a group over when its window is burned past the share
// of it that has passed: with used 38 and target 17 the bead goes to the
// further group, with used 20 to the first. A window with no target cannot
// be shown under it: the group is passed over for it, as for a number.
func TestRouteComparesThePaceWithTheTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, _, r, _ := quotaYard(t, "a@Weekly<target+10", "b")
	say := pacedStandIn(t, s)
	say(paced(38, 10, "17"))
	primeGroupLimits(t, s, d, "a")
	primeGroupLimits(t, s, d, "b")
	b := newBead(t, s, "past")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, b.ID)
	if group != "b" || data["route"] != r.ID {
		t.Fatalf("at used 38, target 17: claimed by %q with %v, want b", group, data)
	}
	passed, _ := data["passed"].([]any)
	if len(passed) != 1 {
		t.Fatalf("passed = %v, want the one group", data["passed"])
	}
	if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
		one["reason"] != "Kimi's Weekly window is 38% used, the route asks under target 17% + 10" {
		t.Fatalf("passed = %v", one)
	}

	s, _, d, _, _, _ = quotaYard(t, "a@Weekly<target+10", "b")
	say = pacedStandIn(t, s)
	say(paced(20, 10, "17"))
	primeGroupLimits(t, s, d, "a")
	b = newBead(t, s, "within")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, b.ID); group != "a" || data["passed"] != nil || data["limits_unknown"] != nil {
		t.Fatalf("at used 20, target 17: claimed by %q with %v, want a, nobody passed over", group, data)
	}

	s, _, d, _, _, _ = quotaYard(t, "a@Weekly<target+10", "b")
	say = pacedStandIn(t, s)
	say(paced(99, 99, ""))
	primeGroupLimits(t, s, d, "a")
	b = newBead(t, s, "untargeted")
	must(t, d.Reconcile(ctx))
	// a cannot be shown under a target it does not say, so the bead falls
	// to b, whose own answer is still on its way on this pass.
	dispatch.WaitLimitsIdle(d)
	must(t, d.Reconcile(ctx))
	group, data = claimedBy(t, s, b.ID)
	if group != "b" || data["limits_unknown"] != nil {
		t.Fatalf("with no target: claimed by %q with %v, want b past a, which says no target", group, data)
	}
	passed, _ = data["passed"].([]any)
	if len(passed) != 1 {
		t.Fatalf("passed = %v, want the one group", data["passed"])
	}
	if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
		one["reason"] != "Kimi's report does not say the target of the Weekly window" {
		t.Fatalf("passed = %v, want a passed over for its missing target", one)
	}

	// With no further group the bead waits, and the quota_wait event says
	// the target and the margin.
	s, _, d, _, r, _ = quotaYard(t, "a@Weekly<target+10")
	say = pacedStandIn(t, s)
	say(paced(38, 10, "17"))
	primeGroupLimits(t, s, d, "a")
	b = newBead(t, s, "waiting")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "" {
		t.Fatalf("claimed by %q, want nobody: Weekly is past target 17 + 10", group)
	}
	evs := eventKinds(t, s, b.ID, "quota_wait")
	if len(evs) != 1 {
		t.Fatalf("quota_wait events = %v, want one", evs)
	}
	if reason, _ := evs[0].Data["reason"].(string); evs[0].Data["route"] != r.ID ||
		reason != "a passed over (Kimi's Weekly window is 38% used, the route asks under target 17% + 10)" {
		t.Fatalf("quota_wait = %v", evs[0].Data)
	}

	t.Run("a cold read the last known answers is not held", func(t *testing.T) {
		// The hold is for a choice with nothing to go by. A report two
		// minutes old that still answers the comparison (Weekly under
		// target) is what the route goes by, as before, though the key has
		// no fresh answer and its refresh runs. Nothing is unknown.
		s, _, d, p, r, _ := quotaYard(t, "a@Weekly<target", "b")
		p.hold()
		used, target := 40.0, 44.3
		asked := noon().Add(-2 * time.Minute)
		rememberGroupLimits(t, s, d, "a", asked, &limits.Report{
			Source: "quokka", Provider: "Kimi", AskedAt: asked,
			HoldsFor: 30 * time.Second,
			Windows:  []limits.Window{{Label: "Weekly", UsedPercent: &used, TargetPercent: &target}},
		})
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		group, data := claimedBy(t, s, b.ID)
		if group != "a" || data["route"] != r.ID || data["passed"] != nil || data["limits_unknown"] != nil {
			t.Fatalf("claimed by %q with %v, want a by what was last known, nothing unknown", group, data)
		}
		if evs := eventKinds(t, s, b.ID, "limits_wait"); len(evs) != 0 {
			t.Fatalf("limits_wait events = %v, want none: the last known answered", evs)
		}
	})
	t.Run("a window past its target holds as last known within ten minutes", func(t *testing.T) {
		// With no fresh answer, a Weekly window last seen two minutes
		// ago past its target still passes the group over, the reason
		// saying it is the last known, and the bead waits. HoldsFor
		// stands in for the staleness, as for the machine's answer: the
		// point is a young report with no fresh answer.
		s, _, d, _, r, now := quotaYard(t, "a@Weekly<target", "wait")
		say := pacedStandIn(t, s)
		say(paced(10, 10, "17"))
		used, target := 49.0, 44.3
		asked := now.Add(-2 * time.Minute)
		rememberGroupLimits(t, s, d, "a", asked, &limits.Report{
			Source: "quokka", Provider: "Kimi", AskedAt: asked,
			HoldsFor: 30 * time.Second,
			Windows:  []limits.Window{{Label: "Weekly", UsedPercent: &used, TargetPercent: &target}},
		})
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		dispatch.WaitLimitsIdle(d)
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody: Weekly was past its target two minutes ago", group)
		}
		evs := eventKinds(t, s, b.ID, "quota_wait")
		if len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one", evs)
		}
		if reason, _ := evs[0].Data["reason"].(string); evs[0].Data["route"] != r.ID ||
			reason != "a passed over (Kimi's Weekly window is 49% used, the route asks under target 44.3% (last known))" {
			t.Fatalf("quota_wait = %v", evs[0].Data)
		}
	})
}

// `@<80` reads every window the provider reports.
func TestConditionWithoutALabelReadsEveryWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, p, _, _ := quotaYard(t, "a@<80", "b")
	p.say(weekly(10, 90))
	primeGroupLimits(t, s, d, "a")
	primeGroupLimits(t, s, d, "b")
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, b.ID)
	if group != "b" || !strings.Contains(fmt.Sprint(data["passed"]), "Kimi's 5h window is 90% used, the route asks under 80") {
		t.Fatalf("claimed by %q with %v, want b: the 5h window is past 80", group, data)
	}
}

// A named condition that cannot be shown fails: a failed or unanswered
// source and a window without its number fall to the route's next group,
// while an answered report with no such window holds as known-unlimited
// and says nothing. A group with no condition is judged as it was: it
// takes the bead, its claim saying the limits were not known.
func TestConditionThatCannotBeShownFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		first  string
		break_ func(*testing.T, store.API, *standIn)
		// group takes the bead; passed says why a was passed over (""
		// for none); unknown is in the claim's limits_unknown (""
		// for none said).
		group, passed, unknown string
	}{
		"the command failed": {"a@Weekly<80", func(_ *testing.T, _ store.API, p *standIn) { p.fail() },
			"b", "not logged in", "not logged in"},
		"no such window": {"a@Monthly<80", func(_ *testing.T, _ store.API, p *standIn) { p.say(weekly(99, 99)) },
			"a", "", ""},
		"no windows": {"a@<80", func(*testing.T, store.API, *standIn) {},
			"a", "", ""},
		"no source": {"a@Weekly<80", func(t *testing.T, s store.API, _ *standIn) {
			must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Limit: 5, Config: map[string]any{"kind": "claude"}}, "me"))
		}, "b", "no source of this yard says the limits of claude", ""},
		"no percentage": {"a@Weekly<80", func(_ *testing.T, _ store.API, p *standIn) {
			p.sayFor("moonshot", `{"provider":"Kimi","windows":[{"label":"Weekly"}]}`)
		}, "b", "Kimi's report does not say how far the Weekly window is used", ""},
		// A group with no condition is judged by every window.
		"no condition and the command failed": {"a", func(_ *testing.T, _ store.API, p *standIn) { p.fail() },
			"a", "", "not logged in"},
		"no condition and no source": {"a", func(t *testing.T, s store.API, _ *standIn) {
			must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Limit: 5, Config: map[string]any{"kind": "claude"}}, "me"))
		}, "a", "", "no source of this yard says the limits of claude"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, d, p, _, _ := quotaYard(t, tc.first, "b")
			tc.break_(t, s, p)
			primeGroupLimits(t, s, d, "a")
			b := newBead(t, s, "x")
			must(t, d.Reconcile(ctx))
			// A bead that falls to b waits one pass for b's own answer.
			dispatch.WaitLimitsIdle(d)
			must(t, d.Reconcile(ctx))
			group, data := claimedBy(t, s, b.ID)
			if group != tc.group {
				t.Fatalf("claimed by %q with %v, want %s", group, data, tc.group)
			}
			if tc.passed == "" {
				if data["passed"] != nil {
					t.Fatalf("claimed with %v, want nobody passed over", data)
				}
			} else {
				passed, _ := data["passed"].([]any)
				if len(passed) != 1 {
					t.Fatalf("passed = %v, want the one group", data["passed"])
				}
				if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
					!strings.Contains(fmt.Sprint(one["reason"]), tc.passed) {
					t.Fatalf("passed = %v, want a passed over saying %q", one, tc.passed)
				}
			}
			if unknown, _ := data["limits_unknown"].(string); tc.unknown == "" {
				if data["limits_unknown"] != nil {
					t.Fatalf("claimed with %v, want nothing said of limits", data)
				}
			} else if !strings.Contains(unknown, tc.unknown) {
				t.Fatalf("claimed with %v, want limits_unknown saying %q", data, tc.unknown)
			}
		})
	}
	t.Run("with no further group the bead waits in quota_wait until the answer lands", func(t *testing.T) {
		s, _, d, p, r, now := quotaYard(t, "a@Weekly<80")
		p.fail()
		primeGroupLimits(t, s, d, "a")
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody: a's limits command failed", group)
		}
		evs := eventKinds(t, s, b.ID, "quota_wait")
		if len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one", evs)
		}
		if reason, _ := evs[0].Data["reason"].(string); evs[0].Data["route"] != r.ID ||
			!strings.Contains(reason, "a passed over") || !strings.Contains(reason, "not logged in") {
			t.Fatalf("quota_wait = %v, want a passed over naming its failed source", evs[0].Data)
		}
		// The next background refresh replaces the failure with no hand
		// clearing the wait: the bead starts by it.
		must(t, os.Remove(filepath.Join(p.dir, "fail")))
		p.say(weekly(20, 10))
		*now = now.Add(6 * time.Minute)
		must(t, d.Reconcile(ctx))
		dispatch.WaitLimitsIdle(d)
		must(t, d.Reconcile(ctx))
		if group, data := claimedBy(t, s, b.ID); group != "a" || data["limits_unknown"] != nil {
			t.Fatalf("claimed by %q with %v once the answer landed, want a", group, data)
		}
	})
}

// The limits command runs at most once in five minutes for a provider,
// however many beads are ready and however many passes there are, an
// answer that failed included; and for a route with no condition only where
// its group starts agents.
func TestLimitsAreAskedOnceInFiveMinutesAndOnlyForAGatedRoute(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, f, d, p, _, now := quotaYard(t, "a@Weekly<80", "b")
	p.say(weekly(70, 10))
	primeGroupLimits(t, s, d, "a")
	for i := range 4 {
		newBead(t, s, fmt.Sprint("b", i))
	}
	for range 4 { // one start per pass for the group (starts.go)
		must(t, d.Reconcile(ctx))
	}
	newBead(t, s, "later")
	*now = now.Add(4 * time.Minute)
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	if got := f.starts(); len(got) != 5 {
		t.Fatalf("starts = %v, want all five", got)
	}
	if asks := p.asks(); len(asks) != 1 || asks[0] != "moonshot" {
		t.Fatalf("the limits command ran for %v, want once, for a's provider", asks)
	}
	// Nothing is ready: the answer may grow old unasked.
	*now = now.Add(time.Hour)
	must(t, d.Reconcile(ctx))
	if asks := p.asks(); len(asks) != 1 {
		t.Fatalf("the limits command ran %d times with nothing ready, want 1", len(asks))
	}
	p.fail()
	for i := range 3 {
		newBead(t, s, fmt.Sprint("c", i))
		must(t, d.Reconcile(ctx))
		*now = now.Add(time.Minute)
	}
	dispatch.WaitLimitsIdle(d)
	// a's provider ran once more for the failure, remembered as an answer
	// is. (The beads it fails fall to b, whose provider a pass may ask
	// for the first time; that run is b's, not a's.)
	moonshot := 0
	for _, ask := range p.asks() {
		if ask == "moonshot" {
			moonshot++
		}
	}
	if moonshot != 2 {
		t.Fatalf("the limits command ran for %v, want moonshot twice: a failure is remembered as an answer is", p.asks())
	}

	// A route with no condition is read as well, for the provider of the
	// group that takes the bead: b is not reached, so it is not asked.
	s, f, d, p, _, _ = quotaYard(t, "a", "b")
	primeGroupLimits(t, s, d, "a")
	newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	if got, asks := f.starts(), p.asks(); len(got) != 1 || len(asks) != 1 || asks[0] != "moonshot" {
		t.Fatalf("a route with no condition: starts %v, limits command ran for %v, want one start and one run, for a's provider", got, asks)
	}
}

// A route with one group and no condition claims as it always did; its
// claimed event names the route beside what it carried before, and a group
// that starts no agents does not ask for limits.
func TestRouteWithoutAConditionDispatchesAsBefore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, f, d := setup(t)
	must(t, s.PutGroup(ctx, store.Group{Name: "builders", Runner: "fake"}, "me"))
	r, err := s.AddRoute(ctx, store.Route{Stage: "new", Group: "builders"}, "me")
	must(t, err)
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, b.ID)
	if group != "builders" || len(f.starts()) != 1 {
		t.Fatalf("claimed by %q, starts %v", group, f.starts())
	}
	if len(data) != 4 || data["group"] != "builders" || data["stage"] != "new" || data["session"] == nil || data["route"] != r.ID {
		t.Fatalf("claimed = %v, want group, stage, session and the route", data)
	}

	// A plain route to an exec group never runs the limits command, whatever
	// the yard's source says about the default agent kind's used-up window.
	s2 := storetest.New(t)
	f2 := &fakeRunner{dead: map[string]bool{}}
	d2 := &dispatch.Dispatcher{Store: s2, Runners: map[string]dispatch.Runner{"exec": f2}, Backoff: time.Nanosecond}
	dir := t.TempDir()
	asked, script := filepath.Join(dir, "asked"), filepath.Join(dir, "provider")
	scripttest.Write(t, script, "#!/bin/sh\necho \"$1\" >>"+asked+
		"\necho '{\"provider\":\"Claude\",\"windows\":[{\"label\":\"5h\",\"used_percent\":100}]}'}\n")
	_, err = s2.PutSource(ctx, "quokka.yaml", "name: quokka\nlimits:\n  command: ["+script+", \"{provider}\", --json]\n  kinds: { claude: claude }\n", "me")
	must(t, err)
	must(t, s2.PutGroup(ctx, store.Group{Name: "refinery", Runner: "exec", Limit: 5, Config: map[string]any{"cmd": "true"}}, "me"))
	_, err = s2.AddRoute(ctx, store.Route{Stage: "new", Group: "refinery"}, "me")
	must(t, err)
	b2 := newBead(t, s2, "exec")
	must(t, d2.Reconcile(ctx))
	if group, _ := claimedBy(t, s2, b2.ID); group != "refinery" || len(f2.starts()) != 1 {
		t.Fatalf("claimed by %q, starts %v, want refinery to start it", group, f2.starts())
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Fatalf("the limits command ran or could not be checked (%v), want no run for a group that starts no agents", err)
	}
}

// A stage a bead is not in yet has no chosen group: the job of a bead whose
// next stage has a route with several groups names them in order, the flow
// map says agents work it, and neither runs the limits command.
func TestNextStageNamesARoutesGroupsInOrderAndAsksNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	f := &fakeRunner{dead: map[string]bool{}}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": f, "fake": f}, Backoff: time.Nanosecond}
	must(t, s.PutDepot(ctx, store.Depot{Name: "web", Path: "/tmp/web"}, "me"))
	flow, err := store.ParseFlow("draft -> new on done\nnew -> merged\nmerged terminal\n")
	must(t, err)
	flow.Name = "web"
	_, err = s.PutFlow(ctx, *flow, "me")
	must(t, err)
	must(t, s.SetFlowPointer(ctx, "web", "", "web", "me"))
	must(t, s.PutGroup(ctx, store.Group{Name: "drafters", Runner: "fake"}, "me"))
	must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Config: map[string]any{"kind": "kimi"}}, "me"))
	must(t, s.PutGroup(ctx, store.Group{Name: "b", Runner: "herdr", Config: map[string]any{"kind": "codex"}}, "me"))
	p := newStandIn(t, s)
	p.say(weekly(85, 10))
	dispatch.MarkLimitsWarmed(d) // naming the next stage asks nothing; the first pass's warm-up would
	_, err = s.AddRoute(ctx, store.Route{Stage: "draft", Group: "drafters"}, "me")
	must(t, err)
	_, err = s.AddRoute(ctx, store.Route{Stage: "new", Group: "a", When: "Weekly<80", Else: []store.RouteGroup{{Name: "b"}}}, "me")
	must(t, err)
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "draft"}, "me")
	must(t, err)
	must(t, d.Reconcile(ctx))

	f.mu.Lock()
	jobs := append([]dispatch.Job{}, f.jobs...)
	f.mu.Unlock()
	if len(jobs) != 1 || jobs[0].Bead.ID != b.ID {
		t.Fatalf("jobs = %+v, want the one bead's", jobs)
	}
	want := dispatch.NextStage{Stage: "new", Group: "a", Runner: "herdr", Else: []string{"b"}}
	if got := jobs[0].Outcomes; len(got) != 1 || got[0].Outcome != "done" || !reflect.DeepEqual(got[0].NextStage, want) {
		t.Fatalf("outcomes = %+v, want done to %+v", got, want)
	}
	fm := jobs[0].FlowMap
	if fm == nil || len(fm.Stages) != 3 || fm.Stages[1].Name != "new" || fm.Stages[1].Who != store.WhoAgents {
		t.Fatalf("flow map = %+v, want agents at new", fm)
	}
	if asks := p.asks(); len(asks) != 0 {
		t.Fatalf("the limits command ran for %v: nothing was ready at a condition", asks)
	}
}

// A bead that comes back to its stage is routed again, and when a window
// crossed its threshold in between it goes to another group than the one
// that worked it there: the claimed event names that group in `was`, and
// names none when the same group takes the bead again.
func TestClaimedEventNamesTheGroupThatHeldTheBeadInTheStageBefore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, p, _, now := quotaYard(t, "a@Weekly<80", "b")
	p.say(weekly(70, 10))
	primeGroupLimits(t, s, d, "a")
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, b.ID); group != "a" || data["was"] != nil {
		t.Fatalf("first claimed by %q with %v, want a and no group before it", group, data)
	}
	// Review sends it back, twice; the window is past the threshold now.
	p.say(weekly(85, 10))
	for i, want := range []any{"a", nil} {
		_, err := s.Advance(ctx, b.ID, "review", store.Expect{}, "me")
		must(t, err)
		_, err = s.Advance(ctx, b.ID, "new", store.Expect{}, "me")
		must(t, err)
		*now = now.Add(6 * time.Minute)
		primeGroupLimits(t, s, d, "a")
		primeGroupLimits(t, s, d, "b")
		must(t, d.Reconcile(ctx))
		evs := eventKinds(t, s, b.ID, "claimed")
		if len(evs) != i+2 {
			t.Fatalf("claimed events after %d times back = %v", i+1, evs)
		}
		if data := evs[len(evs)-1].Data; data["group"] != "b" || data["was"] != want {
			t.Fatalf("claimed %d times back = %v, want b with was %v", i+1, data, want)
		}
	}
}

// machineStandIn is a source in place of the machine's: the yard's source
// "machine" answers for itself with what say last set, and runs counts how
// often its command ran.
func machineStandIn(t *testing.T, s store.API) (say func(string), runs func() int) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "machine")
	scripttest.Write(t, script, "#!/bin/sh\necho x >>"+dir+"/asked\ncat "+dir+"/answer\n")
	_, err := s.PutSource(context.Background(), "machine.yaml", "name: machine\nlimits:\n  command: ["+script+"]\n", "me")
	must(t, err)
	say = func(report string) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(dir, "answer"), []byte(report), 0o600))
	}
	say(`{"provider":"machine","windows":[]}`)
	return say, func() int {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "asked"))
		if os.IsNotExist(err) {
			return 0
		}
		must(t, err)
		return len(b) / 2
	}
}

// loadReport is what the machine source says with load at load percent,
// swap and disk nearly idle, each with its target.
func loadReport(load float64) string {
	return fmt.Sprintf(`{"provider":"machine","windows":[`+
		`{"label":"load","used_percent":%v,"target_percent":80},`+
		`{"label":"swap","used_percent":10,"target_percent":85},`+
		`{"label":"disk","used_percent":40,"target_percent":90}]}`,
		load)
}

// A route with a condition on a source holds dispatch while the source
// answers over the threshold and releases it under; the wait says the
// source's window, and the source's command runs at most once in five
// minutes however many beads are ready.
func TestRouteWithASourceConditionHoldsAndReleasesDispatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, _, r, now := quotaYard(t, "a@machine.load<80", "wait")
	say, runs := machineStandIn(t, s)
	say(loadReport(93))
	dispatch.PrimeSourceLimits(d, ctx, "machine")
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "" {
		t.Fatalf("claimed by %q, want nobody: machine.load is past the threshold", group)
	}
	evs := eventKinds(t, s, b.ID, "quota_wait")
	if len(evs) != 1 {
		t.Fatalf("quota_wait events = %v, want one", evs)
	}
	if reason, _ := evs[0].Data["reason"].(string); evs[0].Data["route"] != r.ID ||
		reason != "a passed over (machine's load window is 93% used, the route asks under 80)" {
		t.Fatalf("quota_wait = %v", evs[0].Data)
	}
	if _, has := evs[0].Data["resets_at"]; has {
		t.Fatalf("quota_wait = %v: the machine's windows never reset", evs[0].Data)
	}

	say(loadReport(12))
	*now = now.Add(6 * time.Minute)
	dispatch.PrimeSourceLimits(d, ctx, "machine")
	primeGroupLimits(t, s, d, "a") // a condition on a source alone reads a's provider by <100 too
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, b.ID); group != "a" || data["route"] != r.ID || data["passed"] != nil {
		t.Fatalf("claimed by %q with %v, want a with nobody passed over", group, data)
	}
	if got := runs(); got != 2 {
		t.Fatalf("the machine command ran %d times, want 2: once over, once under", got)
	}

	// With no declared source, the built-in gates on this machine's actual
	// load. Half the measured load holds, and ten points above releases; the
	// one-minute average is unlikely to cross either threshold between reads.
	t.Run("built-in machine", func(t *testing.T) {
		r, err := limits.MachineReport(ctx, t.TempDir())
		if err != nil {
			t.Skipf("this machine answers no limits: %v", err)
		}
		load := *r.Windows[0].UsedPercent
		// To a point, as the quota_wait reason renders the threshold.
		point := func(p float64) float64 { return math.Round(p*10) / 10 }
		hold := func() (string, bool) {
			under := point(load / 2)
			if under <= 0 {
				return "", false
			}
			if under > 99 {
				under = 99
			}
			return fmt.Sprintf("%g", under), true
		}
		release := func() (string, bool) {
			if load >= 100 {
				return "", false
			}
			under := point(load + 10)
			if under > 100 {
				under = 100
			}
			return fmt.Sprintf("%g", under), true
		}
		if under, ok := hold(); ok {
			s, _, d, _, r, _ := quotaYard(t, "a@machine.load<"+under, "wait")
			d.Home = t.TempDir()
			dispatch.PrimeSourceLimits(d, ctx, "machine")
			b := newBead(t, s, "x")
			must(t, d.Reconcile(ctx))
			if group, _ := claimedBy(t, s, b.ID); group != "" {
				t.Fatalf("claimed by %q, want nobody: this machine's load is over %s", group, under)
			}
			evs := eventKinds(t, s, b.ID, "quota_wait")
			if len(evs) != 1 {
				t.Fatalf("quota_wait events = %v, want one", evs)
			}
			reason, _ := evs[0].Data["reason"].(string)
			if evs[0].Data["route"] != r.ID || !strings.Contains(reason, "machine's load window is") ||
				!strings.Contains(reason, "the route asks under "+under) {
				t.Fatalf("quota_wait = %v", evs[0].Data)
			}
			if _, has := evs[0].Data["resets_at"]; has {
				t.Fatalf("quota_wait = %v: the built-in never resets", evs[0].Data)
			}
		}
		if under, ok := release(); ok {
			s, _, d, _, r, _ := quotaYard(t, "a@machine.load<"+under, "wait")
			d.Home = t.TempDir()
			dispatch.PrimeSourceLimits(d, ctx, "machine")
			primeGroupLimits(t, s, d, "a") // a condition on a source alone reads a's provider by <100 too
			b := newBead(t, s, "x")
			must(t, d.Reconcile(ctx))
			if group, data := claimedBy(t, s, b.ID); group != "a" || data["route"] != r.ID || data["passed"] != nil {
				if evs := eventKinds(t, s, b.ID, "quota_wait"); len(evs) == 1 {
					if reason, _ := evs[0].Data["reason"].(string); strings.Contains(reason, "the route asks under "+under) {
						t.Skipf("the machine's load rose past the release threshold: %s", reason)
					}
				}
				t.Fatalf("claimed by %q with %v, want a with nobody passed over", group, data)
			}
			if evs := eventKinds(t, s, b.ID, "quota_wait"); len(evs) != 0 {
				t.Fatalf("quota_wait events = %v, want none", evs)
			}
		}
	})
	t.Run("remembered answer hold", func(t *testing.T) {
		// A remembered answer that says how long it holds is asked again
		// once that has passed, within the five minutes: a machine-gated
		// bead parked on one spiked reading waits on it as last known
		// for the pass the re-read is still landing in, and starts on
		// the pass after it lands. An answer that says nothing holds for
		// the whole five minutes, as before.
		for name, tc := range map[string]struct {
			holds time.Duration
			runs  int
		}{
			"the machine's answer is re-read after one pass": {30 * time.Second, 1},
			"a silent answer holds for five minutes":         {0, 0},
		} {
			t.Run(name, func(t *testing.T) {
				s, _, d, _, _, now := quotaYard(t, "a@machine.load<80", "wait")
				say, runs := machineStandIn(t, s)
				say(loadReport(20))
				over := 95.0
				dispatch.RememberSourceAnswer(d, "machine", *now, &limits.Report{
					Source: "machine", Provider: "machine", AskedAt: *now,
					HoldsFor: tc.holds,
					Windows:  []limits.Window{{Label: "load", UsedPercent: &over}},
				})
				b := newBead(t, s, "x")
				*now = now.Add(40 * time.Second)
				must(t, d.Reconcile(ctx))
				dispatch.WaitLimitsIdle(d)
				if group, _ := claimedBy(t, s, b.ID); group != "" {
					t.Fatalf("claimed by %q, want nobody: the 95%% reading holds, fresh or last known", group)
				}
				if tc.holds == 0 {
					if got := runs(); got != 0 {
						t.Fatalf("the machine command ran %d times, want 0", got)
					}
					return
				}
				evs := eventKinds(t, s, b.ID, "quota_wait")
				if len(evs) != 1 {
					t.Fatalf("quota_wait events = %v, want one", evs)
				}
				if reason, _ := evs[0].Data["reason"].(string); reason != "a passed over (machine's load window is 95% used, the route asks under 80 (last known))" {
					t.Fatalf("quota_wait = %v, want the spiked reading as last known", evs[0].Data)
				}
				// The re-read has landed since: the bead starts on the
				// next pass.
				must(t, d.Reconcile(ctx))
				if group, data := claimedBy(t, s, b.ID); group != "a" || data["passed"] != nil {
					t.Fatalf("claimed by %q with %v, want a on the re-read 20%%", group, data)
				}
				if got := runs(); got != tc.runs {
					t.Fatalf("the machine command ran %d times, want %d", got, tc.runs)
				}
				// The re-read answer says nothing, so it holds for the five
				// minutes: a bead more starts on it without another run.
				say(loadReport(95))
				*now = now.Add(40 * time.Second)
				later := newBead(t, s, "y")
				must(t, d.Reconcile(ctx))
				if group, _ := claimedBy(t, s, later.ID); group != "a" {
					t.Fatalf("claimed by %q, want a: the re-read 20%% still holds", group)
				}
				if got := runs(); got != 1 {
					t.Fatalf("the machine command ran %d times, want 1", got)
				}
			})
		}
	})
	t.Run("a stale answer holds within ten minutes", func(t *testing.T) {
		// With no fresh answer, what the source last said within the
		// last ten minutes still gates the route, as last known; past
		// that nothing gates it, and the bead is held for the answer
		// instead of being opened on the word of none.
		for name, tc := range map[string]struct {
			ago  time.Duration
			want string // "" waits on the last known, else the group the answer that lands gives the bead to
		}{
			"two minutes old holds":                   {2 * time.Minute, ""},
			"twenty minutes old holds for the answer": {20 * time.Minute, "a"},
		} {
			t.Run(name, func(t *testing.T) {
				s, _, d, _, r, now := quotaYard(t, "a@machine.load<80", "wait")
				say, _ := machineStandIn(t, s)
				say(loadReport(20))
				primeGroupLimits(t, s, d, "a") // a condition on a source alone reads a's provider by <100 too
				load := 200.0
				asked := now.Add(-tc.ago)
				dispatch.RememberSourceAnswer(d, "machine", asked, &limits.Report{
					Source: "machine", Provider: "machine", AskedAt: asked,
					HoldsFor: 30 * time.Second,
					Windows:  []limits.Window{{Label: "load", UsedPercent: &load}},
				})
				b := newBead(t, s, "x")
				must(t, d.Reconcile(ctx))
				dispatch.WaitLimitsIdle(d)
				group, _ := claimedBy(t, s, b.ID)
				if tc.want != "" {
					if group != "" || len(eventKinds(t, s, b.ID, "limits_wait")) != 1 {
						t.Fatalf("claimed by %q, want it held with one limits_wait: the 200%% reading is too old to gate", group)
					}
					// The refresh the hold wanted has landed: 20% opens the gate.
					must(t, d.Reconcile(ctx))
					answered, claim := claimedBy(t, s, b.ID)
					if answered != tc.want || claim["route"] != r.ID || claim["passed"] != nil || claim["limits_unknown"] != nil {
						t.Fatalf("claimed by %q with %v, want a on the answer, 20%%", answered, claim)
					}
					return
				}
				if group != tc.want {
					t.Fatalf("claimed by %q, want %q", group, tc.want)
				}
				evs := eventKinds(t, s, b.ID, "quota_wait")
				if len(evs) != 1 {
					t.Fatalf("quota_wait events = %v, want one", evs)
				}
				if reason, _ := evs[0].Data["reason"].(string); evs[0].Data["route"] != r.ID ||
					reason != "a passed over (machine's load window is 200% used, the route asks under 80 (last known))" {
					t.Fatalf("quota_wait = %v", evs[0].Data)
				}
				if _, has := evs[0].Data["resets_at"]; has {
					t.Fatalf("quota_wait = %v: the machine's windows never reset", evs[0].Data)
				}
			})
		}
	})
	// A source follows the provider's arms: a failed machine answer fails
	// its comparison (the bead waits in quota_wait), an answered one with
	// no windows holds as known-unlimited.
	t.Run("a failed machine answer fails, a windowless one holds", func(t *testing.T) {
		s, _, d, _, r, _ := quotaYard(t, "a@machine.load<80", "wait")
		say, _ := machineStandIn(t, s)
		say("not a report")
		dispatch.PrimeSourceLimits(d, ctx, "machine")
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody: the machine source gave no report", group)
		}
		evs := eventKinds(t, s, b.ID, "quota_wait")
		if len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one", evs)
		}
		if reason, _ := evs[0].Data["reason"].(string); evs[0].Data["route"] != r.ID ||
			!strings.Contains(reason, "a passed over") {
			t.Fatalf("quota_wait = %v, want a passed over for its machine source", evs[0].Data)
		}

		s, _, d, _, _, _ = quotaYard(t, "a@machine.load<80", "wait")
		say, _ = machineStandIn(t, s)
		say(`{"provider":"machine","windows":[]}`)
		dispatch.PrimeSourceLimits(d, ctx, "machine")
		b = newBead(t, s, "y")
		must(t, d.Reconcile(ctx))
		dispatch.WaitLimitsIdle(d)
		must(t, d.Reconcile(ctx))
		if group, data := claimedBy(t, s, b.ID); group != "a" || data["limits_unknown"] != nil || data["passed"] != nil {
			t.Fatalf("claimed by %q with %v, want a: the machine reports no window", group, data)
		}
	})
}

// aged is a store whose events up to *upTo read as an hour older than they
// are, for an earlier stay's wait: the log stamps what a test writes with the
// real clock.
type aged struct {
	store.API
	upTo *uint64
}

func (a aged) Events(ctx context.Context, bead string, limit int) ([]store.Event, error) {
	evs, err := a.API.Events(ctx, bead, limit)
	for i := range evs {
		if evs[i].Seq <= *a.upTo {
			evs[i].At = evs[i].At.Add(-time.Hour)
		}
	}
	return evs, err
}

// A wait for the machine alone is told again once it has lasted 15 minutes,
// and no more; a provider's limit that comes to hold the bead is told all the
// same, since a subscriber may leave the machine's waits out.
func TestMachineQuotaWait(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, _, r, now := quotaYard(t, "a@machine.load<80,Weekly<80", "wait")
	var upTo uint64
	d.Store = aged{s, &upTo}
	say, _ := machineStandIn(t, s)
	b := newBead(t, s, "x")
	pass := func(after time.Duration, load, week float64) []string {
		t.Helper()
		*now = now.Add(after)
		say(loadReport(load))
		dispatch.PrimeSourceLimits(d, ctx, "machine")
		rememberGroupLimits(t, s, d, "a", *now, &limits.Report{Provider: "Kimi",
			Windows: []limits.Window{{Label: "Weekly", UsedPercent: &week}}})
		must(t, d.Reconcile(ctx))
		var causes []string
		for _, e := range eventKinds(t, s, b.ID, "quota_wait") {
			if e.Data["route"] != r.ID {
				t.Fatalf("quota_wait of route %v, want %s", e.Data["route"], r.ID)
			}
			causes = append(causes, e.Data["cause"].(string))
		}
		return causes
	}
	want := func(got []string, causes ...string) {
		t.Helper()
		if !slices.Equal(got, causes) {
			t.Fatalf("quota_wait causes = %v, want %v", got, causes)
		}
	}
	// The clock runs by the events' real stamps.
	*now = time.Now().Add(time.Second)

	want(pass(0, 93, 10), "machine")
	want(pass(14*time.Minute, 93, 10), "machine")
	d = restarted(t, d, now)
	want(pass(time.Minute, 93, 10), "machine", "machine_held")
	d = restarted(t, d, now)
	want(pass(time.Hour, 93, 10), "machine", "machine_held")
	want(pass(time.Minute, 93, 90), "machine", "machine_held", "quota")
	want(pass(time.Hour, 93, 10), "machine", "machine_held", "quota")

	// A claim ends the stay: the wait after it is a new one, whose 15
	// minutes are not counted from the wait before the claim.
	// The load's answer is asked again once it is five minutes old.
	want(pass(time.Hour, 12, 10), "machine", "machine_held", "quota")
	if group, _ := claimedBy(t, s, b.ID); group != "a" {
		t.Fatalf("claimed by %q once the load was under, want a", group)
	}
	// The pass after the claim's forgets the bead's waits.
	want(pass(time.Minute, 12, 10), "machine", "machine_held", "quota")
	_, err := s.Release(ctx, b.ID, "try again", store.Expect{}, "me")
	must(t, err)
	evs, err := s.Events(ctx, b.ID, 1)
	must(t, err)
	upTo = evs[0].Seq
	d = restarted(t, d, now) // nor its answers, which the clock moves back past
	*now = time.Now().Add(time.Second)
	want(pass(0, 93, 10), "machine", "machine_held", "quota", "machine")
	want(pass(time.Minute, 93, 10), "machine", "machine_held", "quota", "machine")
	want(pass(time.Minute, 93, 90), "machine", "machine_held", "quota", "machine", "quota")
}

// A condition may mix a source's window with the provider's: each
// comparison reads its own windows.
func TestRouteConditionMixesASourceAndAProvider(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, p, _, _ := quotaYard(t, "a@machine.load<80,Weekly<80", "b")
	say, _ := machineStandIn(t, s)
	p.say(weekly(70, 10))
	say(loadReport(93))
	dispatch.PrimeSourceLimits(d, ctx, "machine")
	primeGroupLimits(t, s, d, "a")
	primeGroupLimits(t, s, d, "b")
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, b.ID)
	if group != "b" {
		t.Fatalf("claimed by %q, want b: machine.load is past the threshold", group)
	}
	passed, _ := data["passed"].([]any)
	if len(passed) != 1 {
		t.Fatalf("passed = %v, want the one group", data["passed"])
	}
	if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
		one["reason"] != "machine's load window is 93% used, the route asks under 80" {
		t.Fatalf("passed = %v", one)
	}
}

// A group with no kind is gated the same way: an exec group carries a
// condition on a source, and its beads wait while the source answers over.
// It burns no provider, so the window of the default kind's provider, used
// up, holds nothing, as it holds a group that starts agents with the same
// condition.
func TestRouteGatesAGroupWithNoKindOnASource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	f := &fakeRunner{dead: map[string]bool{}}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"exec": f}, Backoff: time.Nanosecond}
	now := noon()
	dispatch.SetClock(d, func() time.Time { return now })
	must(t, s.PutGroup(ctx, store.Group{Name: "refinery", Runner: "exec", Limit: 5, Config: map[string]any{"cmd": "true"}}, "me"))
	say, _ := machineStandIn(t, s)
	g := store.ParseRouteGroup("refinery@machine.load<80")
	_, err := s.AddRoute(ctx, store.Route{Stage: "new", Group: g.Name, When: g.When, Else: []store.RouteGroup{{Name: "wait"}}}, "me")
	must(t, err)
	claude := filepath.Join(t.TempDir(), "claude")
	scripttest.Write(t, claude, "#!/bin/sh\necho '{\"provider\":\"Claude\",\"windows\":[{\"label\":\"5h\",\"used_percent\":100}]}'\n")
	_, err = s.PutSource(ctx, "anthropic.yaml", "name: anthropic\nlimits:\n  command: ["+claude+", \"{provider}\", --json]\n  kinds: { claude: anthropic }\n", "me")
	must(t, err)
	primeGroupLimits(t, s, d, "refinery")
	say(loadReport(93))
	dispatch.PrimeSourceLimits(d, ctx, "machine")
	b := newBead(t, s, "x")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, b.ID); group != "" {
		t.Fatalf("claimed by %q, want nobody: machine.load is past the threshold", group)
	}
	if evs := eventKinds(t, s, b.ID, "quota_wait"); len(evs) != 1 {
		t.Fatalf("quota_wait events = %v, want one", evs)
	}
	say(loadReport(12))
	now = now.Add(6 * time.Minute)
	dispatch.PrimeSourceLimits(d, ctx, "machine")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, b.ID); group != "refinery" || data["limits_unknown"] != nil || data["passed"] != nil {
		t.Fatalf("claimed by %q with %v once load opened, want refinery with nothing said of a provider", group, data)
	}
	if got := f.starts(); len(got) != 1 {
		t.Fatalf("starts = %v, want the one", got)
	}
}

// A herdr group stored without a kind is asked for as the kind its
// sessions start with: the yard's default_kind, not the runner's own
// default. (yardr-j6f0: the condition read the windows of another provider
// than the one the session burns.)
func TestConditionOnAGroupWithoutAKindReadsTheYardsDefaultKind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, p, _, now := quotaYard(t, "a@Weekly<80", "b")
	must(t, s.SetSetting(ctx, store.DefaultKindSetting, "kimi", "me"))
	must(t, s.PutGroup(ctx, store.Group{Name: "a", Runner: "herdr", Limit: 5}, "me"))
	p.say(weekly(10, 10))
	primeLimits(t, d, "kimi", "", nil)
	under := newBead(t, s, "under")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, under.ID)
	if group != "a" || data["kind"] != "kimi" || data["limits_unknown"] != nil || !reflect.DeepEqual(p.asks(), []string{"moonshot"}) {
		t.Fatalf("claimed by %q with %v after asking %v, want a as kind kimi after asking moonshot, kimi's provider", group, data, p.asks())
	}
	*now = now.Add(6 * time.Minute)
	p.say(weekly(91, 10))
	primeLimits(t, d, "kimi", "", nil)
	primeGroupLimits(t, s, d, "b")
	over := newBead(t, s, "over")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, over.ID); group != "b" || data["limits_unknown"] != nil {
		t.Fatalf("claimed by %q with %v, want b: kimi's Weekly window is past the threshold", group, data)
	}
}

// hangingStandIn is a stand-in provider whose run for the provider
// named hangOn waits until release is called: a limits command that
// hangs past any fuse a test would set. asks is its runs, as standIn's.
type hangingStandIn struct {
	t   *testing.T
	dir string
}

func newHangingStandIn(t *testing.T, s store.API, hangOn string) *hangingStandIn {
	t.Helper()
	p := &hangingStandIn{t: t, dir: t.TempDir()}
	script := filepath.Join(p.dir, "provider")
	scripttest.Write(t, script, "#!/bin/sh\ncd "+p.dir+"\necho \"$1\" >>asked\n"+
		"if [ \"$1\" = \""+hangOn+"\" ]; then while [ ! -f release ]; do sleep 0.05; done; fi\ncat answer\n")
	_, err := s.PutSource(context.Background(), "quokka.yaml", "name: quokka\nlimits:\n  command: ["+script+
		", \"{provider}\", --json]\n  kinds: { kimi: moonshot, codex: openai }\n", "me")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(p.dir, "answer"), []byte(`{"provider":"Kimi","windows":[]}`), 0o600))
	return p
}

func (p *hangingStandIn) release() {
	p.t.Helper()
	must(p.t, os.WriteFile(filepath.Join(p.dir, "release"), nil, 0o600))
}

func (p *hangingStandIn) asks() []string {
	p.t.Helper()
	b, err := os.ReadFile(filepath.Join(p.dir, "asked"))
	if os.IsNotExist(err) {
		return nil
	}
	must(p.t, err)
	return strings.Fields(string(b))
}

// waitAsked waits until the provider has been run for name: the effect
// a test waits on, never the wall time a run takes. The deadline is a fuse
// against a hang (dispatch.WaitFuse).
func waitAsked(t *testing.T, p *hangingStandIn, name string) {
	t.Helper()
	deadline := time.Now().Add(dispatch.WaitFuse)
	for time.Now().Before(deadline) {
		for _, a := range p.asks() {
			if a == name {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the provider was never run for %s (runs so far: %v)", name, p.asks())
}

// A limits command that hangs holds no pass: the pass completes while
// its run is still blocked, and ready beads of two groups that share the
// provider's key are held for it, one limits_wait each however many passes
// go by, not started on the word of none. The blocked run is the one run
// for all of them, and when it answers they all start by it.
func TestHangingLimitsCommandHoldsNoPass(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	f := &fakeRunner{dead: map[string]bool{}}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": f}, Backoff: time.Nanosecond}
	for _, name := range []string{"ga", "gb"} {
		must(t, s.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Limit: 5, Config: map[string]any{"kind": "kimi"}}, "me"))
	}
	_, err := s.AddRoute(ctx, store.Route{Stage: "new", Group: "ga"}, "me")
	must(t, err)
	_, err = s.AddRoute(ctx, store.Route{Stage: "review", Group: "gb"}, "me")
	must(t, err)
	p := newHangingStandIn(t, s, "moonshot")
	var beads []store.Bead
	for _, stage := range []string{"new", "new", "review", "review"} {
		b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Stage: stage}, "me")
		must(t, err)
		beads = append(beads, *b)
	}
	pass := func() {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- d.Reconcile(ctx) }()
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(10 * time.Second):
			t.Fatal("a pass waited on the hanging limits command")
		}
	}
	// Each pass returns while the run hangs, and starts nothing: no answer
	// is known, so every bead is held for it, and a further pass neither
	// says so again nor wants a second run of the key.
	for range 3 {
		pass()
	}
	if got := len(f.starts()); got != 0 {
		t.Fatalf("starts = %d while the run hangs, want none: the beads wait for its answer", got)
	}
	for _, b := range beads {
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("%s claimed by %q while its provider's first run hangs, want it held", b.ID, group)
		}
		if n := len(eventKinds(t, s, b.ID, "limits_wait")); n != 1 {
			t.Fatalf("limits_wait events of %s = %d, want 1 over three passes", b.ID, n)
		}
	}
	waitAsked(t, p, "moonshot")
	p.release()
	dispatch.WaitLimitsIdle(d)
	// One start per group in a pass (starts.go): the other bead of each
	// group follows with the next, by the same answer.
	pass()
	if got := len(f.starts()); got != 2 {
		t.Fatalf("starts = %d, want one per group from the first pass after the answer", got)
	}
	pass()
	for _, b := range beads {
		if _, data := claimedBy(t, s, b.ID); data["limits_unknown"] != nil {
			t.Fatalf("claimed %s with %v, want the answer's word, no limits_unknown", b.ID, data)
		}
	}
	if got := len(f.starts()); got != len(beads) {
		t.Fatalf("starts = %d, want all %d claimed by the answer", got, len(beads))
	}
	if asks := p.asks(); len(asks) != 1 {
		t.Fatalf("the provider was run for %v, want once, for many beads of two groups sharing its key", asks)
	}
}

// The first bead after a quiet stretch finds no answer for its route's key.
// It is not given to the group the route meant to spare, which is what
// happened when a route asked a group under its target and the Weekly window
// was past it: two beads went to that group, one a second before the answer
// landed. The beads are held with one limits_wait each while the command's
// answer is on its way, and the daemon's loop, woken by the answer, routes
// them by it: past the first group, with the window's number in the reason.
// The loop's interval is an hour, so only the answer's own wake can start a
// bead, and each key is asked once for both beads.
func TestColdKeyHoldsBeadsUntilTheAnswerWakesTheLoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, f, d, p, r, _ := quotaYard(t, "a@Weekly<target", "b")
	d.Home, d.Interval = t.TempDir(), time.Hour
	p.say(paced(94, 10, "90"))
	p.hold()
	stop := runDaemon(t, d)
	defer stop()
	beads := []store.Bead{newBead(t, s, "first"), newBead(t, s, "second")}
	for _, b := range beads {
		until(t, b.ID+" held for the answer", func() bool {
			got, err := s.GetBead(ctx, b.ID)
			must(t, err)
			if got.Group != nil {
				t.Fatalf("%s claimed by %q while the answer is on its way, want it held", b.ID, *got.Group)
			}
			return len(eventKinds(t, s, b.ID, "limits_wait")) == 1
		})
	}
	if got := f.starts(); len(got) != 0 {
		t.Fatalf("starts = %v while the answer is on its way, want none", got)
	}
	data := eventKinds(t, s, beads[0].ID, "limits_wait")[0].Data
	if reason, _ := data["reason"].(string); data["stage"] != "new" || data["route"] != r.ID || data["passed"] != nil ||
		reason != "the limits of a were not known: no fresh answer yet: the limits command is being asked in the background" {
		t.Fatalf("limits_wait = %v, want the stage, the route and why the limits of a are not known", data)
	}

	p.unhold()
	for _, b := range beads {
		until(t, b.ID+" routed by the answer", func() bool {
			got, err := s.GetBead(ctx, b.ID)
			must(t, err)
			return got.Group != nil
		})
		group, claim := claimedBy(t, s, b.ID)
		passed, _ := claim["passed"].([]any)
		if group != "b" || claim["route"] != r.ID || claim["limits_unknown"] != nil || len(passed) != 1 {
			t.Fatalf("%s claimed by %q with %v, want b past a by the answer", b.ID, group, claim)
		}
		if one, _ := passed[0].(map[string]any); one["group"] != "a" ||
			one["reason"] != "Kimi's Weekly window is 94% used, the route asks under target 90%" {
			t.Fatalf("%s passed = %v, want a past its target by the answer's 94%%", b.ID, one)
		}
		if n := len(eventKinds(t, s, b.ID, "limits_wait")); n != 1 {
			t.Fatalf("limits_wait events of %s = %d, want the one", b.ID, n)
		}
	}
	for _, kind := range []string{"moonshot", "openai"} {
		n := 0
		for _, ask := range p.asks() {
			if ask == kind {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("the provider was run %d times for %s, want once for both beads (asks %v)", n, kind, p.asks())
		}
	}
}

// cancelAfterSources is a store whose listing of the sources, which every
// read of the limits begins with, stops the daemon: the context ends between
// a pass's read of a cold key and its choice.
type cancelAfterSources struct {
	store.API
	cancel context.CancelFunc
}

func (c *cancelAfterSources) Sources(ctx context.Context) ([]store.Source, error) {
	out, err := c.API.Sources(ctx)
	c.cancel()
	return out, err
}

// A daemon that is stopping did not hear the provider out. It holds the bead
// it would have held for an answer and writes no limits_wait, since the
// answer is not coming to it. The next daemon's pass says so if the bead
// still waits.
func TestStoppingDaemonHoldsAColdBeadWithoutSayingSo(t *testing.T) {
	t.Parallel()
	s, f, d, _, _, _ := quotaYard(t, "a")
	b := newBead(t, s, "x")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Store = &cancelAfterSources{API: s, cancel: cancel}
	_ = d.Reconcile(ctx) // a stopping pass may end in its context's error
	if ctx.Err() == nil {
		t.Fatal("the pass never read the sources, so it never stopped")
	}
	if group, _ := claimedBy(t, s, b.ID); group != "" || len(f.starts()) != 0 {
		t.Fatalf("claimed by %q, starts %v, want the bead held", group, f.starts())
	}
	if evs := eventKinds(t, s, b.ID, "limits_wait"); len(evs) != 0 {
		t.Fatalf("limits_wait events = %v, want none from a stopping daemon", evs)
	}
}

// One key's hanging run does not queue another key's behind it: the
// other provider's refresh is run and lands while the first still
// hangs, and a pass reads it.
func TestOneKeysHangingLimitsRunDoesNotQueueAnotherKeys(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	f := &fakeRunner{dead: map[string]bool{}}
	d := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"herdr": f}, Backoff: time.Nanosecond}
	must(t, s.PutGroup(ctx, store.Group{Name: "ga", Runner: "herdr", Limit: 5, Config: map[string]any{"kind": "kimi"}}, "me"))
	must(t, s.PutGroup(ctx, store.Group{Name: "gb", Runner: "herdr", Limit: 5, Config: map[string]any{"kind": "codex"}}, "me"))
	_, err := s.AddRoute(ctx, store.Route{Stage: "new", Group: "ga"}, "me")
	must(t, err)
	_, err = s.AddRoute(ctx, store.Route{Stage: "review", Group: "gb"}, "me")
	must(t, err)
	p := newHangingStandIn(t, s, "moonshot")
	slow, err := s.CreateBead(ctx, store.NewBead{Title: "slow"}, "me")
	must(t, err)
	fast, err := s.CreateBead(ctx, store.NewBead{Title: "fast", Stage: "review"}, "me")
	must(t, err)
	done := make(chan error, 1)
	go func() { done <- d.Reconcile(ctx) }()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(dispatch.WaitFuse):
		t.Fatal("a pass waited on the hanging limits command")
	}
	// The codex key's run starts and lands behind no queue, while the
	// kimi key's run is still blocked on its release. The refresher marks a
	// key running before the goroutine that runs its command has started
	// it, so a run in flight has not asked yet: both commands are waited for
	// at the stand-in, the held one while it is held, and only then the
	// codex key's landing, which leaves one run in flight.
	waitAsked(t, p, "moonshot")
	waitAsked(t, p, "openai")
	until(t, "the codex key's run to land while the kimi key's hangs", func() bool { return dispatch.LimitsRunsInFlight(d) == 1 })
	if asks := p.asks(); len(asks) != 2 {
		t.Fatalf("the provider was run for %v, want both keys' runs started, neither queued behind the other", asks)
	}
	_ = slow
	_ = fast
	p.release()
	dispatch.WaitLimitsIdle(d)
}

// What the daemon's first pass warms gates from that pass: a source a route
// condition names (warmed through its own key, as a provider's is), and a
// provider whose warmed window is used up, which writes one quota_wait
// with its reset and starts nothing, where 99.9% still starts. The warm-up
// reaches a group no route names, and runs again when a source comes to
// answer for another kind.
func TestWarmedLimitsGateFromTheFirstPass(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("a source a condition names", func(t *testing.T) {
		s, _, d, _, _, _ := quotaYard(t, "a@machine.load<80", "wait")
		say, runs := machineStandIn(t, s)
		say(loadReport(93))
		dispatch.WarmLimitsForTest(d, ctx)
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "" {
			t.Fatalf("claimed by %q, want nobody: the warmed source says load is past the threshold", group)
		}
		if evs := eventKinds(t, s, b.ID, "quota_wait"); len(evs) != 1 {
			t.Fatalf("quota_wait events = %v, want one from the warmed answer", evs)
		}
		if got := runs(); got != 1 {
			t.Fatalf("the machine command ran %d times, want the warm-up's one", got)
		}
	})
	t.Run("a provider window used up", func(t *testing.T) {
		s, f, d, p, _, _ := quotaYard(t, "a")
		p.say(weekly(100, 10))
		dispatch.WarmLimitsForTest(d, ctx)
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		if group, _ := claimedBy(t, s, b.ID); group != "" || len(f.starts()) != 0 {
			t.Fatalf("claimed by %q, starts %v; want nobody: the warmed window is used up", group, f.starts())
		}
		evs := eventKinds(t, s, b.ID, "quota_wait")
		if len(evs) != 1 || evs[0].Data["resets_at"] != noon().Add(72*time.Hour).UTC().Format(time.RFC3339) {
			t.Fatalf("quota_wait = %v, want one with the Weekly window's reset", evs)
		}
	})
	t.Run("a provider window just under used up", func(t *testing.T) {
		s, _, d, p, _, _ := quotaYard(t, "a")
		p.say(weekly(99.9, 10))
		dispatch.WarmLimitsForTest(d, ctx)
		b := newBead(t, s, "x")
		must(t, d.Reconcile(ctx))
		if group, data := claimedBy(t, s, b.ID); group != "a" || data["limits_unknown"] != nil {
			t.Fatalf("claimed by %q with %v, want a: 99.9%% is not used up", group, data)
		}
	})
	t.Run("a group no route names and a source that comes to answer for its kind", func(t *testing.T) {
		s := storetest.New(t)
		down := &sourcesDown{API: s}
		now := noon()
		d := &dispatch.Dispatcher{Store: down}
		dispatch.SetClock(d, func() time.Time { return now })
		t.Cleanup(func() { dispatch.WaitLimitsIdle(d) })
		// Both paused (no limit) and in no route, as groups kept for later are.
		for name, kind := range map[string]string{"a": "kimi", "b": "codex"} {
			must(t, s.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Config: map[string]any{"kind": kind}}, "me"))
		}
		p := newStandIn(t, s)
		replace := func(kinds string) {
			_, err := s.PutSource(ctx, "quokka.yaml", "name: quokka\nlimits:\n  command: ["+filepath.Join(p.dir, "provider")+
				", \"{provider}\", --json]\n  kinds: "+kinds+"\n", "me")
			must(t, err)
		}
		pass := func() {
			t.Helper()
			must(t, d.Reconcile(ctx))
			dispatch.WaitLimitsIdle(d)
		}
		replace("{ kimi: moonshot }")
		pass()
		if asks := p.asks(); !slices.Equal(asks, []string{"moonshot"}) {
			t.Fatalf("the first pass asked %v, want a's provider, no route naming it", asks)
		}

		replace("{ kimi: moonshot, codex: openai }")
		now = now.Add(time.Hour)
		p.hold()
		must(t, d.Reconcile(ctx))
		want := []string{"quokka\x00moonshot\x00ambient", "quokka\x00openai\x00ambient"}
		if wanted := dispatch.LimitsWanted(d); !slices.Equal(wanted, want) {
			t.Fatalf("after the source came to answer for codex: wanted %q, want %q", wanted, want)
		}
		p.unhold()
		dispatch.WaitLimitsIdle(d)
		asked := len(p.asks())

		// No change brings no warm-up, though every answer is stale again;
		// nor do sources that cannot be read, which are no change.
		for _, unreadable := range []bool{false, true, false} {
			down.down.Store(unreadable)
			now = now.Add(time.Hour)
			pass()
			if asks, wanted := p.asks(), dispatch.LimitsWanted(d); len(asks) != asked || len(wanted) != 0 {
				t.Fatalf("a pass with nothing changed (sources unreadable: %v) asked %v and wants %q", unreadable, asks, wanted)
			}
		}
	})
}

// sourcesDown is a store whose sources cannot be read while down.
type sourcesDown struct {
	store.API
	down atomic.Bool
}

func (s *sourcesDown) Sources(ctx context.Context) ([]store.Source, error) {
	if s.down.Load() {
		return nil, errors.New("sources unavailable")
	}
	return s.API.Sources(ctx)
}

// sourcesCounter counts the store's Sources listings: each resolution of
// the yard's limits answerers is one listing plus a declaration parse per
// source, so the count is the declaration reads in units of whole yards.
type sourcesCounter struct {
	store.API
	n atomic.Int64
}

func (c *sourcesCounter) Sources(ctx context.Context) ([]store.Source, error) {
	c.n.Add(1)
	return c.API.Sources(ctx)
}

// One pass over N waiting beads reads the yard's sources once: route
// choosing resolves the limits answerers a single time per pass, however
// many conditions it judges, not once per condition per bead. Each group
// below fails both its conditions, so every bead is judged on both groups'
// providers and on the machine source, and waits: nothing is claimed. The
// count is taken on the second pass, after the hourly checks' own listing.
// The yard mirrors the one this was found on: sixteen sources more beside
// the limits one and the machine one, and both groups with an env_file to
// read on every pass.
func TestOnePassReadsTheSourcesDeclarationsOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, d, p, _, _ := quotaYard(t, "a@Weekly<80,machine.load<80", "b@Weekly<80,machine.load<80")
	say, _ := machineStandIn(t, s)
	for i := range 16 {
		name := fmt.Sprintf("dummy-%d", i)
		_, err := s.PutSource(ctx, name+".yaml", "name: "+name+"\nlimits:\n  command: [/bin/true]\n", "me")
		must(t, err)
	}
	groups, err := s.Groups(ctx)
	must(t, err)
	for _, g := range groups {
		if g.Name == "a" || g.Name == "b" {
			g.Config["env_file"] = loginEnv(t, g.Name+"-login")
			must(t, s.PutGroup(ctx, g, "me"))
		}
	}
	p.say(weekly(90, 10))
	say(loadReport(93))
	primeGroupLimits(t, s, d, "a")
	primeGroupLimits(t, s, d, "b")
	dispatch.PrimeSourceLimits(d, ctx, "machine")
	const n = 25
	for i := range n {
		newBead(t, s, fmt.Sprint("w", i))
	}
	counted := &sourcesCounter{API: s}
	d.Store = counted
	must(t, d.Reconcile(ctx)) // the hourly checks list the sources once beside route choosing
	counted.n.Store(0)
	start := time.Now()
	must(t, d.Reconcile(ctx)) // the beads still wait, and are still judged
	t.Logf("one pass over %d waiting beads: %d Sources listings in %s", n, counted.n.Load(), time.Since(start))
	if got := counted.n.Load(); got != 1 {
		t.Fatalf("Sources listings in one pass = %d, want 1: the pass resolves the limits answerers once", got)
	}
}
