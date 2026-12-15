package web

// JWT mode is the web view behind an auth gateway (Cloudflare Access,
// oauth2-proxy, Pomerium), where every request but /health carries a token
// the gateway signed. ServeHTTP verifies it here, against the keys fetched
// from the yard's web_jwt_jwks (internal/jwtkeys), and maps its email to a
// yard user through web_jwt_users; docs/web.md ("Behind an auth gateway")
// says what each gateway sends. It keeps beside the user the time the token
// says the gateway last authenticated the person (auth_time), which is all
// that tells a session signed in just now from a standing one
// (freshSession).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"yardr.dev/yardr/internal/jwtkeys"
	"yardr.dev/yardr/internal/store"
)

// DefaultJWTHeader is the header carrying the gateway's token when the
// yard's web_jwt_header is unset.
const DefaultJWTHeader = "Cf-Access-Jwt-Assertion"

// jwtLeeway is the clock skew expiry, not-before and an authentication time
// ahead of now allow.
const jwtLeeway = time.Minute

// authTimeMax is the last second an auth_time may name, 9999-12-31T23:59:59Z,
// the last that RFC 3339 writes: a claim past it names no time a gateway
// signed, and is kept from the conversion to a time.
const authTimeMax = 253402300799

// JWTConfig is JWT mode as the yard's web_jwt_* settings shape it: the
// issuer and audience a token must carry, the URL its keys are fetched
// from, the header carrying it, and whose token acts as whom. Users holds
// lower-cased emails (store.ParseWebJWTUsers): the table the view starts
// with, which it then keeps as the yard's web_jwt_users says (UseJWT).
//
// PrivilegedSessionMaxAge is how long after a person last authenticated
// at the gateway the view still calls their session fresh. It is the
// gateway's own limit, Kratos's privileged_session_max_age on a hosted
// yard, copied here by whoever configures both and never chosen by the
// yard; zero is unset, and with it no session is fresh.
type JWTConfig struct {
	Issuer                  string
	Audience                string
	JWKSURL                 string
	Header                  string
	Users                   map[string]string
	PrivilegedSessionMaxAge time.Duration
}

// jwtIdentity is what a verified gateway token resolves to: the yard user
// its email maps to, when the token expires, and when the gateway last
// authenticated the person (its auth_time claim), the zero time where the
// token names none. It rides the request's context under jwtUserKey.
type jwtIdentity struct {
	user     string
	exp      time.Time
	authTime time.Time
}

// jwtUserKey is the request's verified JWT identity (RequestExpiry).
type jwtUserKey struct{}

// jwtIdentityOf is the identity the request's verified gateway token
// resolved to, the zero one when the view is not in JWT mode or the
// request carried no verified token (/health, and every request with JWT
// mode off).
func jwtIdentityOf(ctx context.Context) jwtIdentity {
	id, _ := ctx.Value(jwtUserKey{}).(jwtIdentity)
	return id
}

// RequestExpiry is when the request's verified gateway token expires, the
// zero time when the request carried no verified token.
func RequestExpiry(r *http.Request) time.Time { return jwtIdentityOf(r.Context()).exp }

// freshAt is whether the identity's authentication time counts as a fresh
// sign-in at now: the window has not run out on it, and it is no earlier than
// the second that since, the time a card's challenge was raised, falls in. A
// token with no such time is never fresh. Where the window is unset, or since
// is zero because no challenge was raised, there is nothing to be fresh
// against, and both read as not fresh, never as always. A time ahead of now by
// more than the skew jwtLeeway allows is none a gateway signed.
func (id jwtIdentity) freshAt(now time.Time, window time.Duration, since time.Time) bool {
	switch {
	case id.authTime.IsZero(), window <= 0, since.IsZero():
		return false
	case id.authTime.After(now.Add(jwtLeeway)):
		return false
	}
	// Gateways write auth_time in whole seconds (a count of them, OpenID
	// Connect Core 1.0, section 2) and since has a fraction, so a sign-in in
	// the challenge's own second reads as that second's start, before since.
	// The two are compared at the token's resolution, and the cost is that a
	// sign-in up to a second before the challenge, within its own second,
	// counts as well.
	return !id.authTime.Before(now.Add(-window)) && !id.authTime.Before(since.Truncate(time.Second))
}

// freshSession is whether the request is a fresh sign-in of an operator
// after since: it acts as an operator, and the gateway's token says it
// authenticated them no longer ago than its privileged-session window and no
// earlier than the second since falls in. A standing session is none however
// new its token is: the authentication time is the gateway's word for when
// the person last proved who they are, and a token's issue time says only when
// it was minted. Whom a card is asked of is for the gate that approves it.
func (s *Server) freshSession(ctx context.Context, since time.Time) bool {
	if s.jwt == nil || !s.isOperator(ctx) {
		return false
	}
	return jwtIdentityOf(ctx).freshAt(time.Now(), s.jwt.privilegedSessionMaxAge, since)
}

// UseJWT turns JWT mode on: every request but /health must carry a token
// the gateway signed, verified against cfg, whose email maps to a user of
// the yard, and each request acts as its own user. It registers the POST
// routes, as ActAs does — registration is by mode, identity is by request —
// and fetches the keys first: JWT mode starts with keys, never without.
// Call it before the server serves.
//
// The email table follows the yard's web_jwt_users for as long as ctx lives
// (followUsers), so an address an invite maps is honoured on its next
// request with no restart; the issuer, audience, keys and header are the
// start's.
func (s *Server) UseJWT(ctx context.Context, cfg JWTConfig) error {
	switch {
	case cfg.Issuer == "":
		return errors.New("JWT mode needs an issuer (web_jwt_issuer)")
	case cfg.Audience == "":
		return errors.New("JWT mode needs an audience (web_jwt_audience)")
	case cfg.JWKSURL == "":
		return errors.New("JWT mode needs a JWKS URL (web_jwt_jwks)")
	}
	header := cfg.Header
	if header == "" {
		header = DefaultJWTHeader
	}
	v := &jwtVerifier{
		issuer: cfg.Issuer, audience: cfg.Audience,
		header: header, bearer: strings.EqualFold(header, "Authorization"),
		privilegedSessionMaxAge: cfg.PrivilegedSessionMaxAge, log: s.log,
		keys: &jwtkeys.Set{
			URL: cfg.JWKSURL, UserAgent: "yardr-web",
			// The hosted router's name: a hosted yard's keys come from it
			// over plain http, as the web_jwt_jwks setting lets them.
			PlainHosts: []string{"router"},
			RefreshFailed: func(err error) {
				s.log.Warn("the gateway's keys could not be refreshed; the cached keys keep serving", "err", err)
			},
		},
	}
	// Cloned, since a stored table is never written again: the caller's own
	// map may be.
	users := maps.Clone(cfg.Users)
	v.users.Store(&users)
	if err := v.keys.Load(ctx); err != nil {
		return fmt.Errorf("could not fetch the keys: %w", err)
	}
	s.jwt = v
	s.postRoutes()
	go s.followUsers(ctx, v)
	return nil
}

// jwtUsersRetry is how long the follower of web_jwt_users waits before it
// asks the yard again, for a read that failed and for a stream that ended.
const jwtUsersRetry = time.Second

// followUsers keeps v's email table as the yard's web_jwt_users says until
// ctx ends, as server.KeepEdge keeps the edge: an invite maps an address
// while the view runs, and that person's next request must find it, as an
// address a change takes out must be refused on its next.
//
// The head is taken before the table is read, so a change made after the
// read the view began with is in this one or on the stream behind the head,
// and is applied either way.
func (s *Server) followUsers(ctx context.Context, v *jwtVerifier) {
	// ask runs f until the yard answers: a server that is replacing itself
	// does not for a moment, and a follower that gave up would go on
	// honouring a mapping the yard had taken out. It is false only when ctx
	// ended.
	ask := func(what string, f func() error) bool {
		warned := false
		for {
			err := f()
			if err == nil {
				return true
			}
			if !warned && ctx.Err() == nil {
				warned = true
				s.log.Warn("web_jwt_users: cannot "+what+"; asking again", "err", err)
			}
			select {
			case <-ctx.Done():
				return false
			case <-time.After(jwtUsersRetry):
			}
		}
	}
	var head uint64
	if !ask("read the event log", func() (err error) { head, err = s.st.Head(ctx); return err }) {
		return
	}
	reload := func() bool {
		return ask("read the setting", func() error {
			users, ok, err := s.settingUsers(ctx)
			if err == nil && ok {
				v.users.Store(&users)
			}
			return err
		})
	}
	if !reload() {
		return
	}
	store.Follow(ctx, s.st, head, jwtUsersRetry, func(e store.Event) {
		if e.Kind == "setting_changed" && e.Data["key"] == store.WebJWTUsersSetting {
			reload()
		}
	}, nil)
}

// settingUsers is the table the yard's web_jwt_users says now. An unset
// setting says none: the empty table, which every address misses. ok is
// false, after a warning, for a value that does not parse: the shape is
// checked when the setting is set, so such a value is no word of the
// operator's, and the table in place stands. The warning names no address,
// which the parser's own words quote.
func (s *Server) settingUsers(ctx context.Context) (users map[string]string, ok bool, err error) {
	all, err := s.st.Settings(ctx)
	if err != nil {
		return nil, false, err
	}
	raw := all[store.WebJWTUsersSetting]
	if raw == "" {
		return map[string]string{}, true, nil
	}
	if users, err = store.ParseWebJWTUsers(raw); err != nil {
		s.log.Warn(store.WebJWTUsersSetting + " does not parse, so the view keeps the table it has")
		return nil, false, nil
	}
	return users, true, nil
}

// jwtVerifier verifies a gateway's tokens against its keys and maps each to
// a yard user.
type jwtVerifier struct {
	issuer   string
	audience string
	keys     *jwtkeys.Set
	header   string
	// bearer strips a Bearer prefix: the token arrives as one on
	// Authorization only.
	bearer bool
	// users is the email table, lower-cased email to user. It is replaced
	// whole (followUsers) and a stored map is never written again, so a
	// request that loads it once reads the table as it was or as it is,
	// never a half of each.
	users atomic.Pointer[map[string]string]
	log   *slog.Logger
	// privilegedSessionMaxAge is JWTConfig's, read by freshSession.
	privilegedSessionMaxAge time.Duration
}

// verify is the request's identity, or the refusal's code and sentence:
// a missing header or an invalid token is 401, an email no user has is
// 403, and no usable keys at all is 503.
func (v *jwtVerifier) verify(r *http.Request) (jwtIdentity, int, string) {
	deny := func(code int, msg string) (jwtIdentity, int, string) { return jwtIdentity{}, code, msg }
	raw := r.Header.Get(v.header)
	if v.bearer {
		raw = cutBearer(raw)
	}
	if raw == "" {
		return deny(http.StatusUnauthorized, "the gateway's token is missing: the "+v.header+" header is not on the request")
	}
	want := jwtkeys.Expect{Issuer: v.issuer, Audience: v.audience, Leeway: jwtLeeway}
	verified, err := v.keys.Check(r.Context(), raw, want)
	switch {
	case errors.Is(err, jwtkeys.ErrNoKeys):
		v.log.Warn("no keys verify the gateway's tokens", "err", v.keys.LastError())
		return deny(http.StatusServiceUnavailable, "no keys verify the gateway's tokens: none could be fetched")
	case err != nil:
		return deny(http.StatusUnauthorized, "the gateway's token is invalid: "+err.Error())
	}
	email, _ := verified["email"].(string)
	if email == "" {
		return deny(http.StatusUnauthorized, "the gateway's token is invalid: it names no email")
	}
	// The issuer's email is trusted (docs/web.md states whose): only a
	// claim that says otherwise refuses the token.
	if ev, ok := verified["email_verified"]; ok && ev != true {
		return deny(http.StatusUnauthorized, "the gateway's token is invalid: its email is unverified")
	}
	user, ok := (*v.users.Load())[strings.ToLower(email)]
	if !ok {
		return deny(http.StatusForbidden, "the gateway's token names "+email+", and the yard has no user with that email ("+store.WebJWTUsersSetting+")")
	}
	// Expiry was required and verified above; the stream closes at it.
	var exp time.Time
	if at, _ := verified.GetExpirationTime(); at != nil {
		exp = at.Time
	}
	return jwtIdentity{user: user, exp: exp, authTime: authTimeOf(verified)}, 0, ""
}

// authTimeOf is when the token says the gateway last authenticated the
// person: its auth_time claim, a number of seconds since the epoch (OpenID
// Connect Core 1.0, section 2). The zero time is none: no claim, one that is
// not a number, or one that names no time a gateway signs (the epoch or
// before, or past authTimeMax). No other claim stands in for it: a token's
// iat says when it was minted, and a standing session mints new tokens all
// day. A claim that cannot be read refuses nothing, since gateways whose
// tokens carry none are served all the same.
func authTimeOf(claims jwt.MapClaims) time.Time {
	secs, ok := claims["auth_time"].(float64)
	// A positive test, so that a NaN fails as well.
	if !ok || !(secs > 0 && secs <= authTimeMax) {
		return time.Time{}
	}
	whole, frac := math.Modf(secs)
	return time.Unix(int64(whole), int64(frac*float64(time.Second)))
}

// cutBearer is the token of an Authorization value: the word after Bearer,
// or the value itself when it names no scheme.
func cutBearer(v string) string {
	if len(v) > 7 && strings.EqualFold(v[:6], "bearer") && v[6] == ' ' {
		return strings.TrimSpace(v[7:])
	}
	return v
}
