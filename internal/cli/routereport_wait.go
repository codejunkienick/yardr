package cli

import (
	"slices"
	"strings"
	"time"
)

// waitVisit is one bead's measured stay in one stage while the report
// adds up its ready-and-unclaimed time. A visit starts at creation in the
// stage or at the move into it and ends at the move out or the close; a
// claim with no visit start in the log (its entry aged out of retention)
// leaves no sample. open is the start of the running ready interval, nil
// while the bead is claimed, held or blocked. dead says the claimed
// session failed with no reclaim yet: the time since still accrues, but
// only a reclaim commits it (deadSnap is what the total was at the
// failure), because a failed event may leave the session live, still
// working towards the move out.
type waitVisit struct {
	inVisit  bool
	has      bool
	dur      time.Duration
	open     *time.Time
	claimed  bool
	session  string
	dead     bool
	deadSnap time.Duration
}

// waitTracker adds up, per bead and stage, the time the bead was ready
// and unclaimed: from entering the stage, from its last blocker closing,
// from unheld, and from the end of a session that left it in the stage,
// until claimed, held, or a new blocker. Blocked time comes from the
// dependency gate's own reblocked/unblocked events, which the store logs
// on every flip (a blocker closing, reopening or moving, an until edge
// releasing, an edge added or removed, a move into a holding stage), and
// so holds across visits: a bead blocked in one stage is still blocked
// when it moves, unless the move logs the opening. Held is likewise the
// bead's, not the visit's. Only counted stages are tracked; intervals
// clip to since, so --since reads the window's share of a longer wait.
type waitTracker struct {
	stages  map[string]bool
	since   time.Time
	current map[string]string     // bead -> stage, including stages outside the report
	visits  map[string]*waitVisit // bead \x00 stage
	held    map[string]bool       // bead, across its visits
	blocked map[string]bool       // bead, across its visits
}

func newWaitTracker(stages map[string]bool, since time.Time) *waitTracker {
	return &waitTracker{stages: stages, since: since, current: map[string]string{}, visits: map[string]*waitVisit{}, held: map[string]bool{}, blocked: map[string]bool{}}
}

func (t *waitTracker) visit(bead, stage string) *waitVisit {
	v := t.visits[bead+"\x00"+stage]
	if v == nil {
		v = &waitVisit{}
		t.visits[bead+"\x00"+stage] = v
	}
	return v
}

// close ends v's running ready interval at at, counting the part at or
// after since.
func (t *waitTracker) close(v *waitVisit, at time.Time) {
	if v.open == nil {
		return
	}
	start := *v.open
	v.open = nil
	if start.Before(t.since) {
		start = t.since
	}
	if at.After(start) {
		v.dur += at.Sub(start)
	}
}

// open starts v's ready interval at at, unless the bead is claimed, held
// or blocked.
func (t *waitTracker) open(bead string, v *waitVisit, at time.Time) {
	if !v.inVisit || v.claimed || t.held[bead] || t.blocked[bead] || v.open != nil {
		return
	}
	v.open = &at
}

// end closes v's visit at at: a move out or the close. Time since an
// unreclaimed failure is dropped with it: the session may have kept
// working to the move, so only a reclaim proves the gap was a wait.
func (t *waitTracker) end(v *waitVisit, at time.Time) {
	t.close(v, at)
	if v.dead {
		v.dur, v.dead = v.deadSnap, false
	}
	v.inVisit, v.claimed, v.session = false, false, ""
}

// enter starts bead's visit in stage at at: created or moved there.
func (t *waitTracker) enter(bead, stage string, at time.Time) {
	t.current[bead] = stage
	if !t.stages[stage] {
		return
	}
	v := t.visit(bead, stage)
	if v.inVisit {
		t.end(v, at)
	}
	v.inVisit, v.has = true, true
	t.open(bead, v, at)
}

// durations is the measured wait per bead and stage: the total, and
// whether a visit start was seen, without which there is no sample.
func (t *waitTracker) durations() (map[string]time.Duration, map[string]bool) {
	dur, has := map[string]time.Duration{}, map[string]bool{}
	for k, v := range t.visits {
		if v.has {
			dur[k], has[k] = v.dur, true
		}
	}
	return dur, has
}

// waitClaim records bead's claim in stage with session at at: the wait
// ends, and a reclaim commits the time since the failure. A claim with
// no visit leaves nothing: with no start there is no sample.
func (t *waitTracker) waitClaim(bead, stage, session string, at time.Time) {
	if !t.stages[stage] {
		return
	}
	v := t.visit(bead, stage)
	if !v.inVisit {
		return
	}
	t.close(v, at)
	v.dead = false
	v.claimed, v.session = true, session
}

// waitFailed records a failed session event for session at at: the
// session stops counting as working the bead, from the first such event,
// and the bead is ready again until the reclaim commits the gap or the
// visit ends and drops it.
func (t *waitTracker) waitFailed(bead, session string, at time.Time) {
	if session == "" {
		return
	}
	for k, v := range t.visits {
		b, _, _ := strings.Cut(k, "\x00")
		if b != bead || !v.claimed || v.session != session || v.dead {
			continue
		}
		v.dead, v.deadSnap = true, v.dur
		v.claimed, v.session = false, ""
		t.open(b, v, at)
	}
}

// waitVisitsOf applies f to bead's tracked visits, in stage order.
func (t *waitTracker) waitVisitsOf(bead string, f func(*waitVisit)) {
	var stages []string
	for k := range t.visits {
		if b, stage, _ := strings.Cut(k, "\x00"); b == bead {
			stages = append(stages, stage)
		}
	}
	slices.Sort(stages)
	for _, s := range stages {
		f(t.visits[bead+"\x00"+s])
	}
}
