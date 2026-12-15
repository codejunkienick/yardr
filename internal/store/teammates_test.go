package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

// Teammates lists one row per address of the standing mapping, joined to
// its user and devices: the name, role, email, invited-by and when, and
// each device's name and last use. A mapped name with no user record is
// omitted, not a row; an empty mapping lists none. Each row says where
// it stands: paired with a device whatever the edge says, else invited or
// accepted as the edge's word has it, with when it last mailed them, else
// unknown, which is all an edge says that gives no word or an address the
// yard does not map; and the call answers whatever the edge does.
func TestTeammates(t *testing.T) {
	// Sequential: the package's fake clock.
	pinClockFixed(t, askNow)
	y := teammateYard(t)
	if err := y.WriteInvite(y.ctx, "eve", "eve@example.net", RoleMember, false, "mckean"); err != nil {
		t.Fatal(err)
	}
	phone, err := y.AddDevice(y.ctx, "eve", "phone", "mckean")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.ResolveDevice(y.ctx, phone.Token, "203.0.113.9"); err != nil {
		t.Fatal(err)
	}
	if err := y.WriteInvite(y.ctx, "sam", "sam@example.net", RoleMember, false, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y.SetSetting(y.ctx, WebJWTUsersSetting, "eve@example.net=eve, ghost@example.net=ghost, mckean@example.net=mckean, sam@example.net=sam", "mckean"); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	y.SetLogger(slog.New(slog.NewTextHandler(&logged, nil)))
	got, err := y.Teammates(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Name != "eve" || got[1].Name != "mckean" || got[2].Name != "sam" {
		t.Fatalf("teammates = %+v, want eve's, mckean's and sam's rows in address order, and no row for ghost", got)
	}
	eve := got[0]
	if eve.Role != RoleMember || eve.Email != "eve@example.net" || eve.InvitedBy != "mckean" || !eve.InvitedAt.Equal(y.now) {
		t.Errorf("eve's row = %+v, want member eve@example.net invited by mckean at %v", eve, y.now)
	}
	if len(eve.Devices) != 1 || eve.Devices[0].Name != "phone" || eve.Devices[0].LastUsed == nil || !eve.Devices[0].LastUsed.Equal(y.now) {
		t.Errorf("eve's devices = %+v, want phone last used at %v", eve.Devices, y.now)
	}
	ops := got[1]
	if ops.Role != RoleOperator || ops.Email != "mckean@example.net" || ops.InvitedBy != "mckean" || !ops.InvitedAt.Equal(y.now) {
		t.Errorf("mckean's row = %+v, want operator mckean@example.net invited by mckean at %v", ops, y.now)
	}
	if len(ops.Devices) != 0 {
		t.Errorf("mckean's devices = %+v, want none: a row without is waiting", ops.Devices)
	}
	if log := logged.String(); !strings.Contains(log, "teammate mapping has no user record") ||
		!strings.Contains(log, "user=ghost") || strings.Contains(log, "ghost@example.net") {
		t.Errorf("orphan mapping log = %q, want the missing user named without its email", log)
	}
	// No word from the edge, as where no server gives one: a device is
	// still paired and the rest are unknown, with no mail time.
	type standing struct{ state, says string }
	stands := func(want ...standing) {
		t.Helper()
		rows, err := y.Teammates(y.ctx)
		if err != nil || len(rows) != len(want) {
			t.Fatalf("teammates = %+v, %v, want %d rows", rows, err, len(want))
		}
		for i, row := range rows {
			if row.State != want[i].state || row.Says != want[i].says {
				t.Errorf("%s stands %q (%q), want %q (%q)", row.Name, row.State, row.Says, want[i].state, want[i].says)
			}
		}
	}
	paired := standing{TeammatePaired, "paired"}
	unknown := standing{TeammateUnknown, "unknown"}
	stands(paired, unknown, unknown)
	// The edge's word: eve has a device, so she is paired though the edge
	// says accepted, and its mail time stands; sam is invited as it says; it
	// says nothing of the operator, and its row for an address nobody maps
	// is no row of the list.
	mailed := y.now.Add(-time.Hour)
	var asked int
	y.SetMemberStates(func(context.Context) (map[string]Teammate, error) {
		asked++
		return map[string]Teammate{
			"eve@example.net":    {State: TeammateAccepted, Mailed: &mailed},
			"sam@example.net":    {State: TeammateInvited, Mailed: &mailed},
			"nobody@example.net": {State: TeammateAccepted},
		}, nil
	})
	stands(paired, unknown, standing{TeammateInvited, "invited"})
	rows, _ := y.Teammates(y.ctx)
	if asked != 2 || rows[0].Mailed == nil || !rows[0].Mailed.Equal(mailed) || rows[1].Mailed != nil || rows[2].Mailed == nil || !rows[2].Mailed.Equal(mailed) {
		t.Errorf("the edge was asked %d times and the rows say mailed %v, %v, %v, want 2 and the mail's time on eve's and sam's alone", asked, rows[0].Mailed, rows[1].Mailed, rows[2].Mailed)
	}
	// Invited with no mail time says no mail was sent; an unrecognised state
	// is returned as it stands, and an empty state reads unknown.
	y.SetMemberStates(func(context.Context) (map[string]Teammate, error) {
		return map[string]Teammate{
			"mckean@example.net": {State: "paused"},
			"sam@example.net":    {State: TeammateInvited},
		}, nil
	})
	stands(paired, standing{"paused", "paused"}, standing{TeammateInvited, "invited, no mail sent: they may have an account already"})
	if got := teammateSays("", nil); got != TeammateUnknown {
		t.Errorf("teammateSays empty = %q, want %q", got, TeammateUnknown)
	}
	// What the edge says accepted is accepted, and an edge that cannot be
	// asked leaves the call answering with the devices' word alone.
	y.SetMemberStates(func(context.Context) (map[string]Teammate, error) {
		return map[string]Teammate{"sam@example.net": {State: TeammateAccepted}}, nil
	})
	stands(paired, unknown, standing{TeammateAccepted, "accepted, no device yet"})
	y.SetMemberStates(func(context.Context) (map[string]Teammate, error) {
		return nil, errors.New("the edge is down")
	})
	stands(paired, unknown, unknown)
	y2 := teammateYard(t)
	if got, err := y2.Teammates(y2.ctx); err != nil || len(got) != 0 {
		t.Fatalf("teammates with no mapping = %+v, %v, want none", got, err)
	}
}

// UninviteTeammate files the removal as the run ask `user uninvite <user>`
// on a new bead, addressed to the yard's operator: the card a
// `yardr bead ask --run` makes. An unknown user, an unmapped one and the
// caller's own are refused with their reasons, and file nothing.
func TestUninviteTeammate(t *testing.T) {
	t.Parallel()
	y := teammateYard(t)
	if err := y.WriteInvite(y.ctx, "eve", "eve@example.net", RoleMember, false, "mckean"); err != nil {
		t.Fatal(err)
	}
	filed, err := y.UninviteTeammate(y.ctx, "eve", "mckean")
	if err != nil {
		t.Fatal(err)
	}
	if filed.Bead == "" || filed.Ask != 1 {
		t.Fatalf("filed = %+v, want the new bead and its first ask", filed)
	}
	notes, err := y.Notes(y.ctx, filed.Bead)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Kind != NoteAsk || notes[0].Author != "mckean" {
		t.Fatalf("notes on the new bead = %+v, want the one ask by mckean", notes)
	}
	ask, err := ParseAsk(notes[0])
	if err != nil {
		t.Fatal(err)
	}
	if ask.Question != "Remove eve as a teammate?" || ask.To != "mckean" || len(ask.Context) != 1 {
		t.Errorf("the ask = %+v, want the removal question to mckean with its context", ask)
	}
	if ask.Run == nil || !slices.Equal(ask.Run.Argv, []string{"user", "uninvite", "eve"}) {
		t.Fatalf("the ask runs %+v, want exactly user uninvite eve", ask.Run)
	}
	if !strings.Contains(strings.Join(ask.Run.Does, " "), "reports the removal to the edge first") {
		t.Errorf("the card lacks the edge-first removal:\n%s", strings.Join(ask.Run.Does, "\n"))
	}
	// A member files the same card on the socket, to the operator.
	if _, err := y.UninviteTeammate(y.ctx, "eve", "ada"); err != nil {
		t.Errorf("a member filing a removal = %v", err)
	}
	head, err := y.Head(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ user, actor, want string }{
		{"nobody", "mckean", "user nobody"},
		{"nobody", "mckean", "not found"},
		{"ada", "mckean", "is no teammate"},
		{"ada", "mckean", "yardr user rm ada"},
		{"mckean", "mckean", "is the caller"},
	} {
		if _, err := y.UninviteTeammate(y.ctx, c.user, c.actor); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("uninviting %s as %s = %v, want %q", c.user, c.actor, err, c.want)
		}
	}
	if now, _ := y.Head(y.ctx); now != head {
		t.Errorf("the refused filings wrote %d events", now-head)
	}
}

// InviteTeammate files the invite as the run ask `user invite`, in the
// card's one stored form, on a new bead addressed to the yard's operator,
// as UninviteTeammate files a removal. Its preview reads the same card and
// files nothing; a refusal (a name taken, an address mapped, no edge, a
// word that is not one) reads the same from either, and files nothing.
func TestInviteTeammate(t *testing.T) {
	t.Parallel()
	y := teammateYard(t)
	if err := y.SetSetting(y.ctx, WebJWTUsersSetting, "ada@example.net=ada", "mckean"); err != nil {
		t.Fatal(err)
	}
	head, err := y.Head(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := y.InviteTeammate(y.ctx, "eve", "Eve@Example.net", "", false, true, "ada")
	if err != nil {
		t.Fatal(err)
	}
	does := strings.Join(preview.Does, "\n")
	if preview.Bead != "" || preview.Ask != 0 || !strings.Contains(does, "adds the user eve with the role member, and maps eve@example.net to eve") ||
		!strings.Contains(does, "eve can write to no crew member") {
		t.Fatalf("the preview = %+v, want the member card's sentences and no bead", preview)
	}
	if now, _ := y.Head(y.ctx); now != head {
		t.Fatalf("the preview wrote %d events", now-head)
	}
	for _, c := range []struct {
		name, email, role string
		crewTalk          bool
		want              []string
	}{
		{"eve", "Eve@Example.net", "", false, []string{"user", "invite", "eve", "--email", "eve@example.net"}},
		{"sam", "sam@example.net", RoleOperator, false, []string{"user", "invite", "sam", "--email", "sam@example.net", "--role", "operator"}},
		{"peg", "peg@example.net", RoleMember, true, []string{"user", "invite", "peg", "--email", "peg@example.net", "--crew-talk", "yes"}},
	} {
		filed, err := y.InviteTeammate(y.ctx, c.name, c.email, c.role, c.crewTalk, false, "ada")
		if err != nil {
			t.Fatalf("inviting %s = %v", c.name, err)
		}
		notes, err := y.Notes(y.ctx, filed.Bead)
		if err != nil {
			t.Fatal(err)
		}
		if len(notes) != 1 || notes[0].Seq != filed.Ask || notes[0].Author != "ada" {
			t.Fatalf("notes on %s's bead = %+v, want the one ask by ada", c.name, notes)
		}
		ask, err := ParseAsk(notes[0])
		if err != nil {
			t.Fatal(err)
		}
		if ask.Question != "Invite "+c.name+" as a teammate?" || ask.To != "mckean" || ask.Run == nil || !slices.Equal(ask.Run.Argv, c.want) {
			t.Errorf("the ask for %s = %q to %s running %+v, want %v to mckean", c.name, ask.Question, ask.To, ask.Run, c.want)
		}
	}
	head, err = y.Head(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, email, role, want string }{
		{"ada", "new@example.net", "", "there is a user ada already"},
		{"zed", "ADA@example.net", "", "is mapped to ada in web_jwt_users already"},
		{"zed", "zed@example.net", "boss", "a role is member or operator"},
		{"zed --role operator", "zed@example.net", "", `"zed --role operator" is not one word`},
		{"zed", "zed@example.net --role operator", "", "is not one word"},
		{"zed", "zed@example.net", "--role", "is not one word"},
		{"", "zed@example.net", "", `"" is not one word`},
	} {
		for _, preview := range []bool{true, false} {
			if _, err := y.InviteTeammate(y.ctx, c.name, c.email, c.role, false, preview, "ada"); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("inviting %q (preview %v) = %v, want %q", c.name, preview, err, c.want)
			}
		}
	}
	if now, _ := y.Head(y.ctx); now != head {
		t.Errorf("the refused invites wrote %d events", now-head)
	}
	// No edge: the card names the missing edge, previewed or filed.
	y2, _ := runYard(t)
	for _, preview := range []bool{true, false} {
		if _, err := y2.InviteTeammate(y2.ctx, "eve", "eve@example.net", "", false, preview, "mckean"); err == nil || !strings.Contains(err.Error(), "connected to no edge") {
			t.Errorf("inviting with no edge (preview %v) = %v", preview, err)
		}
	}
}
