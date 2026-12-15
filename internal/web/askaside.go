package web

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A person may put an ask aside (Put aside on its card): it leaves what waits
// for them for a day, or until its asker writes next, and comes back open. Until
// it does it is still theirs to answer, and the web says so in three places. Its
// card is drawn as an open one is, on its own page and its bead's, with one
// line under the question that says when it comes back (AskCard.Aside). An
// answer or an approval posted from it is taken, as it is to an open ask. And
// Decide's list stands such asks in a folded group of their own, under the
// waits, which is the way back to a card that has left them: an ask put aside
// is no wait, so it counts in no "N wait for you" and lights no dot.

// AsideAsk is one ask the person put aside, as Decide's list says it and as
// /line carries it in Line.Aside.
type AsideAsk struct {
	Bead     string `json:"bead"`
	Title    string `json:"title"`
	Ask      uint64 `json:"ask"`
	Question string `json:"question"`
	Asker    string `json:"asker"`
	// ReturnAt is when it comes back among the waits.
	ReturnAt time.Time `json:"return_at"`
}

// asideAsks are the asks put aside that have not come back yet, from the
// person's decided asks as the queue gives them, the one that comes back first
// first. A row whose ask has come back, or that a person has answered since, is
// no longer put aside, and the queue does not give it as such.
func asideAsks(rows []store.DecidedAsk) []AsideAsk {
	out := []AsideAsk{}
	for _, d := range rows {
		if d.ReturnAt == nil {
			continue
		}
		out = append(out, AsideAsk{Bead: d.Bead, Title: d.BeadTitle, Ask: d.Ask, Asker: d.Asker, ReturnAt: *d.ReturnAt,
			Question: store.WithoutWeightMark(store.OneLine(d.Question))})
	}
	slices.SortStableFunc(out, func(a, b AsideAsk) int {
		return cmp.Or(a.ReturnAt.Compare(b.ReturnAt), strings.Compare(a.Bead, b.Bead), cmp.Compare(a.Ask, b.Ask))
	})
	return out
}

// askHref is the page of one card: the address a row of the asks put aside
// links, where the card is answered.
func askHref(bead string, ask uint64) string {
	return beadHref(bead) + "/asks/" + strconv.FormatUint(ask, 10)
}

// asideSections is Decide's group of asks put aside, which stands under the
// groups of asks that name a default: each row has the question, the bead and
// its title and who asked, and at its end when it comes back, and opens the
// card's own page. It is quiet, with no dot and no rust, and folded, since a
// person looks into it for one card and not for what waits. A person with none
// put aside has no group.
func asideSections(l *Line, now time.Time) []listSection {
	if len(l.Aside) == 0 {
		return nil
	}
	sec := listSection{Title: "Put aside", Count: strconv.Itoa(len(l.Aside)), Fold: true}
	for _, a := range l.Aside {
		sec.Rows = append(sec.Rows, listRow{Href: askHref(a.Bead, a.Ask), Name: a.Question, End: store.Clock(a.ReturnAt, now),
			Lines: []listLine{{{Text: a.Bead, Code: true}, {Text: a.Title}}, {{Text: "asked by " + a.Asker}}}})
	}
	return []listSection{sec}
}
