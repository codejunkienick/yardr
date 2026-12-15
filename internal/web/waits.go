package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/eta"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
)

// Line is what waits for a person, and under it the line in numbers: the
// line page whole, and what the window's list and badge count from.
type Line struct {
	// As is the user the view acts as, "" when it does not act: an asked
	// row then answers with buttons, and no other row takes a write.
	As string `json:"as,omitempty"`
	// Waits are the open beads something stops: held, blocked on a prompt
	// or stranded. The one that began to wait last comes first.
	Waits []Waiting `json:"waits"`
	// Parked are the open beads nothing stops but that no agent will move:
	// their only reason is a stage of a manual group. In the same order.
	Parked []Waiting `json:"parked"`
	// Defaulting are the viewer's open asks that name a default and a time,
	// soonest first: no wait, since the yard takes the default if nobody does
	// (askdefault.go), so they stand in a group of their own, under the waits.
	// Defaulted are the asks the yard took by default in the last days, newest
	// first, which keep none of them silent.
	Defaulting []DefaultAsk `json:"defaulting"`
	Defaulted  []DefaultAsk `json:"defaulted"`
	// Aside are the viewer's asks put aside that have not come back, the one
	// that comes back first first: no wait either, and each is still theirs to
	// answer, at the card's own page (askaside.go).
	Aside []AsideAsk `json:"aside"`
	// Late are the open beads running past their usual time, the newest
	// change first. A late bead needs nothing yet, so they stand apart from
	// the waits and the rail's count: the overview's pages read them, for the
	// subline and the Running rows, and /line's list has a section of them.
	Late []LateRow `json:"late"`
	Open int       `json:"open"`
	// Working counts the beads an agent's or a command's session has
	// claimed; a manual group's claim is not work in progress.
	Working int `json:"working"`
	Held    int `json:"held"`
	// Sessions counts the sessions running: a manual group's claim is no
	// process and is not among them.
	Sessions int `json:"sessions"`
	// Stages are the stages that hold an open bead, summed over the depots, in
	// the order of their flows.
	Stages []StageCount `json:"stages"`
	Depots []LineDepot  `json:"depots"`
}

type LineDepot struct {
	Name string `json:"name"`
	Open int    `json:"open"`
}

// OpenDepots are the depots that hold an open bead: what the line shows,
// which prints no zero.
func (l Line) OpenDepots() []LineDepot {
	var out []LineDepot
	for _, d := range l.Depots {
		if d.Open > 0 {
			out = append(out, d)
		}
	}
	return out
}

// Waiting is one bead that waits for a person, with every reason it does.
type Waiting struct {
	Bead  string `json:"bead"`
	Title string `json:"title"`
	Depot string `json:"depot,omitempty"`
	Stage string `json:"stage"`
	// Since is when the bead last changed: about when it began to wait.
	Since time.Time `json:"since"`
	Why   []Reason  `json:"why"`
	// Topic is the bead's first topic label without its prefix ("web-view"
	// for "topic:web-view"), "" when it has none. The ask card's about line
	// names it; HTML-only.
	Topic string `json:"-"`
	// Revision is the bead's revision when the row was read, for the
	// forms that answer its asks: a write from another revision is
	// refused. HTML-only: the JSON carries why, and the socket's Bead
	// carries the revision.
	Revision string `json:"-"`
	// As is the user the view acts as, "" when it does not act: the row's
	// asks then answer with buttons. HTML-only, as the revision is.
	As string `json:"-"`
	// site is where the row's cards stand, for the ask partial: the yard
	// and who the viewing user may write to. Set where a row carries an
	// ask.
	site cardSite
}

// Reason is one cause a bead waits for a person.
type Reason struct {
	// Kind is held, blocked, stranded, manual or ask. A bead whose reasons
	// are all manual is parked; an ask waits in the same list, one row per
	// bead whatever the reasons.
	Kind string `json:"kind"`
	// Text says it in the yard's words: "waits for decisions in decide",
	// or the ask's question.
	Text string `json:"text"`
	// Note is what was said with it: the reason a hold was given, or an
	// ask's context lines.
	Note string `json:"note,omitempty"`
	// Answered is set on a manual reason when the viewer is a member of
	// the group with another member left, and has answered, declined or
	// put aside an ask to them on the bead (store.PartIn): their answer is
	// in, and the text names who moves it next. An ask taken back is no
	// answer. Home leaves such a bead out of its count; HTML-only: the
	// JSON carries the text.
	Answered bool `json:"-"`
	// Recommend is an ask's recommended option's number, 0 when the ask
	// recommends nothing. HTML-only: the JSON carries the question and
	// the context.
	Recommend int `json:"-"`
	// RecommendWhy is why the ask recommends it, folded to one line, ""
	// when it says nothing or recommends nothing: what the card names
	// under the option. HTML-only, as the recommendation is.
	RecommendWhy string `json:"-"`
	// Several is whether the ask takes one or more picks, and Recommended
	// every recommended option when there are two or more. HTML-only, as the
	// recommendation is.
	Several     bool  `json:"-"`
	Recommended []int `json:"-"`
	// Default are the options the yard takes where nobody answers by By, and By
	// that time, as the queue's row says them (store.DefaultAsked); both absent
	// on an ask that names none and on one the yard no longer takes. HTML-only,
	// as the recommendation is: waits sets such an ask apart from the rest, in a
	// group of its own (splitDefaulting).
	Default []int      `json:"-"`
	By      *time.Time `json:"-"`
	// Files are an ask's context files as refs; an option's own is on the
	// option. HTML-only, as the recommendation is.
	Files []store.BlobRef `json:"-"`
	// Context is an ask's context lines, each folded to one line, whole:
	// what the ask's detail shows, where Note joins and shortens them
	// for the JSON. Nil on any other reason. HTML-only, as the
	// recommendation is.
	Context []string `json:"-"`
	// Ask is the ask's seq on its bead, 0 when the reason is no ask: what
	// an answer names. Asker is who asked, Since when, To who must
	// answer. Options are the ask's options in order, none for an ask
	// that wants words, a secret or a command's approval. SecretLine is
	// what a secret ask asks for, in the yard's words, "" otherwise, and
	// SecretReach what its value reaches, in the yard's short lines;
	// RunCommand the command a run ask proposes, whole, "" otherwise,
	// with the yard's sentences for what it does, the command that takes
	// it back and who may run it. HTML-only, as the recommendation is:
	// the card shows them as the bead's page does.
	Ask         uint64            `json:"-"`
	Asker       string            `json:"-"`
	Since       time.Time         `json:"-"`
	To          string            `json:"-"`
	Options     []store.AskOption `json:"-"`
	SecretLine  string            `json:"-"`
	SecretLogin []string          `json:"-"`
	SecretReach []string          `json:"-"`
	IsRun       bool              `json:"-"`
	Says        []string          `json:"-"` // a run ask's annotations, apart from Context
	RunCommand  string            `json:"-"`
	RunDesc     string            `json:"-"`
	RunDoes     []string          `json:"-"`
	RunBack     string            `json:"-"`
	RunBackBy   string            `json:"-"`
	// RunAsk are the names a run card's approval gives values for in the
	// clear: the fields the card carries beside its approval, so a card
	// that asks for them is not approved without them. HTML-only, as the
	// options are.
	RunAsk []string `json:"-"`
	// Follows are the card's follow-ons, as the queue's row carries them.
	// HTML-only, as the options are.
	Follows []store.FollowAsked `json:"-"`
	// Weight is the card's weight, each class with the yard's line, as
	// the yard weighed it when it wrote the card, absent on a routine
	// card; Identity is what a mapping ask maps, absent on any other
	// ask. HTML-only, as the options are: the row shows the weight and
	// offers no pick on a weighty mapping card, as the bead's page does.
	Weight   []store.AskWeight  `json:"-"`
	Identity *store.AskIdentity `json:"-"`
	// ShowsCode is a code card's, and LoginCode the code the yard holds in
	// memory for it, "" once it holds none (openAsks): neither is in JSON.
	ShowsCode bool   `json:"-"`
	LoginCode string `json:"-"`
	// Own is whether the run card is the asked user's own card — their
	// own device pairing or their own user key — set where the run's
	// argv and the ask's To are at hand (askReason), never read from
	// the command string the row carries. A member's row approves such
	// a card as the bead's page does; any other weighty row of theirs
	// keeps the no-gate line. HTML-only, as the weight is.
	Own bool `json:"-"`
}

// Reasons are why the bead waits, in one line.
func (w Waiting) Reasons() string {
	var out []string
	for _, r := range w.Why {
		out = append(out, r.Text)
	}
	return strings.Join(out, " · ")
}

// HasAsk reports whether the bead carries an open ask to the operator.
func (w Waiting) HasAsk() bool {
	return slices.ContainsFunc(w.Why, func(r Reason) bool { return r.Kind == "ask" })
}

// FirstAsk is the oldest open ask's reason: the question a wait's row shows
// and the one the overview's card puts to the person. Nil when the bead
// carries no ask.
func (w Waiting) FirstAsk() *Reason {
	for i := range w.Why {
		if w.Why[i].Kind == "ask" {
			return &w.Why[i]
		}
	}
	return nil
}

// Fault reports whether the bead waits on something gone wrong (a hold, a
// prompt nobody answers, a stage its flow lacks) and not a stage that is a
// person's by design or a question put to them: what the list draws in red and
// the overview's subline counts as held.
func (w Waiting) Fault() bool {
	return slices.ContainsFunc(w.Why, func(r Reason) bool { return r.Alarm() })
}

// AnsweredOnly reports whether the bead waits on nothing but manual stages
// the viewer has answered: every reason is an answered manual wait. Home
// leaves such a bead out of its count; /line still parks it, with the row
// that says whose move it is now.
func (w Waiting) AnsweredOnly() bool {
	if len(w.Why) == 0 {
		return false
	}
	for _, r := range w.Why {
		if r.Kind != "manual" || !r.Answered {
			return false
		}
	}
	return true
}

// Age is how long the bead has waited, about: since its last change.
func (w Waiting) Age() string { return age(time.Since(w.Since)) }

// LateRow is one bead running past its usual time: /line's list has it in
// a section of its own, apart from the waits, since it needs nothing yet.
type LateRow struct {
	Bead  string `json:"bead"`
	Title string `json:"title"`
	Depot string `json:"depot,omitempty"`
	Stage string `json:"stage"`
	// Since is when the bead last changed: about when it began to wait.
	Since time.Time `json:"since"`
	// ETA and Late are the bead's estimate; Late is always set, ETA
	// absent when there is nothing to say beyond the mark.
	ETA  *eta.ETA  `json:"eta,omitempty"`
	Late *eta.Late `json:"late,omitempty"`
}

// Alarm reports whether the reason is something gone wrong (a hold, a
// prompt nobody answers, a stage the bead's flow lacks) and not a stage that is
// a person's by design or a question put to them.
func (r Reason) Alarm() bool { return r.Kind == "held" || r.Kind == "blocked" || r.Kind == "stranded" }

// line reads what waits for a person and the line in numbers. ov is the
// overview when the handler has read it already, nil otherwise.
func (s *Server) line(ctx context.Context, ov *Home) (*Line, error) {
	if ov == nil {
		var err error
		if ov, err = s.overview(ctx, nil); err != nil {
			return nil, err
		}
	}
	l := &Line{As: s.acting(ctx), Defaulting: []DefaultAsk{}, Defaulted: []DefaultAsk{}, Aside: []AsideAsk{}, Late: []LateRow{}, Stages: []StageCount{}, Depots: []LineDepot{}}
	add := func(counts []StageCount) {
		for _, c := range counts {
			if c.Open == 0 {
				continue
			}
			if i := slices.IndexFunc(l.Stages, func(sc StageCount) bool { return sc.Stage == c.Stage }); i >= 0 {
				l.Stages[i].Open += c.Open
			} else {
				l.Stages = append(l.Stages, c)
			}
		}
	}
	for _, r := range ov.Depots {
		l.Open += r.Open
		l.Working += r.Working
		l.Held += r.Held
		l.Depots = append(l.Depots, LineDepot{Name: r.Name, Open: r.Open})
		for _, f := range r.Flows {
			add(f.Stages)
		}
		add(r.Elsewhere)
	}
	for _, sess := range ov.yard.sessions {
		if !isManual(sess) {
			l.Sessions++
		}
	}
	var err error
	if err = s.waits(ctx, ov.yard, l); err != nil {
		return nil, err
	}
	return l, nil
}

// waits lists the open beads that wait for a person: held, in a session
// that is blocked on a prompt, stranded in a stage their flow lacks, or in
// a stage routed to a manual group. Those with no reason but the last are
// parked, and listed apart: nothing went wrong with them. An open ask that
// names a default is none of the reasons: it stands in the line's Defaulting,
// and the asks the yard took in the last days in its Defaulted. An ask put
// aside is none either, and stands in the line's Aside until it comes back.
func (s *Server) waits(ctx context.Context, y *yard, l *Line) error {
	groups, err := s.st.Groups(ctx)
	if err != nil {
		return err
	}
	manual := map[string]store.Group{}
	byName := make(map[string]store.Group, len(groups))
	for _, g := range groups {
		byName[g.Name] = g
		if g.Runner == "manual" {
			manual[g.Name] = g
		}
	}
	routes, err := s.st.Routes(ctx)
	if err != nil {
		return err
	}
	store.SortRoutes(routes)
	settings, err := s.st.Settings(ctx)
	if err != nil {
		return err
	}
	operator := settings[store.OperatorSetting]
	// A depot whose repository cannot be read must not take the line, and
	// with it every page, down: its beads are then not known to be stranded.
	stranded, err := s.st.Stranded(ctx, "")
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		s.log.Error("web: stranded beads", "err", err)
	}
	lacking := map[string]string{}
	for _, sb := range stranded {
		lacking[sb.Bead] = sb.Flow
	}
	// The sessions that can wait on a prompt, by bead. A manual group's
	// claim is none of them: nothing runs in it, so nothing asks, and a
	// yard's parked beads are each claimed by one. Asking a bead's events
	// for each would cost a read of the store per parked bead.
	agents := map[string][]store.Session{}
	for _, sess := range y.sessions {
		if !isManual(sess) {
			agents[sess.Bead] = append(agents[sess.Bead], sess)
		}
	}
	open, tookPart, knowledge, defaulted, aside, err := s.openAsks(ctx, y)
	if err != nil {
		return err
	}
	// An ask that names a default is no wait: the yard takes it if nobody does.
	// The bead's own reasons stand without it, but it is still an ask the
	// viewer has open, which the answered row below reads.
	asks, quiet := splitDefaulting(open)
	// The viewer openAsks read: the user the request acts as, else the
	// operator, as there.
	viewer := s.acting(ctx)
	if viewer == "" {
		viewer = operator
	}
	// The latest redirect of each bead a round limit has sent on, from the
	// log's index by kind: one read however many beads wait, where reading
	// each parked bead's events would cost one apiece. A redirect older than
	// the newest redirectEvents is not found, and its bead says nothing of it.
	redirects := map[string]store.Event{}
	if evs, err := s.st.EventsOfKind(ctx, store.RoundsReached, redirectEvents); err != nil {
		if ctx.Err() != nil {
			return err
		}
		s.log.Error("web: rounds reached", "err", err)
	} else {
		for _, e := range evs { // oldest first, so the latest of a bead wins
			if e.Bead != nil {
				redirects[*e.Bead] = e
			}
		}
	}
	rd := s.newReader(nil, s.isOperator(ctx))
	waits, parked, defaulting := []Waiting{}, []Waiting{}, []DefaultAsk{}
	for _, b := range y.beads {
		for _, r := range quiet[b.ID] {
			defaulting = append(defaulting, defaultingAsk(b, r))
		}
		var why []Reason
		if b.Hold {
			why = append(why, rd.held(ctx, b.ID))
		}
		for _, sess := range agents[b.ID] {
			if rd.blocked(ctx, sess) {
				why = append(why, Reason{Kind: "blocked", Text: "its session waits on a prompt: " + sessionName(sess)})
			}
		}
		if flow, ok := lacking[b.ID]; ok {
			why = append(why, Reason{Kind: "stranded",
				Text: fmt.Sprintf("stranded in %s, a stage flow %s lacks", b.Stage, flow)})
		}
		// The group working the bead, else the one its stage is routed to: a
		// manual group at its limit leaves beads waiting unclaimed.
		group := ""
		if b.Group != nil {
			group = *b.Group
		} else if r := store.MatchRoute(routes, b, operator, byName); r != nil {
			group = r.Worker()
		}
		if g, ok := manual[group]; ok {
			text := "waits for " + g.Name
			if len(g.Members) > 0 {
				text += " (" + strings.Join(g.Members, ", ") + ")"
			}
			text += " in " + b.Stage
			// The viewer took part in an ask to them on the bead (answered,
			// declined or put it aside: not one taken back, which is nobody's
			// answer) and has none open, and is a member with another member
			// left: their answer is in, and the row names who moves it next.
			// With no other member to name, a sole member still moves it
			// themselves, and anyone else's row is unchanged. Waiting asks the
			// same of the store, so that the call counts the same beads.
			answered := false
			if len(open[b.ID]) == 0 && store.PartIn(g, viewer, tookPart[b.ID]) {
				others := slices.DeleteFunc(slices.Clone(g.Members), func(m string) bool { return m == viewer })
				text, answered = "you answered; waits for "+g.Name+" ("+strings.Join(others, ", ")+") in "+b.Stage, true
			}
			why = append(why, Reason{Kind: "manual", Text: text, Answered: answered})
			// A stage a round limit sent the bead to says so beside the wait,
			// as a line of the same wait: the bead stays parked as any bead
			// in that stage is.
			if sent := rd.sentOn(ctx, b, redirects); sent != "" {
				why = append(why, Reason{Kind: "manual", Text: sent, Answered: answered})
			}
		}
		// An open ask to the acting user waits with the rest, fault first:
		// a bead that both waits and is asked stands once.
		why = append(why, asks[b.ID]...)
		if len(why) == 0 {
			continue
		}
		w := Waiting{Bead: b.ID, Title: b.Title, Stage: b.Stage, Since: b.UpdatedAt, Why: why, Revision: b.Revision, As: s.acting(ctx)}
		if b.Depot != nil {
			w.Depot = *b.Depot
		}
		w.Topic = beadTopic(b.Labels)
		if !slices.ContainsFunc(why, func(r Reason) bool { return r.Kind != "manual" }) {
			parked = append(parked, w)
			continue
		}
		waits = append(waits, w)
	}
	// A journal waits on its asks alone: it is no work, so it is held,
	// routed and stranded by nothing. Its asks may have ended since the
	// queue was read. A default ask there is still listed, apart from the
	// waits, as it is for a work bead.
	for _, k := range knowledge {
		for _, r := range quiet[k.bead.ID] {
			defaulting = append(defaulting, defaultingAsk(k.bead, r))
		}
		if len(asks[k.bead.ID]) == 0 {
			continue
		}
		waits = append(waits, Waiting{Bead: k.bead.ID, Title: k.bead.Title, Stage: k.bead.Stage, Since: k.since,
			Why: asks[k.bead.ID], Revision: k.bead.Revision, As: s.acting(ctx)})
	}
	latest := func(a, b Waiting) int { return b.Since.Compare(a.Since) }
	slices.SortStableFunc(waits, latest)
	slices.SortStableFunc(parked, latest)
	// Where a row carries an ask, its cards stand with the yard and who
	// the viewing user may write to; a row without one needs neither.
	asked := slices.ContainsFunc(waits, Waiting.HasAsk) || slices.ContainsFunc(parked, Waiting.HasAsk)
	if asked {
		site, err := s.cardSite(ctx)
		if err != nil {
			return err
		}
		for i := range waits {
			waits[i].site = site
		}
		for i := range parked {
			parked[i].site = site
		}
	}
	sortDefaulting(defaulting)
	l.Waits, l.Parked, l.Defaulting = waits, parked, defaulting
	l.Defaulted = defaultedAsks(defaulted, time.Now())
	l.Aside = asideAsks(aside)
	return nil
}

// knowledgeWait is an open journal or memory that holds an open ask to the
// viewer, with since when it waits: its oldest open ask's time, not its own
// last change, which a journal makes with every entry its crew member writes.
type knowledgeWait struct {
	bead  store.Bead
	since time.Time
}

// openAsks reads the open asks on the yard's open beads, oldest first per
// bead: the queue UserAsks keeps, joined to the rows the waits join. A
// request that acts reads the user it acts as — in JWT mode the request's
// verified user, so each visitor sees only their own asks; one that does
// not reads the operator. A question from another yard (bead@peer) stands
// in no row: it has no bead here and no stage for a lamp. A yard that
// names no one to read, or whose queue cannot be read, waits without asks,
// as a depot whose beads cannot be told stranded does.
//
// Beside them it answers the open beads carrying an ask to the same viewer
// that they took part in — answered, declined or put aside, not taken back,
// which is nobody's answer (DecidedAsk.TookPart) — from the same queue, so
// the manual row says whose answer is in at no new store read.
//
// And the open journals and memories that hold an open ask, which the yard
// view lists none of (they are no work): the yard asks the operator how to
// log a harness in on the journal of the crew member whose harness is not
// logged in, and that ask waits like any other.
//
// And the asks the yard took by default (DecidedAsk.ByDefault), on closed beads
// too, newest decision first, for the line's group of them (defaultedAsks); and
// the asks the person put aside that have not come back, for theirs (asideAsks).
func (s *Server) openAsks(ctx context.Context, y *yard) (map[string][]Reason, map[string]bool, []knowledgeWait, []store.DecidedAsk, []store.DecidedAsk, error) {
	out := map[string][]Reason{}
	tookPart := map[string]bool{}
	op := s.acting(ctx)
	if op == "" {
		all, err := s.st.Settings(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, nil, nil, nil, err
			}
			s.log.Error("web: settings for asks", "err", err)
			return out, tookPart, nil, nil, nil, nil
		}
		op = all[store.OperatorSetting]
		if op == "" {
			return out, tookPart, nil, nil, nil, nil
		}
	}
	q, err := s.st.UserAsks(ctx, op, op, s.acting(ctx))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, nil, nil, nil, err
		}
		s.log.Error("web: user asks", "err", err)
		return out, tookPart, nil, nil, nil, nil
	}
	// The queue holds closed beads too; only the open ones wait.
	open := map[string]bool{}
	for _, b := range y.beads {
		open[b.ID] = true
	}
	// An open ask on a bead the yard view does not hold is on a closed bead
	// or on a journal or memory; the queue is oldest first, so the first of
	// a journal's is the one it waits since.
	var knowledge []knowledgeWait
	read := map[string]bool{}
	byBead := map[string][]store.OpenAsk{}
	for _, o := range q.Open {
		if strings.Contains(o.Bead, "@") {
			continue
		}
		if !open[o.Bead] && !read[o.Bead] {
			read[o.Bead] = true
			b, err := s.st.GetBead(ctx, o.Bead)
			if err != nil {
				if ctx.Err() != nil {
					return nil, nil, nil, nil, nil, err
				}
				s.log.Error("web: bead of an ask", "bead", o.Bead, "err", err)
				continue
			}
			if b.Status == "open" && store.NotWork[b.Type] {
				open[b.ID] = true
				knowledge = append(knowledge, knowledgeWait{bead: *b, since: o.Since})
			}
		}
		if !open[o.Bead] {
			continue
		}
		byBead[o.Bead] = append(byBead[o.Bead], o)
	}
	var defaulted, aside []store.DecidedAsk
	for _, d := range q.Decided {
		if strings.Contains(d.Bead, "@") {
			continue
		}
		if d.ByDefault && d.State == store.AskAnswered.String() {
			defaulted = append(defaulted, d)
		}
		if d.State == store.AskAside.String() {
			aside = append(aside, d)
		}
		if open[d.Bead] && d.TookPart() {
			tookPart[d.Bead] = true
		}
	}
	operator := s.isOperator(ctx)
	now := time.Now()
	for id, opens := range byBead {
		notes, err := s.st.Notes(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, nil, nil, nil, err
			}
			s.log.Error("web: bead notes for asks", "bead", id, "err", err)
			continue
		}
		resolved := map[uint64]store.ResolvedAsk{}
		for _, r := range store.ResolveAsks(notes, now) {
			resolved[r.Note.Seq] = r
		}
		for _, o := range opens {
			r, ok := resolved[o.Ask]
			if !ok || r.AskErr != nil || r.Ask.To != op || r.State != store.AskOpen {
				continue
			}
			reason := askReason(r, operator)
			// The default is the queue row's, which says it only while the yard
			// will take it: an ask whose default was dropped is a plain wait.
			reason.Default, reason.By = o.Default, o.DefaultAt
			// The card's weight and its follow-ons are the queue row's, which
			// weighs the card with them.
			reason.Weight, reason.Follows = o.Weight, o.Follows
			if !operator {
				reason.Weight = rpc.WithoutWeightWords(o.Run, o.Follows, o.Weight)
			}
			// The code is read as the viewer, never as the operator the
			// list falls back to for a view that acts as nobody.
			if reason.ShowsCode {
				if shown, err := s.st.LoginCode(ctx, id, r.Note.Seq, s.acting(ctx)); err == nil {
					reason.LoginCode = shown.Code
				}
			}
			out[id] = append(out[id], reason)
		}
	}
	return out, tookPart, knowledge, defaulted, aside, nil
}

// askReason is one open ask as a wait: the question in one line, its
// context lines as the note and whole, and what the card shows. The row
// keeps one line, so the question folds to it, as letters only, and a
// context line folds to the line it is; the note's breaks are then only
// between genuine lines. The card shows the lines whole, with the options
// and the recommendation under its own row. An ask with no options wants
// words, a secret ask says what it asks for, and a run ask shows the
// command its approval runs, whole, with the yard's sentences for what it
// does, the take-back and who may run it, as the bead's page does. The
// row shows the card's weight beside the question, so the yard's mark goes
// from the question where it carries it, as on the card: a line starting
// with the mark is the yard's.
func askReason(r store.ResolvedAsk, operator bool) Reason {
	context := make([]string, len(r.Context()))
	for i, line := range r.Context() {
		context[i] = store.OneLine(line)
	}
	out := Reason{Kind: "ask", Text: store.WithoutWeightMark(store.OneLine(r.Ask.Question)), Note: short(strings.Join(context, "\n")),
		Context: context, Ask: r.Note.Seq, Asker: r.Note.Author, Since: r.Note.At, To: r.Ask.To,
		Options: r.Ask.Options, Weight: r.Ask.Weight, Identity: r.Ask.Identity, ShowsCode: r.Ask.ShowsCode,
		Several: r.Ask.Several, Recommended: r.Ask.Recommended, Files: r.Ask.Files}
	switch {
	case r.Ask.Run != nil:
		out.IsRun = true
		// The card heads its context with the asker's name, and an annotation names its own author.
		out.Context, out.Says = context[:len(r.Ask.Context)], context[len(r.Ask.Context):]
		// The asked user's own card, from the argv at hand: their own
		// pairing (argv's user is the asked user) or their own user key.
		argv := r.Ask.Run.Argv
		out.Own = (store.IsDevicePairRun(argv) && argv[3] == r.Ask.To) ||
			(store.IsUserKeyRun(argv) && argv[2] == r.Ask.To)
		run := &store.RunAsked{
			Argv:        r.Ask.Run.Argv,
			General:     r.Ask.Run.General,
			Command:     r.Ask.Run.Command(),
			Description: r.Ask.Run.Description,
			Does:        r.Ask.Run.Does,
			Back:        r.Ask.Run.Back,
			BackBy:      r.Ask.Run.BackBy,
			Ask:         r.Ask.Run.Ask,
		}
		if !operator {
			run, _ = rpc.WithoutRunWords(run, nil)
		}
		// The yard's own, and never shortened: the command as it would run.
		out.RunCommand = run.Command
		out.RunDesc = run.Description
		out.RunDoes = run.Does
		out.RunBack = run.Back
		out.RunBackBy = run.BackBy
		out.RunAsk = run.Ask
	case r.Ask.Secret != nil:
		// The yard's line, never the asker's words: what is asked for.
		out.SecretLine, out.SecretLogin, out.SecretReach = r.Ask.Secret.Line(agents.Catalogue()), r.Ask.Secret.LoginLines(), r.Ask.Secret.Reach()
	}
	if r.Ask.Recommend >= 1 && r.Ask.Recommend <= len(r.Ask.Options) {
		out.Recommend = r.Ask.Recommend
		out.RecommendWhy = store.OneLine(r.Ask.Why)
	}
	return out
}

// held says why a bead is held: who held it, and the note they left right
// before (`yardr bead note ... && yardr bead hold`), as the feed shows it.
// When the bead's events hold a gave_up for that hold, the reason names the
// give-up instead: "held" alone hides the fault the person must fix.
func (r *reader) held(ctx context.Context, bead string) Reason {
	out := Reason{Kind: "held", Text: "held"}
	evs := r.eventsOf(ctx, bead)
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind == "held" {
			out.Text, out.Note = "held by "+evs[i].Actor, short(r.said(ctx, evs[i]))
			break
		}
	}
	if g := r.gaveUpAfter(ctx, bead); g != nil {
		out.Text = gaveUpText(*g)
	}
	return out
}

// gaveUpAfter is the gave_up event after the bead's last held, if one stands
// there: the dispatcher holds first, then logs it. A hold lifted and given
// again is plain, whatever an earlier hold gave up.
func (r *reader) gaveUpAfter(ctx context.Context, bead string) *store.Event {
	evs := r.eventsOf(ctx, bead)
	last := -1
	for i, e := range evs {
		if e.Kind == "held" {
			last = i
		}
	}
	if last < 0 {
		return nil
	}
	for i := last + 1; i < len(evs); i++ {
		if evs[i].Kind == "gave_up" {
			return &evs[i]
		}
	}
	return nil
}

// gaveUpText says a gave_up event in the yard's words: "gave up after 3
// failures in new". A hand-logged event may lack the count or the stage,
// and is then said with what it has.
func gaveUpText(e store.Event) string {
	out := "gave up"
	if n, ok := number(e.Data["failures"]); ok {
		out += fmt.Sprintf(" after %d failure", n)
		if n != 1 {
			out += "s"
		}
	}
	if stage, _ := e.Data["stage"].(string); stage != "" {
		out += " in " + stage
	}
	return out
}

// redirectEvents bounds the rounds_reached events waits reads to find which
// beads stand where a round limit sent them.
const redirectEvents = 200

// sentOn says why b stands in the stage a round limit sent it to, from the
// rounds_reached event of that redirect (redirects, the latest of each bead):
// "sent to decide after 3 rounds back to new (changes from review)". It is ""
// unless the redirect was the bead's last move: a bead moved on since, or
// come to the stage another way, stands there for no limit's sake. The bead's
// events are read only for a bead a redirect named this stage for.
func (r *reader) sentOn(ctx context.Context, b store.Bead, redirects map[string]store.Event) string {
	e, ok := redirects[b.ID]
	if !ok || e.Data["then"] != b.Stage {
		return ""
	}
	evs := r.eventsOf(ctx, b.ID)
	for i := len(evs) - 1; i >= 0; i-- {
		switch {
		case evs[i].Seq == e.Seq:
			return sentOnText(e)
		case evs[i].Kind == "advanced" || evs[i].Kind == "reopened":
			return ""
		}
	}
	return ""
}

// sentOnText says a rounds_reached event in the yard's words. A field the
// event lacks is left out of the sentence, as gaveUpText does.
func sentOnText(e store.Event) string {
	str := func(k string) string { s, _ := e.Data[k].(string); return s }
	out := "sent to " + str("then")
	if n, ok := number(e.Data["rounds"]); ok {
		out += fmt.Sprintf(" after %d round", n)
		if n != 1 {
			out += "s"
		}
		out += " back to " + str("to")
	}
	if outcome, stage := str("outcome"), str("stage"); outcome != "" && stage != "" {
		out += " (" + outcome + " from " + stage + ")"
	}
	return out
}

// blocked reports whether a session waits on a permission prompt or a
// question: the dispatcher's last word on it is session_blocked. The yard
// keeps that nowhere but in the bead's events.
func (r *reader) blocked(ctx context.Context, sess store.Session) bool {
	evs := r.eventsOf(ctx, sess.Bead)
	for i := len(evs) - 1; i >= 0; i-- {
		if k := evs[i].Kind; (k == "session_blocked" || k == "session_unblocked") && evs[i].Data["session"] == sess.ID {
			return k == "session_blocked"
		}
	}
	return false
}

// sessionName is what a person looks for to find a session: the agent's
// name in its runner when there is one, else the session's id.
func sessionName(sess store.Session) string {
	if agent, _ := sess.Handle["agent"].(string); agent != "" {
		return agent
	}
	return sess.ID
}

// handleLine is /line: the overview as its stage, which is the home page's,
// and the line in numbers as its JSON. Decide's list adds the beads running
// late in a section of their own (list.go). It reads itself again at every
// event, where home follows its feed in fragments.
func (s *Server) handleLine(w http.ResponseWriter, r *http.Request) {
	ov, l, err := s.readHome(r.Context(), 0, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.respond(w, r, Page{Template: "overview", Kind: "overview", Title: "Line", Data: l, line: l, ov: ov, head: ov.Feed.Head, live: liveStage})
}

// lateRows lists the open beads running past their usual time, the newest
// change first. Their estimates come from one shared queue snapshot.
func (s *Server) lateRows(ctx context.Context, y *yard) ([]LateRow, error) {
	out := []LateRow{}
	var ids []string
	for i := range y.beads {
		ids = append(ids, y.beads[i].ID)
	}
	ests, err := s.estimates(ctx, s.st, ids, time.Now())
	if err != nil {
		return nil, err
	}
	for i := range y.beads {
		b := &y.beads[i]
		est := ests[b.ID]
		if est == nil || est.Late == nil {
			continue
		}
		row := LateRow{Bead: b.ID, Title: b.Title, Stage: b.Stage, Since: b.UpdatedAt,
			ETA: est.ETA, Late: est.Late}
		if b.Depot != nil {
			row.Depot = *b.Depot
		}
		out = append(out, row)
	}
	slices.SortStableFunc(out, func(a, b LateRow) int { return b.Since.Compare(a.Since) })
	return out, nil
}

// beadTopic is the first of labels that names a topic, without its prefix,
// "" for a bead with none: what a card away from its bead's page names it by.
func beadTopic(labels []string) string {
	for _, l := range labels {
		if topic, ok := strings.CutPrefix(l, "topic:"); ok {
			return topic
		}
	}
	return ""
}
