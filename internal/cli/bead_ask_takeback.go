package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
)

// takeBackAsk is bead ask --take-back <id> <ask> <reason>, with the three
// args the command has counted: the asker's open ask, or the operator's,
// taken back with the reason the person reads in its place; a crew
// member's stage ask is its to take back, passing it up to the stage's
// people. A reason of - is read from stdin, so that one quoting code or
// file names is written as a heredoc and no shell expands it.
func (a *app) takeBackAsk(c *cobra.Command, st store.API, args []string) error {
	id, seq, reason, err := ownAskArgs(c, st, args)
	if err != nil {
		return err
	}
	if args[2] == "-" && strings.TrimSpace(reason) == "" {
		return fmt.Errorf("nothing to write: stdin gave no reason, so ask %d on %s is still open", seq, id)
	}
	if err := st.TakeBackAsk(c.Context(), id, seq, reason, a.who()); err != nil {
		return err
	}
	return a.out(c.OutOrStdout(), map[string]any{"bead": id, "ask": seq, "state": askState(c.Context(), st, id, seq)},
		func(w io.Writer) { printAsk(w, c.ErrOrStderr(), c.Context(), st, id, seq) })
}
