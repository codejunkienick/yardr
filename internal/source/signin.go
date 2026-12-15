package source

import (
	"fmt"
	"slices"
	"strings"
)

// The sign-in a setup card offers beside the preset pick, for a connector
// whose sources the edge can mint for: the card's own choice of where each
// token comes from. The store keeps the choice and the pick and decides
// nothing of what it says, which is the provider's.
const (
	// SignInYardr is yardr's own connection at the edge: the person connects
	// the account on the edge's page, and the yard asks the edge for each
	// token (the hosted mint).
	SignInYardr = "yardr"
	// SignInGWS is the login of the gws program on the yard's machine, which
	// the connector's own mint turns into each token.
	SignInGWS = "gws"
)

// HostedConnectURL is the edge's page for connecting the account the hosted
// mint mints for. The disclosure page shows what the hosted mint will ask for
// before the person approves it with the provider.
func HostedConnectURL(addr string) string { return addr + "/connectors/google" }

// HostedMintCommand is the mint_command line that makes the hosted mint of a
// source through the edge addr, in the words HostedGoogleMint reads back.
func HostedMintCommand(addr, source string) string {
	return "yardr edge mint-google " + addr + " " + source
}

// SignInOffer is the sign-in choices the setup card offers for decls on a yard
// connected to the edge at edge ("" where it is not), hosted where the yard is
// a hosted one. On a yard that is not hosted, it offers yardr first and gws
// second when edge is set and every source declares a hosted account input and
// the scopes the hosted mint must see granted, and none otherwise. On a hosted
// yard it offers gws first, and yardr second only where the yard could offer it
// unhosted; a connector whose sources need gws with a hosted account input but
// declare no mint scopes (Gmail), or a hosted yard with no edge address, gets
// gws alone.
func SignInOffer(edge string, hosted bool, decls []*Declaration) []string {
	if len(decls) == 0 {
		return nil
	}
	edgeOK, gwsOK := true, true
	for _, d := range decls {
		if !canEdgeMint(d) {
			edgeOK = false
		}
		if !needsGWS(d) {
			gwsOK = false
		}
	}
	if !hosted {
		if edge != "" && edgeOK {
			return []string{SignInYardr, SignInGWS}
		}
		return nil
	}
	if edge != "" && edgeOK {
		return []string{SignInGWS, SignInYardr}
	}
	if edgeOK || gwsOK {
		return []string{SignInGWS}
	}
	return nil
}

// canEdgeMint reports whether d can be minted through the edge: it declares a
// single non-secret account input and the scopes the hosted mint must see.
func canEdgeMint(d *Declaration) bool {
	if d == nil || d.Credential == nil || len(d.Credential.MintScopes) == 0 {
		return false
	}
	_, ok := d.Credential.HostedAccountInput()
	return ok
}

// needsGWS reports whether d mints from a gws login: it declares a single
// non-secret account input and needs the gws program.
func needsGWS(d *Declaration) bool {
	if d == nil || d.Credential == nil {
		return false
	}
	if _, ok := d.Credential.HostedAccountInput(); !ok {
		return false
	}
	return slices.ContainsFunc(d.Needs, func(n Need) bool { return n.Program == SignInGWS })
}

// PickSignIn is the sign-in an approval that names pick takes from the
// choices its card offered: none takes the first, the default, and a card
// that offered none takes none, which is the sign-in of a card from before the
// choice. A setup that keeps the account its source holds (keep) takes none
// either, which leaves each source's mint as it stands: the source signs in
// by the mint it has, and the hosted mint serves only the account connected at
// the edge, so a source on another account would be refused there and the
// setup stop before its grants. A pick the card did not offer is refused in
// words that say what it offered, keep or not.
func PickSignIn(offered []string, pick string, keep bool) (string, error) {
	switch {
	case pick == "" && len(offered) > 0 && !keep:
		return offered[0], nil
	case pick == "" || slices.Contains(offered, pick):
		return pick, nil
	case len(offered) == 0:
		return "", fmt.Errorf("the card offers no sign-in to choose: --sign-in is for a connector the edge can mint for")
	}
	return "", fmt.Errorf("the card offers the sign-in %s: --sign-in takes one of them", strings.Join(offered, " or "))
}

// SignInLine is the setup card's sentence for the sign-in picked of the
// choices offered, where the card offers any. None, which only a kept account
// takes (PickSignIn), is said to stay as it is, with the sign-ins an approval
// may name instead. On a hosted yard, a gws sign-in also says what follows
// after approval: signing in to Google in the person's own browser with a
// client of their own and pasting the address back into a secret card.
func SignInLine(picked string, offered []string, hosted bool) string {
	choices := strings.Join(offered, " or ")
	if picked == "" {
		return fmt.Sprintf("the sign-in stays as it is (the account is kept); --sign-in %s changes it.", choices)
	}
	line := fmt.Sprintf("the sign-in is %s, of %s.", picked, choices)
	if len(offered) == 1 {
		line = fmt.Sprintf("the sign-in is %s.", picked)
	}
	if hosted && picked == SignInGWS {
		line += " You sign in to Google in your own browser with a client of your own, and paste back the address your browser could not open into a secret card the yardmaster asks for."
	}
	return line
}
