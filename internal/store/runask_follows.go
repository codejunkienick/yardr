package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// MaxFollows is the most follow-ons one lead, or one option of it, carries.
// Every command on a card is shown whole on a phone and read aloud by voice
// clients, and five still fit one screen and one hearing.
const MaxFollows = 5

// AskFollows names the lead ask and, for a pick, the option that runs it.
type AskFollows struct {
	Lead   uint64 `json:"lead"`
	Option int    `json:"option,omitempty"`
}

// FollowAsked is one follow-on as a client shows it, with its command and weight.
type FollowAsked struct {
	Ask     uint64      `json:"ask"`
	Option  int         `json:"option,omitempty"`
	Command string      `json:"command"`
	Argv    []string    `json:"argv"`
	Does    []string    `json:"does,omitempty"`
	Weight  []AskWeight `json:"weight,omitempty"`
}

// FollowsRan says what the card's commands did after the lead.
type FollowsRan struct {
	Ran     []AskApproved `json:"ran,omitempty"`
	Wait    []uint64      `json:"wait,omitempty"`
	Refused string        `json:"refused,omitempty"`
}

func following(r ResolvedAsk) *AskFollows {
	if r.AskErr != nil || r.Ask.Run == nil {
		return nil
	}
	return r.Ask.Run.Follows
}

func stands(r ResolvedAsk) bool { return r.State == AskOpen || r.State == AskAside }

func followsOf(asks []ResolvedAsk, lead ResolvedAsk) []ResolvedAsk {
	if !stands(lead) {
		return nil
	}
	var out []ResolvedAsk
	for _, r := range asks {
		if f := following(r); f != nil && f.Lead == lead.Note.Seq && r.Note.Bead == lead.Note.Bead && stands(r) {
			out = append(out, r)
		}
	}
	return out
}

func leadOf(r ResolvedAsk, asks []ResolvedAsk) *ResolvedAsk {
	f := following(r)
	if f == nil || !stands(r) {
		return nil
	}
	i := slices.IndexFunc(asks, func(a ResolvedAsk) bool { return a.Note.Seq == f.Lead && a.Note.Bead == r.Note.Bead })
	if i < 0 || !stands(asks[i]) {
		return nil
	}
	return &asks[i]
}

// Folded keeps one follow-on from appearing as a second card.
func Folded(r ResolvedAsk, asks []ResolvedAsk) bool { return leadOf(r, asks) != nil }

// FollowsAsked preserves the order clients show on a single card.
func FollowsAsked(r ResolvedAsk, asks []ResolvedAsk) []FollowAsked {
	var out []FollowAsked
	for _, f := range followsOf(asks, r) {
		run := f.Ask.Run
		out = append(out, FollowAsked{Ask: f.Note.Seq, Option: run.Follows.Option, Command: run.Command(), Argv: run.Argv, Does: run.Does, Weight: f.Ask.Weight})
	}
	return out
}

// CardWeight gives one approval gate to every command on the card.
func CardWeight(r ResolvedAsk, asks []ResolvedAsk) []AskWeight {
	out := r.Ask.Weight
	for _, f := range followsOf(asks, r) {
		for _, w := range f.Ask.Weight {
			if !slices.ContainsFunc(out, func(o AskWeight) bool { return o.Class == w.Class }) {
				out = append(slices.Clip(out), w)
			}
		}
	}
	return out
}

func (w *wtx) askedFollowing(ctx context.Context, run AskRun, row *beadRow, to, actor string) (*AskRun, error) {
	follows := run.Follows
	run.Follows = nil
	if follows != nil && !(run.Shell && run.General != nil) {
		notes, err := beadNotes(w.Tx, row.UUID)
		if err != nil {
			return nil, err
		}
		if err := followsRefusal(row.ID, ResolveAsks(notes, now()), *follows, to); err != nil {
			return nil, err
		}
	}
	out, err := w.askedRun(ctx, run, to, actor)
	if err != nil || follows == nil || out.Shell { // a shell card follows nothing: one approval is one line
		return out, err
	}
	// A pairing's approval answers its code once, to the approver, and no
	// card draws what a follow-on's approval answers.
	if IsDevicePairRun(out.Argv) {
		return nil, fmt.Errorf("--follows %d: a device pairing is never a follow-on, since its code is shown only to whoever approves its own card: ask it alone", follows.Lead)
	}
	out.Follows = follows
	return out, nil
}

func followsRefusal(id string, asks []ResolvedAsk, f AskFollows, to string) error {
	i := slices.IndexFunc(asks, func(a ResolvedAsk) bool { return a.Note.Seq == f.Lead })
	if i < 0 {
		return fmt.Errorf("--follows %d: bead %s has no ask %d: a follow-on follows a card on its own bead", f.Lead, id, f.Lead)
	}
	lead := asks[i]
	if lead.AskErr != nil {
		return fmt.Errorf("--follows %d: %w", f.Lead, lead.AskErr)
	}
	a := lead.Ask
	switch {
	case !stands(lead):
		return fmt.Errorf("--follows %d: ask %d is %s: a follow-on follows a card that still waits for its answer", f.Lead, f.Lead, lead.State)
	case following(lead) != nil:
		return fmt.Errorf("--follows %d: ask %d follows ask %d itself: a follow-on follows the card's lead, --follows %d", f.Lead, f.Lead, a.Run.Follows.Lead, a.Run.Follows.Lead)
	case a.To != to:
		return fmt.Errorf("--follows %d: ask %d is for %s, and this one for %s: a follow-on is approved on its lead's card, by the one that card is for", f.Lead, f.Lead, a.To, to)
	case a.defaulted():
		return fmt.Errorf("--follows %d: ask %d names a default, and a default never runs a command", f.Lead, f.Lead)
	case a.Identity != nil:
		return fmt.Errorf("--follows %d: ask %d maps a sender, and its pick runs no command", f.Lead, f.Lead)
	case f.Option == 0 && a.Run == nil:
		return fmt.Errorf("--follows %d: ask %d proposes no command: name the option whose pick runs this one, --follows %d:<option>", f.Lead, f.Lead, f.Lead)
	case f.Option != 0 && a.Run != nil:
		return fmt.Errorf("--follows %d:%d: ask %d is a command and has no options: --follows %d", f.Lead, f.Option, f.Lead, f.Lead)
	case f.Option != 0 && (f.Option < 1 || f.Option > len(a.Options) || a.Options[f.Option-1].Label == YouDecide):
		return fmt.Errorf("--follows %d:%d: ask %d has no option %d whose pick could run a command", f.Lead, f.Option, f.Lead, f.Option)
	}
	n := 0
	for _, r := range followsOf(asks, lead) {
		if r.Ask.Run.Follows.Option == f.Option {
			n++
		}
	}
	if n >= MaxFollows {
		of := fmt.Sprintf("ask %d", f.Lead)
		if f.Option != 0 {
			of = fmt.Sprintf("option %d of ask %d", f.Option, f.Lead)
		}
		return fmt.Errorf("%s carries %d follow-ons already, the most one card takes: every command on a card is shown whole on a phone and read aloud by voice clients, "+
			"and %d still fit one screen and one hearing. More than that is a plan, which yardr line apply carries", of, n, MaxFollows)
	}
	return nil
}

// shownFollows keeps the approved count tied to the card version read.
func (s *Store) shownFollows(ctx context.Context, id string, seq uint64, actor string, weighed bool, shown int) ([]ResolvedAsk, error) {
	if strings.Contains(id, "@") {
		return nil, nil
	}
	var asks []ResolvedAsk
	err := s.read(func(tx *bolt.Tx) error {
		row, err := loadBead(tx, id)
		if err != nil {
			return err
		}
		who, err := paneAuthor(tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		if err := s.may(ctx, tx, who, ActSee, Object{Kind: KindBead, Name: row.ID}); err != nil {
			return fmt.Errorf("bead %s: %w", id, ErrNotFound)
		}
		notes, err := beadNotes(tx, row.UUID)
		if err != nil {
			return err
		}
		asks = resolveAsksIn(tx, row.UUID, notes, now())
		return nil
	})
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(asks, func(a ResolvedAsk) bool { return a.Note.Seq == seq })
	if i < 0 {
		return nil, nil
	}
	if lead := leadOf(asks[i], asks); lead != nil {
		return nil, fmt.Errorf("ask %d follows ask %d, which still waits: it is approved on that card, after the commands before it. %s", seq, lead.Note.Seq, nothingRan)
	}
	// shown is a count, so a follow-on ended and another filed would keep it:
	// a card that lost one while its lead stood is approved no more.
	if stands(asks[i]) && slices.ContainsFunc(asks, func(r ResolvedAsk) bool { f := following(r); return f != nil && f.Lead == seq && !stands(r) }) {
		return nil, fmt.Errorf("ask %d had a command taken off its card after it was filed, so what was shown may not be what would run. %s", seq, nothingRan)
	}
	follows := followsOf(asks, asks[i])
	switch n := len(follows); {
	case shown < n:
		return nil, fmt.Errorf("this card carries %d more commands that were not shown here; approve it where they are shown, or update this client", n-shown)
	case shown > n:
		return nil, fmt.Errorf("ask %d carries %d follow-on commands now, not the %d shown: read the card again: %w", seq, n, shown, ErrConflict)
	case n == 0:
		return nil, nil
	}
	if err := weighedRefusal(seq, CardWeight(asks[i], asks), weighed); err != nil {
		return nil, err
	}
	return follows, nil
}

// ApproveAsk holds a card's ordered commands to one approval.
func (s *Store) ApproveAsk(ctx context.Context, id string, seq uint64, actor string, weighed bool, values map[string]string, shown int) (*AskApproved, error) {
	unlock := s.lockFollowCard(id, seq)
	defer unlock()
	follows, err := s.shownFollows(ctx, id, seq, actor, weighed, shown)
	if err != nil {
		return nil, err
	}
	out, err := s.approveAlone(ctx, id, seq, actor, weighed, values)
	if err != nil || len(follows) == 0 {
		return out, err
	}
	out.Follows = s.runFollows(ctx, id, follows, actor, weighed)
	return out, nil
}

func (s *Store) runFollows(ctx context.Context, id string, follows []ResolvedAsk, actor string, weighed bool) *FollowsRan {
	ctx = context.WithValue(ctx, askTurnKey{}, answerExpect{})
	out := &FollowsRan{}
	for i, f := range follows {
		done, err := s.approveAlone(ctx, id, f.Note.Seq, actor, weighed, nil)
		if err != nil {
			out.Refused = err.Error()
			for _, w := range follows[i:] {
				out.Wait = append(out.Wait, w.Note.Seq)
			}
			break
		}
		out.Ran = append(out.Ran, *done)
	}
	return out
}

func (s *Store) answerShown(ctx context.Context, id string, ans Answer, actor string, expect answerExpect, weighed bool, shown int) error {
	picks := pickNumbers(ans)
	var follows []ResolvedAsk
	if len(picks) > 0 && !strings.Contains(id, "@") {
		unlock := s.lockFollowCard(id, ans.Ask)
		defer unlock()
		var err error
		if follows, err = s.shownFollows(ctx, id, ans.Ask, actor, weighed, shown); err != nil {
			return err
		}
	}
	if err := s.addAnswer(ctx, id, ans, actor, expect, weighed); err != nil {
		return err
	}
	var run []ResolvedAsk
	for _, f := range follows {
		if slices.Contains(picks, f.Ask.Run.Follows.Option) {
			run = append(run, f)
		}
	}
	if len(run) > 0 {
		s.runFollows(ctx, id, run, actor, weighed)
	}
	return nil
}

func (s *Store) writeAsk(ctx context.Context, id string, ask Ask, add func(*wtx, string) (uint64, error)) (seq uint64, err error) {
	if ask.Run != nil && ask.Run.Follows != nil {
		defer s.lockFollowCard(id, ask.Run.Follows.Lead)()
	}
	err = s.writeVia(ctx, func(w *wtx) error {
		seq, err = add(w, id)
		return err
	})
	return
}

func (w *wtx) endFollows(row *beadRow, notes []Note, ans Answer, actor string) error {
	picks := pickNumbers(ans)
	if !ans.Decline && len(picks) == 0 {
		return nil
	}
	asks := ResolveAsks(notes, now())
	i := slices.IndexFunc(asks, func(a ResolvedAsk) bool { return a.Note.Seq == ans.Ask })
	if i < 0 {
		return nil
	}
	for _, f := range followsOf(asks, asks[i]) {
		seq := f.Note.Seq
		switch {
		case ans.Decline:
			text, err := json.Marshal(Answer{Ask: seq, Decline: true, Words: fmt.Sprintf("ask %d, which it follows, was declined", ans.Ask)})
			if err != nil {
				return err
			}
			if _, err := w.addNoted(row, NoteAnswer, string(text), actor); err != nil {
				return err
			}
		case !slices.Contains(picks, f.Ask.Run.Follows.Option):
			if err := w.yardTakesBack(row, seq, fmt.Sprintf("ask %d, which it follows, was answered with another option", ans.Ask)); err != nil {
				return err
			}
		}
	}
	return nil
}
