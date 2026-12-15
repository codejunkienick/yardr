package rpc

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A connector setup card is held whole from a device that is no operator's:
// its --source-base can name a host of the operator's own, so the device is
// told the command's help line alone, with no words, no sentences and
// nothing its approval printed.
func TestWithoutRunWordsCutsAConnectorSetup(t *testing.T) {
	argv := []string{"pack", "setup", "acme", "--crew", "yardmaster", "--preset", "read", "--source-base", "eu", "--account", "acmeold"}
	run := &store.RunAsked{Argv: argv, Command: "yardr connector setup acme --crew yardmaster --preset read --source-base eu --account acmeold",
		Description: "Set up a connector: apply it, take its account, grant a preset's calls",
		Does:        []string{"the account ACME_ACCOUNT: taken from the source acmeold, whose file ~/.yardr/sources/acmeold.env holds it"},
		Pack:        &store.AskPack{Name: "acme", Kind: "source", Label: "embedded in yardr test"},
		Files:       []store.RunFile{{Name: "acme.yaml", Text: "base: https://acme.internal.example.com\n"}}}
	ran := &store.AskRan{Argv: argv, Result: "the account ACME_ACCOUNT is set in ~/.yardr/sources/acmeold.env, the source acmeold's"}
	bare, told := WithoutRunWords(run, ran)
	if len(bare.Argv) != 0 || bare.Command != "" || len(bare.Does) != 0 || bare.Files != nil || bare.Description == "" {
		t.Errorf("the card told = %+v, want its help line alone", bare)
	}
	if len(told.Argv) != 0 || told.Result != "" {
		t.Errorf("what ran, told = %+v, want nothing of it", told)
	}
	if len(run.Argv) == 0 || run.Command == "" || len(run.Files) == 0 || ran.Result == "" {
		t.Error("the cut changed the card or the result it was handed")
	}

	directory := *run
	directory.Pack = &store.AskPack{Name: "dirmail", Kind: "source", Label: "/private/connectors/dirmail at 0123456789ab"}
	directory.Argv = []string{"pack", "setup", "dirmail", "--crew", "yardmaster", "--preset", "read", "--account", "new"}
	bare, _ = WithoutRunWords(&directory, nil)
	if bare.Pack == nil || bare.Pack.Label != "" {
		t.Errorf("a directory connector's path was told to a member: %+v", bare.Pack)
	}
}

// A shell card's line and what it printed are told to an operator's device
// and to no member's, by the general card's held words with no rule of its
// own: in Bead, in UserAsks and on the card an operator's device reads.
func TestShellCardHeldFromAMember(t *testing.T) {
	y := newSecretYard(t)
	ctx := context.Background()
	if err := y.st.SetSetting(ctx, store.ShellCardsSetting, "true", "jo"); err != nil {
		t.Fatal(err)
	}
	seq, err := y.st.AddAsk(ctx, "yd-crm", store.Ask{Question: "Set the files aside?", To: "jo", Context: []string{"the harness refused it"},
		Run: &store.AskRun{General: []string{"/yard/hidden-work", "git stash -m hidden-line"}, Shell: true}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.ApproveAsk(ctx, "yd-crm", seq, "jo", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	if rec, err := y.st.ClaimCarry(ctx, "boot", time.Now()); err != nil || rec == nil {
		t.Fatalf("ClaimCarry = %+v, %v", rec, err)
	}
	if err := y.st.CompleteCarry(ctx, "yd-crm", seq, "boot", "exit 0\nhidden-output"); err != nil {
		t.Fatal(err)
	}
	for _, read := range []string{call(t, y.h, y.sam, "Bead", `{"bead":"yd-crm"}`), call(t, y.h, y.sam, "UserAsks", `{}`)} {
		for _, held := range []string{"hidden-work", "hidden-line", "hidden-output"} {
			if strings.Contains(read, held) {
				t.Errorf("a member's device is told %q: %s", held, read)
			}
		}
	}
	bead := call(t, y.h, y.jo, "Bead", `{"bead":"yd-crm"}`)
	card := call(t, y.h, y.jo, "GetCard", fmt.Sprintf(`{"id":"ask:yd-crm:%d"}`, seq))
	for _, read := range []string{bead, card} {
		if !strings.Contains(read, `"command":"cd /yard/hidden-work \u0026\u0026 git stash -m hidden-line"`) || !strings.Contains(read, `hidden-output`) {
			t.Errorf("the operator's device is not told the command and its result: %s", read)
		}
	}
}
