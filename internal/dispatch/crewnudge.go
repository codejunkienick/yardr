package dispatch

import (
	"context"
	"time"

	"yardr.dev/yardr/internal/store"
)

// renudgeAfter is how long after the last nudge typed to a crew session
// what it was nudged about is told again, while that stands unread and the
// session sits idle.
//
// Found live (yardr-rx51): a yardmaster's pane got no nudge for half an hour
// while mail stood unread. A nudge is typed once and marked (Notified), so
// one that the agent did not act on (it came as a turn began, or its Enter
// was lost) was never said again until something newer landed, and the
// events that did land, with the session idle, were not newer than it.
//
// The interval runs from each typing and is kept while the agent works, so a
// session that answers every nudge and acks nothing is typed to once in this
// time, not at the end of each turn.
const renudgeAfter = 5 * time.Minute

// crewNudgeDue reports whether the inbox of s is due a nudge on this pass,
// page being its unread. Gates after it (crewNudgeHeld, login/dialog safety,
// pre_nudge_gate, or an unconfirmed reset prompt) may still hold the nudge.
// None is due while a stalled send holds the session (store.NudgeStalled).
func (d *Dispatcher) crewNudgeDue(s *memberSession, page *store.InboxPage) bool {
	if s.st.Handle[store.NudgeStalled] != nil {
		return false
	}
	if page.Last > s.st.Notified {
		return true
	}
	at, ok := d.nudgeAt[s.key()]
	if !ok {
		return true
	}
	if due := at.Add(renudgeAfter); d.now().Before(due) {
		d.lookAt(due)
		return false
	}
	return true
}

// stampNudge records that a nudge was typed to the session of key at at.
func (d *Dispatcher) stampNudge(key string, at time.Time) {
	if d.nudgeAt == nil {
		d.nudgeAt = map[string]time.Time{}
	}
	d.nudgeAt[key] = at
}

// crewInboxNudge types msg, the nudge about the inbox of s whose newest
// unread is page.Last, and records what it said.
func (d *Dispatcher) crewInboxNudge(ctx context.Context, runner Runner, s *memberSession, page *store.InboxPage, msg string) error {
	typed, _, err := d.crewGatedNudge(ctx, runner, s, crewNudgeInbox, page, msg)
	if err != nil || !typed {
		return err
	}
	d.crewHarnessLook(s)
	if page.Last <= s.st.Notified {
		return nil
	}
	return d.Store.MarkNotifiedFor(ctx, s.member.Name, s.user, page.Last)
}
