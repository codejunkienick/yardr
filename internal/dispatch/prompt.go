package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// Handle keys next to store.PendingPrompt, for a prompt the dispatcher delivers:
// they are on the handle and not in the dispatcher's memory, so a daemon
// that replaced itself neither sends a prompt the last one sent a moment
// ago nor starts the count of deliveries again.
const (
	promptSends  = "prompt_sends"   // how often the dispatcher sent it
	promptSentAt = "prompt_sent_at" // when it last did (RFC 3339)
	promptLost   = "prompt_lost"    // true once it is given up

	promptNoScreen = "prompt_no_screen" // true once session_harness_starting is logged (see ScreenWatcher)

	promptSubmits  = "prompt_submits"   // how often the dispatcher submitted it (see PromptSubmitter)
	promptSubmitAt = "prompt_submit_at" // when it last did (RFC 3339)
)

// PromptTries is how often the dispatcher delivers a pending prompt that
// does not arrive before it gives up on the prompt.
const PromptTries = 3

const (
	defaultPromptSettle = 3 * time.Second
	defaultPromptWait   = 10 * time.Second
)

// PromptWatcher is implemented by runners that can see whether a prompt
// reached a session's agent (a herdr pane shows it). A pending prompt the
// runner had sent may have been taken after it stopped looking; one that
// shows is not delivered a second time, and one the dispatcher sent is
// pending until it shows. An error says the runner could not look (a pane
// that cannot be read), which tells nothing either way.
type PromptWatcher interface {
	PromptShown(ctx context.Context, handle map[string]any, prompt string) (bool, error)
}

// PromptSubmitter is implemented by runners that can tell a prompt the
// agent took from one that is typed in its input and was not submitted, and
// can submit the latter (a herdr pane takes Enter). PromptShown of such a
// runner is false for a prompt that is only in the input.
type PromptSubmitter interface {
	PromptTyped(ctx context.Context, handle map[string]any, prompt string) (bool, error)
	SubmitPrompt(ctx context.Context, handle map[string]any) error
}

// ScreenWatcher is implemented by runners that can tell whether the harness
// of a session has drawn its own screen (a herdr pane shows the mark of its
// input). known is false when the runner cannot tell, which says nothing.
// A pane before that screen is whatever runs first (a harness that upgrades
// itself, a slow start), and keys typed there never reach the harness: a
// pending prompt is not typed, and not counted as delivered or lost, until
// the screen is up.
type ScreenWatcher interface {
	HarnessScreen(ctx context.Context, handle map[string]any) (up, known bool)
}

// TrustAcceptor is implemented by runners that answer the folder-trust
// dialog a harness draws on its first start in a directory, the
// use-this-API-key dialog one draws on its first start with a key in its
// environment, and the onboarding screens one draws on its first start in
// a fresh home (the herdr runner, from the kind's file). On a pass where
// a first prompt is pending and the agent is not ready, the dispatcher
// answers the dialog the config's kind names when that is what the
// session's pane shows, and reports whether it did: the dialog may have
// drawn only after the start looked. A config whose kind names none, or
// that says trust=false of folder trust, answers nothing, as no pane at
// another question does.
type TrustAcceptor interface {
	AcceptTrust(ctx context.Context, handle map[string]any, cfg map[string]any) bool
	AcceptKey(ctx context.Context, handle map[string]any, cfg map[string]any) bool
	// AcceptOnboarding answers the kind's onboarding screen of entry
	// entry when that is what the pane shows, and reports whether it
	// did. The entries stand at different times, so the dispatcher
	// asks for each in turn, each answered once under its own mark.
	AcceptOnboarding(ctx context.Context, handle map[string]any, cfg map[string]any, entry int) bool
}

// What a Nudger that waits for the agent to start on its text (herdr does,
// see the herdr runner's prompt) says with its error when the agent did not.
var (
	// ErrAgentBlocked: the agent is at a dialog and took nothing. One
	// there before the text is typed nothing, since the keys would
	// answer it; one that drew over the delivery does too when the pane
	// confirms the prompt has no echo. No delivery is counted for either.
	ErrAgentBlocked = errors.New("the agent is at a dialog: nothing was taken")
	// ErrPromptStalled: the text was typed, and the agent was not seen to
	// start on it in the time the runner waits. It is no failure to type:
	// sent again, the text would be in the input twice. Whether it was taken
	// the pane tells (see typeText).
	ErrPromptStalled = errors.New("the text was typed and the agent was not seen to start on it")
)

// typeText has n type text into the agent of handle as its next prompt.
// stalled says the text was typed and the runner did not see the agent
// start on it (ErrPromptStalled): typed like any other, and where the
// runner can tell its own text in the input, due its Enter at once and not
// a settle later, the runner having waited already.
func typeText(ctx context.Context, n Nudger, handle map[string]any, text string) (stalled bool, err error) {
	done := askTimer(ctx, askNudge)
	err = n.Nudge(ctx, handle, text)
	done()
	if errors.Is(err, ErrPromptStalled) {
		return true, nil
	}
	return false, err
}

// submitExact presses Enter only if pre, the pane's owner and the input all hold.
func submitExact(ctx context.Context, r Runner, handle map[string]any, text string, pre func(context.Context) error) error {
	sub, ok := r.(PromptSubmitter)
	if !ok {
		return errors.New("the runner cannot submit typed text")
	}
	defer askTimer(ctx, askNudge)()
	return sub.SubmitPrompt(WithSendFence(ctx, func(fctx context.Context) error {
		drop := func() {
			if c := PaneCacheFrom(fctx); c != nil {
				c.Drop(crewHandleString(handle, "pane"))
			}
		}
		if drop(); pre != nil {
			if err := pre(fctx); err != nil {
				return err
			}
		}
		if chk, _ := r.(NudgePaneChecker); chk != nil {
			if err := chk.CheckNudgePane(fctx, handle); err != nil {
				return err
			}
		}
		drop()
		if still, err := sub.PromptTyped(fctx, handle, text); err != nil || !still {
			return errors.New("the input is no longer exactly the text")
		}
		return nil
	}), handle)
}

// DialogReader is implemented by runners that know questions a harness
// draws in place of its input (the herdr runner, from the kind's file):
// dialog is the word for the one the agent of handle is at and line its
// first line, "" when it is at none. An error says the runner could not
// look, which tells nothing.
type DialogReader interface {
	InputDialog(ctx context.Context, handle map[string]any) (dialog, line string, err error)
}

// DialogPeeker is implemented by DialogReaders that read without sending Esc.
type DialogPeeker interface {
	PeekDialog(ctx context.Context, handle map[string]any) (dialog, line string, err error)
}

// StartupDialogPeeker is implemented by runners that recognize a harness's
// startup dialogs (folder trust, API key, onboarding) without answering them.
type StartupDialogPeeker interface {
	PeekStartupDialog(ctx context.Context, handle map[string]any) (dialog, line string, err error)
}

// LoginReader is implemented by runners that know the login screen a
// harness draws in place of its input (the herdr runner, from the kind's
// file): line is the line of it the pane of handle shows, "" when it shows
// none. An error says the runner could not look, which tells nothing.
type LoginReader interface {
	InputLogin(ctx context.Context, handle map[string]any) (line string, err error)
}

// hold carries what a nudge_held event has to say on the pass that is to
// say it (see inputHeld): a blocking harness dialog or login screen.
type hold struct {
	dialog, line string
	login        string
}

func (h hold) tells() bool { return h.dialog != "" || h.login != "" }

// inputHeld reports whether handle sits at a login screen or blocking dialog,
// or cannot be proven clear of one due to a failed safety read.
func (d *Dispatcher) inputHeld(ctx context.Context, r Runner, key string, handle map[string]any) (held bool, why hold) {
	at, why, loginErr := d.loginCheck(ctx, r, key, handle)
	if at {
		return true, why
	}
	if at, why := d.dialogAt(ctx, r, key, handle); at {
		return true, why
	}
	if loginErr != nil {
		return true, hold{}
	}
	return false, hold{}
}

// textHeld is inputHeld that also holds for text in the input, which the
// default pre_nudge_gate leaves to a person (see inputBlocked).
func (d *Dispatcher) textHeld(ctx context.Context, r Runner, key string, handle map[string]any) (bool, hold) {
	if held, why := d.inputHeld(ctx, r, key, handle); held {
		return true, why
	}
	return d.inputBlocked(ctx, r, handle), hold{}
}

// dialogAt reports whether handle is at a harness dialog (DialogReader) or a
// startup menu (StartupDialogPeeker), telling once per appearance.
func (d *Dispatcher) dialogAt(ctx context.Context, r Runner, key string, handle map[string]any) (at bool, why hold) {
	var dialog, line string
	var dialogErr error
	if dr, ok := r.(DialogReader); ok {
		done := askTimer(ctx, askPane)
		dialog, line, dialogErr = dr.InputDialog(ctx, handle)
		done()
	}
	if dialog == "" {
		if sp, ok := r.(StartupDialogPeeker); ok {
			done := askTimer(ctx, askPane)
			var err error
			dialog, line, err = sp.PeekStartupDialog(ctx, handle)
			done()
			if err != nil {
				return true, hold{}
			}
		}
	}
	if dialog == "" && dialogErr != nil {
		return true, hold{}
	}
	switch {
	case dialog == "":
		delete(d.dialogs, key)
		return false, hold{}
	case d.dialogs[key] == dialog:
		return true, hold{}
	}
	d.dialogs[key] = dialog
	return true, hold{dialog: dialog, line: line}
}

// loginAt reports whether handle sits at its harness's login screen, telling
// once per appearance and keeping the latest line under d.logins[key].
func (d *Dispatcher) loginAt(ctx context.Context, r Runner, key string, handle map[string]any) (at bool, why hold) {
	at, why, _ = d.loginCheck(ctx, r, key, handle)
	return at, why
}

func (d *Dispatcher) loginCheck(ctx context.Context, r Runner, key string, handle map[string]any) (at bool, why hold, err error) {
	lr, ok := r.(LoginReader)
	if !ok {
		return false, hold{}, nil
	}
	done := askTimer(ctx, askPane)
	line, err := lr.InputLogin(ctx, handle)
	done()
	switch {
	case err != nil:
		return false, hold{}, err
	case line == "":
		delete(d.logins, key)
		return false, hold{}, nil
	case d.logins[key] != "":
		d.logins[key] = line
		return true, hold{}, nil
	}
	d.logins[key] = line
	return true, hold{login: line}, nil
}

// nudgeHeld logs a nudge_held event for a blocking dialog or login screen.
func (d *Dispatcher) nudgeHeld(ctx context.Context, bead string, who, handle map[string]any, what string, why hold) {
	var data map[string]any
	if why.dialog != "" {
		hint := fmt.Sprintf("the agent's harness asks this in place of its input, and yardr leaves this dialog to you: "+
			"%s waits until it is answered in the agent's pane", what)
		switch why.dialog {
		case "auto_mode_setup":
			hint = fmt.Sprintf("the agent's harness asks this in place of its input, and yardr cancels the auto mode offer with Esc: "+
				"%s waits until the dialog is gone", what)
		case "rate_limit_switch":
			hint = fmt.Sprintf("the agent's harness asks this in place of its input, and yardr declines the offer to switch models with Esc: "+
				"%s waits until the dialog is gone", what)
		case "notice":
			hint = fmt.Sprintf("the agent's harness shows a notice above its input, and yardr dismisses it with Esc: "+
				"%s waits until the notice is gone", what)
		}
		data = map[string]any{"reason": "dialog", "dialog": why.dialog, "text": why.line,
			"hint": hint}
	}
	if why.login != "" {
		kind, exe := loginKind(handle)
		fresh := fmt.Sprintf("start it fresh with `yardr bead release %s`", bead)
		if crew, _ := who["crew"].(string); crew != "" {
			fresh = fmt.Sprintf("start it fresh with `yardr crew restart %s`", crew)
		}
		data = map[string]any{"reason": ReasonNotLoggedIn, "line": why.login,
			"hint": fmt.Sprintf("%s is not logged in: its pane shows its login screen, and yardr types nothing there. "+
				"%s waits until it is logged in: run %s in another terminal and log in there, then %s; or answer the login in its pane. "+
				"For a crew member of a yard with an operator, the yard leads the login itself and asks the operator (a login_led event names the ask).",
				kind, what, exe, fresh)}
	}
	if data == nil {
		return
	}
	if pane, _ := handle["pane"].(string); pane != "" {
		data["pane"] = pane
	}
	for k, v := range who {
		data[k] = v
	}
	switch {
	case why.login != "":
		kind, _ := loginKind(handle)
		d.Log.Warn(kind+" is not logged in: "+what+" is not typed into its login screen", "bead", bead, "who", who, "line", why.login)
	case why.dialog != "":
		d.Log.Warn("a dialog of the agent's harness holds back "+what, "bead", bead, "who", who, "dialog", why.dialog, "line", why.line)
	}
	_ = d.Store.LogDispatch(ctx, bead, "nudge_held", actor, data)
}

// loginKind is the harness kind of the agent of handle and the command that
// logs it in: the kind the runner started it as (the handle's "kind", as
// the herdr runner writes it), or the default when the handle names none,
// and that kind's executable.
func loginKind(handle map[string]any) (kind, exe string) {
	kind, _ = handle["kind"].(string)
	if kind == "" {
		kind = agents.DefaultKind
	}
	return kind, agents.Executable(kind)
}

// promptShown reports whether r sees prompt in the session of handle, and
// whether it could look at all.
func promptShown(ctx context.Context, r Runner, handle map[string]any, prompt string) (shown, known bool) {
	w, ok := r.(PromptWatcher)
	if !ok {
		return false, false
	}
	done := askTimer(ctx, askPane)
	shown, err := w.PromptShown(ctx, handle, prompt)
	done()
	return shown && err == nil, err == nil
}

// promptPass is what one pass did about a pending prompt.
type promptPass struct {
	handle  map[string]any // the handle to store, nil when it is unchanged
	arrived bool           // the agent has the prompt; it is off the handle
	shown   bool           // ... and it was found in the pane
	left    bool           // ... or it was not, and herdr saw the agent start on it: it left the screen
	sends   int            // deliveries by the dispatcher so far
	lost    int            // the delivery this pass found not to have arrived, 0 for none
	gaveUp  bool           // ... and it was the last: the prompt is given up
	end     bool           // the bead session is to end, failed; crew sessions stay
	held    hold           // what holds the prompt back in the input, other text or a dialog, on the pass that says so
	submits int            // times the dispatcher submitted the prompt typed in the input
	typed   int            // the submit this pass made of it, 0 for none
	unsent  bool           // gaveUp, of a prompt that is in the input and was never taken
	// starting is the pass that first found the harness's screen not up, so
	// that the prompt is not typed; tail is what its pane showed instead.
	starting bool
	tail     string
	// trusted is the pass that answered the session's trust dialog; the
	// handle carries TrustAccepted, and no human wait is declared for it.
	trusted bool
	// trustedBypass is trusted through the counted-but-untaken bypass: the
	// prompt was counted sent, and the session demonstrably never took it.
	trustedBypass bool
}

// pendingPrompt takes one step with the pending first prompt p of the
// session of handle, whose agent the runner reports as status; key names
// the session in the dispatcher's memory.
//
// Found live (yardr-85jy): a Codex whose folder-trust dialog a person had
// just answered was idle, got its prompt in the same second and dropped
// the keys; the prompt was cleared as delivered and the session sat at an
// empty input. `agent prompt` succeeding says the keys were sent, not that
// they were taken (see the herdr runner's arrived). So a prompt leaves the
// handle only once it arrived: it shows in the pane, or the agent is
// working after a delivery. One that did neither PromptWait after it was
// sent, with the agent idle, was lost and is sent again, PromptTries times
// in all; then a bead's session is ended, failed, so it is routed again. A
// crew member is reported and left alone, still watched for the prompt a
// human gives it by hand.
//
// Found live (yardr-cxsb): a crew member's prime was in Claude Code's input,
// not sent, and the crew member idle for 95 seconds until a person pressed
// Return: the text had been typed and its Enter not taken as a submit. Text
// in the input is not an arrival. With the agent idle it is submitted
// (Enter alone: typing it again would put it in the input twice), as often
// as a lost prompt is delivered and as far apart; then the session is
// reported in the same way, Enter being all it needs.
//
// Found live (yardr-myyv): two builders sat idle on a prompt in their
// input that was on no handle, the runner having taken it as arrived at
// one look. A prompt the runner sent and did not see taken comes here as
// PromptUnconfirmed and counts as sent: an agent still working, or a pane
// that still cannot be read, ends the wait, and text in the input of an
// idle agent is submitted as above.
//
// Found live (yardr-bcx5): three Codex sessions upgraded themselves in
// their panes at start, idle to herdr, and the three deliveries were spent
// on brew's output in thirty seconds. While the runner sees that the
// harness has not drawn its screen (ScreenWatcher), nothing is typed and
// nothing counted: session_harness_starting says so once, with the pane's
// last lines, and every pass looks again. The wait has no end of its own.
// A session that stays idle that long is the idle limit's, whose
// session_idle carries the pane too.
//
// A pane shows the screen of an agent that runs on the alternate screen and
// no more (herdr reads its history only by scrolling it, which the daemon
// never does), so a prompt the agent took, answered with more than a
// screenful and went idle after is nowhere in it: as a lost one is not. The
// pane cannot tell the two, and what does is whether herdr saw the agent
// start to work on the delivery (PromptStarted). Such a prompt, in an idle
// agent's pane neither taken nor typed, has left the screen as far as
// anything tells: it is taken as arrived and not sent a second time, and
// session_prompted says it was not seen (`unseen`). One herdr saw nothing
// start on is lost, as before.
//
// Found live (yardr-v3mp): under load the folder-trust dialog drew only
// after the start looked, and the session sat waiting for a human. While
// the agent is not ready, the runner answers the trust dialog when that is
// what the pane shows (TrustAcceptor): the handle says TrustAccepted, and
// the pass declares no human wait. An idle agent at a late dialog is
// answered on the idle path too, while its screen is not up (yardr-vdjt:
// Kimi sits idle at its dialog).
//
// Found live (yardr-9a82): the dialog may draw over the delivery itself,
// after herdr took the prompt and before the agent started on it. Such a
// send is not one the agent took when herdr says blocked and a readable
// pane has no prompt echo (ErrAgentBlocked, as when it refuses before
// anything is typed): no delivery is counted, and the trust answer stays
// open. An echo, or a pane that cannot rule one out, keeps the send guard
// closed. It closes once a delivery was seen taken: the prompt shows in
// the pane, or the agent was seen working after a send.
// A runner that cannot look (no PromptWatcher, a pane that cannot be read)
// tells nothing: what was sent is then taken as arrived, as it was before
// yardr looked. For a crew session, its crew_status history also keeps this
// guard closed after a daemon restart once the session was seen working.
//
// Filed from the yardr-q7rd sit (yardr-x9kv): a first prompt counted via a
// stalled delivery the agent dropped, or marked unconfirmed via an
// unreadable pane at start, followed by a late trust dialog with the agent
// never seen working, refused the answer on every pass forever: nothing
// re-sends while the agent is blocked. For a crew session whose history
// says it never worked, the answer stays open while the prompt was
// demonstrably not taken: no PromptStarted on the handle, and the live
// pane of this pass shows it neither taken nor typed, on a readable pane.
// PromptStarted, shown, typed, an unreadable pane, or any working in the
// session's history keeps the answer closed. So does a bead session, which
// has no status history in the store to rest the answer on.
func (d *Dispatcher) pendingPrompt(ctx context.Context, r Runner, key string, handle map[string]any, p, status string, cfg map[string]any, trustAllowed, trustBypass, ends bool) promptPass {
	pass := promptPass{sends: handleInt(handle[promptSends]), submits: handleInt(handle[promptSubmits])}
	// Login can look idle, blocked, or like a harness still starting. Read
	// it before trusting the runtime status or the input marker.
	if at, why := d.loginAt(ctx, r, key, handle); at {
		pass.held = why
		if line := d.logins[key]; line != "" {
			if cur, _ := handle[HarnessLoginKey].(string); cur != line {
				pass.handle = withHandle(handle, HarnessLoginKey, line)
			}
		}
		return pass
	}
	shown, known := promptShown(ctx, r, handle, p)
	sub, _ := r.(PromptSubmitter)
	typed, typedKnown := false, known
	if sub != nil && known && !shown {
		var err error
		done := askTimer(ctx, askPane)
		typed, err = sub.PromptTyped(ctx, handle, p)
		done()
		typedKnown = err == nil
	}
	// Typed text was sent by someone, as a delivery of the dispatcher's was,
	// and as the runner's own was that it could not confirm.
	sent := pass.sends > 0 || handle[PromptUnconfirmed] == true
	if shown || ((sent || typed) && status == "working") || (sent && !known) {
		delete(d.promptIdle, key)
		delete(d.dialogs, key)
		delete(d.logins, key)
		pass.arrived, pass.shown, pass.handle = true, shown, withoutPending(handle)
		return pass
	}
	if handle[promptLost] == true {
		return pass
	}
	// tryAnswer answers the session's dialog of one kind the runner answers
	// itself (see TrustAcceptor) when that is what its pane shows, while
	// its first prompt is demonstrably untaken: nothing counted sent, or a
	// counted send the session demonstrably never took (see the rule
	// below). Answered once per kind: the handle says so after the first.
	tryAnswer := func(accepted string, answer func(ta TrustAcceptor) bool) bool {
		if handle[accepted] == true {
			return false
		}
		// A look for typed text that failed rules nothing out.
		bypass := trustBypass && sent && handle[PromptStarted] != true && known && typedKnown && !shown && !typed
		ta, ok := r.(TrustAcceptor)
		if !ok || !trustAllowed || (sent && !bypass) {
			return false
		}
		done := askTimer(ctx, askPane)
		answered := answer(ta)
		done()
		if !answered {
			return false
		}
		pass.trusted, pass.handle = true, withHandle(handle, accepted, true)
		pass.trustedBypass = bypass
		return true
	}
	// tryTrust answers any dialog the runner answers itself, folder
	// trust first: they stand at different times, so at most one shows.
	// The onboarding entries stand around the API-key dialog (the theme
	// picker before it, the security notes after), so each is asked for
	// in turn, answered once under its own mark.
	tryTrust := func() bool {
		if tryAnswer(TrustAccepted, func(ta TrustAcceptor) bool { return ta.AcceptTrust(ctx, handle, cfg) }) ||
			tryAnswer(KeyAccepted, func(ta TrustAcceptor) bool { return ta.AcceptKey(ctx, handle, cfg) }) {
			return true
		}
		harness, _ := agents.Lookup(agents.Kind(cfg))
		for i := range harness.Onboarding {
			if tryAnswer(OnboardingAccepted(i), func(ta TrustAcceptor) bool { return ta.AcceptOnboarding(ctx, handle, cfg, i) }) {
				return true
			}
		}
		return false
	}
	if status != "idle" && status != "done" {
		// At a question, or not telling: nothing is sent, and nothing is
		// judged lost while the agent may yet turn to it. Check dialogs here
		// too, and keep their memory until a later read sees them gone. A
		// login screen's line stays told for a crew member's wait.
		delete(d.promptIdle, key)
		if status != "working" {
			if !tryTrust() {
				_, pass.held = d.dialogAt(ctx, r, key, handle)
			}
		}
		return pass
	}
	now := d.now()
	if sw, ok := r.(ScreenWatcher); ok {
		done := askTimer(ctx, askPane)
		up, known := sw.HarnessScreen(ctx, handle)
		done()
		if known && !up {
			// Idle counts from the screen, which a harness may still be
			// drawing when it first shows.
			delete(d.promptIdle, key)
			d.lookAt(now.Add(d.PromptWait))
			// A login screen is no harness still starting: the prompt
			// waits on the login, told once as nudge_held and kept on the
			// handle while it waits.
			if at, why := d.loginAt(ctx, r, key, handle); at {
				pass.held = why
				if line := d.logins[key]; line != "" {
					if cur, _ := handle[HarnessLoginKey].(string); cur != line {
						pass.handle = withHandle(handle, HarnessLoginKey, line)
					}
				}
				return pass
			}
			// A late trust dialog with the agent idle is answered as a
			// blocked agent's is, by the same rule: Kimi sits idle at its
			// dialog, so without this the pass waits for the screen
			// instead, every pass, until a human answers or the idle
			// limit fires (yardr-vdjt).
			if tryTrust() {
				return pass
			}
			if handle[promptNoScreen] != true {
				pass.starting, pass.handle = true, withHandle(handle, promptNoScreen, true)
				if t, ok := r.(Tailer); ok {
					done = askTimer(ctx, askPane)
					pass.tail, _ = t.Tail(ctx, handle, stallTail)
					done()
				}
			}
			return pass
		}
	}
	if typed {
		if pass.submits > 0 {
			at, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(handle[promptSubmitAt]))
			if due := at.Add(d.PromptWait); now.Before(due) {
				d.lookAt(due)
				return pass
			}
			if pass.submits >= PromptTries {
				pass.gaveUp, pass.unsent, pass.handle = true, true, withHandle(handle, promptLost, true)
				pass.end = ends
				return pass
			}
		} else if !d.settled(key, now) {
			// Its own Enter may still be on its way.
			return pass
		}
		done := askTimer(ctx, askNudge)
		err := sub.SubmitPrompt(ctx, handle)
		done()
		if err != nil {
			return pass // try again next pass
		}
		delete(d.promptIdle, key)
		pass.submits++
		pass.typed = pass.submits
		pass.handle = withHandle(withHandle(handle, promptSubmits, pass.submits), promptSubmitAt, now.UTC().Format(time.RFC3339Nano))
		d.lookAt(now.Add(d.PromptWait))
		return pass
	}
	if handle[PromptStarted] == true {
		// Not lost, as far as anything tells: herdr saw the agent start on
		// it, and it is not in the input. That the pane does not show it
		// says only that it is not on the screen (see the comment above).
		delete(d.promptIdle, key)
		delete(d.dialogs, key)
		delete(d.logins, key)
		pass.arrived, pass.left, pass.handle = true, true, withoutPending(handle)
		return pass
	}
	if pass.sends > 0 {
		sent, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(handle[promptSentAt]))
		if due := sent.Add(d.PromptWait); now.Before(due) {
			d.lookAt(due)
			return pass
		}
		pass.lost = pass.sends
		if pass.sends >= PromptTries {
			pass.gaveUp, pass.handle = true, withHandle(handle, promptLost, true)
			pass.end = ends
			return pass
		}
	} else if !d.settled(key, now) {
		// The first delivery waits until the agent has been idle for
		// PromptSettle: one that has just left a dialog is reported idle
		// while it still draws its screen, and that is when keys are lost.
		return pass
	}
	n, ok := r.(Nudger)
	if !ok {
		// Nothing can deliver it: not kept for ever.
		delete(d.promptIdle, key)
		pass.arrived, pass.handle = true, withoutPending(handle)
		return pass
	}
	// The prompt waits while the pane is at a dialog or login screen or
	// has text in its input under the default pre_nudge_gate (see textHeld).
	if held, why := d.textHeld(ctx, r, key, handle); held {
		pass.lost = 0 // said once it is sent again
		pass.held = why
		// At the login screen, told or not: inputHeld looks for it
		// first, so the memory is this pass's.
		if line := d.logins[key]; line != "" {
			if cur, _ := handle[HarnessLoginKey].(string); cur != line {
				pass.handle = withHandle(handle, HarnessLoginKey, line)
			}
		}
		return pass
	}
	stalled, err := typeText(ctx, n, handle, p)
	if err != nil {
		pass.lost = 0 // said once it is sent again
		return pass   // try again next pass
	}
	delete(d.promptIdle, key)
	pass.sends++
	if !known {
		pass.arrived, pass.handle = true, withoutPending(handle)
		return pass
	}
	pass.handle = withHandle(withHandle(handle, promptSends, pass.sends), promptSentAt, now.UTC().Format(time.RFC3339Nano))
	d.lookAt(now.Add(d.PromptWait))
	if !stalled {
		// Seen to start on something, working or at a dialog: only work is
		// a start on the prompt (see PromptStarted).
		if st, ok := r.(Statuser); ok {
			done := askTimer(ctx, askStatus)
			s, err := st.Status(ctx, handle)
			done()
			if err == nil && s == "working" {
				pass.handle = withHandle(pass.handle, PromptStarted, true)
			}
		}
		return pass
	}
	// A delivery nothing started on says nothing of an earlier one.
	delete(pass.handle, PromptStarted)
	if sub == nil {
		return pass
	}
	// The runner waited for the agent to start on it and saw nothing: text
	// that is in the input now has had the time its Enter needs, and gets a
	// second one on this pass, not on one PromptSettle later.
	done := askTimer(ctx, askPane)
	typedNow, _ := sub.PromptTyped(ctx, handle, p)
	done()
	if !typedNow {
		return pass
	}
	if submitExact(ctx, r, handle, p, nil) != nil {
		return pass
	}
	pass.submits++
	pass.typed = pass.submits
	pass.handle = withHandle(withHandle(pass.handle, promptSubmits, pass.submits), promptSubmitAt, now.UTC().Format(time.RFC3339Nano))
	return pass
}

// settled reports whether the agent of key has been idle for PromptSettle,
// counted from the first pass that asks; until then Run is told when to
// look again.
func (d *Dispatcher) settled(key string, now time.Time) bool {
	since, ok := d.promptIdle[key]
	if !ok {
		since = now
		d.promptIdle[key] = now
	}
	if due := since.Add(d.PromptSettle); now.Before(due) {
		d.lookAt(due)
		return false
	}
	return true
}

// promptEvents logs what pass found out about the first prompt p of who (a
// bead's session or a crew member, as the event's data names it) on bead, so
// `yardr events` tells a prompt that arrived from one that was sent and
// lost, and from one that was typed in the agent's input and had to be
// submitted. session_prompted is the arrival, not the sending.
func (d *Dispatcher) promptEvents(ctx context.Context, r Runner, bead string, who, handle map[string]any, p string, pass promptPass) {
	data := func(more map[string]any) map[string]any {
		for k, v := range who {
			more[k] = v
		}
		return more
	}
	if pass.lost > 0 {
		d.Log.Warn("first prompt did not arrive", "bead", bead, "who", who, "delivery", pass.lost, "of", PromptTries)
		_ = d.Store.LogDispatch(ctx, bead, "session_prompt_lost", actor, data(map[string]any{
			"delivery": pass.lost, "of": PromptTries}))
	}
	if pass.starting {
		kind, _ := handle[store.HandleKind].(string) // the daemon's line names it, with the version
		more := map[string]any{"kind": kind, "reason": "the agent's pane does not show its harness's screen yet (no input), so the first prompt " +
			"is not typed there; it is typed once the screen is up, and no delivery is counted meanwhile. " +
			"What the pane shows instead is in tail"}
		if v, ok := r.(Versioner); ok {
			more["version"] = v.HarnessVersion(ctx, kind)
		}
		if pass.tail != "" {
			more["tail"] = pass.tail
		}
		if pane, _ := handle["pane"].(string); pane != "" {
			more["pane"] = pane
		}
		d.Log.Warn("first prompt not typed: the harness has not drawn its screen", "bead", bead, "who", who, "kind", kind, "version", more["version"], "tail", pass.tail)
		_ = d.Store.LogDispatch(ctx, bead, "session_harness_starting", actor, data(more))
	}
	if pass.held.tells() {
		d.nudgeHeld(ctx, bead, who, handle, "the first prompt", pass.held)
	}
	if pass.typed > 0 {
		d.Log.Warn("first prompt was typed and not submitted", "bead", bead, "who", who, "submit", pass.typed, "of", PromptTries)
		_ = d.Store.LogDispatch(ctx, bead, "session_prompt_typed", actor, data(map[string]any{
			"submit": pass.typed, "of": PromptTries,
			"reason": "the first prompt was in the agent's input, not submitted, and the agent idle: Enter was sent"}))
	}
	if pass.gaveUp && pass.unsent {
		agent, _ := handle["agent"].(string)
		pane, _ := handle["pane"].(string)
		_ = d.Store.LogDispatch(ctx, bead, "session_prompt_gave_up", actor, data(map[string]any{
			"typed": true, "submits": pass.submits, "agent": agent,
			"reason": fmt.Sprintf("the first prompt is typed in the agent's input and Enter was sent %d times without the agent "+
				"taking it; the agent is idle and Enter in its pane is all it needs", pass.submits),
			"hint": fmt.Sprintf("herdr pane send-keys %s enter", pane)}))
	} else if pass.gaveUp {
		agent, _ := handle["agent"].(string)
		_ = d.Store.LogDispatch(ctx, bead, "session_prompt_gave_up", actor, data(map[string]any{
			"deliveries": pass.sends, "agent": agent,
			"reason": fmt.Sprintf("the first prompt was sent %d times and never showed in the agent's pane; "+
				"the agent is idle without it and is not prompted again", pass.sends),
			"hint": fmt.Sprintf("herdr agent prompt %s %s", agent, shellQuote(p))}))
	}
	if pass.arrived {
		more := map[string]any{}
		if pass.shown {
			more["shown"] = true // found in the pane
		}
		if pass.left {
			more["unseen"] = "herdr saw the agent start on the prompt, and its pane shows it neither taken nor in the input: " +
				"it is taken to have left the screen, which is all of the pane that is read"
		}
		if pass.sends > 0 {
			more["deliveries"] = pass.sends
		}
		if pass.submits > 0 {
			more["submits"] = pass.submits
		}
		_ = d.Store.LogDispatch(ctx, bead, "session_prompted", actor, data(more))
	}
}

// lookAt has Run make its next pass no later than at, when scheduled work
// becomes due.
func (d *Dispatcher) lookAt(at time.Time) {
	if d.lookDue == nil || at.Before(*d.lookDue) {
		d.lookDue = &at
	}
}

// handleInt reads a count from a handle, which is a float64 once it has
// been through the store.
func handleInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

func withHandle(h map[string]any, key string, v any) map[string]any {
	out := make(map[string]any, len(h)+1)
	for k, old := range h {
		out[k] = old
	}
	out[key] = v
	return out
}

// withoutPending is h without its pending prompt and what was kept about
// delivering it.
func withoutPending(h map[string]any) map[string]any {
	out := make(map[string]any, len(h))
	for k, v := range h {
		switch k {
		case store.PendingPrompt, PromptUnconfirmed, PromptStarted, promptSends, promptSentAt, promptLost, promptNoScreen, promptSubmits, promptSubmitAt, HarnessLoginKey:
		default:
			out[k] = v
		}
	}
	return out
}

// shellQuote quotes s as one word of a shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
