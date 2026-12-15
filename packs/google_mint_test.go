package packs_test

// These test google-mint, the mint command each google pack's
// declarations bring (credential.mint_command), against a fake gws on
// PATH and a fake token endpoint. No test reaches Google. The script is
// one copy per pack, since a pack is applied alone and a command's
// program is a file inside its own pack; TestGoogleMintCopiesAgree holds
// the copies to one text, and the tests run the google-mail one.

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/packs"
)

// The fake refresh credentials the fake gws exports, and the fake access
// token the fake endpoint answers: what the script must never print but
// as the answer's token.
const (
	fakeClientID     = "123456789012-abcdefghijklmnopqrstuvwxyz123456.apps.googleusercontent.com"
	fakeClientSecret = "GOCSPX-fake-client-secret-value"
	fakeRefresh      = "1//fake-refresh-token-value-0123456789abcdef"
	fakeAccess       = "ya29.fake-access-token-value"
)

// fakeGWS is a gws shaped like the real one's for the two commands the
// script runs, steered by GWS_* variables: GWS_USER (the default login's
// account, op@example.com), GWS_STATUS_EXIT and GWS_EXPORT_EXIT (a
// failing command), GWS_STATUS_BODY (no-user, bad-json, lapsed,
// token-error, plaintext, plaintext-no-file), GWS_PLAIN_CREDENTIALS
// (the file plaintext status names, default ~/.config/gws/credentials.json)
// and GWS_EXPORT (no-refresh, bad-json, weird-chars). A login
// whose refresh token Google no longer takes shows as it does in the real
// gws, whose status still exits 0: no user, token_valid false and a
// token_error whose text is GWS_TOKEN_ERROR (token-error is that key
// alone). Like the real one it notes the keyring backend on stderr, which
// the script passes over. Like the real one it reads one login from
// GOOGLE_WORKSPACE_CLI_CONFIG_DIR where that variable is set: the login is
// the fake-login and fake-refresh files in that directory (or fake-plain
// holding the path to a plain credentials.json, for which export fails as
// real gws does on a plaintext login), a fake-lapsed
// file there (holding the token_error) makes it a lapsed one, and a
// directory without them answers no login. GWS_DIR_STATUS_EXIT makes a
// run in such a directory exit with that code after it names its user,
// as a gws that dies late does. Where GWS_OBSERVE names a file,
// each command appends the config directory and credentials-file
// environment, so a test sees which login each run read.
const fakeGWS = `#!/bin/sh
echo "Using keyring backend: keyring" >&2
if [ -n "${GWS_OBSERVE:-}" ]; then echo "$1 $2 config_dir=${GOOGLE_WORKSPACE_CLI_CONFIG_DIR:-<unset>} cred_file=${GOOGLE_WORKSPACE_CLI_CREDENTIALS_FILE:-<unset>}" >> "$GWS_OBSERVE"; fi
dir=${GOOGLE_WORKSPACE_CLI_CONFIG_DIR:-}
lapsed() { printf '{\n  "auth_method": "oauth2",\n  "has_refresh_token": true,\n  "token_error": "%s",\n  "token_valid": false\n}\n' "$1"; }
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  if [ "${GWS_STATUS_EXIT:-0}" != "0" ]; then echo "Error: fake status failed" >&2; exit 1; fi
  if [ -n "$dir" ]; then
    if [ "${GWS_DIR_STATUS_BODY:-}" = "storage-plaintext" ]; then echo '{"storage":"plaintext","has_refresh_token":true}'; exit 0; fi
    if [ "${GWS_DIR_STATUS_BODY:-}" = "storage-none" ]; then echo '{"storage":"none","auth_method":"none"}'; exit 0; fi
    if [ -f "$dir/fake-lapsed" ]; then lapsed "$(cat "$dir/fake-lapsed")"; exit 0; fi
    if [ -f "$dir/fake-plain" ]; then
      printf '{\n  "user": "%s",\n  "storage": "plaintext",\n  "plain_credentials": "%s"\n}\n' "$(cat "$dir/fake-login")" "$(cat "$dir/fake-plain")"
      exit "${GWS_DIR_STATUS_EXIT:-0}"
    fi
    if [ -f "$dir/fake-login" ]; then echo "{\"user\":\"$(cat "$dir/fake-login")\"}"; exit "${GWS_DIR_STATUS_EXIT:-0}"; fi
    echo "Error: fake has no login in $dir" >&2; exit 1
  fi
  case "${GWS_STATUS_BODY:-good}" in
    no-user) echo '{"nobody":true}' ;;
    bad-json) echo '{' ;;
    lapsed) lapsed "${GWS_TOKEN_ERROR:-Token has been expired or revoked.}" ;;
    token-error) printf '{"token_error":"%s"}\n' "${GWS_TOKEN_ERROR:-Token has been expired or revoked.}" ;;
    plaintext) printf '{\n  "user": "%s",\n  "storage": "plaintext",\n  "plain_credentials": "%s"\n}\n' "${GWS_USER:-op@example.com}" "${GWS_PLAIN_CREDENTIALS:-${HOME:-}/.config/gws/credentials.json}" ;;
    plaintext-no-file) printf '{\n  "user": "%s",\n  "storage": "plaintext"\n}\n' "${GWS_USER:-op@example.com}" ;;
    *) echo "{\"user\":\"${GWS_USER:-op@example.com}\"}" ;;
  esac
  exit 0
fi
if [ "$1" = "auth" ] && [ "$2" = "export" ]; then
  if [ "$3" != "--unmasked" ]; then echo "Error: fake export wants --unmasked" >&2; exit 2; fi
  if [ "${GWS_EXPORT_EXIT:-0}" != "0" ]; then echo "Error: fake not logged in" >&2; exit 1; fi
  enc=${dir:-${HOME:-}/.config/gws}
  if [ -n "$dir" ] && [ -f "$dir/fake-plain" ]; then echo "error[auth]: No encrypted credentials found. Run 'gws auth login' first." >&2; exit 2; fi
  if [ -f "$enc/fake-refresh" ]; then echo "{\"client_id\":\"` + fakeClientID + `\",\"client_secret\":\"` + fakeClientSecret + `\",\"refresh_token\":\"$(cat "$enc/fake-refresh")\",\"type\":\"authorized_user\"}"; exit 0; fi
  if [ -n "$dir" ]; then echo "No encrypted credentials found. Run 'gws auth login' first." >&2; exit 2; fi
  case "${GWS_STATUS_BODY:-good}" in
    plaintext|plaintext-no-file) echo "error[auth]: No encrypted credentials found. Run 'gws auth login' first." >&2; exit 2 ;;
  esac
  case "${GWS_EXPORT:-good}" in
    no-refresh) echo '{"client_id":"fake-client-id","client_secret":"fake-client-secret","type":"authorized_user"}' ;;
    bad-json) echo '{' ;;
    weird-chars) echo '{"client_id":"fake-client-id","client_secret":"has space","refresh_token":"1//fake","type":"authorized_user"}' ;;
    *) echo '{"client_id":"` + fakeClientID + `","client_secret":"` + fakeClientSecret + `","refresh_token":"` + fakeRefresh + `","type":"authorized_user"}' ;;
  esac
  exit 0
fi
echo "Error: fake gws takes auth status|export, got $*" >&2
exit 2
`

// fakeToken is a fake https://oauth2.googleapis.com/token: it answers
// mode (good, bad-request, error, bad-json, no-token, weird-token) and
// keeps the forms it was sent.
type fakeToken struct {
	t     *testing.T
	mu    sync.Mutex
	mode  string
	forms []url.Values
	types []string
}

func (f *fakeToken) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, err := url.ParseQuery(string(body))
	if err != nil {
		f.t.Errorf("the endpoint was sent %q: %v", body, err)
	}
	f.mu.Lock()
	f.forms = append(f.forms, form)
	f.types = append(f.types, r.Header.Get("Content-Type"))
	mode := f.mode
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch mode {
	case "bad-request":
		w.WriteHeader(400)
		io.WriteString(w, `{"error":"invalid_grant","error_description":"Bad Request"}`)
	case "error":
		w.WriteHeader(500)
		io.WriteString(w, `{"error":"internal"}`)
	case "echo-request":
		w.WriteHeader(400)
		_, _ = w.Write(body)
	case "bad-json":
		io.WriteString(w, `{`)
	case "no-token":
		io.WriteString(w, `{"token_type":"Bearer"}`)
	case "weird-token":
		io.WriteString(w, `{"access_token":"has space","expires_in":3599}`)
	default:
		io.WriteString(w, `{"access_token":"`+tokenFor(form.Get("refresh_token"))+`","expires_in":3599,"scope":"openid","token_type":"Bearer"}`)
	}
}

// tokenFor is the access token the fake endpoint answers for a refresh
// token: the fixed fake token for the default fake login, and a token
// derived from any other refresh token, so two logins mint two tokens.
func tokenFor(refresh string) string {
	if refresh == fakeRefresh {
		return fakeAccess
	}
	return "ya29." + strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.' || r == '_' || r == '-':
			return r
		}
		return -1
	}, refresh)
}

func (f *fakeToken) sent() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.forms...)
}

func (f *fakeToken) setMode(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = mode
}

func (f *fakeToken) firstType() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.types) == 0 {
		return ""
	}
	return f.types[0]
}

// mint runs the script with stdin in an isolated pack-test environment,
// plus the endpoint and the fake's steering. The core also passes through
// the proxy and CA variables when it runs a mint_command. Extra steering
// goes in env.
func mint(t *testing.T, stdin, endpoint string, env ...string) (string, string, error) {
	t.Helper()
	return mintHome(t, t.TempDir(), stdin, endpoint, env...)
}

// mintHome runs the script as mint does, with home as its HOME, so a
// test plants a per-account login where the script derives it.
func mintHome(t *testing.T, home, stdin, endpoint string, env ...string) (string, string, error) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gws"), []byte(fakeGWS), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("./google-mail/google-mint")
	cmd.Env = append([]string{"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + home, "GOOGLE_TOKEN_ENDPOINT=" + endpoint}, env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// Additional accounts and refresh tokens beside the default encrypted
// fake login's op@example.com, including plain credentials.json logins.
const (
	adaAccount          = "ada@example.com"
	adaRefresh          = "1//fake-ada-refresh-token-value-aaaa"
	plainDefaultRefresh = "1//fake-plain-default-refresh-token-value-bbbb"
	bobAccount          = "bob@example.com"
	bobRefresh          = "1//fake-bob-refresh-token-value-cccc"
)

// writePlainCreds writes a plain authorized_user credentials.json file
// at path, in the shape gws reads when storage is plaintext.
func writePlainCreds(t *testing.T, path, refresh string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"client_id":"` + fakeClientID + `","client_secret":"` + fakeClientSecret + `","refresh_token":"` + refresh + `","type":"authorized_user"}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writePlainLogin plants a fake plaintext gws login in account's own
// directory under home: status answers user with storage plaintext and
// plain_credentials pointing at credsPath (default credentials.json in
// that directory), and export fails as real gws does. When refresh is
// non-empty, credsPath is written with those credentials.
func writePlainLogin(t *testing.T, home, account, user, credsPath, refresh string) string {
	t.Helper()
	dir := filepath.Join(home, ".config", "gws-accounts", account)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if credsPath == "" {
		credsPath = filepath.Join(dir, "credentials.json")
	}
	if err := os.WriteFile(filepath.Join(dir, "fake-login"), []byte(user+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fake-plain"), []byte(credsPath+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if refresh != "" {
		writePlainCreds(t, credsPath, refresh)
	}
	return dir
}

// writeLogin plants a fake gws login in account's own directory under
// home, as gws auth login with that config directory would: the login
// answers user, with refresh as its refresh token, or no export where
// refresh is empty.
func writeLogin(t *testing.T, home, account, user, refresh string) string {
	t.Helper()
	dir := filepath.Join(home, ".config", "gws-accounts", account)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fake-login"), []byte(user+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if refresh != "" {
		if err := os.WriteFile(filepath.Join(dir, "fake-refresh"), []byte(refresh), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// lapseLogin makes the login writeLogin planted in dir a lapsed one: gws
// answers its status with no user and tokenError, as it does for a
// refresh token Google no longer takes.
func lapseLogin(t *testing.T, dir, tokenError string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "fake-lapsed"), []byte(tokenError), 0o600); err != nil {
		t.Fatal(err)
	}
}

// filesUnder lists every file under dir, relative, so a test holds that
// the script wrote none beside what the test planted: no refresh
// credential reaches a file.
func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	if err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			out = append(out, rel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func stdinFor(account, scope string) string {
	return `{"inputs":{"GOOGLE_ACCOUNT":"` + account + `"},"scope":"` + scope + `"}`
}

// A good exchange: the token of the endpoint's answer, expiring when it
// says, asked for with the grant and the three refresh credentials, and
// nothing on stderr. The fake gws is on PATH ahead of any real one, so
// where this machine holds the operator's gws the answer still comes
// from the fake: the endpoint got the fake secrets.
func TestGoogleMintGoodExchange(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	before := time.Now()
	stdout, stderr, err := mint(t, stdinFor("op@example.com", ""), srv.URL)
	if err != nil {
		t.Fatalf("mint: %v\n%s", err, stderr)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	var o struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal([]byte(stdout), &o); err != nil || o.Token != fakeAccess {
		t.Fatalf("answer = %q: %v", stdout, err)
	}
	expires, err := time.Parse(time.RFC3339, o.ExpiresAt)
	if err != nil || expires.Before(before.Add(3599*time.Second).Add(-2*time.Minute)) || expires.After(before.Add(3599*time.Second).Add(2*time.Minute)) {
		t.Fatalf("expires_at = %q", o.ExpiresAt)
	}
	forms := endpoint.sent()
	if len(forms) != 1 {
		t.Fatalf("exchanges: %d, want 1", len(forms))
	}
	if got := forms[0]; got.Get("grant_type") != "refresh_token" || got.Get("client_id") != fakeClientID || got.Get("client_secret") != fakeClientSecret || got.Get("refresh_token") != fakeRefresh {
		t.Fatalf("form = %v", got)
	}
	if got := endpoint.firstType(); got != "application/x-www-form-urlencoded" {
		t.Fatalf("content type = %q", got)
	}
	for _, secret := range []string{fakeClientID, fakeClientSecret, fakeRefresh} {
		if strings.Contains(stdout, secret) {
			t.Errorf("the answer holds %q", secret)
		}
	}
}

// Encrypted and plaintext logins each mint their own token, for both the
// default directory and a per-account one: each exchange carries its own
// refresh token and each answer its own access token. A third mint has
// the default login's token lapsed; that login names no one, and ada's
// own login, which is good, still mints. The observe file holds which
// login each gws run read: encrypted logins call auth export, while
// plaintext logins read plain_credentials directly and never call export
// (which fakeGWS refuses as real gws does). Afterwards the home holds
// nothing the script wrote: no refresh credential reaches a file.
func TestGoogleMintTwoAccounts(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	home := t.TempDir()
	writePlainCreds(t, filepath.Join(home, ".config", "gws", "credentials.json"), plainDefaultRefresh)
	adaDir := writeLogin(t, home, adaAccount, adaAccount, adaRefresh)
	bobDir := writePlainLogin(t, home, bobAccount, bobAccount, "", bobRefresh)
	observe := filepath.Join(t.TempDir(), "observe")
	for _, tc := range []struct {
		account, refresh string
		env              []string
	}{
		{"op@example.com", fakeRefresh, nil},
		{adaAccount, adaRefresh, nil},
		{adaAccount, adaRefresh, []string{"GWS_STATUS_BODY=lapsed"}},
		{"op@example.com", plainDefaultRefresh, []string{"GWS_STATUS_BODY=plaintext"}},
		{bobAccount, bobRefresh, nil},
	} {
		stdout, stderr, err := mintHome(t, home, stdinFor(tc.account, ""), srv.URL, append([]string{"GWS_OBSERVE=" + observe}, tc.env...)...)
		if err != nil {
			t.Fatalf("mint %s: %v\n%s", tc.account, err, stderr)
		}
		if stderr != "" {
			t.Fatalf("mint %s: stderr = %q", tc.account, stderr)
		}
		var o struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(stdout), &o); err != nil {
			t.Fatalf("mint %s: answer = %q: %v", tc.account, stdout, err)
		}
		if want := tokenFor(tc.refresh); o.Token != want {
			t.Fatalf("mint %s: token = %q, want %q", tc.account, o.Token, want)
		}
		for _, secret := range []string{fakeClientID, fakeClientSecret, fakeRefresh, adaRefresh, plainDefaultRefresh, bobRefresh} {
			if strings.Contains(stdout, secret) {
				t.Errorf("mint %s: the answer holds %q", tc.account, secret)
			}
		}
	}
	tokens := map[string]bool{
		tokenFor(fakeRefresh):         true,
		tokenFor(adaRefresh):          true,
		tokenFor(plainDefaultRefresh): true,
		tokenFor(bobRefresh):          true,
	}
	if len(tokens) != 4 {
		t.Fatalf("expected 4 distinct tokens across the logins, got %d", len(tokens))
	}
	forms := endpoint.sent()
	if len(forms) != 5 {
		t.Fatalf("exchanges: %d, want 5", len(forms))
	}
	for i, want := range []string{fakeRefresh, adaRefresh, adaRefresh, plainDefaultRefresh, bobRefresh} {
		if got := forms[i].Get("refresh_token"); got != want {
			t.Fatalf("exchange %d refresh_token = %q, want %q", i, got, want)
		}
	}
	seen, err := os.ReadFile(observe)
	if err != nil {
		t.Fatal(err)
	}
	wantObserve := "auth status config_dir=<unset> cred_file=<unset>\n" +
		"auth export config_dir=<unset> cred_file=<unset>\n" +
		"auth status config_dir=<unset> cred_file=<unset>\n" +
		"auth status config_dir=" + adaDir + " cred_file=<unset>\n" +
		"auth export config_dir=" + adaDir + " cred_file=<unset>\n" +
		"auth status config_dir=<unset> cred_file=<unset>\n" +
		"auth status config_dir=" + adaDir + " cred_file=<unset>\n" +
		"auth export config_dir=" + adaDir + " cred_file=<unset>\n" +
		"auth status config_dir=<unset> cred_file=<unset>\n" +
		"auth status config_dir=<unset> cred_file=<unset>\n" +
		"auth status config_dir=" + bobDir + " cred_file=<unset>\n"
	if string(seen) != wantObserve {
		t.Fatalf("gws runs:\n%s\nwant:\n%s", seen, wantObserve)
	}
	wantFiles := []string{
		filepath.Join(".config", "gws", "credentials.json"),
		filepath.Join(".config", "gws-accounts", adaAccount, "fake-login"),
		filepath.Join(".config", "gws-accounts", adaAccount, "fake-refresh"),
		filepath.Join(".config", "gws-accounts", bobAccount, "credentials.json"),
		filepath.Join(".config", "gws-accounts", bobAccount, "fake-login"),
		filepath.Join(".config", "gws-accounts", bobAccount, "fake-plain"),
	}
	if got := filesUnder(t, home); strings.Join(got, "\n") != strings.Join(wantFiles, "\n") {
		t.Fatalf("files under home = %q, want %q", got, wantFiles)
	}
}

// An account with no login of its own is refused with the line
// docs/google.md quotes. It says a sign-in is needed and that the
// account's directory holds no login. It names no login command, since
// the person who signs in may be on a yard with no browser to run one in.
// The endpoint hears nothing, and stdout stays empty.
func TestGoogleMintNoLogin(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	home := t.TempDir()
	stdout, stderr, err := mintHome(t, home, stdinFor(adaAccount, ""), srv.URL)
	if err == nil {
		t.Fatalf("mint minted with no login:\n%s", stdout)
	}
	want := "google-mint: sign-in needed for " + adaAccount + ": no gws login for " + adaAccount +
		" in " + filepath.Join(home, ".config", "gws-accounts", adaAccount) + "\n"
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	if len(endpoint.sent()) != 0 {
		t.Fatal("the endpoint was asked for a token it must not mint")
	}
}

// A per-account login for another account than the inputs name is
// refused, not minted: the endpoint hears nothing, and stdout stays
// empty. The refusal names the login it found and the one that makes
// the account's own.
func TestGoogleMintWrongAccount(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	home := t.TempDir()
	adaDir := writeLogin(t, home, adaAccount, "mallory@example.com", adaRefresh)
	stdout, stderr, err := mintHome(t, home, stdinFor(adaAccount, ""), srv.URL)
	if err == nil {
		t.Fatalf("mint minted for a login of another account:\n%s", stdout)
	}
	for _, want := range []string{
		"the gws login in " + adaDir + " is for mallory@example.com, not GOOGLE_ACCOUNT=" + adaAccount,
		"gws auth login -s gmail,drive,docs,slides,calendar,sheets",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	if len(endpoint.sent()) != 0 {
		t.Fatal("the endpoint was asked for a token it must not mint")
	}
	for _, secret := range []string{fakeClientID, fakeClientSecret, fakeRefresh, adaRefresh} {
		if strings.Contains(stderr, secret) {
			t.Errorf("stderr holds %q", secret)
		}
	}
}

// A per-account login whose export fails is refused without repeating
// what gws said: on that line the refresh credentials themselves would
// be the leak.
func TestGoogleMintPerAccountExportFails(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	home := t.TempDir()
	writeLogin(t, home, adaAccount, adaAccount, "")
	stdout, stderr, err := mintHome(t, home, stdinFor(adaAccount, ""), srv.URL)
	if err == nil || !strings.Contains(stderr, "gws auth export for GOOGLE_ACCOUNT="+adaAccount) {
		t.Fatalf("err = %v\n%s", err, stderr)
	}
	if strings.Contains(stderr, "fake has no login") {
		t.Errorf("a failed export repeats gws: %q", stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	if len(endpoint.sent()) != 0 {
		t.Fatal("the endpoint was asked for a token it must not mint")
	}
}

// An account that is no single directory name is refused before it
// names a login directory: gws runs once, for the default login, and
// never with a crafted config directory.
func TestGoogleMintHostileAccount(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	for _, account := range []string{"../elsewhere@example.com", adaAccount + "/evil", ".."} {
		home := t.TempDir()
		observe := filepath.Join(t.TempDir(), "observe")
		stdout, stderr, err := mintHome(t, home, stdinFor(account, ""), srv.URL, "GWS_OBSERVE="+observe)
		if err == nil || !strings.Contains(stderr, "names no per-account login") {
			t.Errorf("mint %s: err = %v\n%s", account, err, stderr)
		}
		if stdout != "" {
			t.Errorf("mint %s: stdout = %q", account, stdout)
		}
		seen, rerr := os.ReadFile(observe)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if want := "auth status config_dir=<unset> cred_file=<unset>\n"; string(seen) != want {
			t.Errorf("mint %s: gws runs:\n%s\nwant:\n%s", account, seen, want)
		}
		if len(endpoint.sent()) != 0 {
			t.Errorf("mint %s: the endpoint was asked", account)
		}
	}
}

// The login command a refusal names is one shell word for its
// directory: an account with a ';', a '$', a space or a quote in it is
// data naming a directory, and must not become a command when the
// person the refusal is shown to copies that command into a shell.
// Without the quoting the directory after ';' would be run as a
// second command. Only the refusal of a login for another account names
// one now, so each directory holds such a login.
func TestGoogleMintLoginCommandQuoted(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	for _, account := range []string{"a;id@example.com", "$(id)@example.com", "a b@example.com", "a'b@example.com"} {
		home := t.TempDir()
		dir := writeLogin(t, home, account, "mallory@example.com", adaRefresh)
		quoted := "'" + strings.ReplaceAll(dir, "'", "'\\''") + "'"
		want := "GOOGLE_WORKSPACE_CLI_CONFIG_DIR=" + quoted + " gws auth login -s gmail,drive,docs,slides,calendar,sheets"
		stdout, stderr, err := mintHome(t, home, stdinFor(account, ""), srv.URL)
		if err == nil {
			t.Errorf("mint %s: minted with no login:\n%s", account, stdout)
		}
		if !strings.Contains(stderr, want) {
			t.Errorf("mint %s: stderr lacks quoted login command %q:\n%s", account, want, stderr)
		}
		if stdout != "" {
			t.Errorf("mint %s: stdout = %q", account, stdout)
		}
		if len(endpoint.sent()) != 0 {
			t.Errorf("mint %s: the endpoint was asked", account)
		}
	}
}

// GWS_BIN names the gws ahead of PATH, and the common home install
// directories are searched after PATH when GWS_BIN is unset.
func TestGoogleMintGWSBin(t *testing.T) {
	t.Run("explicit path", func(t *testing.T) {
		endpoint := &fakeToken{t: t}
		srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
		defer srv.Close()
		home := t.TempDir()
		bin := filepath.Join(home, "bin")
		if err := os.Mkdir(bin, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "gws"), []byte(fakeGWS), 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("./google-mail/google-mint")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GOOGLE_TOKEN_ENDPOINT=" + srv.URL, "GWS_BIN=~/bin/gws"}
		cmd.Stdin = strings.NewReader(stdinFor("op@example.com", ""))
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("mint: %v\n%s", err, stderr.String())
		}
		var o struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &o); err != nil || o.Token != fakeAccess {
			t.Fatalf("answer = %q: %v", stdout.String(), err)
		}
	})
	t.Run("home install with no gws on PATH", func(t *testing.T) {
		endpoint := &fakeToken{t: t}
		srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
		defer srv.Close()
		home := t.TempDir()
		localBin := filepath.Join(home, ".local", "bin")
		if err := os.MkdirAll(localBin, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(localBin, "gws"), []byte(fakeGWS), 0o700); err != nil {
			t.Fatal(err)
		}
		// The script's tools, but no gws: everything it runs besides gws,
		// linked from the machine's own.
		tools := t.TempDir()
		for _, tool := range []string{"cat", "curl", "date", "grep", "head", "sed", "tail"} {
			real, err := exec.LookPath(tool)
			if err != nil {
				t.Fatalf("no %s on PATH: %v", tool, err)
			}
			if err := os.Symlink(real, filepath.Join(tools, tool)); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("./google-mail/google-mint")
		cmd.Env = []string{"PATH=" + tools, "HOME=" + home, "GOOGLE_TOKEN_ENDPOINT=" + srv.URL}
		cmd.Stdin = strings.NewReader(stdinFor("op@example.com", ""))
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("mint: %v\n%s", err, stderr.String())
		}
		if stderr.String() != "" {
			t.Fatalf("stderr = %q", stderr.String())
		}
		var o struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &o); err != nil || o.Token != fakeAccess {
			t.Fatalf("answer = %q: %v", stdout.String(), err)
		}
	})
}

// What goes wrong is said on stderr, with nothing of the answer on
// stdout and no refresh credential in either: neither the client
// secret nor the refresh token, on a failure or anywhere else. The
// account is no secret and may be named. A state that needs a person
// starts "sign-in needed for <account>:" and says why: no login, a login
// that has lapsed (which gws's status shows by a token_error), or an
// exchange answered 400. In a want, <home> is the home the run had, and
// plants says which rows need a login on disk under it.
func TestGoogleMintRefusals(t *testing.T) {
	endpoint := &fakeToken{t: t}
	srv := httptest.NewServer(http.HandlerFunc(endpoint.handler))
	defer srv.Close()
	const (
		opNoLogin   = "sign-in needed for op@example.com: no gws login for op@example.com in <home>/.config/gws-accounts/op@example.com"
		opLapsed    = "sign-in needed for op@example.com: the login in "
		adaLapsed   = "sign-in needed for " + adaAccount + ": the login in "
		exchange400 = "sign-in needed for op@example.com: minting a token was answered 400, if the login has lapsed"
	)
	plants := map[string]func(t *testing.T, home string){
		"own status fails": func(t *testing.T, home string) {
			writeLogin(t, home, adaAccount, adaAccount, adaRefresh)
		},
		"own login unchecked": func(t *testing.T, home string) {
			writeLogin(t, home, adaAccount, adaAccount, adaRefresh)
		},
		"own lapsed": func(t *testing.T, home string) {
			lapseLogin(t, writeLogin(t, home, adaAccount, adaAccount, adaRefresh), "Token has been revoked.")
		},
		"both lapsed": func(t *testing.T, home string) {
			lapseLogin(t, writeLogin(t, home, adaAccount, adaAccount, adaRefresh), "own token revoked")
		},
		"default lapsed, own for another": func(t *testing.T, home string) {
			writeLogin(t, home, adaAccount, "mallory@example.com", adaRefresh)
		},
		"plain default unreadable": func(t *testing.T, home string) {
			p := filepath.Join(home, ".config", "gws", "credentials.json")
			writePlainCreds(t, p, fakeRefresh)
			if err := os.Chmod(p, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
		},
		"plain default is dir": func(t *testing.T, home string) {
			if err := os.MkdirAll(filepath.Join(home, ".config", "gws", "credentials.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"plain default bad JSON": func(t *testing.T, home string) {
			p := filepath.Join(home, ".config", "gws", "credentials.json")
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			// Holds secrets but is missing client_id, so the refusal must print none of it.
			body := `{"client_secret":"` + fakeClientSecret + `","refresh_token":"` + fakeRefresh + `"}`
			if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"plain own missing": func(t *testing.T, home string) {
			writePlainLogin(t, home, adaAccount, adaAccount, "", "")
		},
		"plain own unreadable": func(t *testing.T, home string) {
			dir := writePlainLogin(t, home, adaAccount, adaAccount, "", adaRefresh)
			p := filepath.Join(dir, "credentials.json")
			if err := os.Chmod(p, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
		},
	}
	for name, tc := range map[string]struct {
		stdin string
		env   []string
		mode  string
		want  string
	}{
		"no account":           {`{"inputs":{},"scope":""}`, nil, "good", "its inputs name no GOOGLE_ACCOUNT"},
		"no scope":             {`{"inputs":{"GOOGLE_ACCOUNT":"op@example.com"}}`, nil, "good", "got no scope"},
		"no JSON":              {`{`, nil, "good", "its inputs name no GOOGLE_ACCOUNT"},
		"nothing":              {``, nil, "good", "got nothing"},
		"no gws":               {stdinFor("op@example.com", ""), []string{"GWS_BIN=/nonexistent/gws"}, "good", "GWS_BIN=/nonexistent/gws is no program to run"},
		"status fails":         {stdinFor("op@example.com", ""), []string{"GWS_STATUS_EXIT=1"}, "good", "gws auth status failed (exit 1)"},
		"no login anywhere":    {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=no-user"}, "good", opNoLogin},
		"status bad JSON":      {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=bad-json"}, "good", opNoLogin},
		"export fails":         {stdinFor("op@example.com", ""), []string{"GWS_EXPORT_EXIT=1"}, "good", "gws auth export failed (exit 1)"},
		"export no refresh":    {stdinFor("op@example.com", ""), []string{"GWS_EXPORT=no-refresh"}, "good", "gws auth export answered with no refresh credentials"},
		"export bad JSON":      {stdinFor("op@example.com", ""), []string{"GWS_EXPORT=bad-json"}, "good", "gws auth export answered with no refresh credentials"},
		"export weird":         {stdinFor("op@example.com", ""), []string{"GWS_EXPORT=weird-chars"}, "good", "what gws answered is no refresh credentials"},
		"token refused":        {stdinFor("op@example.com", ""), nil, "bad-request", exchange400},
		"token echoes request": {stdinFor("op@example.com", ""), nil, "echo-request", exchange400},
		"token failing":        {stdinFor("op@example.com", ""), nil, "error", "minting a token was answered 500"},
		"token bad JSON":       {stdinFor("op@example.com", ""), nil, "bad-json", "minting a token came back with no token"},
		"token no token":       {stdinFor("op@example.com", ""), nil, "no-token", "minting a token came back with no token"},
		"token weird":          {stdinFor("op@example.com", ""), nil, "weird-token", "the token Google answered is no token"},

		// A login whose status fails is no login, whatever it printed first.
		"own status fails":    {stdinFor(adaAccount, ""), []string{"GWS_DIR_STATUS_EXIT=1"}, "good", "sign-in needed for " + adaAccount + ": no gws login for " + adaAccount + " in <home>/.config/gws-accounts/" + adaAccount},
		"own login unchecked": {stdinFor(adaAccount, ""), []string{"GWS_DIR_STATUS_BODY=storage-plaintext"}, "good", "gws could not check the login in <home>/.config/gws-accounts/" + adaAccount},
		"own storage none":    {stdinFor(adaAccount, ""), []string{"GWS_DIR_STATUS_BODY=storage-none"}, "good", "sign-in needed for " + adaAccount + ": no gws login for " + adaAccount},

		// A login that has lapsed. gws's status names no one and holds a
		// token_error. Where neither login mints, the default login's lapse
		// is the one named, unless the account's own directory holds a login
		// for another account, which is named first.
		"default lapsed":                  {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=lapsed"}, "good", opLapsed + "<home>/.config/gws has lapsed (Token has been expired or revoked.)"},
		"token_error alone":               {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=token-error", "GWS_TOKEN_ERROR=invalid_grant: Bad Request"}, "good", opLapsed + "<home>/.config/gws has lapsed (invalid_grant: Bad Request)"},
		"own lapsed":                      {stdinFor(adaAccount, ""), nil, "good", adaLapsed + "<home>/.config/gws-accounts/" + adaAccount + " has lapsed (Token has been revoked.)"},
		"both lapsed":                     {stdinFor(adaAccount, ""), []string{"GWS_STATUS_BODY=lapsed", "GWS_TOKEN_ERROR=default token expired"}, "good", adaLapsed + "<home>/.config/gws has lapsed (default token expired)"},
		"default lapsed, own for another": {stdinFor(adaAccount, ""), []string{"GWS_STATUS_BODY=lapsed"}, "good", "the gws login in <home>/.config/gws-accounts/" + adaAccount + " is for mallory@example.com, not GOOGLE_ACCOUNT=" + adaAccount},
		"lapse text cut":                  {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=lapsed", "GWS_TOKEN_ERROR=" + strings.Repeat("x", 300)}, "good", "has lapsed (" + strings.Repeat("x", 200) + ")"},
		"lapse text no backslash":         {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=lapsed", `GWS_TOKEN_ERROR=line one\nline two`}, "good", "has lapsed (line onenline two)"},

		// A plain login whose credentials file cannot be read fails with the
		// mint's own line naming the file, not a shell or export error, and
		// prints none of the file.
		"plain default missing":    {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=plaintext"}, "good", "cannot read the plain gws login in <home>/.config/gws/credentials.json"},
		"plain default unreadable": {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=plaintext"}, "good", "cannot read the plain gws login in <home>/.config/gws/credentials.json"},
		"plain default is dir":     {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=plaintext"}, "good", "cannot read the plain gws login in <home>/.config/gws/credentials.json"},
		"plain default no path":    {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=plaintext-no-file"}, "good", "cannot read the plain gws login: gws auth status named no plain_credentials"},
		"plain default bad JSON":   {stdinFor("op@example.com", ""), []string{"GWS_STATUS_BODY=plaintext"}, "good", "gws auth export answered with no refresh credentials"},
		"plain own missing":        {stdinFor(adaAccount, ""), nil, "good", "cannot read the plain gws login in <home>/.config/gws-accounts/" + adaAccount + "/credentials.json"},
		"plain own unreadable":     {stdinFor(adaAccount, ""), nil, "good", "cannot read the plain gws login in <home>/.config/gws-accounts/" + adaAccount + "/credentials.json"},
	} {
		// Root ignores mode 0000 read checks; missing and directory rows still cover unreadable files.
		if os.Geteuid() == 0 && strings.HasSuffix(name, " unreadable") {
			continue
		}
		endpoint.setMode(tc.mode)
		home := t.TempDir()
		if plant := plants[name]; plant != nil {
			plant(t, home)
		}
		stdout, stderr, err := mintHome(t, home, tc.stdin, srv.URL, tc.env...)
		if want := strings.ReplaceAll(tc.want, "<home>", home); err == nil || !strings.Contains(stderr, want) {
			t.Errorf("%s: %v\n%s", name, err, stderr)
		}
		if !strings.HasPrefix(stderr, "google-mint: ") {
			t.Errorf("%s names no command: %q", name, stderr)
		}
		if stdout != "" {
			t.Errorf("%s prints %q", name, stdout)
		}
		for _, secret := range []string{fakeClientID, fakeClientSecret, fakeRefresh, fakeAccess, adaRefresh} {
			if strings.Contains(stderr, secret) || strings.Contains(stdout, secret) {
				t.Errorf("%s shows %q", name, secret)
			}
		}
		// What gws said on a failed export is not repeated: on that
		// line the credentials themselves would be the leak.
		if name == "export fails" && strings.Contains(stderr, "not logged in") {
			t.Errorf("a failed export repeats gws: %q", stderr)
		}
		// A response body is untrusted and could echo the form's secrets;
		// only the status code is reported.
		if (name == "token refused" || name == "token echoes request") && (strings.Contains(stderr, "invalid_grant") || strings.Contains(stderr, "Bad Request")) {
			t.Errorf("a refused exchange repeated the response body: %q", stderr)
		}
		// A server's failure is no lapse: only a 400 asks for a sign-in.
		if name == "token failing" && strings.Contains(stderr, "sign-in needed") {
			t.Errorf("a 500 asks for a sign-in: %q", stderr)
		}
		// The token_error is gws's text, from Google. It is repeated as
		// one plain line, and an escape in it is no newline.
		if strings.HasPrefix(name, "lapse text") && (strings.Count(stderr, "\n") != 1 || strings.Contains(stderr, `\`)) {
			t.Errorf("%s is not one plain line: %q", name, stderr)
		}
		// A plain login failure is one line of the mint's own, never a
		// shell error or a masked "gws auth export failed".
		if strings.HasPrefix(name, "plain ") && (strings.Count(stderr, "\n") != 1 || strings.Contains(stderr, "gws auth export failed")) {
			t.Errorf("%s is not one plain mint line: %q", name, stderr)
		}
	}
}

func TestGoogleMintRejectsRemoteTokenEndpoint(t *testing.T) {
	stdout, stderr, err := mint(t, stdinFor("op@example.com", ""), "https://attacker.example/token")
	if err == nil || !strings.Contains(stderr, "GOOGLE_TOKEN_ENDPOINT is only allowed for a loopback test endpoint") {
		t.Fatalf("err = %v\n%s", err, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	for _, secret := range []string{fakeClientID, fakeClientSecret, fakeRefresh, fakeAccess} {
		if strings.Contains(stderr, secret) {
			t.Fatalf("stderr shows %q", secret)
		}
	}
}

// With no endpoint the exchange fails as unreachable, naming curl's
// exit, and still prints no secret.
func TestGoogleMintUnreachable(t *testing.T) {
	stdout, stderr, err := mint(t, stdinFor("op@example.com", ""), "http://127.0.0.1:1")
	if err == nil || !strings.Contains(stderr, "could not reach http://127.0.0.1:1 (curl exit 7)") {
		t.Fatalf("err = %v\n%s", err, stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout = %q", stdout)
	}
	for _, secret := range []string{fakeClientID, fakeClientSecret, fakeRefresh, fakeAccess} {
		if strings.Contains(stderr, secret) {
			t.Fatalf("stderr shows %q", secret)
		}
	}
}

// Each google pack carries its own google-mint, since a pack is applied
// alone and a command's program is a file inside its pack; the six are
// one script, so a fix to one is a fix to all. Every declaration of the
// six packs mints with it (yardr-66qd).
func TestGoogleMintCopiesAgree(t *testing.T) {
	want, err := fs.ReadFile(packs.FS, "google-mail/google-mint")
	if err != nil {
		t.Fatal(err)
	}
	var gwsAny []string
	for _, line := range strings.Split(string(want), "\n") {
		const mark = "for dir in "
		i := strings.Index(line, mark)
		if i < 0 {
			continue
		}
		dirs := strings.TrimSpace(strings.TrimSuffix(line[i+len(mark):], "; do"))
		for _, dir := range strings.Fields(dirs) {
			dir = strings.Trim(dir, `"`)
			dir = strings.Replace(dir, "${HOME:-}/", "~/", 1)
			gwsAny = append(gwsAny, dir+"/gws")
		}
		break
	}
	if len(gwsAny) == 0 {
		t.Fatal("google-mail/google-mint has no for dir in loop")
	}
	wantInstall, err := fs.ReadFile(packs.FS, "google-mail/install-gws")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"google-drive", "google-drive-shared", "google-docs", "google-calendar", "google-sheets"} {
		got, err := fs.ReadFile(packs.FS, p+"/google-mint")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s/google-mint differs from google-mail's: the copies are one script", p)
		}
		gotInstall, err := fs.ReadFile(packs.FS, p+"/install-gws")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotInstall, wantInstall) {
			t.Errorf("%s/install-gws differs from google-mail's: the copies are one script", p)
		}
	}
	for _, name := range []string{"google-mail", "google-drive", "google-drive-shared", "google-docs", "google-calendar", "google-sheets"} {
		raw, err := fs.ReadFile(packs.FS, name+"/pack.yaml")
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct {
			API int `yaml:"api"`
		}
		if err := yaml.Unmarshal(raw, &manifest); err != nil {
			t.Fatalf("%s/pack.yaml: %v", name, err)
		}
		if manifest.API != 12 {
			t.Errorf("%s pack API = %d, want 12 for needs.any", name, manifest.API)
		}
	}
	// A machine with no gws on PATH and none named by GWS_BIN is missing it
	// under every declaration, until the gws that install-gws leaves in the
	// home's .local/bin stands there: each declaration then finds it with no
	// PATH to it, as a server started by a service manager has none.
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := t.TempDir()
	for _, program := range []string{"jq", "curl"} {
		if err := os.WriteFile(filepath.Join(bin, program), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("GWS_BIN", "")
	var decls []*source.Declaration
	for _, file := range []string{"google-mail/google-mail.yaml", "google-drive/google-drive.yaml", "google-drive-shared/google-drive-shared.yaml", "google-docs/google-docs.yaml", "google-docs/google-slides.yaml", "google-calendar/google-calendar.yaml", "google-sheets/google-sheets.yaml"} {
		raw, err := fs.ReadFile(packs.FS, file)
		if err != nil {
			t.Fatal(err)
		}
		d, err := source.Parse(file, raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Credential.MintCommand; len(got) != 1 || got[0] != "google-mint" {
			t.Errorf("%s: credential.mint_command = %q, want [google-mint]", file, got)
		}
		if got := d.Credential.Bound; len(got) != 1 || got[0] != "GOOGLE_ACCOUNT" {
			t.Errorf("%s: credential.bound = %q, want [GOOGLE_ACCOUNT]: the account belongs to one holder", file, got)
		}
		// gws leads, since the mint runs it. Bare needs follow it in
		// declaration order, with no variable or install.
		if len(d.Needs) == 0 || d.Needs[0].Program != "gws" || d.Needs[0].Env != "GWS_BIN" ||
			len(d.Needs[0].Install) != 1 || d.Needs[0].Install[0] != "install-gws" ||
			!slices.Equal(d.Needs[0].Any, gwsAny) {
			t.Errorf("%s: gws need Any = %q, mint loop gws paths = %q", file, d.Needs[0].Any, gwsAny)
			continue
		}
		for _, n := range d.Needs[1:] {
			if n.Env != "" || len(n.Install) != 0 {
				t.Errorf("%s: need %+v after gws, want a bare program need", file, n)
			}
		}
		originalAny := d.Needs[0].Any
		d.Needs[0].Any = []string{
			filepath.Join(t.TempDir(), "missing-gws"),
			filepath.Join(t.TempDir(), "also-missing-gws"),
		}
		if missing := d.MissingNeeds(); len(missing) != 1 {
			t.Errorf("%s: with no gws anywhere it misses %+v, want gws", file, missing)
		}
		d.Needs[0].Any = originalAny
		decls = append(decls, d)
	}
	gws := filepath.Join(home, ".local", "bin", "gws")
	if err := os.MkdirAll(filepath.Dir(gws), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gws, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range decls {
		if missing := d.MissingNeeds(); len(missing) != 0 {
			t.Errorf("%s: gws in ~/.local/bin is named missing where PATH does not reach it: %+v", d.Name, missing)
		}
	}
}
