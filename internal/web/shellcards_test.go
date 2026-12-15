package web_test

import (
	"context"
	"encoding/json"
	"html"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

// The footplate row's sentence, which the page says too.
const shellCardsSentence = "The yardmaster may ask you to run a shell command on this yard's machine. You see the whole command before you approve it. The yard cannot check what it does."

// shellCardsRow is the Shell cards row of a Config page, unescaped, "" where
// the page draws none.
func shellCardsRow(body string) string {
	_, rest, found := strings.Cut(squash(body), `<section class="wv-block" aria-label="Shell cards">`)
	if !found {
		return ""
	}
	row, _, _ := strings.Cut(rest, "</section>")
	return html.UnescapeString(row)
}

// shellCardsJSON is the switch as /config's JSON tells it, nil where the page
// tells none.
func shellCardsJSON(t *testing.T, body string) *struct{ Switch, Elsewhere string } {
	t.Helper()
	var page struct {
		ShellCards *struct{ Switch, Elsewhere string } `json:"shell_cards"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("the JSON of /config: %v:\n%s", err, body)
	}
	return page.ShellCards
}

// The Config hub shows an operator the Shell cards switch beside the
// delegation switch, with the sentence the app's own row says. Off is written
// at once on the operator check alone; on is raised only under a fresh
// sign-in: a request to turn it on without one starts the sign-in, bound to
// this switch, and writes nothing, and the return spends the one-use state
// and turns it on once, weighed. A member is shown no row and refused a POST,
// and nothing but the switch changes. The delegation switch's sign-in
// returns through the same route and still finds its own.
func TestWebShellCardsSwitch(t *testing.T) {
	t.Parallel()
	y := newApproveYard(t, true)
	ctx := context.Background()
	jo, sam := y.token("jo@example.net"), y.token("sam@example.net")
	signedIn := func(email string) string { return y.token(email, authAt(time.Now().Add(5*time.Second))) }
	const post = "/config/switch/shell_cards"
	reads := func() string {
		t.Helper()
		s, err := y.st.Settings(ctx)
		must(t, err)
		return s[store.ShellCardsSetting]
	}
	others := func() map[string]string {
		t.Helper()
		s, err := y.st.Settings(ctx)
		must(t, err)
		delete(s, store.ShellCardsSetting)
		return s
	}
	before := others()
	head, err := y.st.Head(ctx)
	must(t, err)
	writes := func() (out []store.Event) {
		t.Helper()
		evs, err := y.st.EventsSince(ctx, head, 1000)
		must(t, err)
		for _, e := range evs {
			if e.Kind == "setting_changed" && e.Data["key"] == store.ShellCardsSetting {
				out = append(out, e)
			}
		}
		return out
	}
	// raise asks to turn it on as token, and says where the gateway is to
	// return, which must be one-use state of the delegation's own route.
	raise := func(token string, headers ...string) string {
		t.Helper()
		r := y.post(post, token, url.Values{"action": {"on"}}, headers...)
		loc, err := url.Parse(r.header.Get("Location"))
		if r.status != http.StatusSeeOther || err != nil || loc.Path != "/edge/reauth" {
			t.Fatalf("turning it on: %d %q, want the gateway re-authentication:\n%s", r.status, r.header.Get("Location"), r.body)
		}
		back := loc.Query().Get("return_to")
		if !strings.HasPrefix(back, "/config/delegation/fresh/") {
			t.Fatalf("the return is %q, want one-use state on the toggles' return", back)
		}
		return back
	}

	// Unset, it reads as off, and the row says so: the app's sentence, that
	// turning it on takes a fresh sign-in, and the button for the other
	// state, beside the delegation switch's row.
	r := y.getNoFollow("/config", jo)
	row := shellCardsRow(r.body)
	for _, want := range []string{
		`<p class="wv-setting__name">Shell cards</p>`, shellCardsSentence, "Turning it on takes a fresh sign-in.",
		`<span class="wv-state">off</span><form method="post" action="/config/switch/shell_cards"`,
		`<button class="wv-btn" type="submit" name="action" value="on">Turn on</button></form>`,
	} {
		if !strings.Contains(row, want) {
			t.Errorf("GET /config as jo: the Shell cards row lacks %q:\n%s", want, row)
		}
	}
	if strings.Contains(row, `value="off"`) || strings.Contains(row, "footplate") || !strings.Contains(r.body, "Yardmaster for the operator") {
		t.Errorf("GET /config as jo: the row offers off or names footplate, or the delegation row is gone:\n%s", r.body)
	}
	if got := shellCardsJSON(t, y.getNoFollow("/config", jo, "Accept", "application/json").body); got == nil || got.Switch != "off" || got.Elsewhere != "" {
		t.Errorf("the JSON of /config as jo tells the switch %+v, want off with nowhere else", got)
	}

	// A member sees no row and no word of the switch, in the page or its JSON.
	if r := y.getNoFollow("/config", sam); shellCardsRow(r.body) != "" || strings.Contains(r.body, "Shell cards") || strings.Contains(r.body, "shell_cards") {
		t.Errorf("GET /config as sam shows the switch:\n%s", r.body)
	}
	if got := shellCardsJSON(t, y.getNoFollow("/config", sam, "Accept", "application/json").body); got != nil {
		t.Errorf("the JSON of /config as sam tells the switch %+v", got)
	}
	// A member's POST is refused whatever it names, even under a sign-in
	// that is fresh, and writes nothing.
	for _, token := range []string{sam, signedIn("sam@example.net")} {
		for _, action := range []string{"on", "off", "banana"} {
			if r := y.post(post, token, url.Values{"action": {action}}); r.status != http.StatusOK ||
				!strings.Contains(squash(r.body), `<p class="wv-callout">shell cards are the operator&#39;s to turn on and off</p></header>`) {
				t.Errorf("sam turns it %s: %d:\n%s", action, r.status, r.body)
			}
		}
	}
	// A page of another site cannot turn it as the operator, and neither can
	// a request that names no origin.
	for _, origin := range []string{"https://evil.example.net", ""} {
		if r := y.post(post, jo, url.Values{"action": {"off"}}, "Origin", origin); r.status != http.StatusForbidden || !strings.Contains(r.body, "only from its own pages") {
			t.Errorf("jo's POST from the origin %q: %d:\n%s", origin, r.status, r.body)
		}
	}
	// A word that names no change is refused, and an empty one too.
	for _, action := range []string{"banana", "toggle", "true", ""} {
		if r := y.post(post, jo, url.Values{"action": {action}}); r.status != http.StatusOK || !strings.Contains(r.body, `class="wv-callout"`) {
			t.Errorf("jo posts the action %q: %d:\n%s", action, r.status, r.body)
		}
	}
	if got := reads(); got != "" || len(writes()) != 0 {
		t.Fatalf("the refusals set the switch to %q and wrote %+v", got, writes())
	}

	// On without a fresh sign-in starts one, bound to the switch, and writes
	// nothing; a return under a standing login is not fresh, and says what to
	// do again in the switch's own words.
	back := raise(jo)
	if r := y.getNoFollow(back, jo); r.status != http.StatusOK || !strings.Contains(r.body, "not fresh") || !strings.Contains(r.body, "Turn shell cards on again") || reads() != "" {
		t.Fatalf("the return with no fresh sign-in: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	// Another user's fresh sign-in does not spend it.
	if r := y.getNoFollow(back, signedIn("sam@example.net")); !strings.Contains(r.body, "raised for something else") || reads() != "" {
		t.Fatalf("a member's return of the operator's state: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	// A callback challenged while hosted must not turn it on after the
	// operator has moved the yard off-hosted, and says where it is changed.
	must(t, y.st.SetSetting(ctx, store.HostedSetting, "false", "jo"))
	if r := y.getNoFollow(back, signedIn("jo@example.net")); !strings.Contains(r.body, "in footplate&#39;s settings") || !strings.Contains(r.body, "yardr settings set shell_cards true") || reads() != "" {
		t.Fatalf("the hosted callback after the yard moved off-hosted: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	must(t, y.st.SetSetting(ctx, store.HostedSetting, "true", "jo"))

	// With the witness it turns on once, as the operator, and the row says so.
	back = raise(jo)
	fresh := signedIn("jo@example.net")
	if r := y.getNoFollow(back, fresh); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" || reads() != "true" {
		t.Fatalf("the fresh return: %d %q, the switch reads %q:\n%s", r.status, r.header.Get("Location"), reads(), r.body)
	}
	if evs := writes(); len(evs) != 1 || evs[0].Actor != "jo" || evs[0].Data["value"] != "true" {
		t.Fatalf("turning it on wrote %+v, want one change by jo to true", evs)
	}
	if r := y.getNoFollow(back, fresh); !strings.Contains(r.body, "used already") || !strings.Contains(r.body, "raise delegation or turn shell cards on again") || len(writes()) != 1 {
		t.Errorf("replaying the return: %d:\n%s", r.status, r.body)
	}
	r = y.getNoFollow("/config", jo)
	row = shellCardsRow(r.body)
	if !strings.Contains(row, `<span class="wv-state wv-state--on">on</span><form method="post" action="/config/switch/shell_cards"`) ||
		!strings.Contains(row, `<button class="wv-btn" type="submit" name="action" value="off">Turn off</button></form>`) ||
		strings.Contains(row, "Turning it on takes a fresh sign-in.") || strings.Contains(row, `value="on"`) {
		t.Errorf("GET /config after on: the row is not the one of a switch that is on:\n%s", row)
	}
	if got := shellCardsJSON(t, y.getNoFollow("/config", jo, "Accept", "application/json").body); got == nil || got.Switch != "on" {
		t.Errorf("the JSON of /config after on tells the switch %+v, want on", got)
	}

	// Off takes the operator check alone, with the standing login. The
	// session that signed in a moment ago is a strong one inside the window,
	// so on goes at once under that token and not under the standing one.
	if r := y.post(post, jo, url.Values{"action": {"off"}}); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" || reads() != "false" {
		t.Fatalf("jo turns it off: %d %q, the switch reads %q:\n%s", r.status, r.header.Get("Location"), reads(), r.body)
	}
	if r := y.post(post, fresh, url.Values{"action": {"on"}}); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" || reads() != "true" {
		t.Fatalf("turning it on inside the window it signed in: %d %q, the switch reads %q:\n%s", r.status, r.header.Get("Location"), reads(), r.body)
	}
	if r := y.post(post, jo, url.Values{"action": {"off"}}); r.status != http.StatusSeeOther || reads() != "false" {
		t.Fatalf("jo turns it off again: %d, the switch reads %q", r.status, reads())
	}
	raise(jo)
	if got := reads(); got != "false" {
		t.Fatalf("a standing login turned it on: the switch reads %q", got)
	}
	if evs := writes(); len(evs) != 4 || evs[3].Data["value"] != "false" {
		t.Fatalf("the switch wrote %+v, want on, off, on, off", evs)
	}
	if after := others(); !maps.Equal(before, after) {
		t.Errorf("the switch changed other settings: %v -> %v", before, after)
	}

	// Raised for the delegation, a sign-in returns through the same route and
	// raises the delegation alone; the switch stays where it stood.
	must(t, y.st.SetSetting(ctx, store.DelegationSetting, "off", "jo"))
	r = y.post("/config/delegation", jo, url.Values{"action": {"mail"}})
	loc, err := url.Parse(r.header.Get("Location"))
	if r.status != http.StatusSeeOther || err != nil || loc.Path != "/edge/reauth" {
		t.Fatalf("raising the delegation: %d %q", r.status, r.header.Get("Location"))
	}
	if r := y.getNoFollow(loc.Query().Get("return_to"), signedIn("jo@example.net")); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" {
		t.Fatalf("the delegation's return: %d %q:\n%s", r.status, r.header.Get("Location"), r.body)
	}
	if s, err := y.st.Settings(ctx); err != nil || s[store.DelegationSetting] != "mail" || s[store.ShellCardsSetting] != "false" {
		t.Errorf("after the delegation's return the delegation reads %q and the switch %q, want mail and false: %v", s[store.DelegationSetting], s[store.ShellCardsSetting], err)
	}

	// Behind the edge's base path the sign-in returns under it, for a form
	// and for htmx.
	for _, hx := range []bool{false, true} {
		headers := []string{"X-Forwarded-Prefix", "/y/t"}
		if hx {
			headers = append(headers, "HX-Request", "true")
		}
		r := y.post(post, jo, url.Values{"action": {"on"}}, headers...)
		to := r.header.Get("Location")
		if hx {
			to = r.header.Get("HX-Redirect")
		}
		loc, err := url.Parse(to)
		if err != nil || loc.Path != "/edge/reauth" || !strings.HasPrefix(loc.Query().Get("return_to"), "/y/t/config/delegation/fresh/") {
			t.Errorf("turning it on under /y/t (htmx %v): %d %q", hx, r.status, to)
		}
	}
}

// Where this window cannot change the switch, off a hosted yard and on a
// hosted one the view has no gateway for, the row says where it stands and
// where it is changed and draws no control; a POST of the operator's writes
// nothing and says the same, turning it on or off.
func TestWebShellCardsElsewhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const post = "/config/switch/shell_cards"
	const turnOn = "Turn it on in footplate's settings or on the yard's machine with yardr settings set shell_cards true"
	const turnOff = "Turn it off in footplate's settings or on the yard's machine with yardr settings set shell_cards false"

	// A yard that is not hosted, behind a gateway all the same.
	z := newApproveYard(t, false)
	jo := z.token("jo@example.net")
	reads := func() string {
		t.Helper()
		s, err := z.st.Settings(ctx)
		must(t, err)
		return s[store.ShellCardsSetting]
	}
	head, err := z.st.Head(ctx)
	must(t, err)
	r := z.getNoFollow("/config", jo)
	row := shellCardsRow(r.body)
	for _, want := range []string{`<p class="wv-setting__name">Shell cards</p>`, shellCardsSentence, `<span class="wv-state">off</span>`, turnOn} {
		if !strings.Contains(row, want) {
			t.Errorf("GET /config of a yard that is not hosted: the row lacks %q:\n%s", want, row)
		}
	}
	if strings.Contains(row, "<form") || strings.Contains(row, "<button") || strings.Contains(row, "fresh sign-in") {
		t.Errorf("GET /config of a yard that is not hosted draws a control:\n%s", row)
	}
	if got := shellCardsJSON(t, z.getNoFollow("/config", jo, "Accept", "application/json").body); got == nil || got.Switch != "off" || got.Elsewhere != turnOn {
		t.Errorf("the JSON of /config of a yard that is not hosted tells the switch %+v, want off, elsewhere %q", got, turnOn)
	}
	// A POST to turn it on, under a sign-in that is fresh, and one to turn
	// it off: neither writes, and each says where.
	for _, c := range []struct{ action, token, say string }{
		{"on", jo, turnOn}, {"on", z.token("jo@example.net", authAt(time.Now().Add(5*time.Second))), turnOn}, {"off", jo, turnOff},
	} {
		if r := z.post(post, c.token, url.Values{"action": {c.action}}); r.status != http.StatusOK || !strings.Contains(html.UnescapeString(r.body), c.say) || reads() != "" {
			t.Errorf("turning it %s on a yard that is not hosted: %d, the switch reads %q:\n%s", c.action, r.status, reads(), r.body)
		}
	}
	// Turned on at the yard's machine, the row says it stands on and names
	// where it is turned off, and still draws no control.
	must(t, z.st.SetSetting(ctx, store.ShellCardsSetting, "true", "jo"))
	row = shellCardsRow(z.getNoFollow("/config", jo).body)
	if !strings.Contains(row, `<span class="wv-state wv-state--on">on</span>`) || !strings.Contains(row, turnOff) || strings.Contains(row, "<form") {
		t.Errorf("GET /config of a yard that is not hosted, with it on:\n%s", row)
	}
	if r := z.post(post, jo, url.Values{"action": {"off"}}); !strings.Contains(html.UnescapeString(r.body), turnOff) || reads() != "true" {
		t.Errorf("turning it off on a yard that is not hosted: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	if evs, err := z.st.EventsSince(ctx, head, 1000); err != nil || len(evs) != 1 || evs[0].Kind != "setting_changed" {
		t.Errorf("the page wrote %+v (%v) beyond the one setting the test made", evs, err)
	}

	// A hosted yard whose view has no gateway to prove a sign-in is no better
	// placed to turn it on, and says the same.
	f := telemetryFixture(t, "jo")
	must(t, f.st.SetSetting(ctx, store.HostedSetting, "true", "jo"))
	if row := shellCardsRow(f.get("/config").body); !strings.Contains(row, turnOn) || strings.Contains(row, "<form") {
		t.Errorf("GET /config of a hosted yard with no gateway:\n%s", row)
	}
	if r := f.postForm(post, url.Values{"action": {"on"}}, "Origin", f.ts.URL); r.status != http.StatusOK || !strings.Contains(html.UnescapeString(r.body), turnOn) {
		t.Errorf("turning it on at a hosted yard with no gateway: %d:\n%s", r.status, r.body)
	}
	if s, err := f.st.Settings(ctx); err != nil || s[store.ShellCardsSetting] != "" {
		t.Errorf("a view with no gateway set the switch to %q (%v)", s[store.ShellCardsSetting], err)
	}
}
