package cli

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/packs"
)

// setupCard is a secret card SETUP.md has the yardmaster file: what follows
// "yardr bead ask <bead> -" on its command line, and the text on its stdin.
type setupCard struct {
	flags []string
	text  string
}

// setupSecretCards reads the secret cards out of a connector's setup notes,
// the indentation of a list item's code block taken off.
func setupSecretCards(t *testing.T, setup string) []setupCard {
	t.Helper()
	var cards []setupCard
	lines := strings.Split(setup, "\n")
	for i := 0; i < len(lines); i++ {
		command, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "yardr bead ask <bead> - --secret ")
		if !ok {
			continue
		}
		indent := lines[i][:len(lines[i])-len(strings.TrimLeft(lines[i], " "))]
		flags, ok := strings.CutSuffix(command, " <<'ASK'")
		if !ok {
			t.Fatalf("the card %q takes its text from no ASK heredoc", lines[i])
		}
		card := setupCard{flags: append([]string{"--secret"}, strings.Fields(flags)...)}
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) != "ASK"; i++ {
			card.text += strings.TrimPrefix(lines[i], indent) + "\n"
		}
		cards = append(cards, card)
	}
	return cards
}

// SETUP.md's step 7, end to end against stand-ins: the two secret cards it
// has the yardmaster file parse and ask for the key account's address and
// private key, the answers go to the source's file and the yardmaster's, and
// yardr source check makes a token with that key, by the mint command the
// declaration brings, and lists the app's spaces with it. The key is given
// as a key file holds it, its line breaks and its = written as JSON escapes.
func TestPackGoogleChatSecretCardsProveTheKey(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"openssl", "curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed, and the connector's mint runs it")
		}
	}
	const (
		email  = "yardr-chat@chat-example.iam.gserviceaccount.com"
		access = "ya29.c.chat-stand-in-access-token"
	)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	quoted, err := json.Marshal(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
	if err != nil {
		t.Fatal(err)
	}
	value := strings.ReplaceAll(strings.Trim(string(quoted), `"`), "=", `\u003d`)

	// The token endpoint takes an assertion the key's public half verifies
	// and nothing else, and the Chat API takes the token it gave.
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		claims := jwt.MapClaims{}
		if _, err := jwt.ParseWithClaims(form.Get("assertion"), claims, func(*jwt.Token) (any, error) { return &key.PublicKey, nil },
			jwt.WithValidMethods([]string{"RS256"})); err != nil || claims["iss"] != email {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"`+access+`","expires_in":3599}`)
	}))
	defer tokens.Close()
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/spaces" || r.Header.Get("Authorization") != "Bearer "+access {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"spaces":[{"name":"spaces/AAAAAAAAAAA","spaceType":"SPACE","displayName":"ops"}]}`)
	}))
	defer chat.Close()

	// The yard's home holds its store, as a yard's does, so that the files
	// the answers write and the command copies are under one directory.
	home := t.TempDir()
	st := storetest.Open(t, filepath.Join(home, "yard.db"))
	ctx := context.Background()
	if err := st.SetSetting(ctx, store.OperatorSetting, "me", "me"); err != nil {
		t.Fatal(err)
	}
	a := &app{st: st, actor: "me", cfg: &config.Config{Home: home}}
	if _, err := a.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir(), Config: map[string]any{"kind": "claude"}}, "me"); err != nil {
		t.Fatal(err)
	}
	// The connector as the yard installed it, with its base at the stand-in
	// and its mint sent to the stand-in's token endpoint.
	dir := t.TempDir()
	sub, err := fs.Sub(packs.FS, "google-chat")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dir, sub); err != nil {
		t.Fatal(err)
	}
	decl := filepath.Join(dir, "google-chat.yaml")
	text, err := os.ReadFile(decl)
	if err != nil {
		t.Fatal(err)
	}
	const base = "base: https://chat.googleapis.com\n"
	if !strings.Contains(string(text), base) {
		t.Fatal("the declaration has no base to point at the stand-in")
	}
	if err := os.WriteFile(decl, []byte(strings.Replace(string(text), base, "base: "+chat.URL+"\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{"normalize", "thread", "chat-mint"} {
		if err := os.Chmod(filepath.Join(dir, "google-chat", script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := run(t, a.sourceCmd(), "add", decl); err != nil {
		t.Fatal(err)
	}
	mint, err := filepath.Abs(filepath.Join(dir, "google-chat", "chat-mint"))
	if err != nil {
		t.Fatal(err)
	}
	scripttest.Write(t, filepath.Join(a.cfg.Home, "sources", "google-chat", "google-chat", "chat-mint"),
		fmt.Sprintf("GOOGLE_TOKEN_ENDPOINT='%s' exec '%s'\n", tokens.URL, mint))

	b, err := a.st.CreateBead(ctx, store.NewBead{Title: "Set up Google Chat"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	setup, err := fs.ReadFile(packs.FS, "google-chat/SETUP.md")
	if err != nil {
		t.Fatal(err)
	}
	cards := setupSecretCards(t, string(setup))
	if len(cards) != 2 {
		t.Fatalf("SETUP.md has %d secret cards, want the source's and the yardmaster's", len(cards))
	}
	yard := &app{st: a.st, actor: "yardmaster", cfg: a.cfg}
	answer := "GOOGLE_CHAT_CLIENT_EMAIL=" + email + "\nGOOGLE_CHAT_PRIVATE_KEY=" + value + "\n"
	for i, card := range cards {
		c := yard.beadCmd()
		c.SetIn(strings.NewReader(card.text))
		out, err := run(t, c, append([]string{"ask", b.ID, "-"}, card.flags...)...)
		if err != nil || !strings.Contains(out, "GOOGLE_CHAT_CLIENT_EMAIL") || !strings.Contains(out, "GOOGLE_CHAT_PRIVATE_KEY") {
			t.Fatalf("card %d: %v\n%s", i+1, err, out)
		}
		// The ask's number is the second word of what it printed.
		number := strings.Fields(out)[1]
		out, err = answerFrom(t, a, answer, b.ID, number, "--secret")
		if err != nil || strings.Contains(out, "PRIVATE KEY-----") {
			t.Fatalf("answer %d: %v\n%s", i+1, err, out)
		}
	}
	member, err := a.st.GetCrew(ctx, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	mine, err := os.ReadFile(member.Config["env_file"].(string))
	if err != nil || !strings.Contains(string(mine), "GOOGLE_CHAT_CLIENT_EMAIL="+email) || !strings.Contains(string(mine), "GOOGLE_CHAT_PRIVATE_KEY=") {
		t.Fatalf("the yardmaster's file does not hold the key: %v", err)
	}

	out, err := run(t, a.sourceCmd(), "check", "google-chat")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"google-chat: check call spaces (GET /v1/spaces): 200 in ",
		"spaces/AAAAAAAAAAA",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("source check lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, access) || strings.Contains(out, "PRIVATE KEY-----") {
		t.Errorf("source check shows a secret:\n%s", out)
	}
}
