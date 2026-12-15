package cli

// yardr connector setup: the setup a connector setup run card proposes,
// carried out in a terminal by the operator, with the card's flags and in
// the order the server carries out an approved card (apply, base, account,
// sign-in, grants), each write under its own check.

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

func (a *app) connectorSetupCmd() *cobra.Command {
	var crew, groups []string
	var preset, signIn, base, account string
	cmd := &cobra.Command{
		Use:   "setup <connector> --crew <name>|--group <name> --preset <preset> --account <source>|new|keep",
		Short: "Set up a connector: apply it, take its account, grant a preset's calls",
		Long: `Sets up a connector as one step, as the operator: applies it (as
yardr connector apply does), sets each source that declares region bases to
--source-base where one is given, takes the account, sets the sign-in where
the connector offers one, and grants the preset's calls to each crew member
and group named. It is the same setup a run card of it proposes (the line
R: connector setup ... of yardr bead ask <id> -), which the operator approves
and the yard carries out in the same order.

--account names where the account comes from:

  <source>  a source the yard has whose file holds an account of the
            connector's kind: each source of the connector that names the
            credential is pointed at that file. A key of a source's own is
            never taken from another source.
  keep      the account the connector's source holds already.
  new       no account is set. Give it after with a secret card (yardr
            bead ask <bead> - --secret <source>) or yardr source key
            <source>; until it lands, the connector's calls fail with no
            credential. One that never comes leaves a granted source with
            no credential: yardr source check <source> says so, and yardr
            source revoke for each grant and yardr source rm <source> take
            it back. new is refused where the yard holds any part of an
            account for a source of the connector already.

A kept account or one taken from a source is tried with the connector's check
call first, where it names one, and nothing is written when the service
refuses it. A connector whose source is called at an address the operator
gives (a host or a site) is set up step by step instead. Only the operator
sets a connector up: the command is refused from a crew member's pane or a
bead's, whatever --actor says.`,
		Example: `  yardr connector setup acme --crew yardmaster --preset read --account new
  yardr connector setup acme --group builders --preset drafts --account acme-work`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			argv := []string{"pack", "setup", args[0]}
			for _, g := range groups {
				argv = append(argv, "--group", g)
			}
			for _, cm := range crew {
				argv = append(argv, "--crew", cm)
			}
			for _, f := range []struct{ flag, value string }{{"--preset", preset}, {"--sign-in", signIn}, {"--source-base", base}, {"--account", account}} {
				if f.value != "" {
					argv = append(argv, f.flag, f.value)
				}
			}
			return a.connectorSetup(c, argv)
		},
	}
	cmd.Flags().StringArrayVar(&crew, "crew", nil, "grant the preset's calls to this crew member (repeatable; at least one of --crew and --group)")
	cmd.Flags().StringArrayVar(&groups, "group", nil, "grant the preset's calls to this group's sessions (repeatable; at least one of --crew and --group)")
	cmd.Flags().StringVar(&preset, "preset", "", "the connector's preset whose calls are granted (yardr connector show <connector> prints them)")
	cmd.Flags().StringVar(&signIn, "sign-in", "", "the sign-in, where the connector offers one: yardr or gws (yardr by default, gws by default on a hosted yard); with --account keep and none named, each source's mint is left as it is")
	cmd.Flags().StringVar(&base, "source-base", "", "the region base the connector's calls go to, for a connector whose sources declare bases")
	cmd.Flags().StringVar(&account, "account", "", "where the account comes from: a source the yard has, keep, or new")
	return cmd
}

// connectorSetup carries out the connector setup argv names, as the
// operator, in the server's order.
func (a *app) connectorSetup(c *cobra.Command, argv []string) error {
	ctx := c.Context()
	st, err := a.store(ctx)
	if err != nil {
		return err
	}
	name := argv[2]
	// Whose this is, before anything is read or written: a crew member's
	// pane or a bead's is refused by its pane, whatever --actor says.
	if err := st.May(ctx, a.who(), store.ActApplyPack, store.Object{Kind: store.KindPack, Name: name}); err != nil {
		return err
	}
	if first := firstDeclared(name); first != "" {
		if err := st.May(ctx, a.who(), store.ActGrantSource, store.Object{Kind: store.KindSource, Name: first}); err != nil {
			return err
		}
	}
	setup, err := st.ConnectorSetupOf(ctx, argv, a.who())
	if err != nil {
		return err
	}
	if err := st.May(ctx, a.who(), store.ActGrantSource, store.Object{Kind: store.KindSource, Name: setup.Carried[0]}); err != nil {
		return err
	}
	w := c.OutOrStdout()
	imp, err := a.planImport(w, c.ErrOrStderr(), ctx, "connector setup", name, &importFlags{yes: true}, "", nil)
	if imp == nil || err != nil {
		return err
	}
	if err := imp.apply(w, ctx, a, nil, nil); err != nil {
		return err
	}
	for _, step := range []func(context.Context, io.Writer, store.API, *store.ConnectorSetup) error{
		a.connectorSetupBase, a.connectorSetupAccount, a.connectorSetupSignIn, a.connectorSetupGrants,
	} {
		if err := step(ctx, w, st, setup); err != nil {
			return err
		}
	}
	return nil
}

// firstDeclared is the first source the connector name declares, read from
// the binary, "" where yardr embeds no connector of that name: the source
// the up-front grant check names before the yard is read. A connector the
// operator applied from a directory is checked once the setup is read.
func firstDeclared(name string) string {
	sub, err := fs.Sub(packs.FS, name)
	if err != nil {
		return ""
	}
	p, err := pack.Load(sub, packs.Embedded)
	if err != nil || len(p.Declared) == 0 {
		return ""
	}
	return p.Declared[0].Name
}

// connectorSetupBase sets each source of the connector that declares region
// bases to the one the setup names, as the carrying out's base step does.
func (a *app) connectorSetupBase(ctx context.Context, w io.Writer, st store.API, setup *store.ConnectorSetup) error {
	if setup.Base == "" {
		return nil
	}
	for _, name := range setup.Carried {
		src, err := st.GetSource(ctx, name)
		if err != nil {
			return err
		}
		d, err := src.Declaration()
		if err != nil {
			return err
		}
		if len(d.Bases) == 0 {
			continue
		}
		saved, err := st.SetSource(ctx, name, store.SourceBase, setup.Base, a.who())
		if err != nil {
			return fmt.Errorf("connector %s is applied, but the base of source %s was not set: %w", setup.Pack, name, err)
		}
		url, _ := d.BaseURL(saved.Base)
		fmt.Fprintf(w, "source %s: calls go to %s (base %s)\n", saved.Name, url, saved.Base)
	}
	return nil
}

// connectorSetupAccount takes the account as the carrying out's account
// step does: the sources that name the credential pointed at the file of the
// source named, the file kept, or nothing written for an account given
// after.
func (a *app) connectorSetupAccount(ctx context.Context, w io.Writer, st store.API, setup *store.ConnectorSetup) error {
	names := strings.Join(setup.Names, " and ")
	switch setup.Account {
	case store.AccountNew:
		fmt.Fprintf(w, "the account %s is not set: give it with yardr source key %s %s, or a secret card (yardr bead ask <bead> - --secret %s)\n",
			names, setup.Sources[0], strings.Join(setup.Names, " "), setup.Sources[0])
		return nil
	case store.AccountKeep:
		fmt.Fprintf(w, "the account %s is kept in %s\n", names, setup.File)
		return nil
	}
	for _, src := range setup.Sources {
		if _, err := st.SetSource(ctx, src, store.SourceEnvFile, setup.File, a.who()); err != nil {
			return fmt.Errorf("connector %s is applied, but the source %s was not pointed at %s: %w", setup.Pack, src, setup.File, err)
		}
	}
	fmt.Fprintf(w, "the account %s is set in %s, the source %s's\n", names, setup.File, setup.Account)
	return nil
}

// connectorSetupSignIn sets the sign-in as the carrying out's sign-in step
// does: yardr probes every source through the edge before any hosted mint
// is set; gws clears a mint override so the connector's own mint stands.
func (a *app) connectorSetupSignIn(ctx context.Context, w io.Writer, st store.API, setup *store.ConnectorSetup) error {
	switch setup.SignIn {
	case source.SignInGWS:
		for _, name := range setup.Carried {
			src, err := st.GetSource(ctx, name)
			if err != nil {
				return err
			}
			if src.MintCommand == "" {
				continue
			}
			if _, err := st.SetSource(ctx, name, store.SourceMintCommand, "", a.who()); err != nil {
				return fmt.Errorf("connector %s is applied, but the connector's own mint was not restored for source %s: %w", setup.Pack, name, err)
			}
			fmt.Fprintf(w, "source %s: mint restored to the connector's own mint\n", name)
		}
	case source.SignInYardr:
		settings, err := st.Settings(ctx)
		if err != nil {
			return err
		}
		edge, connected, err := store.EdgeOf(settings)
		if err != nil {
			return err
		}
		if !connected {
			return fmt.Errorf("connector %s is applied, but the hosted mint was not set: this yard is connected to no edge", setup.Pack)
		}
		cfg, err := a.config()
		if err != nil {
			return err
		}
		return a.hostedMints(ctx, w, st, cfg, edge.URL, setup)
	}
	return nil
}

// hostedMints probes every source of the setup through the edge at addr,
// then sets each one's hosted mint: a connector of two sources stands half
// set for neither.
func (a *app) hostedMints(ctx context.Context, w io.Writer, st store.API, cfg *config.Config, addr string, setup *store.ConnectorSetup) error {
	type declared struct {
		src store.Source
		d   *source.Declaration
	}
	var all []declared
	for _, name := range setup.Carried {
		src, err := st.GetSource(ctx, name)
		if err != nil {
			return err
		}
		d, err := src.Declaration()
		if err != nil {
			return err
		}
		if err := a.probeHosted(ctx, st, cfg, addr, *src, d); err != nil {
			return fmt.Errorf("connector %s is applied, but the hosted mint was not set: source %s: %w", setup.Pack, name, err)
		}
		all = append(all, declared{*src, d})
	}
	for _, s := range all {
		command, err := a.setHosted(ctx, st, addr, s.src.Name)
		if err != nil {
			return fmt.Errorf("connector %s is applied, but the hosted mint was not set: %w", setup.Pack, err)
		}
		fmt.Fprintf(w, "source %s: mint set to %s\n", s.src.Name, command)
	}
	return nil
}

// connectorSetupGrants grants the preset's calls to each grantee as the
// carrying out's grants step does, running past a call held already.
func (a *app) connectorSetupGrants(ctx context.Context, w io.Writer, st store.API, setup *store.ConnectorSetup) error {
	for _, t := range setup.To {
		for _, g := range setup.Preset.Grants {
			src, err := st.GetSource(ctx, g.Source)
			if err != nil {
				return err
			}
			d, err := src.Declaration()
			if err != nil {
				return err
			}
			grants, err := st.SourceGrants(ctx, g.Source)
			if err != nil {
				return err
			}
			held := store.SourceGrant{Grantee: t}
			for _, h := range grants {
				if h.Grantee == t && h.As == "" {
					held = h
				}
			}
			for _, call := range g.Calls {
				if call == store.GrantRead && slices.Contains(held.Calls, store.GrantRead) {
					continue
				}
				if cc, ok := d.Call(call); ok && held.Covers(cc, "") {
					continue
				}
				given, err := st.GrantSource(ctx, g.Source, call, t, "", a.who())
				if err != nil {
					return fmt.Errorf("connector %s is applied, but granting %s of the source %s to %s failed: %w", setup.Pack, call, g.Source, t, err)
				}
				held = *given
			}
			fmt.Fprintf(w, "%s may call %s: %s\n", held.Holder(), g.Source, held.Words(d))
		}
	}
	return nil
}
