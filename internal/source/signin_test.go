package source

import (
	"strings"
	"testing"
)

// hostedDecl is a source that the edge can mint for: its account is the one
// non-secret mint input, and it names the scopes the hosted mint must see.
const hostedDecl = `name: calendar
base: https://api.example.com
credential:
  env: TOKEN
  mint:
    - name: ACCOUNT
      secret: false
  mint_scopes: [https://api.example.com/auth/calendar]
calls:
  ping: { kind: read, request: { method: GET, path: /ping } }
`

// A setup card offers sign-in choices for edge-mintable connectors and, on a
// hosted yard, for gws-minted ones too: unhosted connected yards put yardr
// first and gws second for edge-mintable connectors and offer nothing for
// others; hosted yards put gws first with yardr second where the edge can mint,
// offer gws alone for a gws-only connector or when no edge address is set, and
// offer nothing for non-gws connectors without mint scopes.
func TestSignInOffer(t *testing.T) {
	parse := func(text string) *Declaration {
		t.Helper()
		d, err := Parse("test", []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	hosted := parse(hostedDecl)
	noScopes := parse(strings.Replace(hostedDecl, "  mint_scopes: [https://api.example.com/auth/calendar]\n", "", 1))
	gwsOnly := parse(strings.Replace(hostedDecl, "  mint_scopes: [https://api.example.com/auth/calendar]\n", "", 1) + "needs:\n  - { program: gws }\n")
	gwsWithScopes := parse(hostedDecl + "needs:\n  - { program: gws }\n")
	secretAccount := parse(strings.Replace(hostedDecl, "      secret: false\n", "", 1))
	secretWithGWS := parse(strings.Replace(hostedDecl, "      secret: false\n", "", 1) + "needs:\n  - { program: gws }\n")
	noCredential := parse("name: plain\nbase: https://api.example.com\ncalls:\n  ping: { kind: read, request: { method: GET, path: /ping } }\n")
	linearLike := parse("name: linear\nbase: https://api.example.com\ncredential:\n  env: TOKEN\n  mint:\n    - name: CLIENT_ID\n      secret: false\n    - CLIENT_SECRET\ncalls:\n  ping: { kind: read, request: { method: GET, path: /ping } }\nneeds:\n  - { program: curl }\n")

	const edge = "https://edge.example.net"
	for name, tc := range map[string]struct {
		edge   string
		hosted bool
		decls  []*Declaration
		want   string // comma-joined choices, "" for nil
	}{
		"unhosted connected edge-mintable":      {edge, false, []*Declaration{hosted, hosted}, "yardr,gws"},
		"unhosted connected gws with scopes":    {edge, false, []*Declaration{gwsWithScopes}, "yardr,gws"},
		"unhosted no edge link":                 {"", false, []*Declaration{hosted}, ""},
		"unhosted no source":                    {edge, false, nil, ""},
		"unhosted a source with no scopes":      {edge, false, []*Declaration{hosted, noScopes}, ""},
		"unhosted gws-only (Gmail)":             {edge, false, []*Declaration{gwsOnly}, ""},
		"unhosted a secret account":             {edge, false, []*Declaration{secretAccount}, ""},
		"unhosted a source with no credential":  {edge, false, []*Declaration{hosted, noCredential}, ""},
		"unhosted an unread source":             {edge, false, []*Declaration{hosted, nil}, ""},
		"hosted connected edge-mintable":        {edge, true, []*Declaration{hosted, hosted}, "gws,yardr"},
		"hosted connected gws with scopes":      {edge, true, []*Declaration{gwsWithScopes}, "gws,yardr"},
		"hosted connected gws-only (Gmail)":     {edge, true, []*Declaration{gwsOnly}, "gws"},
		"hosted connected mixed gws and scoped": {edge, true, []*Declaration{gwsWithScopes, gwsOnly}, "gws"},
		"hosted no edge address, edge-mintable": {"", true, []*Declaration{gwsWithScopes}, "gws"},
		"hosted no edge address, gws-only":      {"", true, []*Declaration{gwsOnly}, "gws"},
		"hosted non-gws minted (Linear-like)":   {edge, true, []*Declaration{linearLike}, ""},
		"hosted non-gws no scopes":              {edge, true, []*Declaration{noScopes}, ""},
		"hosted gws with secret account":        {edge, true, []*Declaration{secretWithGWS}, ""},
		"hosted no source":                      {edge, true, nil, ""},
		"hosted a source with no credential":    {edge, true, []*Declaration{gwsOnly, noCredential}, ""},
		"hosted an unread source":               {edge, true, []*Declaration{gwsOnly, nil}, ""},
	} {
		got := SignInOffer(tc.edge, tc.hosted, tc.decls)
		if strings.Join(got, ",") != tc.want || (tc.want == "" && got != nil) {
			t.Errorf("%s: SignInOffer(%q, %v, ...) = %#v, want %q", name, tc.edge, tc.hosted, got, tc.want)
		}
	}
}

func TestHostedConnectURL(t *testing.T) {
	if got, want := HostedConnectURL("https://edge.example.net"), "https://edge.example.net/connectors/google"; got != want {
		t.Errorf("HostedConnectURL = %q, want %q", got, want)
	}
}

// An approval that names no sign-in takes the card's first choice, unless it
// keeps the account its source holds, which takes none and leaves the mint as
// it is; one the card offered is kept, kept account or not; any other is
// refused in words that say what the card offered (including a single gws
// choice refusing yardr), and a card that offered none takes none and refuses
// a pick.
func TestPickSignIn(t *testing.T) {
	offered := []string{SignInYardr, SignInGWS}
	hostedOffered := []string{SignInGWS, SignInYardr}
	gwsAlone := []string{SignInGWS}
	for name, tc := range map[string]struct {
		offered []string
		pick    string
		keep    bool
		want    string
		refuse  string // "" is no refusal
	}{
		"none named":                     {offered, "", false, SignInYardr, ""},
		"the first":                      {offered, SignInYardr, false, SignInYardr, ""},
		"the second":                     {offered, SignInGWS, false, SignInGWS, ""},
		"not offered":                    {offered, "oauth", false, "", "the card offers the sign-in yardr or gws: --sign-in takes one of them"},
		"a card with none":               {nil, "", false, "", ""},
		"none offered, one named":        {nil, SignInGWS, false, "", "the card offers no sign-in to choose"},
		"kept, none named":               {offered, "", true, "", ""},
		"kept, the first":                {offered, SignInYardr, true, SignInYardr, ""},
		"kept, the second":               {offered, SignInGWS, true, SignInGWS, ""},
		"kept, not offered":              {offered, "oauth", true, "", "the card offers the sign-in yardr or gws: --sign-in takes one of them"},
		"kept, a card with none":         {nil, "", true, "", ""},
		"kept, none offered, one named":  {nil, SignInGWS, true, "", "the card offers no sign-in to choose"},
		"hosted default is gws":          {hostedOffered, "", false, SignInGWS, ""},
		"hosted explicit yardr":          {hostedOffered, SignInYardr, false, SignInYardr, ""},
		"hosted kept, none named":        {hostedOffered, "", true, "", ""},
		"gws alone, none named":          {gwsAlone, "", false, SignInGWS, ""},
		"gws alone, gws named":           {gwsAlone, SignInGWS, false, SignInGWS, ""},
		"gws alone, yardr refused":       {gwsAlone, SignInYardr, false, "", "the card offers the sign-in gws: --sign-in takes one of them"},
		"gws alone, kept, none named":    {gwsAlone, "", true, "", ""},
		"gws alone, kept, yardr refused": {gwsAlone, SignInYardr, true, "", "the card offers the sign-in gws: --sign-in takes one of them"},
	} {
		got, err := PickSignIn(tc.offered, tc.pick, tc.keep)
		if got != tc.want || (err == nil) != (tc.refuse == "") || (err != nil && !strings.Contains(err.Error(), tc.refuse)) {
			t.Errorf("%s: PickSignIn(%q, %q, %v) = %q, %v; want %q, refusal %q", name, tc.offered, tc.pick, tc.keep, got, err, tc.want, tc.refuse)
		}
	}
}

// The card's sign-in line names the sign-in taken of the choices offered; where
// none was taken it says that the sign-in stays as it is, and what an approval
// names to change that, from the choices the card offered. On a hosted yard, a
// gws pick also states what follows in the person's own browser and secret card.
func TestSignInLine(t *testing.T) {
	offered := []string{SignInYardr, SignInGWS}
	hostedOffered := []string{SignInGWS, SignInYardr}
	gwsAlone := []string{SignInGWS}
	const hostedFollows = " You sign in to Google in your own browser with a client of your own, and paste back the address your browser could not open into a secret card the yardmaster asks for."
	for name, tc := range map[string]struct {
		picked  string
		offered []string
		hosted  bool
		want    string
	}{
		"unhosted, the first":       {SignInYardr, offered, false, "the sign-in is yardr, of yardr or gws."},
		"unhosted, the second":      {SignInGWS, offered, false, "the sign-in is gws, of yardr or gws."},
		"unhosted, none":            {"", offered, false, "the sign-in stays as it is (the account is kept); --sign-in yardr or gws changes it."},
		"hosted, gws of two":        {SignInGWS, hostedOffered, true, "the sign-in is gws, of gws or yardr." + hostedFollows},
		"hosted, yardr of two":      {SignInYardr, hostedOffered, true, "the sign-in is yardr, of gws or yardr."},
		"hosted, kept of two":       {"", hostedOffered, true, "the sign-in stays as it is (the account is kept); --sign-in gws or yardr changes it."},
		"hosted, gws alone":         {SignInGWS, gwsAlone, true, "the sign-in is gws." + hostedFollows},
		"hosted, kept of gws alone": {"", gwsAlone, true, "the sign-in stays as it is (the account is kept); --sign-in gws changes it."},
	} {
		if got := SignInLine(tc.picked, tc.offered, tc.hosted); got != tc.want {
			t.Errorf("%s: SignInLine(%q, %q, %v) = %q, want %q", name, tc.picked, tc.offered, tc.hosted, got, tc.want)
		}
	}
}
