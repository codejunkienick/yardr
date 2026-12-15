package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// carrySetupSignIn carries the selected sign-in into the connector's sources:
// yardr probes every source through the edge before setting any hosted mint;
// gws clears a prior mint override so the declaration's own mint stands. A
// setup that took none (a card that offered no choice, or a kept account)
// leaves its mint as it was.
func (c *carrier) carrySetupSignIn(ctx context.Context, rec *store.Carry, setup *store.ConnectorSetup) ([]string, string) {
	if setup.SignIn == source.SignInGWS {
		return c.carrySetupGWS(ctx, rec, setup)
	}
	if setup.SignIn != source.SignInYardr {
		return nil, ""
	}
	client, edge, yard, err := c.memberDoor(ctx)
	fail := func(why string) ([]string, string) {
		return nil, setupSignInFailure(setup, edge.URL, why)
	}
	if err != nil {
		return fail(err.Error())
	}
	for _, name := range setup.Carried {
		src, err := c.st.GetSource(ctx, name)
		var d *source.Declaration
		if err == nil {
			d, err = src.Declaration()
		}
		if err == nil {
			err = client.ProbeMint(ctx, edge.Key, yard, c.home, *src, d)
		}
		// The edge's refusal is asked what it says, never by the type that
		// carries it: an account that connected nothing is told the page.
		var gone interface{ NotConnected() bool }
		switch {
		case errors.As(err, &gone) && gone.NotConnected():
			return fail("connect first at " + source.HostedConnectURL(edge.URL))
		case err != nil:
			return fail(fmt.Sprintf("source %s: %v", name, err))
		}
	}
	var lines []string
	for _, name := range setup.Carried {
		command, err := client.SetMint(ctx, c.st, name, rec.Actor)
		if err != nil {
			return fail(err.Error())
		}
		lines = append(lines, fmt.Sprintf("source %s: mint set to %s", name, command))
	}
	return lines, ""
}

// carrySetupGWS restores each source's declared mint where an earlier setup
// or terminal command overrode it, so choosing gws takes the connector's own
// login path even after a hosted mint was set.
func (c *carrier) carrySetupGWS(ctx context.Context, rec *store.Carry, setup *store.ConnectorSetup) ([]string, string) {
	var lines []string
	for _, name := range setup.Carried {
		src, err := c.st.GetSource(ctx, name)
		if err != nil {
			return nil, setupGWSFailure(setup, name, err.Error())
		}
		if src.MintCommand == "" {
			continue
		}
		after, err := c.st.SetSource(ctx, name, store.SourceMintCommand, "", rec.Actor)
		if err != nil {
			return nil, setupGWSFailure(setup, name, err.Error())
		}
		if after == nil || after.MintCommand != "" {
			return nil, setupGWSFailure(setup, name, "the connector's own mint did not stand after clearing the override")
		}
		lines = append(lines, fmt.Sprintf("source %s: mint restored to the connector's own mint", name))
	}
	return lines, ""
}

// setupSignInFailure words a sign-in step that stopped on why: what stands, the
// apply and the account, and the commands that finish it: the setup command
// that probes and sets the hosted mint once the account is connected at the
// edge, then the grants the card chose, which the step stopped before.
func setupSignInFailure(setup *store.ConnectorSetup, edge, why string) string {
	if edge == "" {
		edge = "<edge-url>"
	}
	return fmt.Sprintf("%s, but the hosted mint was not set: %s. Finish it with yardr edge setup-google %s in a terminal, or keep the connector's own mint with --sign-in gws on a new setup card; then grant the preset's calls: %s.",
		setupStands(setup), why, edge, strings.Join(setupGrantCommands(setup), "; "))
}

// setupGWSFailure names how to restore the connector's mint and finish the
// grants when clearing a prior override fails.
func setupGWSFailure(setup *store.ConnectorSetup, name, why string) string {
	return fmt.Sprintf("%s, but the connector's own mint was not restored for source %s: %s. Finish it with yardr source set %s mint_command= in a terminal, then grant the preset's calls: %s.",
		setupStands(setup), name, why, name, strings.Join(setupGrantCommands(setup), "; "))
}
