package hooks_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/hooks"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// The slack pack held to the design (docs/design/2026-10-17-yardr-pcxd-
// slack.md, sections 3.1 and 3.6): the envelopes its normalize prints for
// the Events API bodies recorded under testdata, and what its thread
// commands post to the stand-in and answer. The fixtures are the events
// the setup subscribes to in its step 6 (an app_mention in a channel, an
// app_mention in a group direct message, a one-to-one direct message, a
// threaded reply among those, the bot's own message where Slack sends
// one — with its user, and with only its bot id — a message with no
// plain text) and what message.im carries beside new messages: an edit,
// pinned as ignored, since an edit in a direct message reaches the yard
// and must match no subscription. There is no fixture for an unmentioned
// channel message or an unmentioned group message, since no subscription
// brings either to the yard in a first version, and none pins room
// group, which no event can supply.

// slackParse is the pack's declaration as the yard would read it.
func slackParse(t *testing.T) (*source.Declaration, string, string) {
	t.Helper()
	dir := filepath.Join("..", "..", "packs", "slack")
	text, err := os.ReadFile(filepath.Join(dir, "slack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := source.Parse(filepath.Join(dir, "slack.yaml"), text)
	if err != nil {
		t.Fatal(err)
	}
	return d, dir, string(text)
}

// slackDecl is the pack's declared source with its command files copied
// as yardr source add copies them, and the home they were copied under.
// The commands are written in jq (and curl for thread), so without it the
// tests that run them skip.
func slackDecl(t *testing.T) (hooks.Declared, string) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed, and the pack's commands are written in it")
	}
	d, dir, _ := slackParse(t)
	home := t.TempDir()
	if err := d.CopyCommandFiles(dir, home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", d.Name))
	return hooks.Declared{D: d, Home: home}, home
}

// The pack declares what section 3.1 says: the bot token as a Bearer
// header, the whoami check call with its select and the post call, a hook
// verified over v0:{timestamp}:{body} with the url_verification challenge
// answered after verification, the channel, team, sender and room keys,
// hearing by identity on the sender field, and thread commands to answer
// in the thread and to fetch the files a message carried. No notify key: a
// first version cannot tell through Slack, and no thread.files: a reply
// sends no files.
func TestSlackPackDeclaration(t *testing.T) {
	d, _, _ := slackParse(t)
	if d.Name != "slack" {
		t.Fatalf("name = %q", d.Name)
	}
	if d.Base != "https://slack.com/api" {
		t.Errorf("base = %q", d.Base)
	}
	if c := d.Credential; c == nil || c.Env != "SLACK_BOT_TOKEN" || c.Header != "Authorization: Bearer {credential}" {
		t.Fatalf("credential = %+v", d.Credential)
	}
	whoami, ok := d.Call("whoami")
	if !ok || whoami.Kind != source.Read || whoami.Request.Line() != "POST /auth.test" || len(whoami.Params) != 0 {
		t.Fatalf("whoami call = %+v", whoami)
	}
	if !reflect.DeepEqual(whoami.Answer.Select, []string{"user_id", "team_id", "bot_id"}) {
		t.Fatalf("whoami select = %q", whoami.Answer.Select)
	}
	if d.Check != "whoami" {
		t.Fatalf("check = %q, want whoami", d.Check)
	}
	post, ok := d.Call("post")
	if !ok || post.Kind != source.Update || post.Request.Line() != "POST /chat.postMessage" {
		t.Fatalf("post call = %+v", post)
	}
	if len(d.Calls) != 2 {
		t.Fatalf("calls = %d, want whoami and post", len(d.Calls))
	}
	h := d.Hook
	if h == nil {
		t.Fatal("the pack declares no hook key")
	}
	v := h.Verify
	if v.Scheme != source.HookScheme || v.Signed != "v0:{timestamp}:{body}" ||
		v.Signature.Header != "X-Slack-Signature" || v.Signature.Prefix != "v0=" ||
		v.Delivery.Body != "event_id" || v.Delivery.Header != "" ||
		v.Timestamp.Header != "X-Slack-Request-Timestamp" || v.Timestamp.Unit != "s" || v.Timestamp.Window != "5m" {
		t.Errorf("verify = %+v", v)
	}
	if h.Bodies != source.BodiesRepeat {
		t.Errorf("bodies = %q, want repeat", h.Bodies)
	}
	if c := h.Challenge; c == nil || c.Body != "type" || c.Value != "url_verification" || c.Answer != "challenge" {
		t.Errorf("challenge = %+v", h.Challenge)
	}
	if strings.Join(h.Normalize, " ") != "slack/normalize" {
		t.Errorf("normalize = %q", h.Normalize)
	}
	if strings.Join(h.Keys, ",") != "channel,team,sender,room" {
		t.Errorf("keys = %q, want channel,team,sender,room", h.Keys)
	}
	th := d.Thread
	if th == nil {
		t.Fatal("the pack declares no thread key")
	}
	if strings.Join(th.Reply, " ") != "slack/thread reply" || strings.Join(th.Posted, " ") != "slack/thread posted" ||
		strings.Join(th.Read, " ") != "slack/thread read" || strings.Join(th.File, " ") != "slack/thread file" {
		t.Errorf("thread = reply %q posted %q read %q file %q", th.Reply, th.Posted, th.Read, th.File)
	}
	if th.Files {
		t.Error("the pack declares thread.files: a reply with files is not built, and the reply command sends none")
	}
	if len(th.Open) > 0 || len(th.Opened) > 0 || len(th.State) > 0 || th.Place != "" || len(th.States) > 0 || d.Link != nil {
		t.Error("the pack declares an open, state or link key: a thread is answered in, nothing else")
	}
	if d.Notify != nil {
		t.Errorf("the pack declares a notify key: a first version cannot tell through Slack: %+v", d.Notify)
	}
	if h := d.Hear; h == nil || h.Field != "sender" || h.By != source.HearByIdentity || h.Address.Env != "" || h.From != "" {
		t.Errorf("hear = %+v, want field sender by identity", d.Hear)
	}
}

// The envelopes of sections 3.1 and 3.6: every event the setup
// subscribes to becomes type message in the thread of <channel>:<parent
// ts>, with the mentions as member ids and the channel, team, sender and
// room fields. The group mention reads room channel like a channel
// mention: no mark in an app_mention reliably tells a group from a
// channel. The threaded reply carries its thread's parent, the bot's own
// message names the bot as actor — by its user where Slack sends one,
// by its bot id alone where the echo carries no user — and the message
// with no plain text is noted as a file and names its files as refs, one
// each by Slack's file id with the name, the kind its mimetype says and the
// size the event gave: a caption stays the text beside them.
func TestSlackPackNormalize(t *testing.T) {
	ad, _ := slackDecl(t)
	may := append(append([]string{}, store.WhereKeys...), ad.D.Hook.Keys...)
	msg := func(actor, thread, message, parent, text string, mentions []string, fields map[string][]string) hooks.Envelope {
		return hooks.Envelope{Source: "slack", Type: "message", Action: "create",
			Actor: hooks.Party{ID: actor}, Thread: hooks.Thread{ID: thread},
			Mentions: mentions, Text: text, Message: message, Parent: parent, Fields: fields}
	}
	withFiles := func(e hooks.Envelope, files ...hooks.FileRef) hooks.Envelope {
		e.Files = files
		return e
	}
	for _, tc := range []struct {
		name string
		want hooks.Envelope
	}{
		{"slack_app_mention_channel.json", msg("U012AB3CD", "C012AB3CD:1729156800.000100",
			"1729156800.000100", "1729156800.000100", "<@U999BOT99> can the shed land on Monday?", []string{"U999BOT99"},
			map[string][]string{"channel": {"C012AB3CD"}, "team": {"T012AB3CD"}, "sender": {"U012AB3CD"}, "room": {"channel"}})},
		{"slack_app_mention_group.json", msg("U034EF56G", "G098MN456:1729156850.000150",
			"1729156850.000150", "1729156850.000150", "<@U999BOT99> and <@U012AB3CD>, standup in five? <@U999BOT99>",
			[]string{"U999BOT99", "U012AB3CD"},
			map[string][]string{"channel": {"G098MN456"}, "team": {"T012AB3CD"}, "sender": {"U034EF56G"}, "room": {"channel"}})},
		{"slack_message_dm.json", msg("U012AB3CD", "D012AB3CD:1729156900.000200",
			"1729156900.000200", "1729156900.000200", "morning — did the shed land?", []string{},
			map[string][]string{"channel": {"D012AB3CD"}, "team": {"T012AB3CD"}, "sender": {"U012AB3CD"}, "room": {"dm"}})},
		{"slack_app_mention_thread.json", msg("U078GH90J", "C012AB3CD:1729156800.000100",
			"1729157000.000300", "1729156800.000100", "<@U999BOT99> yes, and loop in <#C012AB3CD|general>?", []string{"U999BOT99"},
			map[string][]string{"channel": {"C012AB3CD"}, "team": {"T012AB3CD"}, "sender": {"U078GH90J"}, "room": {"channel"}})},
		{"slack_bot_own_message.json", msg("U999BOT99", "D012AB3CD:1729157100.000400",
			"1729157100.000400", "1729157100.000400", "Noted; I will post here when it lands.", []string{},
			map[string][]string{"channel": {"D012AB3CD"}, "team": {"T012AB3CD"}, "sender": {"U999BOT99"}, "room": {"dm"}})},
		{"slack_bot_own_message_bot_id_only.json", msg("B012AB3CD", "D012AB3CD:1729157100.000400",
			"1729157100.000400", "1729157100.000400", "Noted; I will post here when it lands.", []string{},
			map[string][]string{"channel": {"D012AB3CD"}, "team": {"T012AB3CD"}, "sender": {"B012AB3CD"}, "room": {"dm"}})},
		{"slack_message_file.json", withFiles(msg("U012AB3CD", "D012AB3CD:1729157200.000500",
			"1729157200.000500", "1729157200.000500", "[file]", []string{},
			map[string][]string{"channel": {"D012AB3CD"}, "team": {"T012AB3CD"}, "sender": {"U012AB3CD"}, "room": {"dm"}}),
			hooks.FileRef{ID: "F012AB3CD", Name: "shed.png", Type: "photo"})},
		{"slack_message_file_pdf.json", withFiles(msg("U012AB3CD", "D012AB3CD:1729157300.000600",
			"1729157300.000600", "1729157300.000600", "the plans, for Monday", []string{},
			map[string][]string{"channel": {"D012AB3CD"}, "team": {"T012AB3CD"}, "sender": {"U012AB3CD"}, "room": {"dm"}}),
			hooks.FileRef{ID: "F034EF56G", Name: "shed-plans.pdf", Type: "document", Size: 123456})},
	} {
		got, err := ad.Normalize(nil, fixture(t, tc.name))
		if err != nil {
			t.Errorf("%s: normalize: %v", tc.name, err)
			continue
		}
		if !reflect.DeepEqual(got, &tc.want) {
			wantRaw, _ := json.MarshalIndent(tc.want, "", "  ")
			gotRaw, _ := json.MarshalIndent(got, "", "  ")
			t.Errorf("%s:\n got %s\nwant %s", tc.name, gotRaw, wantRaw)
		}
		for k := range got.Fields {
			found := false
			for _, k2 := range may {
				found = found || k == k2
			}
			if !found {
				t.Errorf("%s: field %q is in neither hook.keys nor store.WhereKeys", tc.name, k)
			}
		}
		// room has no group word: a message is in a one-to-one direct
		// message or it is not.
		if room := got.Fields["room"]; !reflect.DeepEqual(room, []string{"dm"}) && !reflect.DeepEqual(room, []string{"channel"}) {
			t.Errorf("%s: room = %q, want dm or channel", tc.name, room)
		}
	}
}

// What else a subscribed event carries: a label after a mention is not
// part of the id, channel and link references mention nobody, an
// app_mention in a D channel with no channel_type is a direct message by
// its first letter, and a message with no plain text and no files is
// noted as a message. An event the yard never subscribes to is answered
// as type event and matches no subscription, as an edit or a delete in
// a direct message is: both arrive through message.im, carrying no
// top-level user or text, and are ignored rather than delivered. A message's
// files are named as refs, each item with a string id one: its kind by its
// mimetype, its size only where Slack gave a number, and an item with no id
// skipped, so that a message of no other item leaves no files and keeps the
// note of its text.
func TestSlackPackNormalizeNotes(t *testing.T) {
	ad, _ := slackDecl(t)
	event := func(ev string) []byte {
		return []byte(`{"type":"event_callback","team_id":"T012AB3CD","event_id":"Ev9","event":` + ev + `}`)
	}
	long := strings.Repeat("word ", 200) // 1000 characters, collapsed and cut
	for _, tc := range []struct {
		name         string
		body         []byte
		wantType     string
		wantText     string
		wantMentions []string
		wantRoom     string
		wantThread   string
	}{
		{"a label is not the id", event(`{"type":"app_mention","user":"U012AB3CD","text":"<@U999BOT99|yardr> ship it","ts":"1729156800.000100","channel":"C012AB3CD"}`),
			"message", "<@U999BOT99|yardr> ship it", []string{"U999BOT99"}, "channel", "C012AB3CD:1729156800.000100"},
		{"channel and link references mention nobody", event(`{"type":"app_mention","user":"U012AB3CD","text":"see <#C012AB3CD|general> and <https://example.com|here>","ts":"1729156800.000100","channel":"C012AB3CD"}`),
			"message", "see <#C012AB3CD|general> and <https://example.com|here>", []string{}, "channel", "C012AB3CD:1729156800.000100"},
		{"a D channel with no channel_type is a dm", event(`{"type":"app_mention","user":"U012AB3CD","text":"<@U999BOT99> hi","ts":"1729156800.000100","channel":"D012AB3CD"}`),
			"message", "<@U999BOT99> hi", []string{"U999BOT99"}, "dm", "D012AB3CD:1729156800.000100"},
		{"empty text without files", event(`{"type":"message","channel_type":"im","user":"U012AB3CD","text":"","ts":"1729156800.000100","channel":"D012AB3CD"}`),
			"message", "[message]", []string{}, "dm", "D012AB3CD:1729156800.000100"},
		{"long text is cut", event(`{"type":"message","channel_type":"im","user":"U012AB3CD","text":"` + long + `","ts":"1729156800.000100","channel":"D012AB3CD"}`),
			"message", "", []string{}, "dm", "D012AB3CD:1729156800.000100"}, // want computed below
		{"an event never subscribed to", event(`{"type":"channel_created","channel":{"id":"C099NEWCH","name":"new"}}`),
			"event", "", []string{}, "", ""},
		{"an edit in a direct message", fixture(t, "slack_message_changed.json"),
			"event", "", []string{}, "", ""},
		{"a delete in a direct message", event(`{"type":"message","subtype":"message_deleted","hidden":true,"channel":"D012AB3CD","channel_type":"im","ts":"1729156960.000260","deleted_ts":"1729156900.000200","previous_message":{"type":"message","user":"U012AB3CD","text":"morning — did the shed land?","ts":"1729156900.000200"}}`),
			"event", "", []string{}, "", ""},
	} {
		got, err := ad.Normalize(nil, tc.body)
		if err != nil {
			t.Errorf("%s: normalize: %v", tc.name, err)
			continue
		}
		wantText := tc.wantText
		if tc.name == "long text is cut" {
			// Whitespace collapsed, then at most 500 runes.
			wantText = strings.TrimRight(long, " ")[:499] + "…"
		}
		if got.Type != tc.wantType || got.Text != wantText || !reflect.DeepEqual(got.Mentions, tc.wantMentions) {
			t.Errorf("%s: type %q text %q mentions %q, want %q %q %q",
				tc.name, got.Type, got.Text, got.Mentions, tc.wantType, wantText, tc.wantMentions)
		}
		if tc.wantRoom == "" {
			if len(got.Fields) != 0 {
				t.Errorf("%s: fields = %v, want none", tc.name, got.Fields)
			}
			continue
		}
		if !reflect.DeepEqual(got.Fields["room"], []string{tc.wantRoom}) {
			t.Errorf("%s: room = %q, want %q", tc.name, got.Fields["room"], tc.wantRoom)
		}
		if got.Thread.ID != tc.wantThread {
			t.Errorf("%s: thread = %q, want %q", tc.name, got.Thread.ID, tc.wantThread)
		}
	}
	withFiles := func(items string) []byte {
		return event(`{"type":"message","channel_type":"im","user":"U012AB3CD","text":"","ts":"1729156800.000100","channel":"D012AB3CD","files":` + items + `}`)
	}
	for _, tc := range []struct {
		name string
		body []byte
		want []hooks.FileRef
	}{
		{"a video, an audio and a document by their mimetypes",
			withFiles(`[{"id":"F1","name":"clip.mp4","mimetype":"video/mp4","size":9},{"id":"F2","name":"memo.m4a","mimetype":"audio/mp4"},{"id":"F3","name":"notes.txt","mimetype":"text/plain","size":4}]`),
			[]hooks.FileRef{{ID: "F1", Name: "clip.mp4", Type: "video", Size: 9}, {ID: "F2", Name: "memo.m4a", Type: "audio"}, {ID: "F3", Name: "notes.txt", Type: "document", Size: 4}}},
		{"no mimetype is a document",
			withFiles(`[{"id":"F4"}]`), []hooks.FileRef{{ID: "F4", Type: "document"}}},
		{"a size that is no number is left out",
			withFiles(`[{"id":"F5","name":"a.png","mimetype":"image/png","size":"7"}]`), []hooks.FileRef{{ID: "F5", Name: "a.png", Type: "photo"}}},
		{"an item with no string id is skipped",
			withFiles(`[{"name":"x.png","mimetype":"image/png"},{"id":7},{"id":""},null,"F8",{"id":"F6","mimetype":"image/gif"}]`), []hooks.FileRef{{ID: "F6", Type: "photo"}}},
		{"items with no id leave no files", withFiles(`[{"name":"x.png"}]`), nil},
		{"files that are no list leave no files", withFiles(`"x"`), nil},
	} {
		got, err := ad.Normalize(nil, tc.body)
		if err != nil {
			t.Errorf("%s: normalize: %v", tc.name, err)
			continue
		}
		if got.Type != "message" || got.Text != "[file]" || !reflect.DeepEqual(got.Files, tc.want) {
			t.Errorf("%s: type %q text %q files %+v, want message [file] %+v", tc.name, got.Type, got.Text, got.Files, tc.want)
		}
	}
}

// A normalize that exits non-zero is logged with its stderr and answered
// 400, which the service retries. So the script answers an envelope for
// every body and never prints any of it: on success it prints nothing to
// stderr at all, and its one error names no part of the body.
func TestSlackPackNormalizeNeverPrintsBody(t *testing.T) {
	ad, home := slackDecl(t)
	prog := filepath.Join(home, "sources", ad.D.Name, ad.D.Hook.Normalize[0])
	run := func(body []byte) (string, string, int) {
		t.Helper()
		in, err := json.Marshal(map[string]any{"headers": map[string]any{}, "body": json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(prog)
		cmd.Stdin = bytes.NewReader(in)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err = cmd.Run()
		code := 0
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				code = exit.ExitCode()
			} else {
				t.Fatal(err)
			}
		}
		return stdout.String(), stderr.String(), code
	}
	bodies := map[string][]byte{}
	for _, name := range []string{
		"slack_app_mention_channel.json", "slack_app_mention_group.json", "slack_message_dm.json",
		"slack_app_mention_thread.json", "slack_bot_own_message.json", "slack_bot_own_message_bot_id_only.json",
		"slack_message_file.json", "slack_message_file_pdf.json", "slack_message_changed.json",
	} {
		bodies[name] = fixture(t, name)
	}
	const marker = "MARKER-q2jq-never-printed"
	bodies["stranger text"] = []byte(`{"type":"event_callback","team_id":"T1","event_id":"Ev9","event":{"type":"app_mention","user":"U9","text":"` + marker + `","ts":"1.0","channel":"C9"}}`)
	for name, body := range bodies {
		stdout, stderr, code := run(body)
		if code != 0 {
			t.Errorf("%s: exit %d, stderr %q", name, code, stderr)
			continue
		}
		if stderr != "" {
			t.Errorf("%s: stderr = %q, want nothing", name, stderr)
		}
		var e hooks.Envelope
		if err := json.Unmarshal([]byte(stdout), &e); err != nil || e.Type == "" {
			t.Errorf("%s: stdout is no envelope: %q, %v", name, stdout, err)
		}
	}
	// What is no event is refused with one fixed line, holding none of it.
	stdout, stderr, code := run([]byte(`"` + marker + `"`))
	if code == 0 {
		t.Fatalf("a body that is no event exited 0: %q", stdout)
	}
	if !strings.Contains(stderr, "slack event is not an object") {
		t.Errorf("stderr = %q, want the one fixed line", stderr)
	}
	if strings.Contains(stderr, marker) {
		t.Errorf("stderr carries the body's text: %q", stderr)
	}
}

// slackSign is Slack's signature: the hex HMAC-SHA256 with the signing
// secret over the literal basestring v0:<timestamp>:<raw body>.
func slackSign(secret, ts string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("v0:" + ts + ":"))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// The hook is verified over the timestamp and the body together, past the
// v0= prefix, and a request more than five minutes from the receiver's
// clock is refused. A retry repeats the event's own id however it
// re-serializes the body, and bodies otherwise repeat.
func TestSlackPackVerify(t *testing.T) {
	d, _, _ := slackParse(t)
	ad := hooks.Declared{D: d}
	body := fixture(t, "slack_app_mention_channel.json")
	now := time.Now()
	verify := func(body []byte, ts, sig string) (string, error) {
		req := httptest.NewRequest(http.MethodPost, "/hooks/slack", bytes.NewReader(body))
		if ts != "" {
			req.Header.Set("X-Slack-Request-Timestamp", ts)
		}
		if sig != "" {
			req.Header.Set("X-Slack-Signature", sig)
		}
		return ad.Verify(req, body, []byte("s3cret"), now)
	}
	sec := strconv.FormatInt(now.Unix(), 10)
	if id, err := verify(body, sec, "v0="+slackSign("s3cret", sec, body)); err != nil || id != "Ev012AB3CD01" {
		t.Fatalf("accept: id %q, err %v", id, err)
	}
	stale := strconv.FormatInt(now.Add(-6*time.Minute).Unix(), 10)
	for _, tc := range []struct {
		name string
		ts   string
		sig  string
	}{
		{"a signature over the body alone", sec, "v0=" + sign("s3cret", body)},
		{"a bad signature", sec, "v0=" + strings.Repeat("0", 64)},
		{"a stale timestamp", stale, "v0=" + slackSign("s3cret", stale, body)},
		{"a missing signature", sec, ""},
		{"a missing timestamp", "", "v0=" + slackSign("s3cret", sec, body)},
	} {
		if _, err := verify(body, tc.ts, tc.sig); !errors.Is(err, hooks.ErrUnauthorized) {
			t.Errorf("%s: err = %v, want unauthorized", tc.name, err)
		}
	}
	// The same event re-serialized: other bytes, the same id.
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	reserialized, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(reserialized, body) {
		t.Fatal("re-serializing left the bytes alone: the retry below proves nothing")
	}
	if id, err := verify(reserialized, sec, "v0="+slackSign("s3cret", sec, reserialized)); err != nil || id != "Ev012AB3CD01" {
		t.Fatalf("re-serialized retry: id %q, err %v", id, err)
	}
	if ad.Bodies() != hooks.BodiesRepeat {
		t.Errorf("bodies = %v, want repeat", ad.Bodies())
	}
}

// slackThread is one message the stand-in's conversations.replies serves:
// its ts, its thread's parent ts ("" for the thread's first message,
// which carries no thread_ts of its own), its sender and its text.
type slackThread struct {
	ts, parent, user, text string
}

// slackRead is one conversations.replies call as the stand-in received it:
// its HTTP method, the media type of its body, its query string and the
// form its body held.
type slackRead struct {
	method, mediaType, query string
	form                     url.Values
}

// Answering in the thread: thread.reply posts chat.postMessage, as a JSON
// body, to the thread's channel with its thread_ts and answers the posted
// ts, for a channel, a group-direct-message and a one-to-one
// direct-message thread alike. thread.read follows conversations.replies
// across two pages — the first answer's has_more with a next_cursor, the
// second completing the thread — and maps the concatenated messages oldest
// first, for all three kinds alike; a --to naming a message that stands
// only on the second page is found there. conversations.replies is a read
// method, which takes its arguments form-encoded: the stand-in finds the
// channel, the parent ts and the cursor in a form POST alone and answers
// invalid_arguments to anything else, a JSON body included, as the service
// did when the script sent one. Where Slack refuses the read the script
// surfaces its reason, never an empty thread. Posted answers what there
// is to find, nothing. The stand-in stands in for the service; nothing
// here reaches it.
func TestSlackPackThread(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed, and the pack's thread command calls the service with it")
	}
	ad, _ := slackDecl(t)
	threads := map[string][]slackThread{
		"C012AB3CD": {
			{"1729156800.000100", "", "U012AB3CD", "can the shed land on Monday?"},
			{"1729156900.000200", "1729156800.000100", "U999BOT99", "on it"},
			{"1729157000.000300", "1729156800.000100", "U078GH90J", "and the gate?"},
		},
		"G098MN456": {
			{"1729156810.000110", "", "U034EF56G", "standup in five?"},
			{"1729156910.000210", "1729156810.000110", "U999BOT99", "noted"},
			{"1729157010.000310", "1729156810.000110", "U012AB3CD", "bring the numbers"},
		},
		"D012AB3CD": {
			{"1729156820.000120", "", "U012AB3CD", "morning"},
			{"1729156920.000220", "1729156820.000120", "U999BOT99", "morning — did the shed land?"},
			{"1729157020.000320", "1729156820.000120", "U012AB3CD", "it did"},
		},
	}
	var posts []map[string]any
	var reads []slackRead
	var auth string
	// A cursor as Slack's are: base64, padded, and with characters a form
	// must encode, so that one sent as it stands would arrive changed.
	cursorOf := func(channel string) string { return "dGVhbTp+/" + channel + "==" }
	mediaType := func(r *http.Request) string {
		m, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		return m
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "chat.postMessage":
			// A reply is a write, which the script sends as the JSON body it
			// builds with jq.
			if m := mediaType(r); m != "application/json" {
				t.Errorf("chat.postMessage was sent as %q, want application/json", m)
			}
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			auth = r.Header.Get("Authorization")
			posts = append(posts, body)
			if body["text"] == "refuse this" {
				_, _ = io.WriteString(w, `{"ok":false,"error":"channel_not_found"}`)
				return
			}
			_, _ = io.WriteString(w, `{"ok":true,"ts":"1729157300.000900"}`)
		case "conversations.replies":
			form, _ := url.ParseQuery(string(raw))
			reads = append(reads, slackRead{r.Method, mediaType(r), r.URL.RawQuery, form})
			channel := form.Get("channel")
			if mediaType(r) != "application/x-www-form-urlencoded" || channel == "" || form.Get("ts") == "" {
				_, _ = io.WriteString(w, `{"ok":false,"error":"invalid_arguments"}`)
				return
			}
			switch channel {
			case "C000NOPE":
				_, _ = io.WriteString(w, `{"ok":false,"error":"not_in_channel"}`)
				return
			case "G000SCOPE":
				_, _ = io.WriteString(w, `{"ok":false,"error":"missing_scope"}`)
				return
			}
			msgs, ok := threads[channel]
			if !ok {
				_, _ = io.WriteString(w, `{"ok":false,"error":"channel_not_found"}`)
				return
			}
			if form.Get("ts") != msgs[0].ts {
				_, _ = io.WriteString(w, `{"ok":false,"error":"thread_not_found"}`)
				return
			}
			// Two pages: the parent and its first reply, then the rest.
			// The first answer carries has_more with a next_cursor, the
			// second completes the thread.
			page := msgs[:2]
			more := true
			if cursor := form.Get("cursor"); cursor != "" {
				if cursor != cursorOf(channel) {
					t.Errorf("conversations.replies was sent cursor %q, want %q", cursor, cursorOf(channel))
				}
				page, more = msgs[2:], false
			}
			out := map[string]any{"ok": true, "has_more": more, "messages": []map[string]any{}}
			if more {
				out["response_metadata"] = map[string]any{"next_cursor": cursorOf(channel)}
			}
			for _, m := range page {
				msg := map[string]any{"type": "message", "user": m.user, "text": m.text, "ts": m.ts}
				if m.parent != "" {
					msg["thread_ts"] = m.parent
				}
				out["messages"] = append(out["messages"].([]map[string]any), msg)
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"ok":false,"error":"unknown_method"}`)
		}
	}))
	defer srv.Close()
	ad.D.Base = srv.URL
	ctx := context.Background()
	const cred = "xoxb-test-token"
	env := func(channel string) hooks.Envelope {
		return hooks.Envelope{Source: "slack", Type: "message", Thread: hooks.Thread{ID: channel + ":" + threads[channel][0].ts}}
	}
	want := func(channel string) []hooks.Message {
		var out []hooks.Message
		for _, m := range threads[channel] {
			sec, _ := strconv.ParseInt(strings.SplitN(m.ts, ".", 2)[0], 10, 64)
			parent := m.parent
			if parent == "" {
				parent = m.ts
			}
			out = append(out, hooks.Message{ID: m.ts, Parent: parent,
				Author: hooks.Party{ID: m.user}, At: time.Unix(sec, 0).UTC(), Body: m.text})
		}
		return out
	}
	for _, channel := range []string{"C012AB3CD", "G098MN456", "D012AB3CD"} {
		m, err := ad.Reply(ctx, env(channel), "", "the shed lands Monday", "key-"+channel, cred)
		if err != nil {
			t.Fatal(err)
		}
		if m.ID != "1729157300.000900" || m.Body != "the shed lands Monday" {
			t.Fatalf("%s: reply = %+v", channel, m)
		}
	}
	if auth != "Bearer "+cred {
		t.Errorf("the service was called with Authorization %q", auth)
	}
	for i, channel := range []string{"C012AB3CD", "G098MN456", "D012AB3CD"} {
		if !reflect.DeepEqual(posts[i], map[string]any{"channel": channel, "text": "the shed lands Monday", "thread_ts": threads[channel][0].ts}) {
			t.Errorf("%s: the service was sent %v", channel, posts[i])
		}
	}
	for _, channel := range []string{"C012AB3CD", "G098MN456", "D012AB3CD"} {
		before := len(reads)
		ms, err := ad.Thread(ctx, env(channel), cred)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(ms, want(channel)) {
			wantRaw, _ := json.MarshalIndent(want(channel), "", "  ")
			gotRaw, _ := json.MarshalIndent(ms, "", "  ")
			t.Errorf("%s:\n got %s\nwant %s", channel, gotRaw, wantRaw)
		}
		got := reads[before:]
		if len(got) != 2 {
			t.Fatalf("%s: the thread was read in %d calls, want 2", channel, len(got))
		}
		// Each read is a form-encoded POST with its arguments in the body
		// alone and nothing else in it: the channel and the parent ts, and
		// from the second read on the cursor, never one on the first.
		parent := threads[channel][0].ts
		for i, form := range []url.Values{
			{"channel": {channel}, "ts": {parent}},
			{"channel": {channel}, "ts": {parent}, "cursor": {cursorOf(channel)}},
		} {
			if g := got[i]; g.method != http.MethodPost || g.mediaType != "application/x-www-form-urlencoded" ||
				g.query != "" || !reflect.DeepEqual(g.form, form) {
				t.Errorf("%s: read %d was sent as %s %s with query %q and form %v, want a form-encoded POST of %v alone",
					channel, i+1, g.method, g.mediaType, g.query, g.form, form)
			}
		}
	}
	// A --to naming a message that stands only on the second page is
	// found there: without the cursor the read would end at the first
	// page and the reply would be refused as not on the thread.
	target := threads["C012AB3CD"][2].ts
	m, err := ad.Reply(ctx, env("C012AB3CD"), target, "the gate too", "key-to", cred)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "1729157300.000900" {
		t.Fatalf("reply --to: %+v", m)
	}
	if last := posts[len(posts)-1]; last["thread_ts"] != threads["C012AB3CD"][0].ts {
		t.Errorf("reply --to was sent %v", last)
	}
	if found, err := ad.Posted(ctx, env("C012AB3CD"), "key-1", cred); err != nil || found != nil {
		t.Fatalf("posted: %+v, %v", found, err)
	}
	// Where Slack refuses the read, its reason surfaces: the thread is
	// not read as empty.
	bad := hooks.Envelope{Source: "slack", Type: "message", Thread: hooks.Thread{ID: "C000NOPE:1729156800.000100"}}
	if _, err := ad.Thread(ctx, bad, cred); err == nil || !strings.Contains(err.Error(), "not_in_channel") {
		t.Errorf("a bot no longer in the conversation: %v", err)
	}
	scoped := hooks.Envelope{Source: "slack", Type: "message", Thread: hooks.Thread{ID: "G000SCOPE:1729156810.000110"}}
	if _, err := ad.Thread(ctx, scoped, cred); err == nil || !strings.Contains(err.Error(), "missing_scope") {
		t.Errorf("a token missing the history scope: %v", err)
	}
	if _, err := ad.Reply(ctx, env("C012AB3CD"), "", "refuse this", "key-bad", cred); err == nil || !strings.Contains(err.Error(), "channel_not_found") {
		t.Errorf("a refused post: %v", err)
	}
	if _, err := ad.Reply(ctx, env("C012AB3CD"), "", "hello?", "key-nocred", ""); err == nil || !strings.Contains(err.Error(), "SLACK_BOT_TOKEN") {
		t.Errorf("a reply with no credential: %v", err)
	}
}

// The bot's token is sent as an Authorization header, and an argument of
// a running command can be read by every process on the machine: curl is
// handed the header on its stdin, never as an argument, for a file's fetch
// as for a reply and a read. The stand-in curl here records its arguments
// and runs the real one (slackCurl).
func TestSlackPackThreadKeepsTheTokenOutOfArguments(t *testing.T) {
	ad, _ := slackDecl(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "chat.postMessage":
			_, _ = io.WriteString(w, `{"ok":true,"ts":"1729157300.000900"}`)
		case "conversations.replies":
			_, _ = io.WriteString(w, `{"ok":true,"has_more":false,"messages":[]}`)
		case "files.info":
			_, _ = io.WriteString(w, `{"ok":true,"file":{"size":3,"url_private_download":"https://files.slack.com/files-pri/T012AB3CD-F012AB3CD/download/shed.png"}}`)
		case "files-pri/T012AB3CD-F012AB3CD/download/shed.png":
			_, _ = io.WriteString(w, "abc")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	ad.D.Base = srv.URL
	args := slackCurl(t, srv.URL)
	const cred = "xoxb-MARKER-q2jq-token"
	env := hooks.Envelope{Source: "slack", Type: "message", Thread: hooks.Thread{ID: "C012AB3CD:1729156800.000100"}}
	if _, err := ad.Reply(context.Background(), env, "", "hello", "key-1", cred); err != nil {
		t.Fatal(err)
	}
	if _, err := ad.Thread(context.Background(), env, cred); err != nil {
		t.Fatal(err)
	}
	if data, err := ad.File(context.Background(), hooks.FileRef{ID: "F012AB3CD", Name: "shed.png"}, t.TempDir(), 10, cred); err != nil || string(data) != "abc" {
		t.Fatalf("file: %q, %v", data, err)
	}
	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("the stand-in curl was not run: %v", err)
	}
	if strings.Contains(string(got), "MARKER-q2jq-token") {
		t.Error("the bot's token was an argument of curl")
	}
}

// slackCurl puts a curl ahead of the real one on PATH for the test. It
// records the arguments it is given, one a line, in the file it returns,
// and runs the real one with an address on files.slack.com sent to the
// stand-in file host instead: the file command fetches from that host
// alone, which no test can serve under its name. An address on any other
// host but the stand-in's is refused, so that a test never reaches the
// network.
func slackCurl(t *testing.T, filesHost string) string {
	t.Helper()
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl is not installed, and the pack's thread command calls the service with it")
	}
	bin := t.TempDir()
	args := filepath.Join(bin, "args")
	shim := `#!/bin/sh
printf '%s\n' "$@" >>'` + args + `'
n=$#
while [ "$n" -gt 0 ]; do
  a=$1
  shift
  n=$((n - 1))
  case $a in
  https://files.slack.com/*) a='` + filesHost + `'/${a#https://files.slack.com/} ;;
  http://127.0.0.1:*) ;;
  http://* | https://*) echo "stand-in curl: $a is no address the test serves" >&2; exit 99 ;;
  esac
  set -- "$@" "$a"
done
exec '` + curl + `' "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return args
}

// slackFile is a file the stand-in holds: what files.info answers of it and
// what the address it gives serves.
type slackFile struct {
	name string
	data []byte
	// said is the size files.info gives where it is not the bytes' own.
	said int
	// url is the download address files.info gives where it is not the
	// file's own on files.slack.com; "-" gives none.
	url string
	// err is files.info's refusal of the file.
	err string
	// status is what the file host answers in place of the bytes.
	status int
	// endless has the file host stream until its reader stops.
	endless bool
}

// slackFiles stands in for the two hosts a file is fetched from: the Web
// API's files.info, a read method that takes its argument form-encoded, and
// the file host, which serves a download address's bytes to the bot's
// bearer token alone. Each request is counted by its path, and those to the
// file host apart, since a command that is refused has asked it nothing.
type slackFiles struct {
	token   string
	files   map[string]slackFile
	liedone chan struct{}

	mu        sync.Mutex
	seen      []string
	downloads int
	sent      int
}

func (s *slackFiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.seen = append(s.seen, r.URL.Path)
	s.mu.Unlock()
	if rest, ok := strings.CutPrefix(r.URL.Path, "/files-pri/T012AB3CD-"); ok {
		s.download(w, r, strings.SplitN(rest, "/", 2)[0])
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path != "/files.info" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"ok":false,"error":"unknown_method"}`)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(raw))
	id := form.Get("file")
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	f, known := s.files[id]
	switch {
	case media != "application/x-www-form-urlencoded" || id == "":
		_, _ = io.WriteString(w, `{"ok":false,"error":"invalid_arguments"}`)
	case r.Header.Get("Authorization") != "Bearer "+s.token:
		_, _ = io.WriteString(w, `{"ok":false,"error":"invalid_auth"}`)
	case !known:
		_, _ = io.WriteString(w, `{"ok":false,"error":"file_not_found"}`)
	case f.err != "":
		_, _ = fmt.Fprintf(w, `{"ok":false,"error":%q,"needed":"files:read"}`, f.err)
	default:
		size := len(f.data)
		if f.said != 0 {
			size = f.said
		}
		addr := f.url
		if addr == "" {
			addr = "https://files.slack.com/files-pri/T012AB3CD-" + id + "/download/" + f.name
		}
		file := map[string]any{"id": id, "name": f.name, "mimetype": "image/png", "size": size}
		if addr != "-" {
			file["url_private_download"] = addr
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "file": file})
	}
}

func (s *slackFiles) download(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.Lock()
	s.downloads++
	s.mu.Unlock()
	f, known := s.files[id]
	switch {
	case r.Header.Get("Authorization") != "Bearer "+s.token || !known:
		http.Error(w, "forbidden", http.StatusForbidden)
	case f.status != 0:
		if f.status >= 300 && f.status < 400 {
			w.Header().Set("Location", "http://"+r.Host+"/redirect-target")
		}
		http.Error(w, "refused", f.status)
	case f.endless:
		// Flushing first omits Content-Length: the reader must stop a
		// chunked stream at its bound instead of trusting a size. The body
		// is unbounded, so the count cannot depend on how much the kernel's
		// buffers hold: writes repeat until one fails, stopping only at
		// lyingStop.
		flusher := w.(http.Flusher)
		flusher.Flush()
		chunk := bytes.Repeat([]byte("l"), 1024)
		sent := 0
		for sent < lyingStop {
			n, err := w.Write(chunk)
			sent += n
			flusher.Flush()
			if err != nil {
				break
			}
		}
		s.mu.Lock()
		s.sent = sent
		s.mu.Unlock()
		select {
		case s.liedone <- struct{}{}:
		default:
		}
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(f.data)
	}
}

func (s *slackFiles) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

func (s *slackFiles) asked() (downloads, sent int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downloads, s.sent
}

// A file is fetched in two calls, files.info and then the address it gives
// for the file on files.slack.com, the bot's token a bearer header on each,
// into the directory the core made, and answered as its path and size. The
// file is called by its id and the extension of its name, and by nothing
// else of the name. Each of these is refused with nothing left in the
// directory and the file host asked for nothing: a scope the app lacks
// (files.info's missing_scope), a file Slack does not know, an address on
// another host or none, a size over the bound by files.info, and an id or a
// bound the command was handed that mean nothing. A body over the bound
// that files.info did not say, by its length or by a stream that never
// ends, and a download the host refuses or redirects, are refused with
// nothing left too.
// The token is in no argument, no error, and no request to another host.
func TestSlackPackFile(t *testing.T) {
	ad, _ := slackDecl(t)
	const cred = "xoxb-MARKER-wcmq-token"
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("p"), 32)...)
	elsewhere := func(addr string) slackFile { return slackFile{name: "a.png", data: png, url: addr} }
	stub := &slackFiles{token: cred, liedone: make(chan struct{}, 1), files: map[string]slackFile{
		"F012AB3CD": {name: "shed.png", data: png},
		"F0BIG0000": {name: "big.png", data: bytes.Repeat([]byte("b"), 100)},
		"F0ONEOVER": {name: "over.png", data: append(bytes.Clone(png), 'x'), said: len(png)},
		"F0LYING00": {name: "lying.png", data: []byte("lying"), said: 4, endless: true},
		"F0FORBID0": {name: "no.png", data: png, status: http.StatusForbidden},
		"F0NOSCOPE": {name: "a.png", data: png, err: "missing_scope"},
		"F0OTHER00": elsewhere("https://evil.example/files-pri/T012AB3CD-F0OTHER00/download/a.png"),
		"F0LOOKS00": elsewhere("https://files.slack.com.evil.example/files-pri/T012AB3CD-F0LOOKS00/download/a.png"),
		"F0PLAIN00": elsewhere("http://files.slack.com/files-pri/T012AB3CD-F0PLAIN00/download/a.png"),
		"F0USER000": elsewhere("https://files.slack.com@evil.example/files-pri/T012AB3CD-F0USER000/download/a.png"),
		"F0NOURL00": elsewhere("-"),
		"F0REDIR00": {name: "redirect.png", data: []byte("redirect page"), status: http.StatusFound},
	}}
	srv := httptest.NewServer(stub)
	defer srv.Close()
	ad.D.Base = srv.URL
	args := slackCurl(t, srv.URL)
	// A default curl config can add URLs and redirects to a call. These
	// credentialed requests ignore it so they use only the address the pack
	// chose. A command gets HOME and not CURL_HOME, so HOME is where the
	// config has to stand for curl to find it.
	curlHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(curlHome, ".curlrc"), []byte("location\nurl = \""+srv.URL+"/curlrc-target\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", curlHome)
	t.Cleanup(func() {
		if slices.Contains(stub.requests(), "/curlrc-target") {
			t.Error("curl read the default config: the stub served /curlrc-target")
		}
	})
	ctx := context.Background()
	// get fetches one file into a directory of its own and says what is
	// left there: the core removes the directory after it reads the file.
	get := func(ref hooks.FileRef, max int64) ([]byte, []string, error) {
		t.Helper()
		dir := t.TempDir()
		data, err := ad.File(ctx, ref, dir, max, cred)
		var left []string
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			left = append(left, e.Name())
			if info, err := e.Info(); err == nil && info.Mode().Perm() != 0o600 {
				t.Errorf("%s is mode %04o, want 0600: the bytes are a stranger's", e.Name(), info.Mode().Perm())
			}
		}
		return data, left, err
	}
	// The file at the bound, whose size files.info says: its own bytes, in
	// a file called by its id and the extension of its name, after the two
	// calls and no more.
	data, left, err := get(hooks.FileRef{ID: "F012AB3CD", Name: "shed.png", Type: "photo"}, int64(len(png)))
	if err != nil || !bytes.Equal(data, png) || !reflect.DeepEqual(left, []string{"F012AB3CD.png"}) {
		t.Fatalf("shed.png: %q left %q, %v", data, left, err)
	}
	if got, want := stub.requests(), []string{"/files.info", "/files-pri/T012AB3CD-F012AB3CD/download/shed.png"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %q, want %q", got, want)
	}
	// A name is the sender's text: nothing of it but a plain extension
	// reaches the file's name.
	for name, file := range map[string]string{
		"archive.tar.gz": "F012AB3CD.gz", "a/../../b.PNG": "F012AB3CD.PNG", "evil.sh;rm": "F012AB3CD",
		"noext": "F012AB3CD", "": "F012AB3CD", "..": "F012AB3CD", "x.": "F012AB3CD", ".png": "F012AB3CD.png",
	} {
		if _, left, err := get(hooks.FileRef{ID: "F012AB3CD", Name: name}, 50); err != nil || !reflect.DeepEqual(left, []string{file}) {
			t.Errorf("a file named %q was left as %q, want %q: %v", name, left, file, err)
		}
	}
	before, _ := stub.asked()
	for _, tc := range []struct {
		name string
		ref  hooks.FileRef
		max  int64
		want string
	}{
		{"a scope the app lacks", hooks.FileRef{ID: "F0NOSCOPE"}, 50, "slack missing_scope"},
		{"a file Slack does not know", hooks.FileRef{ID: "F0GONE000"}, 50, "slack file_not_found"},
		{"an address on another host", hooks.FileRef{ID: "F0OTHER00"}, 50, "no download address on files.slack.com"},
		{"an address on a host that only starts like Slack's", hooks.FileRef{ID: "F0LOOKS00"}, 50, "no download address on files.slack.com"},
		{"an address on plain http", hooks.FileRef{ID: "F0PLAIN00"}, 50, "no download address on files.slack.com"},
		{"an address that has Slack's host for its user", hooks.FileRef{ID: "F0USER000"}, 50, "no download address on files.slack.com"},
		{"no address", hooks.FileRef{ID: "F0NOURL00"}, 50, "no download address on files.slack.com"},
		{"a size over the bound", hooks.FileRef{ID: "F0BIG0000"}, 50, "100 bytes, over the limit of 50"},
		{"a size a byte over the bound", hooks.FileRef{ID: "F012AB3CD"}, int64(len(png)) - 1, "40 bytes, over the limit of 39"},
		{"an id that is no file id", hooks.FileRef{ID: "../F012AB3CD"}, 50, "no file id"},
		{"no id", hooks.FileRef{}, 50, "no ref.id"},
		{"no bound", hooks.FileRef{ID: "F012AB3CD"}, 0, "no max_bytes"},
	} {
		_, left, err := get(tc.ref, tc.max)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), cred) || len(left) != 0 {
			t.Errorf("%s: left %q, err %v, want %q", tc.name, left, err, tc.want)
		}
	}
	if after, _ := stub.asked(); after != before {
		t.Errorf("the file host was asked %d times for files that are refused before the download", after-before)
	}
	// What files.info did not say: the bytes are one over the bound by
	// their length, a stream never ends, and the host refuses.
	for _, tc := range []struct {
		name string
		ref  hooks.FileRef
		max  int64
		want string
	}{
		{"a body a byte over the bound", hooks.FileRef{ID: "F0ONEOVER"}, int64(len(png)), "over the limit of 40 bytes"},
		{"a body that never ends", hooks.FileRef{ID: "F0LYING00"}, 50, "over the limit of 50 bytes"},
		{"a download the host refuses", hooks.FileRef{ID: "F0FORBID0"}, 50, "did not download (curl exit 22)"},
		{"a redirect is not a file", hooks.FileRef{ID: "F0REDIR00"}, 50, "file host answered HTTP 302"},
	} {
		_, left, err := get(tc.ref, tc.max)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), cred) || len(left) != 0 {
			t.Errorf("%s: left %q, err %v, want %q", tc.name, left, err, tc.want)
		}
	}
	// The handler may still be writing when the download returns: wait for
	// its count before reading it.
	select {
	case <-stub.liedone:
	case <-time.After(30 * time.Second):
		t.Fatal("the endless download's handler never finished")
	}
	if _, sent := stub.asked(); sent >= lyingStop {
		t.Errorf("the reader drained a stream with no end: %d bytes against a 50-byte bound", sent)
	}
	// The token went in a header on the stand-in curl's stdin: the file host
	// served the one fetch it was handed it for, and it is in no argument.
	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("the stand-in curl was not run: %v", err)
	}
	if strings.Contains(string(got), "MARKER-wcmq-token") {
		t.Error("the bot's token was an argument of curl")
	}
	if !strings.Contains(string(got), "https://files.slack.com/files-pri/T012AB3CD-F012AB3CD/download/shed.png") || strings.Contains(string(got), "evil.example") {
		t.Errorf("curl was handed addresses other than Slack's: %s", got)
	}
}

// A kept Slack delivery's files are fetched after it is answered, with the
// bot's token from the source's env file, into the blob store, and
// recorded beside the event, and a hook_files event says so: the delivery
// path as the yard runs it, from the signed post to the blob. A source with
// no token set keeps the refs alone and has no such event; a file over the
// yard's limit by the size the event gave is recorded as not taken and is
// never asked for; and a redelivery fetches nothing twice.
func TestSlackPackFetchesFiles(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed, and the pack's commands are written in it")
	}
	ctx := context.Background()
	const cred = "xoxb-MARKER-wcmq-fetch-token"
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("p"), 100)...)
	stub := &slackFiles{token: cred, files: map[string]slackFile{"F012AB3CD": {name: "shed.png", data: png}}}
	srv := httptest.NewServer(stub)
	defer srv.Close()
	slackCurl(t, srv.URL)

	home := t.TempDir()
	r := newDepot(t)
	r.home = home
	r.rc = hooks.NewReceiver(r.own, home, nil)
	r.rc.SetClock(func() time.Time { return r.now })
	r.srv.Config.Handler = r.rc.Handler()
	d, dir, text := slackParse(t)
	if err := d.CopyCommandFiles(dir, home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", d.Name))
	if _, err := r.st.PutSource(ctx, "slack.yaml", strings.Replace(text, "base: https://slack.com/api", "base: "+srv.URL, 1), "me"); err != nil {
		t.Fatal(err)
	}
	signing := filepath.Join(home, "slack.secret")
	if err := os.WriteFile(signing, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.PutHook(ctx, store.Hook{Name: "slack", Source: "slack", SecretFile: signing}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.AddUser(ctx, "ada", "me"); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetIdentity(ctx, "ada", "slack", store.Identity{ID: "U012AB3CD"}, "ada"); err != nil {
		t.Fatal(err)
	}
	r.now = time.Now()
	post := func(body []byte) uint64 {
		t.Helper()
		ts := strconv.FormatInt(r.now.Unix(), 10)
		req, err := http.NewRequest(http.MethodPost, r.srv.URL+"/hooks/slack", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Slack-Request-Timestamp", ts)
		req.Header.Set("X-Slack-Signature", "v0="+slackSign(secret, ts, body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("answered %d %s", resp.StatusCode, raw)
		}
		r.rc.Wait()
		if strings.Contains(string(raw), `"duplicate"`) {
			return 0
		}
		return telegramSeq(t, string(raw))
	}
	files := func(seq uint64) []store.BlobRef {
		t.Helper()
		got, err := r.st.DeliveryFiles(ctx, seq)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// The deliveries the hook_files events name, oldest first: a device
	// reads their files again on each.
	landed := func() []uint64 {
		t.Helper()
		var seqs []uint64
		for _, e := range r.eventsOfKind(t, store.HookFiles) {
			n, _ := e.Data["seq"].(float64)
			seqs = append(seqs, uint64(n))
		}
		return seqs
	}
	// No token set for the source: the delivery keeps its ref alone, and
	// the service is asked nothing.
	photo := fixture(t, "slack_message_file.json")
	first := post(photo)
	if got := files(first); got != nil || landed() != nil {
		t.Fatalf("fetched without a token: %+v, hook_files for %v", got, landed())
	}
	if got := stub.requests(); len(got) != 0 {
		t.Fatalf("the service was asked %q without a token", got)
	}
	env := filepath.Join(t.TempDir(), "slack.env")
	if err := os.WriteFile(env, []byte("SLACK_BOT_TOKEN="+cred+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.SetSource(ctx, "slack", store.SourceEnvFile, env, "me"); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SetSetting(ctx, store.BlobMaxSetting, "8192", "me"); err != nil {
		t.Fatal(err)
	}
	// The photo, sent again as another message, is fetched, kept as a blob
	// and recorded on its delivery.
	var body map[string]any
	if err := json.Unmarshal(photo, &body); err != nil {
		t.Fatal(err)
	}
	body["event_id"] = "Ev012AB3CD60"
	again, _ := json.Marshal(body)
	seq := post(again)
	got := files(seq)
	if len(got) != 1 || got[0].NotTaken != "" || got[0].Kind() != "image" || got[0].Bytes != int64(len(png)) || got[0].Name != "shed.png" {
		t.Fatalf("the photo's files = %+v", got)
	}
	if kept, err := os.ReadFile(r.own.BlobPath(got[0].Hash)); err != nil || !bytes.Equal(kept, png) {
		t.Fatalf("the photo's blob: %q, %v", kept, err)
	}
	if want := []uint64{seq}; !reflect.DeepEqual(landed(), want) {
		t.Fatalf("hook_files after the photo's fetch names %v, want %v", landed(), want)
	}
	asked := len(stub.requests())
	if asked != 2 {
		t.Fatalf("the photo took %d requests: %q", asked, stub.requests())
	}
	// The PDF is over the yard's limit by the size the event says: its
	// reason says it, and it is never downloaded.
	pdf := post(fixture(t, "slack_message_file_pdf.json"))
	got = files(pdf)
	if len(got) != 1 || got[0].Hash != "" || got[0].Name != "shed-plans.pdf" || got[0].Bytes != 123456 ||
		!strings.Contains(got[0].NotTaken, "document of 123456 bytes, over the yard's limit of 8192") {
		t.Fatalf("the PDF's files = %+v", got)
	}
	if len(stub.requests()) != asked {
		t.Fatalf("the PDF over the limit was asked for: %q", stub.requests()[asked:])
	}
	if want := []uint64{seq, pdf}; !reflect.DeepEqual(landed(), want) {
		t.Fatalf("hook_files after the PDF names %v, want %v", landed(), want)
	}
	// A redelivery of the photo is a duplicate, and fetches nothing again.
	if dup := post(again); dup != 0 {
		t.Fatalf("a redelivery was kept as %d", dup)
	}
	if len(stub.requests()) != asked {
		t.Fatalf("a redelivery was fetched: %q", stub.requests()[asked:])
	}
	// Nothing is left where the files were fetched to.
	if left, _ := os.ReadDir(filepath.Join(home, "tmp")); len(left) != 0 {
		t.Fatalf("left behind under tmp: %v", left)
	}
}
