package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"io"
	"yardr.dev/yardr/internal/diskkeep"
)

func (a *app) diskCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "disk", Short: "The machine's disk: what the yard keeps free"}
	cmd.AddCommand(&cobra.Command{
		Use:   "keep",
		Short: "Keep free space for landings' builds: trim and rotate GOCACHE and clear stale go-tmp under disk_keep_gb",
		Long: `Keep free space for landings' builds. Under disk_keep_gb free on
GOCACHE's volume (30 GB while unset, 0 turns the keeping off) it trims live
GOCACHE entries unused for 90 minutes, then rotates GOCACHE at a fresh sibling
directory only if free space remains under disk_keep_gb. Builders that start
afterwards use the new cache. The old directory is recorded with the time and
removed after it has stood aside for 30 minutes, never the live one. The
command also clears go-build directories in GOTMPDIR older than 3 hours. A rotation
less than 30 minutes after the last one frees nothing, so it is not made:
the rest is done, and the report says why. It also records the rotated
caches beside the live one that no record names (another yard on the
machine rotates the same GOCACHE), as stood aside from now. It logs what
it did as a disk_kept event, and says it gave up when free space is still
under 10 GB afterwards. Over the threshold it does nothing and says
nothing.

Where free space is also under the test gate's floor (20 GB;
YARDR_TEST_FLOOR_GIB gives another, 0 turns this off) it takes a recorded
directory still inside its 30 minutes when no go process started before it
was rotated away from, oldest first and no more once the volume is over the
floor, and says so. The record stays until the 30 minutes are over, so the
rotation still holds the next one off.

The assembly runs it before every landing's tests run
(contrib/assembly/merge-local), where a failure is in the log and the
landing goes on to the tests. The daemon runs the same keeping itself while
free space is under disk_keep_gb, at most every 10 minutes, so the caches
that builders' and reviewers' tests fill do not wait for a landing; on a
disk that stays short that rotates GOCACHE every 30 minutes or so, and
disk_keep_gb 0 turns the keeping off. Run by hand it reports the same
lines, and exits 1 when anything past the rotation failed. The daemon
removes a recorded directory itself when its 30 minutes are over, whatever
disk_keep_gb is, so the removal does not wait for this command.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			settings, err := st.Settings(c.Context())
			if err != nil {
				return err
			}
			rep, err := diskkeep.Keep(c.Context(), st, settings)
			if err != nil {
				return err
			}
			if err := a.out(c.OutOrStdout(), rep, func(w io.Writer) {
				for _, line := range rep.Lines() {
					fmt.Fprintln(w, line)
				}
			}); err != nil {
				return err
			}
			if len(rep.Errors) > 0 {
				return fmt.Errorf("disk keep: %s", strings.Join(rep.Errors, "; "))
			}
			return nil
		},
	})
	return cmd
}
