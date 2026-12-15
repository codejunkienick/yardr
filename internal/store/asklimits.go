package store

import (
	"fmt"
	"slices"
	"time"
)

// limited reports whether the option says how far a pick of it goes (yardr
// bead ask --uses, --until).
func (o AskOption) limited() bool { return o.Uses != 0 || !o.Until.IsZero() }

// limitTime carries the date, since a card is read on another day.
func limitTime(t time.Time) string { return t.Local().Format("Mon 2 Jan 15:04") }

const useLayout = "2 Jan 15:04" // how the time of a use reads

// goodFor says the count of a limit, as the card and the ask's lines do.
func goodFor(uses int) string {
	switch uses {
	case 0:
		return "good"
	case 1:
		return "good once"
	}
	return fmt.Sprintf("good for %d uses", uses)
}

// isUse reports whether n records a use, which brings no put-aside ask back.
func isUse(n Note) bool {
	a, err := ParseAnswer(n)
	return n.Kind == NoteAnswer && err == nil && a.Used != ""
}

// pickLeft is what the standing pick of a limited option still allows, as its
// line says it, and why it allows no more, nil where it does. Only uses since the
// person last changed their pick count, so a tap sent twice renews nothing.
func (r ResolvedAsk) pickLeft() (string, error) {
	var picked []int
	var since uint64
	for _, a := range r.Answers {
		if n := pickNumbers(a.Answer); n != nil && !slices.Equal(n, picked) {
			picked, since = n, a.Note.Seq
		}
	}
	var o AskOption
	if r.State == AskAnswered && len(picked) == 1 && picked[0] <= len(r.Ask.Options) {
		o = r.Ask.Options[picked[0]-1]
	}
	if !o.limited() {
		return "", fmt.Errorf("ask %d: its standing answer is no pick of an option with a limit, so there is no use to record", r.Note.Seq)
	}
	used := slices.DeleteFunc(slices.Clone(r.Uses), func(u ResolvedAnswer) bool { return u.Note.Seq < since })
	switch {
	case o.Uses > 0 && len(used) >= o.Uses:
		last := used[len(used)-1]
		return " · " + goodFor(o.Uses) + " · used up", fmt.Errorf("ask %d was %s and is used up (%s, %s: %s). Ask again", r.Note.Seq, goodFor(o.Uses), OneLine(last.Note.Author), last.Note.At.Local().Format(useLayout), OneLine(last.Answer.Used))
	case !o.Until.IsZero() && !r.now.Before(o.Until):
		return " · ended", fmt.Errorf("ask %d was good until %s and that time has passed. Ask again", r.Note.Seq, limitTime(o.Until))
	}
	left := ""
	if n := o.Uses - len(used); n == 1 {
		left = " · 1 use left"
	} else if n > 1 {
		left = fmt.Sprintf(" · %d uses left", n)
	}
	if !o.Until.IsZero() {
		left += " · until " + limitTime(o.Until)
	}
	return left, nil
}

// askLimitsShape refuses a limit the ask cannot keep, and writes each into its
// option's consequence, so that every card draws it, as it draws You decide.
func askLimitsShape(ask *Ask) error {
	at, options := now(), slices.Clone(ask.Options) // the caller's are not written on
	for i, o := range options {
		switch {
		case !o.limited():
			continue
		case ask.Several || len(ask.Move) > 0:
			return fmt.Errorf("--uses and --until take no --several and no --move: several picks have no one limit, and a move carries itself out")
		case o.Uses < 0:
			return fmt.Errorf("option %d: --uses takes a count of at least 1, not %d", i+1, o.Uses)
		case !o.Until.IsZero() && !o.Until.After(at):
			return fmt.Errorf("option %d: --until %s has passed", i+1, limitTime(o.Until))
		case o.Until.After(at.Add(MaxTimerAhead)):
			return fmt.Errorf("option %d: --until %s is more than %s ahead", i+1, limitTime(o.Until), Span(MaxTimerAhead))
		case slices.Contains(ask.Default, i+1):
			return fmt.Errorf("--default %d names an option with a limit: the yard never gives a limited yes by itself", i+1)
		}
		words := goodFor(o.Uses)
		if !o.Until.IsZero() {
			words += " until " + limitTime(o.Until)
		}
		options[i].Consequence += " (" + words + ")"
	}
	ask.Options = options
	return nil
}

// RefusedOptionEnded is a pick of an option whose time had passed when it arrived.
const RefusedOptionEnded = "option_ended"

// askEnded refuses a pick of an option whose time has passed at the time at.
func askEnded(ask Ask, ans Answer, at time.Time) (string, error) {
	if n := ans.Option; n > 0 && n <= len(ask.Options) {
		if until := ask.Options[n-1].Until; !until.IsZero() && !at.Before(until) {
			return RefusedOptionEnded, fmt.Errorf("ask %d: option %d was good until %s and that time has passed, so the pick is not recorded", ans.Ask, n, limitTime(until))
		}
	}
	return "", nil
}
