package hooks_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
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

	"github.com/golang-jwt/jwt/v5"

	"yardr.dev/yardr/internal/hooks"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// The google-chat pack held to the design (docs/design/2026-12-09-yardr-p32z-
// google-chat.md, sections 3.1 to 3.5 and 3.8): what it declares, the
// envelope its normalize prints for each body under testdata, a signed
// delivery through the receiver, and its thread command against a stand-in
// Chat API. The bodies and the stand-in are written from Google's reference,
// not recorded from the service, and the tokens are the stand-in signer's
// (jwt_test.go).

const (
	googleChatJWKS = "https://www.googleapis.com/oauth2/v3/certs"
	chatAda        = "111000000000000000001"
	chatHal        = "222000000000000000002"
	chatDM         = "spaces/DMAAAAAAAAA"
	chatRoom       = "spaces/AAAAAAAAAAA"
)

// googleChatParse is the pack's declaration as the yard would read it, its
// text and its directory.
func googleChatParse(t *testing.T) (*source.Declaration, string, string) {
	t.Helper()
	dir := filepath.Join("..", "..", "packs", "google-chat")
	text, err := os.ReadFile(filepath.Join(dir, "google-chat.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := source.Parse(filepath.Join(dir, "google-chat.yaml"), text)
	if err != nil {
		t.Fatal(err)
	}
	return d, string(text), dir
}

// googleChatDecl is the declared source with its commands copied as yardr
// source add copies them, and the home they were copied under.
func googleChatDecl(t *testing.T) (hooks.Declared, string) {
	t.Helper()
	needPackTools(t)
	d, _, dir := googleChatParse(t)
	home := t.TempDir()
	if err := d.CopyCommandFiles(dir, home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", d.Name))
	return hooks.Declared{D: d, Home: home}, home
}

// The pack declares what sections 3.1 to 3.4 say: a hook whose deliveries
// carry a token Google signed, checked by the keys it publishes against the
// hook's address and the add-on account in the hook's file, the body's copy
// of it stripped and the message's name the delivery id; hearing by identity
// on the sender; the app's own credential, minted from its key account by
// the command the pack brings; the one call, spaces, which is its check; and
// a thread command that replies, finds a reply, refuses a read and fetches a
// file, with nothing told.
func TestGoogleChatPackDeclaration(t *testing.T) {
	d, _, _ := googleChatParse(t)
	if d.Name != "google-chat" || d.Base != "https://chat.googleapis.com" || d.Notify != nil {
		t.Errorf("name %q base %q notify %+v", d.Name, d.Base, d.Notify)
	}
	if c := d.Credential; c == nil || c.Env != "GOOGLE_CHAT_TOKEN" || c.Header != "Authorization: Bearer {credential}" ||
		strings.Join(c.Mint, ",") != "GOOGLE_CHAT_CLIENT_EMAIL,GOOGLE_CHAT_PRIVATE_KEY" ||
		strings.Join(c.NotSecret, ",") != "GOOGLE_CHAT_CLIENT_EMAIL" || len(c.Bound) != 0 ||
		strings.Join(c.MintCommand, " ") != "google-chat/chat-mint" {
		t.Errorf("credential = %+v", c)
	}
	if call, ok := d.Call("spaces"); !ok || len(d.Calls) != 1 || d.Check != "spaces" || call.Kind != source.Read ||
		call.Request.Method != "GET" || call.Request.Path != "/v1/spaces" || len(call.Params) != 0 {
		t.Errorf("calls %d, check %q, spaces %+v", len(d.Calls), d.Check, call)
	}
	th := d.Thread
	if th == nil || strings.Join(th.Reply, " ") != "google-chat/thread reply" || strings.Join(th.Posted, " ") != "google-chat/thread posted" ||
		strings.Join(th.Read, " ") != "google-chat/thread read" || strings.Join(th.File, " ") != "google-chat/thread file" ||
		th.Open != nil || th.State != nil {
		t.Errorf("thread = %+v", th)
	}
	h := d.Hook
	if h == nil {
		t.Fatal("the pack declares no hook key")
	}
	want := &source.HookJWTVerify{
		Token:    source.HookTokenAt{Header: "Authorization", Prefix: "Bearer "},
		JWKS:     googleChatJWKS,
		Issuer:   []string{"https://accounts.google.com", "accounts.google.com"},
		Audience: "{hook_url}",
		Claims:   []source.HookClaim{{Name: "email", Value: "{secret}"}, {Name: "email_verified", Value: true}},
		Strip: []string{"authorizationEventObject.systemIdToken",
			"authorizationEventObject.userIdToken", "authorizationEventObject.userOAuthToken"},
	}
	if v := h.Verify; v.Scheme != source.HookJWT || !reflect.DeepEqual(v.JWT, want) || v.Delivery.Body != "chat.messagePayload.message.name" {
		t.Errorf("verify = %+v with jwt %+v", v, v.JWT)
	}
	if h.Bodies != source.BodiesUnique || !h.Untimed || h.Challenge != nil {
		t.Errorf("bodies %q untimed %v challenge %+v, want unique, untimed, none", h.Bodies, h.Untimed, h.Challenge)
	}
	if strings.Join(h.Normalize, " ") != "google-chat/normalize" {
		t.Errorf("normalize = %q", h.Normalize)
	}
	if strings.Join(h.Keys, ",") != "channel,sender,room" {
		t.Errorf("keys = %q, want channel,sender,room", h.Keys)
	}
	if d.Hear == nil || d.Hear.Field != "sender" || d.Hear.By != source.HearByIdentity {
		t.Errorf("hear = %+v, want field sender by identity", d.Hear)
	}
	var needs []string
	for _, n := range d.Needs {
		needs = append(needs, n.Program)
	}
	if strings.Join(needs, ",") != "openssl,curl,jq" {
		t.Errorf("needs = %q, want openssl,curl,jq", needs)
	}
}

// chatStandIn stands in for the Chat API as Google's reference describes it:
// spaces.messages.create keeps one message for a requestId and answers its
// repeat with that message, and takes a client id by which
// spaces.messages.get finds it. Three spaces answer oddly: one refuses a
// client id beside a requestId, one refuses everything as forbidden, in
// words that repeat the token, and one fails. media.download serves the
// uploads it holds by their resource names, and /token stands in for Google's
// token endpoint, answering the stand-in's token. It reaches no Google.
type chatStandIn struct {
	token string
	// uploads are what media.download holds, set before the server starts.
	uploads map[string]chatUpload
	// stopped is told how much of an endless upload was written before its
	// reader stopped.
	stopped chan int

	mu       sync.Mutex
	asked    []chatAsked
	requests map[string]string            // requestId to message name
	messages map[string]map[string]string // name to text, thread, client id
}

// chatUpload is what media.download answers for a resource name: the data,
// or in its place a status, a refusal in words that repeat the token or a
// redirect, or a stream with no length that goes on until its reader stops,
// or a length it never reaches.
type chatUpload struct {
	data    []byte
	status  int
	endless bool
	short   bool
}

// media is media.download: GET /v1/media/{resourceName}?alt=media.
func (c *chatStandIn) media(w http.ResponseWriter, r *http.Request, name string, refuse func(int, string, string)) {
	up, held := c.uploads[name]
	switch {
	case r.Method != http.MethodGet || r.URL.Query().Get("alt") != "media" || !held:
		refuse(http.StatusNotFound, "NOT_FOUND", "Attachment not found")
	case up.status == http.StatusFound:
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(up.status)
	case up.status != 0:
		refuse(up.status, "PERMISSION_DENIED", "The caller does not have permission: "+r.Header.Get("Authorization"))
	case up.endless:
		w.Header().Set("Content-Type", "application/octet-stream")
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
		c.stopped <- sent
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		if up.short {
			w.Header().Set("Content-Length", strconv.Itoa(len(up.data)+1))
		}
		_, _ = w.Write(up.data)
	}
}

type chatAsked struct {
	method, path, contentType string
	query                     url.Values
	body                      []byte
}

const (
	chatNoClientID = "spaces/NOCLIENTID"
	chatForbidden  = "spaces/FORBIDDEN"
	chatFailing    = "spaces/FAILING"
)

func (c *chatStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.asked = append(c.asked, chatAsked{r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.URL.Query(), body})
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	refuse := func(code int, status, message string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "status": status, "message": message}})
	}
	if r.URL.Path == "/token" {
		if form, err := url.ParseQuery(string(body)); err != nil || form.Get("assertion") == "" {
			refuse(http.StatusBadRequest, "INVALID_ARGUMENT", "no assertion")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": c.token, "expires_in": 3599})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+c.token {
		refuse(http.StatusUnauthorized, "UNAUTHENTICATED", "no valid credential")
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/v1/media/"); ok {
		c.media(w, r, name, refuse)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	space, id, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v1/"), "/messages")
	switch {
	case !ok:
		refuse(http.StatusNotFound, "NOT_FOUND", "no such method")
	case space == chatForbidden:
		refuse(http.StatusForbidden, "PERMISSION_DENIED", "The caller does not have permission: "+r.Header.Get("Authorization"))
	case space == chatFailing:
		refuse(http.StatusInternalServerError, "INTERNAL", "Internal error")
	case r.Method == http.MethodPost && id == "":
		q := r.URL.Query()
		if space == chatNoClientID && q.Get("messageId") != "" {
			refuse(http.StatusBadRequest, "INVALID_ARGUMENT", "a messageId is not taken with a requestId")
			return
		}
		name := c.requests[q.Get("requestId")]
		if name == "" {
			var m struct {
				Text   string `json:"text"`
				Thread struct {
					Name string `json:"name"`
				} `json:"thread"`
			}
			_ = json.Unmarshal(body, &m)
			name = fmt.Sprintf("%s/messages/M%d", space, len(c.messages)+1)
			c.messages[name] = map[string]string{"text": m.Text, "thread": m.Thread.Name, "client": q.Get("messageId")}
			c.requests[q.Get("requestId")] = name
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"name": name})
	case r.Method == http.MethodGet && id != "":
		for name, m := range c.messages {
			if strings.HasPrefix(name, space+"/") && m["client"] == strings.TrimPrefix(id, "/") {
				_ = json.NewEncoder(w).Encode(map[string]any{"name": name})
				return
			}
		}
		refuse(http.StatusNotFound, "NOT_FOUND", "Message not found")
	default:
		refuse(http.StatusNotFound, "NOT_FOUND", "no such method")
	}
}

// sent are the requests so far and the messages kept, by name.
func (c *chatStandIn) sent() ([]chatAsked, map[string]map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.asked), maps.Clone(c.messages)
}

// chatShims puts a curl and a jq ahead of the real ones on PATH, which note
// their arguments and run the real one; it is the file they note them in.
// The curl sends Google's token endpoint to tokenURL where one is given, as
// chat-mint reaches no other in a mint the yard makes, and refuses any other
// address that is not the stand-in's, so that a test never reaches the
// network.
func chatShims(t *testing.T, tokenURL string) string {
	t.Helper()
	bin := t.TempDir()
	args := filepath.Join(bin, "args")
	for _, tool := range []string{"curl", "jq"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Skip(tool + " is not installed, and the pack's thread command runs it")
		}
		rewrite := ""
		if tool == "curl" {
			rewrite = `n=$#
while [ "$n" -gt 0 ]; do
  a=$1
  shift
  n=$((n - 1))
  case $a in
  https://oauth2.googleapis.com/token) a='` + tokenURL + `' ;;
  http://127.0.0.1:*) ;;
  http://* | https://*) echo "stand-in curl: $a is no address the test serves" >&2; exit 99 ;;
  esac
  set -- "$@" "$a"
done
`
		}
		scripttest.Write(t, filepath.Join(bin, tool), fmt.Sprintf("printf '%%s\\n' %s \"$@\" >>'%s'\n%sexec '%s' \"$@\"\n", tool, args, rewrite, real))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return args
}

// The thread command against the stand-in Chat API, handed the app's token.
// A reply is a message in the delivery's thread, made with the yard's key as
// its requestId and, under client-<key>, as its client id, so a reply run
// again is posted once and thread.posted finds it; where Chat refuses the two
// ids together it is posted without the client id. A body over 32,000 bytes
// is refused whole, a refusal carries Chat's status and words and never the
// token, and a read, with --to among it, is refused with the reason. A file
// is fetched by media.download into the directory the core made, and whatever
// is refused leaves nothing there. The token is no program's argument.
func TestGoogleChatPackThread(t *testing.T) {
	ad, _ := googleChatDecl(t)
	const token = "ya29.MARKER-7xk1q-chat"
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("p"), 32)...)
	const (
		photo     = chatRoom + "/attachments/PHOTO"
		letters   = chatRoom + "/attachments/Ab_-=+.~9"
		forbidden = chatRoom + "/attachments/FORBIDDEN"
		moved     = chatRoom + "/attachments/MOVED"
		short     = chatRoom + "/attachments/SHORT"
		endless   = chatRoom + "/attachments/ENDLESS"
	)
	api := &chatStandIn{token: token, requests: map[string]string{}, messages: map[string]map[string]string{},
		stopped: make(chan int, 1), uploads: map[string]chatUpload{
			photo: {data: png}, letters: {data: png}, forbidden: {status: http.StatusForbidden},
			moved: {status: http.StatusFound}, short: {data: png, short: true}, endless: {endless: true},
		}}
	srv := httptest.NewServer(api)
	defer srv.Close()
	ad.D.Base = srv.URL
	args := chatShims(t, "")
	ctx := context.Background()
	env := func(space string) hooks.Envelope {
		return hooks.Envelope{Source: "google-chat", Type: "message", Action: "create",
			Thread: hooks.Thread{ID: space + "/threads/TTTT"}, Parent: space + "/threads/TTTT", Message: space + "/messages/MMMM"}
	}
	const key = "0f8fad5b-d9cb-469f-a165-70867728950e"

	if m, err := ad.Posted(ctx, env(chatRoom), key, token); err != nil || m != nil {
		t.Fatalf("posted before any reply = %+v, %v", m, err)
	}
	first, err := ad.Reply(ctx, env(chatRoom), "", "the shed lands Monday", key, token)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ad.Reply(ctx, env(chatRoom), "", "the shed lands Monday", key, token)
	if err != nil {
		t.Fatal(err)
	}
	asked, messages := api.sent()
	if first.ID == "" || again.ID != first.ID || len(messages) != 1 || first.Body != "the shed lands Monday" {
		t.Fatalf("reply %+v, run again %+v, messages %v", first, again, messages)
	}
	if m := messages[first.ID]; m["text"] != "the shed lands Monday" || m["thread"] != chatRoom+"/threads/TTTT" {
		t.Errorf("the message is %v, want the body in the delivery's thread", m)
	}
	create := asked[1]
	if create.method != "POST" || create.path != "/v1/"+chatRoom+"/messages" || create.contentType != "application/json" ||
		create.query.Encode() != (url.Values{"messageReplyOption": {"REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD"},
			"requestId": {key}, "messageId": {"client-" + key}}).Encode() {
		t.Errorf("the reply was sent as %s %s?%s (%s)", create.method, create.path, create.query.Encode(), create.contentType)
	}
	if m, err := ad.Posted(ctx, env(chatRoom), key, token); err != nil || m == nil || m.ID != first.ID {
		t.Fatalf("posted after the reply = %+v, %v, want %s", m, err, first.ID)
	}

	// A message is at most 32,000 bytes, counted as bytes: nothing of a
	// longer one is sent, and one of just that many is.
	before, _ := api.sent()
	_, err = ad.Reply(ctx, env(chatRoom), "", strings.Repeat("é", 16001), "long-reply", token)
	if err == nil || !strings.Contains(err.Error(), "the reply is 32002 bytes and a Chat message is at most 32000: nothing was sent") {
		t.Fatalf("a long reply: %v", err)
	}
	if after, _ := api.sent(); len(after) != len(before) {
		t.Errorf("a long reply asked Chat %d times", len(after)-len(before))
	}
	if _, err := ad.Reply(ctx, env(chatRoom), "", strings.Repeat("é", 16000), "full-reply", token); err != nil {
		t.Errorf("a reply of 32000 bytes: %v", err)
	}

	// Where Chat takes no client id beside the request id the reply is posted
	// without one, once however often it is run, and posted finds nothing.
	before, held := api.sent()
	one, err := ad.Reply(ctx, env(chatNoClientID), "", "on it", "no-client-id", token)
	if err != nil {
		t.Fatal(err)
	}
	two, err := ad.Reply(ctx, env(chatNoClientID), "", "on it", "no-client-id", token)
	if err != nil {
		t.Fatal(err)
	}
	asked, messages = api.sent()
	if two.ID != one.ID || len(messages) != len(held)+1 || len(asked) != len(before)+4 ||
		asked[len(before)].query.Get("messageId") == "" || asked[len(before)+1].query.Has("messageId") {
		t.Errorf("without a client id: %+v then %+v, %d messages more, %d requests", one, two, len(messages)-len(held), len(asked)-len(before))
	}
	if m, err := ad.Posted(ctx, env(chatNoClientID), "no-client-id", token); err != nil || m != nil {
		t.Errorf("posted without a client id = %+v, %v, want none", m, err)
	}

	// A refusal carries Chat's status and words, cut short of the token; a
	// get that is forbidden finds nothing, and one that fails is an error.
	_, err = ad.Reply(ctx, env(chatForbidden), "", "hello", "forbidden", token)
	if err == nil || !strings.Contains(err.Error(), "spaces.messages.create was answered 403: PERMISSION_DENIED: The caller does not have permission: Bearer") ||
		strings.Contains(err.Error(), "MARKER") {
		t.Errorf("a refused reply: %v", err)
	}
	if m, err := ad.Posted(ctx, env(chatForbidden), "forbidden", token); err != nil || m != nil {
		t.Errorf("posted where get is forbidden = %+v, %v, want none", m, err)
	}
	if _, err := ad.Posted(ctx, env(chatFailing), "failing", token); err == nil ||
		!strings.Contains(err.Error(), "spaces.messages.get was answered 500: INTERNAL: Internal error") {
		t.Errorf("a failing get: %v", err)
	}

	// The app reads no thread, and a reply to a message of one is refused
	// with the same reason, with nothing sent; a thread that is none of
	// Chat's is refused too.
	const reason = "the app reads a space's messages only with chat.app.messages.readonly, which needs an administrator's approval"
	before, _ = api.sent()
	if _, err := ad.Thread(ctx, env(chatRoom), token); err == nil || !strings.Contains(err.Error(), reason) {
		t.Errorf("read: %v", err)
	}
	if _, err := ad.Reply(ctx, env(chatRoom), chatRoom+"/messages/MMMM", "x", "to", token); err == nil || !strings.Contains(err.Error(), reason) {
		t.Errorf("reply --to: %v", err)
	}
	odd := env(chatRoom)
	odd.Thread.ID = "spaces/AAAA/messages/TTTT"
	if _, err := ad.Reply(ctx, odd, "", "x", "odd", token); err == nil || !strings.Contains(err.Error(), "no space and thread") {
		t.Errorf("a thread that is none of Chat's: %v", err)
	}
	if after, _ := api.sent(); len(after) != len(before) {
		t.Errorf("a read and two refusals asked Chat %d times", len(after)-len(before))
	}

	// A file is called by a hash of its resource name and the extension of
	// the name the sender gave, and by nothing else of that name, and it is
	// the owner's alone. A default curl config can add URLs and redirects to
	// a credentialed call, so it is ignored.
	curlHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(curlHome, ".curlrc"), []byte("location\nurl = \""+srv.URL+"/curlrc-target\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", curlHome)
	get := func(ref hooks.FileRef, max int64) ([]byte, []string, error) {
		t.Helper()
		dir := t.TempDir()
		data, err := ad.File(ctx, ref, dir, max, token)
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
	called := func(id, ext string) string {
		sum := sha256.Sum256([]byte(id))
		return hex.EncodeToString(sum[:]) + ext
	}
	before, _ = api.sent()
	data, left, err := get(hooks.FileRef{ID: photo, Name: "shed.png", Type: "photo"}, int64(len(png)))
	if err != nil || !bytes.Equal(data, png) || !slices.Equal(left, []string{called(photo, ".png")}) {
		t.Fatalf("shed.png: %q left %q, %v", data, left, err)
	}
	asked, _ = api.sent()
	if fetch := asked[len(before):]; len(fetch) != 1 || fetch[0].method != "GET" || fetch[0].path != "/v1/media/"+photo ||
		fetch[0].query.Encode() != "alt=media" {
		t.Errorf("the download asked %+v", fetch)
	}
	if _, left, err := get(hooks.FileRef{ID: letters}, 50); err != nil || !slices.Equal(left, []string{called(letters, "")}) {
		t.Errorf("a name of every letter a resource name has: left %q, %v", left, err)
	}
	for name, ext := range map[string]string{
		"archive.tar.gz": ".gz", "a/../../b.PNG": ".PNG", "evil.sh;rm": "",
		"noext": "", "..": "", "x.": "", ".png": ".png",
	} {
		if _, left, err := get(hooks.FileRef{ID: photo, Name: name}, 50); err != nil || !slices.Equal(left, []string{called(photo, ext)}) {
			t.Errorf("a file named %q was left as %q, want %q: %v", name, left, called(photo, ext), err)
		}
	}

	// A resource name that would turn the address elsewhere, a directory
	// that is not there and no bound ask Chat nothing.
	before, _ = api.sent()
	for _, id := range []string{"..", "../spaces/S", photo + "/../../../spaces", "/" + photo, chatRoom + "//x", chatRoom + "/",
		chatRoom + "/./x", photo + "?alt=json", photo + "#x", photo + " x", photo + `"`, photo + "%2e", photo + ":x"} {
		if _, left, err := get(hooks.FileRef{ID: id}, 50); err == nil || !strings.Contains(err.Error(), "no media resource name") || len(left) != 0 {
			t.Errorf("%q: left %q, %v", id, left, err)
		}
	}
	if _, _, err := get(hooks.FileRef{}, 50); err == nil || !strings.Contains(err.Error(), "no ref.id") {
		t.Errorf("no id: %v", err)
	}
	if _, _, err := get(hooks.FileRef{ID: photo}, 0); err == nil || !strings.Contains(err.Error(), "no max_bytes") {
		t.Errorf("no bound: %v", err)
	}
	if _, err := ad.File(ctx, hooks.FileRef{ID: photo}, filepath.Join(t.TempDir(), "gone"), 50, token); err == nil ||
		!strings.Contains(err.Error(), "no directory") {
		t.Errorf("no directory: %v", err)
	}
	if after, _ := api.sent(); len(after) != len(before) {
		t.Errorf("the refused commands asked Chat %d times", len(after)-len(before))
	}

	// What Chat answers in place of the file, and a file over the bound, is
	// refused with nothing left: a refusal keeps Chat's status and words, cut
	// short of the token, a redirect is not a file, a length over the bound is
	// refused before the bytes, a stream with no length is stopped at it, and
	// a body cut short is no file.
	for _, tc := range []struct {
		name, id string
		max      int64
		want     string
	}{
		{"an upload Chat does not hold", chatRoom + "/attachments/GONE", 4096, "media.download was answered 404: NOT_FOUND: Attachment not found"},
		{"a refusal", forbidden, 4096, "media.download was answered 403: PERMISSION_DENIED: The caller does not have permission: Bearer"},
		{"a refusal longer than the bound", forbidden, 10, "media.download was answered 403"},
		{"a redirect", moved, 4096, "media.download was answered 302"},
		{"a file a byte over the bound", photo, int64(len(png)) - 1, "over the limit of 39 bytes"},
		{"a stream with no length and no end", endless, 50, "over the limit of 50 bytes"},
		{"a body cut short", short, 4096, "the file did not download (curl exit 18)"},
	} {
		_, left, err := get(hooks.FileRef{ID: tc.id, Name: "a.png"}, tc.max)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "MARKER") || len(left) != 0 {
			t.Errorf("%s: left %q, err %v, want %q", tc.name, left, err, tc.want)
		}
	}
	// The handler may still be writing when the download returns: wait for its
	// count before reading it.
	select {
	case sent := <-api.stopped:
		if sent >= lyingStop {
			t.Errorf("the reader drained a stream with no end: %d bytes against a 50-byte bound", sent)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the endless download's handler never finished")
	}
	asked, _ = api.sent()
	for _, a := range asked {
		if !strings.HasPrefix(a.path, "/v1/") {
			t.Errorf("Chat was asked for %s, which no command names", a.path)
		}
	}

	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("the stand-ins were not run: %v", err)
	}
	for _, tool := range []string{"curl", "jq"} {
		if !strings.Contains("\n"+string(got), "\n"+tool+"\n") {
			t.Errorf("no argument list of %s was recorded", tool)
		}
	}
	if strings.Contains(string(got), "MARKER") {
		t.Error("the app's token was an argument of a program")
	}
}

// Each body of section 3.8 becomes its envelope. A message is in the thread
// Chat names, from the sender's numeric id, a mention of the app written app
// beside the ids of the people mentioned, room dm for a direct message with
// the app and channel elsewhere. A message with no words is noted as a file.
// An app added to a space and a slash command are events that name nobody.
func TestGoogleChatPackNormalize(t *testing.T) {
	ad, _ := googleChatDecl(t)
	may := append(append([]string{}, store.WhereKeys...), ad.D.Hook.Keys...)
	msg := func(sender, name, space, room, message, thread, text string, mentions ...string) hooks.Envelope {
		if mentions == nil {
			mentions = []string{}
		}
		return hooks.Envelope{Source: "google-chat", Type: "message", Action: "create",
			Actor: hooks.Party{ID: sender, Name: name}, Thread: hooks.Thread{ID: space + "/threads/" + thread},
			Mentions: mentions, Text: text, Message: space + "/messages/" + message, Parent: space + "/threads/" + thread,
			Fields: map[string][]string{"channel": {space}, "sender": {sender}, "room": {room}}}
	}
	event := hooks.Envelope{Source: "google-chat", Type: "event", Mentions: []string{}}
	upload := msg(chatAda, "Ada", chatDM, "dm", "GGGG.GGGG", "GGGG", "[file]")
	upload.Files = []hooks.FileRef{{ID: chatDM + "/attachments/HHHH", Name: "shed.png", Type: "photo"}}
	for name, want := range map[string]hooks.Envelope{
		"message_dm": msg(chatAda, "Ada", chatDM, "dm", "DDDD.DDDD", "DDDD", "morning — did the shed land?"),
		"mention_space": msg(chatAda, "Ada", chatRoom, "channel", "EEEE.EEEE", "EEEE",
			"@yardr can the shed land on Monday? @Hal", "app", chatHal),
		"reply_thread": msg(chatHal, "Hal", chatRoom, "channel", "EEEE.FFFF", "EEEE", "@yardr yes, Monday", "app"),
		"upload":       upload,
		"drive_file": msg(chatAda, "Ada", chatRoom, "channel", "IIII.IIII", "IIII",
			"@yardr the plans, for Monday", "app"),
		"no_text":        msg(chatAda, "Ada", chatDM, "dm", "LLLL.LLLL", "LLLL", "[file]"),
		"added_to_space": event,
		"slash_command":  event,
	} {
		got, err := ad.Normalize(nil, fixture(t, "google_chat_"+name+".json"))
		if err != nil {
			t.Errorf("%s: normalize: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got, &want) {
			wantRaw, _ := json.MarshalIndent(want, "", "  ")
			gotRaw, _ := json.MarshalIndent(got, "", "  ")
			t.Errorf("%s:\n got %s\nwant %s", name, gotRaw, wantRaw)
		}
		for k := range got.Fields {
			if !slices.Contains(may, k) {
				t.Errorf("%s: field %q is in neither hook.keys nor store.WhereKeys", name, k)
			}
		}
	}
}

// What else an event may carry: a group chat is a channel like any space,
// since no room of group is promised; a direct message is told by its
// spaceType where singleUserBotDm is not set; a space given on the message
// alone is still the channel; the app mentioned twice is app once, and an
// annotation that is no user mention names nobody; a long text is cut; a
// body with no message is an event; and a body that is no object is refused
// with one fixed line, holding none of it.
func TestGoogleChatPackNormalizeNotes(t *testing.T) {
	ad, home := googleChatDecl(t)
	message := func(space, rest string) []byte {
		return []byte(`{"chat":{"messagePayload":{` + space + `"message":{"name":"spaces/S/messages/m","sender":{"name":"users/111"},` + rest + `}}}}`)
	}
	long := strings.Repeat("word ", 200) // 1000 characters, collapsed and cut
	const bot = `{"type":"USER_MENTION","userMention":{"user":{"name":"users/9","type":"BOT"}}}`
	for _, tc := range []struct {
		name          string
		body          []byte
		room, channel string
		text          string
		mentions      []string
	}{
		{"a group chat is a channel", message(`"space":{"name":"spaces/G","spaceType":"GROUP_CHAT"},`, `"text":"hi"`),
			"channel", "spaces/G", "hi", []string{}},
		{"a direct message by its spaceType", message(`"space":{"name":"spaces/D","spaceType":"DIRECT_MESSAGE"},`, `"text":"hi"`),
			"dm", "spaces/D", "hi", []string{}},
		{"the space on the message alone", message("", `"text":"hi","space":{"name":"spaces/S"}`),
			"channel", "spaces/S", "hi", []string{}},
		{"mentions", message(`"space":{"name":"spaces/S"},`, `"text":"x","annotations":[`+bot+`,{"type":"SLASH_COMMAND"},{"type":"RICH_LINK"},`+bot+
			`,{"type":"USER_MENTION","userMention":{"user":{"name":"users/222","type":"HUMAN"}}},{"type":"USER_MENTION"}]`),
			"channel", "spaces/S", "x", []string{"app", "222"}},
		{"a long text is cut", message(`"space":{"name":"spaces/S"},`, `"text":"`+long+`"`),
			"channel", "spaces/S", strings.TrimRight(long, " ")[:499] + "…", []string{}},
	} {
		got, err := ad.Normalize(nil, tc.body)
		if err != nil {
			t.Errorf("%s: normalize: %v", tc.name, err)
			continue
		}
		if got.Type != "message" || got.Text != tc.text || !reflect.DeepEqual(got.Mentions, tc.mentions) ||
			!reflect.DeepEqual(got.Fields["room"], []string{tc.room}) || !reflect.DeepEqual(got.Fields["channel"], []string{tc.channel}) {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	// files are the uploads alone, each by its resource name, with the kind
	// its content type says, the name where the sender gave one and no size:
	// a Drive file, an attachment with no resource name and whatever is no
	// list of them carry none.
	attachment := func(source, contentType, name, resource string) string {
		return fmt.Sprintf(`{"source":%q,"contentType":%q,"contentName":%q,"attachmentDataRef":{"resourceName":%q}}`,
			source, contentType, name, resource)
	}
	const uploaded = "UPLOADED_CONTENT"
	got, err := ad.Normalize(nil, message(`"space":{"name":"spaces/S"},`, `"attachment":[`+strings.Join([]string{
		attachment(uploaded, "video/mp4", "v.mp4", "r/video"),
		attachment(uploaded, "audio/ogg", "", "r/audio"),
		attachment("DRIVE_FILE", "image/png", "drive.png", "r/drive"),
		attachment(uploaded, "application/pdf", "d.pdf", "r/pdf"),
		attachment(uploaded, "image/gif", "none.gif", ""),
		attachment(uploaded, "", "", "r/untyped"),
		`{"source":"UPLOADED_CONTENT","contentName":"no-ref.png"}`, `"odd"`,
	}, ",")+`]`))
	want := []hooks.FileRef{{ID: "r/video", Name: "v.mp4", Type: "video"}, {ID: "r/audio", Type: "audio"},
		{ID: "r/pdf", Name: "d.pdf", Type: "document"}, {ID: "r/untyped", Type: "document"}}
	if err != nil || !reflect.DeepEqual(got.Files, want) {
		t.Errorf("files = %+v, %v, want %+v", got, err, want)
	}
	if got, err := ad.Normalize(nil, message(`"space":{"name":"spaces/S"},`, `"attachment":`+attachment(uploaded, "image/png", "a.png", "r/a"))); err != nil ||
		got.Files != nil {
		t.Errorf("an attachment that is no list: %+v, %v", got, err)
	}
	for name, body := range map[string]string{
		"a message with no name": `{"chat":{"messagePayload":{"space":{"name":"spaces/S"},"message":{"text":"hi"}}}}`,
		"a card click":           `{"chat":{"buttonClickedPayload":{"message":{"name":"spaces/S/messages/m"}}}}`,
		"a removal":              `{"chat":{"removedFromSpacePayload":{"space":{"name":"spaces/S"}}}}`,
		"nothing of chat":        `{"commonEventObject":{}}`,
	} {
		got, err := ad.Normalize(nil, []byte(body))
		if err != nil || got.Type != "event" || len(got.Fields) != 0 || got.Actor != (hooks.Party{}) {
			t.Errorf("%s: %+v, %v, want an event naming nobody", name, got, err)
		}
	}
	const marker = "MARKER-qd1r-never-printed"
	cmd := exec.Command(filepath.Join(home, "sources", ad.D.Name, ad.D.Hook.Normalize[0]))
	cmd.Stdin = strings.NewReader(`{"headers":{},"body":"` + marker + `"}`)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	if err == nil || !strings.Contains(out.String(), "google-chat event is not an object") || strings.Contains(out.String(), marker) {
		t.Errorf("a body that is no object: %v, %q, want the one fixed line", err, out.String())
	}
}

// A delivery signed as Chat signs one is heard from a mapped sender: a
// mention reaches the crew member who is the app by the key app, and a
// direct message reaches it whole. The same message again, with a fresh
// token, is one delivery, and no token is kept. An event that is no message
// offers no mapping card, and an unmapped sender's message is held on the
// operator's card. An upload in a kept message is then fetched into the blob
// store by thread file, with the token chat-mint makes of the app's key.
func TestGoogleChatPackHearsASignedDelivery(t *testing.T) {
	needPackTools(t)
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl is not installed, and chat-mint signs with it")
	}
	ctx := context.Background()
	key := jwtKeys()[0]
	keys := newJWTServer(t, key)
	_, text, dir := googleChatParse(t)
	if !strings.Contains(text, googleChatJWKS) {
		t.Fatal("the declaration names no keys address to point at the stand-in")
	}
	const minted = "ya29.MARKER-minted-chat"
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("p"), 100)...)
	api := &chatStandIn{token: minted, uploads: map[string]chatUpload{
		chatDM + "/attachments/HHHH": {data: png},
		chatDM + "/attachments/OVER": {data: bytes.Repeat([]byte("o"), 10000)},
	}}
	chat := httptest.NewServer(api)
	defer chat.Close()
	args := chatShims(t, chat.URL+"/token")
	text = strings.Replace(text, googleChatJWKS, keys.srv.URL, 1)
	text = strings.Replace(text, "base: https://chat.googleapis.com", "base: "+chat.URL, 1)
	d, err := source.Parse("google-chat.yaml", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	// The yard's home holds the commands, and the store reads the mint from
	// it as the yard's does.
	home := t.TempDir()
	if err := d.CopyCommandFiles(dir, home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(home, "sources", d.Name))
	st, own := storetest.NewOwnedIn(t, home)
	r := &depot{st: st, own: own, rc: hooks.NewReceiver(own, home, nil), home: home}
	r.srv = httptest.NewServer(r.rc.Handler())
	t.Cleanup(r.srv.Close)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = r.st.PutSource(ctx, "google-chat.yaml", text, "me")
	must(err)
	der, err := x509.MarshalPKCS8PrivateKey(jwtKeys()[1].key)
	must(err)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	envFile := filepath.Join(home, "chat.env")
	must(os.WriteFile(envFile, []byte("GOOGLE_CHAT_CLIENT_EMAIL=yardr-chat@chat-example.iam.gserviceaccount.com\n"+
		"GOOGLE_CHAT_PRIVATE_KEY="+strings.ReplaceAll(pemText, "\n", `\n`)+"\n"), 0o600))
	_, err = r.st.SetSource(ctx, "google-chat", store.SourceEnvFile, envFile, "me")
	must(err)
	must(r.st.SetSetting(ctx, store.BlobMaxSetting, "8192", "me"))
	secretFile := filepath.Join(home, "chat.secret")
	must(os.WriteFile(secretFile, []byte(jwtEmail+"\n"), 0o600))
	_, err = r.st.PutHook(ctx, store.Hook{Name: "google-chat", Source: "google-chat", SecretFile: secretFile}, "me")
	must(err)
	must(r.st.SetSetting(ctx, store.HookPublicURLSetting, jwtHooks, "me"))
	for _, user := range []string{"op", "ada"} {
		_, err = r.st.AddUser(ctx, user, "op")
		must(err)
	}
	must(r.st.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	_, err = r.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster"}, "op")
	must(err)
	// Who is who, and the subscriptions, as SETUP.md has them.
	must(r.st.SetIdentity(ctx, "ada", "google-chat", store.Identity{ID: chatAda}, "op"))
	must(r.st.SetIdentity(ctx, "yardmaster", "google-chat", store.Identity{Key: "app"}, "op"))
	must(r.st.AddSubscription(ctx, "yardmaster", store.Subscription{Source: "google-chat",
		Scope: store.ScopeMentions, Where: map[string]string{"type": "message"}}, "yardmaster"))
	must(r.st.AddSubscription(ctx, "yardmaster", store.Subscription{Source: "google-chat",
		Scope: store.ScopeAll, Where: map[string]string{"type": "message", "room": "dm"}}, "yardmaster"))

	var tokens []string
	post := func(name string, body []byte, at time.Time) {
		t.Helper()
		token := key.sign(t, at, func(c jwt.MapClaims) { c["aud"] = jwtHooks + "/google-chat" })
		tokens = append(tokens, token, "stand-in-user-id-token", "stand-in-user-oauth-token")
		body = bytes.ReplaceAll(body, []byte("stand-in-token"), []byte(token))
		if code := r.post(t, "/hooks/google-chat", body, map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}); code != 200 {
			t.Fatalf("%s: answered %d", name, code)
		}
	}
	send := func(name string, at time.Time) {
		t.Helper()
		post(name, fixture(t, "google_chat_"+name+".json"), at)
	}
	counts := func(when string, events, inbox int) {
		t.Helper()
		page, err := r.st.Inbox(ctx, "yardmaster", 0)
		must(err)
		if got := len(r.hookEvents(t)); got != events || page.Total != inbox {
			t.Fatalf("%s: %d hook events and %d in the yardmaster's inbox, want %d and %d", when, got, page.Total, events, inbox)
		}
	}
	now := time.Now()
	send("mention_space", now)
	counts("a mention", 1, 1)
	send("mention_space", now.Add(time.Second))
	counts("the same message again", 1, 1)
	send("message_dm", now)
	counts("a direct message", 2, 2)
	for _, e := range r.hookEvents(t) {
		if got := speakerOf(t, e); got != "ada" {
			t.Errorf("speaker = %q, want ada", got)
		}
		payload, err := r.st.HookPayload(ctx, e.Seq)
		must(err)
		raw, err := json.Marshal(e)
		must(err)
		for _, token := range tokens {
			if strings.Contains(string(payload), token) || strings.Contains(string(raw), token) {
				t.Errorf("a token was kept with delivery %d", e.Seq)
			}
		}
	}

	send("added_to_space", now)
	counts("an event", 2, 2)
	if q, err := r.st.UserAsks(ctx, "op", "op"); err != nil || len(q.Open) != 0 {
		t.Fatalf("open asks after an event = %+v, %v, want none", q, err)
	}
	send("reply_thread", now)
	counts("an unmapped sender", 2, 2)
	card := heldCard(t, r, chatHal)
	if want := "A message reached google-chat from " + chatHal + " in channel " + chatRoom + ". Who is this?"; card.Question != want || card.Identity.Held != 1 {
		t.Errorf("the card asks %q holding %d, want %q holding 1", card.Question, card.Identity.Held, want)
	}

	// The upload of a direct message is fetched once it is answered; a Drive
	// file is not; and an upload over the yard's limit is not taken, and
	// leaves nothing where it was written.
	files := func() []store.BlobRef {
		t.Helper()
		r.rc.Wait()
		events := r.hookEvents(t)
		got, err := r.st.DeliveryFiles(ctx, events[len(events)-1].Seq)
		must(err)
		return got
	}
	send("upload", now)
	got := files()
	if len(got) != 1 || got[0].NotTaken != "" || got[0].Name != "shed.png" || got[0].Kind() != "image" || got[0].Bytes != int64(len(png)) {
		t.Fatalf("the upload's files = %+v", got)
	}
	if kept, err := os.ReadFile(r.own.BlobPath(got[0].Hash)); err != nil || !bytes.Equal(kept, png) {
		t.Fatalf("the upload's blob: %q, %v", kept, err)
	}
	send("drive_file", now)
	if got := files(); got != nil {
		t.Errorf("a Drive file: %+v", got)
	}
	over := bytes.ReplaceAll(fixture(t, "google_chat_upload.json"), []byte("GGGG.GGGG"), []byte("MMMM.MMMM"))
	post("over", bytes.ReplaceAll(over, []byte(chatDM+"/attachments/HHHH"), []byte(chatDM+"/attachments/OVER")), now)
	if got := files(); len(got) != 1 || got[0].Hash != "" || !strings.Contains(got[0].NotTaken, "over the limit of 8192 bytes") {
		t.Errorf("an upload over the limit = %+v", got)
	}
	if left, err := os.ReadDir(filepath.Join(home, "tmp")); err != nil || len(left) != 0 {
		t.Errorf("left where the files were written: %v, %v", left, err)
	}
	var fetched []string
	asked, _ := api.sent()
	for _, a := range asked {
		if name, ok := strings.CutPrefix(a.path, "/v1/media/"); ok {
			fetched = append(fetched, name)
		}
	}
	if want := []string{chatDM + "/attachments/HHHH", chatDM + "/attachments/OVER"}; !slices.Equal(fetched, want) {
		t.Errorf("media.download was asked for %q, want %q", fetched, want)
	}
	noted, err := os.ReadFile(args)
	must(err)
	if strings.Contains(string(noted), "MARKER") || strings.Contains(string(noted), "PRIVATE KEY") {
		t.Error("the app's token or key was an argument of a program")
	}
}
