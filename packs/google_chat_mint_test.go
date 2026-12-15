package packs_test

// chat-mint, the mint command the google-chat declaration brings
// (credential.mint_command), against a stand-in token endpoint on loopback.
// The assertion it sends is checked with the key's public half, and neither
// the key nor the assertion is printed or handed to a program as an argument.
// No test reaches Google.

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"yardr.dev/yardr/internal/scripttest"
)

const (
	chatEmail  = "yardr-chat@chat-example.iam.gserviceaccount.com"
	chatAccess = "ya29.c.chat-stand-in-access-token"
)

// chatKey is one RSA key for the tests of this file, as a service account's.
var chatKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })

// chatKeyValue is the key as a key file's private_key holds it, the JSON
// string between its quotes (each line break the two characters \n, and here
// its slashes as \/, which JSON also allows), with the PEM it stands for and
// the public half.
func chatKeyValue(t *testing.T) (value, pemText string, public *rsa.PublicKey) {
	t.Helper()
	key, err := chatKey()
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pemText = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	quoted, err := json.Marshal(pemText)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(strings.Trim(string(quoted), `"`), "/", `\/`), pemText, &key.PublicKey
}

// chatTokens is a stand-in https://oauth2.googleapis.com/token: it keeps the
// forms it was sent and their content types, and answers as mode says.
type chatTokens struct {
	mu    sync.Mutex
	mode  string
	forms []url.Values
	types []string
}

func (c *chatTokens) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	c.mu.Lock()
	c.forms = append(c.forms, form)
	c.types = append(c.types, r.Header.Get("Content-Type"))
	mode := c.mode
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch mode {
	case "refused": // an answer that repeats what it was sent
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write(body)
	case "error":
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"internal"}`)
	case "no-token":
		_, _ = io.WriteString(w, `{"token_type":"Bearer","expires_in":3599}`)
	case "odd-token":
		_, _ = io.WriteString(w, `{"access_token":"has space","expires_in":3599}`)
	case "no-lifetime":
		_, _ = io.WriteString(w, `{"access_token":"`+chatAccess+`"}`)
	default:
		_, _ = io.WriteString(w, `{"access_token":"`+chatAccess+`","expires_in":3599,"token_type":"Bearer"}`)
	}
}

func (c *chatTokens) answer(mode string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mode = mode
}

// sent are the forms and content types the endpoint got.
func (c *chatTokens) sent() ([]url.Values, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]url.Values(nil), c.forms...), append([]string(nil), c.types...)
}

// chatMint runs the script as the core does, {inputs, scope} on stdin, with
// the endpoint in its environment and bin, where there is one, ahead on PATH.
func chatMint(t *testing.T, inputs map[string]string, endpoint, bin string) (stdout, stderr string, err error) {
	t.Helper()
	for _, tool := range []string{"openssl", "curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed, and chat-mint runs it")
		}
	}
	stdin, err := json.Marshal(map[string]any{"inputs": inputs, "scope": "spaces/AAAAAAAAAAA/threads/EEEE"})
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	if bin != "" {
		path = bin + string(os.PathListSeparator) + path
	}
	cmd := exec.Command("./google-chat/google-chat/chat-mint")
	cmd.Env = []string{"PATH=" + path, "HOME=" + t.TempDir(), "GOOGLE_TOKEN_ENDPOINT=" + endpoint}
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}

// chatSecrets are the pieces of the key that no output or argument may hold:
// its value as the card holds it and each line of the PEM between its
// markers.
func chatSecrets(value, pemText string) []string {
	lines := strings.Split(strings.TrimSpace(pemText), "\n")
	return append([]string{value}, lines[1:len(lines)-1]...)
}

// A good exchange: the form is the JWT bearer grant, its assertion verifies
// with the key's public half and holds the design's claims (section 3.3) and
// no sub, and the answer is the endpoint's token, expiring when it says.
// Nothing of the key or the assertion is printed. The key is taken as a key
// file holds it, and with real line breaks.
func TestChatMintSignsAndExchanges(t *testing.T) {
	endpoint := &chatTokens{}
	srv := httptest.NewServer(endpoint)
	defer srv.Close()
	value, pemText, public := chatKeyValue(t)
	for i, tc := range []struct{ name, key string }{
		{"as the key file holds it", value},
		{"with real line breaks", strings.TrimSpace(pemText)},
	} {
		before := time.Now().Add(-time.Second)
		stdout, stderr, err := chatMint(t, map[string]string{"GOOGLE_CHAT_CLIENT_EMAIL": chatEmail, "GOOGLE_CHAT_PRIVATE_KEY": tc.key}, srv.URL, "")
		if err != nil || stderr != "" {
			t.Fatalf("%s: %v, stderr %q", tc.name, err, stderr)
		}
		var answer struct {
			Token     string    `json:"token"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		if err := json.Unmarshal([]byte(stdout), &answer); err != nil || answer.Token != chatAccess {
			t.Fatalf("%s: answer = %q: %v", tc.name, stdout, err)
		}
		if left := answer.ExpiresAt.Sub(before); left < 3598*time.Second || left > 3599*time.Second+time.Minute {
			t.Fatalf("%s: expires_at %v after the call, want the endpoint's 3599 s", tc.name, left)
		}
		forms, types := endpoint.sent()
		if len(forms) != i+1 || types[i] != "application/x-www-form-urlencoded" ||
			forms[i].Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Fatalf("%s: sent %v as %v", tc.name, forms, types)
		}
		assertion := forms[i].Get("assertion")
		claims := jwt.MapClaims{}
		token, err := jwt.ParseWithClaims(assertion, claims, func(*jwt.Token) (any, error) { return public, nil },
			jwt.WithValidMethods([]string{"RS256"}))
		if err != nil {
			t.Fatalf("%s: the assertion does not verify with the key's public half: %v", tc.name, err)
		}
		if token.Header["typ"] != "JWT" {
			t.Errorf("%s: header = %v", tc.name, token.Header)
		}
		iat, _ := claims["iat"].(float64)
		exp, _ := claims["exp"].(float64)
		if claims["iss"] != chatEmail || claims["scope"] != "https://www.googleapis.com/auth/chat.bot" ||
			claims["aud"] != "https://oauth2.googleapis.com/token" || exp-iat != 3600 ||
			iat < float64(before.Unix()) || iat > float64(time.Now().Unix()) || len(claims) != 5 {
			t.Errorf("%s: claims = %v, want iss, scope chat.bot, aud, iat now and exp an hour on, and no sub", tc.name, claims)
		}
		for _, secret := range append(chatSecrets(value, pemText), assertion) {
			if strings.Contains(stdout+stderr, secret) {
				t.Errorf("%s: the output holds the key or the assertion", tc.name)
			}
		}
	}
}

// Each refusal is one fixed line and no answer: a key Google does not take,
// whose answer is not repeated; an endpoint that answers no token; an input
// that is missing or no key; and an endpoint that is not loopback, which is
// sent nothing.
func TestChatMintRefusals(t *testing.T) {
	endpoint := &chatTokens{}
	srv := httptest.NewServer(endpoint)
	defer srv.Close()
	value, pemText, _ := chatKeyValue(t)
	good := map[string]string{"GOOGLE_CHAT_CLIENT_EMAIL": chatEmail, "GOOGLE_CHAT_PRIVATE_KEY": value}
	key := func(k string) map[string]string {
		return map[string]string{"GOOGLE_CHAT_CLIENT_EMAIL": chatEmail, "GOOGLE_CHAT_PRIVATE_KEY": k}
	}
	const loopbackOnly = "chat-mint: GOOGLE_TOKEN_ENDPOINT is only allowed for a loopback test endpoint"
	const noKey = "chat-mint: cannot sign with GOOGLE_CHAT_PRIVATE_KEY: give private_key as it stands in the key file, between its quotes"
	const missing = "chat-mint: want GOOGLE_CHAT_CLIENT_EMAIL and GOOGLE_CHAT_PRIVATE_KEY among the inputs"
	for _, tc := range []struct {
		name, mode, endpoint string
		inputs               map[string]string
		want                 string
		asked                bool // whether the endpoint was sent the form
	}{
		{"a refused key", "refused", srv.URL, good, "chat-mint: Google refused the key (HTTP 400): both inputs come from one key file, and the key must not be deleted or disabled", true},
		{"a failing endpoint", "error", srv.URL, good, "chat-mint: minting a token was answered 500", true},
		{"no token", "no-token", srv.URL, good, "chat-mint: minting a token came back with no token", true},
		{"a token that is none", "odd-token", srv.URL, good, "chat-mint: minting a token came back with no token", true},
		{"no lifetime", "no-lifetime", srv.URL, good, "chat-mint: minting a token came back with no lifetime", true},
		{"no address", "", srv.URL, map[string]string{"GOOGLE_CHAT_PRIVATE_KEY": value}, missing, false},
		{"no key", "", srv.URL, map[string]string{"GOOGLE_CHAT_CLIENT_EMAIL": chatEmail}, missing, false},
		{"no inputs", "", srv.URL, nil, missing, false},
		{"a key that is none", "", srv.URL, key("not a key"), noKey, false},
		{"the key with its quotes", "", srv.URL, key(`"` + value + `"`), noKey, false},
		{"a remote endpoint", "", "https://attacker.example/token", good, loopbackOnly, false},
		{"a look-alike of loopback", "", "http://127.0.0.1.attacker.example:80", good, loopbackOnly, false},
		{"a path on loopback", "", srv.URL + "/token", good, loopbackOnly, false},
		{"nothing listening", "", "http://127.0.0.1:1", good, "chat-mint: could not reach http://127.0.0.1:1 (curl exit 7)", false},
	} {
		endpoint.answer(tc.mode)
		before, _ := endpoint.sent()
		stdout, stderr, err := chatMint(t, tc.inputs, tc.endpoint, "")
		if err == nil || stdout != "" || stderr != tc.want+"\n" {
			t.Errorf("%s: err %v, stdout %q, stderr %q, want %q", tc.name, err, stdout, stderr, tc.want)
		}
		after, _ := endpoint.sent()
		if asked := len(after) > len(before); asked != tc.asked {
			t.Errorf("%s: the endpoint was asked: %v, want %v", tc.name, asked, tc.asked)
		}
		for _, secret := range chatSecrets(value, pemText) {
			if strings.Contains(stderr, secret) {
				t.Errorf("%s: stderr holds the key", tc.name)
			}
		}
	}
}

// The key, the assertion and the token are no program's argument: openssl
// reads the key from a descriptor, curl the form from its stdin, and jq the
// inputs from its own, so that the key is none either where a person pasted
// it as the address.
func TestChatMintKeepsTheKeyOutOfArguments(t *testing.T) {
	endpoint := &chatTokens{}
	srv := httptest.NewServer(endpoint)
	defer srv.Close()
	value, pemText, _ := chatKeyValue(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "arguments")
	for _, tool := range []string{"openssl", "curl", "jq"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Skip(tool + " is not installed, and chat-mint runs it")
		}
		scripttest.Write(t, filepath.Join(bin, tool), fmt.Sprintf("printf '%%s\\n' %s \"$@\" >>'%s'\nexec '%s' \"$@\"\n", tool, log, real))
	}
	_, stderr, err := chatMint(t, map[string]string{"GOOGLE_CHAT_CLIENT_EMAIL": chatEmail, "GOOGLE_CHAT_PRIVATE_KEY": value}, srv.URL, bin)
	if err != nil {
		t.Fatalf("mint: %v\n%s", err, stderr)
	}
	if _, _, err := chatMint(t, map[string]string{"GOOGLE_CHAT_CLIENT_EMAIL": value, "GOOGLE_CHAT_PRIVATE_KEY": chatEmail}, srv.URL, bin); err == nil {
		t.Fatal("the two inputs swapped minted a token")
	}
	args, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("the stand-ins were not run: %v", err)
	}
	for _, tool := range []string{"openssl", "curl", "jq"} {
		if !strings.Contains("\n"+string(args), "\n"+tool+"\n") {
			t.Errorf("no argument list of %s was recorded", tool)
		}
	}
	forms, _ := endpoint.sent()
	for _, secret := range append(chatSecrets(value, pemText), forms[0].Get("assertion"), chatAccess) {
		if strings.Contains(string(args), secret) {
			t.Error("the key, the assertion or the token was an argument of a program")
		}
	}
}
