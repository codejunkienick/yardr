package cli

import (
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// packToolInstallForm is the form of a line's tool install, whichever family
// it is typed under: a tool is a need of a line.
const packToolInstallForm = "yardr line install <line> --tool <tool> [--depot <depot>] -- <program> [args...]"

// noInstallHint is what the operator does for a program a declaration
// needs and names no install for: the yard names it and installs nothing.
const noInstallHint = "install it with the machine's package manager"

// packInstallResult is what yardr pack install did, for --json: the
// pack, the programs it installed, each now on this machine, and the
// programs it left, which the pack names no install for.
type packInstallResult struct {
	Pack      string   `json:"pack"`
	Installed []string `json:"installed"`
	Missing   []string `json:"missing,omitempty"`
}

// packToolInstallResult is what yardr pack install --tool did, for --json.
type packToolInstallResult struct {
	Line   string `json:"line"`
	Tool   string `json:"tool"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// packInstallCmd is yardr pack install <pack> (connector needs) and
// yardr pack install <line> --tool <tool> -- <program> [args...] (a
// line's missing tool). The one-word form rides the pack install run
// card; the --tool form rides the general card. use is the family whose
// help it is.
func (a *app) packInstallCmd(use string) *cobra.Command {
	var tool, depot, bead string
	cmd := &cobra.Command{
		Use:   "install <name>",
		Short: "Install the programs a line or connector needs that this machine lacks",
		Long: `Install the programs a connector's declarations name under needs that
this machine lacks, as the declarations say to get them: each
install is an argv run without a shell, with no credential in its
environment, for at most ` + source.InstallTimeout.String() + `, and it counts as installed only
where the program stands after. A program that is here, by the
variable its declaration names or on PATH, is left alone, and a connector
that needs nothing this machine lacks changes nothing. A program whose
declaration names no install is named as missing and left to the
operator, who installs it with the machine's package manager.

<name> is read as ` + use + ` apply reads it: a bare word is one this
yard has imported or one yardr carries, a path with a separator is
its directory, and a URL is fetched when the command runs. The same
command rides a run card (the install row yardr bead ask --run
takes), which shows each install file whole with its sha256 and
runs exactly those bytes when the operator approves; an install that
names an absolute program is the operator's own and runs here alone.

With --tool, install one tool a line's recorded needs name by running
the program and arguments after -- without a shell, then check the
tool again (including its check command):

  ` + packToolInstallForm + `

This longer form rides the general card: the yardmaster files it with
this machine's install command, and approval runs it detached for at
most ` + source.InstallTimeout.String() + ` and notes the result on the card's bead.`,
		Example: examplesOf(use,
			example{"connector", "install google-mail"},
			example{"line", "install design --tool ffmpeg -- brew install ffmpeg"}),
		Args: func(c *cobra.Command, args []string) error {
			dash := c.ArgsLenAtDash()
			if c.Flags().Changed("tool") {
				if strings.TrimSpace(tool) == "" {
					return fmt.Errorf("--tool requires a tool name: %s", packToolInstallForm)
				}
				if dash < 0 || len(args)-dash < 1 {
					return fmt.Errorf("--tool requires a command after --: %s", packToolInstallForm)
				}
				if dash != 1 {
					return fmt.Errorf("want one line name before --, got %d: %s", dash, packToolInstallForm)
				}
				if strings.TrimSpace(args[dash]) == "" {
					return fmt.Errorf("install program after -- is empty: %s", packToolInstallForm)
				}
				return nil
			}
			if dash >= 0 && len(args) > dash {
				return fmt.Errorf("words after -- require --tool: %s", packToolInstallForm)
			}
			if c.Flags().Changed("depot") {
				return fmt.Errorf("--depot requires --tool: %s", packToolInstallForm)
			}
			if c.Flags().Changed("bead") {
				return fmt.Errorf("--bead requires --tool: %s", packToolInstallForm)
			}
			return cobra.ExactArgs(1)(c, args)
		},
		RunE: func(c *cobra.Command, args []string) error {
			if c.Flags().Changed("tool") {
				dash := c.ArgsLenAtDash()
				return a.packToolInstallRun(c, args[0], tool, depot, bead, args[dash:])
			}
			return a.packInstallRun(c, args[0])
		},
	}
	cmd.Flags().StringVar(&tool, "tool", "", "install this tool need of an applied line with the command after --")
	cmd.Flags().StringVar(&depot, "depot", "", "limit to the line imported into this depot (with --tool)")
	cmd.Flags().StringVar(&bead, "bead", "", "note the install's result on this bead (set by the server when carrying a general card)")
	_ = cmd.Flags().MarkHidden("bead")
	return cmd
}

func sameLineNeed(a, b pack.LineNeed) bool {
	return a.Name == b.Name &&
		a.Env == b.Env &&
		a.Connector == b.Connector &&
		slices.Equal(a.Any, b.Any) &&
		slices.Equal(a.Check, b.Check)
}

// packToolInstallRun runs installArgv without a shell for a tool recorded
// in line's needs, re-checks the tool, and prints one line (or JSON). When
// bead is set (a general card carried detached by the server), it notes the
// success or failure line on bead as the actor it runs as.
func (a *app) packToolInstallRun(c *cobra.Command, line, tool, depot, bead string, installArgv []string) error {
	ctx := c.Context()
	st, err := a.store(ctx)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		if bead != "" {
			if noteErr := st.AddNote(ctx, bead, err.Error(), a.who()); noteErr != nil {
				return fmt.Errorf("%w (also could not note on %s: %v)", err, bead, noteErr)
			}
		}
		return err
	}
	recs, err := st.Packs(ctx)
	if err != nil {
		return fail(err)
	}
	matched := filterPackRecords(recs, line, depot)
	type needHit struct {
		rec  store.PackImport
		need pack.LineNeed
	}
	var hits []needHit
	for _, rec := range matched {
		needs, err := pack.UnmarshalLineNeeds(rec.Needs)
		if err != nil {
			return fail(fmt.Errorf("line %s in %s: %w", rec.Pack, inDepot(rec.Depot), err))
		}
		for _, n := range needs {
			if n.Kind() == pack.LineNeedTool && n.Name == tool {
				hits = append(hits, needHit{rec: rec, need: n})
				break
			}
		}
	}
	if len(hits) == 0 {
		return fail(fmt.Errorf("the line %s does not need %s: yardr line needs %s add %s", line, tool, line, tool))
	}
	need := hits[0].need
	for _, h := range hits[1:] {
		if !sameLineNeed(need, h.need) {
			return fail(fmt.Errorf("line %s defines %s differently across depots: pass --depot <depot>", line, tool))
		}
	}
	groups, err := st.Groups(ctx)
	if err != nil {
		return fail(err)
	}
	allPeerOnly := true
	for _, h := range hits {
		if !pack.RecordGroupsPeerOnly(h.rec, groups) {
			allPeerOnly = false
			break
		}
	}
	if allPeerOnly {
		return fail(fmt.Errorf("line %s is worked only by peer runners: install %s on the peer's machine", line, tool))
	}
	what := fmt.Sprintf("install of %s for line %s (%s)", tool, line, strings.Join(installArgv, " "))
	if err := source.RunInstall(ctx, what, installArgv, (&source.Declaration{}).CommandEnv("")); err != nil {
		return fail(err)
	}
	statuses, err := pack.CheckLineNeeds(ctx, st, []pack.LineNeed{need}, false, true)
	if err != nil {
		return fail(err)
	}
	if len(statuses) == 0 {
		return fail(fmt.Errorf("%s: it answered 0 and %s could not be checked", what, tool))
	}
	status := statuses[0]
	if status.Status != pack.NeedOK {
		if status.Detail != "" {
			return fail(fmt.Errorf("%s: it answered 0 and %s check failed: %s", what, tool, status.Detail))
		}
		if len(need.Check) > 0 && source.NeedPresent(need.SourceNeed()) {
			return fail(fmt.Errorf("%s: it answered 0 and %s check failed", what, tool))
		}
		return fail(fmt.Errorf("%s: it answered 0 and %s is still not on this machine: it installed nothing the yard finds", what, tool))
	}
	msg := fmt.Sprintf("installed %s for line %s: %s", tool, line, pack.FormatLineNeed(status, ""))
	if bead != "" {
		if err := st.AddNote(ctx, bead, msg, a.who()); err != nil {
			return err
		}
	}
	res := packToolInstallResult{
		Line:   line,
		Tool:   tool,
		Status: status.Status,
		Detail: status.Detail,
	}
	return a.out(c.OutOrStdout(), res, func(w io.Writer) {
		fmt.Fprintln(w, msg)
	})
}

// packInstallRun installs what the pack arg names needs and the
// machine lacks, printing each install as it runs.
func (a *app) packInstallRun(c *cobra.Command, arg string) error {
	ctx := c.Context()
	st, err := a.store(ctx)
	if err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	p, err := a.loadPack(c.OutOrStdout(), ctx, st, arg, "", "", cfg.Home)
	if err != nil {
		return err
	}
	type job struct {
		decl *source.Declaration
		need source.Need
		file string // the declaration file, for a relative install's bytes
	}
	var jobs []job
	var missing []string // the programs whose need names no install
	seenProg := map[string]bool{}
	for _, d := range p.Declared {
		if d.Declaration == nil {
			continue
		}
		for _, n := range d.Declaration.MissingNeeds() {
			if seenProg[n.Program] {
				continue
			}
			seenProg[n.Program] = true
			if len(n.Install) == 0 {
				missing = append(missing, n.Program)
				continue
			}
			jobs = append(jobs, job{decl: d.Declaration, need: n, file: d.File})
		}
	}
	res := packInstallResult{Pack: p.Name, Installed: []string{}, Missing: missing}
	if len(jobs) == 0 && len(missing) == 0 {
		return a.out(c.OutOrStdout(), res, func(w io.Writer) {
			fmt.Fprintf(w, "%s %s: every program it declares it needs is on this machine\n", p.Noun(), p.Name)
		})
	}
	for _, j := range jobs {
		var data []byte
		if !strings.HasPrefix(j.need.Install[0], "/") {
			rel := j.need.Install[0]
			if dir := path.Dir(j.file); dir != "." {
				rel = path.Join(dir, rel)
			}
			data, err = p.ReadFile(rel)
			if err != nil {
				return fmt.Errorf("%s %s: the install file %s of %s: %w", p.Noun(), p.Name, j.need.Install[0], j.need.Program, err)
			}
		}
		argv, cleanup, err := source.InstallArgv(j.need, data)
		if err != nil {
			return err
		}
		if !a.json {
			fmt.Fprintf(c.OutOrStdout(), "installing %s for %s %s (%s)...\n", j.need.Program, p.Noun(), p.Name, strings.Join(j.need.Install, " "))
		}
		err = source.InstallNeed(ctx, j.decl, j.need, argv)
		cleanup()
		if err != nil {
			return fmt.Errorf("%s %s: %w", p.Noun(), p.Name, err)
		}
		res.Installed = append(res.Installed, j.need.Program)
	}
	return a.out(c.OutOrStdout(), res, func(w io.Writer) {
		for _, program := range res.Installed {
			fmt.Fprintf(w, "installed %s for %s %s: it is on this machine now\n", program, p.Noun(), res.Pack)
		}
		for _, program := range res.Missing {
			fmt.Fprintf(w, "%s is not on this machine, and %s %s names no install for it: %s\n", program, p.Noun(), res.Pack, noInstallHint)
		}
	})
}
