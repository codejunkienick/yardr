package cli

import (
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
)

// followsGate is gate for a card that may carry follow-ons: where it carries
// none it is gate, and shown is 0. Where it does, it prints the card's own
// command and then each follow-on whole and numbered, and asks for the ask's
// number typed back at a terminal whatever the card weighs, since what the
// approval runs is more than the command typed: shown is how many it printed,
// which the approval names, and weighed says its person saw the card's
// weight, the strongest of them all. Without a terminal it declines, as a
// weighty card's gate does.
func (a *app) followsGate(c *cobra.Command, st store.API, id string, seq uint64, act, again string) (shown int, weighed bool, err error) {
	card, ok := followsCard(c, st, id, seq)
	if !ok {
		weighed, err = a.gate(c, st, id, seq, act, again)
		return 0, weighed, err
	}
	in, warn := c.InOrStdin(), c.ErrOrStderr()
	if !a.atTerminal(in) {
		return 0, false, fmt.Errorf("ask %d carries %d more commands that run after its own, and a command with no terminal to show them at cannot %s it. Approve it in footplate, or in a terminal on the yard's machine: %s bead answer %s %d %s",
			seq, len(card.Follows), act, a.yardrHere(), id, seq, again)
	}
	for _, w := range card.Weight {
		fmt.Fprintln(warn, "  "+w.Marked())
	}
	printFollows(warn, card)
	fmt.Fprintf(warn, "ask %d runs %d commands: type %d to %s it, anything else stops: ", seq, len(card.Follows)+1, seq, act)
	typed, err := typedLine(in)
	fmt.Fprintln(warn)
	if err != nil || typed != strconv.FormatUint(seq, 10) {
		return 0, false, fmt.Errorf("ask %d runs %d commands: its number was not typed back, so nothing was done", seq, len(card.Follows)+1)
	}
	return len(card.Follows), store.Weighty(card.Weight), nil
}

// followsCard is the ask seq of the bead id as the bead reads it, where its
// card carries follow-ons.
func followsCard(c *cobra.Command, st store.API, id string, seq uint64) (store.BeadAsk, bool) {
	v, err := st.Bead(c.Context(), id)
	if err != nil {
		return store.BeadAsk{}, false
	}
	for _, a := range v.Asks {
		if a.Ask == seq && len(a.Follows) > 0 {
			return a, true
		}
	}
	return store.BeadAsk{}, false
}

// printFollows prints the card's own command, then the follow-ons under
// "then, on approval:", each whole and numbered with the yard's sentences
// for it, as the card shows them everywhere.
func printFollows(w io.Writer, card store.BeadAsk) {
	if card.Run != nil {
		fmt.Fprintf(w, "ask %d runs: %s\n", card.Ask, card.Run.Command)
	}
	fmt.Fprintln(w, "then, on approval:")
	for i, f := range card.Follows {
		on := ""
		if f.Option != 0 {
			on = fmt.Sprintf(" (when option %d is picked)", f.Option)
		}
		fmt.Fprintf(w, "  %d. %s%s\n", i+1, f.Command, on)
		for _, does := range f.Does {
			fmt.Fprintf(w, "     %s\n", does)
		}
	}
}

// printFollowsRan says what a card's follow-ons did after its own command:
// each that ran with what it printed, and the ones that wait, with why the
// first of them was refused.
func printFollowsRan(w io.Writer, ran *store.FollowsRan) {
	if ran == nil {
		return
	}
	for _, done := range ran.Ran {
		fmt.Fprintf(w, "then ask %d ran: %s\n%s\n", done.Ask, done.Command, done.Result)
	}
	if len(ran.Wait) > 0 {
		fmt.Fprintf(w, "ask %d was refused, so it and the ones after it wait as cards of their own (%s): %s\n", ran.Wait[0], seqList(ran.Wait), ran.Refused)
	}
}

// seqList is asks as a person reads them: "ask 3, 4".
func seqList(seqs []uint64) string {
	out := "ask"
	for i, s := range seqs {
		if i > 0 {
			out += ","
		}
		out += " " + strconv.FormatUint(s, 10)
	}
	return out
}
