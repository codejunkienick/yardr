package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

// operatorsAlone is what the page tells a reader who is no operator.
const operatorsAlone = "the people page is the operator's alone"

// peopleYard is the pairing yard (hosted where hosted is set, connected to an
// edge, jo its operator and sam a member) with the people of the list: eve,
// accepted at the edge, pat, invited and never mailed, sam, invited and
// mailed, and jo, who holds a device, are each mapped to an address; hal has
// none. The time the edge mailed them at is returned.
func peopleYard(t *testing.T, hosted bool) (*approveYard, time.Time) {
	t.Helper()
	y, _ := pairingYard(t, hosted)
	ctx := context.Background()
	for _, name := range []string{"eve", "pat", "hal"} {
		_, err := y.st.AddUser(ctx, name, "jo")
		must(t, err)
	}
	must(t, y.st.SetSetting(ctx, store.WebJWTUsersSetting,
		"eve@example.net=eve,jo@example.net=jo,pat@example.net=pat,sam@example.net=sam", "jo"))
	_, err := y.st.AddDevice(ctx, "jo", "laptop", "jo")
	must(t, err)
	mailed := time.Date(2026, time.December, 9, 10, 12, 0, 0, time.UTC)
	y.own.SetMemberStates(func(context.Context) (map[string]store.Teammate, error) {
		return map[string]store.Teammate{
			"eve@example.net": {State: store.TeammateAccepted, Mailed: &mailed},
			"pat@example.net": {State: store.TeammateInvited},
			"sam@example.net": {State: store.TeammateInvited, Mailed: &mailed},
		}, nil
	})
	return y, mailed
}

// openInvite is the invite card jo has open, with its bead, or none: the one
// ask of jo's whose question starts with "Invite".
func (y *approveYard) openInvite() (bead string, ask store.OpenAsk) {
	y.t.Helper()
	q, err := y.st.UserAsks(context.Background(), "jo", "jo")
	must(y.t, err)
	for _, o := range q.Open {
		if strings.HasPrefix(o.Question, "Invite ") {
			return o.Bead, o
		}
	}
	return "", store.OpenAsk{}
}

// The People page lists every user, joined by name to the row of their
// mapped address, in the yard's words: the role, the address or no address,
// where they stand at the edge with the time it mailed them, and the devices.
// It is the operator's alone, in the page and in its JSON; a member is
// refused, and so is a POST of theirs, which files nothing.
func TestPeopleListsEveryUserAndRefusesAMember(t *testing.T) {
	t.Parallel()
	y, mailed := peopleYard(t, true)
	jo, sam := y.token("jo@example.net"), y.token("sam@example.net")

	var page web.People
	r := y.getNoFollow("/people", jo, "Accept", "application/json")
	if r.status != 200 || json.Unmarshal([]byte(r.body), &page) != nil {
		t.Fatalf("GET /people as JSON: %d: %s", r.status, r.body)
	}
	mates, err := y.st.Teammates(context.Background())
	must(t, err)
	says := map[string]string{}
	for _, m := range mates {
		if m.Says == "" {
			t.Fatalf("teammate %s has empty Says: %+v", m.Name, m)
		}
		says[m.Name] = m.Says
	}
	type row struct{ name, role, email, state, says string }
	var got []row
	for _, p := range page.People {
		got = append(got, row{p.Name, p.Role, p.Email, p.State, p.Says})
	}
	want := []row{
		{"eve", "member", "eve@example.net", "accepted", says["eve"]},
		{"hal", "member", "", "", ""},
		{"jo", "operator", "jo@example.net", "paired", says["jo"]},
		{"pat", "member", "pat@example.net", "invited", says["pat"]},
		{"sam", "member", "sam@example.net", "invited", says["sam"]},
	}
	if len(got) != len(want) {
		t.Fatalf("the people are %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d is %+v, want %+v", i, got[i], want[i])
		}
	}
	if page.As != "jo" || page.Line() != "5 people, 4 with an address, 1 paired" || page.Invite == nil || page.Refused != "" {
		t.Errorf("the page is as %q, says %q, invite %+v, refused %q", page.As, page.Line(), page.Invite, page.Refused)
	}
	if jo := page.People[2]; len(jo.Devices) != 1 || jo.Devices[0].Name != "laptop" || jo.Mailed != nil {
		t.Errorf("jo's row is %+v, want the laptop and no mail", jo)
	}
	if eve := page.People[0]; eve.Mailed == nil || !eve.Mailed.Equal(mailed) {
		t.Errorf("eve's row is %+v, want the mail's time", eve)
	}

	r = y.getNoFollow("/people", jo)
	body := r.body
	if r.status != 200 {
		t.Fatalf("GET /people: %d: %s", r.status, body)
	}
	for _, in := range []string{`data-kind="table"`, "5 people, 4 with an address, 1 paired",
		says["eve"], says["pat"], "mailed ",
		`<span class="wv-nil">no address</span>`, "laptop", `href="/people" aria-current="page"`} {
		if !strings.Contains(body, in) {
			t.Errorf("the page lacks %q:\n%s", in, body)
		}
	}
	if strings.Contains(body, "sse-connect=\"/events?after=0") {
		t.Errorf("the page starts its stream at the beginning of the yard:\n%s", body)
	}

	// A member is refused, the page and its POST, and files nothing.
	head, err := y.st.Head(context.Background())
	must(t, err)
	for name, r := range map[string]resp{
		"the page":         y.getNoFollow("/people", sam),
		"the JSON":         y.getNoFollow("/people", sam, "Accept", "application/json"),
		"a POST":           y.post("/people", sam, url.Values{"name": {"zed"}, "email": {"zed@example.net"}}),
		"a POST naming jo": y.post("/people?as=jo", sam, url.Values{"name": {"zed"}, "email": {"zed@example.net"}, "as": {"jo"}, "user": {"jo"}}),
	} {
		if r.status != http.StatusForbidden || !strings.Contains(r.body, onPage(operatorsAlone)) && !strings.Contains(r.body, operatorsAlone) || strings.Contains(r.body, "eve@example.net") {
			t.Errorf("%s as a member: %d: %s", name, r.status, r.body)
		}
	}
	if now, _ := y.st.Head(context.Background()); now != head {
		t.Errorf("the member's requests wrote %d events", now-head)
	}
}

// On a hosted yard the page draws the invite form, and under it the card's
// own sentences as the draft in its query would file it: a member's, an
// operator's, with crew-talk, and the card's refusal where it would file none.
// A preview files nothing. Review (the POST) files the card as the signed-in
// operator whatever the form names, asked of the operator and in its one
// stored form, and lands on the card's bead page, where the approval stands; a
// card that would be refused files nothing and the page comes again with the
// draft and the card's words; and a POST from another site is refused first.
func TestPeopleInviteFormPreviewsAndFilesTheCard(t *testing.T) {
	t.Parallel()
	y, _ := peopleYard(t, true)
	ctx := context.Background()
	jo := y.token("jo@example.net")
	form := y.getNoFollow("/people", jo).body
	for _, in := range []string{`action="/people"`, `name="name"`, `name="email"`, `name="role"`, `name="crew_talk"`, `id="invite-says"`,
		`hx-get="/people"`, `hx-include="closest form"`, `formmethod="get"`, ">Review</button>"} {
		if !strings.Contains(form, in) {
			t.Errorf("the form lacks %q:\n%s", in, form)
		}
	}
	if strings.Contains(form, "adds the user") || strings.Contains(form, "wv-callout") {
		t.Errorf("a form with nothing typed says what a card would:\n%s", form)
	}
	head, err := y.st.Head(ctx)
	must(t, err)
	preview := func(query string) string {
		t.Helper()
		r := y.getNoFollow("/people?"+query, jo)
		if r.status != 200 {
			t.Fatalf("GET /people?%s: %d: %s", query, r.status, r.body)
		}
		return r.body
	}
	// A name alone asks the card nothing, as footplate's form does not.
	if got := preview("name=zed"); strings.Contains(got, "adds the user") || strings.Contains(got, "is not one word") {
		t.Errorf("a name alone is previewed:\n%s", got)
	}
	member := preview("name=zed&email=Zed%40Example.net&role=member")
	for _, in := range []string{`value="zed"`, `value="Zed@Example.net"`, "adds the user zed with the role member, and maps zed@example.net to zed",
		"zed can write to no crew member", "Crew talk off"} {
		if !strings.Contains(member, in) {
			t.Errorf("a member's preview lacks %q:\n%s", in, member)
		}
	}
	talk := preview("name=zed&email=zed%40example.net&crew_talk=yes")
	if !strings.Contains(talk, "They are not marked own-login-only") || !strings.Contains(talk, `<option value="yes" selected>`) {
		t.Errorf("a member's preview with crew-talk lacks its sentences or its choice:\n%s", talk)
	}
	operator := preview("name=zed&email=zed%40example.net&role=operator&crew_talk=yes")
	if !strings.Contains(operator, `<option value="operator" selected>`) || !strings.Contains(operator, "the user zed can approve and administer this yard") ||
		strings.Contains(operator, `name="crew_talk"`) {
		t.Errorf("an operator's preview lacks its sentences, or draws crew-talk, which is a member's alone:\n%s", operator)
	}
	// The draft in the JSON is the form as the card would take it: crew-talk
	// is a member's alone, so an operator's is never set.
	var draft web.People
	r := y.getNoFollow("/people?name=zed&email=zed%40example.net&role=operator&crew_talk=yes", jo, "Accept", "application/json")
	if json.Unmarshal([]byte(r.body), &draft) != nil || draft.Invite == nil || draft.Invite.Role != "operator" || draft.Invite.CrewTalk ||
		len(draft.Invite.Does) == 0 || draft.Invite.Refusal != "" {
		t.Errorf("the operator's draft as JSON: %d: %s", r.status, r.body)
	}
	for _, c := range []struct{ query, want string }{
		{"name=sam&email=new%40example.net", "there is a user sam already"},
		{"name=zed&email=sam%40example.net", "is mapped to sam in web_jwt_users already"},
		{"name=zed&email=zed%40example.net&role=boss", "adds the user zed with the role member"},
		{"name=zed%20--role%20operator&email=zed%40example.net", "is not one word"},
	} {
		if got := preview(c.query); !strings.Contains(got, c.want) {
			t.Errorf("the preview of %s lacks %q:\n%s", c.query, c.want, got)
		} else if strings.Contains(c.want, "already") && strings.Contains(got, "adds the user") {
			t.Errorf("the preview of %s says what a refused card would do:\n%s", c.query, got)
		}
	}
	if now, _ := y.st.Head(ctx); now != head {
		t.Fatalf("the previews wrote %d events", now-head)
	}

	// Review files it. The request's own user is the asker, whatever the
	// form and the query name.
	r = y.post("/people?as=sam&user=sam", jo, url.Values{"name": {"  zed "}, "email": {" Zed@Example.net"}, "role": {"member"}, "crew_talk": {"yes"},
		"as": {"sam"}, "user": {"sam"}, "actor": {"sam"}})
	bead, ask := y.openInvite()
	if ask.Ask == 0 || r.status != http.StatusSeeOther || r.header.Get("Location") != "/beads/"+bead {
		t.Fatalf("POST /people: %d to %q: %s, with the open invite %q ask %d", r.status, r.header.Get("Location"), r.body, bead, ask.Ask)
	}
	if want := "user invite zed --email zed@example.net --crew-talk yes"; ask.Question != "Invite zed as a teammate?" || ask.Asker != "jo" ||
		ask.Run == nil || strings.Join(ask.Run.Argv, " ") != want {
		t.Errorf("the card is %q by %s running %+v, want the question and %q by jo", ask.Question, ask.Asker, ask.Run, want)
	}
	// The card is on its bead's page for the operator, with the approval
	// the page already has: the weighty card's, under a fresh sign-in.
	page := y.getNoFollow(r.header.Get("Location"), jo)
	if page.status != 200 || !strings.Contains(page.body, "Invite zed as a teammate?") || !strings.Contains(page.body, "adds the user zed") ||
		!strings.Contains(page.body, approveButton) {
		t.Errorf("the bead page lacks the card or its approval: %d: %s", page.status, page.body)
	}
	// Approving it is the bead page's own: the gateway's fresh sign-in and its
	// return (the yard's server carries the invite out, and tests it).
	r = y.post("/beads/"+bead, jo, y.approveForm(bead, ask.Ask))
	loc, err := url.Parse(r.header.Get("Location"))
	if r.status != http.StatusSeeOther || err != nil || loc.Path != "/edge/reauth" {
		t.Fatalf("POST the approval: %d %q, want the gateway re-authentication", r.status, r.header.Get("Location"))
	}
	if got := y.askedState(bead, ask.Ask, "jo"); got != "open" {
		t.Fatalf("the invite is %s after the challenge, want it open", got)
	}
	fresh := y.token("jo@example.net", authAt(time.Now().Add(5*time.Second)))
	if r := y.getNoFollow(loc.Query().Get("return_to"), fresh); r.status != http.StatusSeeOther || r.header.Get("Location") != "/beads/"+bead {
		t.Fatalf("GET the return: %d %q: %s", r.status, r.header.Get("Location"), r.body)
	}
	if got := y.askedState(bead, ask.Ask, "jo"); got != "answered" {
		t.Fatalf("the invite is %s after the return, want it answered", got)
	}
	if w := y.witness(); w != store.WitnessFreshSignIn {
		t.Fatalf("the approval is witnessed %q, want a fresh sign-in", w)
	}
	// An operator is invited as one, and crew-talk is a member's alone.
	r = y.post("/people", jo, url.Values{"name": {"bea"}, "email": {"bea@example.net"}, "role": {"operator"}, "crew_talk": {"yes"}})
	if r.status != http.StatusSeeOther {
		t.Fatalf("POST /people for an operator: %d: %s", r.status, r.body)
	}
	q, err := y.st.UserAsks(ctx, "jo", "jo")
	must(t, err)
	var argvs []string
	for _, o := range q.Open {
		if strings.HasPrefix(o.Question, "Invite ") {
			argvs = append(argvs, strings.Join(o.Run.Argv, " "))
		}
	}
	if want := "user invite bea --email bea@example.net --role operator"; len(argvs) != 1 || argvs[0] != want {
		t.Errorf("the open invites are %q, want %q alone: zed's is answered, and crew-talk is a member's", argvs, want)
	}

	// A refused card, or nothing typed, files nothing and comes again with
	// the draft and the words.
	head, err = y.st.Head(ctx)
	must(t, err)
	for _, c := range []struct {
		form url.Values
		want string
	}{
		{url.Values{"name": {"sam"}, "email": {"new@example.net"}}, "there is a user sam already"},
		{url.Values{"name": {"sam"}}, "Name the person and the address"},
		{url.Values{"email": {"nobody@example.net"}}, "Name the person and the address"},
		{url.Values{"name": {"kit"}, "email": {"not-an-address"}}, "is no address"},
	} {
		r := y.post("/people", jo, c.form)
		if r.status != 200 || strings.Count(r.body, c.want) != 1 || !strings.Contains(r.body, `name="name"`) ||
			(c.form.Get("name") != "" && !strings.Contains(r.body, `value="`+c.form.Get("name")+`"`)) {
			t.Errorf("POST /people %v: %d: %s", c.form, r.status, r.body)
		}
	}
	if now, _ := y.st.Head(ctx); now != head {
		t.Errorf("the refused invites wrote %d events", now-head)
	}
	// Another site's POST is refused before anything is read.
	r = y.post("/people", jo, url.Values{"name": {"kit"}, "email": {"kit@example.net"}}, "Origin", "https://elsewhere.example.net")
	if r.status != http.StatusForbidden || !strings.Contains(r.body, "only from its own pages") {
		t.Errorf("a cross-origin POST: %d: %s", r.status, r.body)
	}
	if now, _ := y.st.Head(ctx); now != head {
		t.Errorf("the cross-origin POST wrote %d events", now-head)
	}
}

// A view that holds no gate for a weighty card draws the list and no form: the
// operator's view with no gateway (--as), and a gateway's view of a yard that
// is not hosted. Each says where an invite is filed, in the page and in its
// JSON, and its POST files nothing. A member's view and a view that acts as no
// one are refused as on a hosted yard.
func TestPeopleIsReadOnlyWhereTheViewHoldsNoGate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const says = "Only a hosted yard files an invite from this page"
	noForm := func(who, body string) {
		t.Helper()
		if !strings.Contains(body, says) || strings.Contains(body, `name="name"`) || strings.Contains(body, `action="/people"`) {
			t.Errorf("%s: the page draws a form, or lacks where an invite is filed:\n%s", who, body)
		}
	}

	// The operator's view with no gateway: the users, no form, no filing.
	f, _ := windowYard(t)
	r := f.get("/people")
	if r.status != 200 || !strings.Contains(r.body, "mckean") || !strings.Contains(r.body, `<span class="wv-nil">no address</span>`) {
		t.Fatalf("GET /people: %d: %s", r.status, r.body)
	}
	noForm("an --as operator", r.body)
	var page web.People
	f.getJSON("/people", &page)
	if page.As != "mckean" || page.Invite != nil || !strings.HasPrefix(page.Refused, says) || len(page.People) < 2 {
		t.Errorf("the JSON is as %q with form %+v, refused %q and %d people", page.As, page.Invite, page.Refused, len(page.People))
	}
	head, err := f.st.Head(ctx)
	must(t, err)
	r = f.postForm("/people", url.Values{"name": {"zed"}, "email": {"zed@example.net"}}, "Origin", f.ts.URL)
	if r.status != 200 {
		t.Fatalf("POST /people: %d: %s", r.status, r.body)
	}
	noForm("an --as operator's POST", r.body)
	if now, _ := f.st.Head(ctx); now != head {
		t.Errorf("the POST wrote %d events", now-head)
	}

	// A gateway's view of a yard that is not hosted.
	y, _ := peopleYard(t, false)
	mates, err := y.st.Teammates(ctx)
	must(t, err)
	jo := y.token("jo@example.net")
	r = y.getNoFollow("/people", jo)
	if r.status != 200 || len(mates) == 0 || !strings.Contains(r.body, mates[0].Says) {
		t.Fatalf("GET /people off a hosted yard: %d: %s", r.status, r.body)
	}
	noForm("a gateway's view of a yard that is not hosted", r.body)
	head, err = y.st.Head(ctx)
	must(t, err)
	r = y.post("/people", jo, url.Values{"name": {"zed"}, "email": {"zed@example.net"}})
	noForm("its POST", r.body)
	if _, ask := y.openInvite(); ask.Ask != 0 {
		t.Errorf("the POST filed ask %d", ask.Ask)
	}
	if now, _ := y.st.Head(ctx); now != head {
		t.Errorf("the POST wrote %d events", now-head)
	}

	// A member's --as view, and a view that acts as no one.
	member, _ := talkFixture(t, "jo")
	_, err = member.st.AddUser(ctx, "jo", "jo")
	must(t, err)
	none, _ := talkFixture(t, "")
	for who, g := range map[string]*fixture{"a member": member, "no one": none} {
		if r := g.get("/people"); r.status != http.StatusForbidden || !strings.Contains(r.body, onPage(operatorsAlone)) {
			t.Errorf("GET /people as %s: %d: %s", who, r.status, r.body)
		}
	}
}
