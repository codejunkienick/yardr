package store

import (
	"fmt"
	"slices"
	"time"
)

// StartsAgents reports whether the sessions of g are agents, which burn a
// provider: a group of a kind (def being the yard's default_kind, Kind), or
// a herdr group that names none. A route's condition reads the windows of
// such a group's provider; a group that starts no agents has none.
func (g Group) StartsAgents(def string) bool {
	return g.Kind(def) != "" || g.Runner == "herdr"
}

// withProviderWindows is a group's condition, parsed, as Choose judges it.
// One that names no window of the group's provider, only windows of sources
// (machine.load<80), is also asked what a group with no condition is
// (noWindowUsedUp): the provider's windows go on gating at 100%, since a
// session started into one stops on the limit at once, and the sources' do
// not replace them. One that names any window of the provider, or every
// window, says which of them gate, and no other does.
func withProviderWindows(parsed []QuotaLimit) []QuotaLimit {
	if slices.ContainsFunc(parsed, func(l QuotaLimit) bool { return l.Source == "" }) {
		return parsed
	}
	return slices.Concat(parsed, noWindowUsedUp)
}

// lastKnownNote is what a failed comparison says of a window read as
// last known: a window used up until a reset still ahead says so, and
// any other window of a recent report is only the last known.
func lastKnownNote(w QuotaWindow, now time.Time) string {
	if w.UsedPercent != nil && *w.UsedPercent >= 100 && w.ResetsAt != nil && w.ResetsAt.After(now) {
		return " (last known: used up until " + Clock(*w.ResetsAt, now) + ")"
	}
	return " (last known)"
}

// judge compares the windows with limits: the comparisons that failed,
// those that could not be shown and hold all the same, the windows held
// for their reset, and the earliest reset among the windows that failed.
// now is what a reset is measured from; a source nothing is known of is
// said once. model is the bead's model in the group, "" where none is.
// machine is whether something failed and all of it was the machine's.
func judge(now time.Time, limits []QuotaLimit, quota func(source string) Quota, model string) (failed, unknown, held []string, resets *time.Time, machine bool) {
	said := map[string]bool{}
	machineFailed, otherFailed := false, false
	// fail files a comparison that failed, and whose window it read: the
	// machine source's, asked for by name or being the group's provider.
	fail := func(l QuotaLimit, q Quota, note string) {
		failed = append(failed, note)
		if l.Source == "machine" || q.Provider == "machine" {
			machineFailed = true
		} else {
			otherFailed = true
		}
	}
	// cannotShown files a comparison that cannot be shown: a failure,
	// or unknown where the group holds all the same (no condition, or
	// an answer still on its way, Quota.Pending).
	cannotShown := func(l QuotaLimit, q Quota, note string) {
		if l.Implicit || q.Pending {
			unknown = append(unknown, note)
		} else {
			fail(l, q, note)
		}
	}
	for _, l := range limits {
		q := quota(l.Source)
		// With nothing known, the windows last known (Quota.LastKnown) are
		// all there is to read, as a fresh window is: they answer as one
		// does, and a comparison they do not answer cannot be shown.
		windows, lastKnown := q.Windows, q.Unknown != ""
		if lastKnown {
			windows = q.LastKnown
		}
		whose := "its provider's"
		if q.Provider != "" {
			whose = q.Provider + "'s"
		}
		seen := false
		for _, w := range windows {
			if l.Label != "" && w.Label != l.Label {
				continue
			}
			// The comparison no route wrote reads the windows every model
			// draws from, and the bead's own model's alone: a session
			// started into either stops on the limit at once. A window for
			// another model, or for one where none is known, is left out,
			// as before the choice knew the model. A condition that names
			// the window, or every window, asked for it.
			if l.Implicit && w.Model != "" && w.Model != model {
				continue
			}
			seen = true
			if w.UsedPercent == nil {
				cannotShown(l, q, fmt.Sprintf("%s report does not say how far the %s window is used", whose, w.Label))
				continue
			}
			under, want := l.Under, percent(l.Under)
			if l.Target {
				if w.TargetPercent == nil {
					cannotShown(l, q, fmt.Sprintf("%s report does not say the target of the %s window", whose, w.Label))
					continue
				}
				under = *w.TargetPercent + l.Margin
				want = "target " + percent(*w.TargetPercent) + "%" + marginText(l.Margin)
			}
			if *w.UsedPercent < under {
				continue
			}
			// A reset already past counts: the provider has not seen the window
			// open yet. One it does not say never does, since the time left is
			// then not known and the number decides.
			if l.Within > 0 && w.ResetsAt != nil {
				if left := w.ResetsAt.Sub(now); left <= l.Within {
					note := fmt.Sprintf("%s %s%% but %s", w.Label, percent(*w.UsedPercent), resetsIn(left))
					if lastKnown {
						note += " (last known)"
					}
					held = append(held, note)
					continue
				}
			}
			reason := fmt.Sprintf("%s %s window is %s%% used, the route asks under %s",
				whose, w.Label, percent(*w.UsedPercent), want)
			if lastKnown {
				reason += lastKnownNote(w, now)
			}
			fail(l, q, reason)
			if w.ResetsAt != nil && (resets == nil || w.ResetsAt.Before(*resets)) {
				resets = w.ResetsAt
			}
		}
		switch {
		case seen:
		case lastKnown:
			if !said[l.Source] {
				said[l.Source] = true
				cannotShown(l, q, q.Unknown)
			}
		default:
			// An answered report with no such window knows of no such
			// limit: the comparison holds, with nothing to say of it.
		}
	}
	return failed, unknown, held, resets, machineFailed && !otherFailed
}
