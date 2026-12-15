package server

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

// signInYard is a carry yard connected to a stand-in edge that grants every
// scope the calendar and docs connectors declare, with a carrier that trusts it.
func signInYard(t *testing.T) (*store.Store, string, *standin.Edge, *carrier, *httptest.Server) {
	t.Helper()
	st, _, bead, edge, _, c, srv := teammateCarrierYard(t)
	edge.Behave(func(b *standin.EdgeBehaviour) {
		b.MintToken = "ya29.probe"
		b.MintGranted = []string{"openid", "email",
			"https://www.googleapis.com/auth/calendar.events",
			"https://www.googleapis.com/auth/calendar.calendarlist.readonly",
			"https://www.googleapis.com/auth/documents",
			"https://www.googleapis.com/auth/presentations"}
	})
	return st, bead, edge, c, srv
}

// askedSetupCard is the card of the connector setup run ask seq as the yard
// stored it.
func askedSetupCard(t *testing.T, st *store.Store, bead string, seq uint64) *store.AskRun {
	t.Helper()
	notes, err := st.Notes(context.Background(), bead)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range store.ResolveAsks(notes, time.Now()) {
		if r.Note.Seq == seq && r.Ask.Run != nil {
			return r.Ask.Run
		}
	}
	t.Fatalf("no run ask %d on %s", seq, bead)
	return nil
}

// signInAsk files the setup of pack for the yardmaster as a run card, its
// first preset granted and its account taken from a source the yard holds
// with it (plantAccountOf), with the sign-in signIn ("" names none), and
// approves it as the operator.
func signInAsk(t *testing.T, st *store.Store, bead, pack, signIn string) uint64 {
	t.Helper()
	return signInAskAccount(t, st, bead, pack, signIn, plantAccountOf(t, st, pack, "ops@example.com"))
}

// signInAskAccount is signInAsk with the account named: a source's, or keep.
func signInAskAccount(t *testing.T, st *store.Store, bead, pack, signIn, from string) uint64 {
	t.Helper()
	ctx := context.Background()
	reading, err := st.ReadPack(ctx, pack, "", store.Mappings{})
	if err != nil {
		t.Fatal(err)
	}
	command := "pack setup " + pack + " --crew yardmaster --preset " + reading.Presets[0].Name + " --account " + from
	if signIn != "" {
		command += " --sign-in " + signIn
	}
	seq, err := st.AddAsk(ctx, bead, store.Ask{Question: "Set up " + pack + " for the yardmaster?", To: "mckean",
		Context: []string{"the yardmaster reads it to work beads"}, Run: &store.AskRun{Argv: strings.Fields(command)}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveAsk(ctx, bead, seq, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	return seq
}

// plantAccountOf puts a source of the account of pack's first source that
// names a credential in the yard, as an earlier setup would have left one:
// its declaration under another name, its command files copied beside it, and
// account in its file. It answers the source's name, for --account.
func plantAccountOf(t *testing.T, st *store.Store, pack, account string) string {
	t.Helper()
	ctx := context.Background()
	reading, err := st.ReadPack(ctx, pack, "", store.Mappings{})
	if err != nil {
		t.Fatal(err)
	}
	carried := reading.Sources[0]
	name := carried.Name + "-old"
	text := strings.Replace(carried.Text, "\nname: "+carried.Name+"\n", "\nname: "+name+"\n", 1)
	if _, err := st.PutSource(ctx, name+".yaml", text, "mckean"); err != nil {
		t.Fatal(err)
	}
	home := st.HomeDir()
	for _, f := range carried.Files {
		path := filepath.Join(home, "sources", name, filepath.FromSlash(f.Program))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(f.Text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	d, err := source.Parse(name, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.EnvFile(home, name), []byte(d.Credential.Mint[0]+"="+account+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// A card for a connector the edge can mint for, on a yard connected to an edge,
// offers yardr first and gws second, and its words name the connector and the
// edge's page for it, never a connect link under it; one source of the
// connector that cannot be minted for there takes the choice away. Approved
// with none named it takes yardr, and carrying that out probes the source
// through the edge once, with the account the card wrote, and sets the hosted
// mint, each verified back, before the grants.
func TestCarrySetupSignInYardr(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, bead, edge, c, srv := signInYard(t)

	// The mail connector declares no scope for the edge: no choice.
	mailSeq := signInAsk(t, st, bead, "google-mail", "")
	if words := strings.Join(askedSetupCard(t, st, bead, mailSeq).Does, "\n"); strings.Contains(words, "the sign-in is") {
		t.Fatalf("the mail card says\n%s\nwant no choice of sign-in", words)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}

	seq := signInAsk(t, st, bead, "google-calendar", "")
	if words := strings.Join(askedSetupCard(t, st, bead, seq).Does, "\n"); !strings.Contains(words, "the sign-in is yardr, of yardr or gws.") {
		t.Fatalf("the card's words are\n%s\nwant the default, yardr, of yardr first and gws second", words)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v, want done", rec)
	}
	src, err := st.GetSource(ctx, "google-calendar")
	if err != nil {
		t.Fatal(err)
	}
	command := "yardr edge mint-google " + srv.URL + " google-calendar"
	if strings.Join(src.Mint, " ") != command {
		t.Fatalf("the source's mint is %q, want the hosted mint %q", src.Mint, command)
	}
	lines := resolvedLines(t, st, bead, seq)
	if !strings.Contains(lines, "source google-calendar: mint set to "+command) {
		t.Fatalf("the carried-out card says no hosted mint was set:\n%s", lines)
	}
	if strings.Contains(lines, "ya29.probe") {
		t.Fatalf("the probe's token is on the card:\n%s", lines)
	}
	if mints := edge.State().Mints; len(mints) != 1 || mints[0].Account != "ops@example.com" {
		t.Fatalf("the edge took %+v, want one probe for ops@example.com", mints)
	}
	grantHeld(t, st, "google-calendar", store.Grantee{Crew: "yardmaster"}, "read")

	// Docs and Slides are one connector of two sources: each is probed, and each
	// takes the hosted mint.
	docsSeq := signInAsk(t, st, bead, "google-docs", "yardr")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, docsSeq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v, want done", rec)
	}
	for _, name := range []string{"google-docs", "google-slides"} {
		src, err := st.GetSource(ctx, name)
		if err != nil || strings.Join(src.Mint, " ") != "yardr edge mint-google "+srv.URL+" "+name {
			t.Fatalf("source %s = %+v, %v, want the hosted mint", name, src, err)
		}
	}
	if mints := edge.State().Mints; len(mints) != 3 {
		t.Fatalf("the edge took %d probes, want one for calendar and one for each of docs and slides", len(mints))
	}

	carrySetupSignInHosted(t)
}

// With no connection at the edge the card fails naming the page to connect at,
// what stands and the commands that finish it; nothing is set and nothing is
// granted. A connection that granted too few scopes fails it in the words of
// the scope check, and a connector of two sources stands half set for neither:
// every source is probed before any is set.
func TestCarrySetupSignInRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, bead, edge, c, srv := signInYard(t)
	edge.Behave(func(b *standin.EdgeBehaviour) {
		b.MintRefuse, b.MintReason = 404, "Google is not connected for this account: connect it at "+srv.URL+"/connectors/google, or set the source's mint_command back to a local mint"
	})
	seq := signInAsk(t, st, bead, "google-calendar", "yardr")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryFailed {
		t.Fatalf("the record = %+v, want failed", rec)
	}
	lines := resolvedLines(t, st, bead, seq)
	for _, want := range []string{
		"connector google-calendar is applied and the account GOOGLE_ACCOUNT is set in",
		"the hosted mint was not set: connect first at " + srv.URL + "/connectors/google.",
		"Finish it with yardr edge setup-google " + srv.URL + " in a terminal, or keep the connector's own mint with --sign-in gws on a new setup card; then grant the preset's calls: yardr source grant google-calendar read --crew yardmaster",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("the failed card has no %q:\n%s", want, lines)
		}
	}
	if src, err := st.GetSource(ctx, "google-calendar"); err != nil || src.MintCommand != "" {
		t.Fatalf("the source = %+v, %v, want the connector's own mint left", src, err)
	}
	if grants, err := st.SourceGrants(ctx, "google-calendar"); err != nil || len(grants) != 0 {
		t.Fatalf("grants = %+v, %v, want none before the sign-in stands", grants, err)
	}

	// Docs and Slides are one connector: a connection that granted the first's
	// scope and not the second's sets neither.
	st2, bead2, edge2, c2, srv2 := signInYard(t)
	edge2.Behave(func(b *standin.EdgeBehaviour) {
		b.MintGranted = []string{"openid", "email", "https://www.googleapis.com/auth/documents"}
	})
	seq2 := signInAsk(t, st2, bead2, "google-docs", "")
	if did, err := c2.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	lines = resolvedLines(t, st2, bead2, seq2)
	if !strings.Contains(lines, "source google-slides: google-slides needs https://www.googleapis.com/auth/presentations, missing from the Google connection's grant: reconnect at "+srv2.URL+"/connectors/google") {
		t.Fatalf("the failed card does not say which scope is missing:\n%s", lines)
	}
	for _, name := range []string{"google-docs", "google-slides"} {
		if src, err := st2.GetSource(ctx, name); err != nil || src.MintCommand != "" {
			t.Fatalf("source %s = %+v, %v, want no hosted mint set on either", name, src, err)
		}
	}
}

// An approval that chose gws carries out as one always did: no probe, no hosted
// mint, the connector's own mint standing, and the grants made.
func TestCarrySetupSignInGWS(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, bead, edge, c, _ := signInYard(t)
	seq := signInAsk(t, st, bead, "google-calendar", "gws")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v, want done", rec)
	}
	if src, err := st.GetSource(ctx, "google-calendar"); err != nil || src.MintCommand != "" || strings.Contains(strings.Join(src.Mint, " "), "mint-google") {
		t.Fatalf("the source = %+v, %v, want the connector's own mint", src, err)
	}
	if mints := edge.State().Mints; len(mints) != 0 {
		t.Fatalf("the edge took %+v, want no call", mints)
	}
	if lines := resolvedLines(t, st, bead, seq); strings.Contains(lines, "mint set to") {
		t.Fatalf("the carried-out card sets a mint:\n%s", lines)
	}
	grantHeld(t, st, "google-calendar", store.Grantee{Crew: "yardmaster"}, "read")

	// Choosing gws after a prior hosted setup restores the connector's own
	// mint, even though applying its pack again preserves the hosted override.
	st2, bead2, edge2, c2, _ := signInYard(t)
	yardrSeq := signInAsk(t, st2, bead2, "google-calendar", "yardr")
	if did, err := c2.carryNext(ctx); err != nil || !did {
		t.Fatalf("yardr carryNext = %v, %v", did, err)
	}
	hosted, err := st2.GetSource(ctx, "google-calendar")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hosted.MintCommand, "mint-google") {
		t.Fatalf("after yardr, the source mint_command = %q; want the hosted mint", hosted.MintCommand)
	}
	if rec := carryState(t, st2, bead2, yardrSeq); rec.State != store.CarryDone {
		t.Fatalf("yardr record = %+v, want done", rec)
	}
	// The account the first setup pointed the source at is kept: a hosted
	// mint set on it is no longer the mint another source shares.
	gwsSeq := signInAskAccount(t, st2, bead2, "google-calendar", "gws", store.AccountKeep)
	if did, err := c2.carryNext(ctx); err != nil || !did {
		t.Fatalf("gws carryNext after yardr = %v, %v", did, err)
	}
	if rec := carryState(t, st2, bead2, gwsSeq); rec.State != store.CarryDone {
		t.Fatalf("gws record after yardr = %+v, want done", rec)
	}
	local, err := st2.GetSource(ctx, "google-calendar")
	if err != nil {
		t.Fatal(err)
	}
	if local.MintCommand != "" || strings.Contains(strings.Join(local.Mint, " "), "mint-google") {
		t.Fatalf("after gws, the source = %+v; want the connector's own mint", local)
	}
	if len(edge2.State().Mints) != 1 {
		t.Fatalf("the edge took %d mints, want only the earlier yardr probe", len(edge2.State().Mints))
	}
	if lines := resolvedLines(t, st2, bead2, gwsSeq); !strings.Contains(lines, "mint restored to the connector's own mint") {
		t.Fatalf("the carried-out card does not say the mint was restored:\n%s", lines)
	}
}

// A setup that keeps the account its source holds, with no sign-in named, leaves
// the source's mint as it stands and goes on to the grants, though the edge
// would refuse the account for being another than the one connected there: the
// card says the sign-in stays as it is, and the carrying out makes no call to
// the edge. The same setup naming yardr is still tried at the edge as ever, and
// stops before the grants in words that name --sign-in gws as the other way.
func TestCarrySetupKeepLeavesTheMint(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, bead, edge, c, _ := signInYard(t)
	// An earlier setup left the source on the account of a gws login, and the
	// operator set a mint of their own over the declaration's.
	first := signInAsk(t, st, bead, "google-calendar", "gws")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, first); rec.State != store.CarryDone {
		t.Fatalf("the first record = %+v, want done", rec)
	}
	const mint = "/usr/local/bin/ops-mint"
	if _, err := st.SetSource(ctx, "google-calendar", store.SourceMintCommand, mint, "mckean"); err != nil {
		t.Fatal(err)
	}
	edge.Behave(func(b *standin.EdgeBehaviour) {
		b.MintRefuse, b.MintReason = 403, "Google is connected for this account as ada@example.com, not ops@example.com: the edge mints only for the address the account connected, so a call as another Google account needs a local mint"
	})

	seq := askSetupApprove(t, st, bead, "pack setup google-calendar --crew yardmaster --preset create --account keep")
	if words := strings.Join(askedSetupCard(t, st, bead, seq).Does, "\n"); !strings.Contains(words, "the sign-in stays as it is (the account is kept); --sign-in yardr or gws changes it.") {
		t.Fatalf("the card's words are\n%s\nwant the sign-in said to stay as it is", words)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v, want done, with the card\n%s", rec, resolvedLines(t, st, bead, seq))
	}
	if src, err := st.GetSource(ctx, "google-calendar"); err != nil || src.MintCommand != mint {
		t.Fatalf("the source = %+v, %v, want the mint it had, %s", src, err, mint)
	}
	if mints := edge.State().Mints; len(mints) != 0 {
		t.Fatalf("the edge took %+v, want no call", mints)
	}
	if lines := resolvedLines(t, st, bead, seq); strings.Contains(lines, "mint set to") || strings.Contains(lines, "mint restored") {
		t.Fatalf("the carried-out card sets a mint:\n%s", lines)
	}
	grantHeld(t, st, "google-calendar", store.Grantee{Crew: "yardmaster"}, "create", "read")

	// Naming yardr beside keep is the sign-in it always was: tried at the edge,
	// refused there, and the grants of the preset left unmade.
	yardrSeq := askSetupApprove(t, st, bead, "pack setup google-calendar --crew yardmaster --preset everything --sign-in yardr --account keep")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, yardrSeq); rec.State != store.CarryFailed {
		t.Fatalf("the record = %+v, want failed", rec)
	}
	if lines := resolvedLines(t, st, bead, yardrSeq); !strings.Contains(lines, "or keep the connector's own mint with --sign-in gws on a new setup card;") {
		t.Fatalf("the failed card does not name --sign-in gws:\n%s", lines)
	}
	if mints := edge.State().Mints; len(mints) != 1 {
		t.Fatalf("the edge took %d calls, want the one probe of the named yardr", len(mints))
	}
	grantHeld(t, st, "google-calendar", store.Grantee{Crew: "yardmaster"}, "create", "read")
}

// On a hosted yard, Calendar, Drive, Docs and Sheets offer gws first and yardr
// second with gws as the default and the hosted card line; Gmail offers gws
// alone, takes it with no --sign-in and refuses --sign-in yardr; non-Google
// connectors offer no sign-in; a hosted yard with no edge address still offers
// gws; and --account keep still leaves the source's mint as it stands.
func carrySetupSignInHosted(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	st, bead, edge, c, srv := signInYard(t)
	if err := st.SetSetting(ctx, store.HostedSetting, "true", "mckean"); err != nil {
		t.Fatal(err)
	}
	const (
		hostedFollows  = " You sign in to Google in your own browser with a client of your own, and paste back the address your browser could not open into a secret card the yardmaster asks for."
		hostedGWSOfTwo = "the sign-in is gws, of gws or yardr." + hostedFollows
		hostedGWSAlone = "the sign-in is gws." + hostedFollows
		hostedYardr    = "the sign-in is yardr, of gws or yardr."
		hostedKeep     = "the sign-in stays as it is (the account is kept); --sign-in gws or yardr changes it."
	)

	// Calendar, Drive, Docs and Sheets each offer gws first and yardr second,
	// default to gws, carry with no edge probe, and keep their declared mint.
	for _, pack := range []string{"google-calendar", "google-drive", "google-docs", "google-sheets"} {
		seq := signInAsk(t, st, bead, pack, "")
		if words := strings.Join(askedSetupCard(t, st, bead, seq).Does, "\n"); !strings.Contains(words, hostedGWSOfTwo) {
			t.Fatalf("%s hosted card says\n%s\nwant %q", pack, words, hostedGWSOfTwo)
		}
		if did, err := c.carryNext(ctx); err != nil || !did {
			t.Fatalf("%s carryNext = %v, %v", pack, did, err)
		}
		if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
			t.Fatalf("%s carry record = %+v, want done", pack, rec)
		}
		if src, err := st.GetSource(ctx, pack); err != nil || src.MintCommand != "" {
			t.Fatalf("%s source = %+v, %v, want the connector's own mint", pack, src, err)
		}
	}
	if mints := edge.State().Mints; len(mints) != 0 {
		t.Fatalf("hosted default gws setups made %d edge probes, want 0", len(mints))
	}

	// Gmail on a hosted yard offers gws alone, takes it with no --sign-in,
	// carries cleanly, and refuses --sign-in yardr naming the single choice.
	mailAccount := plantAccountOf(t, st, "google-mail", "ops@example.com")
	if _, err := st.AddAsk(ctx, bead, store.Ask{Question: "Set up Gmail?", To: "mckean",
		Context: []string{"test"}, Run: &store.AskRun{Argv: strings.Fields("pack setup google-mail --crew yardmaster --preset read --sign-in yardr --account " + mailAccount)}}, "yardmaster"); err == nil || !strings.Contains(err.Error(), "the card offers the sign-in gws: --sign-in takes one of them") {
		t.Fatalf("hosted google-mail --sign-in yardr = %v, want single-choice refusal", err)
	}
	mailSeq := signInAskAccount(t, st, bead, "google-mail", "", mailAccount)
	if words := strings.Join(askedSetupCard(t, st, bead, mailSeq).Does, "\n"); !strings.Contains(words, hostedGWSAlone) {
		t.Fatalf("hosted google-mail card says\n%s\nwant %q", words, hostedGWSAlone)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("google-mail carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, mailSeq); rec.State != store.CarryDone {
		t.Fatalf("google-mail carry record = %+v, want done", rec)
	}
	if src, err := st.GetSource(ctx, "google-mail"); err != nil || src.MintCommand != "" {
		t.Fatalf("google-mail source = %+v, %v, want the connector's own mint", src, err)
	}

	// A non-Google connector (github, minted without gws) offers no sign-in on
	// a hosted yard.
	ghSeq := askSetupApprove(t, st, bead, "pack setup github --crew yardmaster --preset pr-review --account new")
	if words := strings.Join(askedSetupCard(t, st, bead, ghSeq).Does, "\n"); strings.Contains(words, "the sign-in") {
		t.Fatalf("hosted github card says\n%s\nwant no sign-in line", words)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("github carryNext = %v, %v", did, err)
	}

	// Naming --sign-in yardr on a hosted yard still probes and sets the hosted
	// mint, without the gws browser-paste sentence.
	yardrSeq := signInAskAccount(t, st, bead, "google-calendar", "yardr", store.AccountKeep)
	if words := strings.Join(askedSetupCard(t, st, bead, yardrSeq).Does, "\n"); !strings.Contains(words, hostedYardr) || strings.Contains(words, "your own browser") {
		t.Fatalf("hosted --sign-in yardr card says\n%s\nwant %q without gws words", words, hostedYardr)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("hosted yardr carryNext = %v, %v", did, err)
	}
	if src, err := st.GetSource(ctx, "google-calendar"); err != nil || strings.Join(src.Mint, " ") != "yardr edge mint-google "+srv.URL+" google-calendar" {
		t.Fatalf("hosted --sign-in yardr source = %+v, %v, want hosted mint", src, err)
	}

	// --account keep with no --sign-in leaves that standing hosted mint as it is
	// and does not overwrite it with gws or probe the edge again.
	keepSeq := askSetupApprove(t, st, bead, "pack setup google-calendar --crew yardmaster --preset create --account keep")
	if words := strings.Join(askedSetupCard(t, st, bead, keepSeq).Does, "\n"); !strings.Contains(words, hostedKeep) {
		t.Fatalf("hosted keep card says\n%s\nwant %q", words, hostedKeep)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("hosted keep carryNext = %v, %v", did, err)
	}
	if src, err := st.GetSource(ctx, "google-calendar"); err != nil || strings.Join(src.Mint, " ") != "yardr edge mint-google "+srv.URL+" google-calendar" {
		t.Fatalf("hosted keep source = %+v, %v, want hosted mint left intact", src, err)
	}
	if mints := edge.State().Mints; len(mints) != 1 {
		t.Fatalf("hosted keep made %d total edge probes, want only the earlier yardr one", len(mints))
	}

	// A hosted yard with no edge address still offers gws alone for both
	// Calendar and Gmail.
	if err := st.SetSetting(ctx, store.EdgeSetting, "", "mckean"); err != nil {
		t.Fatal(err)
	}
	for _, pack := range []string{"google-calendar", "google-mail"} {
		seq := signInAsk(t, st, bead, pack, "")
		if words := strings.Join(askedSetupCard(t, st, bead, seq).Does, "\n"); !strings.Contains(words, hostedGWSAlone) {
			t.Fatalf("%s hosted without edge card says\n%s\nwant %q", pack, words, hostedGWSAlone)
		}
		if did, err := c.carryNext(ctx); err != nil || !did {
			t.Fatalf("%s hosted without edge carryNext = %v, %v", pack, did, err)
		}
	}
}
