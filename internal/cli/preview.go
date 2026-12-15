package cli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"io"

	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/server"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

// A preview is a program the yard's crew built, run in the yard under
// its supervisor and opened by the yard's person through the edge.
// The records are the store's; the supervisor, part of yardr server,
// does the running.
// This file is the crew's face: propose, watch, list, stop, logs and
// forget. Start and restart have no crew command: a start is the
// person's approval or Start, the supervisor's crash restart, or the
// on-demand start when its person visits. A watch is the one start a
// crew member makes, because it runs nothing of theirs: the supervisor
// serves files.

func (a *app) previewCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "preview", Short: "Propose and tend the yard's previews of built apps",
		Long: `A preview is a built app the yard keeps running for its person to
open through the edge. A crew member proposes one with its start
command, directory and loopback port; the yard records the depot
commit it read itself, and nothing runs until the yard's person
approves the card (in the web view, a later bead). The supervisor in
yardr server then starts the approved command, captures its output
to ~/.yardr/previews/<app>.log, restarts a crash with backoff, and
stops it after preview_idle without a request (four hours while
unset) or seven days running. An approval is for the commit and dirty
mark its card showed: a start or restart on a tree that reads
otherwise takes the approval back, and the card waits pending for a
new one.

A watch is a preview of another kind, for a site being built: the yard
itself serves the files of a directory of a bead's worktree, read-only,
and the page reloads when a file changes. It runs no command, so there
is nothing to approve. It is plain files only: a site that needs a build
step is an app, proposed as above.

A kept page (yardr page publish) has a preview of kind page, which the
yard makes itself: it gives the page an address of its own at the edge,
runs nothing and goes when the page is erased (yardr page delete).`}
	cmd.AddCommand(a.previewProposeCmd(), a.previewWatchCmd(), a.previewListCmd(), a.previewStopCmd(), a.previewLogsCmd(), a.previewForgetCmd())
	return cmd
}

// keptPages is what the server is given to answer a kept page's address: the
// web view's handler, which internal/server cannot import.
func keptPages() server.Option { return server.KeptPages(web.KeptPageHandler) }

func (a *app) previewProposeCmd() *cobra.Command {
	var do, in string
	var port int
	c := &cobra.Command{
		Use:   "propose <app> --do <command> --in <dir> --port <n>",
		Short: "Propose a preview: record its command, directory, port and the depot commit the yard reads",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			app := args[0]
			if err := store.CheckPreviewApp(app); err != nil {
				return err
			}
			if do == "" {
				return fmt.Errorf("preview propose: --do <command> is required")
			}
			if in == "" {
				return fmt.Errorf("preview propose: --in <dir> is required")
			}
			abs, err := filepath.Abs(in)
			if err != nil {
				return err
			}
			if st, err := os.Stat(abs); err != nil || !st.IsDir() {
				return fmt.Errorf("preview propose: --in %s: not a directory", in)
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			p, err := st.ProposePreview(c.Context(), store.NewPreview{App: app, Command: do, Dir: abs, Port: port}, a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), p, func(w io.Writer) {
				fmt.Fprintf(w, "preview %s proposed: pending approval (port %d, commit %s)\n", p.App, p.Port, shortCommit(p.Commit))
			})
		},
	}
	f := c.Flags()
	f.StringVar(&do, "do", "", "the start command, run through the yard's shell in --in")
	f.StringVar(&in, "in", "", "the directory the command runs in")
	f.IntVar(&port, "port", 0, "the loopback port the app will bind")
	return c
}

func (a *app) previewWatchCmd() *cobra.Command {
	var through string
	c := &cobra.Command{
		Use:   "watch <bead> [dir]",
		Short: "Serve a bead's worktree files live, reloading the page when one changes",
		Long: `Serve the files of a directory of a bead's worktree through the preview
endpoint, read-only, so a person can watch the site take shape while the
bead is built. dir is read against the worktree (mockups, say) and
defaults to the worktree itself. A file or directory whose name starts
with a dot is never served, nor anything outside dir, and a directory
answers its index.html. A page is given a small script that reloads it
when a file in dir has changed and stood still for a moment.

The bead's builder, the user it is for or an operator may start a watch. The
command returns once the watch has started, so a builder runs it in its own
shell and needs no background job for it.
It ends when the bead leaves the stage it is in now or is closed, after
the idle time without a request (preview_idle, four hours while unset), or
seven days after it began, and the same command starts it again at the
same address. Put the address it prints in the bead's note, when there is
one. On a yard connected to an edge that is the host the edge gave the
watch, which the command waits a few seconds for; where the edge gives
none the command says there is no address yet, and the words the edge
refused with are printed beneath it.

With --through <stage> the watch lives past the stage it began in, and
ends when the bead leaves that stage instead, so the files a person is
asked to judge in the next stage are still served while they judge. The
stage must be one the bead's flow has; one the bead never enters ends
the watch on the first move.

A watch serves plain files. A site that needs a build step runs the
builder's code, and is an app: yardr preview propose.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			dir := ""
			if len(args) == 2 {
				dir = args[1]
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			p, err := st.WatchPreview(c.Context(), args[0], dir, through, a.who())
			if err != nil {
				return err
			}
			settings, _ := st.Settings(c.Context())
			p = a.awaitHost(c.Context(), st, p, settings)
			return a.out(c.OutOrStdout(), p, func(w io.Writer) {
				fmt.Fprintf(w, "watching %s: %s is served read-only, and its pages reload when a file changes\n", p.Bead, p.Dir)
				if p.Host != "" {
					fmt.Fprintf(w, "opens at %s\n", opensAt(p))
				} else {
					// No host is no address: the yard-side path only the edge
					// reaches opens nothing from here, so the command says why
					// there is nothing to open instead of printing it.
					fmt.Fprintf(w, "no address from the edge yet\n")
				}
				if p.StateDetail != "" {
					fmt.Fprintf(w, "%s\n", p.StateDetail)
				}
				fmt.Fprintf(w, "ends when %s leaves %s, after %s without a request, or in %s\n",
					p.Bead, cmp.Or(p.Through, p.Stage), store.Span(store.PreviewIdle(settings)), store.Span(store.PreviewAgeLimit))
			})
		},
	}
	c.Flags().StringVar(&through, "through", "", "the stage the watch lives into past the one it began in")
	return c
}

// previewHostWait is how long yardr preview watch waits for the host of a
// watch on a yard connected to an edge: the supervisor reports the watch on
// its next pass, a poll away, and the edge answers at once. A yard connected
// to none waits for nothing.
const (
	previewHostWait = 5 * time.Second
	previewHostPoll = 100 * time.Millisecond
)

// awaitHost reads the watch p again until the edge has given it a host, or has
// refused to (the supervisor then keeps its words in the row's detail), or the
// wait is up; a watch that has its host already, or a yard connected to no
// edge, is answered as it is.
func (a *app) awaitHost(ctx context.Context, st store.API, p *store.Preview, settings map[string]string) *store.Preview {
	if _, connected, err := store.EdgeOf(settings); err != nil || !connected {
		return p
	}
	deadline := time.Now().Add(cmp.Or(a.hostWait, previewHostWait))
	for p.Host == "" && p.StateDetail == "" && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return p
		case <-time.After(previewHostPoll):
		}
		cur, err := st.GetPreview(ctx, p.App)
		if err != nil {
			return p
		}
		p = cur
	}
	return p
}

// opensAt is where a person opens the preview p: the host the edge gave it.
// The caller prints the no-host reason instead of calling this with none:
// the yard-side path only the edge reaches is not an address.
func opensAt(p *store.Preview) string {
	return "https://" + p.Host + "/"
}

func shortCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	if commit == "" {
		return "-"
	}
	return commit
}

func (a *app) previewListCmd() *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "List the yard's previews: app, state, commit and last request", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			all, err := st.Previews(c.Context())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), all, func(w io.Writer) {
				rows := make([][]string, 0, len(all))
				for _, p := range all {
					state := p.State
					if p.StateDetail != "" {
						state += " (" + p.StateDetail + ")"
					}
					last := "-"
					if p.LastRequestAt != nil {
						last = p.LastRequestAt.Format(time.RFC3339)
					}
					// A watch and a page hold no commit or port: one serves a
					// worktree as it is, the other a page's versions. A watch that
					// lives past its start names the stage it lives into.
					kind, port := "app", strconv.Itoa(p.Port)
					if p.Kind != "" {
						kind, port = p.Kind, "-"
						if p.Through != "" {
							kind += "→" + p.Through
						}
					}
					host := p.Host
					if host == "" {
						host = "-"
					}
					rows = append(rows, []string{p.App, state, shortCommit(p.Commit), last, port, kind, host})
				}
				table(w, "APP\tSTATE\tCOMMIT\tLAST REQUEST\tPORT\tKIND\tHOST", rows)
			})
		},
	}
}

func (a *app) previewStopCmd() *cobra.Command {
	return &cobra.Command{
		Use: "stop <app>", Short: "Stop a preview (its proposer or the yard's person)", Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			p, err := st.PreviewStop(c.Context(), args[0], a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), p, func(w io.Writer) {
				fmt.Fprintf(w, "preview %s stopped\n", p.App)
			})
		},
	}
}

func (a *app) previewLogsCmd() *cobra.Command {
	var tail int
	c := &cobra.Command{
		Use: "logs <app>", Short: "Print a preview's captured output", Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			// The row must exist, so a mistyped app is refused
			// rather than printing nothing.
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			if _, err := st.GetPreview(c.Context(), args[0]); err != nil {
				return err
			}
			lines, err := preview.LogTail(cfg.PreviewLog(args[0]), tail)
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), map[string]any{"app": args[0], "lines": lines}, func(w io.Writer) {
				for _, line := range lines {
					fmt.Fprintln(w, line)
				}
			})
		},
	}
	c.Flags().IntVar(&tail, "tail", 100, "how many of the last lines to print")
	return c
}

func (a *app) previewForgetCmd() *cobra.Command {
	return &cobra.Command{
		Use: "forget <app>", Short: "Remove a preview and its approval (the yard's person)", Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			p, err := st.ForgetPreview(c.Context(), args[0], a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), p, func(w io.Writer) {
				fmt.Fprintf(w, "preview %s forgotten\n", p.App)
			})
		},
	}
}
