package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// newSessionNudgeCmd is yardr session nudge --clear: the person who has
// looked at a pane lets yardr type into it again after a stall held it.
func (a *app) newSessionNudgeCmd() *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use: "nudge <session|crew member> --clear", Short: "Let yardr type into a session again after a nudge stalled", Args: cobra.ExactArgs(1),
		Long: `When yardr types a prompt, a nudge or a note's telling into an agent's pane and
herdr does not see the agent start on it, a person's unfinished words may be in
the input. yardr then types nothing more into that session, and says so once as
a session_stalled event: the hold stands until someone lifts it, across a
daemon restart, and it keeps no text. What was due stays due: mail stays
unread and a note stays untold.

--clear lifts it, once you have looked at the pane the event names and its
input is as you want it. The argument is the session's id, or a crew member's
name for all of that member's sessions. yardr then tells what is due on its
next pass. The hold ends by itself with the session: a crew restart, or a
bead's session that ends.

The command only lifts: it sends nothing to the pane.`,
		RunE: func(c *cobra.Command, args []string) error {
			if !clear {
				return fmt.Errorf("yardr session nudge lifts a hold and sends nothing: give --clear")
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			lifted, err := st.ClearNudgeHold(c.Context(), args[0])
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), map[string]any{"session": args[0], "lifted": lifted}, func(w io.Writer) {
				if !lifted {
					fmt.Fprintf(w, "%s has no hold to lift\n", args[0])
					return
				}
				fmt.Fprintf(w, "lifted the hold on %s: yardr types into it again on its next pass\n", args[0])
			})
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "lift the hold a stalled send put on the session")
	return cmd
}
