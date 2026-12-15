package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

func writeGateScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gate.sh")
	must(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
	return p
}

// TestPreNudgeGateContractAndFailOpen verifies direct idle nudging when unset,
// stdin JSON + allow/hold lifecycle when set, single nudge_held per hold
// window, and fail-open on error, timeout (pgid kill), bad JSON, or unknown action.
func TestPreNudgeGateContractAndFailOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("unset nudges directly", func(t *testing.T) {
		t.Parallel()
		s, f, d := crewSetup(t, store.CrewMember{})
		must(t, d.Reconcile(ctx))
		must(t, s.Mail(ctx, "yardmaster", "hello", "chris"))
		must(t, d.Reconcile(ctx))
		if len(f.nudges) != 1 || !strings.Contains(f.nudges[0], "hello") {
			t.Fatalf("nudges = %q, want direct nudge", f.nudges)
		}
	})

	t.Run("hold then allow and stdin json", func(t *testing.T) {
		t.Parallel()
		s, f, d := crewSetup(t, store.CrewMember{Config: map[string]any{"kind": "claude"}})
		d.Home = t.TempDir()
		must(t, d.Reconcile(ctx))
		r, err := s.GetCrew(ctx, "yardmaster")
		must(t, err)
		r.Handle["pane"], r.Handle[store.HandleKind] = "p-9", "claude"
		must(t, s.SetCrewHandle(ctx, "yardmaster", r.Handle))

		dir := t.TempDir()
		reqPath, respPath := filepath.Join(dir, "req.json"), filepath.Join(dir, "resp.json")
		must(t, os.WriteFile(respPath, []byte(`{"action":"hold","reason":"draft active"}`), 0o600))
		must(t, s.SetSetting(ctx, store.PreNudgeGateSetting, writeGateScript(t, "cat > "+reqPath+"\ncat "+respPath), "me"))
		must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))

		must(t, d.Reconcile(ctx))
		must(t, d.Reconcile(ctx))
		if len(f.nudges) != 0 {
			t.Fatalf("nudged while held: %q", f.nudges)
		}
		n, ev := kindCount(t, s, r.Journal, "nudge_held")
		if n != 1 || ev.Data["reason"] != "draft active" || ev.Data["gate"] != store.PreNudgeGateSetting || ev.Data["pane"] != "p-9" {
			t.Fatalf("nudge_held = %d (%+v)", n, ev.Data)
		}
		raw, err := os.ReadFile(reqPath)
		must(t, err)
		var got config.PreNudgeRequest
		must(t, json.Unmarshal(raw, &got))
		if got.Crew != "yardmaster" || got.User != "" || got.Pane != "p-9" || got.Kind != "claude" || got.Unread != 1 || got.LastSeq == 0 || got.YardHome != d.Home {
			t.Fatalf("stdin JSON = %+v", got)
		}
		must(t, os.WriteFile(respPath, []byte(`{"action":"allow"}`), 0o600))
		must(t, d.Reconcile(ctx))
		if len(f.nudges) != 1 || !strings.Contains(f.nudges[0], "deploy freeze") {
			t.Fatalf("after allow, nudges = %q", f.nudges)
		}
	})

	for name, body := range map[string]string{
		"command error":  "exit 1",
		"timeout":        "sleep 5",
		"invalid json":   "printf 'not-json'",
		"unknown action": `printf '{"action":"maybe"}'`,
	} {
		t.Run("fail open on "+name, func(t *testing.T) {
			t.Parallel()
			s, f, d := crewSetup(t, store.CrewMember{})
			d.PreNudgeGateTimeout = 100 * time.Millisecond
			d.PreNudgeGate = writeGateScript(t, body)
			must(t, d.Reconcile(ctx))
			must(t, s.Mail(ctx, "yardmaster", "ping", "chris"))
			must(t, d.Reconcile(ctx))
			if len(f.nudges) != 1 {
				t.Fatalf("%s: nudges = %q, want fail-open nudge", name, f.nudges)
			}
		})
	}
}

type fencedCrewRunner struct {
	*crewRunner
	onNudge func(context.Context) error
}

func (r *fencedCrewRunner) Nudge(ctx context.Context, h map[string]any, text string) error {
	if r.onNudge != nil {
		if err := r.onNudge(ctx); err != nil {
			return err
		}
	}
	if err := dispatch.CheckSendFence(ctx); err != nil {
		return err
	}
	return r.crewRunner.Nudge(ctx, h, text)
}

// TestPreNudgeGateSendFenceRevalidation ensures inbox or session mutations
// right before typing fail closed inside WithSendFence.
func TestPreNudgeGateSendFenceRevalidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, mutate := range map[string]func(*testing.T, store.API, *crewRunner){
		"inbox grew":    func(t *testing.T, s store.API, _ *crewRunner) { must(t, s.Mail(ctx, "yardmaster", "late", "chris")) },
		"agent working": func(t *testing.T, s store.API, f *crewRunner) { f.set(agentOf(t, s), "working") },
		"login appeared": func(_ *testing.T, _ store.API, f *crewRunner) {
			f.mu.Lock()
			f.login = "Select login method:"
			f.mu.Unlock()
		},
		"pane changed": func(t *testing.T, s store.API, _ *crewRunner) {
			r, err := s.GetCrew(ctx, "yardmaster")
			must(t, err)
			r.Handle["pane"] = "p-other"
			must(t, s.SetCrewHandle(ctx, "yardmaster", r.Handle))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, f, d := crewSetup(t, store.CrewMember{})
			var fencedErr error
			fr := &fencedCrewRunner{crewRunner: f}
			d.Runners["fake"] = fr
			d.PreNudgeGate = writeGateScript(t, `printf '{"action":"allow"}'`)
			must(t, d.Reconcile(ctx))
			must(t, s.Mail(ctx, "yardmaster", "first", "chris"))
			fr.onNudge = func(ctx context.Context) error {
				mutate(t, s, f)
				fencedErr = dispatch.CheckSendFence(ctx)
				return fencedErr
			}
			must(t, d.Reconcile(ctx))
			if !errors.Is(fencedErr, dispatch.ErrSendFenced) || len(f.nudges) != 0 {
				t.Fatalf("%s: fencedErr=%v nudges=%q", name, fencedErr, f.nudges)
			}
		})
	}
}

func gateMail(t *testing.T, s store.API) {
	t.Helper()
	must(t, s.Mail(context.Background(), "yardmaster", "deploy freeze", "chris"))
}

// failingSettings is a store whose settings cannot be read.
type failingSettings struct{ store.API }

func (failingSettings) Settings(context.Context) (map[string]string, error) {
	return nil, errors.New("settings unavailable")
}

// A setting that cannot be read is not an unset one: the gate decision fails
// open, and the send is still revalidated live inside the fence.
func TestPreNudgeGateSettingsErrorStillFencesTheSend(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, mutate := range map[string]func(*testing.T, store.API){
		"nothing changed": func(*testing.T, store.API) {},
		"inbox grew":      func(t *testing.T, s store.API) { must(t, s.Mail(ctx, "yardmaster", "late", "chris")) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, f, d := crewSetup(t, store.CrewMember{})
			fr := &fencedCrewRunner{crewRunner: f}
			d.Runners["fake"] = fr
			must(t, d.Reconcile(ctx))
			gateMail(t, s)
			d.Store = failingSettings{s}
			var fenced bool
			fr.onNudge = func(ctx context.Context) error {
				fenced = dispatch.HasSendFence(ctx)
				mutate(t, s)
				return nil
			}
			must(t, d.Reconcile(ctx))
			want := 1
			if name != "nothing changed" {
				want = 0
			}
			if !fenced || len(f.nudges) != want {
				t.Fatalf("fenced %v, nudges %q; want a fenced send, %d nudges", fenced, f.nudges, want)
			}
		})
	}
}
