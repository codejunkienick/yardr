package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
)

func (a *app) recallCmd() *cobra.Command {
	var scope string
	cmd := &cobra.Command{
		Use:   "recall [words...]",
		Short: "List live memories (titles), or find them and journal entries by words",
		Long: `Lists live memories by title; yardr bead show <id> reads one.

With words, an entry that holds any one of them is found, in any case and
inside a longer word, and the matching entries of crew journals follow the
table, in full: the journal read back. A word under 3 characters is left out
unless no word is longer.

The best match comes first. Entries that hold every word lead, then those that
hold more of them. Of two that hold as many, a word that few entries hold
counts for more than one that many hold, and a word in a title for more than
one in the body; then the one that holds the words side by side as typed. Of
equals, memories keep their order and journal entries come newest first. When
some entry holds every word, one that holds only words found in more than a
quarter of all the entries is left out, and a line counts those left out:
fewer words widen the search. At most 20 journal entries are printed, then a
line counting the rest: narrow the query to see them.`,
		Example: `  yardr recall worktree cleanup timeout`,
		Args:    cobra.ArbitraryArgs,
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			if scope == "" {
				if r := a.yardrenv("CREW"); r != "" {
					scope = "crew:" + r
				}
			}
			q := strings.TrimSpace(strings.Join(args, " "))
			ms, err := st.Recall(c.Context(), scope, q)
			if err != nil {
				return err
			}
			hits := &store.JournalRecall{Hits: []store.JournalHit{}}
			if q != "" {
				if hits, err = st.RecallJournal(c.Context(), scope, q); err != nil {
					return err
				}
			}
			v := map[string]any{"memories": ms.Memories, "memories_omitted": ms.Omitted,
				"journal": hits.Hits, "journal_omitted": hits.Omitted, "journal_cut": hits.Cut}
			return a.out(c.OutOrStdout(), v, func(w io.Writer) {
				rows := [][]string{}
				for _, m := range ms.Memories {
					exp := "-"
					if m.Expires != nil {
						exp = m.Expires.Local().Format("2006-01-02 15:04")
					}
					rows = append(rows, []string{m.ID, m.Scope, exp, m.Title})
				}
				table(w, "ID\tSCOPE\tEXPIRES\tTITLE", rows)
				leftOut(w, ms.Omitted)
				if len(hits.Hits) > 0 {
					fmt.Fprintf(w, "\nJournal entries matching %q:\n", q)
					for _, h := range hits.Hits {
						fmt.Fprintf(w, "- [%s %s %s %s] %s\n", h.Crew, h.Note.At.Local().Format("01-02 15:04"),
							or(h.Note.Kind, "note"), h.Note.Author, strings.TrimSpace(h.Note.Text))
					}
					if hits.Omitted > 0 {
						fmt.Fprintf(w, "... and %d more: narrow the query\n", hits.Omitted)
					}
					leftOut(w, hits.Cut)
				}
			})
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "", "this scope's memories, and with a query its journal (crew:<name> for one, all for every; default: your crew member, else all)")
	return cmd
}

// leftOut ends a list of a recall that entries were left out of: how many,
// and how to see them.
func leftOut(w io.Writer, n int) {
	if n > 0 {
		fmt.Fprintf(w, "... %d more left out, holding only common words: fewer words widen the search\n", n)
	}
}
