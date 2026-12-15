package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/version"
)

// NudgePaneChecker verifies that a session handle still points at its live pane.
type NudgePaneChecker interface {
	CheckNudgePane(ctx context.Context, handle map[string]any) error
}

const defaultPreNudgeGateTimeout = 5 * time.Second

// gateMode is how pre_nudge_gate reads.
type gateMode int

const (
	gateInput   gateMode = iota // unset: the input check
	gateOff                     // "off": no input check
	gateCommand                 // an absolute path: that command
	gateUnread                  // the setting could not be read
)

// preNudgeGate reads pre_nudge_gate. An unreadable setting is gateUnread, not
// unset: the gate fails open, the send stays fenced.
func (d *Dispatcher) preNudgeGate(ctx context.Context) (gateMode, string) {
	v := strings.TrimSpace(d.PreNudgeGate)
	if v == "" && d.Store != nil {
		settings, err := d.Store.Settings(ctx)
		if err != nil {
			d.Log.Warn("pre-nudge gate setting read failed; failing open to allow", "err", err)
			return gateUnread, ""
		}
		v = strings.TrimSpace(settings[store.PreNudgeGateSetting])
	}
	switch v {
	case "":
		return gateInput, ""
	case config.PreNudgeGateOff:
		return gateOff, ""
	}
	return gateCommand, v
}

// InputChecker is implemented by runners that can tell whether an agent's
// input holds text (herdr); an error says the pane could not be read.
type InputChecker interface {
	InputOccupied(ctx context.Context, handle map[string]any) (bool, error)
}

// inputBlocked reports whether the default input check (pre_nudge_gate
// unset) holds an automatic send: see inputOccupied.
func (d *Dispatcher) inputBlocked(ctx context.Context, r Runner, handle map[string]any) bool {
	mode, _ := d.preNudgeGate(ctx)
	return mode == gateInput && inputOccupied(ctx, r, handle)
}

// typingHeld reports whether yardr types nothing into the session of handle on
// this pass: a stalled send holds it (store.NudgeStalled), or the default
// input check holds an automatic send (inputBlocked).
func (d *Dispatcher) typingHeld(ctx context.Context, r Runner, handle map[string]any) bool {
	return handle[store.NudgeStalled] != nil || d.inputBlocked(ctx, r, handle)
}

// inputOccupied reports whether the input holds text or cannot be read.
// A runner that cannot look has nothing to hold it.
func inputOccupied(ctx context.Context, r Runner, handle map[string]any) bool {
	ic, ok := r.(InputChecker)
	if !ok {
		return false
	}
	done := askTimer(ctx, askPane)
	occupied, err := ic.InputOccupied(ctx, handle)
	done()
	return occupied || err != nil
}

type crewNudgeKind int

const (
	crewNudgeInbox crewNudgeKind = iota
	crewNudgeRotation
	crewNudgeContext
	crewNudgeFallback
	crewNudgeReset
)

type observedInbox struct {
	total   int
	lastSeq uint64
}

// crewGatedNudge checks login/dialog safety, applies pre_nudge_gate, and
// revalidates inside WithSendFence before typing text. stopPass: held or
// fenced. A session held after a stalled send is typed nothing (see
// holdCrewStalled).
func (d *Dispatcher) crewGatedNudge(ctx context.Context, runner Runner, s *memberSession, kind crewNudgeKind, page *store.InboxPage, text string) (typed, stopPass bool, err error) {
	n, ok := runner.(Nudger)
	if !ok {
		return true, false, nil
	}
	if s.st.Handle[store.NudgeStalled] != nil {
		return false, true, nil
	}
	if held, err := d.crewNudgeInput(ctx, runner, s); held || err != nil {
		return false, false, err
	}
	mode, cmdPath := d.preNudgeGate(ctx)
	held, fenced, obs := d.checkPreNudgeGate(ctx, runner, s, page, mode, cmdPath)
	if held {
		return false, true, nil
	}
	sendCtx := ctx
	if fenced {
		check := func(fctx context.Context) error {
			if mode == gateInput {
				if inputOccupied(fctx, runner, s.st.Handle) {
					return fmt.Errorf("the crew session's input holds text before nudge")
				}
				return nil
			}
			return d.revalidateCrewNudge(fctx, runner, s, kind, obs)
		}
		if err := check(ctx); err != nil {
			return false, true, nil
		}
		if mode == gateInput {
			sendCtx = WithSendFenceByName(ctx, check)
		} else {
			sendCtx = WithSendFence(ctx, check)
		}
	}
	typed, err = d.typeCrewNudge(sendCtx, runner, s, n, text)
	if errors.Is(err, ErrSendFenced) {
		return false, true, nil
	}
	return typed, false, err
}

// checkPreNudgeGate decides on a nudge by mode: input check, none (off), the
// command at cmdPath, or an unreadable setting, which allows. fenced: the
// send is rechecked inside WithSendFence (every mode but off).
func (d *Dispatcher) checkPreNudgeGate(ctx context.Context, runner Runner, s *memberSession, page *store.InboxPage, mode gateMode, cmdPath string) (held, fenced bool, obs *observedInbox) {
	key := s.key()
	switch mode {
	case gateOff:
		delete(d.gateHeld, key)
		return false, false, nil
	case gateInput:
		delete(d.gateHeld, key)
		return inputOccupied(ctx, runner, s.st.Handle), true, nil
	}
	unread, lastSeq := 0, uint64(0)
	if page != nil {
		unread, lastSeq = page.Total, page.Last
	} else if d.Store != nil {
		if cur, err := d.Store.InboxFor(ctx, s.member.Name, s.user, 1); err == nil && cur != nil {
			unread, lastSeq = cur.Total, cur.Last
		}
	}
	obs = &observedInbox{total: unread, lastSeq: lastSeq}
	if mode == gateUnread {
		return false, true, obs
	}
	req := config.PreNudgeRequest{
		Crew: s.member.Name, User: s.user, Pane: crewHandleString(s.st.Handle, "pane"),
		Kind:   cmp.Or(crewHandleString(s.st.Handle, store.HandleKind), harnessKind(s.member.Config)),
		Unread: unread, LastSeq: lastSeq, YardHome: d.Home,
	}
	timeout := cmp.Or(d.PreNudgeGateTimeout, defaultPreNudgeGateTimeout)
	if timeout < 0 {
		timeout = defaultPreNudgeGateTimeout
	}
	version.CloseOnExecAboveStdio()
	resp, err := config.RunPreNudgeGate(ctx, cmdPath, req, timeout)
	if err != nil {
		d.Log.Warn("pre-nudge gate failed; failing open to allow", "crew", s.member.Name, "session", s.label(), "err", err)
		delete(d.gateHeld, key)
		return false, true, obs
	}
	if resp.Action == "hold" {
		reason := cmp.Or(strings.TrimSpace(resp.Reason), "pre-nudge gate held")
		if !d.gateHeld[key] {
			if d.gateHeld == nil {
				d.gateHeld = map[string]bool{}
			}
			d.gateHeld[key] = true
			data := s.who(map[string]any{"reason": reason, "gate": store.PreNudgeGateSetting})
			if req.Pane != "" {
				data["pane"] = req.Pane
			}
			d.Log.Warn("pre-nudge gate holds back a nudge", "crew", s.member.Name, "session", s.label(), "reason", reason)
			_ = d.Store.LogDispatch(ctx, s.member.Journal, "nudge_held", actor, data)
		}
		return true, true, obs
	}
	if resp.Action != "allow" {
		d.Log.Warn("pre-nudge gate returned unknown action; failing open to allow", "crew", s.member.Name, "session", s.label(), "action", resp.Action)
	}
	delete(d.gateHeld, key)
	return false, true, obs
}

func sameTimePtr(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}

func (d *Dispatcher) revalidateCrewNudge(ctx context.Context, runner Runner, s *memberSession, kind crewNudgeKind, obs *observedInbox) error {
	current, err := d.Store.GetCrew(ctx, s.member.Name)
	if err != nil {
		return err
	}
	st := current.Session(s.user)
	if !current.Enabled || current.Runner != s.member.Runner || !st.Live() || !sameTimePtr(st.StartedAt, s.st.StartedAt) ||
		crewHandleString(st.Handle, "pane") != crewHandleString(s.st.Handle, "pane") ||
		crewHandleString(st.Handle, "agent") != crewHandleString(s.st.Handle, "agent") ||
		crewHandleString(st.Handle, store.HandleHerdrSession) != crewHandleString(s.st.Handle, store.HandleHerdrSession) ||
		st.RestartRequested != "" || st.Handle[store.PendingPrompt] != nil || st.Handle[harnessPrompted] != nil {
		return fmt.Errorf("the crew session changed before nudge")
	}
	if mark := crewHandleString(st.Handle, HarnessLoginKey); mark != "" {
		if _, ok := runner.(LoginReader); !ok || mark != crewHandleString(s.st.Handle, HarnessLoginKey) {
			return fmt.Errorf("the crew session is at a login screen")
		}
	}
	if pc, ok := runner.(NudgePaneChecker); ok {
		if err := pc.CheckNudgePane(ctx, s.st.Handle); err != nil {
			return err
		}
	}
	if (kind == crewNudgeReset && st.Handle[harnessResetAt] == nil) ||
		((kind == crewNudgeRotation || kind == crewNudgeFallback) && (st.Handle[HarnessErrorKey] != nil || st.RotationAskedAt != nil)) ||
		(kind == crewNudgeContext && (st.Handle[HarnessErrorKey] != nil || st.ContextAskedAt != nil || st.RotationAskedAt != nil)) ||
		(kind == crewNudgeInbox && st.Handle[HarnessErrorKey] != nil) {
		return fmt.Errorf("the crew nudge is no longer eligible")
	}
	if obs != nil {
		freshPage, err := d.Store.InboxFor(ctx, s.member.Name, s.user, 5)
		if err != nil {
			return err
		}
		if freshPage.Total != obs.total || freshPage.Last != obs.lastSeq ||
			((kind == crewNudgeInbox || kind == crewNudgeReset) && freshPage.Total == 0) {
			return fmt.Errorf("the crew inbox changed before nudge")
		}
		if kind == crewNudgeInbox {
			fresh := *s
			fresh.st = st
			if !d.crewNudgeDue(&fresh, freshPage) {
				return fmt.Errorf("the crew inbox nudge is no longer due")
			}
		}
	}
	if status, err := d.crewStatus(ctx, runner, s); err != nil || (status != "idle" && status != "done") {
		return fmt.Errorf("the crew session is not idle before nudge")
	}
	if c, pane := PaneCacheFrom(ctx), crewHandleString(s.st.Handle, "pane"); c != nil && pane != "" {
		c.Drop(pane)
	}
	return safetyScreenBlocked(ctx, runner, s.st.Handle)
}

func safetyScreenBlocked(ctx context.Context, runner Runner, handle map[string]any) error {
	timed := func(fn func() (string, error)) (string, error) {
		done := askTimer(ctx, askPane)
		defer done()
		return fn()
	}
	if lr, ok := runner.(LoginReader); ok {
		if line, err := timed(func() (string, error) { return lr.InputLogin(ctx, handle) }); err != nil || line != "" {
			return fmt.Errorf("login screen blocks crew nudge")
		}
	}
	if dp, ok := runner.(DialogPeeker); ok {
		if dlg, err := timed(func() (string, error) { d, _, e := dp.PeekDialog(ctx, handle); return d, e }); err != nil || dlg != "" {
			return fmt.Errorf("dialog blocks crew nudge")
		}
	} else if dr, ok := runner.(DialogReader); ok {
		if dlg, err := timed(func() (string, error) { d, _, e := dr.InputDialog(ctx, handle); return d, e }); err != nil || dlg != "" {
			return fmt.Errorf("dialog blocks crew nudge")
		}
	}
	if sp, ok := runner.(StartupDialogPeeker); ok {
		if dlg, err := timed(func() (string, error) { d, _, e := sp.PeekStartupDialog(ctx, handle); return d, e }); err != nil || dlg != "" {
			return fmt.Errorf("startup dialog blocks crew nudge")
		}
	}
	return nil
}

func crewHandleString(handle map[string]any, key string) string {
	text, _ := handle[key].(string)
	return text
}
