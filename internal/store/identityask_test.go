package store

import (
	"slices"
	"strings"
	"testing"
)

// identityYard is a mapping yard with the identity-hearing source talk
// and the source chime, which hears nothing by identity.
func identityYard(t *testing.T) *askYard {
	t.Helper()
	y := mappingYard(t)
	const chime = `name: chime
base: https://chime.example.com
credential: { env: CHIME_TOKEN }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`
	if _, err := y.PutSource(y.ctx, "chime.yaml", chime, "mckean"); err != nil {
		t.Fatal(err)
	}
	return y
}

// ignoreTalk ignores the sender in talk through the mapping card's
// nobody pick, as only that pick adds an entry.
func ignoreTalk(t *testing.T, y *askYard, sender string) {
	t.Helper()
	if created, err := y.ClaimIdentity(y.ctx, "talk", sender, "C1", "hi"); err != nil || !created {
		t.Fatalf("ClaimIdentity for %s = %v, %v", sender, created, err)
	}
	var card *OpenAsk
	for _, o := range mappingQueue(t, y).Open {
		if o.Identity != nil && o.Identity.Sender == sender {
			c := o
			card = &c
		}
	}
	if card == nil {
		t.Fatalf("no card for %s", sender)
	}
	if err := y.AnswerAsk(y.ctx, card.Bead, card.Ask, pickFor(t, y, card.Bead, MappingNobody), "", "mckean", false, nil, 0); err != nil {
		t.Fatal(err)
	}
}

// A typed --run "user identity ..." proposes the same write a terminal
// mapping makes: its card states the user, the source and what stood,
// and its approval writes the identity, approved by the user or the
// operator. --rm is refused, as on the crew row.
func TestRunAskUserIdentity(t *testing.T) {
	t.Parallel()
	y := identityYard(t)
	seq := y.ask(t, listAsk("mckean", `user identity ada --source talk --id U999`), "yardmaster")
	run := *y.asked(t, seq).Ask.Run
	if !slices.Equal(run.Argv, []string{"user", "identity", "ada", "--source", "talk", "--id", "U999"}) {
		t.Fatalf("the ask stores %+v", run.Argv)
	}
	does := strings.Join(run.Does, "\n")
	for _, want := range []string{
		"says the user ada is U999 in talk: a thread opened there for them is assigned to U999.",
		"talk hears by identity, so a delivery from U999 is then heard as theirs.",
		"They have no identity in talk now.",
	} {
		if !strings.Contains(does, want) {
			t.Fatalf("the card says:\n%s\nwant %q", does, want)
		}
	}
	if run.Description != "Who a user is in a source (no --source: list)" ||
		run.Back != "yardr user identity ada --source talk --rm" || run.BackBy != "ada or the operator" {
		t.Fatalf("the run ask = %+v", run)
	}
	for actor, want := range map[string]string{"yardmaster": "approving this command is mckean's, whom it was asked of", "ada": "approving this command is mckean's, whom it was asked of"} {
		if _, err := y.ApproveAsk(y.ctx, y.bead, seq, actor, false, nil, 0); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("an approval by %s = %v, want %q", actor, err, want)
		}
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != "user ada is U999 in talk" {
		t.Fatalf("the approval printed %q", done.Result)
	}
	if u, err := y.GetUser(y.ctx, "ada"); err != nil || !u.IsIn("talk", "U999") {
		t.Fatalf("ada = %+v, %v", u, err)
	}
	evs, _ := y.EventsOfKind(y.ctx, "identity_set", 10)
	if len(evs) != 1 || evs[0].Data["user"] != "ada" || evs[0].Data["source"] != "talk" || evs[0].Data["id"] != "U999" {
		t.Fatalf("identity_set events = %+v", evs)
	}
	y.approved(t, evs[0], seq)

	// The user approves their own on their own card.
	seq = y.ask(t, listAsk("ada", "user identity ada --source talk --id U111 --key ada"), "yardmaster")
	done, err = y.ApproveAsk(y.ctx, y.bead, seq, "ada", true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != "user ada is U111 / ada in talk" {
		t.Fatalf("the approval printed %q", done.Result)
	}
	if u, err := y.GetUser(y.ctx, "ada"); err != nil || !u.IsIn("talk", "U111") || !u.IsIn("talk", "ADA") {
		t.Fatalf("ada = %+v, %v", u, err)
	}

	// A bot's login is <slug>[bot]: the brackets stand in the key, in either
	// form of the flag, and the card quotes the word as a terminal takes it.
	seq = y.ask(t, listAsk("ada", "user identity ada --source talk --key=ada-app[bot]"), "yardmaster")
	if got := y.asked(t, seq).Ask.proposed().Command; got != "yardr user identity ada --source talk --key 'ada-app[bot]'" {
		t.Fatalf("the card shows %q", got)
	}
	done, err = y.ApproveAsk(y.ctx, y.bead, seq, "ada", true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != "user ada is ada-app[bot] in talk" {
		t.Fatalf("the approval printed %q", done.Result)
	}
	if u, err := y.GetUser(y.ctx, "ada"); err != nil || !u.IsIn("talk", "ADA-APP[BOT]") {
		t.Fatalf("ada = %+v, %v", u, err)
	}

	// --rm is typed, not proposed; a repeated flag and no id or key
	// are refused at asking, as on the crew row, and so are a user and a
	// source whose names hold a bracket.
	for _, command := range []string{
		"user identity ada[bot] --source talk --id U1",
		"user identity ada --source talk[bot] --id U1",
		"user identity ada --source talk --rm",
		"user identity ada --source talk --id U999 --rm",
		"user identity ada --source talk --id U1 --id U2",
		"user identity ada --source talk --id U1 --source chime",
		"user identity ada --source talk",
		"user identity ada",
		"user identity --source talk --id U1",
	} {
		if _, err := y.AddAsk(y.ctx, y.bead, listAsk("mckean", command), "yardmaster"); err == nil {
			t.Fatalf("--run %q was proposed", command)
		}
	}

	// An id another speaker holds where the source hears by identity is
	// refused at asking, naming the holder, so no card is left that cannot be
	// approved. A source that hears nobody so takes it.
	if _, err := y.AddUser(y.ctx, "bo", "mckean"); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"talk", "chime"} {
		if err := y.SetIdentity(y.ctx, "bo", source, Identity{ID: "U1"}, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	const held = "user ada: U1 in talk names user bo already: an id in a source names one speaker of the yard"
	if _, err := y.AddAsk(y.ctx, y.bead, listAsk("mckean", "user identity ada --source talk --id U1"), "yardmaster"); err == nil || !strings.Contains(err.Error(), held) {
		t.Fatalf("an id bo has = %v, want %q", err, held)
	}
	y.ask(t, listAsk("mckean", "user identity ada --source chime --id U1"), "yardmaster")
}

// A user identity card whose identity was set meanwhile is stale and
// runs nothing; an id another user holds meanwhile is refused in the
// write that would set it.
func TestRunAskUserIdentityStaleAndClash(t *testing.T) {
	t.Parallel()
	y := identityYard(t)
	seq := y.ask(t, listAsk("mckean", "user identity ada --source talk --id U999"), "yardmaster")
	if err := y.SetIdentity(y.ctx, "ada", "talk", Identity{ID: "U111"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", false, nil, 0); err == nil || !strings.Contains(err.Error(), "held another identity in talk: it was set since") {
		t.Fatalf("the approval after a set = %v", err)
	}
	if u, err := y.GetUser(y.ctx, "ada"); err != nil || !u.IsIn("talk", "U111") {
		t.Fatalf("ada = %+v, %v", u, err)
	}
	// Another user holding the id meanwhile is refused where it would
	// be written, not as stale: ada's own identity is as the card saw.
	seq = y.ask(t, listAsk("mckean", "user identity ada --source talk --id U222"), "yardmaster")
	if _, err := y.AddUser(y.ctx, "bo", "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y.SetIdentity(y.ctx, "bo", "talk", Identity{ID: "U222"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "names user bo already") {
		t.Fatalf("the approval over a clash = %v", err)
	}
}

// Mapping an ignored sender on a user identity card clears their entry
// in the same write, and the card says so.
func TestRunAskUserIdentityClearsIgnored(t *testing.T) {
	t.Parallel()
	y := identityYard(t)
	ignoreTalk(t, y, "U999")
	seq := y.ask(t, listAsk("mckean", "user identity ada --source talk --id U999"), "yardmaster")
	does := strings.Join(y.asked(t, seq).Ask.Run.Does, "\n")
	if want := "U999 is ignored in talk now, and the mapping clears that entry in the same write."; !strings.Contains(does, want) {
		t.Fatalf("the card says:\n%s\nwant %q", does, want)
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != "user ada is U999 in talk\nU999 is no longer ignored in talk" {
		t.Fatalf("the approval printed %q", done.Result)
	}
	if src, err := y.GetSource(y.ctx, "talk"); err != nil || len(src.Ignored) != 0 {
		t.Fatalf("ignored after the approval = %+v, %v", src, err)
	}
	evs, _ := y.EventsOfKind(y.ctx, "sender_unignored", 10)
	if len(evs) != 1 || evs[0].Data["source"] != "talk" || evs[0].Data["sender"] != "U999" {
		t.Fatalf("sender_unignored events = %+v", evs)
	}
	y.approved(t, evs[0], seq)
}

// A typed --run "crew identity ..." is a card of its own, the operator's to
// approve whatever general_cards says: it states the crew member, the source
// and what stood, refuses at asking what the write would refuse and what
// would change nothing, is stale once the identity moved, and its approval
// sets the identity.
func TestRunAskCrewIdentity(t *testing.T) {
	t.Parallel()
	y := identityYard(t)
	if err := y.SetSetting(y.ctx, GeneralCardsSetting, "false", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.PutCrew(y.ctx, CrewMember{Name: "porter", Runner: "herdr"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	set := func(crew, source string, id Identity) {
		t.Helper()
		if err := y.SetIdentity(y.ctx, crew, source, id, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	command := func(flags string) Ask { return listAsk("mckean", "crew identity yardmaster --source "+flags) }
	seq := y.ask(t, command("talk --key app"), "yardmaster")
	ask := y.asked(t, seq).Ask
	if want := []string{
		"says the crew member yardmaster is app in talk: a mention or an assignment of app there then reaches it.",
		"talk hears by identity, so a delivery from app is then dropped as the yard's own post.",
		"It has no identity in talk now.",
	}; !slices.Equal(ask.Run.Does, want) {
		t.Fatalf("the card says %q, want %q", ask.Run.Does, want)
	}
	if ask.Run.Description != "Who a crew member is in a source (no --source: list)" ||
		ask.Run.Back != "yardr crew identity yardmaster --source talk --rm" || ask.Run.BackBy != "only the operator" {
		t.Fatalf("the run ask = %+v", ask.Run)
	}
	if want := []AskWeight{{Class: WeightTrust, Line: "widens who the yard listens to: a mention of app in talk reaches the crew member yardmaster"}}; !slices.Equal(ask.Weight, want) {
		t.Fatalf("the card weighs %+v, want %+v", ask.Weight, want)
	}
	// A first identity in another source tells this card nothing.
	set("yardmaster", "chime", Identity{ID: "U9"})
	if got := crewTells(t, y); len(got) != 0 {
		t.Fatalf("the chime identity told %v, want none", got)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "ada", true, nil, 0); err == nil {
		t.Fatal("ada approved a crew member's identity")
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
	if err != nil || done.Result != "crew member yardmaster is app in talk" {
		t.Fatalf("the approval = %+v, %v", done, err)
	}
	if r, err := y.GetCrew(y.ctx, "yardmaster"); err != nil || !r.IsIn("talk", "app") {
		t.Fatalf("yardmaster = %+v, %v", r, err)
	}
	evs, err := y.EventsOfKind(y.ctx, "identity_set", 1)
	if err != nil || len(evs) != 1 {
		t.Fatalf("identity_set = %+v, %v", evs, err)
	}
	y.approved(t, evs[0], seq)

	// A card written before the identity changed runs nothing, and its
	// asker is told at the change.
	seq = y.ask(t, command("talk --id U1"), "yardmaster")
	set("yardmaster", "talk", Identity{ID: "U2"})
	if got := crewTells(t, y); len(got) != 1 || toldSeq(got[0]) != seq || got[0].Data["seen"] != "crew yardmaster" {
		t.Fatalf("the identity change told %v, want one tell of ask %d", got, seq)
	}
	y.refusedStale(t, seq, "written when the crew member yardmaster held another identity in talk: it was set since")
	seq = y.ask(t, command("talk --id U3"), "yardmaster")
	set("yardmaster", "talk", Identity{})
	y.refusedStale(t, seq, "it was removed since")

	// What changes nothing, and an id or key another speaker holds in a
	// source that hears by identity, are refused as asked; a member who
	// takes it meanwhile is refused in the write.
	set("yardmaster", "talk", Identity{ID: "U2"})
	set("ada", "talk", Identity{ID: "U9"})
	set("porter", "talk", Identity{ID: "U7"})
	set("porter", "chime", Identity{ID: "U7"})
	for flags, want := range map[string]string{
		"talk --id U2":            "crew member yardmaster is U2 in talk already: the command would change nothing",
		"talk --id U7":            "crew member yardmaster: U7 in talk names crew member porter already",
		"talk --id U9":            "crew member yardmaster: U9 in talk names user ada already",
		"talk --rm":               "crew identity with --rm is the operator's to type",
		"talk":                    "--id and/or --key",
		"talk --id U1 --id U4":    "--id once, not 2 times",
		"talk porter --id U1":     "one crew member, not 2 words",
		"nowhere --id U1":         "nowhere",
		"talk --id U1 --rm":       "--rm",
		"talk --id U1 --source x": "one --source",
	} {
		if _, err := y.AddAsk(y.ctx, y.bead, command(flags), "yardmaster"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("crew identity ... --source %s = %v, want %q", flags, err, want)
		}
	}
	if _, err := y.AddAsk(y.ctx, y.bead, listAsk("mckean", "crew identity nobody --source talk --id U1"), "yardmaster"); err == nil || !strings.Contains(err.Error(), "crew member nobody: not found") {
		t.Fatalf("an unknown crew member = %v", err)
	}
	seq = y.ask(t, command("talk --id U8"), "yardmaster")
	set("porter", "talk", Identity{ID: "U8"})
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "names crew member porter already") {
		t.Fatalf("the approval over a clash = %v", err)
	}
	// A source that hears nothing by identity names no clash and says
	// nothing of deliveries.
	seq = y.ask(t, command("chime --id U7"), "yardmaster")
	if does := strings.Join(y.asked(t, seq).Ask.Run.Does, "\n"); strings.Contains(does, "hears by identity") {
		t.Fatalf("chime's card says:\n%s", does)
	}
}
