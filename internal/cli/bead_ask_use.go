package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"yardr.dev/yardr/internal/store"
)

// ownAskFlags checks what bead ask --take-back and --use are given: each is
// the asker's own write on one ask, so it takes the bead, the ask and its
// words, and no flag of a question. The flags every command has, such as
// --json and --actor, are none of a question.
func ownAskFlags(c *cobra.Command, args []string, flag, words, onStdin string) error {
	var other []string
	c.Flags().Visit(func(f *pflag.Flag) {
		if f.Name != flag && c.InheritedFlags().Lookup(f.Name) == nil {
			other = append(other, "--"+f.Name)
		}
	})
	if len(other) > 0 {
		return fmt.Errorf("--%s takes the bead, the ask and %s, and nothing of a question: not %s", flag, words, strings.Join(other, ", "))
	}
	if len(args) != 3 {
		return fmt.Errorf("--%s takes the bead, the ask and %s: %s --%s <id> <ask> - with %s on stdin (got %d arguments)", flag, words, c.CommandPath(), flag, onStdin, len(args))
	}
	return nil
}

// ownAskArgs reads the three arguments ownAskFlags counted: the bead by its id,
// the ask's seq, and the words, from stdin where they are -, so that ones
// quoting code or file names are written as a heredoc and no shell expands
// them. They are read before the write, so that stdin with no words is refused
// in words that name stdin.
func ownAskArgs(c *cobra.Command, st store.API, args []string) (id string, seq uint64, words string, err error) {
	// A bead@peer ref is the store's to refuse, with whose the question is.
	id = args[0]
	if !strings.Contains(id, "@") {
		b, err := st.GetBead(c.Context(), id)
		if err != nil {
			return "", 0, "", err
		}
		id = b.ID
	}
	seq, err = strconv.ParseUint(args[1], 10, 64)
	if err != nil || seq == 0 {
		return "", 0, "", fmt.Errorf("ask %q: want the ask's seq, as prime, review and chat print it", args[1])
	}
	words, err = stdinWords(c, args[2])
	return id, seq, words, err
}

// useAsk is bead ask --use <id> <ask> <what>: one use of a limited pick,
// recorded before the act by whoever asked, or the operator. Where no further
// use is allowed it writes nothing and fails, so a script can hold itself to
// it.
func (a *app) useAsk(c *cobra.Command, st store.API, args []string) error {
	id, seq, what, err := ownAskArgs(c, st, args)
	if err != nil {
		return err
	}
	if args[2] == "-" && strings.TrimSpace(what) == "" {
		return fmt.Errorf("nothing to write: stdin gave no words, so no use of ask %d on %s is recorded", seq, id)
	}
	if err := st.UseAsk(c.Context(), id, seq, what, a.who()); err != nil {
		return err
	}
	return a.out(c.OutOrStdout(), map[string]any{"bead": id, "ask": seq, "state": askState(c.Context(), st, id, seq)},
		func(w io.Writer) { printAsk(w, c.ErrOrStderr(), c.Context(), st, id, seq) })
}
