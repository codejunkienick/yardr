package web_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

// The edge the pairing yard is connected through, and the name it gives
// the yard there: the address and the yard a pairing's QR code and its
// text carry.
const (
	pairingEdgeURL  = "https://edge.example.net"
	pairingEdgeYard = "hal/home"
	pairingChannel  = "pairing-channel-key"
)

// pairingYard is the approve yard, hosted where hosted is set, connected
// to an edge that a device reaches it at: the pairing pages' home. The
// operator jo holds a bead and an ask of distinctive words, which no
// response of the pages may carry to anyone, and its distinctive strings
// are returned.
func pairingYard(t *testing.T, hosted bool) (*approveYard, []string) {
	t.Helper()
	y := newApproveYard(t, hosted)
	ctx := context.Background()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	edge := store.Edge{URL: pairingEdgeURL, Key: store.Public(key), Handle: "hal", Name: "home"}
	must(t, y.st.SetSetting(ctx, store.EdgeSetting, edge.String(), "jo"))
	y.own.SetPairAddress(func() (string, error) { return pairingEdgeURL, nil })
	y.own.SetPairChannelKey(func() string { return pairingChannel })
	secret := y.bead("zebra-quartz plans for the depot")
	_, err = y.st.AddAsk(ctx, secret.ID, store.Ask{Question: "Plum-falcon: ship the ledger?", To: "jo",
		Context: []string{"kestrel-amber figures"}}, "yardmaster")
	must(t, err)
	return y, []string{secret.ID, "zebra-quartz", "Plum-falcon", "kestrel-amber"}
}

// ownPairingAsk is the open pairing card the yard asked of user for user,
// with its bead, or 0 where there is none.
func (y *approveYard) ownPairingAsk(user string) (string, uint64) {
	y.t.Helper()
	q, err := y.st.UserAsks(context.Background(), user, user)
	must(y.t, err)
	for _, o := range q.Open {
		if o.Asker == "yard" && o.Run != nil && store.IsDevicePairRun(o.Run.Argv) && o.Run.Argv[3] == user {
			return o.Bead, o.Ask
		}
	}
	return "", 0
}

// askOf is the open ask of user's whose question starts with words.
func (y *approveYard) askOf(user, words string) uint64 {
	y.t.Helper()
	q, err := y.st.UserAsks(context.Background(), user, user)
	must(y.t, err)
	for _, o := range q.Open {
		if strings.HasPrefix(o.Question, words) {
			return o.Ask
		}
	}
	y.t.Fatalf("%s has no open ask %q", user, words)
	return 0
}

// noneOf fails where body holds any of words, or a link to a bead.
func noneOf(t *testing.T, what, body string, words []string) {
	t.Helper()
	for _, w := range append([]string{`href="/beads`, "sse-connect", "wv-list__count"}, words...) {
		if strings.Contains(body, w) {
			t.Errorf("%s holds %q:\n%s", what, w, body)
		}
	}
}

// onPage is s as the page's HTML writes it.
func onPage(s string) string { return strings.ReplaceAll(s, "'", "&#39;") }

// A member pairs their own first device on the hosted yard's pages: the
// page draws a form, its POST files their own card whatever else the
// request names, the card's POST starts the fresh sign-in, and the return
// approves it and answers with the QR code and its text. Every response is
// drawn in the bare shell and carries nothing of the operator's bead or
// ask, and none links to a bead.
func TestPairingPagesPairAFirstDevice(t *testing.T) {
	t.Parallel()
	y, secret := pairingYard(t, true)
	ctx := context.Background()
	sam := y.token("sam@example.net")

	r := y.getNoFollow("/pairing", sam)
	if r.status != 200 || !strings.Contains(r.body, `name="device"`) || !strings.Contains(r.body, `action="/pairing"`) {
		t.Fatalf("GET /pairing: %d: %s", r.status, r.body)
	}
	noneOf(t, "GET /pairing", r.body, secret)
	if r := y.getNoFollow("/pairing.png", sam); r.status != http.StatusNotFound || !strings.Contains(r.body, "no pairing QR is served here") {
		t.Fatalf("GET /pairing.png: %d: %s", r.status, r.body)
	}

	// The POST names jo in its form and its query: the card is sam's.
	r = y.post("/pairing?user=jo&as=jo", sam, url.Values{"device": {"phone"}, "user": {"jo"}, "as": {"jo"}})
	if r.status != 200 {
		t.Fatalf("POST /pairing: %d: %s", r.status, r.body)
	}
	noneOf(t, "POST /pairing", r.body, secret)
	bead, seq := y.ownPairingAsk("sam")
	if seq == 0 {
		t.Fatal("POST /pairing filed no card of sam's")
	}
	if _, other := y.ownPairingAsk("jo"); other != 0 {
		t.Fatal("POST /pairing filed a card for the user its request named")
	}
	n := strconv.FormatUint(seq, 10)
	if !strings.Contains(r.body, onPage("Pair sam's device phone?")) || !strings.Contains(r.body, `action="/pairing/`+n+`"`) {
		t.Fatalf("the page lacks sam's card or its approval:\n%s", r.body)
	}
	// Asking again stands the same card in place.
	y.post("/pairing", sam, url.Values{"device": {"tablet"}})
	if b2, again := y.ownPairingAsk("sam"); again != seq || b2 != bead {
		t.Fatalf("asking again filed ask %d, want ask %d to stand", again, seq)
	}
	// In JSON the page names the card's ask and question, and no bead.
	r = y.getNoFollow("/pairing", sam, "Accept", "application/json")
	var page web.Pairing
	if r.status != 200 || json.Unmarshal([]byte(r.body), &page) != nil || page.As != "sam" || page.Refused != "" ||
		len(page.Asks) != 1 || page.Asks[0].Ask != seq || strings.Contains(r.body, bead) {
		t.Fatalf("GET /pairing as JSON: %d: %s", r.status, r.body)
	}

	// The card's POST starts the sign-in, returning to the pairing pages.
	r = y.post("/pairing/"+n, sam, url.Values{})
	if r.status != http.StatusSeeOther {
		t.Fatalf("POST /pairing/%d: %d: %s", seq, r.status, r.body)
	}
	noneOf(t, "POST /pairing/<ask>", r.body+r.header.Get("Location"), secret)
	loc, err := url.Parse(r.header.Get("Location"))
	if err != nil || loc.Path != "/edge/reauth" {
		t.Fatalf("the approval goes to %q, want the gateway re-authentication", r.header.Get("Location"))
	}
	back := loc.Query().Get("return_to")
	if want := "/pairing/fresh/" + n + "/"; !strings.HasPrefix(back, want) || back == want {
		t.Fatalf("the return is %q, want one-use state under %s", back, want)
	}
	state := strings.TrimPrefix(back, "/pairing/fresh/"+n+"/")

	// A return as another user, a stale sign-in, a state never minted, and
	// the pairing's state at the bead's own return approve nothing.
	freshSam := y.token("sam@example.net", authAt(time.Now().Add(5*time.Second)))
	for _, c := range []struct{ name, path, token, want string }{
		{"another user", back, y.token("jo@example.net", authAt(time.Now().Add(5*time.Second))), "another card"},
		{"a stale sign-in", back, y.token("sam@example.net", authAt(time.Now().Add(-time.Hour))), "not fresh"},
		{"a state never minted", "/pairing/fresh/" + n + "/never-minted", freshSam, "used already"},
		{"the bead's return", "/beads/" + bead + "/fresh/" + n + "/" + state, freshSam, "another card"},
	} {
		r := y.getNoFollow(c.path, c.token)
		if r.status != 200 || !strings.Contains(r.body, c.want) || strings.Contains(r.body, "code <code>") {
			t.Errorf("%s: GET the return: %d: %s", c.name, r.status, r.body)
		}
	}
	if got := y.askedState(bead, seq, "sam"); got != "open" {
		t.Fatalf("the card is %s after the refused returns, want it open", got)
	}

	r = y.getNoFollow(back, freshSam)
	if r.status != 200 || !strings.Contains(r.body, "code <code>") {
		t.Fatalf("GET the return: %d: %s", r.status, r.body)
	}
	noneOf(t, "the QR page", r.body, append(secret, bead))
	if strings.Contains(r.body, "Back to the bead") {
		t.Errorf("the QR page leads back to a bead:\n%s", r.body)
	}
	if cc := r.header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("the QR page may be stored: Cache-Control %q", cc)
	}
	if got := y.askedState(bead, seq, "sam"); got != "answered" {
		t.Fatalf("the card is %s after the return, want it answered", got)
	}
	if w := y.witness(); w != store.WitnessFreshSignIn {
		t.Fatalf("the approval is witnessed %q, want a fresh sign-in", w)
	}
	// The page's text holds the code and the yard the QR code carries.
	_, after, _ := strings.Cut(r.body, "code <code>")
	code, _, _ := strings.Cut(after, "</code>")
	if !strings.Contains(r.body, "yard <code>"+pairingEdgeYard+"</code>") || !strings.Contains(r.body, "address <code>"+pairingEdgeURL+"</code>") ||
		!strings.Contains(r.body, "Type the code") {
		t.Errorf("the QR page lacks the yard or the address as text:\n%s", r.body)
	}
	if svg := web.PairingQRSVG(store.PairingQR(pairingEdgeURL, code, pairingEdgeYard, pairingChannel)); code == "" || !strings.Contains(r.body, svg) {
		t.Errorf("the QR code is not of the code %q and yard %q the page says:\n%s", code, pairingEdgeYard, r.body)
	}
	// Replayed, the return approves nothing and shows no code.
	if r := y.getNoFollow(back, freshSam); r.status != 200 || !strings.Contains(r.body, "used already") || strings.Contains(r.body, code) {
		t.Errorf("replaying the return: %d: %s", r.status, r.body)
	}
	// The page is the approval's answer alone: the code stands nowhere
	// after it.
	if r := y.getNoFollow("/pairing", sam); strings.Contains(r.body, code) {
		t.Errorf("the pairing page holds the code after the approval:\n%s", r.body)
	}
	if _, err := y.own.DevicePairCodeSelf(ctx, "sam"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the code could be read again: %v", err)
	}
	if _, err := y.own.DevicePairRedeem(ctx, code); err != nil {
		t.Fatalf("the answered code %q does not pair: %v", code, err)
	}
	// With a device, the page files no card.
	r = y.post("/pairing", sam, url.Values{"device": {"tablet"}})
	if !strings.Contains(r.body, "You have a device paired already") || strings.Contains(r.body, `name="device"`) {
		t.Errorf("a person with a device is offered a card: %s", r.body)
	}
	if _, again := y.ownPairingAsk("sam"); again != 0 {
		t.Errorf("a person with a device filed ask %d", again)
	}
}

// A card that is not the viewer's own pairing is answered in one set of
// words, whatever it is: another's pairing card, a card asked of the viewer
// that is no pairing, the operator's own ask, and a number
// that is no ask. Nothing is approved, and nothing of them is read out.
func TestPairingPagesRefuseAnotherCardAlike(t *testing.T) {
	t.Parallel()
	y, secret := pairingYard(t, true)
	sam := y.token("sam@example.net")
	b := y.bead("cards that are not sam's pairing")
	_, err := y.st.AddAsk(context.Background(), b.ID, store.Ask{Question: "Which colour?", To: "sam", Context: []string{"the work needs it"},
		Options: []store.AskOption{{Label: "red", Consequence: "paint it red"}, {Label: "blue", Consequence: "paint it blue"}}}, "yardmaster")
	must(t, err)
	others := map[string]uint64{
		"another's pairing":     y.askRun(b.ID, "jo", "user", "device", "pair", "jo", "tablet", "--url", pairingEdgeURL),
		"a card that is none":   y.askOf("sam", ""),
		"a number that is none": 999999,
		"no number":             0,
		"the operator's ask":    y.askOf("jo", "Plum-falcon"),
	}
	var first string
	for name, seq := range others {
		target := "/pairing/" + strconv.FormatUint(seq, 10)
		if seq == 0 {
			target = "/pairing/not-a-number"
		}
		r := y.post(target, sam, url.Values{})
		if r.status != 200 || !strings.Contains(r.body, "That is no open pairing card of yours") {
			t.Errorf("%s: %d: %s", name, r.status, r.body)
		}
		noneOf(t, name, r.body, append(secret, b.ID))
		if first == "" {
			first = r.body
		} else if r.body != first {
			t.Errorf("%s is answered otherwise than another:\n%s\n%s", name, r.body, first)
		}
	}
	for name, seq := range others {
		if seq != 0 && seq != 999999 && name != "the operator's ask" {
			to := "sam"
			if name == "another's pairing" {
				to = "jo"
			}
			if got := y.askedState(b.ID, seq, to); got != "open" {
				t.Errorf("%s is %s, want it open", name, got)
			}
		}
	}
	// The page lists none of them as sam's.
	if r := y.getNoFollow("/pairing", sam); strings.Contains(r.body, `action="/pairing/`) {
		t.Errorf("the page offers another card's approval:\n%s", r.body)
	}
}

// An operator pairs their own first device here as a member does; a yard
// that is not hosted files no card for anyone and says to ask the
// operator; and a POST from another site is refused before anything.
func TestPairingPagesOperatorAndOffHosted(t *testing.T) {
	t.Parallel()
	y, secret := pairingYard(t, true)
	jo := y.token("jo@example.net")
	if r := y.post("/pairing", jo, url.Values{"device": {"laptop"}}); r.status != 200 {
		t.Fatalf("the operator's POST: %d: %s", r.status, r.body)
	}
	bead, seq := y.ownPairingAsk("jo")
	if seq == 0 {
		t.Fatal("the operator's POST filed no card")
	}
	n := strconv.FormatUint(seq, 10)
	req, err := http.NewRequest(http.MethodPost, y.ts.URL+"/pairing/"+n, strings.NewReader(""))
	must(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(web.DefaultJWTHeader, jo)
	req.Header.Set("Origin", "https://elsewhere.example.net")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("a cross-origin approval POST: %d, want 403", res.StatusCode)
	}
	if got := y.askedState(bead, seq, "jo"); got != "open" {
		t.Fatalf("the cross-origin approval left the card %s, want it open", got)
	}

	r := y.post("/pairing/"+n, jo, url.Values{})
	loc, err := url.Parse(r.header.Get("Location"))
	if err != nil || r.status != http.StatusSeeOther || loc == nil || !strings.HasPrefix(loc.Query().Get("return_to"), "/pairing/fresh/"+n+"/") {
		t.Fatalf("the operator's approval: %d %q: %s", r.status, r.header.Get("Location"), r.body)
	}
	back := loc.Query().Get("return_to")
	freshJo := y.token("jo@example.net", authAt(time.Now().Add(5*time.Second)))
	r = y.getNoFollow(back, freshJo)
	if r.status != 200 || !strings.Contains(r.body, "code <code>") || !strings.Contains(r.body, "device laptop of jo") {
		t.Fatalf("the operator's fresh return: %d: %s", r.status, r.body)
	}
	noneOf(t, "the operator's QR page", r.body, append(secret, bead))
	if cc := r.header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Errorf("the operator's QR page may be stored: Cache-Control %q", cc)
	}
	if got := y.askedState(bead, seq, "jo"); got != "answered" {
		t.Fatalf("the operator's card is %s after the return, want it answered", got)
	}

	req, err = http.NewRequest(http.MethodPost, y.ts.URL+"/pairing", strings.NewReader("device=phone"))
	must(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(web.DefaultJWTHeader, y.token("sam@example.net"))
	req.Header.Set("Origin", "https://elsewhere.example.net")
	res, err = http.DefaultClient.Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("a POST from another site: %d, want 403", res.StatusCode)
	}
	if _, other := y.ownPairingAsk("sam"); other != 0 {
		t.Error("a POST from another site filed a card")
	}

	off, _ := pairingYard(t, false)
	sam := off.token("sam@example.net")
	r = off.getNoFollow("/pairing", sam)
	if r.status != 200 || !strings.Contains(r.body, onPage("Ask the yard's operator to pair your device")) || strings.Contains(r.body, `name="device"`) {
		t.Fatalf("GET /pairing off a hosted yard: %d: %s", r.status, r.body)
	}
	r = off.post("/pairing", sam, url.Values{"device": {"phone"}})
	if r.status != 200 || !strings.Contains(r.body, "Only a hosted yard pairs") {
		t.Fatalf("POST /pairing off a hosted yard: %d: %s", r.status, r.body)
	}
	if _, seq := off.ownPairingAsk("sam"); seq != 0 {
		t.Fatal("a yard that is not hosted filed a card")
	}
}

// The pairing routes are the signed-in view's alone: a view with no JWT
// mode refuses the page, its forms, the return and the QR, in ActAs dress
// too.
func TestPairingRefusedWithoutJWT(t *testing.T) {
	t.Parallel()
	plain := newFixture(t)
	r := plain.get("/pairing")
	if r.status != http.StatusForbidden || !strings.Contains(r.body, "signed-in view only") || strings.Contains(r.body, `href="/pairing"`) {
		t.Errorf("a plain view's page: status %d: %s", r.status, r.body)
	}
	if r := plain.get("/pairing.png"); r.status != http.StatusForbidden {
		t.Errorf("a plain view's QR: status %d, want 403", r.status)
	}
	if r := plain.get("/pairing/fresh/1/state"); r.status != http.StatusForbidden {
		t.Errorf("a plain view's return: status %d, want 403", r.status)
	}
	// An acting view registers the POST routes, and refuses them the same way.
	srv, err := web.NewServer(plain.st, plain.home, nil)
	if err != nil {
		t.Fatal(err)
	}
	token := srv.ActAs("ada")
	acting := servePagesFixture(t, plain.st, srv, plain.home)
	if r := acting.get("/pairing"); r.status != http.StatusForbidden || strings.Contains(r.body, `href="/pairing"`) {
		t.Errorf("an acting view's page: status %d, want 403", r.status)
	}
	actingUser := &fixture{t: t, client: testClient(t), st: plain.st, ts: acting.view, home: plain.home}
	actingUser.signIn(srv, token)
	for _, target := range []string{"/pairing", "/pairing/1"} {
		r = actingUser.postForm(target, url.Values{"device": {"phone"}}, "Origin", acting.view.URL)
		if r.status != http.StatusForbidden || !strings.Contains(r.body, "signed-in view only") {
			t.Errorf("an acting view's POST %s: status %d, want 403: %s", target, r.status, r.body)
		}
	}
}
