package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// teammateYard is a run yard connected to an edge as mckean/edgeyard.
func teammateYard(t *testing.T) *askYard {
	t.Helper()
	y, _ := runYard(t)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edge := Edge{URL: "https://my.yardr.dev", Key: Public(key), Handle: "mckean", Name: "edgeyard"}
	if err := y.SetSetting(y.ctx, EdgeSetting, edge.String(), "mckean"); err != nil {
		t.Fatal(err)
	}
	return y
}

func teammateAsk(command string) Ask {
	return Ask{Question: "Invite them?", To: "mckean", Context: []string{"they work with us daily"}, Run: &AskRun{Argv: []string{command}}}
}

// An invite is stored in the yard's form, is filed by the operator as
// by anyone, with the operator sentence only where the role is an
// operator's, and its approval records CarryPending with a carrying
// record and writes no user or mapping itself: the server carries it
// out after the approval.
func TestInviteCardAndApprovalDefersToCarrier(t *testing.T) {
	t.Parallel()
	y := teammateYard(t)
	seq := y.ask(t, teammateAsk("user invite eve --email Eve@Example.net --role operator"), "yardmaster")
	got := y.asked(t, seq).Ask.Run
	if got == nil || !slices.Equal(got.Argv, []string{"user", "invite", "eve", "--email", "eve@example.net", "--role", "operator"}) {
		t.Fatalf("the invite stores %+v", got)
	}
	joined := strings.Join(got.Does, " ")
	for _, want := range []string{"adds the user eve with the role operator", "maps eve@example.net to eve in web_jwt_users", "reports the invite to the edge for the yard mckean/edgeyard (member add)", "can approve and administer this yard",
		"the edge mails this email a link to set a password unless an account there holds it already, and the result says which",
		"eve can write to yardmaster", "Their answers spend the operator's subscription until eve has a login of their own", "They are not marked own-login-only",
		"eve's beads wait, since no route takes them",
		"eve gets no web view: the edge refuses a member", "they come in by a paired device"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the invite card lacks %q:\n%s", want, joined)
		}
	}
	if got.Back != "yardr user uninvite eve" {
		t.Errorf("the invite's way back = %q", got.Back)
	}
	// The operator files the same card: with no terminal verb the card
	// is the only way in, and no check refuses them with "run it
	// yourself".
	opSeq, err := y.AddAsk(y.ctx, y.bead, teammateAsk("user invite eve --email eve@example.net"), "mckean")
	if err != nil {
		t.Fatalf("the operator filing an invite = %v", err)
	}
	if got := y.asked(t, opSeq).Ask.Run; got == nil || !slices.Equal(got.Argv, []string{"user", "invite", "eve", "--email", "eve@example.net"}) {
		t.Fatalf("the operator's invite stores %+v", got)
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != CarryPending {
		t.Fatalf("the approval records %q, want CarryPending", done.Result)
	}
	if _, err := y.GetUser(y.ctx, "eve"); err == nil {
		t.Fatal("the approval itself added the user: the carrier does that after it")
	}
	if all, _ := y.Settings(y.ctx); all[WebJWTUsersSetting] != "" {
		t.Fatalf("the approval itself wrote the mapping: %q", all[WebJWTUsersSetting])
	}
	rec, err := y.CarryOf(y.ctx, y.bead, seq)
	if err != nil || rec == nil || rec.State != CarryApproved || rec.Actor != "mckean" || !slices.Equal(rec.TeammateEmails, []string{"eve@example.net"}) {
		t.Fatalf("the carrying record = %+v, %v", rec, err)
	}
	if pending, _ := y.PendingCarry(y.ctx, y.now); !pending {
		t.Fatal("the approved invite does not pend carrying out")
	}
	// A member invite carries no operator sentence, and an address
	// with a '+' is one word of it.
	y2 := teammateYard(t)
	seq2 := y2.ask(t, teammateAsk("user invite eve --email eve+team@example.net"), "yardmaster")
	if got := y2.asked(t, seq2).Ask.Run; !slices.Equal(got.Argv, []string{"user", "invite", "eve", "--email", "eve+team@example.net"}) {
		t.Fatalf("a member invite with a + address stores %+v", got)
	}
	if joined := strings.Join(y2.asked(t, seq2).Ask.Run.Does, " "); strings.Contains(joined, "can approve and administer") {
		t.Errorf("a member invite claims the operator's powers:\n%s", joined)
	}
	// An approval is held to the mapping it was carded against.
	if err := y2.SetSetting(y2.ctx, WebJWTUsersSetting, "other@example.net=ada", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y2.ApproveAsk(y2.ctx, y2.bead, seq2, "mckean", true, nil, 0); err == nil ||
		!strings.Contains(err.Error(), "the mapping was changed since") {
		t.Fatalf("approving after the mapping changed = %v", err)
	}

	// A custom policy may allow adding a user but refuse changing a role.
	// An operator invite must pass both gates at approval.
	y3 := teammateYard(t)
	seq3 := y3.ask(t, teammateAsk("user invite eve --email eve@example.net --role operator"), "yardmaster")
	denied := errors.New("role changes are disabled")
	y3.SetPolicy(storePolicyFunc(func(ctx context.Context, tx *bolt.Tx, actor string, act Action, obj Object) error {
		if act == ActChangeRole {
			return denied
		}
		return CorePolicy.May(ctx, tx, actor, act, obj)
	}))
	if _, err := y3.ApproveAsk(y3.ctx, y3.bead, seq3, "mckean", true, nil, 0); !errors.Is(err, denied) {
		t.Fatalf("approving an operator invite under a policy that refuses role changes = %v", err)
	}
	if _, err := y3.GetUser(y3.ctx, "eve"); err == nil {
		t.Fatal("an operator invite wrote the user after the role gate refused")
	}

	// Where a route takes the invited name's beads to an agent group on
	// the operator's login, the card says whose accounts they build on,
	// and names every serving crew member, sorted.
	y4 := teammateYard(t)
	if _, err := y4.PutCrew(y4.ctx, CrewMember{Name: "mayor", Runner: "herdr"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y4.PutGroup(y4.ctx, Group{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "mckean"); err != nil {
		t.Fatal(err)
	}
	everyone := OriginatorAny
	if _, err := y4.AddRoute(y4.ctx, Route{Stage: "new", Group: "builders", Originator: &everyone}, "mckean"); err != nil {
		t.Fatal(err)
	}
	seq4 := y4.ask(t, teammateAsk("user invite eve --email eve@example.net --crew-talk yes"), "yardmaster")
	joined4 := strings.Join(y4.asked(t, seq4).Ask.Run.Does, " ")
	for _, want := range []string{"eve can write to mayor and yardmaster", "eve's beads build on the operator's accounts on the routes that take them"} {
		if !strings.Contains(joined4, want) {
			t.Errorf("the invite card lacks %q:\n%s", want, joined4)
		}
	}
	if strings.Contains(joined4, "wait, since no route takes them") {
		t.Errorf("the invite card says no route takes eve's beads beside the subsidy:\n%s", joined4)
	}

	// Where every crew member's for= leaves the invited name out, the
	// card says they can write to none, with no subscription sentence.
	y5 := teammateYard(t)
	y5.crew(t, map[string]any{"for": "ada"})
	seq5 := y5.ask(t, teammateAsk("user invite eve --email eve@example.net --crew-talk yes"), "yardmaster")
	joined5 := strings.Join(y5.asked(t, seq5).Ask.Run.Does, " ")
	if !strings.Contains(joined5, "eve can write to none of the crew") {
		t.Errorf("the invite card lacks the no-crew line:\n%s", joined5)
	}
	if strings.Contains(joined5, "spend the operator's subscription") {
		t.Errorf("the invite card spends the subscription with no crew serving eve:\n%s", joined5)
	}
	if !strings.Contains(joined5, "They are not marked own-login-only") {
		t.Errorf("the invite card lacks the unmarked line:\n%s", joined5)
	}

	// A matching manual route takes the bead without spending the
	// operator's agent subscription, so the card must not say it waits
	// because no route takes it.
	y6 := teammateYard(t)
	if err := y6.PutGroup(y6.ctx, Group{Name: "people", Runner: "manual"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	any6 := OriginatorAny
	if _, err := y6.AddRoute(y6.ctx, Route{Stage: "new", Group: "people", Originator: &any6}, "mckean"); err != nil {
		t.Fatal(err)
	}
	seq6 := y6.ask(t, teammateAsk("user invite eve --email eve@example.net"), "yardmaster")
	joined6 := strings.Join(y6.asked(t, seq6).Ask.Run.Does, " ")
	if !strings.Contains(joined6, "eve's beads may be routed, but they do not build on the operator's accounts") {
		t.Errorf("the invite card lacks the no-subscription route line:\n%s", joined6)
	}
	if strings.Contains(joined6, "eve's beads wait, since no route takes them") {
		t.Errorf("the invite card says no route takes eve's beads beside a matching manual route:\n%s", joined6)
	}
	t.Run("crew-talk", func(t *testing.T) { inviteCrewTalkCards(t) })
}

// The invite card refuses, before any write, a taken user or crew name,
// an address already mapped to anyone, and a yard with no edge.
func TestInviteCardRefusals(t *testing.T) {
	t.Parallel()
	y := teammateYard(t)
	if err := y.SetSetting(y.ctx, WebJWTUsersSetting, "ada@example.net=ada", "mckean"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ command, want string }{
		{"user invite ada --email new@example.net", "there is a user ada already"},
		{"user invite yardmaster --email new@example.net", "that is a crew member's name"},
		{"user invite eve --email ada@example.net", "is mapped to ada in web_jwt_users already"},
		{"user invite eve --email ADA@example.net", "is mapped to ada in web_jwt_users already"},
		{"user invite eve --email new@example.net --role operator --crew-talk no", "an operator is never marked"},
		{"user invite eve --email new@example.net --crew-talk maybe", "--crew-talk is yes or no"},
		{"user invite eve --email new@example.net --crew-talk yes --crew-talk no", "--crew-talk once"},
	} {
		if _, err := y.AddAsk(y.ctx, y.bead, teammateAsk(c.command), "yardmaster"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s = %v, want %q", c.command, err, c.want)
		}
	}
	if notes, _ := y.Notes(y.ctx, y.bead); len(notes) != 0 {
		t.Fatalf("refused invites left %d notes", len(notes))
	}
	// No edge: the card names the missing edge.
	y2, _ := runYard(t)
	if _, err := y2.AddAsk(y2.ctx, y2.bead, teammateAsk("user invite eve --email eve@example.net"), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), "connected to no edge") {
		t.Fatalf("an invite with no edge = %v", err)
	}
}

// inviteCrewTalkCards checks the card's member permission choice, and the
// stored form of each default.
func inviteCrewTalkCards(t *testing.T) {
	t.Helper()
	y := teammateYard(t)
	filed := func(command string) *AskRun {
		t.Helper()
		return y.asked(t, y.ask(t, teammateAsk(command), "yardmaster")).Ask.Run
	}
	// Absent reads as no for a member: they write to no crew member on
	// the operator's subscription, and are marked own-login-only.
	got := filed("user invite eve --email eve@example.net")
	if !slices.Equal(got.Argv, []string{"user", "invite", "eve", "--email", "eve@example.net"}) {
		t.Fatalf("a member invite stores %+v", got.Argv)
	}
	joined := strings.Join(got.Does, " ")
	for _, want := range []string{"eve can write to no crew member on the operator's subscription",
		"They are marked own-login-only", "each crew member serves them only where its for= allows them and their env with it stands"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the no card lacks %q:\n%s", want, joined)
		}
	}
	for _, nope := range []string{"can write to yardmaster", "They are not marked"} {
		if strings.Contains(joined, nope) {
			t.Errorf("the no card says %q:\n%s", nope, joined)
		}
	}
	// An explicit no stores as absent, and an operator's yes with it: one
	// stored form per meaning.
	if again := filed("user invite mallory --email mallory@example.net --crew-talk no"); !slices.Equal(again.Argv,
		[]string{"user", "invite", "mallory", "--email", "mallory@example.net"}) {
		t.Fatalf("an explicit no stores %+v", again.Argv)
	} else if lacks := strings.Join(again.Does, " "); !strings.Contains(lacks, "mallory can write to no crew member on the operator's subscription") {
		t.Errorf("an explicit no cards otherwise than an absent flag:\n%s", lacks)
	}
	if op := filed("user invite mallory --email mallory@example.net --role operator --crew-talk yes"); !slices.Equal(op.Argv,
		[]string{"user", "invite", "mallory", "--email", "mallory@example.net", "--role", "operator"}) {
		t.Fatalf("an operator's yes stores %+v", op.Argv)
	}
	// A filed yes on a member stores, and the card keeps the serving line
	// with the unmarked one beside it.
	yes := filed("user invite peggy --email peggy@example.net --crew-talk yes")
	if !slices.Equal(yes.Argv, []string{"user", "invite", "peggy", "--email", "peggy@example.net", "--crew-talk", "yes"}) {
		t.Fatalf("a filed yes stores %+v", yes.Argv)
	}
	joinedYes := strings.Join(yes.Does, " ")
	for _, want := range []string{"peggy can write to yardmaster",
		"Their answers spend the operator's subscription until peggy has a login of their own",
		"They are not marked own-login-only"} {
		if !strings.Contains(joinedYes, want) {
			t.Errorf("the yes card lacks %q:\n%s", want, joinedYes)
		}
	}
	if strings.Contains(joinedYes, "marked own-login-only, and") {
		t.Errorf("the yes card marks them:\n%s", joinedYes)
	}
}

// The carrier's invite write makes the user with its role and the
// mapping in one go, and taken up again it writes neither twice.
func TestWriteInviteIsIdempotent(t *testing.T) {
	t.Parallel()
	y := teammateYard(t)
	if err := y.WriteInvite(y.ctx, "eve", "eve@example.net", RoleOperator, true, "mckean"); err != nil {
		t.Fatal(err)
	}
	u, err := y.GetUser(y.ctx, "eve")
	if err != nil || !u.IsOperator() {
		t.Fatalf("the invited user = %+v, %v", u, err)
	}
	if all, _ := y.Settings(y.ctx); all[WebJWTUsersSetting] != "eve@example.net=eve" {
		t.Fatalf("the mapping = %q", all[WebJWTUsersSetting])
	}
	// A member invited without crew-talk is marked own-login-only, and
	// with it is not; the mark lands with the user, in one write.
	if err := y.WriteInvite(y.ctx, "mallory", "mallory@example.net", RoleMember, false, "mckean"); err != nil {
		t.Fatal(err)
	}
	if u, err := y.GetUser(y.ctx, "mallory"); err != nil || !u.OwnLoginOnly {
		t.Fatalf("the member invited without crew-talk = %+v, %v, want marked", u, err)
	}
	if err := y.WriteInvite(y.ctx, "peggy", "peggy@example.net", RoleMember, true, "mckean"); err != nil {
		t.Fatal(err)
	}
	if u, err := y.GetUser(y.ctx, "peggy"); err != nil || u.OwnLoginOnly {
		t.Fatalf("the member invited with crew-talk = %+v, %v, want unmarked", u, err)
	}
	if events, err := y.Events(y.ctx, "", 100); err != nil {
		t.Fatal(err)
	} else {
		roleRecorded, markRecorded := false, false
		for _, event := range events {
			if event.Kind == "user_set" && event.Data["user"] == "eve" && event.Data[UserRole] == RoleOperator {
				roleRecorded = true
			}
			if event.Kind == "user_set" && event.Data["user"] == "mallory" && event.Data[UserOwnLoginOnly] == "yes" {
				markRecorded = true
			}
		}
		if !roleRecorded {
			t.Fatal("the operator role was written without a user_set event")
		}
		if !markRecorded {
			t.Fatal("the mark was written without a user_set event")
		}
	}
	if err := y.WriteInvite(y.ctx, "eve", "eve@example.net", RoleOperator, true, "mckean"); err != nil {
		t.Fatalf("a taken-up invite writes again: %v", err)
	}
	if err := y.WriteInvite(y.ctx, "mallory", "mallory@example.net", RoleMember, false, "mckean"); err != nil {
		t.Fatalf("a taken-up marked invite writes again: %v", err)
	}
	// An address mapped to another user is never re-pointed.
	if err := y.WriteInvite(y.ctx, "ada", "eve@example.net", RoleMember, false, "mckean"); err == nil ||
		!strings.Contains(err.Error(), "never re-points it") {
		t.Fatalf("re-pointing an address = %v", err)
	}

	y2 := teammateYard(t)
	denied := errors.New("role changes are disabled")
	y2.SetPolicy(storePolicyFunc(func(ctx context.Context, tx *bolt.Tx, actor string, act Action, obj Object) error {
		if act == ActChangeRole {
			return denied
		}
		return CorePolicy.May(ctx, tx, actor, act, obj)
	}))
	if err := y2.WriteInvite(y2.ctx, "eve", "eve@example.net", RoleOperator, true, "mckean"); !errors.Is(err, denied) {
		t.Fatalf("carrying an operator invite under a policy that refuses role changes = %v", err)
	}
	if _, err := y2.GetUser(y2.ctx, "eve"); err == nil {
		t.Fatal("the denied operator invite left a user behind")
	}
	if all, _ := y2.Settings(y2.ctx); all[WebJWTUsersSetting] != "" {
		t.Fatalf("the denied operator invite left a mapping: %q", all[WebJWTUsersSetting])
	}
}

// An uninvite card refuses a plain user and a user who is not found, is
// filed by the operator as by anyone, holds the user and the mapping
// entry in Seen, and its carrier write removes user, devices and mapping
// together and is safe taken up again.
func TestUninviteCardAndRemovalWrite(t *testing.T) {
	t.Parallel()
	y := teammateYard(t)
	if err := y.WriteInvite(y.ctx, "eve", "eve@example.net", RoleMember, false, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.AddDevice(y.ctx, "eve", "phone", "mckean"); err != nil {
		t.Fatal(err)
	}
	// A plain user (ada) is user rm's, not uninvite's.
	if _, err := y.AddAsk(y.ctx, y.bead, teammateAsk("user uninvite ada"), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), "is no teammate") || !strings.Contains(err.Error(), "yardr user rm ada") {
		t.Fatalf("uninviting a plain user = %v", err)
	}
	if _, err := y.AddAsk(y.ctx, y.bead, teammateAsk("user uninvite nobody"), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), "not found") {
		t.Fatalf("uninviting nobody = %v", err)
	}
	// The operator files the same card: with no terminal verb the card
	// is the only way in, and no check refuses them with "run it
	// yourself".
	if _, err := y.AddAsk(y.ctx, y.bead, teammateAsk("user uninvite eve"), "mckean"); err != nil {
		t.Fatalf("the operator filing a removal = %v", err)
	}
	// The user the operator setting names is kept, as user rm keeps them.
	y2 := teammateYard(t)
	if err := y2.SetSetting(y2.ctx, WebJWTUsersSetting, "mckean@example.net=mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y2.AddAsk(y2.ctx, y2.bead, teammateAsk("user uninvite mckean"), "yardmaster"); err == nil ||
		!strings.Contains(err.Error(), "is the yard's operator") {
		t.Fatalf("uninviting the yard's operator = %v", err)
	}
	seq := y.ask(t, teammateAsk("user uninvite eve"), "yardmaster")
	got := y.asked(t, seq).Ask.Run
	if got.Seen["user eve"] == "" || got.Seen["web_jwt_users eve"] == "" {
		t.Fatalf("the removal's Seen holds %+v, want the user and the mapping entry", got.Seen)
	}
	if !strings.Contains(strings.Join(got.Does, " "), "reports the removal to the edge first") {
		t.Fatalf("the removal card:\n%s", strings.Join(got.Does, "\n"))
	}
	if got.Back != "yardr user invite eve --email eve@example.net" {
		t.Fatalf("the removal's way back = %q", got.Back)
	}
	done, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", false, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done.Result != CarryPending {
		t.Fatalf("the approval records %q, want CarryPending", done.Result)
	}
	if _, err := y.GetUser(y.ctx, "eve"); err != nil {
		t.Fatal("the approval itself removed the user: the carrier does that after it")
	}
	rec, err := y.CarryOf(y.ctx, y.bead, seq)
	if err != nil || rec == nil || !slices.Equal(rec.TeammateEmails, []string{"eve@example.net"}) {
		t.Fatalf("the carrying record = %+v, %v", rec, err)
	}
	if err := y.RemoveTeammate(y.ctx, "eve", "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.GetUser(y.ctx, "eve"); err == nil {
		t.Fatal("the user stands after the removal write")
	}
	if devices, _ := y.Devices(y.ctx, "eve"); len(devices) != 0 {
		t.Fatalf("devices stand after the removal: %+v", devices)
	}
	if all, _ := y.Settings(y.ctx); all[WebJWTUsersSetting] != "" {
		t.Fatalf("the mapping stands after the removal: %q", all[WebJWTUsersSetting])
	}
	if err := y.RemoveTeammate(y.ctx, "eve", "mckean"); err != nil {
		t.Fatalf("a taken-up removal writes again: %v", err)
	}
}

// A teammate carry left claimed while its report is owed does not hold
// up what was approved after it: the next claim takes the waiting apply,
// and the owed report again once nothing else waits.
func TestOwedTeammateCarryLetsOthersPass(t *testing.T) {
	t.Parallel()
	y := teammateYard(t)
	y.setPack(&fakePack{label: "embedded in yardr test1"})
	invite := y.ask(t, teammateAsk("user invite eve --email eve@example.net"), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, invite, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	if claimed, err := y.ClaimCarry(y.ctx, "boot-one", y.now); err != nil || claimed == nil || claimed.Ask != invite {
		t.Fatalf("the invite's claim = %+v, %v", claimed, err)
	}
	apply := y.ask(t, packAsk(), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, apply, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	if claimed, err := y.ClaimCarry(y.ctx, "boot-one", y.now); err != nil || claimed == nil || claimed.Ask != apply {
		t.Fatalf("with the invite's report owed the next claim = %+v, %v, want the apply approved after it", claimed, err)
	}
	if err := y.CompleteCarry(y.ctx, y.bead, apply, "boot-one", "applied"); err != nil {
		t.Fatal(err)
	}
	if claimed, err := y.ClaimCarry(y.ctx, "boot-one", y.now); err != nil || claimed == nil || claimed.Ask != invite {
		t.Fatalf("once nothing else waits the claim = %+v, %v, want the owed invite", claimed, err)
	}
}

// A teammate report the edge refuses with ask again later is not taken
// up again until its pause ends: a minute after the first refusal,
// doubling each time the edge says it again, at most 15 minutes. The
// record keeps the edge's words while the report is owed, a waiting
// apply still passes it by, and landing clears the wait with the words.
func TestDeferredTeammateCarryWaitsOutItsPause(t *testing.T) {
	// Sequential: the package's fake clock.
	pinClockFixed(t, askNow)
	y := teammateYard(t)
	pinClock(t, &y.now)
	y.setPack(&fakePack{label: "embedded in yardr test1"})
	invite := y.ask(t, teammateAsk("user invite eve --email eve@example.net"), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, invite, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := y.ClaimCarry(y.ctx, "boot-one", y.now); err != nil {
		t.Fatal(err)
	}
	pauses := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	for i, pause := range pauses {
		if err := y.DeferTeammateCarry(y.ctx, y.bead, invite, "boot-one", "the edge refused this yard: past the hour's mail (429)"); err != nil {
			t.Fatal(err)
		}
		rec, err := y.CarryOf(y.ctx, y.bead, invite)
		if err != nil || rec == nil {
			t.Fatalf("the deferred record = %+v, %v", rec, err)
		}
		if want := y.now.Add(pause); !rec.RetryAfter.Equal(want) {
			t.Fatalf("after refusal %d the retry time = %v, want %v", i+1, rec.RetryAfter, want)
		}
		if !strings.Contains(rec.Result, "past the hour's mail") {
			t.Fatalf("while the report is owed the record holds %q, want the edge's words", rec.Result)
		}
		before := y.now.Add(pause - time.Second)
		if pending, err := y.PendingCarry(y.ctx, before); err != nil || pending {
			t.Fatalf("before its pause ends the carry pends = %v, %v", pending, err)
		}
		if again, err := y.ClaimCarry(y.ctx, "boot-one", before); err != nil || again != nil {
			t.Fatalf("before its pause ends the claim = %+v, %v", again, err)
		}
		y.now = y.now.Add(pause + time.Second)
		if pending, err := y.PendingCarry(y.ctx, y.now); err != nil || !pending {
			t.Fatalf("past its pause the carry pends = %v, %v", pending, err)
		}
		claimed, err := y.ClaimCarry(y.ctx, "boot-one", y.now)
		if err != nil || claimed == nil || claimed.Ask != invite {
			t.Fatalf("past its pause the claim = %+v, %v, want the owed invite", claimed, err)
		}
	}
	if err := y.DeferTeammateCarry(y.ctx, y.bead, invite, "boot-one", "the edge refused this yard: past the hour's mail (429)"); err != nil {
		t.Fatal(err)
	}
	apply := y.ask(t, packAsk(), "yardmaster")
	if _, err := y.ApproveAsk(y.ctx, y.bead, apply, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	if claimed, err := y.ClaimCarry(y.ctx, "boot-one", y.now); err != nil || claimed == nil || claimed.Ask != apply {
		t.Fatalf("with the invite's report waiting out its pause the claim = %+v, %v, want the apply", claimed, err)
	}
	if err := y.CompleteCarry(y.ctx, y.bead, apply, "boot-one", "applied"); err != nil {
		t.Fatal(err)
	}
	y.now = y.now.Add(16 * time.Minute)
	if claimed, err := y.ClaimCarry(y.ctx, "boot-one", y.now); err != nil || claimed == nil || claimed.Ask != invite {
		t.Fatalf("past its pause the claim = %+v, %v, want the owed invite", claimed, err)
	}
	if err := y.CompleteCarry(y.ctx, y.bead, invite, "boot-one", "the edge took the member add"); err != nil {
		t.Fatal(err)
	}
	rec, err := y.CarryOf(y.ctx, y.bead, invite)
	if err != nil || rec.State != CarryDone || rec.Result != "the edge took the member add" || !rec.RetryAfter.IsZero() || rec.Defers != 0 {
		t.Fatalf("the landed record = %+v, %v, want the wait cleared with the words", rec, err)
	}
}
