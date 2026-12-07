package cards

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// An ask decided between the queue's read and its own stands in the open
// list no more: each card a list holds is in the state the list was asked
// for as the card was read.
func TestCardsKeepTheStateAsked(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = st.AddUser(ctx, "jo", "jo")
	must(err)
	must(st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	b, err := st.CreateBead(ctx, store.NewBead{Title: "Move the links"}, "yardmaster")
	must(err)
	ask := func(q string) uint64 {
		t.Helper()
		seq, err := st.AddAsk(ctx, b.ID, store.Ask{Question: q, To: "jo", Context: []string{"the links."},
			Options: []store.AskOption{{Label: "Now", Consequence: "tonight"}, {Label: "Later", Consequence: "Friday"}}}, "yardmaster")
		must(err)
		return seq
	}
	first, second := ask("Move them now?"), ask("Tell the readers?")
	src := Source{Store: st, Allow: func(context.Context, *store.Store, string) error { return nil }}
	read := userAsks
	t.Cleanup(func() { userAsks = read })
	// between is made after the queue is read and before any ask is.
	var between func()
	userAsks = func(s *store.Store, ctx context.Context, name, actor string, viewer ...string) (*store.AskQueue, error) {
		q, err := read(s, ctx, name, actor, viewer...)
		if between != nil {
			between()
		}
		return q, err
	}
	cardIDs := func(state string) []string {
		t.Helper()
		list, err := src.Cards(ctx, "jo", state, []string{"ask"}, 0, "jo", "jo")
		must(err)
		var out []string
		for _, c := range list {
			if (c.State == "open") != (state == "open") {
				t.Errorf("the %s list holds %s at %s", state, c.ID, c.State)
			}
			out = append(out, c.ID)
		}
		return out
	}
	id := func(seq uint64) string { return "ask:" + b.ID + ":" + strconv.FormatUint(seq, 10) }

	between = func() { must(st.AnswerAskExpected(ctx, b.ID, first, 0, 1, "", "jo", false, 0)) }
	if got := cardIDs("open"); !slices.Equal(got, []string{id(second)}) {
		t.Fatalf("the open cards with the first answered between the reads = %v, want %v", got, []string{id(second)})
	}
	between = nil
	if got := cardIDs("decided"); len(got) != 1 || got[0] != id(first) {
		t.Fatalf("the decided cards = %v, want the first", got)
	}
}
