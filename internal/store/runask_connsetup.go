// The connector setup row of the run-ask list: `connector setup <connector>
// --crew|--group <name> --preset <preset> [--sign-in <choice>]
// [--source-base <base>] --account <source>|new|keep`, stored as pack setup,
// as a connector apply is stored as pack apply. One card carries the whole
// setup of a connector's sources: the apply, the account and the preset's
// grants. The approval records that it is to be carried out (needsCarry)
// and the yard's server carries it out (internal/server/carrysetup.go),
// held then once more to the card the approval saw (HoldConnectorSetup).
// The card is the command, its help line and the yard's own lines, as
// every run card is: no field of an ask is the setup's alone.
package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	bolt "go.etcd.io/bbolt"
	"yardr.dev/yardr/internal/source"
)

// ConnectorSetupUse is the connector setup row as a refusal and the help
// of yardr bead ask name it.
const ConnectorSetupUse = "yardr connector setup <connector> --crew <name>|--group <name> --preset <preset> [--sign-in <choice>] [--source-base <base>] --account <source>|new|keep"

// AccountNew and AccountKeep are the words --account takes beside a
// source's name: an account the secret card gives after the setup, and the
// one the connector's sources hold already.
const (
	AccountNew  = "new"
	AccountKeep = "keep"
)

// ConnectorSetup is a connector setup as the yard reads its command: the
// connector, whom its preset is granted to, the preset with what it grants,
// the base and sign-in, and the account. The carrying out of an approved
// card and yardr connector setup in a terminal both carry out exactly this
// (ConnectorSetupOf).
type ConnectorSetup struct {
	Pack string `json:"pack"`
	// To are the grantees, the groups before the crew members, each in the
	// order of their names.
	To     []Grantee `json:"to"`
	Preset AskPreset `json:"preset"`
	// Base is the region base the connector's calls go to, "" for the
	// declarations' own. SignIn is the sign-in taken of what the
	// connector offers, "" where it offers none or the account is kept.
	Base   string `json:"base,omitempty"`
	SignIn string `json:"sign_in,omitempty"`
	// Account is the source whose account the connector's sources take,
	// AccountNew or AccountKeep. Names are the account's names, File the
	// file they are taken from or kept in ("" for AccountNew), and
	// Sources the carried sources that name the credential, in the
	// connector's order: they all take the one account.
	Account string   `json:"account"`
	Names   []string `json:"names"`
	File    string   `json:"file,omitempty"`
	Sources []string `json:"sources"`
	// Carried are every source the connector carries, in its order.
	Carried []string `json:"carried"`
}

// Grantees are who the setup's grants are for, in words.
func (s ConnectorSetup) Grantees() string { return granteesWord(s.To) }

// granteesWord is who the grants are for, in words: each crew member and
// each group by name.
func granteesWord(to []Grantee) string {
	words := make([]string, len(to))
	for i, t := range to {
		words[i] = granteeShort(t)
	}
	return andList(words)
}

// granteeShort is who a grant is for, in a card's short words.
func granteeShort(t Grantee) string {
	if t.Crew != "" {
		return "crew " + t.Crew
	}
	return "group " + t.Group
}

// parseConnectorSetup reads the words after connector setup into its one
// stored form: the connector, the groups then the crew members each sorted
// once, then --preset, --sign-in, --source-base and --account.
func parseConnectorSetup(rest []string) ([]string, error) {
	const use = ConnectorSetupUse
	args, values, err := runWords(use, "connector setup", "the operator's", rest, map[string]bool{
		"--crew": true, "--group": true, "--preset": true, "--sign-in": true, "--source-base": true, "--account": true})
	if err != nil {
		return nil, err
	}
	switch {
	case len(args) != 1:
		return nil, fmt.Errorf("--run takes %s: one connector, not %d words", use, len(args))
	case len(values["--group"])+len(values["--crew"]) == 0:
		return nil, fmt.Errorf("--run takes %s: it names nobody the grants are for (--crew <name> or --group <name>, at least one)", use)
	case len(values["--preset"]) == 0:
		return nil, fmt.Errorf("--run takes %s: it names no preset (--preset <preset>; yardr connector show %s prints them)", use, args[0])
	case len(values["--account"]) == 0:
		return nil, fmt.Errorf("--run takes %s: it names no account (--account <source> to take a source's, keep to keep the one standing, new to give it after with a secret card)", use)
	}
	for _, flag := range []string{"--preset", "--sign-in", "--source-base", "--account"} {
		if n := len(values[flag]); n > 1 {
			return nil, fmt.Errorf("--run takes %s: one %s, not %d", use, flag, n)
		}
	}
	out := []string{args[0]}
	for _, flag := range []string{"--group", "--crew"} {
		names := slices.Clone(values[flag])
		sort.Strings(names)
		for _, name := range slices.Compact(names) {
			out = append(out, flag, name)
		}
	}
	for _, flag := range []string{"--preset", "--sign-in", "--source-base", "--account"} {
		if v := values[flag]; len(v) == 1 {
			out = append(out, flag, v[0])
		}
	}
	return out, nil
}

// connectorSetupWords is the stored command argv as the setup it names,
// before the yard has read the connector: what the words say and no more.
func connectorSetupWords(argv []string) ConnectorSetup {
	s := ConnectorSetup{Pack: argv[2]}
	for i := 3; i+1 < len(argv); i += 2 {
		switch v := argv[i+1]; argv[i] {
		case "--group":
			s.To = append(s.To, Grantee{Group: v})
		case "--crew":
			s.To = append(s.To, Grantee{Crew: v})
		case "--preset":
			s.Preset.Name = v
		case "--sign-in":
			s.SignIn = v
		case "--source-base":
			s.Base = v
		case "--account":
			s.Account = v
		}
	}
	return s
}

// connectorSetupRead is what the yard reads of a connector setup: the
// setup itself, resolved against the server's reading of the connector,
// and what the card and the gate before carrying are drawn from.
type connectorSetupRead struct {
	setup   ConnectorSetup
	reading *PackReading
	carried []AskSource
	decls   map[string]*source.Declaration
	presets []AskPreset
	offered []string
	minted  bool
	// accounts is the source the card's account Seen key is of, and
	// accountFile the file it holds: the --account source's, or for keep
	// and new the first source's that names the credential.
	accounts    string
	accountFile string
}

// readConnectorSetup reads the stored command argv against the yard: the
// connector through setupCard's core (the server's reading, of kind source,
// within a card's bounds), its preset, its sign-in, its base and its
// account. It refuses what the row refuses, in the words a refusal of the
// ask says.
func (w *wtx) readConnectorSetup(argv []string) (*connectorSetupRead, error) {
	s := connectorSetupWords(argv)
	pack := s.Pack
	r := &connectorSetupRead{setup: s}
	reading, carried, decls, err := w.setupCard(pack)
	if err != nil {
		return nil, err
	}
	r.reading, r.carried, r.decls = reading, carried, decls
	for _, c := range carried {
		d := decls[c.Name]
		if d.BaseTemplate != "" || d.PathTemplate != "" {
			return nil, fmt.Errorf("connector %s: its source %s is called at an address the operator gives (a host or a site): set it up step by step instead (yardr connector check %s shows its plan there): a connector apply card, then the host, the account and the grants in a terminal", pack, c.Name, pack)
		}
		r.setup.Carried = append(r.setup.Carried, c.Name)
	}
	if err := checkSetupBase(pack, carried, decls, s.Base); err != nil {
		return nil, err
	}
	if r.presets, err = setupPresets(pack, reading.Presets, decls); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(r.presets, func(p AskPreset) bool { return p.Name == s.Preset.Name })
	if i < 0 {
		var names []string
		for _, p := range r.presets {
			names = append(names, p.Name)
		}
		return nil, fmt.Errorf("connector %s has no preset %s: it has %s (yardr connector show %s prints what each grants)", pack, s.Preset.Name, strings.Join(names, ", "), pack)
	}
	r.setup.Preset = r.presets[i]
	for _, t := range s.To {
		if err := grantee(w.Tx, t); err != nil {
			return nil, err
		}
	}
	edge, _, _ := EdgeOf(map[string]string{EdgeSetting: w.settingValue(EdgeSetting)})
	ds := make([]*source.Declaration, len(carried))
	for i, c := range carried {
		ds[i] = decls[c.Name]
	}
	r.offered = source.SignInOffer(edge.URL, w.settingValue(HostedSetting) == "true", ds)
	if r.setup.SignIn, err = source.PickSignIn(r.offered, s.SignIn, s.Account == AccountKeep); err != nil {
		return nil, fmt.Errorf("connector %s: %w", pack, err)
	}
	if err := w.readSetupAccount(r); err != nil {
		return nil, err
	}
	return r, nil
}

// readSetupAccount reads the setup's account: the names, the sources that
// take them, and the file the account is taken from or kept in. A source
// named must hold the connector's kind of account in a file of the yard's
// own (accountFrom); keep needs every name in the first such source's file
// already; new needs no part of an account standing for any of them, so
// that grants never go live on a credential no card showed.
func (w *wtx) readSetupAccount(r *connectorSetupRead) error {
	pack := r.setup.Pack
	names, file, given, _, err := w.setupAccount(pack, r.carried, r.decls)
	if err != nil {
		return err
	}
	r.setup.Names = names
	for _, c := range r.carried {
		if r.decls[c.Name].Credential != nil {
			r.setup.Sources = append(r.setup.Sources, c.Name)
		}
	}
	first := r.setup.Sources[0]
	r.minted = r.decls[first].Credential.Minted()
	if w.store == nil || w.store.home == "" {
		return fmt.Errorf("connector %s: this store has no home, so no account file can be read: a setup is proposed from a yard its server runs", pack)
	}
	switch account := r.setup.Account; account {
	case AccountKeep:
		if !given {
			return fmt.Errorf("--account keep: the source %s holds no account to keep (%s does not hold %s): name a source whose account to take (--account <source>), or new to give it after with a secret card", first, file, strings.Join(names, " and "))
		}
		r.setup.File = file
	case AccountNew:
		for _, name := range r.setup.Sources {
			if err := w.noAccountStands(name, names); err != nil {
				return err
			}
		}
	default:
		if slices.Contains(r.setup.Carried, account) {
			return fmt.Errorf("--account %s: the source %s is one connector %s carries: keep the account it holds with --account keep", account, account, pack)
		}
		if file, err = w.accountFrom(r, account); err != nil {
			return err
		}
		r.setup.File, r.accounts, r.accountFile = file, account, file
		return nil
	}
	r.accounts, r.accountFile = first, file
	return nil
}

// noAccountStands refuses --account new where the yard holds any part of an
// account for the source name already: the source with env_file or
// mint_command set, or its file holding any of the account's names.
func (w *wtx) noAccountStands(name string, names []string) error {
	file := source.EnvFile(w.store.home, name)
	src, _, err := sourceIn(w.Tx, name)
	switch {
	case err == nil && (src.EnvFile != "" || src.MintCommand != ""):
		if src.EnvFile != "" {
			file = src.EnvFile
		}
		return newAccountStands(name, file)
	case err == nil:
	case !errors.Is(err, ErrNotFound):
		return err
	}
	f, err := ReadEnvFile(file)
	if err != nil {
		return nil
	}
	for _, n := range names {
		if source.Lookup(f.Env, n) != "" {
			return newAccountStands(name, f.Path)
		}
	}
	return nil
}

func newAccountStands(name, file string) error {
	return fmt.Errorf("source %s already has an account in %s: set it up with --account keep, or remove it with yardr source rm %s first", name, file, name)
}

// accountFrom is the file of the yard source name whose account the setup
// takes: a source the yard has, of the connector's own kind of account,
// whose file holds every account name and is no user's or crew member's own.
// The kind is matched one of two ways. Where both declarations call every
// mint input no secret (source.OpenAccount), the account is addresses alone
// and may feed the connector's mint whatever program the named source runs,
// so long as its file sets no static key; the person approving the card chose
// the source by name, and a pack's mint copy changes bytes with each release.
// Anything else takes the exact match (source.SharesAccount, so a static key
// is never one: one variable name across two services is coincidence, not
// sameness), as a secret input fed to another program would leave the
// program it was given for. A credential a user
// gave for themselves lives in the user's file and is never taken, even
// where a hand-set env_file points a source at it.
func (w *wtx) accountFrom(r *connectorSetupRead, name string) (string, error) {
	first := r.setup.Sources[0]
	if !r.minted {
		return "", fmt.Errorf("--account %s: connector %s's credential is a key of its own, never shared with another source: keep the one standing with --account keep, or give it after with --account new", name, r.setup.Pack)
	}
	src, _, err := sourceIn(w.Tx, name)
	if errors.Is(err, ErrNotFound) {
		return "", fmt.Errorf("--account %s: the yard has no source %s (yardr source list names its sources)", name, name)
	}
	if err != nil {
		return "", err
	}
	firstSetting := ""
	if s, _, err := sourceIn(w.Tx, first); err == nil {
		firstSetting = s.MintCommand
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	byName := map[string]AskSource{}
	for _, c := range r.carried {
		byName[c.Name] = c
	}
	d, err := src.Declaration()
	open := err == nil && source.OpenAccount(r.decls[first], d)
	exact := err == nil && source.SharesAccount(r.decls[first], d, firstSetting, src.MintCommand,
		carriedProgSHA(byName[first]), diskProgSHA(w.store.home, src.Name))
	if !open && !exact {
		return "", fmt.Errorf("--account %s: the source %s holds no account of connector %s's kind: its credential, its mint inputs or its mint is another", name, name, r.setup.Pack)
	}
	file := src.EnvFile
	if file == "" {
		file = source.EnvFile(w.store.home, src.Name)
	}
	f, err := ReadEnvFile(file)
	if err != nil {
		return "", fmt.Errorf("--account %s: the source %s has no account: its file %s is not read", name, name, file)
	}
	for _, n := range r.setup.Names {
		if source.Lookup(f.Env, n) == "" {
			return "", fmt.Errorf("--account %s: the source %s has no account: its file %s does not hold %s", name, name, f.Path, n)
		}
	}
	if !exact {
		for _, n := range r.decls[first].Credential.Envs() {
			if source.Lookup(f.Env, n) != "" {
				return "", fmt.Errorf("--account %s: the source %s's file %s holds a key (%s), which another connector's sources are never pointed at", name, name, f.Path, n)
			}
		}
	}
	owned, err := w.userOwnedFiles()
	if err != nil {
		return "", err
	}
	if userOwnedFile(f.Path, owned, w.store.home) {
		return "", fmt.Errorf("--account %s: the source %s reads a user's or crew member's own file (%s): a person's credential is never taken for a connector", name, name, f.Path)
	}
	return f.Path, nil
}

// ConnectorAccountSeen is what a setup card keeps of the account in a file,
// for the approval and the carrying out to hold the file to: the account's
// names with the values the file holds where the credential is minted (its
// inputs, an address and no secret), and only which names are set where it
// is a key of its own, so no note holds a digest of a key. A file that is
// not read holds none.
func ConnectorAccountSeen(file string, names []string, minted bool) string {
	var pairs []string
	f, err := ReadEnvFile(file)
	if err != nil {
		return seen(pairs)
	}
	for _, n := range slices.Sorted(slices.Values(names)) {
		v := source.Lookup(f.Env, n)
		switch {
		case v == "":
		case minted:
			pairs = append(pairs, n+"="+v)
		default:
			pairs = append(pairs, n)
		}
	}
	return seen(pairs)
}

// checkConnectorSetup is setting up a connector's own check as the asker:
// the operator's, proposable where the server registered its reading, then
// what the row refuses of the yard as it stands.
func checkConnectorSetup(ctx context.Context, w *wtx, run AskRun, actor string) error {
	pack := run.Argv[2]
	if w.packReaderOf() == nil {
		return fmt.Errorf("%s: no server has registered its reading of what yardr embeds on this store, so no card can be written from the binary that runs the yard: a setup is proposed from a yard its server runs", pack)
	}
	if err := w.may(ctx, actor, ActSetUpPackSources, Object{Kind: KindPack, Name: pack, Ask: Askable}); err != nil {
		return err
	}
	_, err := w.readConnectorSetup(run.Argv)
	return err
}

// connectorSetupCard is the setup's card: the connector as the server read
// it, what each source brings, the account, the sign-in and the grants, in
// the yard's sentences, with what the yard held of each thing they name.
func (w *wtx) connectorSetupCard(run AskRun, asking bool) (AskRun, error) {
	r, err := w.readConnectorSetup(run.Argv)
	if err != nil {
		return AskRun{}, err
	}
	pack, reading := r.setup.Pack, r.reading
	seenMap := map[string]string{
		"pack " + pack:              reading.Label,
		"pack " + pack + " build":   reading.Build,
		"pack " + pack + " bytes":   packBytesSeen(&PackReading{Sources: r.carried}),
		"pack " + pack + " presets": setupPresetsSeen(r.presets),
	}
	names := slices.Clone(r.setup.Carried)
	if r.setup.Account != AccountKeep && r.setup.Account != AccountNew {
		names = append(names, r.setup.Account)
	}
	for _, name := range names {
		key := "source " + name
		if src, _, err := sourceIn(w.Tx, name); err == nil {
			if seenMap[key], err = w.sourceSeen(src); err != nil {
				return AskRun{}, err
			}
		} else if !errors.Is(err, ErrNotFound) {
			return AskRun{}, err
		} else if i := slices.IndexFunc(r.carried, func(c AskSource) bool { return c.Name == name }); i >= 0 {
			seenMap[key] = ""
			if len(r.carried[i].Inventory) > 0 {
				seenMap[key] = seen("no source", r.carried[i].Inventory)
			}
		}
	}
	seenMap["account "+r.accounts] = ConnectorAccountSeen(r.accountFile, r.setup.Names, r.minted)
	for _, t := range r.setup.To {
		_, fingerprint, err := w.granteeSeen(t)
		if err != nil {
			return AskRun{}, err
		}
		seenMap[t.seenKey()] = fingerprint
	}
	does, err := w.connectorSetupDoes(r)
	if err != nil {
		return AskRun{}, err
	}
	if len(does) > MaxRunSourceCardLines {
		return AskRun{}, fmt.Errorf("connector %s: its setup card would run to %d lines: a card is read whole, so set it up step by step instead (yardr connector check %s shows its plan there): a connector apply card, an account card per source, and a grant card per source and kind", pack, len(does), pack)
	}
	return AskRun{Argv: run.Argv, Does: does, Seen: seenMap, Carried: r.carried,
		Back: connectorSetupBack(r.setup), BackBy: "the operator",
		Pack: &AskPack{Name: pack, Kind: reading.Kind, Label: reading.Label}}, nil
}

// connectorSetupDoes is the setup card's sentences: the connector line,
// each source as the apply card renders it, the account, the sign-in and
// the credential's own sign-in steps, the programs this machine lacks,
// and the preset's grants to whom.
func (w *wtx) connectorSetupDoes(r *connectorSetupRead) ([]string, error) {
	s := r.setup
	adds, replaces, files, commands, err := w.packSourceCounts(r.carried, r.decls)
	if err != nil {
		return nil, err
	}
	var clauses []string
	if adds > 0 {
		clauses = append(clauses, "adds "+countNoun(adds, "source"))
	}
	if replaces > 0 {
		clauses = append(clauses, "replaces "+countNoun(replaces, "source"))
	}
	if files > 0 {
		clauses = append(clauses, fmt.Sprintf("copies %s (%s)", countNoun(files, "command file"), countNoun(commands, "command")))
	} else {
		clauses = append(clauses, "copies no command files")
	}
	does := []string{fmt.Sprintf("connector %s (%s), into the yard: it %s, and changes nothing else. It makes no hook.",
		s.Pack, r.reading.Label, strings.Join(clauses, " and "))}
	for _, c := range r.carried {
		chose := ""
		if d := r.decls[c.Name]; s.Base != "" && len(d.Bases) > 0 {
			chose = s.Base
		}
		lines, err := w.packOneSourceDoes(c, r.decls[c.Name], true, chose)
		if err != nil {
			return nil, err
		}
		does = append(does, lines...)
	}
	names := strings.Join(s.Names, " and ")
	switch s.Account {
	case AccountKeep:
		does = append(does, fmt.Sprintf("the account %s: kept as %s holds it.", names, s.File))
	case AccountNew:
		does = append(does, fmt.Sprintf("the account %s: none is set. A secret card for the source %s gives it after (yardr bead ask <bead> - --secret %s); until then its calls fail with no credential.", names, s.Sources[0], s.Sources[0]))
	default:
		line := fmt.Sprintf("the account %s: taken from the source %s, whose file %s holds it: %s pointed at that file.", names, s.Account, s.File, andList(sourceWords(s.Sources)))
		if c := r.decls[s.Sources[0]].Credential; c != nil && len(c.MintCommand) > 0 {
			line += fmt.Sprintf(" It is fed to %s's mint, %s.", s.Sources[0], strings.Join(c.MintCommand, " "))
		}
		does = append(does, line)
	}
	if len(r.offered) > 0 {
		does = append(does, source.SignInLine(s.SignIn, r.offered, w.settingValue(HostedSetting) == "true"))
	}
	if login := packLogin(r.decls, r.carried); login != nil {
		does = append(does, loginStepLines(login.Run, login.Paste)...)
	}
	does = append(does, missingNeedLines(r.decls, r.carried, s.Pack)...)
	for _, g := range s.Preset.Grants {
		does = append(does, fmt.Sprintf("grants the preset %s to %s: %s of the source %s.", s.Preset.Name, granteesWord(s.To), strings.Join(g.Calls, ", "), g.Source))
	}
	for i := range does {
		does[i] = safeSourceCardLine(does[i])
	}
	return does, nil
}

// sourceWords names each source as a sentence does: "the source <name>".
func sourceWords(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "the source " + n
	}
	return out
}

// connectorSetupBack is what takes the setup back: each grant of the preset
// revoked, then each source the connector carries removed.
func connectorSetupBack(s ConnectorSetup) string {
	var parts []string
	for _, t := range s.To {
		flag := "--group " + t.Group
		if t.Crew != "" {
			flag = "--crew " + t.Crew
		}
		for _, g := range s.Preset.Grants {
			for _, call := range g.Calls {
				parts = append(parts, fmt.Sprintf("yardr source revoke %s %s %s", g.Source, call, flag))
			}
		}
	}
	for _, name := range s.Carried {
		parts = append(parts, "yardr source rm "+name)
	}
	return strings.Join(parts, "; ")
}

// connectorSetupWeight is the setup card's weight: it takes an account,
// so it gives a credential whichever account it names; outside where the
// preset grants an update call; and code where it lets a file be sent to
// a program.
func connectorSetupWeight(w *wtx, run AskRun) ([]AskWeight, error) {
	s := connectorSetupWords(run.Argv)
	out := []AskWeight{weighs(WeightCredential, fmt.Sprintf("the account of connector %s (--account %s)", s.Pack, s.Account))}
	r, err := w.readConnectorSetup(run.Argv)
	if err != nil {
		return nil, err
	}
	var outside, programs []string
	for _, g := range r.setup.Preset.Grants {
		d := r.decls[g.Source]
		if ups := updatesOf(d, g.Calls); len(ups) > 0 {
			outside = append(outside, fmt.Sprintf("the preset %s lets %s call %s of %s (%s)", s.Preset.Name, granteesWord(s.To), andList(ups), g.Source, anUpdate(ups)))
		}
		if ups := programsOf(d, g.Calls); len(ups) > 0 {
			programs = append(programs, fmt.Sprintf("the preset %s lets %s send a file to %s through %s with no card, a program it will run", s.Preset.Name, granteesWord(s.To), g.Source, andList(ups)))
		}
	}
	if len(outside) > 0 {
		out = append(out, weighs(WeightOutside, strings.Join(outside, "; ")))
	}
	if len(programs) > 0 {
		out = append(out, weighs(WeightCode, strings.Join(programs, "; ")))
	}
	carried, err := w.carriedWeight(run.Carried)
	if err != nil {
		return nil, err
	}
	// A setup brings the connector's command files as part of the whole
	// setup, even where their bytes match the copies that stand already:
	// source add and pack apply weigh only files that are new or changed.
	var files []string
	for _, c := range run.Carried {
		for _, f := range c.Files {
			files = append(files, fmt.Sprintf("%s of %s", f.Program, c.Name))
		}
	}
	if len(files) > 0 && !slices.ContainsFunc(carried, func(w AskWeight) bool { return w.Class == WeightCode }) {
		carried = append(carried, weighs(WeightCode, "the command file "+andList(files)))
	}
	return append(out, carried...), nil
}

// connectorSetupStale says why a setup approval is refused: the
// connector's bytes moved or another embeds it (a build alone is no
// reason), its presets moved, a source it carries or takes the account of
// moved, the account file holds another account, a grantee moved, or the
// sentences read otherwise now.
func (w *wtx) connectorSetupStale(seq uint64, was, now AskRun) error {
	name := was.Argv[2]
	labelKey, bytesKey, presetsKey, buildKey := "pack "+name, "pack "+name+" bytes", "pack "+name+" presets", "pack "+name+" build"
	carded := CardedAt(seq, was.Seen[labelKey], now.Seen[labelKey], was.Seen[buildKey], now.Seen[buildKey])
	if LabelWithoutBuild(was.Seen[labelKey], was.Seen[buildKey]) != LabelWithoutBuild(now.Seen[labelKey], now.Seen[buildKey]) ||
		was.Seen[bytesKey] != now.Seen[bytesKey] {
		return fmt.Errorf("%s, whose connector differs. %s", carded, nothingRan)
	}
	if was.Seen[presetsKey] != now.Seen[presetsKey] {
		return fmt.Errorf("%s, whose presets differ. %s", carded, nothingRan)
	}
	for _, key := range slices.Sorted(maps.Keys(was.Seen)) {
		if was.Seen[key] == now.Seen[key] {
			continue
		}
		if src, ok := strings.CutPrefix(key, "source "); ok {
			i := slices.IndexFunc(was.Carried, func(c AskSource) bool { return c.Name == src })
			if i >= 0 {
				var nowInv []AskInventory
				if j := slices.IndexFunc(now.Carried, func(c AskSource) bool { return c.Name == src }); j >= 0 {
					nowInv = now.Carried[j].Inventory
				}
				if moved := inventoryMoved(was.Carried[i].Inventory, nowInv); moved != "" {
					return fmt.Errorf("ask %d was written when the source %s's copies stood as carded: %s since. %s", seq, src, moved, nothingRan)
				}
			}
			if was.Seen[key] == "" {
				return fmt.Errorf("ask %d was written when the source %s was not in the yard: it was added since. %s", seq, src, nothingRan)
			}
			if err := w.staleSource(seq, src, AskRun{Seen: was.Seen}, AskRun{Seen: now.Seen}); err != nil {
				return err
			}
			return fmt.Errorf("ask %d was written when the source %s was another: its declaration, its %s or its %s was changed since. %s", seq, src, SourceEnvFile, SourceMintCommand, nothingRan)
		}
		if src, ok := strings.CutPrefix(key, "account "); ok {
			return fmt.Errorf("ask %d was written when the account file of the source %s held the account as carded: it holds another since. %s", seq, src, nothingRan)
		}
	}
	for _, t := range connectorSetupWords(was.Argv).To {
		if key := t.seenKey(); was.Seen[key] == now.Seen[key] {
			continue
		}
		if t.Crew != "" {
			e := lastEvent(w.Tx, "crew_defined", naming("crew", t.Crew))
			return fmt.Errorf("ask %d was written when the crew member %s was another: its config was changed since%s. %s", seq, t.Crew, since(e), nothingRan)
		}
		e := lastEvent(w.Tx, "group_set", naming("name", t.Group))
		return fmt.Errorf("ask %d was written when the group %s was another: its config was changed since%s. %s", seq, t.Group, since(e), nothingRan)
	}
	// The first sentence names the label, build and all: when the cards
	// read alike without it, the build moved alone and the approval runs.
	wasDoes := setupDoesForStale(was.Does, was.Seen[labelKey], was.Seen[buildKey])
	nowDoes := setupDoesForStale(now.Does, now.Seen[labelKey], now.Seen[buildKey])
	if slices.Equal(wasDoes, nowDoes) && was.Back == now.Back && was.BackBy == now.BackBy {
		return nil
	}
	return staleCard(seq, AskRun{Does: wasDoes}, AskRun{Does: nowDoes})
}

// runConnectorSetup records a setup approval as approved, to be carried
// out: the yard's server applies, keys and grants after this write, and
// nothing of the setup is written here.
func runConnectorSetup(ctx context.Context, w *wtx, run AskRun, actor string, by *approvedOn) (string, error) {
	return CarryPending, nil
}

// connectorSetupGate is the gate before a setup's first write, run outside
// the store write by ConnectorSetupOf for an approved carry or a terminal
// command: an account taken from a source or kept is tried with the
// connector's check call, so a key the service refuses is never carried.
// A new account and a connector with no check call try nothing.
func connectorSetupGate(ctx context.Context, s *Store, argv []string) error {
	var job *setupCheck
	err := s.read(func(tx *bolt.Tx) error {
		w := &wtx{Tx: tx, store: s, home: s.home}
		r, err := w.readConnectorSetup(argv)
		if err != nil {
			return err
		}
		job = r.check()
		return nil
	})
	if err != nil {
		return err
	}
	return runSetupCheck(ctx, job)
}

// check is the try the gate makes: the first source that names the
// credential, at the base the setup chose, with the read credential the
// account's file holds. Nil where there is none to try.
func (r *connectorSetupRead) check() *setupCheck {
	if r.setup.Account == AccountNew || r.setup.File == "" {
		return nil
	}
	first := r.setup.Sources[0]
	d := r.decls[first]
	if d.Check == "" {
		return nil
	}
	f, err := ReadEnvFile(r.setup.File)
	if err != nil {
		return nil
	}
	cred := source.Lookup(f.Env, d.Credential.Env)
	if cred == "" {
		return nil
	}
	var files []AskFile
	for _, c := range r.carried {
		if c.Name == first {
			files = c.Files
		}
	}
	return &setupCheck{d: d.WithBase(r.setup.Base), cred: cred, files: files}
}

// ConnectorSetupOf is the connector setup the command argv names, as actor
// may carry it out: the row's check as actor (the operator's, and what it
// refuses of the yard), the gate before carrying, and the setup resolved
// against the server's reading of the connector. The carrying out of an
// approved card reads it after HoldConnectorSetup, and yardr connector
// setup in a terminal before it writes anything.
func (s *Store) ConnectorSetupOf(ctx context.Context, argv []string, actor string) (*ConnectorSetup, error) {
	c, stored, err := parseRow(argv)
	if err == nil && !slices.Equal(c.words, []string{"pack", "setup"}) {
		err = errNotRow
	}
	if err == errNotRow {
		return nil, fmt.Errorf("%s is no connector setup: %s", runCommandLine(argv), ConnectorSetupUse)
	}
	if err != nil {
		return nil, err
	}
	var out ConnectorSetup
	err = s.read(func(tx *bolt.Tx) error {
		w := &wtx{Tx: tx, store: s, home: s.home}
		if err := checkConnectorSetup(ctx, w, AskRun{Argv: stored}, actor); err != nil {
			return err
		}
		r, err := w.readConnectorSetup(stored)
		if err != nil {
			return err
		}
		out = r.setup
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := connectorSetupGate(ctx, s, stored); err != nil {
		return nil, err
	}
	return &out, nil
}

// HoldConnectorSetup holds the approved setup run, the ask seq, to the card
// its approval saw, at carry time: the card is drawn again from its command,
// as the approval drew it, and where what the yard holds differs from what
// the card was held to, the row's stale words say why, and nothing is to be
// applied. The carrying out calls it before its first write, so that a
// connector, an account file or a grantee changed between the approval and
// the carrying out stops the carrying out whole.
func (s *Store) HoldConnectorSetup(ctx context.Context, seq uint64, run AskRun) error {
	return s.read(func(tx *bolt.Tx) error {
		w := &wtx{Tx: tx, store: s, home: s.home}
		card, err := w.connectorSetupCard(run, false)
		if err != nil {
			return fmt.Errorf("ask %d: %w", seq, err)
		}
		if !sameMap(card.Seen, run.Seen) || !slices.Equal(card.Does, run.Does) || card.Back != run.Back {
			if err := w.connectorSetupStale(seq, run, card); err != nil {
				return carryHeld(err)
			}
		}
		return nil
	})
}

// carryHeld is a stale refusal as the carrying out says it: the ask is
// approved already, so the approval's advice to decline it is no part of
// it, and the carrying out adds what it applied, which is nothing.
func carryHeld(err error) error {
	return errors.New(strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(err.Error(), nothingRan)), "."))
}
