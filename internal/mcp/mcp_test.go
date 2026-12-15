package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/mcp"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/yardkey"
)

// The tests drive the tools through a real store (a throwaway one, as
// the depot's fixtures give), at the cheapest level that reaches the
// behaviour: a Service call, not a process. The wire shapes (both
// protocol eras, the typed-back number over the wire) are server_test.go's.

type yard struct {
	st    store.API
	owned *store.Store
	ctx   context.Context
}

type mailHookYard struct {
	mcp.Yard
	afterMail func(context.Context, string, string, string) error
}

func (y mailHookYard) Mail(ctx context.Context, to, text, actor string, files ...store.BlobFile) error {
	if err := y.Yard.Mail(ctx, to, text, actor, files...); err != nil {
		return err
	}
	if y.afterMail != nil {
		return y.afterMail(ctx, to, text, actor)
	}
	return nil
}

type readErrorYard struct {
	mcp.Yard
	settingsErr error
	crewErr     error
	blockersErr error
	sessionsErr error
	flowErr     error
}

func (y readErrorYard) ListSessions(ctx context.Context, f store.SessionFilter) ([]store.Session, error) {
	if y.sessionsErr != nil {
		return nil, y.sessionsErr
	}
	return y.Yard.ListSessions(ctx, f)
}

func (y readErrorYard) Settings(ctx context.Context) (map[string]string, error) {
	if y.settingsErr != nil {
		return nil, y.settingsErr
	}
	return y.Yard.Settings(ctx)
}

func (y readErrorYard) Crew(ctx context.Context) ([]store.CrewMember, error) {
	if y.crewErr != nil {
		return nil, y.crewErr
	}
	return y.Yard.Crew(ctx)
}

func (y readErrorYard) OpenBlockers(ctx context.Context, id string) ([]string, error) {
	if y.blockersErr != nil {
		return nil, y.blockersErr
	}
	return y.Yard.OpenBlockers(ctx, id)
}

func (y readErrorYard) NextStages(ctx context.Context, id string) (*store.NextStages, error) {
	if y.flowErr != nil {
		return nil, y.flowErr
	}
	return y.Yard.NextStages(ctx, id)
}

// noFilerYard lists every piece as one the store holds no filer for, which
// no store call can make: the store records a filer on every piece it makes.
type noFilerYard struct{ mcp.Yard }

func (y noFilerYard) ListBeads(ctx context.Context, f store.BeadFilter) ([]store.Bead, error) {
	beads, err := y.Yard.ListBeads(ctx, f)
	for i := range beads {
		beads[i].CreatedBy = nil
	}
	return beads, err
}

func newYard(t *testing.T) *yard {
	t.Helper()
	api, owned := storetest.NewOwned(t)
	y := &yard{st: api, owned: owned, ctx: context.Background()}
	if _, err := y.st.AddUser(y.ctx, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.AddUser(y.ctx, "bob", "ada"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.SetSetting(y.ctx, store.OperatorSetting, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.PutCrew(y.ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "ada"); err != nil {
		t.Fatal(err)
	}
	return y
}

func (y *yard) depot(t *testing.T, name string) {
	t.Helper()
	if err := y.st.PutDepot(y.ctx, store.Depot{Name: name, Kind: store.DepotDir, Path: t.TempDir()}, "ada"); err != nil {
		t.Fatal(err)
	}
}

func (y *yard) work(t *testing.T, title, depot, owner string) string {
	t.Helper()
	return y.bead(t, store.NewBead{Title: title, Depot: depot, For: owner})
}

// bead files a task as the yardmaster does, for the tests that need what
// work leaves out: a stage, a label, a blocker, no project.
func (y *yard) bead(t *testing.T, nb store.NewBead) string {
	t.Helper()
	nb.Type = "task"
	b, err := y.st.CreateBead(y.ctx, nb, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	return b.ID
}

func (y *yard) ask(t *testing.T, bead string, ask store.Ask) uint64 {
	t.Helper()
	seq, err := y.st.AddAsk(y.ctx, bead, ask, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// The first bytes that make a blob a PNG, a JPEG and a PDF, as the yard reads
// them: the kinds the words that name a file tell apart, a picture twice and a
// file, beside any other bytes, which are a text.
const (
	pngHead  = "\x89PNG\r\n\x1a\n"
	jpegHead = "\xff\xd8\xff\xe0"
	pdfHead  = "%PDF-1.4 "
)

// blob puts the bytes in the yard and answers the ref it holds for them: the
// type the bytes say and no name, which whoever writes the ask, note or mail
// gives beside the hash.
func (y *yard) blob(t *testing.T, data string) store.BlobRef {
	t.Helper()
	ref, err := y.st.PutBlob(y.ctx, []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return *ref
}

// linkNorth links the peer north, receiving mail and exposing ada, and
// answers the key the intake is signed with.
func (y *yard) linkNorth(t *testing.T) string {
	t.Helper()
	k, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "north.key"))
	if err != nil {
		t.Fatal(err)
	}
	key := store.Public(k)
	if _, err := y.st.AddPeer(y.ctx, store.Peer{Name: "north", Key: key, URL: "http://north.test"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.AllowPeer(y.ctx, "north", store.PeerAllow{Receive: []string{"mail"}, Expose: []string{"ada"}}, "ada"); err != nil {
		t.Fatal(err)
	}
	return key
}

// takePeerMail takes one mail from the peer, as the receiver takes it.
func (y *yard) takePeerMail(t *testing.T, key, id, to, from, text string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"to": to, "from": from, "text": text})
	got, err := y.owned.PeerReceive(y.ctx, "north", key, []store.PeerMessage{{ID: id, Kind: store.PeerMail, Body: body}})
	if err != nil || got[0].Refused != "" {
		t.Fatalf("PeerReceive = %+v, %v", got, err)
	}
}

// sessionPane is the pid of the pane the session-mail tests make up: no
// process has it, so none of the test's own calls is taken for the
// session's.
const sessionPane = 1 << 30

// sessionMail is mail to to from the agent working yd-1, written from its
// pane, so the mail names its bead.
func (y *yard) sessionMail(t *testing.T, to, text string) {
	t.Helper()
	if err := y.st.PutGroup(y.ctx, store.Group{Name: "g", Runner: "fake"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.CreateBead(y.ctx, store.NewBead{ID: "yd-1", Title: "the shed", Stage: "new"}, "ada"); err != nil {
		t.Fatal(err)
	}
	sess, err := y.st.Claim(y.ctx, "yd-1", "g", "new", "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.st.MarkRunning(y.ctx, sess.ID, map[string]any{"agent": "yd-1-new", "shell_pid": sessionPane}); err != nil {
		t.Fatal(err)
	}
	if err := y.owned.Mail(store.WithCaller(y.ctx, sessionPane), to, text, "yd-1-new"); err != nil {
		t.Fatal(err)
	}
}

func svc(y *yard, connection string) *mcp.Service {
	return &mcp.Service{Yard: y.st, User: "ada", Connection: connection, Now: time.Now}
}

// plain holds a result to the plain-words bar: no yard noun unexplained.
// The one allowed shape is the terminal command a refusal names, which
// is the person's own to type.
func plain(t *testing.T, text string) {
	t.Helper()
	lower := strings.ToLower(strings.ReplaceAll(text, "yardr bead answer", ""))
	for _, word := range []string{"bead", "depot", "flow", "stage", "seq", "label"} {
		if strings.Contains(lower, word) {
			t.Errorf("the result uses the yard word %q:\n%s", word, text)
		}
	}
}

// whenWords is a time as the account says it ("Sun 8 Nov at 12:30"), so
// a test can compare the words around it exactly, without the clock.
var whenWords = regexp.MustCompile(`(Mon|Tue|Wed|Thu|Fri|Sat|Sun) \d{1,2} [A-Z][a-z]{2}( \d{4})? at \d{2}:\d{2}`)

// accountSection reads one section of the account (its heading, a pattern,
// without the colon): the project heads in the order they come, and the
// lines under each, without their dash. A section the account lacks reads
// as no heads at all.
func accountSection(text, heading string) (heads []string, lines map[string][]string) {
	loc := regexp.MustCompile(`\n` + heading + `:\n`).FindStringIndex(text)
	if loc == nil {
		return nil, nil
	}
	body, _, _ := strings.Cut(text[loc[1]:], "\n\n")
	lines = map[string][]string{}
	head := ""
	for _, l := range strings.Split(body, "\n") {
		if line, ok := strings.CutPrefix(l, "- "); ok {
			lines[head] = append(lines[head], line)
			continue
		}
		head = strings.TrimSuffix(l, ":")
		heads = append(heads, head)
	}
	return heads, lines
}

func TestNoUserRefusesEveryTool(t *testing.T) {
	y := newYard(t)
	s := &mcp.Service{Yard: y.st, User: ""}
	calls := []func() error{
		func() error { _, err := s.WhatIsHappening(y.ctx, "", "", false); return err },
		func() error { _, err := s.AskForSomething(y.ctx, "a thing", ""); return err },
		func() error { _, err := s.WhatWaitsForMe(y.ctx); return err },
		func() error {
			_, err := s.Answer(y.ctx, mcp.AnswerInput{Work: "x", Question: 1, Pick: 1}, false)
			return err
		},
		func() error { _, err := s.AskTheYardmaster(y.ctx, "hi", true, nil); return err },
		func() error { _, err := s.ReadMyMail(y.ctx, 0, 0); return err },
		func() error { _, err := s.AddNote(y.ctx, "x", "a note"); return err },
		func() error { _, err := s.ReplyToMail(y.ctx, 1, "thanks"); return err },
		func() error { _, err := s.Reword(y.ctx, "x", "a new title", ""); return err },
		func() error { _, err := s.Withdraw(y.ctx, "x", "no longer wanted"); return err },
	}
	for i, call := range calls {
		if err := call(); err == nil || err.Error() != mcp.NoUserMessage {
			t.Errorf("call %d = %v, want the one no-user message", i, err)
		}
	}
}

func TestAskForSomethingDepotResolution(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	// No project at all: refuse, listing none, and file nothing.
	if _, err := s.AskForSomething(y.ctx, "Write the report", ""); err == nil ||
		!strings.Contains(err.Error(), "Your projects are: none yet") {
		t.Fatalf("no projects: %v", err)
	}
	y.depot(t, "yardr")
	// The one project needs no name, and takes the bead.
	res, err := s.AskForSomething(y.ctx, "Write the report\n\nWhat done looks like: a page the team reads.\n\nNot a slide deck.", "")
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if res.Structured["project"] != "yardr" || res.Structured["title"] != "Write the report" {
		t.Fatalf("filed as %+v", res.Structured)
	}
	// The first line is the title and the words after it, trimmed, are the
	// body, which does not say the title again. The work is filed at the
	// priority a bead made without one has (yardr bead create's), not P0,
	// which a route takes before it reads a label.
	filed, err := y.st.GetBead(y.ctx, res.Structured["work"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if want := "What done looks like: a page the team reads.\n\nNot a slide deck."; filed.Body != want {
		t.Fatalf("the filed work's body = %q, want %q", filed.Body, want)
	}
	if filed.Priority != store.DefaultPriority {
		t.Fatalf("the filed work is P%d, want P%d", filed.Priority, store.DefaultPriority)
	}
	// Cutting the stored title does not move the original first line into
	// the body.
	long := strings.Repeat("word ", 40) + "end"
	for _, tc := range []struct{ request, body string }{
		{request: long},
		{request: long + "\nand what done looks like", body: "and what done looks like"},
	} {
		res, err := s.AskForSomething(y.ctx, tc.request, "")
		if err != nil {
			t.Fatal(err)
		}
		filed, err := y.st.GetBead(y.ctx, res.Structured["work"].(string))
		if err != nil {
			t.Fatal(err)
		}
		cut, wasCut := strings.CutSuffix(filed.Title, "…")
		if !wasCut || !strings.HasPrefix(tc.request, cut) || filed.Body != tc.body {
			t.Fatalf("filed %q as %q with the body %q, want its first line cut short for the title and body %q", tc.request, filed.Title, filed.Body, tc.body)
		}
	}
	// A name that is not the one project refuses the same way.
	if _, err := s.AskForSomething(y.ctx, "Other", "shop"); err == nil ||
		!strings.Contains(err.Error(), "Your projects are: yardr") {
		t.Fatalf("wrong project: %v", err)
	}
	y.depot(t, "shop")
	// Several projects: missing names none, a named one files there.
	// (The names are listed as the yard lists its projects.)
	if _, err := s.AskForSomething(y.ctx, "Other", ""); err == nil ||
		!strings.Contains(err.Error(), "Your projects are:") ||
		!strings.Contains(err.Error(), "yardr") || !strings.Contains(err.Error(), "shop") {
		t.Fatalf("several, unnamed: %v", err)
	}
	res, err = s.AskForSomething(y.ctx, "Stock the shelves", "Shop")
	if err != nil {
		t.Fatal(err)
	}
	if res.Structured["project"] != "shop" {
		t.Fatalf("filed as %+v, want the named project", res.Structured)
	}
	// A partial name files where it picks exactly one project, through
	// the same call a device makes.
	res, err = s.AskForSomething(y.ctx, "Sweep the shop", "sho")
	if err != nil {
		t.Fatal(err)
	}
	if res.Structured["project"] != "shop" {
		t.Fatalf("filed as %+v, want the one project it picks", res.Structured)
	}
	bead, err := y.st.GetBead(y.ctx, res.Structured["work"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if bead.Originator != "ada" || bead.Type != "task" {
		t.Fatalf("the filed work = %+v, want ada's task", bead)
	}
}

func TestWhatIsHappening(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	y.depot(t, "shop")
	s := svc(y, "")
	mine := y.work(t, "Write the report", "yardr", "ada")
	y.work(t, "Bob's thing", "yardr", "bob")
	done := y.work(t, "Old report", "yardr", "ada")
	if _, err := y.st.CloseBead(y.ctx, done, "done", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	held := y.work(t, "Stuck thing", "yardr", "ada")
	if _, err := y.st.SetHold(y.ctx, held, true, store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	// The other states are reached by what the account reads: an open
	// blocker, the parked label, a stage. The first that fits wins, so a
	// held piece that is also parked is stuck, a blocked piece in the
	// backlog is stuck, and a parked piece in the decide stage is parked.
	// The last piece has no project.
	y.bead(t, store.NewBead{Title: "Wait for the figures", Depot: "yardr", Stage: "backlog", BlockedBy: []string{mine}, For: "ada"})
	heldParked := y.bead(t, store.NewBead{Title: "Held and parked", Depot: "shop", Stage: "backlog", Labels: []string{"parked"}, For: "ada"})
	if _, err := y.st.SetHold(y.ctx, heldParked, true, store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	y.bead(t, store.NewBead{Title: "Set the logo aside", Depot: "shop", Stage: "backlog", Labels: []string{"parked"}, For: "ada"})
	y.bead(t, store.NewBead{Title: "Parked decision", Depot: "yardr", Stage: "decide", Labels: []string{"parked"}, For: "ada"})
	y.bead(t, store.NewBead{Title: "Pick the colours", Depot: "yardr", Stage: "decide", For: "ada"})
	y.bead(t, store.NewBead{Title: "Tidy the footer", Depot: "yardr", Stage: "siding", For: "ada"})
	// Two more stages belong to people: ready, where small work folded into
	// one waits to be sent to build, and triage, where a report or a change
	// from outside waits to be accepted.
	y.bead(t, store.NewBead{Title: "Three small fixes, folded", Depot: "yardr", Stage: "ready", For: "ada"})
	y.bead(t, store.NewBead{Title: "A stranger's report", Depot: "yardr", Stage: "triage", For: "ada"})
	y.bead(t, store.NewBead{Title: "Plan the stall", Depot: "shop", Stage: "backlog", For: "ada"})
	y.bead(t, store.NewBead{Title: "A thought with no project", Stage: "backlog", For: "ada"})
	// Work that goes by a flow has an end. A piece closed in the stage that
	// ends it is finished; one closed in any other stage was closed early,
	// whoever closed it, and says why. The two projects above have no flow,
	// so their closed piece has no end to stop short of and stays finished.
	y.depot(t, "mill")
	line, err := store.ParseFlow("backlog -> new\nnew -> merged on done | backlog\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	line.Name = "line"
	if _, err := y.st.PutFlow(y.ctx, *line, "ada"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.SetFlowPointer(y.ctx, "mill", "", "line", "ada"); err != nil {
		t.Fatal(err)
	}
	landed := y.bead(t, store.NewBead{Title: "Print the leaflets", Depot: "mill", Stage: "new", For: "ada"})
	if _, err := y.st.Advance(y.ctx, landed, "merged", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	// A request the person files and withdraws through the tools is closed
	// in the stage the flow starts it in. Its reason has two lines, so the
	// account's line keeps the first and the piece's own view the whole.
	const bannerWhy = "the stall is cancelled\nso no banner is needed"
	filed, err := s.AskForSomething(y.ctx, "Order the stall banner", "mill")
	if err != nil {
		t.Fatal(err)
	}
	banner := filed.Structured["work"].(string)
	if _, err := s.Withdraw(y.ctx, banner, bannerWhy); err != nil {
		t.Fatal(err)
	}
	if got := y.get(t, banner); got.Status != "closed" || got.Stage != "backlog" {
		t.Fatalf("the withdrawn request = %s, want it closed in backlog", shown(got))
	}
	duplicate := y.bead(t, store.NewBead{Title: "Book the stall", Depot: "mill", Stage: "new", For: "ada"})
	if _, err := y.st.CloseBead(y.ctx, duplicate, "Duplicate of the banner request", store.Expect{}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	// A close without a reason has none to say, and a long first line is cut
	// as a title is, once, though more lines follow it.
	bare := y.bead(t, store.NewBead{Title: "Hold the sale", Depot: "mill", Stage: "new", For: "ada"})
	if _, err := y.st.CloseBead(y.ctx, bare, "", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	longWhy := strings.Repeat("word ", 40) + "end\nand a second line"
	long := y.bead(t, store.NewBead{Title: "Print the posters", Depot: "mill", Stage: "new", For: "ada"})
	if _, err := y.st.CloseBead(y.ctx, long, longWhy, store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	res, err := s.WhatIsHappening(y.ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	for _, want := range []string{"Write the report", "Old report", "Stuck thing", "on hold"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the account lacks %q:\n%s", want, res.Text)
		}
	}
	if strings.Contains(res.Text, "Bob's thing") {
		t.Errorf("another person's work is in the account:\n%s", res.Text)
	}
	// Each piece is told in its own state, under that state's heading and
	// its project's head, with the words that say why or when. The item and
	// the line carry the same words, so a client that shows only the
	// structured part loses nothing. The cases are in the order of the
	// states, which is the order of the headings and of the list.
	states := []struct{ state, heading string }{
		{"finished", "Finished lately"},
		{"closed early", "Closed before they were finished"},
		{"stuck", "Stuck"},
		{"parked", "Parked"},
		{"waiting", "Waiting"},
		{"not started", "Not started"},
		{"under way", "Under way"},
	}
	cases := []struct{ title, state, project, detail string }{
		{"Old report", "finished", "yardr", "finished <when>"},
		{"Print the leaflets", "finished", "mill", "finished <when>"},
		{"Order the stall banner", "closed early", "mill", "closed <when>: the stall is cancelled…"},
		{"Book the stall", "closed early", "mill", "closed <when>: Duplicate of the banner request"},
		{"Hold the sale", "closed early", "mill", "closed <when>"},
		{"Print the posters", "closed early", "mill", "closed <when>: " + strings.Repeat("word ", 31) + "word…"},
		{"Stuck thing", "stuck", "yardr", "it is on hold, waiting for a person"},
		{"Wait for the figures", "stuck", "yardr", "it is waiting for other work to finish first"},
		{"Held and parked", "stuck", "shop", "it is on hold, waiting for a person"},
		{"Set the logo aside", "parked", "shop", "last touched <when>"},
		{"Parked decision", "parked", "yardr", "last touched <when>"},
		{"Pick the colours", "waiting", "yardr", "it is waiting for a person to decide"},
		{"Tidy the footer", "waiting", "yardr", "it is waiting to be combined with other small work"},
		{"Three small fixes, folded", "waiting", "yardr", "it is waiting for a person to send it to build"},
		{"A stranger's report", "waiting", "yardr", "it is waiting for a person to accept it"},
		{"Plan the stall", "not started", "shop", "last touched <when>"},
		{"A thought with no project", "not started", "", "last touched <when>"},
		{"Write the report", "under way", "yardr", "last touched <when>"},
	}
	headings := map[string]string{}
	// What changed comes after the counts and before the first state.
	changed := "Changed since " + whenWords.String()
	last := -1
	if loc := regexp.MustCompile(`\n` + changed + `:\n`).FindStringIndex(res.Text); loc == nil {
		t.Errorf("the account lacks what changed:\n%s", res.Text)
	} else {
		last = loc[0]
	}
	for _, st := range states {
		headings[st.state] = st.heading
		at := strings.Index(res.Text, "\n"+st.heading+":\n")
		if at <= last {
			t.Errorf("the heading %q is missing or out of order:\n%s", st.heading, res.Text)
		}
		last = at
	}
	list, _ := res.Structured["work_list"].([]map[string]any)
	if len(list) != len(cases) {
		t.Fatalf("work_list has %d pieces, want %d: %+v", len(list), len(cases), list)
	}
	byTitle := map[string]map[string]any{}
	for i, item := range list {
		byTitle[item["title"].(string)] = item
		if item["state"] != cases[i].state {
			t.Errorf("work_list[%d] is %v, want a piece that is %s", i, item["state"], cases[i].state)
		}
	}
	for _, c := range cases {
		item := byTitle[c.title]
		if item == nil {
			t.Errorf("the account lacks %q:\n%s", c.title, res.Text)
			continue
		}
		var project any // absent, not empty, for a piece with no project
		if c.project != "" {
			project = c.project
		}
		detail, _ := item["detail"].(string)
		if item["state"] != c.state || item["project"] != project || whenWords.ReplaceAllString(detail, "<when>") != c.detail {
			t.Errorf("%q = %+v, want state %q, project %q, detail %q", c.title, item, c.state, c.project, c.detail)
		}
		head := "With no project"
		if c.project != "" {
			head = "In " + c.project
		}
		_, lines := accountSection(res.Text, headings[c.state])
		if !slices.Contains(lines[head], c.title+" ("+detail+")") {
			t.Errorf("under %q, %q the account lacks the line %q:\n%s", headings[c.state], head, c.title+" ("+detail+")", res.Text)
		}
	}
	// The account opens with the counts, by state and by project in each:
	// the project with most pieces first, ties by name, and the pieces with
	// no project last. The sections go in the same order, and the structured
	// part has the counts, and their words too.
	counts := "Your work: 2 finished (1 in mill, 1 in yardr), 4 closed early (4 in mill), 3 stuck (2 in yardr, 1 in shop), " +
		"2 parked (1 in shop, 1 in yardr), 4 waiting (4 in yardr), 2 not started (1 in shop, 1 with no project), 1 under way (1 in yardr)."
	if first, _, _ := strings.Cut(res.Text, "\n"); first != counts {
		t.Errorf("the account opens with\n%s\nwant\n%s", first, counts)
	}
	wantStates := []map[string]any{
		{"state": "finished", "count": 2, "projects": []map[string]any{{"project": "mill", "count": 1}, {"project": "yardr", "count": 1}}},
		{"state": "closed early", "count": 4, "projects": []map[string]any{{"project": "mill", "count": 4}}},
		{"state": "stuck", "count": 3, "projects": []map[string]any{{"project": "yardr", "count": 2}, {"project": "shop", "count": 1}}},
		{"state": "parked", "count": 2, "projects": []map[string]any{{"project": "shop", "count": 1}, {"project": "yardr", "count": 1}}},
		{"state": "waiting", "count": 4, "projects": []map[string]any{{"project": "yardr", "count": 4}}},
		{"state": "not started", "count": 2, "projects": []map[string]any{{"project": "shop", "count": 1}, {"count": 1}}},
		{"state": "under way", "count": 1, "projects": []map[string]any{{"project": "yardr", "count": 1}}},
	}
	if summary, _ := res.Structured["summary"].(map[string]any); summary["text"] != counts || !reflect.DeepEqual(summary["states"], wantStates) {
		t.Errorf("the summary is %+v, want the counts %q and the states %+v", summary, counts, wantStates)
	}
	for heading, want := range map[string][]string{
		"Stuck":       {"In yardr", "In shop"},
		"Parked":      {"In shop", "In yardr"},
		"Not started": {"In shop", "With no project"},
	} {
		if heads, _ := accountSection(res.Text, heading); !slices.Equal(heads, want) {
			t.Errorf("under %q the heads are %v, want %v", heading, heads, want)
		}
	}
	// The window is the last day when none is asked for, and every piece
	// here was just touched, so every piece changed inside it: the changed
	// section lists them all, whatever their state, and each item says when.
	// Its lines give the state in the brackets, since no state's heading
	// stands over them.
	heads, lines := accountSection(res.Text, changed)
	if !slices.Equal(heads, []string{"In yardr", "In mill", "In shop", "With no project"}) ||
		len(lines["In yardr"]) != 9 || len(lines["In mill"]) != 5 || len(lines["In shop"]) != 3 || len(lines["With no project"]) != 1 {
		t.Errorf("the changed section is %v %v, want all %d pieces under their projects:\n%s", heads, lines, len(cases), res.Text)
	}
	if got := whenWords.ReplaceAllString(strings.Join(lines["In shop"], "\n"), "<when>"); got !=
		"Held and parked (stuck, changed <when>)\nSet the logo aside (parked, changed <when>)\nPlan the stall (not started, changed <when>)" {
		t.Errorf("the changed lines under In shop are\n%s", got)
	}
	// A piece closed early is told so in the brackets, and one that ended where
	// its flow ends is told finished.
	for _, want := range []string{"Print the leaflets (finished, changed <when>)", "Order the stall banner (closed early, changed <when>)"} {
		if !slices.ContainsFunc(lines["In mill"], func(line string) bool { return whenWords.ReplaceAllString(line, "<when>") == want }) {
			t.Errorf("the changed lines under In mill lack %q: %v", want, lines["In mill"])
		}
	}
	for _, item := range list {
		if item["changed"] != item["updated"] {
			t.Errorf("%v changed %v, want it at its update, %v", item["title"], item["changed"], item["updated"])
		}
	}
	// A window that opens after most of the work was last touched lists
	// only what changed in it. The note below is the one write after it:
	// that piece is changed, the rest are not, and all are still told in
	// their states.
	opens := time.Now()
	if err := y.st.AddNote(y.ctx, mine, "the figures arrived", "bob"); err != nil {
		t.Fatal(err)
	}
	res, err = s.WhatIsHappening(y.ctx, "", opens.UTC().Format(time.RFC3339Nano), false)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	heads, lines = accountSection(res.Text, changed)
	if !slices.Equal(heads, []string{"In yardr"}) || len(lines["In yardr"]) != 1 ||
		whenWords.ReplaceAllString(lines["In yardr"][0], "<when>") != "Write the report (under way, changed <when>)" {
		t.Errorf("the changed section is %v %v, want the one piece the note touched:\n%s", heads, lines, res.Text)
	}
	for _, item := range res.Structured["work_list"].([]map[string]any) {
		if _, isChanged := item["changed"]; isChanged != (item["work"] == mine) {
			t.Errorf("%v: changed is %v, want it on %q alone", item["title"], item["changed"], "Write the report")
		}
	}
	if _, lines := accountSection(res.Text, "Stuck"); len(lines["In yardr"]) != 2 {
		t.Errorf("a window that opens late hides the pieces it did not change from their states:\n%s", res.Text)
	}
	// A closed piece outside the window still appears when it is updated
	// inside it; it belongs in Changed since, in the state it was closed in
	// (finished, or closed early) and with its update time, but not under
	// that state's heading.
	oldClosed := y.work(t, "An older finished piece", "yardr", "ada")
	if _, err := y.st.CloseBead(y.ctx, oldClosed, "done", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	oldEarly := y.bead(t, store.NewBead{Title: "An older withdrawn piece", Depot: "mill", Stage: "new", For: "ada"})
	if _, err := y.st.CloseBead(y.ctx, oldEarly, "no longer needed", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	oldSince := time.Now()
	for _, id := range []string{oldClosed, oldEarly} {
		if err := y.st.AddNote(y.ctx, id, "a later note", "bob"); err != nil {
			t.Fatal(err)
		}
	}
	res, err = s.WhatIsHappening(y.ctx, "", oldSince.UTC().Format(time.RFC3339Nano), false)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	_, lines = accountSection(res.Text, changed)
	if len(lines["In yardr"]) != 1 || whenWords.ReplaceAllString(lines["In yardr"][0], "<when>") != "An older finished piece (finished, changed <when>)" ||
		len(lines["In mill"]) != 1 || whenWords.ReplaceAllString(lines["In mill"][0], "<when>") != "An older withdrawn piece (closed early, changed <when>)" {
		t.Errorf("the older pieces changed inside the window are %v:\n%s", lines, res.Text)
	}
	for _, heading := range []string{"Finished lately", "Closed before they were finished"} {
		if heads, _ := accountSection(res.Text, heading); heads != nil {
			t.Errorf("an older piece appeared under %s:\n%s", heading, res.Text)
		}
	}
	summary, _ := res.Structured["summary"].(map[string]any)
	summaryText, _ := summary["text"].(string)
	if !strings.HasPrefix(summaryText, "Your work: 1 finished (1 in yardr), 1 closed early (1 in mill),") {
		t.Errorf("the older pieces are missing from the summary: %+v", summary)
	}
	older := map[string]string{}
	for _, item := range res.Structured["work_list"].([]map[string]any) {
		if (item["work"] == oldClosed || item["work"] == oldEarly) && item["changed"] == item["updated"] {
			older[item["work"].(string)] = item["state"].(string) + ": " + whenWords.ReplaceAllString(item["detail"].(string), "<when>")
		}
	}
	if want := map[string]string{oldClosed: "finished: finished <when>", oldEarly: "closed early: closed <when>: no longer needed"}; !reflect.DeepEqual(older, want) {
		t.Errorf("the structured account tells the changed older pieces %v, want %v", older, want)
	}
	// The window ends at the clock's now: with the clock an hour before the
	// work was touched, none of it is changed, and the piece finished after
	// that is not finished lately, while the open work is still told.
	early := &mcp.Service{Yard: y.st, User: "ada", Now: func() time.Time { return opens.Add(-time.Hour) }}
	res, err = early.WhatIsHappening(y.ctx, "", opens.Add(-2*time.Hour).UTC().Format(time.RFC3339Nano), false)
	if err != nil {
		t.Fatal(err)
	}
	if heads, _ := accountSection(res.Text, changed); heads != nil || strings.Contains(res.Text, "Old report") || !strings.Contains(res.Text, "Write the report") {
		t.Errorf("a window that ends before the work was touched is\n%s", res.Text)
	}
	// One piece in full, with its notes. A note's files are told under it, each
	// by its name or, where it has none (a paste), by its kind: a picture, a text,
	// or a file for any other.
	scan, photo := y.blob(t, pngHead+"the scan"), y.blob(t, pngHead+"the photo")
	figures, offer := y.blob(t, "the figures, in words"), y.blob(t, pdfHead+"the offer")
	if err := y.st.AddNote(y.ctx, mine, "the scan and the offer", "bob",
		store.BlobFile{Hash: scan.Hash, Name: "scan.png"}, store.BlobFile{Hash: photo.Hash},
		store.BlobFile{Hash: figures.Hash}, store.BlobFile{Hash: offer.Hash}); err != nil {
		t.Fatal(err)
	}
	res, err = s.WhatIsHappening(y.ctx, mine, "", false)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if !strings.Contains(res.Text, "the figures arrived") || res.Structured["work"] != mine {
		t.Fatalf("the one piece:\n%s\n%+v", res.Text, res.Structured)
	}
	// The one line is the note with files'; the note without says nothing of them.
	if want := "\n  the scan and the offer\n  (with: scan.png, a picture, a text, a file)"; !strings.Contains(res.Text, want) || strings.Count(res.Text, "(with:") != 1 {
		t.Errorf("the notes' files are told as\n%s\nwant the one line %q", res.Text, want)
	}
	// Asked for by name, each piece is told in the state the account tells
	// it in, in the account's sentence ("It is <state> (<detail>)"), and its
	// structured part carries the same work, title, state, project and
	// detail as the account's item: a piece not started, parked, waiting or
	// stuck is not "under way" for being asked about alone.
	for _, c := range cases {
		id, _ := byTitle[c.title]["work"].(string)
		res, err := s.WhatIsHappening(y.ctx, id, "", false)
		if err != nil {
			t.Fatal(err)
		}
		plain(t, res.Text)
		var project any // absent, not empty, for a piece with no project
		if c.project != "" {
			project = c.project
		}
		detail, _ := res.Structured["detail"].(string)
		if res.Structured["work"] != id || res.Structured["title"] != c.title || res.Structured["state"] != c.state ||
			res.Structured["project"] != project || whenWords.ReplaceAllString(detail, "<when>") != c.detail {
			t.Errorf("%q asked for alone = %+v, want state %q, project %q, detail %q", c.title, res.Structured, c.state, c.project, c.detail)
		}
		if want := fmt.Sprintf("%s\nIt is %s (%s).", c.title, c.state, detail); !strings.HasPrefix(res.Text, want) {
			t.Errorf("%q asked for alone is\n%s\nwant it to start\n%s", c.title, res.Text, want)
		}
	}
	// A piece closed early says why in the words it was closed with, whole and
	// on a line of its own after its state, where the account's line kept the
	// first line. A finished piece's reason is the word for where it ended
	// ("merged" for the one the flow ended), which tells the person nothing:
	// it is not said, and neither is one the flow's ending never gave.
	for _, c := range []struct{ work, state, why string }{
		{banner, "closed early", bannerWhy},
		{duplicate, "closed early", "Duplicate of the banner request"},
		{long, "closed early", longWhy},
		{bare, "closed early", ""},
		{landed, "finished", ""},
		{done, "finished", ""},
	} {
		res, err := s.WhatIsHappening(y.ctx, c.work, "", false)
		if err != nil {
			t.Fatal(err)
		}
		plain(t, res.Text)
		if res.Structured["state"] != c.state {
			t.Errorf("%s is %v, want %s", c.work, res.Structured["state"], c.state)
		}
		afterState := strings.Join(strings.Split(res.Text, "\n")[2:], "\n") // past the title and the state line
		switch {
		case c.why == "" && strings.Contains(res.Text, "Why it was closed"):
			t.Errorf("%s says why it was closed, and it was finished:\n%s", c.work, res.Text)
		case c.why != "" && !strings.HasPrefix(afterState, "Why it was closed: "+c.why):
			t.Errorf("%s does not say why it was closed, whole, after its state:\n%s\nwant it to say %q", c.work, res.Text, c.why)
		}
		if c.state == "finished" && strings.Contains(res.Text, "merged") {
			t.Errorf("%s says the assembly's word for where it ended:\n%s", c.work, res.Text)
		}
	}
	// A question waiting for the person on finished work is said
	// beside its standing, in the account and in the one piece.
	seq := y.ask(t, done, choicesAsk("ada"))
	waits := fmt.Sprintf("finished; question %d still waits for you", seq)
	res, err = s.WhatIsHappening(y.ctx, done, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "It is "+waits) || fmt.Sprint(res.Structured["waiting_questions"]) != fmt.Sprintf("[%d]", seq) {
		t.Errorf("the finished piece hides its waiting question:\n%s\n%+v", res.Text, res.Structured)
	}
	res, err = s.WhatIsHappening(y.ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, lines := accountSection(res.Text, "Finished lately"); !slices.ContainsFunc(lines["In yardr"], func(line string) bool {
		return strings.HasPrefix(line, "Old report (finished ") && strings.HasSuffix(line, fmt.Sprintf("; question %d still waits for you)", seq))
	}) {
		t.Errorf("the account hides the question waiting on finished work:\n%s", res.Text)
	}
	// A piece closed early is over as well: its question waits still.
	seq = y.ask(t, banner, choicesAsk("ada"))
	res, err = s.WhatIsHappening(y.ctx, banner, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("It is closed early; question %d still waits for you (closed ", seq); !strings.Contains(res.Text, want) ||
		fmt.Sprint(res.Structured["waiting_questions"]) != fmt.Sprintf("[%d]", seq) {
		t.Errorf("the piece closed early hides its waiting question:\n%s\n%+v", res.Text, res.Structured)
	}
	res, err = s.WhatIsHappening(y.ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, lines := accountSection(res.Text, "Closed before they were finished"); !slices.ContainsFunc(lines["In mill"], func(line string) bool {
		return strings.HasPrefix(line, "Order the stall banner (closed ") && strings.HasSuffix(line, fmt.Sprintf("; question %d still waits for you)", seq))
	}) {
		t.Errorf("the account hides the question waiting on a piece closed early:\n%s", res.Text)
	}
	// A window that excludes the finished work drops it, and the work closed
	// early with it.
	res, err = s.WhatIsHappening(y.ctx, "", time.Now().Add(time.Hour).UTC().Format(time.RFC3339), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Old report", "Print the leaflets", "Order the stall banner", "Book the stall", "Hold the sale", "Print the posters"} {
		if strings.Contains(res.Text, title) {
			t.Errorf("work closed outside the window is shown (%s):\n%s", title, res.Text)
		}
	}

	// With nothing open and nothing finished the account says so. Work
	// that has not started is open work, so it is not that account.
	quiet := newYard(t)
	quiet.depot(t, "shop")
	res, err = svc(quiet, "").WhatIsHappening(quiet.ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	// Its structured part has the same shape, so a client reads the counts
	// the same way: the words, and no state.
	empty, ok := res.Structured["work_list"].([]map[string]any)
	summary, _ = res.Structured["summary"].(map[string]any)
	noStates, _ := summary["states"].([]map[string]any)
	if !strings.HasPrefix(res.Text, "Nothing of yours is open, and nothing has finished since ") || !ok || empty == nil || len(empty) != 0 ||
		summary["text"] != res.Text || noStates == nil || len(noStates) != 0 {
		t.Errorf("an empty account is\n%s\n%+v", res.Text, res.Structured)
	}
	quiet.bead(t, store.NewBead{Title: "Plan the stall", Depot: "shop", Stage: "backlog", For: "ada"})
	res, err = svc(quiet, "").WhatIsHappening(quiet.ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, lines := accountSection(res.Text, "Not started"); strings.Contains(res.Text, "Nothing of yours") || len(lines["In shop"]) != 1 ||
		!strings.HasPrefix(lines["In shop"][0], "Plan the stall (last touched ") {
		t.Errorf("an account of work that has not started is\n%s", res.Text)
	}

	settingsErr := errors.New("settings unavailable")
	s.Yard = readErrorYard{Yard: y.st, settingsErr: settingsErr}
	if _, err := s.WhatIsHappening(y.ctx, "", "", false); !errors.Is(err, settingsErr) {
		t.Fatalf("a failed owner lookup = %v, want its settings error", err)
	}
	blockersErr := errors.New("blockers unavailable")
	s.Yard = readErrorYard{Yard: y.st, blockersErr: blockersErr}
	if _, err := s.WhatIsHappening(y.ctx, "", "", false); !errors.Is(err, blockersErr) {
		t.Fatalf("a failed blocker lookup = %v, want its error", err)
	}
	if _, err := s.WhatIsHappening(y.ctx, mine, "", false); !errors.Is(err, blockersErr) {
		t.Fatalf("a failed one-piece blocker lookup = %v, want its error", err)
	}
	sessionsErr := errors.New("sessions unavailable")
	s.Yard = readErrorYard{Yard: y.st, sessionsErr: sessionsErr}
	if _, err := s.WhatIsHappening(y.ctx, "", "", false); !errors.Is(err, sessionsErr) {
		t.Fatalf("a failed session lookup = %v, want its error", err)
	}
	// A flow that cannot be read tells nothing of where a closed piece
	// stopped, so the account still answers and tells each as finished, as it
	// told every closed piece before the stage was read.
	s.Yard = readErrorYard{Yard: y.st, flowErr: errors.New("flows unavailable")}
	res, err = s.WhatIsHappening(y.ctx, "", "", false)
	if err != nil {
		t.Fatalf("a flow that cannot be read fails the account: %v", err)
	}
	if _, lines := accountSection(res.Text, "Finished lately"); !slices.ContainsFunc(lines["In mill"], func(line string) bool {
		return strings.HasPrefix(line, "Order the stall banner (finished ")
	}) || strings.Contains(res.Text, "Closed before they were finished") || strings.Contains(res.Text, "closed early") {
		t.Errorf("a piece whose flow cannot be read is not told finished:\n%s", res.Text)
	}
	if res, err = s.WhatIsHappening(y.ctx, banner, "", false); err != nil || res.Structured["state"] != "finished" {
		t.Errorf("the one piece whose flow cannot be read = %+v, %v; want it finished", res, err)
	}
	checkWhatIsHappeningBuildingNow(t)
	checkWhatIsHappeningFiledByMe(t)
}

// A piece is building now while a session of the yard is starting or
// running on it, and only then: a manual group's claim, which a person
// holds, a session that ended and a piece nothing works on are not. No other
// test starts a session through the account, so the claims are made here.
func checkWhatIsHappeningBuildingNow(t *testing.T) {
	t.Helper()
	y := newYard(t)
	y.depot(t, "yardr")
	for _, g := range []store.Group{{Name: "builders", Runner: "herdr", Limit: 5}, {Name: "desk", Runner: "manual", Limit: 5}} {
		if err := y.st.PutGroup(y.ctx, g, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(title, group string) (bead string, sess *store.Session) {
		t.Helper()
		bead = y.bead(t, store.NewBead{Title: title, Depot: "yardr", Stage: "new", For: "ada"})
		sess, err := y.st.Claim(y.ctx, bead, group, "new", "yard")
		if err != nil {
			t.Fatal(err)
		}
		return bead, sess
	}
	idle := y.bead(t, store.NewBead{Title: "Nobody on it", Depot: "yardr", Stage: "new", For: "ada"})
	starting, _ := claim("Just claimed", "builders")
	running, sess := claim("Being worked", "builders")
	if err := y.st.MarkRunning(y.ctx, sess.ID, map[string]any{"agent": "worker"}); err != nil {
		t.Fatal(err)
	}
	held, _ := claim("A person has it", "desk")
	ended, sess := claim("Its session died", "builders")
	if err := y.st.EndSession(y.ctx, sess.ID, "died", "the pane closed"); err != nil {
		t.Fatal(err)
	}

	res, err := svc(y, "").WhatIsHappening(y.ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	building := map[string]bool{starting: true, running: true}
	titles := map[string]string{idle: "Nobody on it", starting: "Just claimed", running: "Being worked", held: "A person has it", ended: "Its session died"}
	items := map[string]map[string]any{}
	for _, item := range res.Structured["work_list"].([]map[string]any) {
		items[item["work"].(string)] = item
	}
	// The mark is in the item and in its lines, in its state's section and
	// in the changed one; the item carries it only while it holds.
	_, under := accountSection(res.Text, "Under way")
	_, changed := accountSection(res.Text, "Changed since "+whenWords.String())
	for work, title := range titles {
		item := items[work]
		if item == nil {
			t.Errorf("the account lacks %q:\n%s", title, res.Text)
			continue
		}
		line := func(lines []string) string {
			for _, l := range lines {
				if strings.HasPrefix(l, title+" (") {
					return l
				}
			}
			return ""
		}
		inState, inChanged := line(under["In yardr"]), line(changed["In yardr"])
		if inState == "" || inChanged == "" {
			t.Errorf("%q is not in both sections:\n%s", title, res.Text)
		}
		if got := strings.Contains(inState, "building now"); got != building[work] {
			t.Errorf("%q: its line %q says building now = %v, want %v", title, inState, got, building[work])
		}
		if got := strings.HasSuffix(inChanged, ", building now)"); got != building[work] {
			t.Errorf("%q: its changed line %q says building now = %v, want %v", title, inChanged, got, building[work])
		}
		detail, _ := item["detail"].(string)
		if got := strings.HasSuffix(detail, "; building now"); got != building[work] {
			t.Errorf("%q: its detail %q says building now = %v, want %v", title, detail, got, building[work])
		}
		if flag, present := item["building"]; present != building[work] || present && flag != true {
			t.Errorf("%q: building is %v (present %v), want it true on the pieces being built alone", title, flag, present)
		}
	}
	if ended := items[ended]; ended["state"] != "under way" {
		t.Errorf("the piece whose session died is %v, want it under way again", ended["state"])
	}
}

// filed_by_me narrows the account to the pieces the person filed themselves.
// The account without it is all that is theirs, what the crew filed for them
// at their request among it; neither lists another person's work, not even a
// piece the person filed for someone else, since the flag only narrows. The
// words say which account it is. A piece the store holds no filer for is
// nobody's filing: none is the person's to list, and nothing fails on it.
func checkWhatIsHappeningFiledByMe(t *testing.T) {
	t.Helper()
	y := newYard(t)
	y.depot(t, "yardr")
	s := svc(y, "")
	bob := &mcp.Service{Yard: y.st, User: "bob", Now: time.Now}
	// ada filed two herself, one through the tool and one by hand. The crew
	// filed a third for her at her request: hers, but not her filing.
	y.filed(t, s, "Order the banner")
	y.own(t, store.NewBead{Title: "Print the leaflets", Depot: "yardr"})
	y.work(t, "Book the stall", "yardr", "ada")
	// The others': bob's own filing, the crew's for bob, and one ada filed for bob.
	y.filed(t, bob, "Bob's request")
	y.work(t, "Bob's thing", "yardr", "bob")
	if _, err := y.st.CreateBead(y.ctx, store.NewBead{Title: "Ada's note for Bob", Type: "task", Depot: "yardr", For: "bob"}, "ada"); err != nil {
		t.Fatal(err)
	}

	listed := func(s *mcp.Service, filedByMe bool) (*mcp.Result, []string) {
		t.Helper()
		res, err := s.WhatIsHappening(y.ctx, "", "", filedByMe)
		if err != nil {
			t.Fatal(err)
		}
		plain(t, res.Text)
		var titles []string
		for _, item := range res.Structured["work_list"].([]map[string]any) {
			titles = append(titles, item["title"].(string))
		}
		slices.Sort(titles)
		return res, titles
	}
	all, titles := listed(s, false)
	if want := []string{"Book the stall", "Order the banner", "Print the leaflets"}; !slices.Equal(titles, want) {
		t.Errorf("the account without the flag lists %v, want %v: all of hers and none of the others'", titles, want)
	}
	mine, titles := listed(s, true)
	if want := []string{"Order the banner", "Print the leaflets"}; !slices.Equal(titles, want) {
		t.Errorf("the account with the flag lists %v, want %v: what she filed herself", titles, want)
	}
	if strings.Contains(mine.Text, "Book the stall") {
		t.Errorf("the account with the flag lists what the crew filed for her:\n%s", mine.Text)
	}
	// The words say whose pieces they are, in the opening line and in the
	// summary a client reads without them; the account without the flag
	// opens as it always did.
	for _, c := range []struct {
		res   *mcp.Result
		opens string
	}{
		{all, "Your work: 3 under way (3 in yardr)."},
		{mine, "Work you filed yourself: 2 under way (2 in yardr)."},
	} {
		if first, _, _ := strings.Cut(c.res.Text, "\n"); first != c.opens {
			t.Errorf("the account opens with\n%s\nwant\n%s", first, c.opens)
		}
		if summary, _ := c.res.Structured["summary"].(map[string]any); summary["text"] != c.opens {
			t.Errorf("the summary says %v, want %q", summary["text"], c.opens)
		}
	}
	// With no filer on record, none is hers to list: the account says nothing
	// she filed is open, and not that nothing of hers is, which is false of
	// what the crew filed for her. Without the flag it lists them as before.
	unknown := &mcp.Service{Yard: noFilerYard{y.st}, User: "ada", Now: time.Now}
	none, titles := listed(unknown, true)
	if summary, _ := none.Structured["summary"].(map[string]any); len(titles) != 0 || summary["text"] != none.Text ||
		!strings.HasPrefix(none.Text, "Nothing you filed yourself is open, and nothing you filed has finished since ") {
		t.Errorf("the account with the flag of pieces with no filer on record lists %v and says\n%s", titles, none.Text)
	}
	if _, titles := listed(unknown, false); len(titles) != 3 {
		t.Errorf("the account without the flag of pieces with no filer on record lists %v, want all three of hers", titles)
	}

	// A question the yard will take the default of waits for no one: its piece
	// does not say a question waits, in the account or asked for alone, until the
	// setting is switched off, which drops the default, when it waits as any
	// other question does.
	if err := y.st.SetSetting(y.ctx, store.AskDefaultsSetting, "on", "ada"); err != nil {
		t.Fatal(err)
	}
	flag := y.work(t, "Rename the flag", "yardr", "ada")
	by := time.Now().Add(2 * time.Hour)
	named := choicesAsk("ada")
	named.AskDefault = store.AskDefault{Default: []int{2}, By: &by}
	seq := y.ask(t, flag, named)
	says := func() (alone, account map[string]any) {
		t.Helper()
		res, err := s.WhatIsHappening(y.ctx, flag, "", false)
		if err != nil {
			t.Fatal(err)
		}
		list, _ := s.WhatIsHappening(y.ctx, "", "", false)
		items, _ := list.Structured["work_list"].([]map[string]any)
		i := slices.IndexFunc(items, func(item map[string]any) bool { return item["work"] == flag })
		if i < 0 {
			t.Fatalf("the account lacks the piece: %+v", list.Structured)
		}
		return res.Structured, items[i]
	}
	alone, account := says()
	if alone["waiting_questions"] != nil || account["waiting_questions"] != nil || strings.Contains(alone["detail"].(string)+account["detail"].(string), "waits for you") {
		t.Errorf("a question the yard will take the default of waits for the person: %+v and %+v", alone, account)
	}
	if err := y.st.SetSetting(y.ctx, store.AskDefaultsSetting, "off", "ada"); err != nil {
		t.Fatal(err)
	}
	alone, account = says()
	want := fmt.Sprintf("[%d]", seq)
	if fmt.Sprint(alone["waiting_questions"]) != want || fmt.Sprint(account["waiting_questions"]) != want || !strings.Contains(account["detail"].(string), fmt.Sprintf("question %d waits for you", seq)) {
		t.Errorf("a question whose default was dropped does not wait as the others do: %+v and %+v", alone, account)
	}
}

func choicesAsk(to string) store.Ask {
	return store.Ask{
		Question: "Move the links now?",
		To:       to,
		Context:  []string{"The links still point at the old place."},
		Options: []store.AskOption{
			{Label: "Move them now", Consequence: "all links point at the new place tonight"},
			{Label: "After Friday", Consequence: "the old place stays until the release is out"},
		},
		Recommend: 1, Why: "the test passed",
	}
}

// choicesSeveral is a question that takes one or more of its three choices,
// the first and the third recommended.
func choicesSeveral(to string) store.Ask {
	return store.Ask{
		Question: "Which of the findings get fixed?",
		To:       to,
		Context:  []string{"The review found three."},
		Options: []store.AskOption{
			{Label: "The race", Consequence: "fixed here, with a test"},
			{Label: "The stale comment", Consequence: "left for its own change"},
			{Label: "The slow test", Consequence: "fixed here"},
		},
		Several: true, Recommended: []int{1, 3}, Why: "both sit in the changed code",
	}
}

// An answer that names no waiting question says so and lists the ones that
// wait (work, number, title), so the client's next call can name the right
// one; with none waiting it is the refusal alone.
func TestAnswerMissListsWhatWaits(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	s := svc(y, "")
	const miss = "that question is not among the ones waiting for you"
	if _, err := s.Answer(y.ctx, mcp.AnswerInput{Work: "yardr-none", Question: 1, Pick: 1}, false); err == nil ||
		!strings.Contains(err.Error(), miss) || strings.Contains(err.Error(), "These wait for you") {
		t.Fatalf("with nothing waiting: err = %v", err)
	}
	bead := y.work(t, "Move the links", "yardr", "ada")
	seq := y.ask(t, bead, choicesAsk("ada"))
	want := fmt.Sprintf("%s; it may be answered already, or not yours to answer. These wait for you:\n- work %s, question %d: Move the links", miss, bead, seq)
	for _, in := range []mcp.AnswerInput{
		{Work: bead, Question: seq + 7, Pick: 1},
		{Work: "Move the links", Question: seq, Pick: 1},
	} {
		if _, err := s.Answer(y.ctx, in, false); err == nil || err.Error() != want {
			t.Errorf("%+v: err = %v, want %q", in, err, want)
		}
	}
}

func TestAnswerForms(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	s := svc(y, "")

	// A pick, with words.
	bead := y.work(t, "Move the links", "yardr", "ada")
	seq := y.ask(t, bead, choicesAsk("ada"))
	res, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, Pick: 1, Words: "tonight"}, false)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if res.Structured["state"] != "answered" {
		t.Fatalf("the pick's structured state = %v, want answered", res.Structured["state"])
	}
	q, err := y.st.UserAsks(y.ctx, "ada", "ada")
	if err != nil || len(q.Open) != 0 || len(q.Decided) != 1 || q.Decided[0].Option != 1 {
		t.Fatalf("after the pick: %+v, %v", q, err)
	}

	// A question that takes several is answered with picks, and the answer
	// names every one; one number as picks is valid too; a list the question
	// does not take, a number outside its choices and both forms at once are
	// refused in plain words, and the question stays open.
	beadS := y.work(t, "Fix the findings", "yardr", "ada")
	seqS := y.ask(t, beadS, choicesSeveral("ada"))
	for _, bad := range []struct {
		in   mcp.AnswerInput
		want string
	}{
		{mcp.AnswerInput{Work: beadS, Question: seqS, Pick: 1, Picks: []int{1, 3}}, "in pick for one or in picks for several, not both"},
		{mcp.AnswerInput{Work: beadS, Question: seqS, Picks: []int{1, 9}}, "choice 9: question"},
		{mcp.AnswerInput{Work: beadS, Question: seqS, Picks: []int{1, 4}}, "leaves the question to its asker"},
		{mcp.AnswerInput{Work: bead, Question: seq, Picks: []int{1, 2}}, "was already dealt with"},
		{mcp.AnswerInput{Work: beadS, Question: seqS, PutAside: true, Picks: []int{1, 3}}, "nothing with it"},
	} {
		if _, err := s.Answer(y.ctx, bad.in, false); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%+v: err = %v, want %q", bad.in, err, bad.want)
		}
	}
	res, err = s.Answer(y.ctx, mcp.AnswerInput{Work: beadS, Question: seqS, Picks: []int{3, 1}, Words: "both"}, false)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if !strings.Contains(res.Text, `you picked "The race" and "The slow test" on question`) || res.Structured["state"] != "answered" {
		t.Fatalf("the list's answer = %q %v, want every pick named", res.Text, res.Structured)
	}
	q, err = y.st.UserAsks(y.ctx, "ada", "ada")
	if i := slices.IndexFunc(q.Decided, func(d store.DecidedAsk) bool { return d.Ask == seqS }); err != nil || i < 0 ||
		!slices.Equal(q.Decided[i].Picks, []int{1, 3}) || q.Decided[i].Option != 1 {
		t.Fatalf("after the list: %+v, %v", q, err)
	}
	beadS2 := y.work(t, "Fix one finding", "yardr", "ada")
	seqS2 := y.ask(t, beadS2, choicesSeveral("ada"))
	if res, err = s.Answer(y.ctx, mcp.AnswerInput{Work: beadS2, Question: seqS2, Picks: []int{2}}, false); err != nil ||
		!strings.Contains(res.Text, `you picked "The stale comment" on question`) {
		t.Fatalf("one number as picks = %v, %v", res, err)
	}

	// Words alone on a question with choices is refused, in plain words.
	bead2 := y.work(t, "Pick a colour", "yardr", "ada")
	seq2 := y.ask(t, bead2, choicesAsk("ada"))
	if _, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead2, Question: seq2, Words: "blue"}, false); err == nil {
		t.Fatal("words alone on a choices question was answered")
	}
	// Put aside, then decline after it comes back to the queue's words.
	aside, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead2, Question: seq2, PutAside: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if aside.Structured["state"] != "put aside" {
		t.Fatalf("the put-aside structured state = %v, want put aside", aside.Structured["state"])
	}
	declined, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead2, Question: seq2, Decline: true, Words: "not mine"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if declined.Structured["state"] != "declined" {
		t.Fatalf("the declined structured state = %v, want declined", declined.Structured["state"])
	}
	q, err = y.st.UserAsks(y.ctx, "ada", "ada")
	if err != nil || len(q.Open) != 0 {
		t.Fatalf("after aside and decline: %+v, %v", q, err)
	}

	// Words alone where the question wants words.
	bead3 := y.work(t, "Tone of the greeting", "yardr", "ada")
	seq3 := y.ask(t, bead3, store.Ask{Question: "What tone?", To: "ada", Context: []string{"the greeting."}})
	if _, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead3, Question: seq3, Words: "warm"}, false); err != nil {
		t.Fatal(err)
	}
	// Another person's question is not a member's to answer (an
	// operator may answer any, as in every window; that is the
	// store's rule, not this window's).
	bead4 := y.work(t, "Ada's question", "yardr", "ada")
	seq4 := y.ask(t, bead4, choicesAsk("ada"))
	bobSvc := &mcp.Service{Yard: y.st, User: "bob", Now: time.Now}
	if _, err := bobSvc.Answer(y.ctx, mcp.AnswerInput{Work: bead4, Question: seq4, Pick: 1}, false); err == nil {
		t.Fatal("another person's question was answered by a member")
	} else {
		plain(t, err.Error())
	}
}

const crmSource = `name: crm
base: https://crm.example.com/v1
credential: { env: CRM_TOKEN, header: "Authorization: Bearer {credential}" }
calls:
  ping: { kind: read, request: { method: GET, path: /me } }
`

// fakeGiveSecret is unreachable through the tools by construction: the
// Yard interface has no secret call. This test holds the observable
// half: the refusal, in its plain words, with the question left open.
func TestSecretAndPairingAnswersAreRefusedAndStaysOpen(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	if _, err := y.st.PutSource(y.ctx, "crm.yaml", crmSource, "ada"); err != nil {
		t.Fatal(err)
	}
	bead := y.work(t, "Wire the CRM", "yardr", "ada")
	seq := y.ask(t, bead, store.Ask{
		Question: "The API key for the CRM", To: "ada",
		Context: []string{"Create one at https://crm.example.com/account/api (read only)."},
		Secret:  &store.AskSecret{Source: "crm"},
	})
	s := svc(y, "")
	_, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, Pick: 1}, false)
	if err == nil {
		t.Fatal("a secret answer was taken through MCP")
	}
	for _, want := range []string{"secrets are never given here", "still open", "yardr bead answer " + bead, "--secret"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal lacks %q: %v", want, err)
		}
	}
	q, err := y.st.UserAsks(y.ctx, "ada", "ada")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != seq {
		t.Fatalf("the secret question after the refusal: %+v, %v", q, err)
	}
	// Putting it aside or declining it stays the person's to do here.
	if _, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, PutAside: true}, false); err != nil {
		t.Fatalf("putting a secret question aside: %v", err)
	}
	t.Run("pairing answer", pairingAnswerIsRefusedAndStaysOpen)
}

// A pairing approval is refused here without calling ApproveAsk: its
// answer would hold the code in a transcript. The ask stays open and
// no pairing is opened.
func pairingAnswerIsRefusedAndStaysOpen(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	bead := y.work(t, "Pair the tablet", "yardr", "ada")
	seq := y.ask(t, bead, store.Ask{
		Question: "Pair ada's tablet?", To: "ada",
		Context: []string{"The tablet arrived."},
		Run:     &store.AskRun{Argv: []string{"user", "device", "pair", "ada", "tablet", "--url", "https://mac.example.net"}},
	})
	s := svc(y, "")
	_, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, Approve: true}, true)
	if err == nil {
		t.Fatal("a pairing approval was taken through MCP")
	}
	for _, want := range []string{"never passes through here", "still open", "footplate", "yardr bead answer " + bead} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal lacks %q: %v", want, err)
		}
	}
	q, err := y.st.UserAsks(y.ctx, "ada", "ada")
	if err != nil || len(q.Open) != 1 || q.Open[0].Ask != seq {
		t.Fatalf("the pairing question after the refusal: %+v, %v", q, err)
	}
	if y.owned.DevicePairOpened(y.ctx) {
		t.Fatal("the refused approval opened a pairing")
	}
}

func TestRunApprovalAsOperator(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	bead := y.work(t, "Add a person", "yardr", "ada")
	seq := y.ask(t, bead, store.Ask{
		Question: "Add grace as a person of the yard?", To: "ada",
		Context: []string{"Grace will read her own inbox."},
		Run:     &store.AskRun{Argv: []string{"user", "add", "grace"}},
	})
	s := svc(y, "")
	res, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, Approve: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Weighed != nil {
		// Weighed, as a weighty card is: the typed-back number, then
		// the approval goes through with the word set.
		res, err = s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, Approve: true}, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	plain(t, res.Text)
	if !strings.Contains(res.Text, "The yard ran it: yardr user add grace") {
		t.Errorf("the approval does not say what ran:\n%s", res.Text)
	}
	if _, err := y.st.GetUser(y.ctx, "grace"); err != nil {
		t.Fatalf("the approved command did not run: %v", err)
	}

	// A card with follow-ons is one question: what waits shows its three
	// commands, each whole and numbered, and none of the follow-ons as a
	// question of its own; the approval runs the three in order.
	lead := y.ask(t, bead, store.Ask{Question: "Add hal?", To: "ada", Context: []string{"Hal joins."},
		Run: &store.AskRun{Argv: []string{"user", "add", "hal"}}})
	var follows []uint64
	for _, name := range []string{"ivy", "jan"} {
		follows = append(follows, y.ask(t, bead, store.Ask{Question: "And " + name + "?", To: "ada", Context: []string{"They join too."},
			Run: &store.AskRun{Argv: []string{"user", "add", name}, Follows: &store.AskFollows{Lead: lead}}}))
	}
	waits, err := s.WhatWaitsForMe(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"This one asks you to approve a command: yardr user add hal\n", "Then, on approval:\n", "  1. yardr user add ivy\n", "  2. yardr user add jan\n"} {
		if !strings.Contains(waits.Text, want) {
			t.Errorf("what waits lacks %q:\n%s", want, waits.Text)
		}
	}
	weightAt := strings.Index(waits.Text, "It carries weight: trust:")
	leadAt := strings.Index(waits.Text, "This one asks you to approve a command:")
	followsAt := strings.Index(waits.Text, "Then, on approval:")
	if weightAt < 0 || leadAt < 0 || followsAt < 0 || weightAt > leadAt || leadAt > followsAt {
		t.Fatalf("what waits did not put its strongest weight before its commands:\n%s", waits.Text)
	}
	for _, f := range follows {
		if strings.Contains(waits.Text, fmt.Sprintf("Question %d,", f)) {
			t.Errorf("follow-on %d waits as a question of its own:\n%s", f, waits.Text)
		}
	}
	if !strings.Contains(waits.Text, "An answer to it gives shown 2") {
		t.Errorf("what waits does not tell the count the answer gives:\n%s", waits.Text)
	}
	// The count is the one the person was shown, from the client, not the
	// one the yard reads when the answer comes: a follow-on filed after the
	// card was shown makes the shown count short, and nothing runs.
	if _, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: lead, Approve: true}, true); err == nil ||
		!strings.Contains(err.Error(), "this card carries 2 more commands that were not shown here") {
		t.Fatalf("an approval that showed none of the follow-ons = %v", err)
	}
	if _, err := y.st.GetUser(y.ctx, "hal"); err == nil {
		t.Fatal("a refused approval ran the lead")
	}
	shown := -1
	for _, q := range waits.Structured["questions"].([]map[string]any) {
		if q["question"] == lead {
			shown, _ = q["shown"].(int)
		}
	}
	if _, err := s.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: lead, Approve: true, Shown: shown}, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hal", "ivy", "jan"} {
		if _, err := y.st.GetUser(y.ctx, name); err != nil {
			t.Fatalf("the approval did not add %s: %v", name, err)
		}
	}
}

// An own-subscription run ask is its person's to approve on this
// path, as it is on the socket (design yardr-ts4d 3.3): a member
// approves the one that spends their own, and nobody else's.
func TestOwnSubscriptionApprovalAsItsPerson(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	bead := y.work(t, "How bob is told", "yardr", "bob")
	seq := y.ask(t, bead, store.Ask{
		Question: "Tell bob of mail only?", To: "bob",
		Context: []string{"Bob asked to hear of mail, and nothing else."},
		Run:     &store.AskRun{Argv: []string{"user", "set", "bob", "tell=mail"}},
	})
	bobSvc := &mcp.Service{Yard: y.st, User: "bob", Now: time.Now}
	res, err := bobSvc.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, Approve: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Weighed != nil {
		res, err = bobSvc.Answer(y.ctx, mcp.AnswerInput{Work: bead, Question: seq, Approve: true}, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	plain(t, res.Text)
	u, err := y.st.GetUser(y.ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Tell) != 1 || u.Tell[0] != "mail" {
		t.Fatalf("bob's tell after his own approval = %v", u.Tell)
	}
}

func TestWhatWaitsForMe(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")
	bead := y.work(t, "Move the links", "yardr", "ada")
	seq := y.ask(t, bead, choicesAsk("ada"))
	res, err := svc(y, "").WhatWaitsForMe(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	for _, want := range []string{"Move the links now?", "Move them now", "Recommended: 1"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the waiting list lacks %q:\n%s", want, res.Text)
		}
	}
	qs, _ := res.Structured["questions"].([]map[string]any)
	if len(qs) != 1 || qs[0]["work"] != bead || qs[0]["question"] != seq {
		t.Fatalf("the structured questions = %+v", res.Structured)
	}
	// The question's object is the card a person reads: its words,
	// its numbered choices, who asked and when.
	q := qs[0]
	if text, _ := q["text"].(string); !strings.Contains(text, "Move the links now?") || !strings.Contains(text, "Move them now") {
		t.Errorf("the structured question's words = %q", q["text"])
	}
	choices, _ := q["choices"].([]map[string]any)
	// The store adds its own last choice (leave it to the asker).
	if len(choices) != 3 || choices[0]["number"] != 1 || choices[0]["label"] != "Move them now" || choices[1]["label"] != "After Friday" || choices[2]["number"] != 3 {
		t.Errorf("the structured choices = %+v", q["choices"])
	}
	// The time is the store's clock, so there is no value to compare it with. A key
	// left out reads as nil, which is not "", so it is read as a string first.
	askedAt, _ := q["asked_at"].(string)
	if q["asked_by"] != "yardmaster" || askedAt == "" || q["recommended"] != 1 || q["title"] != "Move the links" {
		t.Errorf("the structured question = %+v", q)
	}
	if _, ok := qs[0]["question_text"]; ok {
		t.Fatalf("the structured result duplicates question text without its outside mark: %+v", qs[0])
	}
	if _, ok := qs[0]["several"]; ok {
		t.Errorf("a question that takes one choice says it takes several: %+v", qs[0])
	}
	// An ask without files reads exactly as it did before an ask could carry
	// any: nothing in its words says "with", and the structured part has no
	// files on the question and no file on a choice.
	wantWords := fmt.Sprintf("Question %d, on \"Move the links\" (asked by yardmaster, <when>)\n"+
		"Move the links now?\n"+
		"The links still point at the old place.\n"+
		"Choices:\n"+
		"  1. Move them now: all links point at the new place tonight\n"+
		"  2. After Friday: the old place stays until the release is out\n"+
		"  3. You decide: leave it to yardmaster\n"+
		"Recommended: 1, the test passed.", seq)
	if got := whenWords.ReplaceAllString(q["text"].(string), "<when>"); got != wantWords {
		t.Errorf("the ask without files reads\n%s\nwant\n%s", got, wantWords)
	}
	if _, ok := q["files"]; ok {
		t.Errorf("an ask without files serves files: %+v", q)
	}
	for _, c := range choices {
		if _, ok := c["file"]; ok {
			t.Errorf("a choice of an ask without files serves a file: %+v", c)
		}
	}

	// A question that takes several says so, in its words and as data, with
	// every recommended choice, so a client answers it with picks.
	beadS := y.work(t, "Fix the findings", "yardr", "ada")
	seqS := y.ask(t, beadS, choicesSeveral("ada"))
	res, err = svc(y, "").WhatWaitsForMe(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	for _, want := range []string{"takes one or more choices: answer with their numbers as picks", "Recommended: 1 and 3, both sit in the changed code."} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the waiting list lacks %q:\n%s", want, res.Text)
		}
	}
	qs, _ = res.Structured["questions"].([]map[string]any)
	i := slices.IndexFunc(qs, func(q map[string]any) bool { return q["question"] == seqS && q["work"] == beadS })
	if i < 0 || qs[i]["several"] != true || !slices.Equal(qs[i]["recommended_choices"].([]int), []int{1, 3}) || qs[i]["recommended"] != 1 {
		t.Errorf("the structured several question = %+v", qs)
	}

	// A question that takes several and recommends nothing serves an empty
	// list. The output schema says recommended_choices is an array, so a null
	// there is refused by a client that checks the result against it, and
	// every other question waiting in the same call goes with it. The result
	// is marshalled, since a nil slice only becomes null on the wire.
	beadN := y.work(t, "Fix what is left", "yardr", "ada")
	noRec := choicesSeveral("ada")
	noRec.Recommended, noRec.Recommend, noRec.Why = nil, 0, ""
	seqN := y.ask(t, beadN, noRec)
	res, err = svc(y, "").WhatWaitsForMe(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	qs, _ = res.Structured["questions"].([]map[string]any)
	i = slices.IndexFunc(qs, func(q map[string]any) bool { return q["question"] == seqN && q["work"] == beadN })
	if i < 0 {
		t.Fatalf("the structured questions lack the several question that recommends nothing: %+v", qs)
	}
	raw, err := json.Marshal(qs[i])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"recommended_choices":[]`) {
		t.Errorf("the several question that recommends nothing, marshalled = %s, want recommended_choices as an empty list", raw)
	}

	// A question that names a default waits for no one while the yard will take
	// it: it is no part of the count of what waits, and stands under it with what
	// the yard takes and when, its object in the structured part carrying both
	// beside the others'. The operator switching the setting off before its time
	// leaves it a question like the rest, once the pass has dropped the default.
	if err := y.st.SetSetting(y.ctx, store.AskDefaultsSetting, "on", "ada"); err != nil {
		t.Fatal(err)
	}
	beadD := y.work(t, "Rename the flag", "yardr", "ada")
	by := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	named := choicesAsk("ada")
	named.AskDefault = store.AskDefault{Default: []int{2}, By: &by}
	seqD := y.ask(t, beadD, named)
	read := func() (text string, qs []map[string]any, q map[string]any) {
		t.Helper()
		res, err := svc(y, "").WhatWaitsForMe(y.ctx)
		if err != nil {
			t.Fatal(err)
		}
		plain(t, res.Text)
		qs, _ = res.Structured["questions"].([]map[string]any)
		if i := slices.IndexFunc(qs, func(q map[string]any) bool { return q["question"] == seqD && q["work"] == beadD }); i >= 0 {
			q = qs[i]
		}
		return res.Text, qs, q
	}
	text, qs, q := read()
	waits, takes, _ := strings.Cut(text, "\n\n1 will take their default:")
	line := fmt.Sprintf("\n- Question %d, on %q: takes 2 · After Friday, if nobody answers by ", seqD, "Rename the flag")
	if !strings.HasPrefix(waits, "3 questions waiting for you:") || strings.Contains(waits, "Rename the flag") || !strings.HasPrefix(takes, line) {
		t.Errorf("the question the yard will take is counted among those that wait, or has no line of its own:\n%s", text)
	}
	if q == nil || !slices.Equal(q["default"].([]int), []int{2}) || q["default_at"] != by.Format(time.RFC3339) || q["asked_by"] != "yardmaster" {
		t.Errorf("the structured question the yard will take = %+v", q)
	}
	for _, other := range qs {
		if _, ok := other["default"]; ok != (other["question"] == seqD) {
			t.Errorf("a question carries a default, or lacks the one it names: %+v", other)
		}
	}
	if err := y.st.SetSetting(y.ctx, store.AskDefaultsSetting, "off", "ada"); err != nil {
		t.Fatal(err)
	}
	text, _, q = read()
	if !strings.HasPrefix(text, "4 questions waiting for you:") || !strings.Contains(text, "Rename the flag") || strings.Contains(text, "will take their default") {
		t.Errorf("a question whose default was dropped does not wait as the others do:\n%s", text)
	}
	if _, ok := q["default"]; q == nil || ok || q["default_at"] != nil {
		t.Errorf("the structured question whose default was dropped = %+v", q)
	}

	// An ask that carries files names them in its words and its structured part:
	// the question's own under its context, each option's at the end of its line,
	// every one by its name or, where it has none (a paste), by its kind, and an
	// option with no file with nothing. The hash stands nowhere: the tools do not
	// serve the bytes.
	beadF := y.work(t, "Paint the shed", "yardr", "ada")
	before, draft := y.blob(t, pngHead+"the shed before"), y.blob(t, "the plan, in words")
	green, grey, quote := y.blob(t, pngHead+"green"), y.blob(t, jpegHead+"grey"), y.blob(t, pdfHead+"the quote")
	seqF := y.ask(t, beadF, store.Ask{
		Question: "Which colour for the shed?",
		To:       "ada",
		Context:  []string{"The shed needs a coat."},
		Files:    []store.BlobRef{{Hash: before.Hash, Name: "before.png"}, {Hash: draft.Hash}},
		Options: []store.AskOption{
			{Label: "Green", Consequence: "it matches the gate", File: &store.BlobRef{Hash: green.Hash, Name: "green.png"}},
			{Label: "Grey", Consequence: "it matches the roof", File: &store.BlobRef{Hash: grey.Hash}},
			{Label: "Blue", Consequence: "it matches the sky", File: &store.BlobRef{Hash: quote.Hash}},
			{Label: "White", Consequence: "it needs no choosing"},
		},
	})
	res, err = svc(y, "").WhatWaitsForMe(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	qs, _ = res.Structured["questions"].([]map[string]any)
	i = slices.IndexFunc(qs, func(q map[string]any) bool { return q["question"] == seqF && q["work"] == beadF })
	if i < 0 {
		t.Fatalf("the structured questions lack the ask with files: %+v", qs)
	}
	wantWords = fmt.Sprintf("Question %d, on \"Paint the shed\" (asked by yardmaster, <when>)\n"+
		"Which colour for the shed?\n"+
		"The shed needs a coat.\n"+
		"(with: before.png, a text)\n"+
		"Choices:\n"+
		"  1. Green: it matches the gate (with: green.png)\n"+
		"  2. Grey: it matches the roof (with: a picture)\n"+
		"  3. Blue: it matches the sky (with: a file)\n"+
		"  4. White: it needs no choosing\n"+
		"  5. You decide: leave it to yardmaster", seqF)
	if got := whenWords.ReplaceAllString(qs[i]["text"].(string), "<when>"); got != wantWords {
		t.Errorf("the ask with files reads\n%s\nwant\n%s", got, wantWords)
	}
	if !strings.Contains(res.Text, qs[i]["text"].(string)) {
		t.Errorf("the waiting list does not tell the ask with files as its structured part does:\n%s", res.Text)
	}
	asJSON := func(v any) string {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// A file is its name where it has one, its type and its size; keys sort in
	// what a marshalled map says.
	file := func(ref store.BlobRef, name string) string {
		if name == "" {
			return fmt.Sprintf(`{"bytes":%d,"type":%q}`, ref.Bytes, ref.Type)
		}
		return fmt.Sprintf(`{"bytes":%d,"name":%q,"type":%q}`, ref.Bytes, name, ref.Type)
	}
	if got, want := asJSON(qs[i]["files"]), "["+file(before, "before.png")+","+file(draft, "")+"]"; got != want {
		t.Errorf("the question's files are %s, want %s", got, want)
	}
	choices, _ = qs[i]["choices"].([]map[string]any)
	wantFiles := []string{file(green, "green.png"), file(grey, ""), file(quote, ""), "", ""}
	if len(choices) != len(wantFiles) {
		t.Fatalf("the structured choices = %+v, want %d", choices, len(wantFiles))
	}
	for n, want := range wantFiles {
		got, has := choices[n]["file"]
		if has != (want != "") || (has && asJSON(got) != want) {
			t.Errorf("choice %d's file is %v (%v), want %q", n+1, asJSON(got), has, want)
		}
	}
	if raw := asJSON(qs[i]); strings.Contains(raw, "hash") || strings.Contains(raw, before.Hash) || strings.Contains(raw, grey.Hash) {
		t.Errorf("the structured question serves a hash: %s", raw)
	}
}

func TestReadMyMailAcksThroughWhatItShowed(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	if err := y.st.Mail(y.ctx, "ada", "first note", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	// The second says what its sender's window showed (the mark is the
	// owning process's to set), and is read with it behind the sender.
	const onLine = "Line · footplate · default · review"
	if err := y.owned.Mail(store.WithOn(y.ctx, onLine), "ada", "second note", "bob"); err != nil {
		t.Fatal(err)
	}
	box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil || len(box.Mail) != 2 {
		t.Fatalf("ada's inbox = %+v, %v", box, err)
	}
	first, second := box.Mail[0].Seq, box.Mail[1].Seq
	res, err := s.ReadMyMail(y.ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if !strings.Contains(res.Text, "first note") || !strings.Contains(res.Text, "second note") {
		t.Fatalf("the unread mail:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "(with:") {
		t.Errorf("mail without files says something of them:\n%s", res.Text)
	}
	// Each message carries its number both ways: "Mail <seq>" on the
	// From line and seq in the structured message.
	for _, want := range []string{
		fmt.Sprintf("Mail %d from yardmaster", first),
		fmt.Sprintf("Mail %d from bob (on %s)", second, onLine),
	} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the unread mail lacks %q:\n%s", want, res.Text)
		}
	}
	messages, _ := res.Structured["messages"].([]map[string]any)
	if len(messages) != 2 || messages[0]["seq"] != first || messages[1]["seq"] != second {
		t.Fatalf("the structured numbers = %+v, want %d and %d", res.Structured, first, second)
	}
	if messages[1]["from"] != "bob (on "+onLine+")" {
		t.Errorf("the structured sender is %q, want the mark behind it as the words have it", messages[1]["from"])
	}
	// Both senders read, and marked read: nothing waits now.
	if n, err := s.UnreadCount(y.ctx); err != nil || n != 0 {
		t.Fatalf("unread after reading = %d, %v", n, err)
	}
	res, err = s.ReadMyMail(y.ctx, 0, 0)
	if err != nil || !strings.Contains(res.Text, "no unread mail") {
		t.Fatalf("the second read: %v\n%s", err, res.Text)
	}
	// What arrives after is the next call's, unacknowledged until then. Its files
	// are told under its words as a note's are, each by its name or, where it has
	// none, by its kind.
	notes, shed := y.blob(t, "the notes, in words"), y.blob(t, jpegHead+"the shed")
	if err := y.st.Mail(y.ctx, "ada", "third note", "yardmaster",
		store.BlobFile{Hash: notes.Hash, Name: "notes.txt"}, store.BlobFile{Hash: shed.Hash}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.UnreadCount(y.ctx); n != 1 {
		t.Fatalf("unread = %d, want the new one", n)
	}
	res, err = s.ReadMyMail(y.ctx, 0, 0)
	if err != nil || !strings.Contains(res.Text, "third note\n(with: notes.txt, a picture)") || strings.Contains(res.Text, "first note") {
		t.Fatalf("the third read: %v\n%s", err, res.Text)
	}
}

func TestReadMyMailRecentLooksBackWithoutAcking(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	if err := y.st.Mail(y.ctx, "ada", "first note", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.Mail(y.ctx, "ada", "second note", "bob"); err != nil {
		t.Fatal(err)
	}
	// A plain call reads the first two, so the look-back spans both states.
	if _, err := s.ReadMyMail(y.ctx, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := y.st.Mail(y.ctx, "ada", "third note", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil {
		t.Fatal(err)
	}
	var thirdSeq, secondSeq uint64
	for _, l := range box.Mail {
		switch l.Text {
		case "third note":
			thirdSeq = l.Seq
		case "second note":
			secondSeq = l.Seq
		}
	}
	res, err := s.ReadMyMail(y.ctx, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	// Bounded to two, unread first: the new note, then the latest read.
	if !strings.Contains(res.Text, "Your 2 recent messages:") {
		t.Fatalf("the look-back header:\n%s", res.Text)
	}
	third := strings.Index(res.Text, "third note")
	second := strings.Index(res.Text, "second note")
	if third < 0 || second < 0 || third > second || strings.Contains(res.Text, "first note") {
		t.Fatalf("the looked-back mail:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, "(unread)") || !strings.Contains(res.Text, "(read)") {
		t.Fatalf("the look-back marks nothing read or unread:\n%s", res.Text)
	}
	messages, _ := res.Structured["messages"].([]map[string]any)
	if len(messages) != 2 {
		t.Fatalf("the structured look-back = %+v", res.Structured)
	}
	if messages[0]["text"] != "third note" || messages[0]["read"] != false || messages[0]["from"] != "yardmaster" {
		t.Fatalf("the structured unread = %+v", messages[0])
	}
	if messages[1]["text"] != "second note" || messages[1]["read"] != true || messages[1]["from"] != "bob" {
		t.Fatalf("the structured read = %+v", messages[1])
	}
	// The sender and the words are compared with what was sent. The time is the
	// store's clock, so there is no value to compare it with: a key left out reads
	// as nil, which is not "", so it is read as a string first.
	for _, m := range messages {
		if at, _ := m["at"].(string); at == "" {
			t.Fatalf("a structured message lacks its time: %+v", m)
		}
	}
	if messages[0]["seq"] != thirdSeq || messages[1]["seq"] != secondSeq {
		t.Fatalf("the structured numbers = %+v, want %d and %d", res.Structured, thirdSeq, secondSeq)
	}
	for _, want := range []string{fmt.Sprintf("Mail %d from", thirdSeq), fmt.Sprintf("Mail %d from", secondSeq)} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the look-back lacks %q:\n%s", want, res.Text)
		}
	}
	// The look-back moved no cursor: the plain call still shows the unread.
	if n, err := s.UnreadCount(y.ctx); err != nil || n != 1 {
		t.Fatalf("unread after the look-back = %d, %v", n, err)
	}
	res, err = s.ReadMyMail(y.ctx, 0, 0)
	if err != nil || !strings.Contains(res.Text, "third note") || strings.Contains(res.Text, "second note") {
		t.Fatalf("the plain call after the look-back: %v\n%s", err, res.Text)
	}
	// A non-positive count is refused in plain words.
	if _, err := s.ReadMyMail(y.ctx, 0, -1); err == nil {
		t.Fatal("a negative recent was served")
	} else {
		plain(t, err.Error())
	}
}

// Reading one letter by its number answers it with its exchange, oldest
// first: ancestors, own sent replies and replies, each with its text and
// the number it answered. The named letter alone is marked read; what is
// no mail of theirs is refused in the blind sentence and marks nothing,
// and mail with recent together is refused.
func TestReadMyMailWithMailReadsTheExchange(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	if err := y.st.Mail(y.ctx, "ada", "when is the freeze over?", "bob"); err != nil {
		t.Fatal(err)
	}
	box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil || len(box.Mail) != 1 {
		t.Fatalf("ada's inbox = %+v, %v", box, err)
	}
	first := box.Mail[0].Seq
	if _, err := y.st.ReplyMail(y.ctx, first, "Friday.", "ada"); err != nil {
		t.Fatal(err)
	}
	box, err = y.st.UserInbox(y.ctx, "bob", 0, "bob")
	if err != nil || len(box.Mail) != 1 {
		t.Fatalf("bob's inbox = %+v, %v", box, err)
	}
	second := box.Mail[0].Seq
	if _, err := y.st.ReplyMail(y.ctx, second, "land it, then.", "bob"); err != nil {
		t.Fatal(err)
	}
	box, err = y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil || len(box.Mail) != 2 {
		t.Fatalf("ada's inbox = %+v, %v", box, err)
	}
	third := box.Mail[1].Seq
	res, err := s.ReadMyMail(y.ctx, first, 0)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if !strings.Contains(res.Text, fmt.Sprintf("Mail %d with its exchange:", first)) {
		t.Fatalf("the one-letter header:\n%s", res.Text)
	}
	asked := strings.Index(res.Text, "when is the freeze over?")
	answered := strings.Index(res.Text, "Friday.")
	landed := strings.Index(res.Text, "land it, then.")
	if asked < 0 || answered < 0 || landed < 0 || !(asked < answered && answered < landed) {
		t.Fatalf("the exchange is not oldest first:\n%s", res.Text)
	}
	for _, want := range []string{
		fmt.Sprintf("Mail %d from bob", first),
		fmt.Sprintf("Mail %d from ada re %d", second, first),
		fmt.Sprintf("Mail %d from bob re %d", third, second),
	} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the exchange lacks %q:\n%s", want, res.Text)
		}
	}
	messages, _ := res.Structured["messages"].([]map[string]any)
	if len(messages) != 3 || messages[0]["seq"] != first ||
		messages[1]["seq"] != second || messages[2]["seq"] != third {
		t.Fatalf("the structured exchange = %+v", res.Structured)
	}
	if _, has := messages[0]["answered"]; has {
		t.Fatalf("the first letter carries a link: %+v", messages[0])
	}
	if messages[1]["answered"] != first || messages[2]["answered"] != second {
		t.Fatalf("the structured links = %+v", res.Structured)
	}
	if messages[1]["answered_preview"] != "when is the freeze over?" ||
		messages[2]["answered_preview"] != "Friday." {
		t.Fatalf("the structured answered previews = %+v", res.Structured)
	}
	// The named letter alone is marked: the older unread stays unread.
	if n, err := s.UnreadCount(y.ctx); err != nil || n != 1 {
		t.Fatalf("unread after the one-letter read = %d, %v", n, err)
	}
	box, err = y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range box.Mail {
		if l.Read == (l.Seq != first) {
			t.Fatalf("the inbox after the one-letter read = %+v", box.Mail)
		}
	}
	// A sent anchor reads the same exchange.
	sent, err := s.ReadMyMail(y.ctx, second, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sent.Text, "when is the freeze over?") || !strings.Contains(sent.Text, "land it, then.") {
		t.Fatalf("the sent anchor's exchange:\n%s", sent.Text)
	}
	// What is no mail of theirs is refused blind and marks nothing.
	if _, err := s.ReadMyMail(y.ctx, 999999, 0); err == nil ||
		err.Error() != "I can't find message 999999 among your mail; read_my_mail lists the numbers" {
		t.Fatalf("an unknown number = %v", err)
	} else {
		plain(t, err.Error())
	}
	if n, _ := s.UnreadCount(y.ctx); n != 1 {
		t.Fatalf("unread after the refusal = %d, want the one left", n)
	}
	if _, err := s.ReadMyMail(y.ctx, first, 2); err == nil {
		t.Fatal("mail with recent together was served")
	} else {
		plain(t, err.Error())
	}
}

// truncatedYard serves one letter with a pruned exchange, which no store
// call here can make: pruning is the store's own tests'.
type truncatedYard struct {
	mcp.Yard
	letter store.Letter
	acked  uint64
}

func (y *truncatedYard) MailExchange(ctx context.Context, user string, seq uint64, actor string) (*store.Exchange, error) {
	return &store.Exchange{Letters: []store.Letter{y.letter}, Truncated: true}, nil
}

func (y *truncatedYard) AckUserMail(ctx context.Context, user string, seq uint64, actor string) error {
	y.acked = seq
	return nil
}

// A chain broken on a pruned letter says so before its oldest letter.
func TestReadMyMailWithMailSaysWhenPruned(t *testing.T) {
	y := newYard(t)
	fake := &truncatedYard{Yard: y.st, letter: store.Letter{
		Seq: 7, At: time.Now(), From: "bob", To: "ada", Text: "Friday.", Answered: 3,
	}}
	s := &mcp.Service{Yard: fake, User: "ada", Now: time.Now}
	res, err := s.ReadMyMail(y.ctx, 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	gap := strings.Index(res.Text, "(earlier mail in this thread is no longer in the yard)")
	friday := strings.Index(res.Text, "Friday.")
	if gap < 0 || friday < 0 || gap > friday {
		t.Fatalf("the pruned exchange:\n%s", res.Text)
	}
	if fake.acked != 7 {
		t.Fatalf("acked = %d, want the named letter", fake.acked)
	}
}

// Answering a mail by its number sends mail to its sender, carrying the
// answered number: the sender reads it back as the reply's link. What is
// no message of the inbox, and nothing to say, is refused in plain words,
// and nothing is sent.
func TestReplyToMailAnswersByNumber(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	if err := y.st.Mail(y.ctx, "ada", "when is the freeze over?", "bob"); err != nil {
		t.Fatal(err)
	}
	box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil || len(box.Mail) != 1 {
		t.Fatalf("ada's inbox = %+v, %v", box, err)
	}
	seq := box.Mail[0].Seq
	res, err := s.ReplyToMail(y.ctx, seq, "Friday.")
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if want := fmt.Sprintf("Sent to bob as a reply to message %d.", seq); res.Text != want {
		t.Fatalf("the answer = %q, want %q", res.Text, want)
	}
	if res.Structured["to"] != "bob" || res.Structured["reply_to"] != seq {
		t.Fatalf("the structured answer = %+v, want to bob replying to %d", res.Structured, seq)
	}
	bob, err := y.st.UserInbox(y.ctx, "bob", 0, "bob")
	if err != nil || len(bob.Mail) != 1 || bob.Mail[0].From != "ada" ||
		bob.Mail[0].Text != "Friday." || bob.Mail[0].Answered != seq {
		t.Fatalf("bob's inbox = %+v, %v", bob, err)
	}
	bobService := &mcp.Service{Yard: y.st, User: "bob", Now: time.Now}
	read, err := bobService.ReadMyMail(y.ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("Mail %d from ada re %d", bob.Mail[0].Seq, seq); !strings.Contains(read.Text, want) {
		t.Errorf("read_my_mail does not show the reply's thread link %q:\n%s", want, read.Text)
	}
	messages, _ := read.Structured["messages"].([]map[string]any)
	if len(messages) != 1 || messages[0]["seq"] != bob.Mail[0].Seq || messages[0]["answered"] != seq {
		t.Errorf("read_my_mail does not carry the reply's thread link: %+v", read.Structured)
	}
	for _, tc := range []struct {
		name    string
		mail    uint64
		message string
		want    string
	}{
		{"no message of that number", 999999, "Friday.", "can't find message 999999"},
		{"no number", 0, "Friday.", "say which message"},
		{"nothing to say", seq, "  ", "say what you would like to answer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.ReplyToMail(y.ctx, tc.mail, tc.message)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ReplyToMail = %v, want %q", err, tc.want)
			}
			plain(t, err.Error())
		})
	}
	bob, _ = y.st.UserInbox(y.ctx, "bob", 0, "bob")
	if len(bob.Mail) != 1 {
		t.Fatalf("bob's inbox after the refusals = %+v", bob)
	}
}

// Mail from another yard is not answered here: the refusal names the
// terminal and the commands that answer there, and nothing is sent.
func TestReplyToMailRefusesPeerMail(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	key := y.linkNorth(t)
	y.takePeerMail(t, key, "m1", "ada", "clerk", "is the ledger closed?")
	box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil || len(box.Mail) != 1 {
		t.Fatalf("ada's inbox = %+v, %v", box, err)
	}
	_, err = s.ReplyToMail(y.ctx, box.Mail[0].Seq, "Friday.")
	for _, want := range []string{"another yard", "clerk@north", "terminal", "yardr mail clerk@north", "yardr reply"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("ReplyToMail = %v, want %q", err, want)
		}
	}
	plain(t, err.Error())
	mails, merr := y.st.EventsOfKind(y.ctx, "mail", 10)
	if merr != nil || len(mails) != 1 {
		t.Fatalf("mail events after the refusal = %+v, %v", mails, merr)
	}
}

// Mail from a session doing the person's work is not answered by mail:
// its answer is a note, and the refusal names the ways.
func TestReplyToMailRefusesSessionMail(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	y.sessionMail(t, "ada", "may I narrow it to the shed?")
	box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil || len(box.Mail) != 1 {
		t.Fatalf("ada's inbox = %+v, %v", box, err)
	}
	_, err = s.ReplyToMail(y.ctx, box.Mail[0].Seq, "Yes: only the shed.")
	for _, want := range []string{"a note on that work", "footplate", "yardmaster"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("ReplyToMail = %v, want %q", err, want)
		}
	}
	plain(t, err.Error())
}

// Mail from a yard no longer linked is refused as the command refuses
// it: no address would reach its sender.
func TestReplyToMailRefusesUnlinkedMail(t *testing.T) {
	y := newYard(t)
	s := svc(y, "")
	key := y.linkNorth(t)
	y.takePeerMail(t, key, "m1", "ada", "clerk", "is the ledger closed?")
	if err := y.st.DeletePeer(y.ctx, "north", "ada"); err != nil {
		t.Fatal(err)
	}
	box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada")
	if err != nil || len(box.Mail) != 1 {
		t.Fatalf("ada's inbox = %+v, %v", box, err)
	}
	_, err = s.ReplyToMail(y.ctx, box.Mail[0].Seq, "Friday.")
	for _, want := range []string{"no longer linked", "was north", "no address would reach its sender"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("ReplyToMail = %v, want %q", err, want)
		}
	}
	plain(t, err.Error())
}

// deviceYard is the yard as a device over the edge is told its settings:
// Settings answers the keys store.DeviceTold lists for a device that is no
// operator's, as rpc's Settings does, and nothing else.
type deviceYard struct{ mcp.Yard }

func (y deviceYard) Settings(ctx context.Context) (map[string]string, error) {
	all, err := y.Yard.Settings(ctx)
	told := map[string]string{}
	for key, value := range all {
		if store.DeviceTold(key, false) {
			told[key] = value
		}
	}
	return told, err
}

// A device's ask_the_yardmaster writes to the yardmaster setting's name when
// the yard has two or more crew members, where the one crew member no longer
// names it: the setting is among the ones a device is told, so the mail goes
// to it and not to the default.
func TestAskTheYardmasterOverADeviceWritesToTheYardmasterSetting(t *testing.T) {
	y := newYard(t)
	for _, name := range []string{"mayor", "clerk"} {
		if _, err := y.st.PutCrew(y.ctx, store.CrewMember{Name: name, Runner: "herdr"}, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	if err := y.st.SetSetting(y.ctx, store.YardmasterSetting, "mayor", "ada"); err != nil {
		t.Fatal(err)
	}
	var mailed []string
	s := &mcp.Service{Yard: mailHookYard{Yard: deviceYard{y.st}, afterMail: func(_ context.Context, who, _, _ string) error {
		mailed = append(mailed, who)
		return nil
	}}, User: "ada", Now: time.Now}
	if _, err := s.AskTheYardmaster(y.ctx, "what is the answer?", false, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mailed, []string{"mayor"}) {
		t.Errorf("ask_the_yardmaster over a device mailed %v, want the yardmaster setting's name, mayor", mailed)
	}
}

func TestAskTheYardmasterWait(t *testing.T) {
	y := newYard(t)
	// The reply inside the wait is the result.
	replyYard := mailHookYard{Yard: y.st, afterMail: func(ctx context.Context, to, _ string, actor string) error {
		if to != "yardmaster" {
			return nil
		}
		return y.st.Mail(ctx, actor, "the answer is 42", to)
	}}
	s := &mcp.Service{Yard: replyYard, User: "ada", Wait: 5 * time.Second,
		PollInterval: 10 * time.Millisecond, ProgressInterval: time.Hour}
	settingsErr := errors.New("settings unavailable")
	s.Yard = readErrorYard{Yard: y.st, settingsErr: settingsErr}
	if _, err := s.AskTheYardmaster(y.ctx, "what is the answer?", true, nil); !errors.Is(err, settingsErr) {
		t.Fatalf("a failed yardmaster setting lookup = %v, want its error", err)
	}
	crewErr := errors.New("crew unavailable")
	s.Yard = readErrorYard{Yard: y.st, crewErr: crewErr}
	if _, err := s.AskTheYardmaster(y.ctx, "what is the answer?", true, nil); !errors.Is(err, crewErr) {
		t.Fatalf("a failed yardmaster roster lookup = %v, want its error", err)
	}
	// Every result says its words in the structured part too, as text, for a
	// client that shows only that part (Claude Code showed {"waiting": true}):
	// Wire puts them there for every tool. The words are said once, so the
	// tool adds no second name for them.
	wordsInBoth := func(res *mcp.Result, waiting bool) {
		t.Helper()
		_, structured := res.Wire("")
		if _, found := structured["message"]; found || structured["text"] != res.Text || structured["waiting"] != waiting {
			t.Errorf("the structured part = %v, want waiting %v, the result's words as text and no message:\n%s", structured, waiting, res.Text)
		}
	}
	s.Yard = replyYard
	var progress []string
	res, err := s.AskTheYardmaster(y.ctx, "what is the answer?", true, func(msg string) { progress = append(progress, msg) })
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if !strings.Contains(res.Text, "the answer is 42") || len(progress) == 0 || progress[0] != "asked; waiting for the answer" {
		t.Fatalf("the waited reply:\n%s\nprogress %v", res.Text, progress)
	}
	wordsInBoth(res, false)
	if res.Structured["reply"] != "the answer is 42" {
		t.Errorf("the structured reply = %v", res.Structured["reply"])
	}
	// Finding the reply marks nothing read: that is read_my_mail's.
	if box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada"); err != nil || box.Unread != 1 {
		t.Fatalf("the inbox after the wait found the reply = %+v, %v; want the reply still unread", box, err)
	}
	// Without a wait the call ends once the message is sent. The reply
	// that lands at once, which a wait finds on its first look, is not
	// looked for (it is read_my_mail's), no progress line says a wait is
	// standing, and the message stands in the conversation.
	progress = nil
	res, err = s.AskTheYardmaster(y.ctx, "an FYI for you", false, func(msg string) { progress = append(progress, msg) })
	if err != nil {
		t.Fatal(err)
	}
	plain(t, res.Text)
	if res.Text != "Sent to the yardmaster; the reply comes by mail. Ask me to read your mail later." || len(progress) != 0 {
		t.Fatalf("the send without a wait:\n%s\nprogress %v", res.Text, progress)
	}
	wordsInBoth(res, true)
	if _, found := res.Structured["reply"]; found {
		t.Errorf("the send without a wait found a reply: %v", res.Structured)
	}
	standing, _, err := y.st.Conversation(y.ctx, "ada", "yardmaster", 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var fyi bool
	for _, l := range standing {
		fyi = fyi || (l.From == "ada" && l.Text == "an FYI for you")
	}
	if !fyi {
		t.Errorf("the conversation after the send without a wait lacks the message: %+v", standing)
	}
	// The reply that message drew is there, unread, with the first.
	if box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada"); err != nil || box.Unread != 2 {
		t.Fatalf("the inbox after the send without a wait = %+v, %v; want both replies unread", box, err)
	}
	// A reply the person's other window (footplate on a laptop) read
	// before the wait's first look is still the reply: it is lost to the
	// connection both ways otherwise, for read_my_mail shows unread mail only.
	readElsewhere := func(ctx context.Context, user string) error {
		head, err := y.st.Head(ctx)
		if err != nil {
			return err
		}
		return y.st.AckUserInbox(store.WithVia(ctx, user, "laptop"), user, head, user)
	}
	s.Yard = mailHookYard{Yard: y.st, afterMail: func(ctx context.Context, to, _ string, actor string) error {
		if to != "yardmaster" {
			return nil
		}
		if err := y.st.Mail(ctx, actor, "it is filed", to); err != nil {
			return err
		}
		return readElsewhere(ctx, actor)
	}}
	res, err = s.AskTheYardmaster(y.ctx, "is it filed?", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Structured["reply"] != "it is filed" {
		t.Fatalf("the reply read elsewhere before the wait looked:\n%s", res.Text)
	}
	wordsInBoth(res, false)
	// With two replies, the first is the reply even when it is the one
	// read elsewhere and the later one is still unread, which the inbox
	// lists first.
	s.Yard = mailHookYard{Yard: y.st, afterMail: func(ctx context.Context, to, _ string, actor string) error {
		if to != "yardmaster" {
			return nil
		}
		if err := y.st.Mail(ctx, actor, "first answer", to); err != nil {
			return err
		}
		if err := readElsewhere(ctx, actor); err != nil {
			return err
		}
		return y.st.Mail(ctx, actor, "second answer", to)
	}}
	res, err = s.AskTheYardmaster(y.ctx, "and the rest?", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Structured["reply"] != "first answer" {
		t.Fatalf("the first of two replies, read elsewhere:\n%s", res.Text)
	}
	// The wait ending says the answer will come, and keeps the message.
	s.Yard = y.st
	s.Wait = 150 * time.Millisecond
	res, err = s.AskTheYardmaster(y.ctx, "and this one?", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "The answer will come") {
		t.Fatalf("the ended wait:\n%s", res.Text)
	}
	wordsInBoth(res, true)
	// The message itself stands in the conversation, read or not.
	letters, _, err := y.st.Conversation(y.ctx, "ada", "yardmaster", 0, 0, 0)
	if err != nil || len(letters) == 0 {
		t.Fatalf("the conversation after the wait: %v letters, %v", len(letters), err)
	}
	// Cancelling the wait keeps the message standing too.
	ctx, cancel := context.WithCancel(y.ctx)
	s.Wait = time.Minute
	sent := make(chan struct{}, 1)
	s.Yard = mailHookYard{Yard: y.st, afterMail: func(context.Context, string, string, string) error {
		sent <- struct{}{}
		return nil
	}}
	done := make(chan *mcp.Result, 1)
	go func() {
		res, _ := s.AskTheYardmaster(ctx, "a third question", true, nil)
		done <- res
	}()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("the question was not sent before cancelling")
	}
	cancel()
	select {
	case res := <-done:
		if !strings.Contains(res.Text, "still with the yardmaster") {
			t.Fatalf("the cancelled wait:\n%s", res.Text)
		}
		wordsInBoth(res, true)
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled wait did not end")
	}
}

func TestConnectionMarkOnWrites(t *testing.T) {
	y := newYard(t)
	y.depot(t, "yardr")

	// A write under a connection name reads "via" it; without a name,
	// as the user alone. Reads (what waits) leave no mark either way.
	for _, conn := range []string{"openclaw", ""} {
		s := svc(y, conn)
		res, err := s.AskForSomething(y.ctx, "File a thing "+conn, "")
		if err != nil {
			t.Fatal(err)
		}
		beadID := res.Structured["work"].(string)
		evs, err := y.st.Events(y.ctx, beadID, 10)
		if err != nil {
			t.Fatal(err)
		}
		var via string
		for _, e := range evs {
			if e.Kind == "created" {
				via = store.Via(e)
			}
		}
		if via != conn {
			t.Errorf("connection %q: the filed work's via = %q", conn, via)
		}
		// The person's own answer on a question is marked the same way.
		seq := y.ask(t, beadID, choicesAsk("ada"))
		if _, err := s.Answer(y.ctx, mcp.AnswerInput{Work: beadID, Question: seq, Pick: 2}, false); err != nil {
			t.Fatal(err)
		}
		notes, err := y.st.Notes(y.ctx, beadID)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range notes {
			if n.Kind == store.NoteAnswer && n.Via != conn {
				t.Errorf("connection %q: the answer note's via = %q", conn, n.Via)
			}
		}
		// So are rewording the filed work and withdrawing it.
		if _, err := s.Reword(y.ctx, beadID, "Reworded "+conn, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Withdraw(y.ctx, beadID, "not needed"); err != nil {
			t.Fatal(err)
		}
		evs, err = y.st.Events(y.ctx, beadID, 20)
		if err != nil {
			t.Fatal(err)
		}
		marked := map[string]bool{}
		for _, e := range evs {
			if e.Kind == "updated" || e.Kind == "closed" {
				marked[e.Kind] = true
				if got := store.Via(e); got != conn {
					t.Errorf("connection %q: the %s event's via = %q", conn, e.Kind, got)
				}
			}
		}
		if !marked["updated"] || !marked["closed"] {
			t.Errorf("connection %q: the history lacks the reword or the withdrawal: %+v", conn, evs)
		}
		if _, err := s.WhatWaitsForMe(y.ctx); err != nil {
			t.Fatal(err)
		}
		head, err := y.st.Head(y.ctx)
		if err != nil {
			t.Fatal(err)
		}
		_ = head
	}

	// A read leaves no mark: what waits, read under a connection,
	// writes no event at all, and reading mail marks none of its
	// bookkeeping with the connection.
	s := svc(y, "openclaw")
	before, err := y.st.Head(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WhatWaitsForMe(y.ctx); err != nil {
		t.Fatal(err)
	}
	if err := y.st.Mail(y.ctx, "ada", "one letter", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadMyMail(y.ctx, 0, 0); err != nil {
		t.Fatal(err)
	}
	evs, err := y.st.EventsSince(y.ctx, before, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range evs {
		if store.Via(e) == "openclaw" {
			t.Errorf("a read left a marked event: %+v", e)
		}
	}
}

func TestFooterCounts(t *testing.T) {
	if got := mcp.Footer(0); got != "" {
		t.Errorf("Footer(0) = %q, want silence", got)
	}
	if got := mcp.Footer(1); !strings.Contains(got, "1 unread message waiting. Call read_my_mail to read it") {
		t.Errorf("Footer(1) = %q", got)
	}
	if got := mcp.Footer(3); !strings.Contains(got, "3 unread messages waiting. Call read_my_mail to read them") {
		t.Errorf("Footer(3) = %q", got)
	}
}
