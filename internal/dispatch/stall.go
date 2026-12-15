package dispatch

import (
	"context"
	"maps"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A session whose agent never got going: it was given its first prompt, was
// idle every time the dispatcher looked since, and has left nothing behind
// (no note, no commit, no change in its worktree). That is what an agent
// looks like whose first request was refused: a model it may not use, no
// login, no credit. Its TUI starts, the error shows in its pane, and it
// sits idle. Waiting for the idle limit (30m) would hold the bead, the
// group's slot and every bead after it meanwhile, so it is reported as
// session_stalled as soon as it has been idle for the group's `stall`
// (default 2m; "off" or "0" turns it off), with the pane's last lines.
//
// Until the stalled session is ended (`yardr bead release`), gets going
// after all, or the group's model changes, the group starts no further
// session with the same model: each would stall the same way. (A session
// that waits for the window of a usage limit holds its group back likewise:
// see holdBack.)
const DefaultStallLimit = 2 * time.Minute

// DefaultCrewBlockedLimit is how long a crew session may stand blocked
// before the operator is told, once per block: a blocked crew member halts
// the line, so nearer the stall limit than the idle one, with ten passes
// of confirmation at the default interval.
const DefaultCrewBlockedLimit = 5 * time.Minute

// DefaultCrewBlockedMailLimit is the limit instead while mail from a person
// waits unread in the blocked session's inbox: the person is waiting on that
// session, and the dialog it stands at is what keeps it from reading their
// mail, so the wait is told after a minute.
const DefaultCrewBlockedMailLimit = time.Minute

// Handle keys: when session_stalled was raised for the session, and the
// model its agent was started with. They are kept on the handle, not in
// memory, so a daemon that replaces itself still holds the group back.
const (
	StalledAt    = "stalled_at"
	StalledModel = "stalled_model"
)

// stallTail is how many lines of the pane a session_stalled event carries,
// and a session_idle, a session_harness_error and a session_blocked with it.
const stallTail = 20

// Tailer is implemented by runners that can show what a session's agent
// last printed (a herdr pane). A stalled session's event carries it, so its
// reader sees the agent's own error.
type Tailer interface {
	Tail(ctx context.Context, handle map[string]any, lines int) (string, error)
}

// CutTail is the last n lines of what a session printed that say something,
// cut to what an event has room for: a pane's text and the end of an exec
// session's log are cut alike, so that an event carries either.
func CutTail(text string, n int) string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		// Blank lines and trailing space are dropped: a TUI's screen is
		// mostly both.
		if l = strings.TrimRight(l, " \t\r"); strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	tail := strings.Join(lines[max(len(lines)-n, 0):], "\n")
	// An event is no place for a screenful of one long line.
	const maxTail = 4000
	if len(tail) > maxTail {
		tail = "…" + strings.ToValidUTF8(tail[len(tail)-maxTail:], "")
	}
	return tail
}

// KeyPresser is implemented by runners that can press a key in a session's
// pane. A person's pick on the card of a crew session blocked at a numbered
// dialog is pressed with it: the yard knows no dialog by name, only the
// digits the screen numbers its answers with.
type KeyPresser interface {
	PressKey(ctx context.Context, handle map[string]any, key string) error
}

// Worker is implemented by runners that can tell whether a session has
// changed anything where it works (a commit, an edited file) since it
// started.
type Worker interface {
	Worked(ctx context.Context, handle map[string]any) (bool, error)
}

// prompted notes that s's agent has just been given its first prompt; from
// here the dispatcher watches whether it ever gets going. Only this process
// saw the prompt go out: a daemon that replaced itself since does not judge
// the sessions it inherited, which the idle limit still covers.
func (d *Dispatcher) prompted(r Runner, id string) {
	if _, ok := r.(Statuser); ok {
		d.fresh[id] = d.now()
	}
}

// stall reports s as stalled when its agent has been idle since its first
// prompt for the group's stall limit and has done nothing. It is called on
// every pass that finds s idle, and judges a session once. s.Handle is
// updated with the mark it stores.
func (d *Dispatcher) stall(ctx context.Context, r Runner, s *store.Session, g store.Group) {
	since, ok := d.fresh[s.ID]
	// A prompt still on the handle has not arrived yet, and one yardr is
	// about to give again (harness.go) has not been answered yet.
	if !ok || s.Handle[store.PendingPrompt] != nil || s.Handle[harnessRetryAt] != nil {
		return
	}
	lim, on := limit(g.Config, "stall", DefaultStallLimit, true)
	if !on {
		delete(d.fresh, s.ID)
		return
	}
	idleFor := d.now().Sub(since)
	if idleFor < lim {
		return
	}
	worked, err := d.worked(ctx, r, *s)
	if err != nil {
		d.Log.Warn("cannot tell whether an idle session did anything; asking again", "session", s.ID, "err", err)
		return
	}
	delete(d.fresh, s.ID)
	if worked {
		return
	}

	model := ""
	if b, err := d.Store.GetBead(ctx, s.Bead); err == nil {
		model = modelFor(g, *b)
	}
	tail, _ := d.paneTail(ctx, r, *s)
	d.Log.Warn("session stalled: idle since its first prompt, nothing done", "session", s.ID, "bead", s.Bead,
		"group", s.Group, "model", model)
	data := map[string]any{"session": s.ID, "group": s.Group, "stage": s.Stage, "model": model,
		"idle": round(idleFor).String(), "limit": lim.String(), "tail": tail,
		"hint": "the agent did nothing with its first prompt; its pane's last lines are in tail. " +
			"The group starts no further session with this model until this one is ended " +
			"(`yardr bead release " + s.Bead + "`) or the group's model changes"}
	if look := s.Handle[PromptLook]; look != nil {
		data[PromptLook] = look
	}
	if err := d.Store.LogDispatch(ctx, s.Bead, "session_stalled", actor, data); err != nil {
		d.Log.Warn("session_stalled event", "session", s.ID, "err", err)
	}
	h := maps.Clone(s.Handle)
	if h == nil {
		h = map[string]any{}
	}
	h[StalledAt], h[StalledModel] = d.now().UTC().Format(time.RFC3339), model
	if err := d.Store.SetHandle(ctx, s.ID, h); err != nil {
		d.Log.Warn("mark session stalled", "session", s.ID, "err", err)
		return
	}
	s.Handle = h
}

// worked reports whether s has left anything behind: an event on its bead
// by its agent (a note, a move) since it started, or, where the runner can
// tell, a change where it works.
func (d *Dispatcher) worked(ctx context.Context, r Runner, s store.Session) (bool, error) {
	evs, err := d.Store.Events(ctx, s.Bead, returnsPage)
	if err != nil {
		return false, err
	}
	agent, _ := s.Handle["agent"].(string)
	for _, e := range evs {
		if e.At.Before(s.StartedAt) || e.Actor == actor {
			continue
		}
		// A runner that names its agent tells its events from a human's or
		// the yardmaster's on the same bead; otherwise anyone's count.
		if agent == "" || e.Actor == agent {
			return true, nil
		}
	}
	if w, ok := r.(Worker); ok {
		return w.Worked(ctx, s.Handle)
	}
	return false, nil
}

// quotaHeld reports an observed quota stop holding its model, with or without a reset.
func quotaHeld(handle map[string]any) bool {
	return handle[HarnessErrorKey] == ReasonRateLimited && handle[harnessResetModel] != nil
}

// holdBack notes, for this pass (see paused), the models s's group starts
// no further session with because of s: the one s stalled on, and the one s
// waits with for its usage limit, including one whose reset is unknown,
// where the next session would stop on the same limit and wait beside it.
// It reads s's handle and, for an older reset wait with no saved model, its
// bead and current group configuration: no provider is asked.
func (d *Dispatcher) holdBack(ctx context.Context, s store.Session, g store.Group) {
	hold := func(model string) {
		if d.paused[s.Group] == nil {
			d.paused[s.Group] = map[string]string{}
		}
		d.paused[s.Group][model] = s.ID
	}
	// The wait is on the handle only while it lasts: it goes when the agent
	// is prompted at the reset, and when it is seen doing anything before.
	if _, _, model, waits := ResetWait(s.Handle); waits || quotaHeld(s.Handle) {
		if saved, ok := s.Handle[harnessResetModel].(string); ok {
			model = saved
		}
		// Sessions already waiting when this version starts have no model
		// key yet. Recover it from the bead and current group configuration
		// so their wait still holds the model they would otherwise start.
		if _, hasModel := s.Handle[harnessResetModel]; !hasModel {
			if b, err := d.Store.GetBead(ctx, s.Bead); err == nil {
				model = modelFor(g, *b)
			}
		}
		hold(model)
	}
	if s.Handle[StalledAt] == nil {
		return
	}
	// A stalled agent someone got going again (it is working, or asks its
	// human something) no longer says anything about its model.
	if st := d.status[s.ID]; st != "idle" && st != "done" {
		return
	}
	model, _ := s.Handle[StalledModel].(string)
	hold(model)
}

// holdStalled puts the hold of a stalled send on the bead session s
// (store.NudgeStalled) and tells it: herdr did not see the agent start on
// what yardr typed, so a person's words may be in its input, and yardr types
// nothing more into the session until a person has looked and lifted the hold.
func (d *Dispatcher) holdStalled(ctx context.Context, s *store.Session, what string) {
	h := withHandle(s.Handle, store.NudgeStalled, d.now().UTC().Format(time.RFC3339))
	if err := d.Store.SetHandle(ctx, s.ID, h); err != nil {
		d.Log.Warn("hold a session whose send stalled", "session", s.ID, "err", err)
		return
	}
	s.Handle = h
	d.tellStall(ctx, s.Bead, map[string]any{"session": s.ID}, h, what)
}

// holdCrewStalled is holdStalled for a crew member's session.
func (d *Dispatcher) holdCrewStalled(ctx context.Context, s *memberSession, what string) {
	h := withHandle(s.st.Handle, store.NudgeStalled, d.now().UTC().Format(time.RFC3339))
	if err := d.Store.SetCrewHandleFor(ctx, s.member.Name, s.user, h); err != nil {
		d.Log.Warn("hold a crew session whose send stalled", "crew", s.member.Name, "session", s.label(), "err", err)
		return
	}
	s.st.Handle = h
	d.tellStall(ctx, s.member.Journal, s.who(map[string]any{}), h, what)
}

// tellStall says once, as session_stalled on journal, that what yardr typed
// into the pane of handle stalled. who names the session as an event's data
// does, and what was typed is not kept.
func (d *Dispatcher) tellStall(ctx context.Context, journal string, who, handle map[string]any, what string) {
	name, _ := who["session"].(string)
	if name == "" {
		name, _ = who["crew"].(string)
	}
	data := map[string]any{"what": what, "hint": "yardr typed " + what + " into the agent's pane and herdr did not see the agent start on it, " +
		"so a person's words may be in its input. yardr types nothing more there until the hold is lifted: " +
		"look at the pane, then run `yardr session nudge " + name + " --clear`"}
	if pane, _ := handle["pane"].(string); pane != "" {
		data["pane"] = pane
	}
	maps.Copy(data, who)
	d.Log.Warn("what yardr typed stalled: nothing more is typed into the session until its hold is lifted", "who", who, "what", what)
	_ = d.Store.LogDispatch(ctx, journal, "session_stalled", actor, data)
}

// modelFor is the model a session of g for b starts with: the bead's
// metadata.model, else the group's; "" is the agent's own default.
func modelFor(g store.Group, b store.Bead) string {
	if m, _ := b.Metadata["model"].(string); m != "" {
		return m
	}
	m, _ := g.Config["model"].(string)
	return m
}
