package store_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// sessionYard is a yard whose operator is jo, with the users hal and ada
// and the herdr crew member yardmaster.
func sessionYard(t *testing.T) (store.API, context.Context) {
	t.Helper()
	s := storetest.New(t)
	return s, seedSessionYard(t, s)
}

func seedSessionYard(t *testing.T, s store.API) context.Context {
	t.Helper()
	ctx := context.Background()
	if _, err := s.AddUser(ctx, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"hal", "ada"} {
		if _, err := s.AddUser(ctx, u, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	return ctx
}

// serveYardmaster serves users with the env files named, as crew set would.
func serveYardmaster(t *testing.T, s store.API, ctx context.Context, for_ string, envFor map[string]string) {
	t.Helper()
	r, err := s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	def := *r
	if def.Config == nil {
		def.Config = map[string]any{}
	}
	if for_ == "" {
		delete(def.Config, "for")
	} else {
		def.Config["for"] = for_
	}
	for k := range def.Config {
		if store.EnvForUser(k) != "" {
			delete(def.Config, k)
		}
	}
	for user, path := range envFor {
		def.Config["env_for_"+user] = path
	}
	if _, err := s.PutCrew(ctx, def, "jo"); err != nil {
		t.Fatal(err)
	}
}

// The serving list and the per-user env keys hold what they name: for=
// takes users that exist (unset or empty: everyone), env_for_<user> a
// string on a herdr crew member's config for a user that exists, and
// anything else is refused where a crew definition is written.
func TestCrewServingKeys(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	crew := func(cfg map[string]any) error {
		_, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: cfg}, "jo")
		return err
	}
	for _, cfg := range []map[string]any{
		{"for": "hal"},
		{"for": "hal,ada"},
		{"for": ""},
		{"for": []any{"hal"}},
		{"env_for_hal": "/tmp/hal.env"},
		{"for": "hal", "env_for_hal": "/tmp/hal.env"},
	} {
		if err := crew(cfg); err != nil {
			t.Errorf("PutCrew %v = %v, want ok", cfg, err)
		}
	}
	for _, c := range []struct {
		want string
		cfg  map[string]any
	}{
		{`crew member yardmaster: for ghost: user ghost: not found`, map[string]any{"for": "ghost"}},
		{`crew member yardmaster: for ghost: user ghost: not found`, map[string]any{"for": "hal,ghost"}},
		{`crew member yardmaster: env_for_ghost: user ghost: not found`, map[string]any{"env_for_ghost": "/tmp/x.env"}},
		{`herdr runner needs config.env_for_hal as a string`, map[string]any{"env_for_hal": true}},
		{`unknown config key "env_for_"`, map[string]any{"env_for_": "/tmp/x.env"}},
		{`herdr runner needs config.for as names separated by commas, or a list`, map[string]any{"for": true}},
	} {
		if err := crew(c.cfg); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("PutCrew %v = %v, want %s", c.cfg, err, c.want)
		}
	}
	// A group takes neither key.
	if err := s.PutGroup(ctx, store.Group{Name: "g", Runner: "herdr", Config: map[string]any{"env_for_hal": "/x"}}, "jo"); err == nil ||
		!strings.Contains(err.Error(), `unknown config key "env_for_hal"`) {
		t.Errorf("PutGroup env_for_hal = %v, want unknown config key", err)
	}
	if err := s.PutGroup(ctx, store.Group{Name: "g", Runner: "herdr", Config: map[string]any{"for": "hal"}}, "jo"); err == nil ||
		!strings.Contains(err.Error(), `unknown config key "for"`) {
		t.Errorf("PutGroup for = %v, want unknown config key", err)
	}
	// An exec crew member's sessions start with no env of their own.
	if err := crew(map[string]any{}); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	def := *r
	def.Runner, def.Config = "exec", map[string]any{"env_for_hal": "/x"}
	if _, err := s.PutCrew(ctx, def, "jo"); err == nil || !strings.Contains(err.Error(), "it is read from a herdr one") {
		t.Errorf("PutCrew exec env_for_hal = %v, want herdr-only refusal", err)
	}
}

// The serving list and per-user login paths decide whose account a daemon
// session uses, so only the operator may change them. Unrelated crew config
// keeps its existing actor rule when those values are left alone.
func TestOnlyOperatorChangesConversationSettings(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	r, err := s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	def := *r
	def.Config = map[string]any{"for": "hal"}
	if _, err := s.PutCrew(ctx, def, "hal"); err == nil ||
		err.Error() != "only the operator (jo) may change for on crew member yardmaster; this is hal" {
		t.Errorf("non-operator changing for = %v, want operator refusal", err)
	}

	def = *r
	def.Config = map[string]any{"for": "hal", "env_for_hal": "/tmp/hal.env"}
	if _, err := s.PutCrew(ctx, def, "jo"); err != nil {
		t.Fatalf("operator setting conversation config: %v", err)
	}
	r, err = s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	def = *r
	def.Config["model"] = "sonnet"
	if _, err := s.PutCrew(ctx, def, "hal"); err != nil {
		t.Errorf("non-operator changing unrelated config = %v, want ok", err)
	}
}

// Serving is for= membership, and for a marked member only once their own
// env stands: everyone where for= is unset or empty, else membership, and
// the mark adds the env requirement without overriding for=. A
// conversation is a served user with its env set, asked unmarked.
func TestCrewServes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		config map[string]any
		user   string
		marked bool
		want   bool
	}{
		{"unset serves the unmarked", nil, "hal", false, true},
		{"unset with env serves the unmarked", map[string]any{"env_for_hal": "/h.env"}, "hal", false, true},
		{"unset serves nobody marked without env", nil, "hal", true, false},
		{"unset with env serves the marked", map[string]any{"env_for_hal": "/h.env"}, "hal", true, true},
		{"unset with another's env serves nobody marked", map[string]any{"env_for_ada": "/a.env"}, "hal", true, false},
		{"empty serves the unmarked", map[string]any{"for": ""}, "hal", false, true},
		{"empty serves nobody marked without env", map[string]any{"for": ""}, "hal", true, false},
		{"empty with env serves the marked", map[string]any{"for": "", "env_for_hal": "/h.env"}, "hal", true, true},
		{"set serves a named unmarked user", map[string]any{"for": "hal, ada"}, "hal", false, true},
		{"set with env serves a named unmarked user", map[string]any{"for": "hal, ada", "env_for_hal": "/h.env"}, "hal", false, true},
		{"set serves no unnamed user", map[string]any{"for": "hal, ada"}, "jo", false, false},
		{"set serves no named marked user without env", map[string]any{"for": "hal, ada"}, "hal", true, false},
		{"set with env serves a named marked user", map[string]any{"for": "hal, ada", "env_for_hal": "/h.env"}, "hal", true, true},
		{"set with env serves no unnamed marked user", map[string]any{"for": "hal, ada", "env_for_jo": "/j.env"}, "jo", true, false},
		{"set with another's env serves no named marked user", map[string]any{"for": "hal, ada", "env_for_ada": "/a.env"}, "hal", true, false},
	} {
		r := store.CrewMember{Config: c.config}
		if got := r.Serves(c.user, c.marked); got != c.want {
			t.Errorf("%s: Serves = %v, want %v", c.name, got, c.want)
		}
	}
	r := store.CrewMember{Config: map[string]any{"for": "hal, ada", "env_for_hal": "/h.env"}}
	if !r.HasConversation("hal") || r.HasConversation("ada") || r.HasConversation("jo") || r.HasConversation("") {
		t.Errorf("HasConversation wrong: %+v", r.ConversationUsers())
	}
	if got := r.ConversationUsers(); len(got) != 1 || got[0] != "hal" {
		t.Errorf("ConversationUsers = %v, want [hal]", got)
	}
	if got := r.Served(); len(got) != 2 || got[0] != "ada" || got[1] != "hal" {
		t.Errorf("Served = %v, want [ada hal]", got)
	}
}

// Mail to a crew member from a user it does not serve is refused at write,
// naming whom it serves; its own users' mail, and mail from anything that
// is not a user, still lands.
func TestMailRefusedForUnservedUser(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	serveYardmaster(t, s, ctx, "hal", map[string]string{"hal": "/tmp/hal.env"})
	if err := s.Mail(ctx, "yardmaster", "from hal", "hal"); err != nil {
		t.Errorf("mail from hal = %v, want ok", err)
	}
	if err := s.Mail(ctx, "yardmaster", "from jo", "jo"); err == nil ||
		err.Error() != "mail to yardmaster from jo: yardmaster serves hal" {
		t.Errorf("mail from jo = %v, want refusal naming hal", err)
	}
	for _, from := range []string{"yard", "yardmaster"} {
		if err := s.Mail(ctx, "yardmaster", "from "+from, from); err != nil {
			t.Errorf("mail from %s = %v, want ok", from, err)
		}
	}
	serveYardmaster(t, s, ctx, "ada,hal", map[string]string{"hal": "/tmp/hal.env"})
	if err := s.Mail(ctx, "yardmaster", "from jo", "jo"); err == nil ||
		err.Error() != "mail to yardmaster from jo: yardmaster serves ada, hal" {
		t.Errorf("mail from jo = %v, want refusal naming ada, hal", err)
	}
	serveYardmaster(t, s, ctx, "", nil)
	for _, from := range []string{"hal", "jo", "ada"} {
		if err := s.Mail(ctx, "yardmaster", "from "+from, from); err != nil {
			t.Errorf("mail from %s with for= unset = %v, want ok", from, err)
		}
	}
	// A marked member it serves writes only once their own env stands.
	if _, err := s.SetUser(ctx, "hal", map[string]string{store.UserOwnLoginOnly: "yes"}, "jo"); err != nil {
		t.Fatal(err)
	}
	serveYardmaster(t, s, ctx, "", nil)
	if err := s.Mail(ctx, "yardmaster", "from hal", "hal"); err == nil ||
		err.Error() != "mail to yardmaster from hal: hal is on their own login only and has no env with yardmaster yet; once their env stands they may write" {
		t.Errorf("mail from marked hal with no env = %v, want the own-login-only refusal", err)
	}
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	if err := s.Mail(ctx, "yardmaster", "from hal", "hal"); err != nil {
		t.Errorf("mail from marked hal with env = %v, want ok", err)
	}
}

// Mail from a user with a conversation reaches only its slice; acking one
// slice leaves the other unread; a user with no conversation is refused
// its slice, and reads the line's.
func TestInboxSlices(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	// The daemon's first touch makes the slice's row, starting at the
	// line cursor; until then hal's mail falls back to the line.
	if err := s.CrewStartedFor(ctx, "yardmaster", "hal", map[string]any{"agent": "ym-hal"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Mail(ctx, "yardmaster", "from hal", "hal"); err != nil {
		t.Fatal(err)
	}
	if err := s.Mail(ctx, "yardmaster", "from jo", "jo"); err != nil {
		t.Fatal(err)
	}
	line, err := s.Inbox(ctx, "yardmaster", 10)
	if err != nil {
		t.Fatal(err)
	}
	if line.Total != 1 || line.Events[0].Actor != "jo" {
		t.Fatalf("line inbox = %+v, want jo's mail alone", line.Events)
	}
	hal, err := s.InboxFor(ctx, "yardmaster", "hal", 10)
	if err != nil {
		t.Fatal(err)
	}
	if hal.Total != 1 || hal.Events[0].Actor != "hal" {
		t.Fatalf("hal slice = %+v, want hal's mail alone", hal.Events)
	}
	if _, err := s.InboxFor(ctx, "yardmaster", "ada", 10); err == nil ||
		!strings.Contains(err.Error(), "has no conversation session for ada") {
		t.Errorf("InboxFor ada = %v, want no-conversation refusal", err)
	}
	// Acking the line's slice leaves the conversation's unread, and back.
	if err := s.AckInbox(ctx, "yardmaster", line.Events[0].Seq); err != nil {
		t.Fatal(err)
	}
	if hal, err = s.InboxFor(ctx, "yardmaster", "hal", 10); err != nil || hal.Total != 1 {
		t.Fatalf("hal slice after line ack = %+v, %v; want 1 unread", hal, err)
	}
	if err := s.AckInboxFor(ctx, "yardmaster", "hal", hal.Events[0].Seq); err != nil {
		t.Fatal(err)
	}
	if hal, err = s.InboxFor(ctx, "yardmaster", "hal", 10); err != nil || hal.Total != 0 {
		t.Fatalf("hal slice after its ack = %+v, %v; want empty", hal, err)
	}
	if line, err = s.Inbox(ctx, "yardmaster", 10); err != nil || line.Total != 0 {
		t.Fatalf("line inbox = %+v, %v; want empty", line, err)
	}
}

// The native RPC stream carries one receipt of each kind an ack passes
// in its own slice. The stream and the cursor are checked on the same yard.
func TestCrewInboxReceipts(t *testing.T) {
	t.Parallel()
	s, raw := storetest.NewRPCOwned(t)
	ctx := seedSessionYard(t, s)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	must(s.CrewStartedFor(ctx, "yardmaster", "hal", map[string]any{"agent": "ym-hal"}))
	_, err := s.PutCrew(ctx, store.CrewMember{Name: "watcher", Runner: "herdr", On: []string{store.KindAttention}}, "jo")
	must(err)
	must(s.AddSubscription(ctx, "yardmaster", store.Subscription{Source: "telegram", Scope: store.ScopeAll}, "jo"))

	check := func(t *testing.T, crew, session string, through uint64, change func() error, kinds ...string) {
		t.Helper()
		before := head(t, s)
		streamCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		stream, err := s.Subscribe(streamCtx, before)
		if err != nil {
			t.Fatal(err)
		}
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if n := head(t, s) - before; n != uint64(len(kinds)) {
			t.Fatalf("new events = %v, want %v", kindsAfter(t, s, before), kinds)
		}
		for _, kind := range kinds {
			select {
			case e, ok := <-stream:
				want := map[string]any{"reader": crew, "through": float64(through), "session": session}
				if !ok || e.Kind != kind || e.Actor != crew || !maps.Equal(e.Data, want) {
					t.Fatalf("stream event = %+v, want %s by %s with %v", e, kind, crew, want)
				}
			case <-streamCtx.Done():
				t.Fatalf("stream did not carry %s: %v", kind, streamCtx.Err())
			}
		}
	}
	type ack struct {
		name, session string
		through       uint64
		want          []string
	}
	acks := func(crew string, steps []ack) {
		t.Helper()
		for _, tc := range steps {
			t.Run(tc.name, func(t *testing.T) {
				check(t, crew, tc.session, tc.through, func() error {
					if tc.session == "" {
						return s.AckInbox(ctx, crew, tc.through)
					}
					return s.AckInboxFor(ctx, crew, tc.session, tc.through)
				}, tc.want...)
			})
		}
	}
	hook := func(text string) uint64 {
		t.Helper()
		seq, _, err := raw.RecordHook(ctx, "telegram", map[string]any{"source": "telegram", "type": "message", "text": text}, []byte(`{}`), nil)
		must(err)
		return seq
	}

	must(s.Mail(ctx, "yardmaster", "from jo", "jo"))
	lineMail := head(t, s)
	must(s.Mail(ctx, "yardmaster", "from hal", "hal"))
	halMail := head(t, s)
	acks("yardmaster", []ack{{"conversation mail alone", "hal", halMail, []string{"mail_read"}}})
	conversation, _, err := s.Conversation(ctx, "jo", "yardmaster", 0, 0, 0)
	must(err)
	if len(conversation) != 1 || conversation[0].Read {
		t.Fatalf("jo's mail after hal's ack = %+v, want unread", conversation)
	}

	first, later := hook("first"), hook("later")
	acks("yardmaster", []ack{
		{"line mail alone, short of hook", "", lineMail, []string{"mail_read"}},
		{"short of hook, no delivery in slice", "", halMail, nil},
		{"conversation passes line hook", "hal", first, nil},
		{"line acks first hook", "", first, []string{"inbox_read"}},
		{"repeat", "", first, nil},
		{"stale", "", halMail, nil},
	})
	acks("watcher", []ack{{"hook without delivery", "", first, nil}})
	page, err := s.Inbox(ctx, "yardmaster", 0)
	must(err)
	r, err := s.GetCrew(ctx, "yardmaster")
	must(err)
	if page.Total != 1 || page.Last != later || r.Cursor != first || r.Notified != first {
		t.Fatalf("after partial ack and retries: inbox %+v, cursor %d, notified %d; want only %d unread and both cursors at %d", page, r.Cursor, r.Notified, later, first)
	}

	acks("yardmaster", []ack{{"line acks later hook", "", later, []string{"inbox_read"}}})
	must(s.React(ctx, halMail, "👀", "hal"))
	reaction := head(t, s)
	must(s.Mail(ctx, "yardmaster", "with hooks", "jo"))
	hook("mixed first")
	mixed := hook("mixed second")
	acks("yardmaster", []ack{
		{"line passes conversation reaction", "", reaction, nil},
		{"conversation acks reaction", "hal", reaction, []string{"inbox_read"}},
		{"mixed mail and multiple hooks", "", mixed, []string{"mail_read", "inbox_read"}},
	})

	must(s.AddSubscription(ctx, "yardmaster", store.Subscription{
		Source: store.SourceYardr, Scope: store.ScopeAll, Where: map[string]string{"kind": "held"},
	}, "jo"))
	b, err := s.CreateBead(ctx, store.NewBead{Title: "needs help"}, "jo")
	must(err)
	_, err = s.SetHold(ctx, b.ID, true, store.Expect{}, "jo")
	must(err)
	held := head(t, s)
	acks("watcher", []ack{{"--on attention delivery", "", held, []string{"inbox_read"}}})
	acks("yardmaster", []ack{{"subscribed bead event", "", held, []string{"inbox_read"}}})

	lineShown := hook("shown")
	must(s.React(ctx, halMail, "👍", "hal"))
	halShown := head(t, s)
	for _, tc := range []struct {
		name, session string
		through       uint64
		want          []string
	}{
		{"show line inbox", "", lineShown, []string{"inbox_shown"}},
		{"repeat shown mark", "", lineShown, nil},
		{"stale shown mark", "", held, nil},
		{"show conversation inbox", "hal", halShown, []string{"inbox_shown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, "yardmaster", tc.session, tc.through, func() error {
				return s.MarkNotifiedFor(ctx, "yardmaster", tc.session, tc.through)
			}, tc.want...)
		})
	}
}

// Another member's inbox read and shown receipts never reach a crew inbox
// through --on, on the line or in a session slice: each stays with its
// reader. mail_read still matches through --on, as the released pack API
// promises. The reader's own inbox holds none either, as its own action.
func TestCrewInboxReceiptsStayWithReader(t *testing.T) {
	t.Parallel()
	s, raw := storetest.NewRPCOwned(t)
	ctx := seedSessionYard(t, s)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	must(s.CrewStartedFor(ctx, "yardmaster", "hal", map[string]any{"agent": "ym-hal"}))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(err)
	def := *r
	def.On = []string{"mail_read", "inbox_read", "inbox_shown"}
	if _, err := s.PutCrew(ctx, def, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "watcher", Runner: "herdr", On: []string{store.KindAttention}}, "jo"); err != nil {
		t.Fatal(err)
	}
	must(s.AddSubscription(ctx, "watcher", store.Subscription{Source: "telegram", Scope: store.ScopeAll}, "jo"))

	before := head(t, s)
	must(s.Mail(ctx, "watcher", "hi", "jo"))
	mail := head(t, s)
	hook := func(text string) uint64 {
		t.Helper()
		seq, _, err := raw.RecordHook(ctx, "telegram", map[string]any{"source": "telegram", "type": "message", "text": text}, []byte(`{}`), nil)
		must(err)
		return seq
	}
	first := hook("first")
	must(s.AckInbox(ctx, "watcher", mail))
	must(s.AckInbox(ctx, "watcher", first))
	shown := hook("shown")
	must(s.MarkNotifiedFor(ctx, "watcher", "", shown))
	must(s.AckInbox(ctx, "watcher", shown))

	var receipts []store.Event
	for _, e := range kindsAfter(t, s, before) {
		switch e.Kind {
		case "mail_read", "inbox_read", "inbox_shown":
			receipts = append(receipts, e)
		}
	}
	if len(receipts) != 4 {
		t.Fatalf("receipts after watcher's acks = %v, want mail_read, two inbox_read and inbox_shown", kindsAfter(t, s, before))
	}
	for _, e := range receipts {
		if e.Actor != "watcher" || e.Data["reader"] != "watcher" {
			t.Fatalf("receipt = %+v, want actor and reader watcher", e)
		}
	}
	line, err := s.Inbox(ctx, "yardmaster", 10)
	must(err)
	var got []string
	for _, e := range line.Events {
		if reader, _ := e.Data["reader"].(string); reader == "watcher" {
			got = append(got, e.Kind)
		}
	}
	if !slices.Equal(got, []string{"mail_read"}) {
		t.Fatalf("watcher's receipts in yardmaster line inbox = %v, want [mail_read]", got)
	}
	hal, err := s.InboxFor(ctx, "yardmaster", "hal", 10)
	must(err)
	for _, e := range hal.Events {
		if reader, _ := e.Data["reader"].(string); reader == "watcher" {
			t.Fatalf("yardmaster hal slice holds watcher's %s: %+v", e.Kind, hal.Events)
		}
	}
	own, err := s.Inbox(ctx, "watcher", 10)
	must(err)
	if own.Total != 0 {
		t.Fatalf("watcher inbox after its acks = %+v, want empty", own.Events)
	}
}

// A replacement session's recovery summary shows the member's own inbox read
// and shown receipts but never another member's; mail_read is shown as
// before, whatever its reader.
func TestCrewPrimeHidesOtherMembersReceipts(t *testing.T) {
	// Sequential: the package's fake clock.
	at := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	store.SetClockForTest(func() time.Time { return at })
	t.Cleanup(func() { store.SetClockForTest(time.Now) })
	s, raw := storetest.NewRPCOwned(t)
	ctx := seedSessionYard(t, s)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "watcher", Runner: "herdr", On: []string{store.KindAttention}}, "jo"); err != nil {
		t.Fatal(err)
	}
	must(s.AddSubscription(ctx, "watcher", store.Subscription{Source: "telegram", Scope: store.ScopeAll}, "jo"))
	must(s.AddSubscription(ctx, "yardmaster", store.Subscription{Source: "telegram", Scope: store.ScopeAll}, "jo"))
	must(s.CrewStarted(ctx, "yardmaster", nil))
	at = at.Add(time.Second)
	before := head(t, s)
	hook := func(text string) uint64 {
		t.Helper()
		seq, _, err := raw.RecordHook(ctx, "telegram", map[string]any{"source": "telegram", "type": "message", "text": text}, []byte(`{}`), nil)
		must(err)
		return seq
	}
	must(s.Mail(ctx, "watcher", "hi", "jo"))
	mail := head(t, s)
	first := hook("first")
	must(s.AckInbox(ctx, "watcher", mail))
	must(s.AckInbox(ctx, "watcher", first))
	shown := hook("shown")
	must(s.MarkNotifiedFor(ctx, "watcher", "", shown))
	must(s.AckInbox(ctx, "watcher", shown))
	must(s.Mail(ctx, "yardmaster", "hey", "jo"))
	ownMail := head(t, s)
	ownHook := hook("own")
	must(s.AckInbox(ctx, "yardmaster", ownMail))
	must(s.MarkNotifiedFor(ctx, "yardmaster", "", ownHook))
	must(s.AckInbox(ctx, "yardmaster", ownHook))

	var receipts []store.Event
	for _, e := range kindsAfter(t, s, before) {
		switch e.Kind {
		case "mail_read", "inbox_read", "inbox_shown":
			receipts = append(receipts, e)
		}
	}
	if len(receipts) != 8 {
		t.Fatalf("receipts after both members' acks = %v, want 4 from each", kindsAfter(t, s, before))
	}

	// The session ends without a handoff: the next prime falls back to
	// what happened since the first start.
	must(s.CrewStarted(ctx, "yardmaster", nil))
	p, err := s.CrewPrime(ctx, "yardmaster")
	must(err)
	if !p.NoHandoff {
		t.Fatal("prime after a start with no handoff has no recovery summary")
	}
	for _, e := range p.Recent {
		if reader, _ := e.Data["reader"].(string); (e.Kind == "inbox_read" || e.Kind == "inbox_shown") && reader == "watcher" {
			t.Fatalf("recovery summary holds watcher's %s: %+v", e.Kind, p.Recent)
		}
	}
	var ownRead, ownShown, otherMail bool
	for _, e := range p.Recent {
		reader, _ := e.Data["reader"].(string)
		switch {
		case (e.Kind == "inbox_read" || e.Kind == "inbox_shown") && reader == "yardmaster":
			ownRead = ownRead || e.Kind == "inbox_read"
			ownShown = ownShown || e.Kind == "inbox_shown"
		case e.Kind == "mail_read" && reader == "watcher":
			otherMail = true
		}
	}
	if !ownRead || !ownShown {
		t.Fatalf("recovery summary lost yardmaster's own receipts: %+v", p.Recent)
	}
	if !otherMail {
		t.Fatalf("recovery summary lost watcher's mail_read: %+v", p.Recent)
	}
	if p.EventCounts["inbox_read"] != 2 || p.EventCounts["inbox_shown"] != 1 || p.EventCounts["mail_read"] != 2 {
		t.Fatalf("recovery counts = %v, want inbox_read 2, inbox_shown 1, mail_read 2", p.EventCounts)
	}
}

// An upgrade with unread items replays none and hides none: a per-user
// slice starts at the crew cursor's position when the slice is made, and
// what the line already read stays read.
func TestInboxSliceUpgrade(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	if err := s.Mail(ctx, "yardmaster", "early from hal", "hal"); err != nil {
		t.Fatal(err)
	}
	// Before the conversation exists, hal's mail falls back to the line.
	line, err := s.Inbox(ctx, "yardmaster", 10)
	if err != nil || line.Total != 1 {
		t.Fatalf("line inbox before upgrade = %+v, %v; want hal's mail", line, err)
	}
	if err := s.Mail(ctx, "yardmaster", "late from hal", "hal"); err != nil {
		t.Fatal(err)
	}
	if err := s.AckInbox(ctx, "yardmaster", line.Events[0].Seq); err != nil {
		t.Fatal(err)
	}
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	// The daemon makes the slice on its next pass, starting at the line
	// cursor: the unread late mail moves to it, the read early one stays read.
	if err := s.CrewStartedFor(ctx, "yardmaster", "hal", map[string]any{"agent": "ym-hal"}); err != nil {
		t.Fatal(err)
	}
	hal, err := s.InboxFor(ctx, "yardmaster", "hal", 10)
	if err != nil {
		t.Fatal(err)
	}
	if hal.Total != 1 || hal.Events[0].Data["text"] != "late from hal" {
		t.Fatalf("hal slice after upgrade = %+v, want the late mail alone", hal.Events)
	}
	if line, err = s.Inbox(ctx, "yardmaster", 10); err != nil || line.Total != 0 {
		t.Fatalf("line inbox after upgrade = %+v, %v; want empty", line, err)
	}
}

// A conversation's row is made when the daemon first keeps it, starting
// its cursors at the line session's; a restarted daemon resumes each.
func TestConversationRowStartsAtLineCursor(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	if err := s.Mail(ctx, "yardmaster", "from hal", "hal"); err != nil {
		t.Fatal(err)
	}
	page, err := s.Inbox(ctx, "yardmaster", 10)
	if err != nil {
		t.Fatal(err)
	}
	// The line acks past hal's mail positionally without seeing it.
	if err := s.AckInbox(ctx, "yardmaster", page.Last); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Conversations) != 0 {
		t.Fatalf("conversations before any start = %v, want none", r.Conversations)
	}
	handle := map[string]any{"agent": "ym-hal", "pane": "p1"}
	if err := s.CrewStartingFor(ctx, "yardmaster", "hal", handle); err != nil {
		t.Fatal(err)
	}
	if err := s.CrewStartedFor(ctx, "yardmaster", "hal", handle); err != nil {
		t.Fatal(err)
	}
	r, err = s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	cs := r.Conversations["hal"]
	if cs.Cursor != r.Cursor {
		t.Errorf("hal cursor = %d, line cursor = %d; want the slice starting at the line's", cs.Cursor, r.Cursor)
	}
	if !cs.Live() {
		t.Errorf("hal session state = %q, want running", cs.State)
	}
	if err := s.CrewStartedFor(ctx, "yardmaster", "ada", handle); err == nil ||
		!strings.Contains(err.Error(), "has no conversation session for ada") {
		t.Errorf("CrewStartedFor ada = %v, want no-conversation refusal", err)
	}
}

// paneCtx is a context calling from the test process itself, recorded as
// the shell of the session handle: what a command run in a crew pane
// looks like to the store.
func paneCtx(t *testing.T, ctx context.Context) (context.Context, map[string]any) {
	t.Helper()
	me := os.Getpid()
	desc, err := peer.Describe(me)
	if err != nil {
		t.Fatal(err)
	}
	return store.WithCaller(ctx, me), map[string]any{"shell_pid": float64(me), "shell_start": float64(desc.Start)}
}

// An ask's answer goes to the session that asked: hal's conversation for
// an ask from hal's pane, the line for an ask from nowhere.
func TestAskAnswerRoutedToAsker(t *testing.T) {
	t.Parallel()
	if os.Getenv("YARDR_TEST_RPC") != "" {
		t.Skip("one RPC test process cannot represent both a conversation pane and the line session")
	}
	s, ctx := sessionYard(t)
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	pane, shell := paneCtx(t, ctx)
	if err := s.CrewStartingFor(ctx, "yardmaster", "hal", shell); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{Title: "b"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	halSeq, err := s.AddAsk(pane, b.ID, store.Ask{To: "hal", Question: "which one?", Context: []string{"line one", "line two"}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	lineSeq, err := s.AddAsk(ctx, b.ID, store.Ask{To: "jo", Question: "line asks", Context: []string{"line one", "line two"}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	asks, err := s.WriterAsks(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	got := map[uint64]string{}
	for _, a := range asks {
		got[a.Ask] = a.Session
	}
	if got[halSeq] != "hal" || got[lineSeq] != "" {
		t.Errorf("ask sessions = %v, want hal's tagged and the line's not", got)
	}
	if err := s.AnswerAsk(ctx, b.ID, halSeq, 0, "this one", "hal", false, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.AnswerAsk(ctx, b.ID, lineSeq, 0, "that one", "jo", false, nil, 0); err != nil {
		t.Fatal(err)
	}
	hal, err := s.InboxFor(ctx, "yardmaster", "hal", 10)
	if err != nil {
		t.Fatal(err)
	}
	if hal.Total != 1 || store.AskSessionOf(hal.Events[0]) != "hal" {
		t.Fatalf("hal slice = %+v, want its answer alone", hal.Events)
	}
	line, err := s.Inbox(ctx, "yardmaster", 10)
	if err != nil {
		t.Fatal(err)
	}
	if line.Total != 1 || store.AskSessionOf(line.Events[0]) != "" {
		t.Fatalf("line inbox = %+v, want the line's answer alone", line.Events)
	}
	prime, err := s.CrewPrimeFor(ctx, "yardmaster", "hal")
	if err != nil {
		t.Fatal(err)
	}
	if len(prime.Asks) != 0 {
		t.Errorf("hal prime asks = %+v, want none (both answered)", prime.Asks)
	}
}

// An ask a crew member left open on its journal or on a memory is among its
// open asks like one on a plain bead, for the yard itself and for a viewer:
// a bead listing leaves those two out unless it keeps the knowledge beads,
// and the crew prime and `bead list --asked-by` read this list. An answered
// ask on the journal is not listed, as on any bead.
func TestWriterAsksListsAsksOnJournalAndMemory(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	crew, err := s.PutCrew(ctx, store.CrewMember{Name: "scribe", Runner: "herdr"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	mem, err := s.Remember(ctx, store.NewMemory{Title: "ask before moving a release"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := s.CreateBead(ctx, store.NewBead{Title: "b"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(bead string) uint64 {
		t.Helper()
		seq, err := s.AddAsk(ctx, bead, store.Ask{To: "jo", Question: "which one?", Context: []string{"line one", "line two"}}, crew.Name)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	onPlain, onJournal, answered, onMemory := ask(plain.ID), ask(crew.Journal), ask(crew.Journal), ask(mem.ID)
	if err := s.AnswerAsk(ctx, crew.Journal, answered, 0, "this one", "jo", false, nil, 0); err != nil {
		t.Fatal(err)
	}
	want := map[string]uint64{plain.ID: onPlain, crew.Journal: onJournal, mem.ID: onMemory}
	read := func(asks []store.WriterAsk) map[string]uint64 {
		got := map[string]uint64{}
		for _, a := range asks {
			got[a.Bead] = a.Ask
		}
		return got
	}
	for _, viewer := range [][]string{nil, {"jo"}} {
		asks, err := s.WriterAsks(ctx, crew.Name, viewer...)
		if err != nil {
			t.Fatal(err)
		}
		if got := read(asks); len(asks) != 3 || !maps.Equal(got, want) {
			t.Errorf("viewer %q: asks = %+v, want the plain bead's, the journal's open one and the memory's", viewer, asks)
		}
	}
	// What the line is primed with, which reads the same list.
	prime, err := s.CrewPrime(ctx, crew.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(prime.Asks); len(prime.Asks) != 3 || !maps.Equal(got, want) {
		t.Errorf("line prime asks = %+v, want the same three", prime.Asks)
	}
}

// The journal is shared and each entry tagged with the session that wrote
// it; the handoff is per session, read back by the session that wrote it,
// and asks a session to restart its own next one.
func TestJournalHandoffPerSession(t *testing.T) {
	t.Parallel()
	if os.Getenv("YARDR_TEST_RPC") != "" {
		t.Skip("one RPC test process cannot represent both a conversation pane and the line session")
	}
	s, ctx := sessionYard(t)
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	pane, shell := paneCtx(t, ctx)
	if err := s.CrewStartingFor(ctx, "yardmaster", "hal", shell); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Journal(pane, "yardmaster", store.NoteJournal, "hal learned", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Journal(ctx, "yardmaster", store.NoteJournal, "line learned", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Journal(pane, "yardmaster", store.NoteHandoff, "hal stands here", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if r.Conversations["hal"].RestartRequested != "handoff" {
		t.Errorf("hal restart = %q, want handoff", r.Conversations["hal"].RestartRequested)
	}
	if r.RestartRequested != "" {
		t.Errorf("line restart = %q, want none", r.RestartRequested)
	}
	prime, err := s.CrewPrimeFor(ctx, "yardmaster", "hal")
	if err != nil {
		t.Fatal(err)
	}
	if prime.Handoff == nil || !strings.Contains(prime.Handoff.Text, "hal stands") {
		t.Fatalf("hal prime handoff = %+v, want hal's", prime.Handoff)
	}
	if len(prime.Since) != 0 {
		t.Errorf("hal prime since = %d entries, want none (handoff last)", len(prime.Since))
	}
	line, err := s.CrewPrime(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if line.Handoff != nil {
		t.Errorf("line prime handoff = %+v, want none", line.Handoff)
	}
	if len(line.Since) != 3 {
		t.Errorf("line prime since = %d entries, want all 3 (shared journal)", len(line.Since))
	}
	if _, err := s.Journal(ctx, "yardmaster", store.NoteHandoff, "line stands here", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	prime, err = s.CrewPrimeFor(ctx, "yardmaster", "hal")
	if err != nil {
		t.Fatal(err)
	}
	if prime.Handoff == nil || !strings.Contains(prime.Handoff.Text, "hal stands") {
		t.Errorf("hal prime handoff after line handoff = %+v, want still hal's", prime.Handoff)
	}
	// The same words are told apart by the session that wrote them: hal
	// saying them again is a repeat though the line wrote since, the line
	// saying hal's newest words is a handoff of its own though they are the
	// journal's newest, and hal's next session, once it starts, saying them
	// again is a handoff of its own too.
	handoff := func(from context.Context, text string) bool {
		t.Helper()
		repeat, err := s.Journal(from, "yardmaster", store.NoteHandoff, text, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		return repeat
	}
	written := func() []string {
		t.Helper()
		var out []string
		for _, n := range entriesOf(t, s, "yardmaster", store.NoteHandoff) {
			out = append(out, n.Session+":"+n.Text)
		}
		return out
	}
	if !handoff(pane, "hal stands here") {
		t.Error("hal's handoff again, after the line's, was written: want a repeat")
	}
	if handoff(pane, "hal moves on") {
		t.Error("hal's handoff in other words was taken for a repeat")
	}
	if handoff(ctx, "hal moves on") {
		t.Error("the line's handoff in hal's newest words was taken for a repeat")
	}
	want := []string{"hal:hal stands here", ":line stands here", "hal:hal moves on", ":hal moves on"}
	if got := written(); !slices.Equal(got, want) {
		t.Fatalf("handoffs = %q, want %q", got, want)
	}
	// hal's session wrote these while its start was still being recorded, so
	// the record of that start keeps the restart they ask for.
	if err := s.CrewStartedFor(ctx, "yardmaster", "hal", shell); err != nil {
		t.Fatal(err)
	}
	if r, _ = s.GetCrew(ctx, "yardmaster"); r.Conversations["hal"].RestartRequested != "handoff" {
		t.Errorf("hal restart once started = %q, want handoff", r.Conversations["hal"].RestartRequested)
	}
	if !handoff(pane, "hal moves on") {
		t.Error("hal's handoff again, in the session that wrote it, was written: want a repeat")
	}
	// The next start answers that request at its first record, so the new
	// session's handoff in the same words is its own before the start ends.
	if err := s.CrewStartingFor(ctx, "yardmaster", "hal", shell); err != nil {
		t.Fatal(err)
	}
	if handoff(pane, "hal moves on") {
		t.Error("hal's next session's handoff in the same words was taken for a repeat")
	}
	if err := s.CrewStartedFor(ctx, "yardmaster", "hal", shell); err != nil {
		t.Fatal(err)
	}
	want = append(want, "hal:hal moves on")
	if got := written(); !slices.Equal(got, want) {
		t.Fatalf("handoffs = %q, want %q", got, want)
	}
	if r, _ = s.GetCrew(ctx, "yardmaster"); r.Conversations["hal"].RestartRequested != "handoff" {
		t.Errorf("hal restart = %q, want handoff asked for again", r.Conversations["hal"].RestartRequested)
	}
}

// A conversation the config no longer declares stays writable, so the
// daemon can stop what still runs of it; one never declared is refused.
func TestStaleConversationWritable(t *testing.T) {
	t.Parallel()
	s, ctx := sessionYard(t)
	serveYardmaster(t, s, ctx, "", map[string]string{"hal": "/tmp/hal.env"})
	handle := map[string]any{"agent": "ym-hal", "pane": "p1"}
	if err := s.CrewStartedFor(ctx, "yardmaster", "hal", handle); err != nil {
		t.Fatal(err)
	}
	serveYardmaster(t, s, ctx, "", nil)
	if _, err := s.InboxFor(ctx, "yardmaster", "hal", 1); err == nil {
		t.Errorf("InboxFor stale hal = ok, want no-conversation refusal")
	}
	if err := s.CrewStoppedFor(ctx, "yardmaster", "hal", "undeclared"); err != nil {
		t.Errorf("CrewStoppedFor stale hal = %v, want ok", err)
	}
	if err := s.CrewStatusFor(ctx, "yardmaster", "ada", "idle"); err == nil {
		t.Errorf("CrewStatusFor never-declared ada = ok, want refusal")
	}
}

// A start answers the restart asked before it: the start's first record takes
// that request away. One asked while the session starts, from a terminal, from
// the starting pane or by the daemon, is kept through the start's second record
// and its end. A failed start leaves its pane on record, which is no start
// underway, so the next start's first record still takes a request away.
func TestRestartKeptWhileStarting(t *testing.T) {
	t.Parallel()
	s := storetest.Open(t, filepath.Join(t.TempDir(), "yard.db"))
	ctx := seedSessionYard(t, s)
	pane, shell := paneCtx(t, ctx)
	term := store.WithCaller(ctx, os.Getppid())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	stands := func(want string) {
		t.Helper()
		r, err := s.GetCrew(ctx, "yardmaster")
		must(err)
		if r.RestartRequested != want || (r.RestartRequestedAt != nil) != (want != "") {
			t.Errorf("restart asked = %q at %v, want %q", r.RestartRequested, r.RestartRequestedAt, want)
		}
	}
	taken := func(from context.Context, reason, actor string) {
		t.Helper()
		must(s.RequestRestartFor(from, "yardmaster", "", reason, "", actor))
		stands(reason)
	}

	// A start records itself twice before its agent runs: before it makes the
	// pane (the first record) and once it knows the pane's shell (the second).
	for _, asker := range []struct {
		from  context.Context
		actor string
	}{
		{term, "jo"},
		{pane, "yard"}, // the new session itself, known by its shell
		{ctx, "yard"},  // the daemon
	} {
		taken(term, "before the start", "jo")
		must(s.CrewStartingFor(ctx, "yardmaster", "", nil)) // as yardr down clears a start
		stands("before the start")
		must(s.CrewStartingFor(ctx, "yardmaster", "", shell))
		stands("")
		taken(asker.from, "while starting", asker.actor)
		must(s.CrewStartingFor(ctx, "yardmaster", "", shell))
		stands("while starting")
		must(s.CrewStartedFor(ctx, "yardmaster", "", shell))
		stands("while starting")
		must(s.CrewStoppedFor(ctx, "yardmaster", "", "gone"))
	}

	must(s.CrewStartingFor(ctx, "yardmaster", "", shell))
	must(s.CrewStartFailedFor(ctx, "yardmaster", "", "no prompt", time.Hour))
	taken(term, "after a failed start", "jo")
	must(s.CrewStartingFor(ctx, "yardmaster", "", shell))
	stands("")
	taken(term, "while retrying", "jo")
	must(s.CrewStartingFor(ctx, "yardmaster", "", shell))
	stands("while retrying")

	// Enabling clears the retry wait but leaves a failed pane on record. The
	// empty herdr-session marker still identifies the next start's first record.
	must(s.CrewStartFailedFor(ctx, "yardmaster", "", "no prompt", time.Hour))
	must(s.SetCrewEnabled(ctx, "yardmaster", true, "", "jo"))
	taken(term, "before enabled retry", "jo")
	first := maps.Clone(shell)
	first[store.HandleHerdrSession] = ""
	must(s.CrewStartingFor(ctx, "yardmaster", "", first))
	stands("")

	// If the daemon dies after the first record, the next process sees the
	// same marker and must still take away a request asked before its start.
	must(s.CrewStartingFor(ctx, "yardmaster", "", first))
	taken(term, "before recovered start", "jo")
	must(s.CrewStartingFor(ctx, "yardmaster", "", first))
	stands("")
}

// A context nudge is recorded with its reading and a crew_context_asked
// event; a repeated reading writes nothing, and the next session starts
// unasked and unread.
func TestContextAskedAndReadings(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := context.Background()
	yardmaster(t, s)
	if err := s.CrewStarted(ctx, "yardmaster", map[string]any{"agent": "yardmaster"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetContext(ctx, "yardmaster", 50, 200000); err != nil {
		t.Fatal(err)
	}
	r, _ := s.GetCrew(ctx, "yardmaster")
	if r.ContextAskedAt != nil || r.ContextPct != 50 || r.ContextWindow != 200000 || r.ContextAt == nil {
		t.Fatalf("reading = %+v", r.CrewSession)
	}
	rev := r.Revision
	if err := s.SetContext(ctx, "yardmaster", 50, 200000); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.GetCrew(ctx, "yardmaster"); r.Revision != rev {
		t.Fatal("a repeated reading wrote")
	}
	if err := s.MarkContextAsked(ctx, "yardmaster", 60, 200000); err != nil {
		t.Fatal(err)
	}
	r, _ = s.GetCrew(ctx, "yardmaster")
	if r.ContextAskedAt == nil || r.ContextPct != 60 {
		t.Fatalf("after the ask: %+v", r.CrewSession)
	}
	evs, err := s.Events(ctx, r.Journal, 100)
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	for _, e := range evs {
		if e.Kind == "crew_context_asked" {
			asked++
			if e.Data["crew"] != "yardmaster" || e.Data["pct"] != float64(60) || e.Data["window"] != float64(200000) {
				t.Fatalf("crew_context_asked = %+v", e.Data)
			}
		}
	}
	if asked != 1 {
		t.Fatalf("crew_context_asked events = %d, want 1", asked)
	}
	if err := s.CrewStarted(ctx, "yardmaster", map[string]any{"agent": "yardmaster-2"}); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.GetCrew(ctx, "yardmaster"); r.ContextAskedAt != nil || r.ContextPct != 0 || r.ContextAt != nil {
		t.Fatalf("the new session starts asked: %+v", r.CrewSession)
	}
}
