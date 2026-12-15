package isolatedyard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/packs"
)

// The people of the walk: ada is the yard's operator, who never types a
// command after the yard is made, and hal is a colleague in the same space.
const (
	walkAda = "111000000000000000001"
	walkHal = "222000000000000000002"
)

// ymLoop runs each command file the walk drops in $1, one at a time, from the
// yardmaster's own pane, until the loop of a later session has taken over. It
// runs behind the stand-in agent, which is then idle, as a session that waits
// for work is: the commands a yardmaster runs come after its session is up.
const ymLoop = `cd "$1" || exit 1
echo $$ >loop.pid
while [ "$(cat loop.pid)" = $$ ]; do
  for c in *.sh; do
    [ -f "$c" ] && [ "$(cat loop.pid)" = $$ ] || continue
    sh "$c" >"${c%.sh}.out" 2>&1
    echo $? >"${c%.sh}.status.tmp"
    mv "${c%.sh}.status.tmp" "${c%.sh}.status"
    mv "$c" "$c.ran"
  done
  sleep 0.1
done
`

// TestGoogleChatWalk walks the google-chat connector's setup notes (design
// docs/design/2026-12-09-yardr-p32z-google-chat.md, section 3.8) in an isolated
// yard, against the stand-in Google (internal/standin.Chat) and the stand-in
// edge. The person only answers cards, from a paired device, and does their
// part in Google's pages and in Chat, which the stand-in plays; every yardr
// command SETUP.md shows is run as the yardmaster's step, from the
// yardmaster's own pane, as it is written there. The walk ends with a message
// heard and answered, and a file fetched, and logs each card it answered and
// each command the yardmaster ran.
//
// The yard stands behind an egress proxy (docs/configuration.md), which is
// the stand-in's: the connector is applied as it ships, and reaches nothing of
// Google's.
func TestGoogleChatWalk(t *testing.T) {
	if os.Getenv("YARDR_QUIET_RUN") == "" {
		t.Skip("the walk's yard needs herdr and a minute, so the test runs in the quiet run only, which sets YARDR_QUIET_RUN=1 (docs/testing.md R6)")
	}
	t.Parallel()
	d := up(t)
	w := &chatWalk{t: t, d: d, queue: filepath.Join(d, "ym"), began: time.Now()}
	t.Cleanup(w.dump) // before the yard is taken down

	chat, err := standin.NewChat()
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewUnstartedServer(chat.Handler())
	api.TLS = chat.TLSConfig()
	api.StartTLS()
	t.Cleanup(api.Close)
	proxy := httptest.NewServer(chat.Proxy(api.Listener.Addr().String()))
	t.Cleanup(proxy.Close)
	ca := filepath.Join(d, "google-ca.pem")
	w.write(ca, string(chat.CA()))
	egress := []string{"HTTPS_PROXY=" + proxy.URL, "https_proxy=" + proxy.URL, "NO_PROXY=127.0.0.1,localhost", "SSL_CERT_FILE=" + ca}

	// The yard: initialised behind the proxy with a listener for devices,
	// connected to the edge, ada's device paired, and the yardmaster's pane
	// given the proxy as a crew member's environment.
	in(t, d, slices.Concat([]string{"env"}, egress, []string{"YARDR_HOOK_ADDR=127.0.0.1:0", "yardr", "init", "--harness", "claude", "--operator", "ada", "--start", "--no-chat"})...)
	in(t, d, "yardr", "--actor", "ada", "edge", "connect", walkEdge(t))
	var paired struct{ Token string }
	w.json(&paired, "--actor", "ada", "user", "device", "add", "ada", "phone")
	w.token, w.listen = paired.Token, w.listener()
	w.write(filepath.Join(d, "ym.env"), strings.Join(egress, "\n")+"\n")
	if err := os.Mkdir(w.queue, 0o700); err != nil {
		t.Fatal(err)
	}
	w.write(filepath.Join(d, "ym-loop.sh"), ymLoop)
	// Only the line session of a yardmaster that was given that environment
	// takes commands.
	w.write(filepath.Join(d, "run"), fmt.Sprintf("[ \"$YARDR_CREW\" = yardmaster ] && [ -z \"$YARDR_CREW_FOR\" ] && [ -n \"$HTTPS_PROXY\" ] && { sh %s/ym-loop.sh %s >/dev/null 2>&1 & }\n", d, w.queue))
	in(t, d, "yardr", "--actor", "ada", "crew", "set", "yardmaster", "env_file="+filepath.Join(d, "ym.env"))
	w.newLoop(func() { in(t, d, "yardr", "--actor", "ada", "crew", "restart", "yardmaster") })

	// The yardmaster opens a bead to ask on, and follows SETUP.md: the
	// blocks it shows, in order, as they are written there.
	var bead struct{ ID string }
	w.ymJSON(&bead, `yardr bead create "Set up Google Chat" --stage backlog --json`)
	blocks := walkBlocks(t)
	if len(blocks) != walkBlockCount {
		t.Fatalf("SETUP.md shows %d sh blocks, and the walk follows %d", len(blocks), walkBlockCount)
	}
	for i, block := range blocks {
		script := strings.ReplaceAll(block, "<bead>", bead.ID)
		if i == walkAfterStep2 {
			w.address = strings.TrimSpace(w.ym("yardr settings get hook_public_url")) + "/google-chat"
			w.ym(fmt.Sprintf("yardr mail ada - <<'MAIL'\nThe app's HTTP endpoint URL is %s\nMAIL", w.address))
		}
		switch {
		case strings.HasPrefix(script, "yardr bead ask "):
			before := w.openCards()
			w.ym(script)
			c := w.card("the card "+bead.ID+" asks", func(c walkCard) bool {
				return c.Bead == bead.ID && !slices.ContainsFunc(before, func(b walkCard) bool { return b.ID == c.ID })
			})
			w.answer(c, chat)
		case script == "yardr crew restart yardmaster":
			w.newLoop(func() { w.drop(script) })
		default:
			w.ym(script)
		}
	}

	// The person adds the app in Chat and says hello, in a direct message:
	// the first message puts the mapping card, and they pick their own name.
	added := w.send(chat, standin.ChatEvent{User: walkAda, Name: "Ada", Space: standin.ChatDM, Added: true})
	hello := w.send(chat, standin.ChatEvent{User: walkAda, Name: "Ada", Space: standin.ChatDM, Text: "morning, did the shed land?"})
	t.Logf("Chat: the app added (answered %d), then a direct message", added.Status)
	mapping := w.card("the mapping card for ada", func(c walkCard) bool { return c.Identity != nil && c.Identity.Sender == walkAda })
	w.pick(mapping, "ada")
	w.reply(chat, hello, "Yes, it landed on Friday.")

	// A mention in a space, and a file in a direct message.
	mention := w.send(chat, standin.ChatEvent{User: walkAda, Name: "Ada", Space: standin.ChatRoom, Text: "can the shed land on Monday?"})
	w.line(mention)
	t.Logf("the yardmaster's inbox:\n%s", w.ym("yardr inbox"))
	w.reply(chat, mention, "Monday it is.")
	file := w.send(chat, standin.ChatEvent{User: walkAda, Name: "Ada", Space: standin.ChatDM, Text: "the plan", FileName: "shed-plan.txt", File: []byte("a shed, measured\n"), Sizeless: true})
	line := w.line(file)
	var shown string
	if !waitFor(time.Minute, func() bool {
		shown = w.ym(fmt.Sprintf("yardr hook show %d", line.Seq))
		return strings.Contains(shown, "shed-plan.txt") && strings.Contains(shown, "/blobs/")
	}) {
		t.Fatalf("the file was not fetched:\n%s", shown)
	}
	for _, l := range strings.Split(shown, "\n") {
		if strings.Contains(l, "/blobs/") {
			t.Logf("the file, as yardr hook show says it: %s", strings.TrimSpace(l))
		}
	}

	// Who is heard: a colleague is ignored, then heard again on a card the
	// yardmaster files.
	w.send(chat, standin.ChatEvent{User: walkHal, Name: "Hal", Space: standin.ChatRoom, Text: "is the shed mine?"})
	other := w.card("the mapping card for hal", func(c walkCard) bool { return c.Identity != nil && c.Identity.Sender == walkHal })
	w.pick(other, "Nobody")
	w.send(chat, standin.ChatEvent{User: walkHal, Name: "Hal", Space: standin.ChatRoom, Text: "hello?"})
	if open := w.openCards(); slices.ContainsFunc(open, func(c walkCard) bool { return c.Identity != nil && c.Identity.Sender == walkHal }) {
		t.Errorf("an ignored sender brought a card: %+v", open)
	}
	before := w.openCards()
	// No card of its own takes this command, so it goes on a general card,
	// a word to a line.
	w.ym(fmt.Sprintf("yardr bead ask %s - <<'ASK'\nQ: Hear Hal's Chat messages again?\nC: Hal was ignored on the mapping card.\nG: source\nG: ignore\nG: google-chat\nG: --rm\nG: %s\nASK", bead.ID, walkHal))
	again := w.card("the card that hears hal again", func(c walkCard) bool {
		return c.Bead == bead.ID && !slices.ContainsFunc(before, func(b walkCard) bool { return b.ID == c.ID })
	})
	w.answer(again, chat)
	if !waitFor(time.Minute, func() bool { return !strings.Contains(w.ym("yardr source ignore google-chat"), walkHal) }) {
		t.Fatal("hal is still ignored")
	}
	w.send(chat, standin.ChatEvent{User: walkHal, Name: "Hal", Space: standin.ChatRoom, Text: "heard?"})
	w.card("a mapping card for hal again", func(c walkCard) bool { return c.Identity != nil && c.Identity.Sender == walkHal })
	w.ym("yardr hook list")

	t.Logf("the person answered these cards:\n  %s", strings.Join(w.answered, "\n  "))
	t.Logf("the yardmaster ran:\n  %s", strings.Join(w.ran, "\n  "))
	t.Logf("Google's hosts were asked:\n  %s\nthe proxy refused: %q", strings.Join(chat.Asked(), "\n  "), chat.Refused())
}

// SETUP.md shows walkBlockCount sh blocks. Its step 2 shows none, and has the
// yardmaster read the address and mail it, before the block at walkAfterStep2.
const (
	walkBlockCount = 10
	walkAfterStep2 = 1
)

// walkBlocks are the sh blocks of the connector's setup notes, as the yardr
// binary carries them.
func walkBlocks(t *testing.T) []string {
	t.Helper()
	text, err := fs.ReadFile(packs.FS, "google-chat/SETUP.md")
	if err != nil {
		t.Fatal(err)
	}
	var blocks []string
	for _, m := range regexp.MustCompile("(?ms)^( *)```sh\n(.*?)^ *```$").FindAllStringSubmatch(string(text), -1) {
		var lines []string
		for _, l := range strings.Split(strings.TrimSuffix(m[2], "\n"), "\n") {
			lines = append(lines, strings.TrimPrefix(l, m[1]))
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	return blocks
}

// walkEdge is the stand-in edge a yard connects to, with its senders' side:
// a POST to the yard's hooks address goes down the yard's link.
func walkEdge(t *testing.T) string {
	t.Helper()
	edge, err := standin.NewEdge()
	if err != nil {
		t.Fatal(err)
	}
	edge.Behave(func(b *standin.EdgeBehaviour) { b.Handle, b.Name, b.Email = "ada", "shed", "ada@example.com" })
	var mu sync.Mutex
	var link *standin.EdgeLink
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		for {
			select {
			case l := <-edge.Links():
				// The server keeps a preview link beside its yard link,
				// which takes no deliveries.
				if l.Header.Get("Yardr-Link-Role") != "preview" {
					mu.Lock()
					link = l
					mu.Unlock()
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		hook, ok := strings.CutPrefix(r.URL.Path, "/hooks/ada/shed/")
		if !ok {
			edge.ServeHTTP(rw, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		l := link
		mu.Unlock()
		if l == nil {
			http.Error(rw, "the yard has no link", http.StatusServiceUnavailable)
			return
		}
		a, err := l.Deliver(r.Context(), l.Frame(r.Method, "/hooks/"+hook, r.Header, body, false))
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadGateway)
			return
		}
		rw.WriteHeader(a.Status)
		_, _ = rw.Write(a.Body)
	}))
	t.Cleanup(func() {
		srv.Close()
		stop()
	})
	return srv.URL
}

// chatWalk is the yard the walk is in: the person's device and the
// yardmaster's pane.
type chatWalk struct {
	t             *testing.T
	d             string
	listen, token string // the yard's listener and ada's device's token
	queue         string // the yardmaster's commands
	n             int
	began         time.Time
	address       string // the app's HTTP endpoint URL
	answered, ran []string
}

// dump prints what the yard kept of a walk that failed.
func (w *chatWalk) dump() {
	if !w.t.Failed() {
		return
	}
	for _, name := range []string{"agents.log", "run.out", filepath.Join("y", "daemon.log"), filepath.Join("y", "server.log")} {
		b, _ := os.ReadFile(filepath.Join(w.d, name))
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		w.t.Logf("%s, the last of it:\n%s", name, strings.Join(lines[max(0, len(lines)-40):], "\n"))
	}
	queue, _ := os.ReadDir(w.queue)
	var names []string
	for _, e := range queue {
		names = append(names, e.Name())
	}
	out, _ := runIn(w.d, "yardr", "--actor", "ada", "session", "list")
	w.t.Logf("queue: %v\nyardr session list:\n%s", names, out)
}

func (w *chatWalk) write(path, text string) {
	w.t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// json runs yardr in the yard from outside its panes, and reads what it
// prints with --json into v: what the yard was given before the walk.
func (w *chatWalk) json(v any, args ...string) {
	w.t.Helper()
	if code := drive(w.t, w.d, v, args...); code != 0 {
		w.t.Fatalf("yardr %s: exit %d", strings.Join(args, " "), code)
	}
}

// listener is the address the yard's server takes devices on.
func (w *chatWalk) listener() string {
	w.t.Helper()
	var addr string
	ready := regexp.MustCompile(`msg="hook receiver ready" addr=(\S+)`)
	if !waitFor(time.Minute, func() bool {
		log, _ := os.ReadFile(filepath.Join(w.d, "y", "server.log"))
		if m := ready.FindSubmatch(log); m != nil {
			addr = string(m[1])
		}
		return addr != ""
	}) {
		w.t.Fatal("the server said no listener address")
	}
	return addr
}

// drop queues script for the yardmaster's pane, and returns the name its
// output is kept under.
func (w *chatWalk) drop(script string) string {
	w.t.Helper()
	w.n++
	name := filepath.Join(w.queue, fmt.Sprintf("%03d", w.n))
	w.write(name+".tmp", script+"\n")
	if err := os.Rename(name+".tmp", name+".sh"); err != nil {
		w.t.Fatal(err)
	}
	// A command run again while the walk waits for its effect is listed once.
	if entry := strings.ReplaceAll(script, "\n", `\n `); len(w.ran) == 0 || w.ran[len(w.ran)-1] != entry {
		w.ran = append(w.ran, entry)
		w.t.Logf("%4.0fs yardmaster runs %s", time.Since(w.began).Seconds(), strings.SplitN(script, "\n", 2)[0])
	}
	return name
}

// ym runs script as the yardmaster, from its own pane, and returns what it
// printed; a command that fails ends the walk.
func (w *chatWalk) ym(script string) string {
	w.t.Helper()
	name := w.drop(script)
	var status []byte
	ok := waitFor(2*time.Minute, func() bool {
		var err error
		status, err = os.ReadFile(name + ".status")
		return err == nil
	})
	out, _ := os.ReadFile(name + ".out")
	if !ok || strings.TrimSpace(string(status)) != "0" {
		w.t.Fatalf("yardmaster: %s: status %q\n%s", script, status, out)
	}
	return string(out)
}

// ymJSON is ym of a command that prints JSON, read into v.
func (w *chatWalk) ymJSON(v any, script string) {
	w.t.Helper()
	out := w.ym(script)
	if err := json.Unmarshal([]byte(out), v); err != nil {
		w.t.Fatalf("yardmaster: %s printed no JSON: %v\n%s", script, err, out)
	}
}

// newLoop runs restart, which restarts the yardmaster, and waits until the
// next session takes commands and the yard says it runs: a restart asked before
// that session's start began is taken as met by it. The daemon may end the old
// session before the command that restarts it has said its status, so it is not
// waited for.
func (w *chatWalk) newLoop(restart func()) {
	w.t.Helper()
	was, _ := os.ReadFile(filepath.Join(w.queue, "loop.pid"))
	restart()
	if !waitFor(2*time.Minute, func() bool {
		now, err := os.ReadFile(filepath.Join(w.queue, "loop.pid"))
		if err != nil || len(now) == 0 || string(now) == string(was) {
			return false
		}
		var shown struct{ Crew struct{ State string } }
		w.json(&shown, "--actor", "ada", "crew", "show", "yardmaster")
		return shown.Crew.State == "running"
	}) {
		w.t.Fatal("the yardmaster did not start again")
	}
}

// walkCard is a card as the person's device reads it.
type walkCard struct {
	ID, Bead, Title string
	Turn            int
	Held            *int
	Identity        *struct{ Source, Sender string }
	Secret          *struct{ Env []string }
	Fields          []struct{ Name string }
	Actions         []struct {
		Action  string
		Options []struct {
			Number int
			Label  string
		}
	}
}

// call is the device's call of method, with args, on the yard's listener.
func (w *chatWalk) call(method string, args map[string]any, v any) error {
	w.t.Helper()
	body, err := json.Marshal(args)
	if err != nil {
		w.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, "http://"+w.listen+"/user/call/"+method, strings.NewReader(string(body)))
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+w.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	var reply struct {
		Result json.RawMessage
		Error  *struct{ Message string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return fmt.Errorf("%s: HTTP %d: %w", method, resp.StatusCode, err)
	}
	if reply.Error != nil {
		return fmt.Errorf("%s: %s", method, reply.Error.Message)
	}
	if v == nil {
		return nil
	}
	return json.Unmarshal(reply.Result, v)
}

// openCards are the person's open cards.
func (w *chatWalk) openCards() []walkCard {
	w.t.Helper()
	var cards []walkCard
	if err := w.call("Cards", map[string]any{"user": "ada", "state": "open"}, &cards); err != nil {
		w.t.Fatal(err)
	}
	return cards
}

// card waits for the open card match names, which is read whole.
func (w *chatWalk) card(what string, match func(walkCard) bool) walkCard {
	w.t.Helper()
	var found walkCard
	var cards []walkCard
	if !waitFor(time.Minute, func() bool {
		cards = w.openCards()
		i := slices.IndexFunc(cards, match)
		if i >= 0 {
			found = cards[i]
		}
		return i >= 0
	}) {
		w.t.Fatalf("no card: %s; open are %+v", what, cards)
	}
	if err := w.call("GetCard", map[string]any{"id": found.ID}, &found); err != nil {
		w.t.Fatal(err)
	}
	return found
}

// answer gives a card the person's answer: the values a secret card asks for,
// and an approval of any other, which has no options to pick.
func (w *chatWalk) answer(c walkCard, chat *standin.Chat) {
	w.t.Helper()
	bead, seq, ok := strings.Cut(strings.TrimPrefix(c.ID, "ask:"), ":")
	if !ok {
		w.t.Fatalf("card id %q", c.ID)
	}
	var ask uint64
	if _, err := fmt.Sscan(seq, &ask); err != nil {
		w.t.Fatal(err)
	}
	args := map[string]any{"bead": bead, "ask": ask, "weighed": true}
	method, how := "ApproveAsk", "approved"
	if c.Secret != nil {
		// What SETUP.md has the person copy from Google's pages: the add-on's
		// service account email for the hook, and the app's key.
		email, key := chat.Key()
		copied := map[string]string{
			"GOOGLE_CHAT_SIGNING_SECRET": standin.ChatAddOnEmail,
			"GOOGLE_CHAT_CLIENT_EMAIL":   email,
			"GOOGLE_CHAT_PRIVATE_KEY":    key,
		}
		values := map[string]string{}
		for _, f := range c.Fields {
			if values[f.Name] = copied[f.Name]; values[f.Name] == "" {
				w.t.Fatalf("secret card %q asks for %s, which SETUP.md names nowhere", c.Title, f.Name)
			}
		}
		if len(values) == 0 {
			w.t.Fatalf("secret card %q asks for no value: %+v", c.Title, c)
		}
		args["values"] = values
		method, how = "GiveSecret", "gave "+strings.Join(c.Secret.Env, ", ")+" for"
	}
	if err := w.call(method, args, nil); err != nil {
		w.t.Fatalf("%s %q: %v", method, c.Title, err)
	}
	w.answered = append(w.answered, fmt.Sprintf("%s %q (%s)", how, c.Title, c.ID))
}

// pick answers a mapping card with the option whose label begins with name.
func (w *chatWalk) pick(c walkCard, name string) {
	w.t.Helper()
	var labels []string
	for _, a := range c.Actions {
		if a.Action != "pick" {
			continue
		}
		for _, o := range a.Options {
			labels = append(labels, o.Label)
			if strings.HasPrefix(strings.ToLower(o.Label), strings.ToLower(name)) {
				req := map[string]any{"id": c.ID, "action": "pick", "turn": c.Turn, "held": c.Held, "option": o.Number, "weighed": true}
				if err := w.call("ActCard", map[string]any{"req": req}, nil); err != nil {
					w.t.Fatalf("pick %q on %q: %v", o.Label, c.Title, err)
				}
				w.answered = append(w.answered, fmt.Sprintf("picked %q on %q (%s)", o.Label, c.Title, c.ID))
				return
			}
		}
	}
	w.t.Fatalf("card %q has no option %q: %q", c.Title, name, labels)
}

func (w *chatWalk) send(chat *standin.Chat, e standin.ChatEvent) standin.ChatSent {
	w.t.Helper()
	sent, err := chat.Send(context.Background(), w.address, e)
	if err != nil || sent.Status != http.StatusOK {
		w.t.Fatalf("Chat's event to %s: %d %s %v", w.address, sent.Status, sent.Answer, err)
	}
	return sent
}

// walkLine is a line of the yardmaster's inbox.
type walkLine struct {
	Seq  uint64
	Text string
}

// line waits for the yardmaster's inbox line of the message sent.
func (w *chatWalk) line(sent standin.ChatSent) walkLine {
	w.t.Helper()
	var inbox struct {
		Events []struct {
			Seq  uint64
			Data struct {
				Message string
				Text    string
			}
		}
	}
	var found walkLine
	var raw string
	if !waitFor(time.Minute, func() bool {
		raw = w.ym("yardr inbox --json")
		if json.Unmarshal([]byte(raw), &inbox) != nil {
			return false
		}
		for _, l := range inbox.Events {
			if l.Data.Message == sent.Message {
				found = walkLine{l.Seq, l.Data.Text}
			}
		}
		return found.Seq != 0
	}) {
		w.t.Fatalf("no inbox line for %s:\n%s", sent.Message, raw)
	}
	return found
}

// reply is the yardmaster's answer to the message sent, which the stand-in is
// to see posted in the message's thread.
func (w *chatWalk) reply(chat *standin.Chat, sent standin.ChatSent, words string) {
	w.t.Helper()
	line := w.line(sent)
	w.ym(fmt.Sprintf("yardr reply %d - <<'REPLY'\n%s\nREPLY", line.Seq, words))
	if !slices.ContainsFunc(chat.Posted(), func(m standin.ChatMessage) bool { return m.Thread == sent.Thread && m.Text == words }) {
		w.t.Fatalf("no create in %s: %+v", sent.Thread, chat.Posted())
	}
}
