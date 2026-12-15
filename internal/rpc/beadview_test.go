package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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

// A member's device reads a card's follow-ons as its lead is read: a held
// follow-on's argv, command and general words are held, with its weight's
// lines, and the lead's merged weight loses its lines where any follow-on
// holds. An operator's device reads the card whole, in Bead and in UserAsks.
func TestMemberFollowOnsHeldFromNonOperator(t *testing.T) {
	ctx := context.Background()
	y := newSecretYard(t)
	readBead := func(token string) store.BeadView {
		t.Helper()
		raw := call(t, y.h, token, "Bead", `{"bead":"yd-crm"}`)
		var reply struct{ Result store.BeadView }
		if err := json.Unmarshal([]byte(raw), &reply); err != nil {
			t.Fatalf("Bead answered %s: %v", raw, err)
		}
		return reply.Result
	}
	readQueue := func(token, method string) store.AskQueue {
		t.Helper()
		raw := call(t, y.h, token, method, `{}`)
		var reply struct{ Result store.AskQueue }
		if err := json.Unmarshal([]byte(raw), &reply); err != nil {
			t.Fatalf("%s answered %s: %v", method, raw, err)
		}
		return reply.Result
	}
	lead, err := y.st.AddAsk(ctx, "yd-crm", store.Ask{
		Question: "Which?", To: "jo", Context: []string{"pick one"},
		Options: []store.AskOption{{Label: "this", Consequence: "this"}, {Label: "that", Consequence: "that"}},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	const groupCmd = "VAR_A=1 /srv/bin/post-runner --all"
	const generalSecret = "hidden-general-secret"
	gen, err := y.st.AddAsk(ctx, "yd-crm", store.Ask{
		Question: "May I?", To: "jo", Context: []string{"it is needed for the work"},
		Run: &store.AskRun{General: []string{"bead", "list", generalSecret}, Follows: &store.AskFollows{Lead: lead, Option: 1}},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	group, err := y.st.AddAsk(ctx, "yd-crm", store.Ask{
		Question: "May I?", To: "jo", Context: []string{"it is needed for the work"},
		Run: &store.AskRun{Argv: []string{"group", "add", "followgrp", "--runner", "exec"}, Cmd: groupCmd, Follows: &store.AskFollows{Lead: lead, Option: 1}},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	routine, err := y.st.AddAsk(ctx, "yd-crm", store.Ask{
		Question: "May I?", To: "jo", Context: []string{"it is needed for the work"},
		Run: &store.AskRun{Argv: []string{"source", "set", "crm", "calls_per_hour=30"}, Follows: &store.AskFollows{Lead: lead, Option: 1}},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	solo, err := y.st.AddAsk(ctx, "yd-crm", store.Ask{
		Question: "May I?", To: "jo", Context: []string{"it is needed for the work"},
		Run: &store.AskRun{Argv: []string{"group", "add", "sologrp", "--runner", "exec"}, Cmd: groupCmd},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	byAsk := func(follows []store.FollowAsked) map[uint64]store.FollowAsked {
		out := map[uint64]store.FollowAsked{}
		for _, f := range follows {
			out[f.Ask] = f
		}
		return out
	}
	weightLines := func(ws []store.AskWeight) string {
		var lines []string
		for _, w := range ws {
			lines = append(lines, w.Class+": "+w.Line)
		}
		return strings.Join(lines, "\n")
	}
	// The operator reads the card whole, in Bead and in UserAsks.
	joBead := readBead(y.jo)
	joLead := store.BeadAsk{}
	joSolo := store.BeadAsk{}
	for _, a := range joBead.Asks {
		if a.Ask == lead {
			joLead = a
		}
		if a.Ask == solo {
			joSolo = a
		}
	}
	joFollows := byAsk(joLead.Follows)
	if len(joFollows) != 3 {
		t.Fatalf("operator Bead lead carries %d follow-ons, want 3", len(joFollows))
	}
	if got := joFollows[group]; !strings.Contains(got.Command, "/srv/bin/post-runner") || len(got.Argv) == 0 || len(got.Does) == 0 {
		t.Errorf("operator Bead group follow-on = %+v, want the command whole", got)
	}
	if got := joFollows[gen]; !slices.Contains(got.General, generalSecret) || !strings.Contains(got.Command, generalSecret) {
		t.Errorf("operator Bead general follow-on = %+v, want the words whole", got)
	}
	if got := joFollows[routine]; !strings.Contains(got.Command, "calls_per_hour=30") {
		t.Errorf("operator Bead routine follow-on = %+v, want the command whole", got)
	}
	if !strings.Contains(weightLines(joLead.Weight), generalSecret) {
		t.Errorf("operator Bead lead weight holds %q, want the general line quoted", weightLines(joLead.Weight))
	}
	if joSolo.Run == nil || !strings.Contains(joSolo.Run.Command, "/srv/bin/post-runner") {
		t.Errorf("operator Bead standalone group = %+v, want the command whole", joSolo.Run)
	}
	joQueue := readQueue(y.jo, "UserAsks")
	joOpen := store.OpenAsk{}
	for _, o := range joQueue.Open {
		if o.Ask == lead {
			joOpen = o
		}
	}
	if len(byAsk(joOpen.Follows)) != 3 || !strings.Contains(weightLines(joOpen.Weight), generalSecret) {
		t.Fatalf("operator UserAsks lead = %+v, want 3 follow-ons and the quoted weight", joOpen)
	}
	// A member reads the held follow-ons cut and the routine one whole, in Bead.
	samBead := readBead(y.sam)
	samLead := store.BeadAsk{}
	samSolo := store.BeadAsk{}
	for _, a := range samBead.Asks {
		if a.Ask == lead {
			samLead = a
		}
		if a.Ask == solo {
			samSolo = a
		}
	}
	samFollows := byAsk(samLead.Follows)
	if len(samFollows) != 3 {
		t.Fatalf("member Bead lead carries %d follow-ons, want 3", len(samFollows))
	}
	if got := samFollows[group]; got.Command != "" || len(got.Argv) != 0 || len(got.Does) != 0 {
		t.Errorf("member Bead group follow-on = %+v, want argv, command and sentences held", got)
	}
	if got := samFollows[group]; strings.Contains(weightLines(got.Weight), "followgrp") || strings.Contains(weightLines(got.Weight), "post-runner") {
		t.Errorf("member Bead group follow-on weight quotes held words: %q", weightLines(got.Weight))
	}
	if got := samFollows[gen]; got.Command != "" || got.General != nil || len(got.Does) != 0 {
		t.Errorf("member Bead general follow-on = %+v, want command, words and sentences held", got)
	}
	if got := samFollows[gen]; strings.Contains(weightLines(got.Weight), generalSecret) {
		t.Errorf("member Bead general follow-on weight quotes held words: %q", weightLines(got.Weight))
	}
	if got := samFollows[routine]; !strings.Contains(got.Command, "calls_per_hour=30") || len(got.Argv) == 0 {
		t.Errorf("member Bead routine follow-on = %+v, want the command whole", got)
	}
	if got := samFollows[routine]; len(got.Does) != 0 {
		t.Errorf("member Bead routine follow-on sentences = %q, want none", got.Does)
	}
	if got := weightLines(samLead.Weight); strings.Contains(got, generalSecret) || strings.Contains(got, "followgrp") {
		t.Errorf("member Bead lead weight quotes held words: %q", got)
	}
	if len(samLead.Weight) == 0 {
		t.Error("member Bead lead weight is routine, want the classes kept")
	}
	if samSolo.Run == nil || samSolo.Run.Command != "" || len(samSolo.Run.Argv) != 0 {
		t.Errorf("member Bead standalone group = %+v, want the command held as the follow-on", samSolo.Run)
	}
	// Once jo is no operator, jo's own queue holds the same back.
	if err := y.st.SetSetting(ctx, store.OperatorSetting, "sam", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.SetUser(ctx, "jo", map[string]string{store.UserRole: store.RoleMember}, "sam"); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"UserAsks", "UserOpenAsks"} {
		joQueue := readQueue(y.jo, method)
		joOpen := store.OpenAsk{}
		for _, o := range joQueue.Open {
			if o.Ask == lead {
				joOpen = o
			}
		}
		joFollows := byAsk(joOpen.Follows)
		if len(joFollows) != 3 {
			t.Fatalf("member %s lead carries %d follow-ons, want 3", method, len(joFollows))
		}
		if got := joFollows[group]; got.Command != "" || len(got.Argv) != 0 {
			t.Errorf("member %s group follow-on = %+v, want held", method, got)
		}
		if got := joFollows[gen]; got.Command != "" || got.General != nil {
			t.Errorf("member %s general follow-on = %+v, want held", method, got)
		}
		if got := joFollows[routine]; !strings.Contains(got.Command, "calls_per_hour=30") {
			t.Errorf("member %s routine follow-on = %+v, want whole", method, got)
		}
		if got := weightLines(joOpen.Weight); strings.Contains(got, generalSecret) {
			t.Errorf("member %s lead weight quotes held words: %q", method, got)
		}
	}
}
