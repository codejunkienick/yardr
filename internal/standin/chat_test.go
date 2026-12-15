package standin

import (
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"yardr.dev/yardr/packs"
)

// The Chat stand-in behind its proxy, reached as Google is by the google-chat
// connector's own commands: given the proxy and the stand-in's authority in
// SSL_CERT_FILE, and nothing of the declaration or the scripts changed. The
// event it sends verifies with the keys it publishes, the mint's token is one
// the Chat API takes, a reply lands in the event's thread and once, a file
// comes down with and without its length said, and what Google refuses is
// refused.
func TestChat(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"sh", "bash", "openssl", "curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed, and the pack's commands run it")
		}
	}
	c, err := NewChat()
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewUnstartedServer(c.Handler())
	api.TLS = c.TLSConfig()
	api.StartTLS()
	defer api.Close()
	proxy := httptest.NewServer(c.Proxy(api.Listener.Addr().String()))
	defer proxy.Close()

	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, name := range []string{"chat-mint", "thread"} {
		data, err := fs.ReadFile(packs.FS, "google-chat/google-chat/"+name)
		if err != nil {
			t.Fatal(err)
		}
		write(name, data)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "HTTPS_PROXY=" + proxy.URL, "https_proxy=" + proxy.URL,
		"SSL_CERT_FILE=" + write("ca.pem", c.CA()), "YARDR_SOURCE_BASE=https://chat.googleapis.com"}
	// run runs a command of the pack with in on its stdin and reads the JSON
	// it prints into out; it is what the command said where it failed.
	run := func(in any, out any, extra []string, argv ...string) string {
		t.Helper()
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env, cmd.Stdin = append(slices.Clone(env), extra...), strings.NewReader(string(data))
		var stderr strings.Builder
		cmd.Stderr = &stderr
		printed, err := cmd.Output()
		if err != nil {
			return stderr.String()
		}
		if err := json.Unmarshal(printed, out); err != nil {
			t.Fatalf("%v printed %q: %v", argv, printed, err)
		}
		return ""
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(c.CA())
	proxied, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxied), TLSClientConfig: &tls.Config{RootCAs: pool}}}
	defer client.CloseIdleConnections()
	answer := func(method, address, token, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, address, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}

	// The event is posted to the hook's address, signed for it.
	var header string
	var event []byte
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		event, _ = io.ReadAll(r.Body)
		_, _ = io.WriteString(w, "{}\n")
	}))
	defer hook.Close()
	ctx := context.Background()
	sent, err := c.Send(ctx, hook.URL, ChatEvent{User: "111", Name: "Ada", Space: ChatDM, Text: "can the shed land?", FileName: "shed.png", File: []byte("the shed")})
	if err != nil || sent.Status != http.StatusOK || sent.Answer != "{}" {
		t.Fatalf("sent %+v: %v", sent, err)
	}
	var body struct {
		AuthorizationEventObject struct{ SystemIDToken string }
		Chat                     struct {
			MessagePayload struct {
				Message struct {
					Name, Text string
					Thread     struct{ Name string }
					Attachment []struct {
						ContentType       string
						AttachmentDataRef struct{ ResourceName string }
					}
				}
			}
		}
	}
	if err := json.Unmarshal(event, &body); err != nil {
		t.Fatal(err)
	}
	m := body.Chat.MessagePayload.Message
	if body.AuthorizationEventObject.SystemIDToken != header || m.Name != sent.Message || m.Thread.Name != sent.Thread ||
		m.Text != "can the shed land?" || len(m.Attachment) != 1 || m.Attachment[0].ContentType != "image/png" {
		t.Fatalf("event = %s", event)
	}
	status, keys := answer(http.MethodGet, "https://www.googleapis.com/oauth2/v3/certs", "", "")
	var set struct {
		Keys []struct{ N, E string }
	}
	if err := json.Unmarshal([]byte(keys), &set); err != nil || status != http.StatusOK || len(set.Keys) != 1 {
		t.Fatalf("keys %d %s: %v", status, keys, err)
	}
	n, _ := base64.RawURLEncoding.DecodeString(set.Keys[0].N)
	e, _ := base64.RawURLEncoding.DecodeString(set.Keys[0].E)
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(header, claims, func(*jwt.Token) (any, error) {
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, nil
	}, jwt.WithIssuer("https://accounts.google.com"), jwt.WithAudience(hook.URL), jwt.WithExpirationRequired()); err != nil || claims["email"] != ChatAddOnEmail {
		t.Fatalf("token claims %v: %v", claims, err)
	}

	// The pack's mint, with the key's two values as the file holds them.
	email, key := c.Key()
	if strings.Contains(key, "\n") || !strings.Contains(key, `\n`) {
		t.Fatalf("the key is not as it stands between its quotes: %q", key)
	}
	var minted struct{ Token string }
	if said := run(map[string]any{"inputs": map[string]string{"GOOGLE_CHAT_CLIENT_EMAIL": email, "GOOGLE_CHAT_PRIVATE_KEY": key}}, &minted, nil,
		"sh", filepath.Join(dir, "chat-mint")); said != "" || minted.Token == "" {
		t.Fatalf("mint: %s", said)
	}
	token := []string{"GOOGLE_CHAT_TOKEN=" + minted.Token}
	thread := func(verb string, in map[string]any, out any) string {
		t.Helper()
		return run(in, out, token, "bash", filepath.Join(dir, "thread"), verb)
	}

	// A reply lands in the message's thread, once, and is found by its key.
	var first, again, found struct{ ID string }
	for _, out := range []any{&first, &again} {
		if said := thread("reply", map[string]any{"thread": sent.Thread, "key": "k-1", "body": "on Monday"}, out); said != "" {
			t.Fatal(said)
		}
	}
	if said := thread("posted", map[string]any{"thread": sent.Thread, "key": "k-1"}, &found); said != "" {
		t.Fatal(said)
	}
	posted := c.Posted()
	if len(posted) != 1 || posted[0].Thread != sent.Thread || posted[0].Text != "on Monday" || first.ID == "" || again.ID != first.ID || found.ID != first.ID {
		t.Fatalf("posted %+v, ids %q %q %q", posted, first.ID, again.ID, found.ID)
	}

	// A file comes down, with its length said and not.
	sized := m.Attachment[0].AttachmentDataRef.ResourceName
	sizeless, err := c.Send(ctx, hook.URL, ChatEvent{User: "111", Name: "Ada", Space: ChatRoom, Text: "the plan", FileName: "plan.txt", File: []byte("a shed"), Sizeless: true})
	if err != nil {
		t.Fatal(err)
	}
	body.Chat.MessagePayload.Message.Attachment = nil
	if err := json.Unmarshal(event, &body); err != nil || !strings.HasPrefix(body.Chat.MessagePayload.Message.Text, "@yardr ") {
		t.Fatalf("event of %+v = %s", sizeless, event)
	}
	for _, tc := range []struct {
		resource, want string
		length         int64
	}{{sized, "the shed", 8}, {body.Chat.MessagePayload.Message.Attachment[0].AttachmentDataRef.ResourceName, "a shed", -1}} {
		var got struct{ Path string }
		if said := thread("file", map[string]any{"ref": map[string]string{"id": tc.resource, "name": "x.bin"}, "dir": dir, "max_bytes": 100}, &got); said != "" {
			t.Fatal(said)
		}
		if data, err := os.ReadFile(got.Path); err != nil || string(data) != tc.want {
			t.Errorf("%s came down as %q: %v", tc.resource, data, err)
		}
		req, err := http.NewRequest(http.MethodGet, "https://chat.googleapis.com/v1/media/"+tc.resource+"?alt=media", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+minted.Token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.ContentLength != tc.length {
			t.Errorf("%s was answered with length %d, want %d", tc.resource, resp.ContentLength, tc.length)
		}
	}

	const chat = "https://chat.googleapis.com/v1/"
	for _, tc := range []struct {
		method, address, token, body string
		status                       int
	}{
		{http.MethodGet, chat + "spaces", minted.Token, "", http.StatusOK},
		{http.MethodGet, chat + "spaces", "another", "", http.StatusUnauthorized},
		{http.MethodPost, chat + "spaces/ELSEWHERE/messages", minted.Token, `{"text":"hi"}`, http.StatusForbidden},
		{http.MethodGet, chat + ChatDM + "/messages/client-none", minted.Token, "", http.StatusNotFound},
		{http.MethodGet, chat + "media/" + ChatDM + "/attachments/none?alt=media", minted.Token, "", http.StatusNotFound},
		{http.MethodPost, "https://oauth2.googleapis.com/token", "", "grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Ajwt-bearer&assertion=x", http.StatusBadRequest},
	} {
		if status, said := answer(tc.method, tc.address, tc.token, tc.body); status != tc.status {
			t.Errorf("%s %s: %d %s, want %d", tc.method, tc.address, status, said, tc.status)
		}
	}

	// The proxy carries nothing else.
	if _, err := client.Get("https://mail.google.com/"); err == nil {
		t.Error("the proxy carried a host the stand-in does not serve")
	}
	if got := c.Refused(); !slices.Equal(got, []string{"CONNECT mail.google.com:443"}) {
		t.Errorf("refused = %q", got)
	}
}
