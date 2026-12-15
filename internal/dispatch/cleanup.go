package dispatch

import (
	"context"
	"errors"
	"slices"

	"yardr.dev/yardr/internal/store"
)

// cleanup removes what runners left behind for beads that are now closed,
// unless the group sets cleanup=false. A bead's sessions share it, so a bead
// with one still to be stopped (a done agent finishing its turn, see
// teardown) waits for a later pass.
func (d *Dispatcher) cleanup(ctx context.Context, groups map[string]store.Group) error {
	done, err := d.Store.ClosedWithWorkspace(ctx)
	// Read after the closed beads, so a session their closing ended is listed.
	ended, unread := d.Store.Unstopped(ctx)
	if err = errors.Join(err, unread); err != nil {
		return err
	}
	for _, s := range done {
		if slices.ContainsFunc(ended, func(e store.Session) bool { return e.Bead == s.Bead }) {
			continue
		}
		g := groups[s.Group]
		if f, ok := d.runnerFor(s, groups).(Finisher); ok && g.Config["cleanup"] != false {
			if err := f.Finish(ctx, s.Handle); errors.Is(err, ErrNothingLeft) {
				// another stage's session already handled it
			} else if err != nil {
				d.Log.Warn("workspace kept", "bead", s.Bead, "session", s.ID, "err", err)
				_ = d.Store.LogDispatch(ctx, s.Bead, "workspace_kept", actor, map[string]any{
					"session": s.ID, "worktree": s.Handle["worktree"], "reason": err.Error()})
			} else {
				_ = d.Store.LogDispatch(ctx, s.Bead, "workspace_removed", actor, map[string]any{
					"session": s.ID, "worktree": s.Handle["worktree"]})
			}
		}
		if err := d.Store.MarkCleaned(ctx, s.ID); err != nil {
			return err
		}
	}
	return nil
}
