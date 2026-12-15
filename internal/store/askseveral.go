package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// An ask that takes several picks (Ask.Several) is answered by one or more of
// its options. An answer holds them as Option, the first, and Picks, every one
// in card order when there are two or more, so that each place that asks
// whether an answer is a pick (Option != 0) is right for one pick and for
// several. The rules for asking and answering them, and the words they are
// shown in, are here: the files that hold the one-pick rules (asks.go,
// peerasks.go) call these and stay as they were.

// PicksAsked is what a client draws of an ask's picks: whether it takes several,
// the picks that answered it, and the default the yard takes where nobody
// answers (askdefault.go), and when it did. DecidedAsk and BeadAsk embed it, so
// the fields stand beside Option in their JSON. A client that does not know them
// draws the ask as a plain one and answers it with one pick, which is valid.
type PicksAsked struct {
	// Several says the ask takes one or more picks: a client draws a
	// checkbox for each option, and answers with Picks.
	Several bool `json:"several,omitempty"`
	// Recommended is every recommended option's number, in card order, when
	// there are two or more; Recommend is the first of them, so a client that
	// reads only Recommend still marks one. Absent for one recommended option.
	Recommended []int `json:"recommended,omitempty"`
	// Picks is every pick of the current answer, in card order, when there are
	// two or more; Option is the first. Absent for one pick, and for no answer.
	Picks []int `json:"picks,omitempty"`
	// DefaultAsked is the option the yard takes where nobody answers by
	// DefaultAt: on an ask that has been answered the ask's own, taken or not;
	// on one that has not, only while the yard will take it (DefaultAsked).
	// ByDefault says the current answer is that: the yard's pick at that time,
	// not a person's, and AnsweredAt when the yard took it: the answer note's
	// time, later than DefaultAt where the daemon was not running at it. Both
	// absent on an answer that is a person's, which is a pick like any other.
	DefaultAsked
	ByDefault  bool       `json:"by_default,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
}

// picksAsked is the picks fields of the ask a with its current answer ans, the
// zero Answer for an ask with none, and the time of the note that holds it.
func (a Ask) picksAsked(ans Answer, at time.Time) PicksAsked {
	p := PicksAsked{Several: a.Several, Recommended: a.Recommended, Picks: ans.Picks, DefaultAsked: a.drawn(), ByDefault: ans.Default}
	if ans.Default {
		p.AnsweredAt = &at
	}
	return p
}

// askSeveralShape checks what newAsk is given of Several and of the
// recommendation, and sets the recommendation as it is stored: Recommend is the
// first recommended option, and Recommended holds all of them in card order
// when there are two or more. The numbers count the writer's options, so the
// You decide that yardr adds is never one of them. Each refusal says why, as
// the refusals of a secret or a run ask do.
func askSeveralShape(ask *Ask) error {
	n := len(ask.Options)
	if ask.Several {
		switch {
		case ask.Secret != nil:
			return fmt.Errorf("a secret ask takes no --several: its answer is the value, typed where no agent is shown it")
		case ask.Run != nil:
			return fmt.Errorf("a run ask takes no --several: its answer is the operator's approval of the command, or a decline")
		case ask.DepotPush != nil:
			return fmt.Errorf("a depot-push ask takes no --several: its answer is the operator's approval, or a decline")
		case len(ask.Move) > 0:
			return fmt.Errorf("--several takes no --move: a move sends the bead where one option goes, and several picks name no one place")
		case n == 0:
			return fmt.Errorf("--several needs options: it takes one or more of them, an --option for each")
		}
	}
	rec := slices.Clone(ask.Recommended)
	said := numberList(rec)
	if len(rec) == 0 && ask.Recommend != 0 {
		rec, said = []int{ask.Recommend}, strconv.Itoa(ask.Recommend)
	}
	slices.Sort(rec)
	switch {
	case len(rec) > 0 && n == 0:
		return fmt.Errorf("--recommend %s: the ask has no options to recommend", said)
	case len(rec) > 0 && (rec[0] < 1 || rec[len(rec)-1] > n):
		return fmt.Errorf("--recommend %s: the ask has options 1..%d", said, n)
	case len(rec) != len(slices.Compact(slices.Clone(rec))):
		return fmt.Errorf("--recommend %s: an option is named twice", said)
	case len(rec) > 1 && !ask.Several:
		return fmt.Errorf("--recommend %s: an ask takes one pick, so one recommended option: --several makes an ask that takes more", said)
	case len(ask.Recommended) > 0 && ask.Recommend != 0 && ask.Recommend != rec[0]:
		return fmt.Errorf("--recommend %d is not the first of the recommended options %s", ask.Recommend, said)
	case len(rec) == 1 && strings.TrimSpace(ask.Why) == "":
		return fmt.Errorf("--recommend %s needs --why: why this option, in a line", said)
	case len(rec) > 1 && strings.TrimSpace(ask.Why) == "":
		return fmt.Errorf("--recommend %s needs --why: why these options, in a line for all", said)
	case len(rec) == 0 && strings.TrimSpace(ask.Why) != "":
		return fmt.Errorf("--why needs --recommend: which option it is for")
	}
	ask.Why = strings.TrimSpace(ask.Why)
	ask.Recommend, ask.Recommended = 0, nil
	if len(rec) > 0 {
		ask.Recommend = rec[0]
	}
	if len(rec) > 1 {
		ask.Recommended = rec
	}
	return nil
}

// validSeveral reports whether the several rule and the recommendation of a,
// an ask another yard sent, hold as newAsk holds them for one written here: a
// several ask has options of its own and none of a stage card's, a move's,
// a depot-push's or a mapping's, and its recommended options are in card
// order, two or more, and named in the options, none of them You decide.
func validSeveral(a Ask) bool {
	n := len(a.Options)
	if a.Several && (n < 2 || a.Stage != "" || len(a.Move) > 0 || a.DepotPush != nil || a.Identity != nil) {
		return false
	}
	rec := a.Recommended
	if len(rec) > 0 && (!a.Several || len(rec) < 2 || a.Recommend != rec[0]) {
		return false
	}
	if len(rec) == 0 && a.Recommend != 0 {
		rec = []int{a.Recommend}
	}
	for i, r := range rec {
		if r < 1 || r > n || a.Options[r-1].Label == YouDecide || i > 0 && r <= rec[i-1] {
			return false
		}
	}
	return (len(rec) > 0) == (strings.TrimSpace(a.Why) != "")
}

// picksShape puts the pick or picks of ans in the one form an answer is stored
// in: sorted into card order, a pick named twice or below 1 refused, a lone
// entry of Picks as Option alone, and Option the first of Picks when there are
// two or more. An Option that is not the first of the Picks it comes with is
// refused: a peer that carries both carries them so, for a yard of an older
// build to read the first.
func picksShape(ans *Answer) error {
	if ans.Default {
		return fmt.Errorf("answer %d: a default is taken by the yard alone, when the time its ask names has come", ans.Ask)
	}
	if len(ans.Picks) == 0 {
		return nil
	}
	picks := slices.Clone(ans.Picks)
	slices.Sort(picks)
	for i, p := range picks {
		switch {
		case p < 1:
			return fmt.Errorf("answer %d: pick %d is no option: options count from 1", ans.Ask, p)
		case i > 0 && p == picks[i-1]:
			return fmt.Errorf("answer %d: pick %d is named twice", ans.Ask, p)
		}
	}
	if ans.Option != 0 && ans.Option != picks[0] {
		return fmt.Errorf("answer %d: option %d is not the first of picks %s", ans.Ask, ans.Option, numberList(picks))
	}
	ans.Option, ans.Picks = picks[0], nil
	if len(picks) > 1 {
		ans.Picks = picks
	}
	return nil
}

// askPicked refuses the pick or picks of ans where the ask does not take them:
// more than one on an ask that takes one, one outside the ask's options, and
// You decide, which leaves the question to its asker, beside another pick.
// ans is as picksShape left it; an ask with no options, and an answer that
// picks nothing, are for answerable's own words.
func askPicked(ask Ask, ans Answer) error {
	picks := pickNumbers(ans)
	n := len(ask.Options)
	if len(picks) == 0 || n == 0 {
		return nil
	}
	switch {
	case len(picks) > 1 && !ask.Several:
		return fmt.Errorf("ask %d takes one pick, and picks %s are %d: only an ask asked with --several takes more", ans.Ask, numberList(picks), len(picks))
	case picks[0] < 1 || picks[len(picks)-1] > n:
		return fmt.Errorf("ask %d has options 1..%d", ans.Ask, n)
	case len(picks) > 1 && ask.Options[n-1].Label == YouDecide && picks[len(picks)-1] == n:
		return fmt.Errorf("ask %d: %s leaves the question to its asker, and goes with no other pick: pick it alone, or pick among the others", ans.Ask, YouDecide)
	}
	return nil
}

// pickNumbers are the options ans picks, in card order: Picks where it holds
// two or more, else its Option, and none for an answer that is no pick.
func pickNumbers(ans Answer) []int {
	switch {
	case len(ans.Picks) > 1:
		return ans.Picks
	case ans.Option != 0:
		return []int{ans.Option}
	}
	return nil
}

// answerPicked records a pick, or several, by an AnswerAsk call: option for
// one, picks for one or more, never both, so that a client says which it
// means. A client of before the picks leaves them out, and the call is what it was.
func (s *Store) answerPicked(ctx context.Context, id string, ask uint64, option int, picks []int, words, actor string, expect answerExpect, weighed bool, shown int) error {
	if option != 0 && len(picks) > 0 {
		return fmt.Errorf("answer %d: an option or picks, not both: option %d beside picks %s", ask, option, numberList(picks))
	}
	return s.answerShown(ctx, id, Answer{Ask: ask, Option: option, Picks: picks, Words: words}, actor, expect, weighed, shown)
}

// numberList is numbers as a person reads them: "1, 3".
func numberList(nums []int) string {
	s := make([]string, len(nums))
	for i, n := range nums {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}

// pickLabelList are the labels of the options nums name, one each in order,
// none for no picks.
func (a Ask) pickLabelList(nums []int) []string {
	var labels []string
	for _, n := range nums {
		if n >= 1 && n <= len(a.Options) {
			labels = append(labels, a.Options[n-1].Label)
		}
	}
	return labels
}

// pickLabels are those labels as one line, "; " apart.
func (a Ask) pickLabels(nums []int) string {
	labels := a.pickLabelList(nums)
	for i, l := range labels {
		labels[i] = OneLine(l)
	}
	return strings.Join(labels, "; ")
}

// pickWords is a pick as every view says it: the numbers, then the labels in
// brackets, "2 (label)" for one and "1, 3 (label; label)" for several.
func (a Ask) pickWords(nums []int) string {
	if labels := a.pickLabels(nums); labels != "" {
		return numberList(nums) + " (" + labels + ")"
	}
	return numberList(nums)
}

// recommends reports whether option n is one the asker recommends.
func (a Ask) recommends(n int) bool {
	return n == a.Recommend || slices.Contains(a.Recommended, n)
}

// optionLines are the options as the views number them, with each
// recommendation marked and why; a several ask says so above them.
func (a Ask) optionLines() []string {
	var out []string
	if a.Several {
		out = append(out, "  pick one or more:")
	}
	for i, o := range a.Options {
		line := fmt.Sprintf("  %d. %s - %s%s", i+1, OneLine(o.Label), OneLine(o.Consequence), o.fileMark())
		if a.recommends(i + 1) {
			line += fmt.Sprintf(" (recommended: %s)", OneLine(a.Why))
		}
		out = append(out, line)
	}
	return out
}

// answerArg is what a person types for a pick in yardr bead answer: <n>, and
// for a several ask a list of them.
func (a Ask) answerArg() string {
	if a.Several {
		return "<n>[,<n>...]"
	}
	return "<n>"
}

// previousPicks are the picks of the answer written just before the one at
// seq, none when that is no pick. Only the immediately preceding answer is
// replaced: a later answer puts the ask aside, so a pick after it is not a
// change to the pick that preceded it.
func (r ResolvedAsk) previousPicks(seq uint64) []int {
	var prev []int
	for _, a := range r.Answers {
		if a.Note.Seq == seq {
			break
		}
		prev = pickNumbers(a.Answer)
	}
	return prev
}

// pickedLine is the line of an answered ask with options: who picked which,
// with the pick it replaced and the words that went with it.
func (r ResolvedAsk) pickedLine(by string) string {
	c := r.Current
	nums := pickNumbers(c.Answer)
	was := ""
	if prev := r.previousPicks(c.Note.Seq); len(prev) > 0 {
		was = fmt.Sprintf(" (was %s until %s)", numberList(prev), c.Note.At.Local().Format("15:04"))
	}
	label := ""
	if l := r.Ask.pickLabels(nums); l != "" {
		label = " (" + l + ")"
	}
	left, _ := r.pickLeft()
	line := fmt.Sprintf("  %s picked %s%s%s%s", by, numberList(nums), was, label, left)
	if c.Answer.Default {
		line = fmt.Sprintf("  taken by default at %s: %s%s", Clock(c.Note.At, r.now), numberList(nums), label)
	}
	if c.Answer.Words != "" {
		line += ": " + strings.ReplaceAll(NoteLetters(c.Answer.Words), "\n", "\n        ")
	}
	return line
}
