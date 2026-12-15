# The web view

`yardr web serve` shows the yard in a browser. It is a client of the yardr
server, as `yardr bdp serve` is. Without `--as`, `YARDR_WEB_AS` or the
`web_as` setting it reads only: no page takes a write, and every route
refuses any method but GET and HEAD. With one of them it acts as that
user too, for a browser that has opened the view's token URL: the talk
page sends its mail as them, a bead's page
answers its asks and sends the bead on, the Previews page approves,
refuses, stops and restarts, the Telemetry page turns the telemetry
switch on or off where that user is the operator, and the People page
files a teammate's invite where the yard is hosted
([Acting as a user](#acting-as-a-user)), the Pairing page files the
viewer's own pairing card and approves it in JWT mode
([Behind an auth gateway](#behind-an-auth-gateway)), and Config's
delegation switch lowers or raises the yardmaster's step and its Shell cards
switch turns shell cards on or off, each for the operator alone, and nothing
else takes a write.

```sh
yardr web serve                          # http://127.0.0.1:8791/
yardr web serve --addr 127.0.0.1:9000
yardr web serve --as mckean              # acts as mckean: talk, asks, moves; prints a URL to open once
yardr web open                           # opens the view in your browser, where it acts too
curl -s localhost:8791/                                  # the page
curl -s -H 'Accept: application/json' localhost:8791/    # the same data
```

## The address

The view listens on `--addr` when it is given, else on `YARDR_WEB_ADDR` when
set in the command's environment, else on the yard's `web_addr` setting,
else on `127.0.0.1:8791`. `yardr web serve`, `yardr web start` and
`yardr web install` ([Keeping it running](#keeping-it-running)) all go by
that order, so a yard that sets the address needs no flag at any of them:

```sh
yardr settings set web_addr 127.0.0.1:8792   # a second yard on this machine
yardr web start                              # http://127.0.0.1:8792/
YARDR_WEB_ADDR=127.0.0.1:8793 yardr web start # the environment overrides the setting
yardr web start --addr 127.0.0.1:9000        # --addr still wins
```

A port of 0 asks for a free port: with `--addr 127.0.0.1:0` (or that
address from `YARDR_WEB_ADDR` or `web_addr`) the view listens where the
machine has room, and the start prints the bound address (the serve logs
it). The sandbox origin beside it takes a free port on the same host
too, unless `--pages-addr`, `YARDR_WEB_PAGES_ADDR` or `web_pages_addr`
gives it an address, so a view on a free port starts on a machine whose
own view holds `127.0.0.1:8789`, and the start prints both bound
addresses. `--pages-addr 127.0.0.1:0` asks the same of the origin alone;
any other address given for it is taken as written, and a port that is
taken fails the view.

The setting takes what `--addr` takes on loopback (next) and refuses the
rest with the same sentence. It moves nothing that runs: a view keeps its
address until it is stopped and started again, and a login service keeps
the one in its file until `yardr web install` is run again. `yardr settings
set web_addr` says so, and `yardr web status` prints the address of each
view that runs. `yardr bdp serve` has `bdp_addr` the same way
([configuration.md](configuration.md#settings)).

The user the view acts as resolves the same way: `--as` when it is
given, else `YARDR_WEB_AS` when set in the command's environment, else
the yard's `web_as` setting, else read-only
([Acting as a user](#acting-as-a-user)). `yardr web serve`,
`yardr web start` and `yardr web install` all go by that order, so a
yard that sets the user needs no flag at any of them:

```sh
yardr settings set web_as mckean   # the view acts as mckean
yardr web start                    # acts as mckean: talk, asks, moves
YARDR_WEB_AS=jo yardr web start    # the environment overrides the setting
yardr web start --as jo            # --as still wins
```

Setup (`yardr init`, or the first run's forms) sets `web_as` to the
operator when none is set, so a new yard's view acts from its first
start. A view that still reads only says so on each ask card, with the
commands to answer it.

The sandbox origin, where a note's pages run ([One bead](#one-bead)),
listens on `--pages-addr` when it is given, else on
`YARDR_WEB_PAGES_ADDR` when set in the command's environment, else on
the yard's `web_pages_addr` setting, else on `127.0.0.1:8789` (a free
port when the view's own port is 0, [above](#the-address)), on loopback
like the view and under the same Host rules (`--unsafe` opens it on
every interface too, on its port). A second yard on this machine sets
both addresses, as the view's address alone no longer moves it off the
first yard's ports:

```sh
yardr settings set web_addr 127.0.0.1:8792
yardr settings set web_pages_addr 127.0.0.1:8788   # its sandbox origin
```

## Loopback only

By default the view listens on the loopback interface and nowhere else;
an address on another interface is refused unless `--unsafe` is given
(below):

- `--addr` takes `127.0.0.1`, `::1` or `localhost` with a port. Any other
  address, and one with no host (`:8791` listens on every interface), is
  refused before the yard is touched, with a message that says why.
- A request whose `Host` header is not a loopback name (`localhost`,
  `127.0.0.1`, `[::1]`) or a name given with `--host`
  ([Behind a proxy](#behind-a-proxy)) is answered 421. A page on another
  site can otherwise point a name of its own at 127.0.0.1 and read the
  yard through the visitor's browser (DNS rebinding). The 421 says which
  names are answered and, for a name that could be a host's, how to add
  it:
  `... ask for it as localhost or 127.0.0.1, not yard.example.net:8791. If that name is this machine's, start the view with --host yard.example.net`.

To look at a yard on another machine, forward both ports over ssh
(`ssh -L 8791:127.0.0.1:8791 -L 8789:127.0.0.1:8789 host`; the second
forward carries `run` pages), or put a proxy of your own in front of the
view (next).

The sandbox origin beside the view is fenced the same way: loopback
only, the same Host rules and 421s, and it answers to its public name
(`--pages-host`) besides, where one is given.

### Behind a proxy

`yardr web serve --host <name>` without `--unsafe` leaves the view on
loopback, exactly as above, and answers to that name as well as the
loopback names. It is for a view with a proxy of yours in front of it on
the same machine: the proxy takes the request from elsewhere under its own
name and hands it to the view on loopback, and the view answers because you
said that name is this machine's.

```sh
yardr web serve --host yard.example.net   # still 127.0.0.1:8791, answers to yard.example.net too
```

yardr knows nothing of the proxy: it sets none up, looks for none, does no
TLS and, outside JWT mode, reads no header a proxy adds
(`X-Forwarded-Host`, `X-Forwarded-For`, a user's name). In JWT mode it
reads the one configured header (`web_jwt_header`) and verifies the signed
token it carries ([Behind an auth gateway](#behind-an-auth-gateway)). What
it asks of one, whichever it is:

- **Forward the `Host` header unchanged.** The view compares the header it
  gets with the names it was given, in any case and with any port. In nginx
  that is `proxy_set_header Host $host`. A proxy that rewrites `Host` to a
  loopback name (`localhost`, `127.0.0.1`) needs no `--host` at all.
- **TLS and access are the proxy's.** The view speaks plain HTTP to
  loopback and has no login: whoever the proxy lets through reads the whole
  yard. Who that is, the proxy says (a private network's membership, a
  login of its own). A view that acts takes its writes from a browser that
  holds its cookie besides, which the token URL buys under the name the
  browser reaches the view by ([Acting as a user](#acting-as-a-user)).
- **Name only names whose resolution you control**: the machine's name on a
  private network of yours, a name in DNS you run, a name you assigned at
  the proxy. Under a name someone else controls, their pages could point it
  at 127.0.0.1 and read the yard through a visitor's browser, which is what
  the 421 is there to stop.

What the view answers to is then the loopback names and the names given,
and nothing is added to them:

- A name not given is 421, and the text names the flag.
- This machine's own host name, with or without `.local`, is 421 unless you
  give it with `--host`: only `--unsafe` answers to it unasked.
- An IP address off loopback in the `Host` header is 421, and `--host` with
  one is refused: that is `--unsafe`'s.
- A wildcard (`*`, `*.ts.net`) and an empty name are refused, as under
  `--unsafe`: a view that answers to every name has no guard left.

The flag takes one name or a comma list and may be repeated
(`--host yard.example.net --host yard.lan`). The view says what it answers
to when it starts:
`serving the yard url=http://127.0.0.1:8791/ pages=http://127.0.0.1:8789/ answers_to="a loopback address, localhost, yard.example.net"`.
`yardr status` and `yardr web status` still call such a view
`this machine only`: loopback is all it listens on. Every client that comes
through the proxy is the one loopback client to the stream limits
([The stream](#the-stream), **How many**). `yardr web start` and
`yardr web install` take the same `--host`, for a view no terminal runs
([Keeping it running](#keeping-it-running)).

One example, with Tailscale's `tailscale serve`, which shares a port on
loopback with the devices of your tailnet over HTTPS. Any other proxy that
keeps to the three points above does as well. Below, `yard.tailnet-name.ts.net`
stands for your machine's name on your tailnet. Run against the view on
14 Oct 2026 (Tailscale client 1.102.4, tailscaled 1.94.1):

```sh
yardr web install --host yard.tailnet-name.ts.net --as mckean   # or: yardr web serve --host yard.tailnet-name.ts.net
tailscale serve --bg --https=8444 http://127.0.0.1:8791         # https://yard.tailnet-name.ts.net:8444/ -> 127.0.0.1:8791
```

`tailscale serve` passes the tailnet name through as `Host`, with the
port: an echo server on a spare tailnet-only port saw
`Host=yard.tailnet-name.ts.net:8445`
(`X-Forwarded-Host` the same, `X-Forwarded-Proto=https`). So
`--host <tailnet name>` is required, and the view matches it with the port
present. The `--https=8444` gives the view a tailnet-only port of its own:
port 443 of that tailnet name is Funnel (public, the hooks), so the view
is not served there.

A view that acts prints its token URL under loopback, which is this
machine's. A browser behind the proxy opens it under the name it reaches the
view by, with the same token: `https://yard.tailnet-name.ts.net:8444/?token=<token>`,
once, and its cookie is that name's ([Acting as a user](#acting-as-a-user)).
The token is the `token` of the view's record (`jq -r .token
<home>/webviews/web-*.json`). That step is not part of the run above.

A proxy in front of the view forwards the sandbox origin's port too:
run links name the view's host on the origin's port
(`//yard.example.net:8789/blobs/<hash>`), so the proxy passes that port
to where the origin listens, as it passes the view's, with the Host
header unchanged. Where the origin should have a name of its own
instead, route a second name to it and give that name with
`--pages-host` (`YARDR_WEB_PAGES_HOST`, or the yard's `web_pages_host`
setting, as `--pages-addr` goes by its own three):

```sh
yardr web serve --host yard.example.net --pages-host pages.yard.example.net
```

Run links then use the second name on the port the view was reached by
(`//pages.yard.example.net/blobs/<hash>`), and the origin answers to it
besides the view's names. Name only a name whose resolution you control,
as with `--host`; the loopback rules above hold for the origin's own
port either way.

Through the edge (a view reached under `/y/<name>/`) pages show no Run
link, because the edge carries the view's address only. Open still works.

### Behind an auth gateway

With an auth gateway in front of the view — one that logs the visitor in
and forwards each request with a signed JWT proving who they are — the view
verifies that token on every request but `/health`, and maps its email to
a user of the yard. Setting `web_jwt_issuer` turns this JWT mode on:

```sh
yardr settings set web_jwt_issuer https://team.cloudflareaccess.com
yardr settings set web_jwt_audience <the application's AUD tag>
yardr settings set web_jwt_jwks https://team.cloudflareaccess.com/cdn-cgi/access/certs
yardr settings set web_jwt_users mckean@example.net=mckean
yardr web install --host yard.example.net
```

Each gateway is one row, not one code path: the header carrying the token,
the issuer (`iss`) and audience (`aud`) it must carry, and the URL its keys
are fetched from.

| Gateway | Header (`web_jwt_header`) | Issuer (`web_jwt_issuer`) | Keys (`web_jwt_jwks`) | Audience (`web_jwt_audience`) |
|---|---|---|---|---|
| Cloudflare Access | `Cf-Access-Jwt-Assertion` | `https://<team>.cloudflareaccess.com` | `https://<team>.cloudflareaccess.com/cdn-cgi/access/certs` | the application's AUD tag |
| oauth2-proxy | `Authorization` (the ID token as `Bearer`, with `--pass-authorization-header`) | the provider's issuer | the provider's `jwks_uri` | the OAuth client id |
| Pomerium | `X-Pomerium-Jwt-Assertion` | `https://authenticate.<yours>` | `https://authenticate.<yours>/.well-known/pomerium/jwks.json` | the route's domain |

Cloudflare mirrors the token as a `CF_Authorization` cookie too, but the
header is authoritative and the only carrier the view reads. oauth2-proxy
also passes an access token as `X-Forwarded-Access-Token`
(`--pass-access-token`); that is a JWT only with some providers, so prefer
the ID token. Its `X-Forwarded-User` and `X-Forwarded-Email` stay untrusted,
as every bare header does: anything on loopback can set one. Pomerium sends
its assertion only with identity headers enabled, globally or for the route
(`pass_identity_headers`, false by default).

Whose email the view trusts is the operator's call: a signature proves the
gateway asserted the address, not that its identity provider checked the
visitor owns it, so pick a gateway whose provider verifies emails. A token
whose `email_verified` claim is present and false is refused.

In JWT mode `--as`, `YARDR_WEB_AS` and `web_as` are refused at start — no
request is ever served as the default user — and so is a start without
`web_jwt_audience` or `web_jwt_jwks`, or while the keys cannot be fetched.
A request without the header, or with a token that is malformed, badly
signed, expired, of another issuer or for another audience, is 401; a valid
token whose email maps to no user is 403, and so is a valid token for a
user the yard removed, with no restart between the removal and the
refusal. The email table follows `web_jwt_users` while the view runs, a
moment after each change and with no restart: an address a change maps is
honoured on its next request, one it takes out is refused on its next, and
a cleared setting refuses every address; the rest of the `web_jwt_*`
settings are read when the view starts. The sandbox origin takes the same token on every request, so a
note's bytes have no tokenless path. A reader on the yard's own machine,
which holds no token, reads through the local-read listener instead
([below](#a-reader-on-this-machine---local-read)).

Each request then acts as its own user: the talk page holds the visitor's
conversation and sends mail as them, an ask answers where it is addressed
to them, a bead sends on where it waits for them, and the home and line
needs queue shows each visitor only the asks addressed to them — two
visitors act as themselves on one view, and read as themselves too: the
stream, the feed and a bead's history tell each visitor their own events
([The stream](#the-stream)). The POST routes exist in JWT mode
as with `--as`, and a form's POST is still taken only from the view's own
pages ([Acting as a user](#acting-as-a-user)). The event stream closes when
its user is removed or the token expires, and the client reconnects with a
fresh token. `yardr
status` and the start line say whose tokens the view verifies (`jwt from
<issuer>`).

A token may also say when the gateway last authenticated the person, in its
`auth_time` claim (seconds since the epoch, as OpenID Connect writes it).
The view keeps that time beside the user and the expiry. It is what tells a
session that signed in just now from one that has stood for days: a gateway
mints new tokens all day on a standing session, so a token's age says
nothing, and only the authentication time moves when the person proves who
they are again. The time is fresh while it is no older than
`web_jwt_privileged_session_max_age`, the gateway's own limit for a
privileged session (Kratos's `privileged_session_max_age` on a hosted yard).
A token without the claim is never fresh, so a gateway that signs none
leaves every session not fresh; and a claim that cannot be read is served
like none, since reading it refuses nothing. A strong card's approval is
what reads it ([One bead](#one-bead)).

#### Under a base path: `X-Forwarded-Prefix`

The edge serves a yard's view under `/y/<name>/` on its own host, and takes
that prefix off the path before it passes the request on, so the view's
routes are the ones it always has. What the view writes back must carry the
prefix again: every link, asset, form action, htmx request, the stream's
address, the stream's fragments, and every `Location` and `HX-Redirect`. The
edge names it per request, in `X-Forwarded-Prefix: /y/<name>`, and the view
writes every address under it. The edge's own re-authentication
(`/edge/reauth`) stays at the root of its host, and the page it returns to
is named under the prefix.

The view reads the header in JWT mode alone, which is the mode it runs in
behind the edge, and only as `/y/` and a name by the edge's rule (lower case
letters, digits and `-`, up to 63, not starting with `-`). Any other value
is ignored as if absent, and so is the header outside JWT mode. Without it
the pages are as they are on the view's own address.

It is a header and not a setting because the same view answers on its own
address too (`yardr web`, a reader through the local-read listener): a
setting would put the prefix on those pages, whose paths have none. Cookies
keep `Path=/`, and the local-read listener's JSON names no prefix.

#### A reader on this machine: `--local-read`

In JWT mode the view's own address asks every request but `/health` for the
gateway's token, and a process on the yard's machine that reads the view's
JSON (a dashboard's server-side fetch, a script) holds none. `--local-read
<addr>` gives it a way in that is not the gateway's: a second listener
beside the view's own that answers the view's read-only JSON and its stream
with no token. No token is minted, stored or sent. The trust is the
machine's, as the view's own local reading was before JWT mode: the view
has no login, and who may read the yard from this machine is the machine's
business. The gateway path is untouched: the view's own address answers 401
to a request with no token, as ever.

```sh
yardr web install --local-read 127.0.0.1:8793
curl -s http://127.0.0.1:8793/beads                        # JSON, with no token
curl -sN 'http://127.0.0.1:8793/events?format=json&after=0'  # the events anyone is told, then live
curl -s http://127.0.0.1:8791/beads                        # 401: the view's own address still asks
```

- **None unless asked for.** `yardr web serve`, `yardr web start` and
  `yardr web install` take the flag, with an address. There is no default,
  no variable and no setting, and no port derived from the view's: without
  the flag the view opens nothing beside its own and the sandbox origin's.
  `yardr web install` writes it into the service's file, so the listener
  comes back at every login ([Keeping it running](#keeping-it-running)). It
  works on a view that is not in JWT mode too, and on one that acts: it asks
  no cookie either, and its reader acts as no one.
- **Loopback under every flag.** `--unsafe` and `--host` widen the view,
  never this: an address off loopback (`0.0.0.0:8793`, a LAN address, a
  name that is not this machine's, one with no host) is refused before
  anything starts, `--unsafe` or not, and `yardr web start` and `yardr web
  install` refuse it as they refuse the view's. Do not point a proxy or a
  tunnel at it: it asks for no token, so a gateway in front of it would
  admit its visitors to the yard's lists with no token to check.
- **What it serves.** GET and HEAD for `/depots`, `/flows`, `/groups`,
  `/routes`, `/crew`, `/beads` (and `/beads?all=1`), `/beads/<id>`,
  `/sessions` and `/deps`, and the stream `/events?format=json`
  ([The stream](#the-stream)). Each is answered as JSON whatever the
  request's `Accept` says, since this listener serves no page; they are the
  answers a visitor with no user gets from the view ([Pages](#pages)). Its
  reader acts as no one: it is told what the yard tells anyone, and the
  mail that the stream tells a mail's parties alone it does not carry.
  The stream streams JSON only: the other `format`s are 400.
- **What it refuses.** Any method but GET and HEAD is 405, with `Allow: GET,
  HEAD`, on every path. Every other path is 404, in JSON: the pages and the
  talk page with its forms, blobs, assets, pairing and the sign-in returns,
  `/limits`, `/previews`, `/people`, `/peers`, `/telemetry`, `/health` and the rest. A
  `Host` header that names no host of this machine's is 421, with the same
  rules as on the view ([Loopback only](#loopback-only)).
- **If its port is taken** the view still serves, and its log warns that the
  local reader is unavailable (`the local reader is unavailable: ...`).
- **Where to find it.** The serve log names it
  (`local_read=http://127.0.0.1:8793/`), the view's record has it as
  `local_read_addr` (`yardr status --json | jq -r '.web.views[].local_read_addr'`),
  and `yardr status` and `yardr doctor` add `local read at 127.0.0.1:8793`
  to the view's line ([Where it runs](#where-it-runs)). It is a reader's
  door and no address for a browser: the view's URL is the one to open.

### `--unsafe`: every interface

`yardr web serve --unsafe` listens on `0.0.0.0:8791` (on the selected
address's port), every interface, so
that a phone on the same LAN can open `http://<this machine's IP>:8791/`.
Outside JWT mode there is still no authentication for reading: anyone who can
reach this machine on that port can read the yard as nobody — its beads, its
feed and its lists, but no mail and nothing held for the operator. A view that acts is
refused `--unsafe` there: the token and the cookie that guard its writes
would cross the network over plain HTTP, where anyone on it can read them, so
`--as`, `YARDR_WEB_AS` or `web_as` together with `--unsafe` ends at start and
says so ([Acting as a user](#acting-as-a-user)). In JWT mode every request
but `/health` needs a token the gateway signed, and each request acts as its
own user. With none of `--as`, `YARDR_WEB_AS` and `web_as` the view stays
read-only.

- With `--unsafe`, `--addr` takes any address: `:9000`, `0.0.0.0:9000`, or
  one LAN address (`192.168.178.90:9000`) to listen on that interface only.
- Without `--unsafe` nothing changes, and the refusal of an address off
  loopback names the flag.
- A request is answered when its `Host` header is an IP address (any), a
  loopback name, or this machine's host name as `os.Hostname` gives it,
  with or without `.local`, in any case (`devbox` and
  `devbox.local`), or a name given with `--host` (below). Every
  other name is still answered 421, so a page on another site cannot read
  the yard through a visitor's browser by pointing a name of its own at
  this machine.
- `--host <name>` names a host the machine is reached by and cannot work
  out by itself: its name in the LAN's DNS, on a tailnet, or a proxy's.
  It is answered as the machine's own names are, in any case and with any
  port. The flag takes one name or a comma list and may be repeated
  (`--host yard.example.net --host yard.lan`). A wildcard (`*`,
  `*.ts.net`) and an empty name are refused: a view that answers to every
  name has no guard left. Without `--unsafe` the flag names hosts for a
  view on loopback ([Behind a proxy](#behind-a-proxy)).
- The 421 says which names are answered and, for a name that could be a
  host's, how to add it:
  `... not yard.example.net:8791. If that name is this machine's, start the view with --host yard.example.net`.
- The event streams one address may hold open, and all addresses
  together, are limited ([The stream](#the-stream), **How many**), so a
  device on the network cannot hold streams open without end. Loopback's
  are counted apart.
- Outside JWT mode it logs one warning when it starts:
  `no authentication: anyone who can reach this machine on port 8791 can read the yard`.
- In JWT mode the warning says requests other than `/health` need a token
  signed by the gateway.
  The line after it says what the view answers to:
  `serving the yard url=http://[::]:8791/ pages=http://[::]:8789/ answers_to="an IP address, localhost, devbox, devbox.local, yard.example.net"` when started with `--unsafe --host yard.example.net`.

## Acting as a user

The view acts as `--as` when it is given, else as `YARDR_WEB_AS` when
set in the command's environment, else as the yard's `web_as` setting
(`yardr settings set web_as <user>`), and reads only with none of them.
`yardr web serve`, `yardr web start` and `yardr web install` all go by
that order: a start and an install hand on `--as` only when it is
given, so a view of theirs without it reads the setting itself, at
every start. Whoever the view acts as must be a user of the yard
(`yardr user list`): with any other name it refuses to start, naming
the flag, the variable or the setting the name came from. For a browser
that has opened the view's token URL ([below](#the-token-and-the-cookie))
the talk page ([Talk](#talk)) then holds the user's conversation with a crew
member or another user,
live, with the form that sends it mail as them through the socket's `Mail`
([api.md](api.md#mail)), as that user. An ask to the user answers with
buttons, on the overview's card and on its bead's page, through the socket's
`AnswerAsk`, `DeferAsk` and `DeclineAsk`. On its bead's page a weighty
card shows its weight first, one line a class, and since the page has no
gate to put before it, the card offers no control the yard would refuse
for want of its person's word that the weight was seen (`weighed`,
[api.md](api.md#weighty-cards)): a secret ask shows no field and no
giving, a mapping ask shows its options as a list with no pick, and each
names the terminal command instead, where the card is given or picked,
with Put aside and Decline staying as ever. In a hosted window the bead's
page is the exception for a secret ask: it gives there under a fresh
sign-in, and for a mapping ask: an operator picks there under a fresh
sign-in ([One bead](#one-bead)). The overview's card follows the page: a weighty card shows its weight first there too,
a mapping card offers its picks to an operator in a hosted window as
its bead's page does and names the pick's terminal command instead
everywhere else, and the words stay with Put aside and Decline. A strong card — trust
or code in its weight — is the exception on a hosted yard: the overview's
card approves it as its bead's page does ([One
bead](#one-bead)). A giving or a writing pick posted straight at the
handler is still the yard's to refuse, in its own words, with nothing
written. A bead in a stage that waits for
the user sends on as `yardr review` offers it, with a note
([One bead](#one-bead)). The Previews page approves, refuses, stops and
restarts as the user, through the socket's `ApprovePreview`,
`RefusePreview`, `PreviewStop` and `RestartPreview`, and the store's
rules refuse what the user may not (approve, refuse and restart are the
operator's; stop is the proposer's or the person's), in their own words,
with nothing written. The Telemetry page turns the telemetry switch on
or off as the user, through the socket's `TelemetrySet`, and only where
that user is the operator: anyone else is shown no switch and no
control, and a write of theirs is refused with the page redrawn. The
People page files a teammate's invite as the operator, through the
socket's `InviteTeammate` ([api.md](api.md#inviteteammate)), on a view that
holds the gate for a weighty card alone, which is a hosted yard's; the card
is approved on its bead's page ([One bead](#one-bead)). The Pairing page
files the viewer's own pairing card through `DevicePairAskOwn` and
approves it through `ActCard`, in JWT mode
([Behind an auth gateway](#behind-an-auth-gateway)). Config's delegation
switch lowers or raises the yardmaster's step as the operator alone,
through `SetSetting`'s `delegation` setting. Config's Shell cards switch turns
`shell_cards` on or off as the operator alone, through the socket's `SetSwitch`
([api.md](api.md#setswitch)), on a hosted yard's view that holds the gate for a
weighty card. Every
other route stays GET, and with none of
them every route is GET as before: the talk page then says the view does
not act, and a test holds the view to it.

```sh
yardr settings set web_as mckean   # the view acts as mckean, with no flag
yardr web serve --as mckean
yardr web install --host yard.tailnet-name.ts.net --as mckean   # behind tailscale serve, for a phone
```

Each write carries the revision the page was drawn from: one from a page
the bead has since left behind is refused, and the page comes back redrawn
with why, so two tabs answering the same ask leave one answer and one
refusal.

A form's POST is taken only from the view's own pages: a page on another
site cannot make a visitor's browser act as the view's user. What is
compared is the request's `Origin` header, and this is how it is matched:

- The scheme is `http` or `https`: `https` where an edge stands in front
  and ends TLS there, `http` to the view itself. Anything else is refused,
  and so is a missing `Origin`.
- The host must match the request's `Host` (case-insensitively). That host
  is already checked against the names the view answers to: a loopback name
  or a name given with `--host` ([Behind a proxy](#behind-a-proxy)); with
  `--unsafe`, it may also be an IP address. Other names the view answers to
  are still different origins, so a page at `localhost` cannot post to a
  request addressed as `yard.example.net`.
- The explicit port must match the request's `Host`. A proxy in front
  forwards that host unchanged, so its external port is checked here; it
  need not be the view's own listening port. The scheme is not compared:
  the edge may end TLS and forward the request to the view over HTTP.

Anything else is answered 403 and sends nothing. `Origin` is the browser's
own header, and a client that is no browser sets it as it likes
(`curl -H 'Origin: http://127.0.0.1:8791'`): the check keeps a page on
another site out, and nothing more. What keeps another client out is the
token ([next](#the-token-and-the-cookie)).

The view has no login of its own: who reads it is the edge's to say — the
private network's membership, a login of its own — as who reads the yard is
([Behind a proxy](#behind-a-proxy)). Who acts as its user is whoever holds
its cookie, and that is whoever opened its token URL. `yardr status` says
whom a view acts as (`this machine only, acts as mckean`), and the start line
carries it too (`serving the yard url=http://127.0.0.1:8791/ pages=http://127.0.0.1:8789/ acts_as=mckean`),
whether the flag, the variable or the setting named the user. Behind an auth
gateway the view acts per request instead of as one user: each visitor's
token maps to their own user ([Behind an auth
gateway](#behind-an-auth-gateway)), and none of what follows applies.

### The token and the cookie

Loopback is open to every process on the machine and to every page the
visitor's browser opens, and the origin check above is a client's own word.
Outside JWT mode a view that acts therefore asks for a secret of its own,
one per serve, and acts for the browsers that hold it:

- **The token** is 256 random bits, in hex. The view makes it when it starts
  and keeps it in its record in `<home>/webviews/`
  ([Where it runs](#where-it-runs)), a file of mode 0600 in a directory of
  0700, which only you can read. In a terminal it prints the token once, in
  a URL on a line of its own, as Jupyter does:

  ```
  To act as mckean, open this URL in your browser: it trades the token for a cookie, and the view takes writes from that browser alone
    http://127.0.0.1:8791/?token=3f9c7a…
  ```

  A view that no terminal runs (`yardr web start`, the login service) writes
  its log where the terminal would be, and a log is read by more than you (a
  service's is made by its manager, with the mode it likes). It says there
  only to run `yardr web open`, and the token stays in the record.
- **The cookie.** A GET to any page with the right `?token=`, compared in
  constant time, is answered with a cookie and a redirect to the same URL
  without the token, so that the token does not stay in the address bar. The
  cookie is `HttpOnly` and `SameSite=Strict`, for the whole view and for the
  browser's session, and it holds a keyed hash of the token, not the token.
  It is named for the port the view was reached on (`yardr_web_8791`): a
  browser sends a host's cookies to every port of it, so two views on one
  machine would otherwise trade one cookie. It has no `Secure` attribute: the
  view speaks plain HTTP, which a browser may refuse that one from, and a
  proxy that ends TLS can add it.
- **The CSRF value.** Every form of the view carries a hidden field, `csrf`,
  and a write must send it back with the cookie: in the form, or, from a
  script, in an `X-CSRF-Token` header. It is another keyed hash of the token.
  `SameSite` keeps the requests of another site from carrying the cookie, but
  not those of a page on another port of the same host (the sandbox origin's,
  for one), which has no way to know the value.

A write that lacks the cookie or the CSRF value, or carries one that is not
this view's, is answered 403 and changes nothing, on any route and by any
method: a route that takes writes later is guarded without being named. The
origin check stays, and applies as well. Only a GET carries the token to a
cookie; a POST with one is a write without a cookie.

Reads are not guarded, as before. A request without the cookie reads as on a
view with no `--as`: it acts as no one, so it is drawn no form
(`form-action 'none'`), the overview's card stands without its answer row, a
mail's file is not served to it, and the talk page says that the view acts,
and for which browsers it does ([Talk](#talk)).

`yardr web open` opens the view that runs in this machine's browser: at the
URL with its token where the view acts, and at its plain address where it does
not. It takes the token from the view's record, so a view that was started
again, with a token of its own, is opened the same way. `--addr <host:port>`
names the view when several run. Where no browser opens (a machine with no
display), it prints the URL, token included, since that is all there is to
open it by. `--print` prints that URL instead of opening it, and opens no
browser: the line to copy into a browser on this machine, or to hand a
headless one. The browser is started with the URL on its command line, which
another user of this machine could read from the process list for as long as
that process lives: on a machine with other users, open the URL by hand.

The token lasts as long as the view. One that is started again, by a stop and
a start or at the next login, makes a new token, and a browser's cookie from
before no longer holds: its pages read as without a cookie until `yardr web
open`, or the new URL, trades the new token for a new cookie.

`--unsafe` with a view that acts is refused outside JWT mode: it would send
the token and the cookie over plain HTTP across the network, where anyone on
it can read them. The refusal names the user and where the name came from
(`--as`, `YARDR_WEB_AS` or `web_as`) and says what to do instead: drop
`--unsafe`, so that the view listens on loopback, which an ssh forward or a
proxy of yours that ends TLS reaches; start without a user; or put an auth
gateway in front and use JWT mode ([Behind an auth
gateway](#behind-an-auth-gateway)).

What this keeps out is every other user of the machine, who cannot read the
file, and everything that runs in a browser. It does not keep out a process
of yours: it can read the file as it reads the rest of the home.

## Keeping it running

`yardr web serve` runs while its terminal does. Two commands run it without
one, both on loopback only (`--addr` takes a loopback address with a port,
default the yard's `web_addr`, else `127.0.0.1:8791`
([The address](#the-address)); neither has `--unsafe`):

```sh
yardr web start                  # in the background, until it is stopped or the machine restarts
yardr web stop                   # stop every view that runs on the yard
yardr web status                 # the views that run, and whether a service starts at login
yardr web install                # starts now, and at every login
yardr web install --addr 127.0.0.1:9000
yardr web install --host yard.example.net   # answers to that name too, for a proxy of yours
yardr web install --as mckean               # acts as mckean: talk, asks, moves
yardr web open                   # opens the view that runs in your browser, where it acts too
yardr web uninstall
```

Both take `--host` as `yardr web serve` does on loopback
([Behind a proxy](#behind-a-proxy)): one name, a comma list, or the flag
again, each handed on to the view, which answers to those names besides the
loopback names. It gives the view names, not interfaces: the view still
listens on loopback only, and `yardr status` still says "this machine only"
of it. What `yardr web serve` refuses on loopback is refused here before
anything is started or written: a wildcard, an empty name, a name with a
scheme or a port, an IP address off loopback. `yardr web install` writes
each name into the service's file as a `--host` of its own, so the view the
service starts at every login answers to them; to change the names, run
`yardr web install` again with the ones you want.

Both take `--as` as `yardr web serve` does
([Acting as a user](#acting-as-a-user)): the view acts as that user.
`yardr web install` writes it into the service's file beside the names.
Without `--as` the view acts as `YARDR_WEB_AS`, else the yard's `web_as`
setting. A login service keeps the `YARDR_WEB_AS` value from when it was
installed; when that variable is unset in the service, its view reads
`web_as` at every start, so changing the setting needs no reinstall. The
view refuses to start when no user of the yard has the name, whatever named it; `yardr web
start` then ends at once and names the log the reason is in, and the
service's view logs it at every login.

Both take `--pages-addr` and `--pages-host` as `yardr web serve` does
([The address](#the-address)): the sandbox origin beside the view
listens on one and is named by the other. `yardr web install` writes
each into the service's file when it is given; without them the view
the service starts goes by `YARDR_WEB_PAGES_ADDR` and
`YARDR_WEB_PAGES_HOST` from its install environment, else the yard's
`web_pages_addr` and `web_pages_host` settings, read at every start.

Both take `--local-read` as `yardr web serve` does
([A reader on this machine](#a-reader-on-this-machine---local-read)):
an address on loopback for the listener that answers the view's read-only
JSON with no token. `yardr web install` writes it into the service's
file, so the listener is opened again at every login; it has no setting
and no variable, so a start or an install without the flag has none.
`yardr web start` and `yardr web install` refuse an address off loopback
before anything is started or written.

`yardr web start` starts `yardr web serve` detached, logging to
`<home>/web.log`, waits until it listens and prints its address, its pid and
how to stop it. It refuses an address something listens on already. A view
that acts keeps its token in its record, not in that log, and `yardr web
open` opens it ([The token and the cookie](#the-token-and-the-cookie)), for a
view the login service runs too.

`yardr web stop` stops the views that the records under `<home>/webviews/`
name ([below](#where-it-runs)), however each was started: in a terminal, by
`yardr web start`, or by the service that starts when you log in. It signals each and waits
(`--wait`, default 30s) until the view has let go of its record, then names
each with its pid and address; with none running it says so. A `yardr web
start` after it answers at the same address. A view that service ran
stays stopped until the next login, since it ended without a failure;
`yardr web uninstall` is what removes the service. The verbs are the same
for every long-running command
([configuration.md](configuration.md#long-running-commands)).

`yardr web install` writes the view as a service that starts when you log in,
launchd agent on macOS and a systemd user unit on Linux, and loads it: the
view is started now and at every login, and started again if it ends with a
failure. It prints the address. The file, its name, `--file-only` and
`yardr web uninstall` are as for the daemon
([configuration.md](configuration.md#login-services)). Stop a view started
with `yardr web start` before installing one on the same address: the
service's cannot listen while the other does, and is tried again every 10
seconds. `yardr upgrade` restarts the service on the build it installs, so
the view serves the new pages without a reinstall; a `go install` by hand
leaves the running view on its build until the service is restarted.

The onboarding offers both once the yard runs: "Start the web view now?"
and, on a yes, "And at login?", each starting at no.
[`yardr doctor`](doctor.md#optional) reports the view as configured once the
service is installed, with its address.

## Where it runs

`yardr status` lists every web view that runs on the yard, however it was
started: the URL to open, its pid, the build it runs, who can open it, and
whom it acts as.

```
web view   http://127.0.0.1:8791/     pid 4801  build abcdef123456  this machine only, acts as mckean
           http://127.0.0.1:8792/     pid 4872  build abcdef123456  this machine only, local read at 127.0.0.1:8793
           http://192.168.1.20:9000/  pid 4950  build abcdef123456  open to the network (--unsafe), no login
           service that starts at login: not installed (yardr web install)
```

`yardr status --json | jq -r '.web.views[].url'` prints the URLs alone.
`yardr doctor` says the same in its `web view` line under Optional, and adds
a `note` for a view that is open to the network.

- A view that listens on every interface (`--unsafe` without `--addr`) has
  no address of its own, so its URL names this machine's first IPv4 address
  off loopback, else its host name. `addr` in the JSON is what it listens
  on (`0.0.0.0:8791`).
- `open to the network` is a view started with `--unsafe` on an address off
  loopback. `--unsafe --addr 127.0.0.1:9000` is `this machine only`.
- A view does not replace itself when a new yardr is installed, as the
  server and the daemon do: it runs the build it was started on until it is
  started again. `yardr upgrade` restarts the service that starts when you
  log in on the new build; a view started by hand stays on its build until
  it is stopped and started again. When that is another build than the
  yardr that was asked, a line under the views says so (`this yardr is
  build <build>: ...`).
- The views are read from the home, not from the server, so status lists
  them while the server is stopped too, and starts none.
- While it serves, a view keeps a record in `<home>/webviews/` (its
  address, its pid, `--unsafe` or not, the user it acts as, when it started,
  the build it runs, the address of its sandbox origin and of its local-read
  listener where it has one, and, for a view that acts, its token) and holds a lock
  on it. The record is a file of mode 0600: `yardr status` and `yardr doctor`
  print the rest of it and never the token
  ([The token and the cookie](#the-token-and-the-cookie)). It removes the
  record when it stops. One that ended without doing so
  (`kill -9`, a reboot) holds the lock no longer, so its record is not
  listed, whatever its pid has become since; the next view to start removes
  it. Nothing is found by process name or by trying a port.
- A view started by a build of yardr from before `yardr status` keeps no
  record and is not listed until it is started again.

## No other host

The browser gets everything from this server: HTML rendered with
`html/template`, one stylesheet, and htmx with its server-sent events
extension, vendored under `internal/web/assets/` and embedded in the binary.
There is no CDN, no web font, no analytics, no Node and no build step;
`go install .` still gives one binary. `internal/web/assets/README.md` names
the version, source, licence and sha256 of each vendored file, and a test
holds the files to it.

Two things keep it so: a test fetches every page and asset and fails on a
URL that names another host, and every response carries
`Content-Security-Policy: default-src 'self'`, under which the browser
itself refuses to load or call anything else. The policy also refuses
inline `<script>`, inline `<style>` and `style=` attributes, so a page has
none: scripts and styles live in the asset files. It refuses every form
target (`form-action 'none'`) but for a request that acts, on a view that
acts one that holds its cookie, whose talk and bead pages post to the view
itself (`form-action 'self'`). The one exception
to the test is a bead page's run links, which name the yard's own sandbox
origin; the test allows those and only those ([One bead](#one-bead)).

## Pages

| path | page | JSON |
|---|---|---|
| `/` | Home, the overview ([The overview](#the-overview)): the answer (`3 wait for you`) with its subline of numbers, the one ask that stands whole, and the feed of what happened by the hour, newest first and live | `Home` |
| `/?before=<seq>` | an older page of the feed: the 50 entries under that seq, without the overview | `Home` |
| `/talk` | the sixth stage kind, on a view that acts, for a browser that holds its cookie: the user's conversation with a crew member or another user, live, with the head, the letters by day and the composer that sends it mail as them; without a user, that the view does not act, or that this browser has not opened its token URL ([Talk](#talk)) | `Talk` |
| `/talk?with=<member>` | the conversation with that member or user; without `?with=` the yardmaster's, else the first member's | `Talk` |
| `/talk?with=<member>&before=<seq>` | an older page of the conversation: the 50 letters under that seq, a snapshot | `Talk` |
| `/events` | the yard's events as they happen, as server-sent events ([The stream](#the-stream)) | `?format=json` |
| `/line` | the overview again, live, as its page reads itself at every event; Decide's list adds the beads running late under what runs ([The line](#the-line)). `/line?home=1`, which was the line's home mode, answers as `/line` | `Line` |
| `/flows` | per depot, the flows that govern it, each a flow list, the fifth stage kind: each stage a group with who works it and the open beads in it as rows, which move as the beads do, and a stage with none folded to its head line ([Flows](#flows)) | `Flows` |
| `/flows?panel=1` | answers as `/flows`: the yard panel is the Lines list beside the stage now ([The window](#the-window)) | `Flows` |
| `/beads` | the open beads as rows of the stage, the newest change first, each ending in the age of its last change, under the depot and stage chips: the third stage kind ([List pages](#list-pages), [Beads](#beads)) | `Beads` |
| `/beads?depot=<depot>&stage=<stage>` | the same, of one depot, in one stage, or both | `Beads` |
| `/beads?all=1` | the closed beads too, every one (`yardr bead list --all`) | `Beads` |
| `/beads/<id>` | one bead, the second stage kind: what `yardr prime --bead <id>` knows, for a person, in the order a person acts on it: the head with its route, what blocks it, the asks put to the viewer, the form that sends it on, its words, its notes and, folded, the rest ([One bead](#one-bead)) | `BeadPage` |
| `/beads/<id>/asks/<ask>` | one card at its own address, the bead's stage kind: a head naming the bead by its title, linked, then the ask numbered `<ask>`. An open ask put to the viewer, or one they put aside, is the ask card with its form; any other ask of the bead is its words with its answers, read-only. A bead or ask the viewer cannot read is a 404 ([One card's address](#one-cards-address)) | `AskPage` |
| `/beads/<id>/asks/<ask>/files/<n>` | one file of the full text behind a summary card, counted from 1, as the bead's stage kind in its record form: its name, what the import does with it, its hashes, its text whole, and links to the file before it, the file after it and the card. The operator the ask is put to reads it while the ask is open; anyone else gets a 404 ([One bead](#one-bead)) | `PackFilePage` |
| `/beads/<id>/fresh/<ask>/<state>` | the return of a fresh sign-in: the gateway sends the browser here after it re-authenticates the user for a weighty card, a secret ask's giving or a mapping ask's pick ([One bead](#one-bead)). It spends the one-use state that the approval, giving or pick minted for this bead, ask and user. It then approves the card, gives the secret or picks the option the sign-in was raised for, and answers 303 to the bead's page. An approval that opens a device pairing is answered here instead, with the pairing's code and QR in that response alone. The return writes nothing and draws the bead's page again with why when its state was used already, expired, never raised or raised for another card or user, when the sign-in is not fresh, or when the card moved on. Only the user the state was raised for can spend it | |
| `/blobs/<hash>` | a note's blob to anyone, and on a view that acts a mail's file to its sender or recipient or a published page's blob to a reader holding a boundary leg: the bytes with their type; anything else is a 404 ([One bead](#one-bead), [Published pages](#published-pages)). Blobs named only by published page notes are omitted from the open note lookup; a hash an ordinary note also names keeps the ordinary rule. An image and a page open inline, a file downloads (`Content-Disposition: attachment`) under the first name the lookup finds. On the sandbox origin a note's or published page's bytes run under the scripted policy, and a file downloads the same way | |
| `/blobs/<hash>/<name>` | the same blob served under that name, when the name passes the rule; a name that fails it is a 404. One blob can carry different names on different letters, so the view's pages link with the name ([One bead](#one-bead)) | |
| `/blobs/note/<seq>/<n>` | a note's file at its stable address: the note `<seq>`'s current bytes for its file `<n>`, counted from 1, so the address shows the page after a replace; a published page note is served only to a reader holding a boundary leg on the view, and any note is served on the local sandbox origin; a seq no note has or an `<n>` the note has no file at is a 404. A page opens inert as on the hash route, and on the sandbox origin under the scripted policy ([One bead](#one-bead)) | |
| `/sessions` | the running sessions as rows of the stage, the oldest first, with bead, stage, group, originator, login, runner, state and age (`yardr session list`), each opening its bead, and under them the claims of manual groups, live ([List pages](#list-pages)) | `Sessions` |
| `/sessions?all=1` | the same page; its JSON lists the ended sessions too, every one (`yardr session list -a --all`) | `Sessions` |
| `/crew` | Crew's root page: the conversation `/talk` opens without `?with=`, live, with the crew in Crew's list, each member's row saying whether it runs, since when and its own unread count. Its JSON is the crew, not the conversation. Journals and handoffs are not shown ([Talk](#talk)) | `Crew` |
| `/previews` | the yard's previews: one row per preview with its state and a stale mark and, folded under it, the start command in full, the directory, the port, the depot commit and dirty mark beside the depot's HEAD now, the proposer and the lifetime and the running preview's log tail, live; on a view that acts, with Approve, Refuse, Open, Stop and Restart on the row. A card shows the host the [edge](edge.md#previews-through-the-edge) gave the preview as its address once it has one, and Open goes there; a card with no host draws no Open and says why in its place. A running [watch](watch.md) is a card of its own, with the bead, the directory and Open and Stop ([List pages](#list-pages)); a published page's preview has no card ([Published pages](#published-pages)) | `Previews` |
| `/pages` | published pages the acting user holds a boundary leg to, newest first (`yardr page publish`), live; a view with no acting user lists none ([Published pages](#published-pages)) | `PagesList` |
| `/pages/<id>` | one published page: the current version's files (images inline, HTML pages openable inert on the view and runnable on the local sandbox origin, other files as downloads), the version history, `page_from` as a link to the publishing bead, comments and a comment box; answers 404 for an unknown id, a non-page bead or a reader with no boundary leg ([Published pages](#published-pages)) | `PageViewer` |
| `POST /pages/<id>` | adds a comment note to a published page the acting user holds a boundary leg to (waking the publishing bead's live session through a pointer note) and answers 303 to `/pages/<id>`. Taken from the view's own pages only (`Origin` and CSRF checks) | `PageViewer` |
| `/config` | the hub of the configuration pages, a table and a sheet, the fourth stage kind: the pages of Settings by name with what each holds (Groups, Routes, People, Peers and Telemetry for the operator, Limits) and, drawn for the operator alone, the yardmaster's delegation switch as a setting row with its step (`delegation`: `off`, `mail` or `timed`) and a button for each other step. Lowering the step takes the operator check alone; raising it takes the fresh sign-in a strong card takes, and on a view with no gateway to prove one it stays a terminal's. Beside it, for the operator alone, the Shell cards switch ([The Shell cards switch](#the-shell-cards-switch)). A write the store refuses is a red line under the head. A snapshot ([users.md](users.md#the-yardmaster-for-the-operator)) | `Config` |
| `/config/delegation/fresh/<state>` | the same return for the toggles on `/config` that take a fresh sign-in: the yardmaster's delegation switch and the Shell cards switch. It spends the one-use state that raising the step, or turning shell cards on, minted for its operator, does what that state was raised for (the switch to the step, or shell cards on) and answers 303 to `/config`. The return writes nothing and draws Config again with why when its state was used already, expired, never raised or raised for something else, when the sign-in is not fresh, or when the yard is not hosted. A state spent or never raised cannot say which toggle it was for, and the words name both. Only the operator who raised the state can spend it ([users.md](users.md#the-yardmaster-for-the-operator)) | |
| `/delegations` | the delegated runs' records as a table, the fourth stage kind, in Crew's mode: one row to a record, the newest first, at most 50, each with its id, which opens the record's page, when it ran, the operator it ran for, what opened it (`mail <seq>`), what it changed and, for a line or connector apply, its state (`yardr delegation list`); no record's body is read for it. An operator's alone, any operator's, and a 404 for anyone else. A snapshot | `DelegationList` |
| `/delegations/<id>` | a delegated run's record, Crew's page in the sixth stage kind: the conversation's head with the yardmaster's name and state, and under it one letter from the yardmaster whose body is the record, with no thread and no composer: what the yardmaster ran for an operator, on which of their mails, what each setting held before and how the run is taken back (`yardr delegation show`); in the JSON, objects from a line or connector apply stand by name under `record.objects` and whole, with their diffs and before-states, under `record.plan`, and `member` is the yardmaster as `/crew` has it where it is still a crew member. An operator's alone, any operator's, and a 404 for anyone else. A snapshot ([Talk](#a-delegated-runs-record)) | `DelegationPage` |
| `/depots` | the yard's depots as a table, the fourth stage kind: each with its kind, path, base and test command (`yardr depot list`), live | `Depots` |
| `/depots/<name>` | one depot, the fifth stage kind at depot level: its four counts, its flows as the rows of a table with their stage strips, what waits on the viewer there, what landed in the last day ([One depot](#one-depot)) | `DepotPage` |
| `/depots/<name>/<flow>` | one flow's list, the fifth stage kind: its open beads grouped by stage in flow order, the empty stages folded, the landing terminal as the last day's log ([One flow's list](#one-flows-list)) | `FlowPage` |
| `/groups` | the yard's groups as a table, the fourth stage kind: each with its runner, limit and members, its config folded under its row (`yardr group list`), live | `Groups` |
| `/routes` | the yard's routes as a table in match order, the fourth stage kind: each with its stage, filters and group, or its groups in order with their quota conditions, the id quiet at the end, under the line `the first that matches takes the bead` (`yardr route list`), live | `Routes` |
| `/people` | the people of the yard as a table, the fourth stage kind, a snapshot: one row to a user, in the order the yard reads them, with their role, the address mapped to them (`no address` where there is none) and, for a mapped address, where they stand at the edge in footplate's words (`invited`, `invited, no mail sent: they may have an account already`, `accepted, no device yet`, `paired` or `unknown`), when the edge last mailed them and their devices: `Users` joined by name to `Teammates` ([users.md](users.md)). Where the view holds the gate for a weighty card (JWT mode on a hosted yard) an invite form stands above the table: a name, an address, a role and, for a member, crew talk, with the invite card's own sentences under them (`InviteTeammate` with `preview`, asked once a name and an address are typed, its refusal in red). The form's draft is the page's query, `?name=&email=&role=&crew_talk=`, which the page reads again as it is typed, and which its Preview button reads without script. Any other view, with no gateway or on a yard that is not hosted, draws no form and says where an invite is filed. The operator's alone: anyone else, and a view that acts as no one, gets the 403 page, `the people page is the operator's alone`, and Settings' list has no row for them. In JSON it is `as`, `people` (each `name` and `role`, and for a mapped address `email`, `state`, `says`, `mailed` and `devices`), `invite` (the form: `name`, `email`, `role`, `crew_talk` and the card's `does`, or its `refusal`) or `refused` where there is no form, `error` and `head` | `People` |
| `POST /people` | files the invite the form holds through `InviteTeammate`, as the signed-in operator whatever user a field or the query names, and answers 303 to the card's bead page, where the bead page's own approval, under a fresh sign-in, admits the person ([One bead](#one-bead)). A card the yard would refuse, and a form left half empty, file nothing and draw the page again with the draft and the card's words; a view that holds no gate files nothing and says where an invite is filed. Taken from the view's own pages only (the `Origin` check), else 403; anyone but the operator gets the page's 403 | `People` |
| `/peers` | the yards this one is linked with as a table, the fourth stage kind: each with its URL (`none — it calls this yard` where it cannot be called), what the link carries each way and what waits for it (`yardr peer list`), live. The operator's alone: anyone else gets the 403 page, `the peers list is the operator's to read`, and Settings' list has no row for them | `Peers` |
| `/deps` | what waits on what: one row per blocked bead with the edges with an open end that hold it under it, each end with its title and stage, live ([List pages](#list-pages)) | `Deps` |
| `/deps?all=1` | the same page; its edges are every edge of the yard, the ones between closed beads too | `Deps` |
| `/limits` | what the subscriptions the yard burns still carry, the fourth stage kind: a block to each provider in use with who burns it, the source and plan, a table of its windows (how far each is used in words with a meter beside them, the target, when it resets, `used up` in red) and the window it waits for, a provider it cannot read saying `not known` with why, the sources that answer for themselves, and `Not asked` (`yardr limits`), live | `Limits` |
| `/telemetry` | the yard's opt-in telemetry switch, a sheet, the fourth stage kind: the consent words as its lede for every reader; for the operator the switch as a setting row with the button for its other state, and on, the install id, the next request and the next batch as `yardr telemetry show` renders them ([Telemetry](#telemetry)) | `Telemetry` |
| `/pairing` | in JWT mode ([Behind an auth gateway](#behind-an-auth-gateway)), the pairing page: where a signed-in person pairs their own first device, with no operator, member and operator alike. It draws a form that names a device, and the viewer's own open pairing cards, each from its ask's words with the bead page's card but no bead title, stage or topic and no link to a bead, with an Approve button of its own. On a yard that is not hosted, or for a person who has a device already, it draws no form and says why: to ask the yard's operator, or to pair another device from the one they have. Settings lists it as Pair device. It stands in the bare shell, an error page's: the yard's name and the rail without counts, no list and no `/events` stream, so it reads the viewer nothing of the yard but their own card. In JSON it is `as`, `refused` where it files no card, `asks` (each card's `ask` and `question`, no bead) and `error`. A view that is not in JWT mode answers 403 | `Pairing` |
| `POST /pairing` | files the viewer's own pairing card for the device its `device` field names (`DevicePairAskOwn`), asked of them for them, and draws the page again with it; a card the yard asked of them already stands in its place. It files for the signed-in user alone, whatever user a field or the query names, only on a hosted yard and only while they have no device; elsewhere it files nothing and says why on the page. Taken from the view's own pages only (the `Origin` check), else 403 | `Pairing` |
| `POST /pairing/<ask>` | starts the approval of the viewer's own pairing card `<ask>`: the bead page's own approval of a weighty card ([One bead](#one-bead)), with the bead the card stands on, never one a request names. It answers 303 to the gateway's re-authentication, returning to `/pairing/fresh/<ask>/<state>`, or, inside a fresh sign-in's window, approves at once and answers with the QR page. The card must be open in the viewer's own queue and a device pairing asked of them for them; another's card, a card that is no pairing and a number that is no ask are answered alike, with the page and `That is no open pairing card of yours`. Taken from the view's own pages only | `Pairing` |
| `/pairing/fresh/<ask>/<state>` | the return of the pairing approval's fresh sign-in. It spends the one-use state the pairing page minted for this card and user (a state the bead's page minted is refused here, and this one at the bead's return), approves the card on the bead the state stored, and answers with the QR page: the approval's response alone, never stored, in the bare shell, naming no bead. Beside the QR code it says the address, the yard (as `owner/yard`) and the code as text, what the app's Type the code takes, for a person whose only device is the phone that shows the page. While the yard's link to the edge is up, the address is the edge's, whatever the yard's own listener is, and the yard's name at the edge stands beside it. A return as another user, a stale sign-in, a state never minted or used already, or a card that moved on approves nothing and draws the pairing page again with why | |
| `/pairing.png` | the QR image the pairing page once served. It serves none: a pairing's QR code is drawn in its approval's answer alone, so every signed-in user gets a 404 in plain text that says so, and a view that is not in JWT mode gets 403 | |
| `/health` | the yard's liveness facts for a monitor, a proxy or footplate ([Health](#health)) | `Health` |
| `/assets/<file>` | the stylesheet and the two scripts | |

The feed, `/line`, `/beads`, a bead's page, the sessions, the crew, the
previews, the talk page's newest letters and the depot, group, route,
peer, edge and quota lists are live, and `/flows` moves its rows
([Live pages](#live-pages)). The overview above the feed is a snapshot:
reload the page to see it change; the rail and the list beside it follow
the yard on a live page, and `/line`, which reads itself again whole, is
live in its stage too.

Home as JSON:

```json
{
  "yard": "yardr",
  "depots": [
    {
      "name": "yardr", "kind": "git",
      "open": 6, "working": 1, "held": 1,
      "flows": [
        {"name": "default", "src": "repo@0f415ee", "stages": [{"stage": "backlog", "open": 4}, {"stage": "new", "open": 1}, {"stage": "review", "open": 1}], "terminal": ["merged"]},
        {"name": "yardr.train", "type": "train", "src": "store, type train", "stages": [{"stage": "open", "open": 0}]}
      ],
      "elsewhere": [{"stage": "inbox", "open": 1}]
    }
  ],
  "attention": [
    {"bead": "yardr-9c2k", "title": "pick the port", "depot": "yardr", "stage": "new",
     "since": "2026-10-04T00:31:40Z",
     "why": [{"kind": "held", "text": "held by yardr-9c2k-new", "note": "8791 or 8080?"}]}
  ],
  "running": [
    {"id": "vkqehjw2rt151h7s0xy7", "bead": "yardr-68k3", "title": "web: what waits for a person",
     "stage": "new", "group": "yardr-builders", "runner": "herdr yardr-68k3-new",
     "state": "running", "started_at": "2026-10-04T00:02:11Z", "age": "3h 4m"}
  ],
  "closed": [
    {"id": "yardr-tzzc", "title": "web: yardr web serve", "closed_at": "2026-10-04T00:31:40Z"}
  ],
  "events": [
    {"seq": 1255, "at": "2026-10-03T23:40:12.129975Z", "kind": "closed", "actor": "yardr-refinery",
     "bead": "yardr-tzzc", "title": "web: yardr web serve", "text": "landed in merged at 70dabcd",
     "note": "assembly: merged 70dabcd", "commit": "70dabcd", "tone": "landed"},
    {"seq": 1254, "at": "2026-10-03T23:40:12.129659Z", "kind": "advanced", "actor": "yardr-refinery",
     "bead": "yardr-tzzc", "title": "web: yardr web serve", "text": "moved from approved to merged",
     "note": "assembly: merged 70dabcd"}
  ],
  "head": 1255,
  "older": 1204
}
```

- `yard` is the `name` setting, else the home's directory name, as for
  crew members ([configuration.md](configuration.md)).
- `open` counts the depot's open beads, `working` those an agent's or a
  command's session has claimed, `held` those on hold. A bead a manual
  group has claimed is not `working`: it is a person's turn
  ([Manual claims](#manual-claims)).
- `flows` are the flows that govern the depot (`yardr flow show <depot>`): its
  own first, then one per bead type that has its own (`type`). A bead is
  counted under its type's flow when there is one, else under the depot's.
  Each flow names its source (`src`, as `yardr flow show` says it) and its
  terminal stages in order (`terminal`). Terminal stages are left out of
  `stages`: entering one closes the bead, so no open bead sits there.
- `elsewhere` counts open beads in a stage their flow lacks: a bead pinned
  to another flow, one a changed flow left behind, or every bead of a depot
  with no flow.
- `error`, on a depot, is why its flows could not be read (a checkout git
  cannot read). The depot's beads are then all in `elsewhere`, and the other
  depots still show.
- On the page the depots' counts are the subline's `open` (to `/flows`),
  `moving` (to `/sessions`) and `arriving` ([The overview](#the-overview)):
  N, M and A sum the depots' `open`, `working` and the beads of each past
  their flow's first stage. The page prints no zero.

- `attention` are the open beads that wait for a person: everything
  something stops (held, blocked on a prompt, stranded), the beads with
  an open ask to the operator — to the view's user, on a view that
  acts; a crew member's journal is one, where the yard asks how to log
  its harness in — and the parked beads past their flow's first whose
  every manual wait the reader has not answered, in the line's order. A
  bead parked where it starts (a backlog) is on `/line`
  only, unless an ask names the reader in particular, as is a parked
  bead whose every manual wait the reader answered (answered, declined
  or put aside an ask to them; one its asker took back is no answer):
  their answer is in, and `/line` says whose move it is now.
- On the page they are the list's `Waits for you`, every one of them, and
  the stage names none: the answer counts them and the card stands the
  first asked one ([The overview](#the-overview)). The JSON names every
  wait.
- `running` are the sessions running now, the oldest first: the rows of
  `/sessions` without the claims of manual groups, which run nothing. The
  page names none of them: the list's Running section does.
- `closed` are the beads that closed today, the newest first, at most ten.
  The page says how many closed today in all, with `closed today` in the
  subline, to `/beads?all=1`. The titles stay in the JSON.

- `events` is the feed, newest first: at most 50 entries, one per event
  ([The feed](#the-feed) says what each field holds).
- On the page they are the ten kept events at most, by the hour, with
  `All activity` to `/?all=1` in the feed's head. The JSON names every
  entry either way.
- `head` is the yard's newest seq when the page was read. The first page
  holds everything up to it, so `/events?after=<head>` continues the page
  with no gap and no duplicate.
- `older` is the seq to ask for the next page with (`/?before=<older>`);
  it is absent when nothing older is retained. `before` repeats the seq an
  older page was asked with.

`/sessions` as JSON:

```json
{
  "sessions": [
    {"id": "vkqehjw2rt151h7s0xy7", "bead": "yardr-68k3", "title": "web: what waits for a person",
     "train": "yardr-e3rg", "stage": "new", "group": "yardr-builders", "originator": "hal", "login": "jo",
     "runner": "herdr yardr-68k3-new",
     "state": "running", "blocked": true, "started_at": "2026-10-04T00:02:11Z", "age": "3h 4m"}
  ],
  "manual": [
    {"id": "t0m3xq8c4k2v9d5h1w7a", "bead": "yardr-41ma", "title": "name the command",
     "stage": "decide", "group": "decisions", "originator": "jo", "login": "jo", "runner": "manual",
     "state": "claimed", "started_at": "2026-10-03T23:58:07Z", "age": "3h 8m"}
  ],
  "list": [
    {"id": "vkqehjw2rt151h7s0xy7", "bead": "yardr-68k3", "group": "yardr-builders", "stage": "new",
     "runner": "herdr", "kind": "claude", "model": "opus", "state": "running", "handle": {"agent": "yardr-68k3-new"}, "stopped": false,
     "started_at": "2026-10-04T00:02:11Z", "train": "yardr-e3rg", "originator": "hal", "login": "jo"},
    {"id": "t0m3xq8c4k2v9d5h1w7a", "bead": "yardr-41ma", "group": "decisions", "stage": "decide",
     "runner": "manual", "state": "running", "handle": {"manual": true}, "stopped": false,
     "started_at": "2026-10-03T23:58:07Z", "originator": "jo", "login": "jo"}
  ],
  "head": 1301
}
```

- `sessions` are the sessions an agent or a command runs. `manual` are the
  claims of manual groups, which `yardr session list` has among the
  sessions: the page lists them under the running ones, headed "Claimed by
  a manual group" with their count, with no status dot and no runner, which
  is always `manual`, as the heading says
  ([Manual claims](#manual-claims)). "No session is running." is about
  `sessions` alone.
- `runner` is the runner that started the session and what it runs there,
  as `yardr session list` shows it: `herdr <agent>`, `exec pid <pid>`,
  `manual`.
- `originator` is the user the bead is for. A subsidy route may use the
  operator's login for that user's work.
- `login` is whose login the group burns: its `login_for`, else the
  operator's. Beside the originator it says at a glance whose login
  burns, even when a personal route fell back with `--else`.
- `state` is `starting` or `running`: an ended session is not listed. A
  manual claim's is `claimed`: the store keeps it as a running session,
  and nothing runs.
- `blocked` is set while the session waits on a permission prompt or a
  question: the dispatcher's last word on it was `session_blocked`.
- `age` is how long ago it started, in its two largest units, when the
  page was read.
- `list` are the same sessions as `yardr session list --json` prints them,
  field for field ([The lists](#the-lists)), the claims of manual groups
  among them, with `reset_wait` as that command has it. With
  `?all=1` the ended sessions are in it too, every one the yard keeps
  (`session list -a --all`), with `state` (`done`, `released`, `held`,
  `died`, `failed`, `aborted`), `ended_at` and `error`. It is beside
  `sessions` and `manual`, not in their place, because those rows say
  `runner` and `state` as the page does (`herdr <agent>`, `claimed`) and
  the command says them as the store has them (`herdr`, `running`). The
  page itself shows the live sessions either way. `kind` and `model` are
  the harness kind and model the session was started with, recorded at the
  claim; a session from before they were recorded, and one of a group that
  names none (manual, exec, peer), has neither.
- `head` is the yard's newest seq from before the sessions were read.

`/crew` as JSON, the page being the conversation `/talk` opens ([Talk](#talk)):

```json
{
  "crew": [
    {"name": "yardmaster", "state": "running", "running": true, "enabled": true,
     "status": "idle", "since": "2026-10-03T21:14:02Z", "up": "5h 52m",
     "agent": "herdr · claude · opus", "kind": "claude", "model": "opus", "provider": "claude", "unread": 3},
    {"name": "night", "state": "stopped", "running": false, "enabled": false,
     "agent": "herdr · claude", "kind": "claude", "provider": "claude", "unread": 0}
  ],
  "head": 1301
}
```

- `state` is `stopped`, `running` or `failed` (the daemon gave up starting
  it); `enabled` is false for one the daemon was told not to keep up.
- `status` is what its running session is doing, as the daemon last saw
  it: `working`, `idle`, `blocked` or `unknown`; absent when none runs.
- `login_screen` is there while its running session's harness is not
  logged in (its login screen, or a nudge answered that it is not logged
  in), and `login_led` while the yard leads that login, as
  [`Crew`](api.md#crew) of the socket has them.
- `since` and `up` are there while it runs: when its session started.
- `agent` is its runner, kind and model in one string, for the page;
  `kind` and `model` are each alone, as `yardr crew list --json` has them.
- `provider` is the subscription it burns: its `provider` setting where
  set, even where no source answers for it, else its kind's mapping
  through the first source by name that lists it; absent where neither
  answers and for a crew member of another runner. Resolving runs no
  command.
- `unread` counts the events in its inbox it has not acknowledged
  (`yardr crew show`). The events themselves, its journal and its
  handoffs are its own and are on no page. In Crew's list the member's
  row shows the count (`N unread`) only when it is not zero.
- `restart` is why a restart was asked for that has not happened yet.
- `head` is the yard's newest seq from before the crew was read.

### The lists

The view's JSON is the yard's read API: a second front end is one more
client of it and of [the stream](#the-stream), and runs no command. So the
rule is: **whatever a list command prints with `--json`, the view answers
at a route of the same name, with the same fields.** The rows are the
command's own, of the same Go types, so a field a command gains is in the
view's answer too. They are under a key named as the route, beside `head`,
the yard's newest seq from before the list was read: `/events?after=<head>`
then brings whatever changed since. Two answers are the operator's to
read: `/peers` is refused to anyone else, and `/previews` answers anyone
with the start command and the running preview's log tail held back.

| command | route | rows under |
|---|---|---|
| `yardr depot list` | `/depots` | `depots` |
| `yardr group list` | `/groups` | `groups`, each row with its resolved `provider` |
| `yardr route list` | `/routes` | `routes`, in match order |
| `yardr peer list` | `/peers`, the operator alone | `peers` |
| `yardr dep list <bead>`, for every bead | `/deps` | `deps`: the edges with an open end, the oldest first, each end with its title, stage and status; `groups`: the same grouped by the blocked bead |
| `yardr dep list <bead>`, for every bead | `/deps?all=1` | `deps`: every edge of the yard once, the oldest first, the ones between closed beads too |
| `yardr bead list` | `/beads` | `beads` |
| `yardr bead list --all` | `/beads?all=1` | `beads` |
| `yardr session list` | `/sessions` | `list` |
| `yardr session list -a --all` | `/sessions?all=1` | `list` |
| `yardr crew list` | `/crew` | `crew`, in part |
| `yardr bead history <bead>` | `/beads/<bead>` | `history` |
| `yardr flow show <depot>` | `/flows` | `depots[].flows`, as the page has them ([Flows](#flows)) |
| `yardr limits` | `/limits` | `limits` with `unmapped`: what the command answers with no kind named, one entry per provider in use, with the burning kinds and users beside the report |
| `yardr preview list` | `/previews` | `previews`, each row with the depot's HEAD now beside the commit it runs, whether it is stale, and the running preview's log tail, the command and the log for the operator alone; a running [watch](watch.md) as a row of its own kind. A [published page](#published-pages)'s preview, of kind `page`, is in the command's list alone |

```json
{
  "groups": [
    {"name": "yardr-builders", "runner": "herdr", "config": {"kind": "claude", "model": "opus"}, "limit": 3, "provider": "claude"},
    {"name": "decisions", "runner": "manual", "config": {}, "limit": 1, "members": ["mckean"]}
  ],
  "head": 1301
}
```

Where the route was a page before it was a list, the page's fields stand
and the command's are added:

- A bead of `/beads` has every field of `bead list --json` (`labels`,
  `priority`, `created_at`, `hold`, `body` and the rest) and the card's
  `held` and `working` beside them. The order is the page's, the newest
  change first, not the command's.
- `/sessions` has the command's rows under `list`, beside its own.
- `/crew` has every field of `crew list --json`, and the page's `running`,
  `since`, `up`, `agent`, `provider`, `unread` and `restart`
  beside them. The page's fields keep their names and meanings.
- A group of `/groups` has every field of `group list --json` and the
  resolved `provider` beside them: the group's `provider` setting where
  set, even where no source answers for it, else its kind's mapping
  through the first source by name that lists it; absent where neither
  answers and for a group of another runner. The one exception to the
  same-fields rule, following `/crew`'s page fields; resolving runs no
  command. `group list --json` itself is unchanged: the setting shows
  inside `config`.
- An edge of `/deps` has every field of `dep list --json` and each end's
  title, stage and status beside them, under `from_bead` and `to_bead`.
  `groups` carries the page's grouping: one blocked bead's card with the
  edges that hold it, the longest waiting first. `total` is the yard's
  edges in all, what `?all=1` lists.
- A preview of `/previews` has every field of `preview list --json` and
  the page's `head` (the depot's HEAD now, read at page load), `stale`
  (set when the depot has moved past the commit the preview runs) and
  `log` (the running preview's tail, newest last) beside them. The
  start command and the log are the operator's to read: anyone else
  gets the card without them. A [watch](watch.md) adds `kind` (`watch`),
  `bead` and `stage`, and has no command, port or commit; one that ended is
  left off the page, which `preview list` still shows. The
  yard's `idle` bound and `max_age` stand beside the rows, as the card
  shows them ("4h", "7d").

`/previews` as JSON:

```json
{
  "as": "mckean",
  "previews": [
    {"app": "demo", "command": "serve .", "dir": "~/site", "port": 8080,
     "depot": "site", "commit": "a1b2c3d4e5f6", "dirty": true,
     "host": "p-3.preview.example.net",
     "state": "running", "proposer": "yardr-9c2k-new", "proposed_at": "2026-10-04T00:02:11Z",
     "approval": {"by": "mckean", "at": "2026-10-04T00:31:40Z", "command": "serve .", "dir": "~/site", "port": 8080,
                  "commit": "a1b2c3d4e5f6", "dirty": true},
     "pid": 4411, "started_at": "2026-10-04T00:31:41Z",
     "head": "a1b2c3d4e5f6", "log": ["listening on 8080"]}
  ],
  "idle": "4h",
  "max_age": "7d",
  "head": 1301
}
```

- `as` is the user the request acts as, absent when it acts as none:
  the card's buttons are drawn only for a request that acts.
- `head` is the depot's HEAD now, beside the `commit` the preview runs;
  `stale` is set when the two differ and both are known. A row with no
  repository has neither.
- `host` is the host the edge answered the yard's report of the preview
  with, an address to open it at (`https://<host>/`): absent while the yard
  is connected to no edge or the edge gave none. An edge that refused the
  report leaves its words in `state_detail`, which a running preview has
  none other in ([Previews through the edge](edge.md#previews-through-the-edge)).
- `log` is there while the preview runs, for the operator: the last
  hundred lines of its captured output, newest last.
- On a view that acts, the card's buttons post to `/previews` as the
  user: Approve writes `ApprovePreview`, Refuse writes `RefusePreview`,
  Stop writes `PreviewStop` and Restart writes `RestartPreview`. A write
  the store refuses comes back on the redrawn page with why.
- Open is no write: it links to `https://<host>/`, the card's `host`,
  where the edge answers for the preview. A card with no `host` draws no
  Open. In its place the card says "no address from the edge yet", with
  its `state_detail` after it in parentheses when it has one, which is
  where an edge's refusal is kept. The yard-side `/preview/<app>/` is the
  path the edge forwards to over the preview link; this view serves
  nothing there, so no card links to it.
- An approval is for the `commit` and `dirty` mark its card showed, and
  they stand beside the approval's `command`, `dir` and `port`. A start
  or a Restart on a depot tree that reads otherwise is refused: the
  approval is taken back, the preview stops if it ran, and the card is
  pending again with the tree as it now stands and the state detail
  `tree changed since approval`. It runs once Approve is pressed on that
  card. An approval from before the tree was recorded names none, so on
  a repository it is taken back the same way at its next start or
  restart. A directory in no repository has no commit and is never
  dirty, so nothing differs.

`/depots`, `/groups`, `/routes`, `/peers`, `/deps` and `/limits` have one
page each, as rows of the window's lists (Depots and Deps are Lines',
the rest Settings'): the lists as their commands print them, each marking
its own row open and none linking back to the hub. The hub (`/config`),
the first row of Settings' list, is a table of the pages of Settings
(Groups, Routes, Limits, and People, Peers and Telemetry for the operator), not of
Depots and Deps, which are Lines' rows.
`?all=1` is a list command's `--all`: every closed bead, every ended
session the yard keeps, every edge between closed beads, with no limit.
Any value but none, `0` or `false` asks for it.

`/limits` is the one route a GET may run the operator's command for. Each
entry is the command's: the provider, the burning kinds and users under
`kinds` and `burned_by`, the provider's report under `limits`, the
used-up window under `window` and `resets_at`, or the reason under
`limits_unknown`, with `unmapped` naming the kinds in use that resolve to
nothing. A read asks the source at most once a minute per provider, however
often the route is read: reads in between share the last answer, and
concurrent reads the one run on its way. The page reads through the same
handler, so its live re-read asks nothing extra. Each run is bounded by the 30-second Timeout,
as the command's is, and a provider that fails nulls its entry without
failing the route; a provider no source answers for is not asked, and is
not known with why. The answer is the same on loopback and with `--unsafe`.

The table is where the rule holds today. The other list commands (`timer`,
`hook`, `source`, `user`, `link`, `pack`, `thread`, `review` and `flow
list`) have no route yet, and neither has `yardr events -n <N>`: the
log is [the stream](#the-stream), which replays what is retained from
`?after=<seq>`. A new list command gets its route with it, and an old one
when a client needs it: a handler in `lists.go` that ends in `listedPage`, the
route in `routes`, a row here.

### The Shell cards switch

`/config` draws, for the operator alone and beside the delegation switch, the
Shell cards switch: whether the yardmaster may file a shell card, one line the
yard runs as typed once the operator approves it (`shell_cards`,
[chat.md](chat.md#questions-for-you)). It is a setting row with the app's own
sentence, as footplate's row says it, the state (`on` or `off`, a yard that
never set it reading `off`) and the button for the other state. Turn off writes
at once, through `SetSwitch` with no `weighed`. Turn on takes the fresh
sign-in a strong card takes: it answers 303 to the gateway's re-authentication,
returning to the same return as the delegation's, whose one-use state names the
switch, and that return turns it on once with `weighed`, the fresh sign-in
being the person's gate; inside the window of a sign-in this operator made a
moment ago it writes at once. Nothing is written before then. Where this window
cannot change the switch, on a yard that is not hosted or a view with no
gateway to prove a sign-in, the row draws the state and no control and says
where it is changed: `Turn it on in footplate's settings or on the yard's
machine with yardr settings set shell_cards true`, or `Turn it off` and `false`
where it stands on. A POST of the operator's there writes nothing and says the
same. The page's JSON has `shell_cards` for the operator, with `switch` and,
where the page draws no control, `elsewhere`. A member is shown no row and the
JSON has no `shell_cards`, and a POST of theirs is refused with the hub drawn
again. The POST is taken from the view's own pages only (the `Origin` check),
else 403.

### JSON or HTML

Every page answers both from one value. A request gets JSON when its
`Accept` header names `application/json` (or `application/*`) with a higher
weight than `text/html`; everything else gets the page, so a browser, plain
`curl` and `*/*` all get HTML. Responses carry `Vary: Accept`.

Errors keep the form: a 404, a 501 or a 500 is the error page inside the
shell for a browser and `{"error": "..."}` for a JSON client (an unbuilt
page: `{"page": ..., "built": false}`).

## The overview

`/` and `/line` are one stage, the first of the window's six kinds (`data-kind="overview"`):
the answer, the one ask that stands whole, and the feed. A page of a stage kind draws its
own head, so the shell's heading is not above it (`Page.Kind`); a page of no kind yet keeps
the shell's. The data is `Home` on `/` and `Line` on `/line` as JSON; the stage is drawn
from the same overview on both (`templates/overview.html`).

- **The answer** is the page's one large line, in the words the rail's badge says them:
  `3 wait for you`, `1 waits for you`, or `Nothing needs you.` (with no dot before it). It
  counts what the list's `Waits for you` holds.
- **The subline** is two sentences of numbers under it, each part left out at zero. The
  first splits the answer: `N to decide` is every wait that is no fault (an ask, or a
  parked wait past its flow's first stage) and `M held` the faults (held, gave up, blocked,
  stranded), with `both in the list` where both stand; a wait with a fault and an ask
  stands once, as a fault. Where nothing waits it says `All clear.` The second begins `The
  rest of <yard> runs:` and gives `N moving` (open beads a session that is no manual
  group's has claimed, to `/sessions`), `N open` (to `/flows`), `N closed today` (every
  bead closed today, to `/beads?all=1`), `N arriving` (open beads of a depot past their
  flow's first stage, a bead no flow governs among them; plain text, since no page lists
  them) and `N late` (to `/line`, only when something is late); a sentence with none of
  its parts is left out. Its links leave the mode, so they swap the whole list.
- **The card** is the oldest open ask of the first wait that carries one, in the list's
  order, whole ([The ask card](#the-ask-card)): the answer row where the view acts,
  read-only where it does not. Every other asked wait is a row of the list, a tap from its
  bead's page. A yard with no asked wait has no card. An ask that names a default is no
  wait ([A default](#a-default)), so it is never the card.
- **What happened** is the feed by the hour ([The feed](#the-feed)): the ten kept events,
  `All activity` to `/?all=1`, and an older page loading as it scrolls (`?before=`,
  `Older`), with its empties (`Nothing for you.`, `Nothing has happened yet.`, `Nothing
  older.`). An older page is the feed alone, without the answer and the card.

`/` is a snapshot except for its feed and its list: its feed takes each kept event's entry
on its top (`sse-swap`, `afterbegin`), and its leaf says `hx-swap="none ignoreTitle:true"`,
which refreshes the rail and the list alone and takes no title from the response, so a late
read does not set the title of the page the person moved to ([Live pages](#live-pages)).
`/line` reads its own address again at every event and puts the stage in place, the card's
words kept (`hx-preserve` on its words field, [The ask card](#the-ask-card)); its list adds
`Late`, which home's leaves out, and both lists' Running rows say how late a running
bead is.

### The ask card

One card, top to bottom, as `templates/ask.html` draws it for the overview and for a bead's
page alike (`wv-ask`, an `article` with the id `ask-<bead>-<ask>`). A slot a card does not
have is not drawn.

| slot | holds |
|---|---|
| head | `<asker> asks you`, and `ask N · <age> ago`, the ask's number being the one `yardr bead answer` names |
| weight | one line a class, `WEIGHTY · <class>: <line>`, in rust, before the question |
| question | the question |
| sign-in code | on a code card (`shows_code`), under the question: the code the yard holds in memory for it, large and selectable, read as the viewer at each load and never in the page's JSON; once the yard holds none, `This code is gone: the login it was for has ended.` in its place. The page is answered never to be stored (`Cache-Control: no-store`), as every page is |
| about | away from the bead's page: the bead's id as a link, its title, `in <stage>` and its first `topic:` label where it has one. On its page the page is that line |
| held messages | `Held messages · N`, each payload as text in a file block |
| says, context | `<asker> says:` on a run card, then the context lines |
| files | the ask's context files, a before and an after (`yardr bead ask --file`): a picture is shown, a plain text is shown whole up to its first 64 KiB, any other file is a link. Each opens whole at its blob's address in a tab of its own |
| options | numbered rows, each with its consequence, and its file where it has one (`yardr bead ask --option-file`, below). The recommended one is framed, `recommended` at the row's right and its why under the option, inside the frame. The option the yard takes if nobody answers carries `default` at the row's right, beside it ([A default](#a-default)). Where the view acts and a pick would not be refused, the rows are a choice (below); otherwise they are rows to read, and the recommended one stands framed. An ask that takes several picks says `Pick one or more` above them and frames every recommended option, with its one why under the first of them. |
| default | on an ask that names a default and a time, under the options and above the answer row: `No answer by Tue 9 Dec 15:04: takes 2 · After Friday`, and `takes 1, 3 · The race; The slow test` on an ask that takes several. The time is the day and the clock as the CLI says it, and only the clock for today |
| blocks | a secret's, run's and mapping's lines of text and its command: the same sentences as on its bead's page |
| about the beads | `About:` the beads the ask concerns, each with its stage |
| answer row | a run card's value fields and `Approve` (or `Approve in <yard>`), the words field with the one answer button `Answer: <n> · <label>` where an option can be chosen and `Send as a note` (`Answer` where there are no options), a secret's fields and `Give in <yard>`, `Ask about this` to `/talk?with=<asker>`, `Put aside` and `Decline` |
| setup approval | a second form: the preset radios, the host and site fields, the account fields, the candidate field and `Approve` |

The gate rules stand as the card's comment gives them: a weighty card draws no control the
yard would refuse for want of its person's word, and where the window holds no gate the
card names footplate and the terminal command instead. The form posts to the bead's own
handler, with the bead's revision, the asked seq and the CSRF value where the view acts.
On its bead's page it answers in place (`hx-post`, the address kept); away from it, and
without script, it posts and loads the bead it lands on, which is where the answer is.

Where an option can be chosen (the view acts, and a pick would not be refused), the options
are a choice, as footplate's card draws it. They are radios of one group named `option`
inside the answer form, one chosen at a time, each row the label of its radio, so a click
chooses and posts nothing. The recommended option is chosen when the card is drawn, and none
is where the ask recommends none. The chosen row is outlined in the accent, and the
recommended one carries `recommended` at its right and its why under the option, inside its
frame, in the light and the dark look alike (the frame and the words name the stylesheet's
tokens). Where the options are rows to read, the recommended one is the framed row.

An ask that takes several picks (`yardr bead ask --several`, `several` on the ask) draws the
same rows as boxes to tick: checkboxes of one name, `option`, each with a box drawn before
its number, so a row reads as one of several. Every recommended option is ticked when the
card is drawn and carries `recommended` at its right; the ask has one why for them all, and
it stands once, under the first of them. The answer button names the numbers ticked,
`Answer: 1, 3`, and takes no click while none is. The post carries an `option` for each
box ticked, and the handler answers with them as a list; one box ticked is one pick, which
is valid. `You decide` leaves the question to the asker and goes with no other pick: the
script clears the others when it is ticked and it when another is, and the yard refuses the
pair where the script does not run. Put aside, Decline and a giving still win over the
ticks, which ride along with every button, by their action. A card of one choice draws
none of this, and a post that carries two or more `option`s for it is no post of its form,
which has one group of radios: the page refuses it itself, before the yard is asked and
before a weighty mapping card's sign-in, and comes back with why and the ask open.

One filled button answers: `Answer: <n> · <label>`, naming the option chosen. It is a plain
submit button, so the post carries `option=<n>` from the radio, with the words where
typed, and the card answers without script. A few lines of script (`yard.js`) keep the
button's words and its disabled state with the choice: with none chosen it reads `Answer`
and takes no click. Without script the button is drawn enabled, and a post with no option
answers nothing: the page comes back with `pick an option, answer with words, put it aside,
or decline it`, and the ask stays open. Words alone are a note: `Send as a note` posts them
as one and the ask stays open, and the words field says `Words with the pick, or alone as a
note` where there are options. `Put aside` posts `action=later` and `Decline` posts
`action=decline`. The chosen option rides along with every button of the form, so the
handler reads an action before the option: Put aside, Decline and a giving do what they
say, and the chosen option answers only where no action says otherwise.

An option may carry a file, a picture or a longer text to pick between, and it stands inside the
option's label, so the radio or the box answers as it does for an option without one and the form
posts what it always posted. What the yard knows of a file by its bytes decides how it is drawn:

- **Pictures** (`image/png`, `image/jpeg`): where every option the asker wrote has one, the options
  are **tiles** (`wv-opts--tiles`), each its picture with the number and label under it, as many
  across as fit and one at a phone's width, the chosen or ticked one framed as any option is. A tap
  on the picture opens it whole, a link to the blob in a tab of its own so what is chosen or typed
  in the card stays. The `You decide` the yard adds has no picture and takes the grid's whole width.
- **Texts** (`text/plain; charset=utf-8`): where any option carries one, the options are laid side by
  side (`wv-opts--texts`) at the desk's width and one under the other at a phone's, each text the
  first 64 KiB of the file as letters only, with a link to the whole where it was cut.
- **Any other file**, a page among them, is a link on its row, never run in the card. So is a text
  the yard can no longer read.
- Where options mix pictures, links and options without a file, and none carries text, they stay
  rows and each file stands under its label. If any option carries readable text, the text layout
  takes precedence and the other options keep their own picture or link inside their labels.

A view that acts as no one draws the same, the options as rows to read. A card of several picks
draws the files in the boxes' labels as well.

### A default

An ask may name a default and a time (`yardr bead ask --default 2 --by 4h`, [flows.md](flows.md)):
unanswered by then, the yard takes that option as its own answer, marked as taken by default, and
the person may change it while the bead is open. It is a pick that is lighter than a decision, so
the web draws it quieter.

- **An open card** says `No answer by <time>: takes <n> · <label>` above its answer row and marks
  the option's row `default`. The option chosen when the card is drawn is still the recommended one,
  and none where the ask recommends none: the person answers, the yard does not. The bead's meta
  line does not say it waits for the person for an ask the yard will take the default of. That is
  the store's word, not the page's: the ask's `default` is there while the yard will take it, and
  is gone once the operator has switched `ask_defaults` off, which drops the default, or once its
  bead has closed, so the card is then a plain one, with no line
  and no mark, and the bead says it waits.
- **A card taken by default** is the card the page keeps for it: the head says `asked you`, and
  where the answer's row stood the card says `Taken by default at 15:04: 2 · After Friday`, the time
  being the answer's own (`answered_at`), which is later than the ask's time where the yard was not
  running at it.
  While the bead is open the card has `Change`, a fold that needs no script (`details` with the
  id `change-<bead>-<ask>`, kept by a read of the page again as the words field is): it opens the
  options as they were, the standing pick chosen and not the recommended one, with a words field
  and the one answer button, in the card's form. It posts to the bead's handler as any answer does,
  and the yard records a newer pick as the person's, which takes the mark away: the card is then
  the ask answered, as its notes read it, and the bead's page no longer draws it. It has no
  `Send as a note`, `Put aside` or `Decline`: the yard refuses them on an answered ask. On a
  closed bead the card has no `Change`, a pick being refused there (`bead <id> is closed: the
  default stands`), and says `The bead is closed, so the default stands.` The page's JSON names
  these asks under `taken_by_default`, as `asks` names the open ones, each with `by_default`,
  `default` and `default_at`.
- **A card drawn before the default was taken** and answered after it is refused as stale and the
  page reads again, which shows the card taken by default; the yard writes neither answer over the
  other.
- **The list** stands the asks that name a default in two groups of Decide's list, apart from the
  waits ([What each list holds](#what-each-list-holds)).

A card with options draws its words field on a line of its own above its buttons. On a
phone's width the answer button has a line of its own as well, and the other buttons stand
two to a line, so none wraps its words into a column.

The words field has an id (`words-<bead>-<ask>`) and `hx-preserve="true"`, so a read of the
page again, which `/line` and a bead's page make at every event, leaves what is typed in
it. The options' list is kept the same way (`options-<bead>-<ask>`), so the option a person
chose is still chosen after the read, not the recommended one again; the script then sets
the answer button's words again. The form around them is not kept: it carries the bead's
revision as of the read, and a form kept past the next event would post a stale one,
refused again at every retry.

Enter in a text field of the card picks no option and approves nothing. A browser answers
Enter by pressing the form's first submit button, so each form of the card opens with a
button of its own. It is out of sight and out of the tab order, and its class is
`wv-enter`. It does what the button beside the words field does, `Send as a note` where the
card has options (the chosen option rides along and is not answered) and `Answer` where it
has none, and in a secret card's fields it gives. On a run card it is disabled, so Enter
submits nothing and approving takes the `Approve` button.

### A card put aside

A card the person put aside (`Put aside` on it: 24 hours, or until its asker writes next)
is still theirs to answer until it comes back, so the page draws it as it draws an open one.

- **The card** is the open card, with one line under its question in the quiet words of the
  card's other lines: `Put aside until Thu 10 Dec 11:43`, the time as the card says a time
  (`HH:MM` on today, else the day too). Its options, its words field and every button stand,
  `Put aside` among them, which puts it aside again from now. It is no wait: the bead's meta
  line does not say it waits for the person, nor does its count stand in "N wait for you".
- **An answer** posted from it is taken as one to an open ask is: a pick, words, an approval, a
  decline, and a weighty card's pick or approval under its fresh sign-in, the yard judging the
  rest. The page's JSON names these asks under `put_aside`, as `asks` names the open ones.
- **The list** stands them in a folded group of Decide's list, `Put aside`, under the groups of
  default asks ([What each list holds](#what-each-list-holds)), so a person finds the card again
  from the list. Each row opens the card's own page ([One card's address](#one-cards-address)),
  which opens the fold its row stands in.

Only the person it was put to has the card: another user's ask put aside is words to read,
as any ask that is not the viewer's is, and stands in neither the viewer's list nor the
line's `aside`.

### One card's address

`/beads/<id>/asks/<ask>` shows one card and nothing else of its bead, `<ask>` being
the ask's number, the one the card's head and `yardr bead answer` name. The head names
the bead by its title and links its page.

- An open ask put to the viewing user is the ask card as above, drawn as the overview
  draws a card away from its bead's page: who asks, the question, the context, the
  options with what each does and the recommendation. Its form posts to the bead as the
  bead's page does and loads the bead it lands on. Approving, giving and a weighty
  card's fresh sign-in go as they do there.
- An ask put to the viewing user that they put aside, until it comes back, is the card put
  aside ([A card put aside](#a-card-put-aside)): the same card, with the line that says when
  it comes back, and its buttons.
- An ask put to the viewing user that the yard took by default is the card taken by default
  ([A default](#a-default)), with its Change while the bead is open.
- Any other ask of the bead (decided, taken back, or put to someone else, put aside or not) is
  its words as the bead's notes read them, with its answers in them: who decided and
  what they picked. Nothing on it can be pressed.
- An ask number the bead does not have, or one written another way (`07`, `+7`), is a
  404, as an unknown bead is.

The address names a card and carries no right: whoever opens it reads what they could
read on the bead's page, and answers only an ask put to them.

The yard writes the link only where it knows a public address for its view, which is
the edge it is connected to (`yardr edge connect`):
`<edge>/y/<name>/beads/<id>/asks/<ask>`, the name being the one the edge knows the yard
by. The edge lets the operator's browser into the view and no one else's, so a link is
written only for an ask to the operator. A single ask's push carries it
([users.md](users.md)), and `yardr bead ask` prints it as `card: <link>` (`"card"` in
its JSON), for the asker to paste where the operator reads. With no edge, no link is
written.

## The line

`/line` is what waits for a person, and under it the line in numbers, as JSON, and
the overview ([The overview](#the-overview)) as a page: Decide's list holds the waits as
`Waits for you` and the rail's badge counts them ([The window](#the-window)), and the
line's numbers are the subline's. `/line?home=1`, which was the home page's column,
answers as `/line`. As JSON (`/line`):

```json
{
  "waits": [
    {"bead": "yardr-9c2k", "title": "pick the port", "depot": "yardr", "stage": "new",
     "since": "2026-10-04T00:31:40Z",
     "why": [{"kind": "held", "text": "held by yardr-9c2k-new", "note": "8791 or 8080? the brief names both"}]}
  ],
  "parked": [
    {"bead": "yardr-41ma", "title": "name the command", "depot": "yardr", "stage": "decide",
     "since": "2026-10-03T23:58:07Z",
     "why": [{"kind": "manual", "text": "waits for decisions (mckean) in decide"}]}
  ],
  "defaulting": [
    {"bead": "yardr-9c2k", "title": "pick the port", "ask": 41, "question": "Which name does the flag take?", "asker": "yardr-9c2k-new",
     "picks": [2], "labels": ["retain"], "at": "2026-10-04T06:00:00Z"}
  ],
  "defaulted": [
    {"bead": "yardr-41ma", "title": "name the command", "ask": 37, "question": "Keep the old source?", "asker": "yardr-41ma-new",
     "picks": [1], "labels": ["Move them now"], "at": "2026-10-03T22:00:00Z"}
  ],
  "aside": [
    {"bead": "yardr-9c2k", "title": "pick the port", "ask": 44, "question": "Keep 8791?", "asker": "yardr-9c2k-new",
     "return_at": "2026-10-04T11:43:00Z"}
  ],
  "late": [
    {"bead": "yardr-68k3", "title": "web: what waits for a person", "depot": "yardr", "stage": "new",
     "since": "2026-10-04T00:02:11Z",
     "late": {"stage": "new", "clock": "running", "in_stage": "6h", "p90": "2h",
              "line": "late: running in new 6h, past the usual 2h (p90 claim-to-exit for difficulty:2 in yardr-builders)"}}
  ],
  "open": 6, "working": 2, "held": 1, "sessions": 2,
  "stages": [{"stage": "backlog", "open": 3}, {"stage": "new", "open": 2}, {"stage": "decide", "open": 1}],
  "depots": [{"name": "yardr", "open": 6}]
}
```

`waits` and `parked` are the open beads that wait for a person, each with
every reason (`why`) that holds for it:

| `kind` | the bead | `text` |
|---|---|---|
| `held` | is on hold | `held by <actor>`, and as `note` the reason: the note that actor left right before, as in [the feed](#the-feed). When the bead's events hold a `gave_up` for the hold, the text names it instead: `gave up after 3 failures in new` |
| `blocked` | has a running session that waits on a permission prompt or a question | `its session waits on a prompt: <agent>`, the agent's name in its runner, else the session's id |
| `stranded` | sits in a stage its flow lacks (`yardr flow show <depot>`) | `stranded in <stage>, a stage flow <flow> lacks` |
| `manual` | is in a stage of a manual group: the group that claimed it, else the one its stage is routed to | `waits for <group> (<members>) in <stage>`, or `you answered; waits for <group> (<others>) in <stage>` where the reader is a member with another member left and has answered, declined or put aside an ask to them on the bead, and has none open. An ask its asker took back is no answer, and leaves the plain row. A bead whose last move was a [round limit](flows.md#a-limit-on-rounds) sending it to that stage has a second `manual` reason after it: `sent to decide after 3 rounds back to new (changes from review)` |
| `ask` | carries an open ask to the operator | the question, and as `note` its context lines |

- A bead whose only reason is `manual` is in `parked`, every other one in
  `waits`: nothing stops a parked bead, it sits in a stage that is a
  person's by design (a backlog, a decision). Decide's list holds the
  waits and, folded under them, the parked that stand outside them;
  "Nothing waits for you." shows there when both are empty. A parked bead that is also
  held or stranded is in `waits`, with its `manual` reason too, as is an
  asked bead, with its question after its fault.
- A hold after repeated failures still waits once: the bead stands in
  `waits` with the give-up in its reason, not beside its hold.
- An ask waits once per bead whatever else waits with it. Only an open
  ask to the operator stands: one answered, declined, put aside or taken
  back, one to another person, and one on a closed bead or from another yard
  stands in no row. A yard that names no operator waits without asks.
- An ask the yard will take the default of ([A default](#a-default)) is no wait: the yard takes
  it if nobody does, and the agent that asked goes on with what it takes. The store says which
  asks those are, by the `default` of the queue's row (`UserAsks`): an ask whose default the yard
  dropped, when `ask_defaults` went off, is a plain wait again, in the rows below
  with the others. A default ask is in no row of
  `waits`, so it is no part of the count, the badge, the overview's card or the rust dot of a
  depot, and a bead with no other reason is in neither `waits` nor `parked`. It is in
  `defaulting` instead, one row for each ask, the soonest first, each with the bead, the
  question, who asked, the options the yard takes (`picks`, with their `labels`) and `at`, the
  time it takes them. `defaulted` are the asks the yard took in the last three days, newest
  first, from the person's decided asks, each with the options it took and `at`, when: a bead
  that has closed since is still among them, so that none is silent, and an ask the person has
  answered since is not.
- An ask the person put aside is no wait either, until it comes back. It is in `aside`, one row
  for each, the one that comes back first first, each with the bead, the question, who asked and
  `return_at`, when it comes back; none from another yard's question (`bead@peer`). It is still
  theirs to answer, at its card's own page ([A card put aside](#a-card-put-aside)).
- In both, the bead that changed last is first; `since` is that change,
  about when it began to wait.
- Whether a session is blocked is kept nowhere but in the events: the
  latest `session_blocked` or `session_unblocked` among the bead's last
  200 that names the session decides. A session that left its prompt while
  no daemon ran gets its `session_unblocked` on the next daemon's first
  pass, and shows blocked until then.
- When the yard cannot say which beads are stranded, the error is logged
  and the line shows the rest.

`late` are the open beads running past their usual time, the newest
change first. A late bead needs nothing yet, so they stand apart from
the waits and the rail's count. The overview's two pages read them, for
the subline's `late` and the Running rows, and Decide's list on `/line`
shows them in a section of their own. Each
row carries the bead's estimate: `late` is always set, `eta` beside it
when there is anything to say beyond the mark
([Estimates](#estimates-the-eta-and-the-late-mark)).

Under them, the line in numbers, summed over the depots: `open` beads,
those an agent's or a command's session has claimed (`working`), those on
hold (`held`), the `sessions` running, and the open beads per stage
(`stages`, in the order of the flows, a stage with none left out) and per
depot (`depots`). On the page they are the subline's, Lines' list head
(the open beads per stage) and the depots' rows (per depot).

### Manual claims

A manual group runs nothing: the dispatcher claims a bead for it, and the
store keeps the claim as a running session with the runner `manual` until
a person moves the bead on. To the view that is no work in progress:

- it does not count in `working` (Home, `/line`) or in `sessions`
  (`/line`), and so not in the subline's `moving`;
- `/sessions` lists it under `manual`, apart from the running sessions,
  with the state `claimed`;
- its bead is `parked` on `/line`, as is an unclaimed bead in a stage
  routed to a manual group, unless something else stops it.

A session is manual when its runner is `manual`; one from before sessions
recorded their runner, when its handle says so.

## Live pages

Every page but an error page opens one stream: the shell names it
(`sse-connect="/events?after=<head>"`), `head` being the yard's newest seq
from before the page's data was read, so the stream brings everything the
page lacks. A page that needs more of it than the feed's entries says so
(`Page.stream`) and the shell adds `&format=`: `home` on `/`, `card` on
`/flows`, `seq` on `/beads`, a bead's page and the depot, group, route,
peer, edge and quota lists ([The stream](#the-stream)).
Whatever the format, an event is one unnamed message, which is all
a page's leaf listens for. These hang on the stream:

- `/line`, `/sessions`, `/crew`, `/beads`, a bead's page, the talk page's
  newest letters, the previews and the depot, group, route, peer, edge and
  quota lists each have a leaf, which reads the page's own address again on
  every event and puts the stage, the rail and the list's head and rows in
  place (`hx-trigger="sse:message"`; [The window](#swaps)). A bead that is
  held shows on `/line` with its reason as soon as the event arrives, and
  goes when it is unheld. The ask card on `/line` is put in place with the
  rest, and what is typed in its words field is kept: that field, and not
  the form around it, has an id and `hx-preserve`, so the read leaves the
  words and the form takes the bead's fresh revision. A bead's page keeps
  the same words (its Send on form's note field has an id naming the bead
  and its stage) and keeps open the folds a person opened (`yard.js`, by their
  ids). The ids of the note field and of the folds are plain identifiers, since
  htmx finds a kept field by a selector: a name of the yard with a dot or a
  slash in it is written there with an underscore in its place;
- `/`'s leaf refreshes the rail and the list alone, since its overview is a
  snapshot, and its feed takes each kept event's fragment on top
  ([The stream](#the-stream));
- on `/flows` each card and each section listens for the message named
  after it ([Flows](#flows));
- a snapshot page (a depot, a flow's list, a line file, `/config`,
  `/delegations`, `/delegations/<id>`, `/telemetry`) has no leaf, and so no rail or list
  that follows the yard until it is loaded again.

While one such read is under way, htmx keeps only the last of the events
that arrive, so a burst costs two reads and not one each. What changes
with no event is as old as the last one: an age (`3h 4m`), and a
crew member's unread count after it acknowledged its inbox, which the yard
does not log.

One stream per page, because a browser allows a host six connections
(HTTP/1.1) over all its tabs: a seventh page of the yard waits for one.
The server limits them too, far above that ([The stream](#the-stream)).

## The feed

Home shows what happened in the yard, one line per event, the newest on
top and by the hour: the head of an hour (`14:00`, with the day before it
for another day's: `Nov 25 14:00`), then each entry of it as a time, what
happened, the bead by its title as a link with its id, and under it what was
said with it, which stands as letters, as every note does. It keeps ten
lines, what a person wants on a phone, and `All activity`, in the feed's
head, carries the rest to the full feed: `?all=1` renders the latest 50
entries as the feed always did, and the link under them (`Older`) is the
next page, which htmx follows by itself when it scrolls into view, so
scrolling down goes back in time. Without scripts they are plain links. The
JSON keeps every entry either way. A fragment the stream brings carries the
head of its entry's hour, which the stream cannot know the page shows
already, and the script (`yard.js`) drops a head that repeats the one above
it, a page of older entries' first head among them. A landing's line has
no note under it, since its words name the commit already.

Home keeps a hold and its lifting; a session blocked on a prompt and its
return; a failure (a builder that gave up, a harness error, a session
that ended badly, a crew that stays stopped); a landing or a close; a
move into or out of a stage a person works, or back on `failed` or
`changes`; a note by a user or a crew member, a release, a reopen, a
firing timer. A landing stands once: its move to the terminal stage is
hidden beside it, and a note-less `noted` by the yard between the two
does not break the pair. A note by the bead's own agent
(`<bead>-<stage>`) or by a script group (an exec session acts as its
group, and the landing is one) stands behind `All activity` with the
rest: builders' noted lines were most of the feed. So does a `noted` by
the yard that carries no note, which only tells a client to read its
queue again: it stands there as an empty `noted` row. A `noted` with no
note by a person or a peer is theirs, and stands.

The rest stands behind `All activity`, whole: creations, claims, starts,
updates, dependencies, subscriptions, crew turns and starts and stops,
prompts and plumbing, an agent's or the landing's note, the yard's
note-less `noted`, and every routine move. A bead's page keeps every
event of the bead the visitor is told, and `/events?format=json` keeps
every event the visitor is told for machines.

An entry says its event in the yard's words:

| event | `text` | `note` |
|---|---|---|
| `created` | created | |
| `advanced` | moved from *A* to *B*, with the outcome when it had one: `moved from new to review (done)` | the note the move came with |
| `closed`, on entering a terminal stage | landed in *stage*, with the commit: `landed in merged at 70dabcd` (`tone` `landed`, `commit`) | the note of the move that landed it |
| `closed`, by hand | closed: *reason* | |
| `held` | held (`tone` `held`) | the reason |
| `unheld`, `reopened`, `released` | no longer held; reopened; released, to be routed again | for a release, its reason |
| `noted` | noted | the note; an ask or an answer by its ask's first line |
| `updated` | updated | what changed, a field after the other: `title "a door" → "the door" · priority 2 → 1 · labels +wood · body`. The body is named alone: its diff is on the bead's page |
| `claimed` | claimed by *group* for *stage* | |
| `started` | session started, with the agent's name when the runner gives one | |
| `session_<state>` (a session the dispatcher ended) | session ended: *state* (`tone` `held`) | the reason |
| `taken` (a person took the bead to work it on another machine, [groups.md](groups.md#work-taken-to-another-machine)) | taken | its plain values: `group byhand · session 7f3a9c · via laptop` |
| any other | the kind, spelled out: `setting changed` | its plain values: `key operator · value ada` |

- An entry says only what its visitor is told: mail stands for its
  parties alone, and the words of a pane, a command or an error, a
  setting's value outside the told list, a timer's words and the old
  values an update's words and diffs are said from stand for the operator
  alone.
- A crew member's journal entries and handoffs (`journal`, `handoff`) are left
  out: they are its notes to itself.
- The reason of a hold and the note of a move are the note their actor
  left on the bead right before (`yardr bead note … && yardr bead hold`,
  `yardr bead advance --note`): the bead's previous event must be that
  actor's note. Anyone else's note, or an older one, is not shown as the
  reason. A note that is an ask, or an answer to one, is said as the
  `noted` row says it, by its ask's first line.
- A landing's `commit` is the first commit hash in the note of the move
  that landed the bead, which is where the assembly writes it (`merged
  70dabcd`). The yard records a landing's commit nowhere else, so a merger
  that writes no such note gives a landing without one.
- `note` is cut at 280 bytes. `title` is the bead's title now, not when
  the event happened.
- The time on an entry is this machine's: the view is served on loopback,
  to a browser on the same machine (under `--unsafe`, a phone elsewhere
  reads this machine's time too).

## Flows

`/flows` is the fifth of the window's six stage kinds (`data-kind="flow"`,
[The stage kinds](#the-stage)), once to each flow. Under its head, each depot
has a section head, its name and kind, with why its flows could not be read in
red where they could not, and under it each flow that governs it, as `yardr
flow show <depot>` does: the depot's own first, then one per bead type that
has its own. A flow's head says its name, the bead type it is for and where it
comes from (`flow default · repo@0f415ee`). Its stages follow in the flow's
order, each a group with

- its name and, at the right end of the head, how many beads are in it,
- who works it, under the head: the group a bead there is routed to (`by hand`
  with its members for a manual group; `no route: waits for a person` when no
  route matches); for a route with further groups all of them in order
  (`builders, else spare-builders`), since which takes a bead is chosen when it
  is claimed
  ([groups.md](groups.md#a-route-with-further-groups-and-quota-conditions));
  `stage file` when the stage has one, and `closes the bead` for a terminal
  stage,
- the open beads in it as rows, the newest change first: the dot, red for a
  bead on hold and green for one a session works, a ring for one that is
  neither; the title; and under it the id, the type, `held` or `working`, and
  the word `late` where the bead is late. A row opens the bead's page, which
  stands in Decide, so the rows are a block whose links all leave the mode and
  swap the whole list.

A stage that holds no bead is folded to its head line: its name, who works
it and its count (0), under a closed `<details>` that a tap or a key opens.
The fold keeps the stage's list in the page, so a row the stream
brings lands in it as in any other. A closed details leaves its body out of
the stylesheet's count, so while a folded stage holds a row the stylesheet
shows it as it shows a stage with beads (its fold open, its count and its
rows), and folds it again when the row leaves; a browser that cannot say so
for a closed details (one without `::details-content`) keeps the stage
folded, with the row inside, until it is opened. A page read again shows the
stage as it stands: folded while it holds no bead, open while it does.

A terminal stage is there too, to show where the flow ends; it holds a bead
only when one was reopened. Under a depot's flows, `off the flow` holds the
open beads in no stage of them: a bead that pins a flow of its own
(`--meta flow=`), one a changed flow left behind, and every bead of a depot
with no flow. Its rows say their own depot and stage, where a row in a stage
leaves them out, and the group shows only while it holds a row: the
stylesheet hides it while its list is empty, and the list stays in the page
for the stream to fill. `No flow governs this depot.` stands in place of a
depot's flows.

```json
{
  "depots": [
    {
      "name": "yardr", "kind": "git",
      "flows": [
        {
          "name": "default", "source": "repo@0f415ee",
          "stages": [
            {"stage": "new", "group": "yardr-builders", "stage_file": ".yardr/flows/default/new.md",
             "next": ["review", "decide", "backlog"],
             "beads": [{"id": "yardr-822r", "title": "web: flows and beads, live", "type": "task", "stage": "new",
                        "status": "open", "depot": "yardr", "working": true, "group": "yardr-builders",
                        "train": "yardr-e3rg", "updated_at": "2026-10-04T00:09:51.2Z"}]},
            {"stage": "decide", "group": "decisions", "human": true, "members": ["mckean"], "next": ["new"], "beads": []},
            {"stage": "merged", "terminal": true, "next": [], "beads": []}
          ]
        },
        {"name": "yardr.train", "type": "train", "source": "store, type train, from repo@0f415ee", "stages": []}
      ],
      "elsewhere": []
    }
  ],
  "head": 1301
}
```

- A card (`beads`, `elsewhere`, and every list of beads on the other pages)
  is `{"id", "title", "type", "stage", "status", "depot", "held", "working",
  "group", "train", "updated_at"}`, with `eta` and `late` beside them on
  the pages that read estimates (`/flows`, `/beads`, a bead's page), when
  the bead has one to show
  ([Estimates](#estimates-the-eta-and-the-late-mark)): `held` is a bead on
  hold, `working` one a session has claimed. On the page a late bead's
  row carries the word `late`, with the mark's whole line as its title.
- `source` is where the flow comes from, in `yardr flow show`'s words.
- `error`, on a depot, is why its flows could not be read; its beads are then
  all in `elsewhere`, and the other depots still show.
- `head` is the yard's newest seq when the page was read, read before the
  beads: `/events?after=<head>&format=card` continues the page.

**A bead that moves** leaves its section and enters the other without a
reload. The page's stream is the shell's, with `format=card`
([The stream](#the-stream)): at each event of a bead its card takes itself
out of wherever the page has it, and the section the bead stands in now
puts the card on top, which is where a reload would show it (the newest
change first). A card is the bead's row of the flow list. One that arrives
because its bead was created, moved or reopened is seen arriving
(`li.arrived`, an animation of the stylesheet); a hold or a claim changes
the card where it is. A bead that closes leaves the page. The count at the
right end of a stage's head is the stylesheet's, a CSS counter over the
rows of its list, so it follows them with no message of its own; a counter
reads only what comes before it, so the count is an empty span that stands
after the rows and is drawn in the head's row.

A section puts a card in with `hx-swap="afterbegin settle:0ms"`. Without
`settle:0ms` htmx waits 20ms before the new card listens, and a second
event of the bead in that time (a move, then the claim that follows it)
would not take it out: the page would show the bead twice.

A row's link says the shell's own target and swap again
(`hx-target="#stage" hx-swap="innerHTML scroll:top"`). htmx's attributes
inherit, so the link would otherwise take the row's `hx-target="this"
hx-swap="delete"`, and a click would delete the row where it should open the
bead.

A change to a flow itself (a new stage, another group) is no event of a
bead: reload the page to see it.

The page has no leaf, for its cards move as the stream says. The old yard
panel, `/flows?panel=1`, is the Lines list beside the stage now, so the
parameter answers as `/flows`: as HTML and as JSON.

## One depot

`/depots/<name>` shows one depot as the canvas's depot board draws it:
the title block, four counts, the flows with their stage strips, what
waits on the viewer in this depot, what landed in the last day. An
unknown depot is a 404. The page is a snapshot: reload it to see the
depot change. Lines' list opens it by the depot's section, whose title
links here and stands marked on the page; the section's flow rows link to
each flow's list ([One flow's list](#one-flows-list)).

```json
{
  "name": "yardr", "kind": "git", "tag": "repo@52e22d5",
  "active_flows": 3, "quiet_flows": 4,
  "waiting": 2, "transit": 2, "backlog": 54, "landed": 17,
  "flows": [
    {"name": "default", "src": "repo@52e22d5",
     "stages": [
       {"stage": "backlog", "open": 49, "kind": "first"},
       {"stage": "new", "open": 0, "kind": "empty"},
       {"stage": "merged", "open": 17, "kind": "merged"}],
     "on_you": 0, "transit": 0, "backlog": 49, "landed": 17},
    {"name": "contributors.pr", "type": "pr", "src": "pr · store, type pr",
     "stages": [{"stage": "contributor", "open": 2, "kind": "ask"}],
     "on_you": 2, "transit": 2, "backlog": 0, "landed": 0}
  ],
  "quiet": ["design"],
  "waits": [
    {"bead": "yardr-ypxa", "title": "read crew context without the herdr idle game",
     "flow": "contributors.pr", "stage": "contributor"}
  ],
  "landings": [
    {"id": "yardr-am42", "title": "show the repository named", "age": "6h",
     "closed_at": "2026-11-13T14:02:11Z"}
  ]
}
```

- `tag` is the depot's own flow's repository commit, shortened; a dir
  depot and one with no repo flow carry none.
- `waiting` counts the depot's open beads carrying an open ask for the
  viewer, one a bead, restricted to the depot, with beads of no depot
  standing under no row. `transit` counts those past their
  flow's first stage with those off their flow, `backlog` those sitting
  in it: the per-depot counts of Lines' list. `landed` counts the beads that
  landed in the last rolling 24 hours: closed at their flow's landing
  terminal, `merged`, `done` or `live`, whichever the flow ends in.
- `flows` are the depot's flows that are not quiet, in the depot's
  order. `src` is where the flow comes from: the type with its source
  for a bead type's flow, the source alone for the depot's own.
  `on_you`, `transit`, `backlog` and `landed` slice the four counts by
  flow. `quiet` are the quiet flows' names: nothing in transit, no
  backlog, no open ask.
- A strip's `stages` stand in flow order with the terminals last: `ask`
  holds the viewer's open asks, `merged` is the landed stage and counts
  its landings in the last 24 hours, `first` the flow's first stage,
  `closed` the dropped one, `open` any other stage with beads, `empty` a
  stage with none. The ask orange wins over every other kind.
- `waits` are the depot's asked beads, the newest first, with the flow
  and stage each waits in. `landings` are what landed, the 5 newest,
  with how long ago each landed in the feed's words.
- `error`, on the depot, is why its flows could not be read; its beads
  are then all counted in transit.

The page is the fifth stage kind at depot level (`data-kind="flow"`,
`templates/depot.html`): a back link `‹ Depots`, the name as the title, and
under it `Depot · N active flows, M quiet` with the tag, and `error` in red
where the flows could not be read. The four counts follow in one quiet line,
only Waiting a link, to `/`. The flows are the rows of a table (name and
source, the stage strip, on you, in transit, backlog, landed in 24 hours) that
scrolls sideways inside its block where it must, and the quiet flows stand
folded under it. A strip's cell is one stage, named by its title, the stage and
its count: grey for the first stage, the dropped one and a stage with none,
lit where a bead stands, rust where an ask waits, quiet for the landed stage.
Waiting on you and Landed are two groups of rows: a waiting row opens its bead
and says where it waits, a landed row is plain and says how long ago it
landed. `No flow governs this depot.` stands in place of the table.

## One flow's list

`/depots/<name>/<flow>` shows one flow as the canvas's list board draws
it: its open beads grouped by stage in flow order, the empty stages
folded into one row, the flow's landing terminal as the last day's log
above every other closed bead. An unknown depot or flow is a 404. The
page is a snapshot: reload it to see the flow change. Lines' list opens it
by the flow's row, which stands marked on the page.

```json
{
  "depot": "yardr", "flow": "default", "tag": "repo@52e22d5",
  "groups": [
    {"stage": "backlog", "count": 49, "next": "shape", "note": "waits on shaping",
     "rows": [{"bead": "yardr-3k9q", "title": "read the canvas whole", "working": false}],
     "more": 43, "more_link": "/beads?depot=yardr&stage=backlog"}
  ],
  "empty": [
    {"stage": "shape", "count": 0, "next": "siding", "rows": []}
  ],
  "landing": {"stage": "merged", "count": 17,
    "rows": [{"id": "yardr-am42", "title": "show the repository named",
              "verb": "landed", "age": "6h", "closed_at": "2026-11-13T14:02:11Z"}],
    "more": 11, "more_link": "/beads?all=1&depot=yardr&stage=merged"},
  "closed": {"stage": "closed", "count": 3,
    "rows": [{"id": "yardr-9c2k", "title": "pick the port",
              "verb": "closed", "age": "2d 5h", "closed_at": "2026-11-11T09:14:02Z"}]}
}
```

- `tag` is the depot's own flow's repository commit, shortened; a dir
  depot and one with no repo flow carry none, as on the depot's page.
- `groups` are the flow's open stages that hold a bead, in flow order;
  `empty` the ones that hold none, folded into one row. `next` is the
  following stage in the flow's order including the terminal, so the
  last open stage names the flow's actual terminal. `note` is what the
  header carries past the count: `waits on shaping` on the flow's first
  stage when it is named `backlog`.
- `landing` is the flow's landing terminal — the first of `merged`,
  `done` or `live` among its terminals, since not every flow ends in
  `merged` — with what landed in the last rolling 24 hours. A flow that
  ends in none of them carries no `landing`. `closed` is every other
  closed bead of the flow.
- A group names 6 rows, the newest first — open beads by their last
  change, terminal beads by their close — and `more` with `more_link`
  carries the rest to the filtered bead list (`all=1` for the terminal
  groups).
- An open row's `held` and `working` are what the bead list's card says
  ([Beads](#beads)).
- A terminal row's `verb` is how it reads its close: `landed` in the
  landing log, its real close stage under closed — `landed` for `merged`
  and `live`, `done` for `done`, `closed` anywhere else — with how long
  ago in the feed's words.

The page is the fifth stage kind (`data-kind="flow"`, `templates/flow.html`):
a back link to the depot, the flow's name as the title, and `flow of <depot> ·
<tag> · N open` under it. A group has its head (the stage, its count, its note
at the right), its rows and, past six, `Show N more` to the filtered bead
list. A row of an open stage is a dot (red when held, green when worked, else a
ring), the bead's title and `→ <next stage>`,
and opens the bead's page, which stands in Decide, so the rows of a group are
a block whose links all leave the mode and swap the whole list. The empty
stages stand in one fold, its line saying how many and which, and each one's
head inside it. The terminal groups follow, the landing log then every other
closed bead: a row is plain, a check, its title and id, and how it closed with
how long ago; `Nothing landed in the last 24h.` and `Nothing closed.` stand
where a group holds none.

## List pages

`/beads`, `/sessions`, `/previews` and `/deps` are the third of the window's six stage
kinds (`data-kind="list"`, [The stage kinds](#the-stage)): a stage head, the chips where
there are any, and one row of the stage to each thing, at the stage's width
(`templates/beads.html`, `sessions.html`, `previews.html` and `deps.html`). Each draws its
own head, so the shell's heading is not above it (`Page.Kind`): the title, and one line under
it that counts what the page lists and says in what order (`14 open, the newest change
first`). Each is live by reading its own address again, keeps the empty sentence it had as
one quiet line where its rows would stand (`No open bead.`, `No session is running.`, `No
preview is in the yard.`, `This yard has no edges.`) and answers the JSON it did.

A row is the list's row at the stage's width (`.wv-srow`): a dot where the thing has a
state, its title, its facts in quiet words under it, and the age at its end. A bead's row
(`/beads` and `/deps` draw it with the `srow` template, the one the bead's page draws its
blockers with) and a session's, which is the same row with more facts (`/sessions`, the
`session` template), open the bead's page, and that stands in Decide. The block that holds
such rows leaves the mode, so it carries `hx-select-oob="#rail:outerHTML,#drawer:outerHTML,#list:outerHTML"`
([Swaps](#swaps)) and a click on a row brings Decide's list whole, at its top. The chips stay
in Lines, outside that block, and swap the stage alone, keeping the list and its scroll. A
preview's row opens nothing, since it holds buttons, and stands in no such block.

- **`/beads`** has the depot and stage chips with their counts ([Beads](#beads)) and a row
  to each bead: its title, then its id, depot, stage and type, `working` or `held` (the dot
  is green or red), `closed` for a closed bead (`?all=1`) and `late` for one running past its
  usual time, in text colour and with no sign, the whole line as its title
  ([Estimates](#estimates-the-eta-and-the-late-mark)). The age of its last change, its
  `updated_at`, ends the row.
- **`/sessions`** has a row to each session an agent or a command runs, the oldest first: the
  dot is green, or red with `blocked` in red for a session that waits on a prompt; the title
  is the bead's; the first line under it names the bead, the state, the stage, the group and
  the runner, the second the originator, the login, the train, the session's id and when it
  began; the session's age ends the row. The beads a manual group has claimed stand under
  them, under the head `Claimed by a manual group` with their count ([Manual
  claims](#manual-claims)): the same row with `claimed` for its state and no dot and no runner.
- **`/previews`** has a row to each preview: its dot (green running, rust a proposal that
  waits for a person, red crashed or failed), its app, its state with the detail the edge or
  the supervisor gave it, and `stale` in red where the depot has moved past the commit it
  runs. Where the view acts its buttons stand on the row, above the fold and always drawn:
  Approve and Refuse on a proposal; on every other card but a refused one, which has none,
  Open (or, where the edge gave no host, `no address from the edge yet` with its detail),
  Stop and, unless it is a watch, Restart. The address and Open leave the view, so they say
  `hx-boost="false"`. One fold, Facts, stands under the row: the start command in full, the
  directory, the port, the depot, the commit and its dirty mark, the depot's HEAD now, the
  address, who proposed it and who approved it, the lifetime, and the running preview's log
  tail. A [watch](watch.md)'s holds the bead and stage it follows, the directory, the
  address, who started it and the lifetime, and no command, port or commit. A proposal's fold
  stands open, since the command is what an approval authorises; every other is shut, and one
  a person opened stays open when the page reads itself again, by its id (`fold-preview-<app>`,
  `yard.js`). The command and the log are the operator's to read: a reader who is none gets
  the card with neither. The reason a write was refused stands under the head, in red.
- **`/pages`** lists published pages the acting user may read at the boundary, newest first; each row opens `/pages/<id>`. See [Published pages](#published-pages).
- **`/deps`** has the chips `edges: open · all` where the yard has an edge at all, choosing
  the edges with an open end or every edge (`?all=1`), and a row to each blocked bead, the
  longest waiting first. The edges that hold it stand under its row, one line each: the bead
  at the other end, the kind, `at` and `until` where the edge names a stage, its title and its
  stage, `closed` after it for a bead that is. A train that waits for its children stands as
  the blocked bead, its children the other ends.

The parts are the kit's (`.wv-chips` with `.wv-pill` and its `.wv-num`, `.wv-srow`,
`.wv-waits` for the edges under a row, and the stage's folds, facts and buttons), in the design
system's names for the roles.

## Beads

`/beads` lists the open beads, the newest change first ([List pages](#list-pages)).
`?depot=` keeps one depot's, `?stage=` one stage's; the page offers both as chips, links
each keeping the other, in a row that wraps, with the number of beads the link
lists beside its name (`yardr 12`). The current one is filled, the rest
are quiet, and each is at least 30 px high (48 on a phone, where a row scrolls sideways
instead of wrapping). A depot's number is under the
stage kept, a stage's under the depot kept, and a row's `all` counts under
the other filter alone, so a bead of no depot is in the one and in none of
the others. A depot or stage nobody has gives an empty list, not an error.
A filter with nothing to choose is left out.
`?all=1` lists the closed beads too, every one, as `yardr bead list --all`
(`"all": true` in the JSON); the filters keep it.
With `?all=1&stage=closed`, `stage=closed` keeps every closed bead,
whatever stage it closed at; the flow list's closed group links here.

```json
{
  "depot": "yardr", "stage": "new",
  "beads": [{"id": "yardr-822r", "uuid": "0199ab3c-5a1e-7c41-9d0e-2f6b8a417c55",
             "title": "web: flows and beads, live", "body": "…", "type": "task", "stage": "new",
             "status": "open", "priority": 2, "depot": "yardr", "labels": [], "group": "yardr-builders",
             "session": "vkqehjw2rt151h7s0xy7", "created_at": "2026-10-03T22:41:07.5Z",
             "updated_at": "2026-10-04T00:09:51.2Z", "created_by": "yardmaster", "revision": "7f3a9c12",
             "train": "yardr-e3rg", "working": true}],
  "depots": ["yardr"],
  "stages": ["backlog", "new", "review"],
  "depot_counts": {"yardr": 1},
  "stage_counts": {"backlog": 3, "new": 1, "review": 2},
  "any_depot": 1,
  "any_stage": 6,
  "head": 1301
}
```

A bead has the fields `yardr bead list --json` prints
([The lists](#the-lists)), and two of the card's: `working`, a bead an
agent's or a command's session has claimed
([Manual claims](#manual-claims)), and `held`, the bead's `hold` by the
name the cards of the other pages have. Beside them are the bead's
`eta` and `late`, absent when there is nothing to say
([Estimates](#estimates-the-eta-and-the-late-mark)); `bead list --json`
itself carries no estimate, so these two are the page's, following the
card.

`depots` and `stages` are what the filters can be set to: the yard's depots,
and the stages that hold a listed bead (of `depot`, when it is set). Journals
and memories are not work and not listed, as in `yardr bead list`.

The numbers on the chips are beside them. `depot_counts` and `stage_counts`
say, per name of `depots` and of `stages`, how many beads the page lists
once that name is chosen with the other filter kept: a depot's under
`stage`, a stage's under `depot` (a depot with no bead has its 0).
`any_depot` and `any_stage` are the same for each row's `all`, which clears
that filter alone; not `all`, which is the closed beads' flag above. Each is
the length of the `beads` the link it belongs to lists.

The page is live by reading itself again: its stream is the shell's, with
`format=seq`, and it asks for its own URL at each event, one request at a
time.

## One bead

`/beads/<id>` is what `yardr prime --bead <id>` knows, for a person, in the order a
person acts on it. It is the second of the window's six stage kinds
(`data-kind="bead"`, [The stage kinds](#the-stage)), and its line file page is the same
kind in its record form. A closed bead has a page too. An unknown id is a 404. The page's
title in the browser is the bead's own. Top to bottom, in this order
(`templates/bead.html`):

- **The head**: the back link `‹ Decide`, the bead's title, and one meta line: its id,
  type, `P<n>`, depot and flow (`no flow` where none governs it), then what stands with it
  (`held` in red; `waits for you` in rust where it has an ask or a move for the viewer,
  else `working` in green where an agent's or a command's session works it; a closed bead
  says `closed: <reason>`). Under it the **route**: one stop to each stage of the bead's
  flow, the stages it can sit in in the order the flow was written and its terminals last,
  the bead's own stop in rust and semibold and the ones before it filled. A bead no flow
  governs, and one whose stage its flow lacks, has its own stage as a last stop, so the
  stage is always the route's current stop; the JSON carries the order as `route`. Then,
  a line each, the ETA sentence and the late line (in words, with no sign before it,
  [Estimates](#estimates-the-eta-and-the-late-mark)), and a `rounds` line for each
  limited outcome of the stage whose stage has rounds counted (`rounds: new 2 of 3 (the
  next changes from review goes to new)`). A warning (what could not be read: a flow that
  is broken, a train that is ambiguous) and the reason a write was refused stand under
  the head in red.
- **Blocked by**: the open beads that must close before the bead is worked, as rows of
  the stage, and only while something blocks it. It is why the bead waits, so it stands
  above the asks.
- **The asks** put to the viewing user, whole and in order, with no heading: the page is
  theirs, and a card says who asks ([The ask card](#the-ask-card)).
- **Send on as <user>**: the form that sends the bead on, where the view acts and the
  bead waits for a manual group the user belongs to, as `yardr review` offers it: the
  outcomes the flow names for the stage, else the stages it allows next, with a note.
  Where the user has no move, the Stage fold below carries the outcomes in its place.
- **The bead**: its first paragraph, then `Read it whole` with the line count, which
  opens the body whole; a body of one paragraph has no fold. It is text with its lines
  kept: nothing in it is outlined or rendered.
- **Pages**, where a note carries one: the board of the bead's note pages in note order,
  each with its note beside it.
- **Notes**, the oldest first, each with its files below its words. The people of the
  yard stand in the heavier face among the agents.
- **Five folds**, in this order, each a label and what it holds in one line, opening to the
  thing itself: **Facts** (depot, flow and where it comes from, base, train, the bead it
  was discovered from, group, session, labels, created, changed, closed), **Linked
  beads** (a train's children and the beads it led to as rows, and its edges as
  `from kind to` lines; only where it has any), **Stage <name>** (the stage's file,
  without its `summary:` line in the page, whole in the JSON, and the outcomes the stage
  offers, each with the command that reports it and the stage it takes the bead to now,
  which a [round limit](flows.md#a-limit-on-rounds) can make another than the flow's
  own, with the round it is, or the next stages, for a stage with no outcome; only where
  it has a file or something to say), **Sessions** and **History**. A page that reads
  itself again at every event of the yard keeps the folds a person opened open, by their
  ids (`fold-<name>-<bead>`; `yard.js`).

On a view that acts, the page answers the bead's open asks to its user,
oldest first, then the asks they put aside ([A card put aside](#a-card-put-aside)),
and keeps a card for each ask the yard took by default for as long as it
stands as the yard's ([A default](#a-default)): the question, who asked, the context, the
options numbered with what each does, the recommendation, and for a secret
what it asks for, for a run the command with what it changes and the way
back, a connector's setup among them. For a viewer who is no operator,
the web view holds back from a run ask what their device is not told
([users.md](users.md#devices)). A weighty card shows its weight
first, one line a class. A run card that is routine approves below it,
with fields where the card asks for values in the clear. A weighty run
card approves below under a fresh sign-in where the window holds the
gate, as the paragraphs after this say; where it holds none it shows no
approval and names footplate and the terminal command instead, where the
card is approved. A secret ask shows no field and no giving in this
window, and a mapping ask shows its options as a list with no pick
where the window holds no gate for an operator's pick, each
naming where the card is given or picked. Each answers under
itself, with its options as a choice and one answer button where the card
offers any ([The ask card](#the-ask-card)), with Put aside
and Decline; a run card still names the terminal command beside
its approval. Every card but a secret's has a words field beside them, in
which a decline gives its reason: the yard refuses a decline without one.
A run card takes no words as an answer, so its field serves a
decline alone and the card has no button to answer with words. A giving, a
writing pick or an approval posted straight at the handler is still the
yard's to refuse, in its own words, with nothing written. Where the bead
waits for the user in a stage a manual group works, the Send on form sends it
on with a note. Its note field keeps what is typed when the page reads itself
again (`hx-preserve`, with an id naming the bead and its stage, so a bead that
has moved on is given a new one); the form around it is not kept, since its
revision must come fresh at every read. Each write carries the
revision the page was drawn from ([Acting as a user](#acting-as-a-user)).

On a hosted yard, every weighty run card — any class in its
weight, trust or code among them — approves on the page under a fresh
sign-in ([Behind an auth
gateway](#behind-an-auth-gateway)): approving starts the gateway
re-authentication unless the session's last authentication was already a
weighty-card re-authentication by this user inside the gateway's
window, and the return approves the card it was raised for and no other.
One fresh sign-in witnesses every weighty card approved inside the
window. For an operator every such card approves that way. A member
approves only their own cards that way — their own first-device
pairing, and the card for their own address in a source, which approves
as their own pairing does — and any other weighty card on a member's
page shows no button and names footplate, and a click on it is refused
before any round trip, in words that say an operator's sign-in is what
the page takes. A self-hosted yard approves weighty cards in footplate
or at a terminal on the yard's machine, never on the page. A paired
device of the operator approves one on any yard with no sign-in at all,
as it approves any card ([users.md](users.md#devices)).

On a hosted yard the operator can give a secret ask from its bead's page
alone, though it weighs credential and is never strong: the page draws a
concealed field for each name it asks for and a `Give in <yard>` button,
typing first and signing in after. Giving starts the same
re-authentication unless the fresh window already stands; the typed
values wait in the yard's memory for that return alone, for at most
fifteen minutes, and no error
shows one back. The return gives the secret the sign-in witnessed, and
its answer records the fresh sign-in. A second secret ask inside the
window gives at once. The overview's card, and a
member's hosted page, draw no field for a secret ask. A member gives their
own login code from a paired device. A self-hosted yard's page also draws
no field: there the card names footplate and the terminal command, and
either door still gives it.

On a hosted yard the operator can pick a mapping ask from its bead's
page and from the overview's card, though it weighs
as-user and is never strong: the card draws its options as a choice with its
answer button, and every numbered pick — one that writes a user's identity and one that
writes none alike — starts the same re-authentication unless the fresh
window already stands, the pick held in the yard's memory for that
return alone, for at most an hour, with the revision its form was drawn
from. The return picks what the sign-in witnessed, and its answer
records the fresh sign-in as an approval's does. A second mapping card
inside the window picks at once. Put aside and Decline take no sign-in. A
member's hosted page draws no pick for a mapping card, and a click on
one is refused before any round trip, in words that say an operator's
sign-in is what the page takes. A self-hosted yard's page also draws no
pick: there the card names footplate and the terminal command, and
either door still picks it.

The card is the same wherever it stands, and a weighty run card
approves the same way from the overview's card
as on its bead's page, for an operator, and for a
member only on their own pairing or their own address card, as above.
The button reads `Approve in <yard>`, beside the fields
the card asks for (the values in the clear of a run card; a setup's
presets, the account typed unseen and the candidate), and posts to the
bead's own handler, so the sign-in and the approval are the bead page's
own. The person lands on the bead's page afterwards, as after any answer
given from the overview: it shows the card answered and what the approval did,
or the yard's reason when it refused. Where the view holds no gateway, or the
yard is not hosted, a weighty card shows no button anywhere and names
footplate and the terminal command, as any weighty card does. A routine run card
approves on its bead's page alone. A mapping card is picked in the web
only in a hosted window, by an operator under a fresh sign-in, on its
bead's page and from the overview's card as a
weighty run card is approved there; everywhere else it shows
its options as a list, and is picked in footplate or at a terminal.
A credential card taken alone as a run
card approves under the fresh sign-in above; as a secret ask it
gives only as a secret ask does, on its bead's page in a hosted
window, under the fresh sign-in above.

A depot line too large for a whole card is written as a summary card
([connectors.md](connectors.md#yardr-connector-apply)). Its sentences name the
line by its digest and each file by its hash, and the texts stay in the ask.
The operator the card is asked of reads them file by file on the bead's page.
Each file's sentence links to that file's page,
`/beads/<id>/asks/<ask>/files/<n>`. One more line under the sentences links
the first file, because a file folded into the card's closing count has no
sentence of its own.

A file's page is the bead's stage kind in its record form (`data-kind="bead"`):
the back link `‹ <bead id>`, the file's name as the title in mono, one line under
it (`ask 7 · file 4 of 42 · change · 2090 bytes · 1 insertion, 1 deletion`: what the
import does with it, its bytes and, for a file, its insertions and deletions), its
old and new SHA-256 as the sentence gives them (`(none)` for a file the import
creates) and the line's digest as facts. A changed file shows its diff next. Then
comes the text as the line would install it, whole, as file blocks under section
heads, with Previous, Back to the card and Next above the diff and below the text. At
the first file Previous is off, and at the last Next is.

Files count from 1, in the order of the card's closing line. The files the
import writes come first, in the order the card lists them. Each source the
line adds follows, its declaration and then its command files. The page
writes each text as the terminal reads it under the card, without control and
direction characters, in a `<pre class="wv-text wv-file">` that keeps its lines and
pans sideways inside its block on a narrow window. The file's name in the
heading is read the same way, on one line, so a name written to turn the
direction of the words around it is drawn as the letters it holds.

The texts are the operator's configuration, so only the operator reads them.
The page opens for a view that acts as an operator, on an ask that is open, or
put aside, and put to that user. Every other request gets a 404 in the words of an ask that
is not there: another viewer, a user who is no operator now, a closed ask, a
card read whole, a number past the last file. That tells nothing of the card,
and the card draws a link only where the page would open.

The page renders the stored ask, as the bead's page renders the bead. Reading
writes nothing, makes no blob or copy of the line, and ends with the ask. The
page is not live and has no approval. The card approves on its bead's page, as
above.

**An ask in the notes.** A note of kind ask is JSON in its text, and so is the
answer to it, which no one reads. The notes read as words on every view, one
that acts beside its card and one that only reads: an ask stands as `yardr
prime` words it, with the question, whom it is to and who asked it, the
context, the options with what each does and the recommendation, and how it
stands now (open, answered with the pick, put aside, declined or taken back; a
run ask shows its command as text). An answer stands inside the ask it
answers, as it does in `yardr prime`, and not as a note of its own. A note of
kind ask whose text does not parse is drawn as it was written, and so is an
answer that names no ask of the bead. Where an ask can still be answered, its
words end on the line that says how in the terminal, `answer with: yardr bead
answer …`, as `yardr prime` prints it: the words give a view that only reads
no way to answer. The JSON keeps every note as stored, so `notes` carries the
ask's own JSON in `text`. The history, which `yardr bead history` prints as
well, says an ask in the same words, whole, in the `note` of its entry, cut at
280 bytes as every `note` is. The entries of [the feed](#the-feed) and of the
stream, and the reason of a hold in [the line](#the-line),
give a note one line, with no room for a question and its options: wherever
they say a note (the `note` of a `noted` entry, the note a move or a hold came
with) they say an ask by the first line of those words, which names the ask
and says how it stands, and so reads alone where the question would be cut.
An answer to an ask is said by that same line in all of them, the history too:
its pick is read under its ask in the notes. An ask that does not parse, and
an answer that names no ask, are said as they were written there as on the
page.

A note's files are what `yardr bead note --file` or `--page` attached to it
(a page made with `--page` is dressed in a frame before it is a blob, so it
is served as any page is). Each
image shows below the note's words, with those words as its alt text; each
page stands as a link, `page <hash8>` of its current bytes, at its stable
address `/blobs/note/<seq>/<n>` (the note's seq and the file's number,
counted from 1), opening the bytes top-level and
inert; each file stands as a download link, `file <name>`, and downloads
instead of opening. One the yard no longer holds is a line saying so,
never a broken icon or link. The JSON names them as the notes have them.
Above the notes, `Pages` lays the bead's note pages out in note order,
each with its note beside it: one entry per page, the link first and the
note's words under it. A bead with no note page has no such section. Mail
pages stand in none: from here only a note's page opens.
The bytes come from `/blobs/<hash>`, which serves a note's blob to
anyone, and on a view that acts a mail's file to its sender or recipient;
anything else answers as a missing blob. A page's bytes come from its
stable address too: `/blobs/note/<seq>/<n>` serves the note's current
bytes for that file, so after `yardr bead note --replace` the address a
reader kept shows the new page, its `ETag` is the new hash, and the old
hash answers as a missing blob once nothing names it. The rule is by kind, not by type:
an SVG, a PDF and a text file all download, with
`Content-Disposition: attachment; filename*=UTF-8''<encoded name>` and the
type the bytes say. One blob can carry different names on different
letters while the route keys by hash, so the name is in the URL:
`/blobs/<hash>/<name>` serves the blob under that name when the name
passes the rule (at most 255 bytes of UTF-8, no `/`, `\` or control
character, neither `.` nor `..`); a name that fails it is a 404, and the
bare hash serves a file under the first name the lookup finds. The pages
link with the name: a file's link downloads under it.

A page opens under its own policy, which replaces the yard page's for
that response: `sandbox` with no `allow-scripts`, so scripts, forms and
plugins are dead, and a fetch allowlist of `data:` images and inline
styles only, so nothing loads over the network and no frame loads or
embeds the page. The sandbox's opaque origin withholds the yard from the
page; what survives is the reader following a link out by clicking it.
The yard's own pages keep their policy, and the no-other-host test still
holds: a navigation is not a fetch.

Each page carries run beside its static link, opening the same bytes
at the same stable address on the sandbox origin: the view's second
listener, on loopback beside the view ([The address](#the-address)),
answering blob bytes only and no yard route. A reader on this machine
goes straight to where the origin listens; a reader elsewhere goes
by the name the view was reached by, on the origin's port, or by the
origin's public name where `--pages-host` gives one
([Behind a proxy](#behind-a-proxy)).

A page run there runs its inline scripts under the walls that hold:
no cookies, no reach into the yard (`connect-src 'none'` stops fetch,
XHR, WebSocket and EventSource), no form posts (`form-action 'none'`),
no popups, and blob bytes only — the origin answers no yard route. The
sandbox flags stay as they are: with no `allow-popups` a script cannot
open a new window, and with no `allow-top-navigation` a nested page
cannot navigate its top frame.

The policy alone leaves three ways out for the page's own words and what
a reader types into it. A page opened top-level, as run opens it, can
navigate itself away with them in a URL, by script, by meta refresh or
by its reader's click, whatever its sandbox flags say. It can open a
WebRTC peer connection, because no released browser is known to enforce
the policy's `webrtc 'block'` directive. And `<link rel="preconnect">`
makes the browser open a connection, which Content Security Policy does
not cover. HeadlessChrome 155 on 14 Oct 2026 and 157 on 7 Nov 2026 were
probed with the exact headers. In both, fetch, workers, frames, popups,
cookies and storage were all blocked. In 157, the three ways out were
open.

So the origin sends `Connection-Allowlist: (response-origin)` beside
the policy, which limits the connections a document makes to the origin
it came from. Chromium 152 and later honour it. There, probed in
HeadlessChrome 157 against the origin as served:

- A script, a meta refresh and a reader's click can no longer navigate
  the page away. Chrome shows its own error page and nothing reaches
  the address the page chose.
- `<link rel="preconnect">` opens no connection.
- WebRTC forms no candidate, but one STUN request still leaves. The
  header narrows WebRTC and does not close it.

The price is the page's links. Chrome does not tell a reader's click
from a script's navigation, so on a page opened with run every link that
leaves the origin is dead, the yard's own view included. The static link
beside each run opens the same bytes under the page policy with no such
header, and links work there. That page runs no script, yet its markup
can still make the browser open a connection by `<link rel="preconnect">`.

No other browser is known to honour the header, and none other was
probed, so elsewhere the policy alone holds, with the limits above. The
header is an unfinished draft whose text leaves open how it applies to
a top-level navigation, so what Chrome does with it can change.
[Probing the sandbox origin again](#probing-the-sandbox-origin-again)
says how to check. A reader who types into a page from a note trusts its
author.

```json
{
  "bead": {"id": "yardr-822r", "title": "web: flows and beads, live", "body": "Child 3 of train …", "type": "task",
           "stage": "new", "status": "open", "priority": 2, "depot": "yardr", "labels": [], "group": "yardr-builders",
           "session": "vf0dsef5y990pzq0ybnh", "created_at": "…", "updated_at": "…", "revision": "…"},
  "eta": {"low": "2h", "high": "5h", "queue": "1h", "ahead": 3,
          "stages": [{"stage": "new", "group": "muse-builders", "median": "30m"},
                     {"stage": "review", "group": "muse-builders", "median": "20m"}],
          "unclocked": ["approved"], "samples": 42,
          "line": "eta usual 2h–5h (queue ~1h behind 3 beads for muse-builders; new ~30m; review ~20m; approved after your decision)"},
  "late": {"stage": "new", "clock": "waiting", "in_stage": "6h", "p90": "2h",
           "line": "late: waiting in new 6h, past the usual 2h (p90 entry-to-exit for difficulty:2 in muse-builders)"},
  "flow": {"name": "default", "source": "repo@0f415ee"},
  "base": "yard/yardr-e3rg",
  "train": {"id": "yardr-e3rg", "title": "Web view of the yard: live and read-only", "type": "train", "stage": "open", "status": "open"},
  "blockers": [],
  "deps": [{"from": "yardr-e3rg", "to": "yardr-822r", "kind": "parent", "created_at": "…"}],
  "stage_file": {"path": ".yardr/flows/default/new.md", "text": "A builder implements the bead here…"},
  "outcomes": [{"name": "done", "to": "review", "command": "yardr bead done yardr-822r"},
               {"name": "question", "to": "decide", "command": "yardr bead done yardr-822r --outcome question"}],
  "next": ["review", "decide", "backlog"],
  "notes": [{"bead": "yardr-822r", "author": "yardr-822r-new", "text": "…", "at": "…", "seq": 412}],
  "sessions": [{"id": "vf0dsef5y990pzq0ybnh", "bead": "yardr-822r", "group": "yardr-builders", "stage": "new",
                "runner": "herdr", "state": "running", "stopped": false, "started_at": "…"}],
  "history": [{"seq": 1188, "at": "…", "kind": "created", "actor": "yardmaster", "bead": "yardr-822r",
               "title": "web: flows and beads, live", "text": "created"},
              {"seq": 1290, "at": "…", "kind": "updated", "actor": "yardmaster", "bead": "yardr-822r",
               "title": "web: flows and beads, live", "text": "updated", "note": "priority 3 → 2 · body",
               "diff": "--- was\n+++ is\n@@ -1,1 +1,2 @@\n Child 3 of train …\n+Live over the stream.\n"}],
  "head": 1301
}
```

- `bead`, `deps`, `notes`, `sessions` and `stage_file` are the store's own
  records, as `yardr bead show --json`, `yardr prime --json` and `yardr
  session list --json` print them. `train`, `children` and `blockers` are
  cards, and so are `discovered_from` and `led_to`, present when the bead
  has such an edge (`bead create --discovered-from`).
- `eta` and `late` are the bead's estimate, absent when there is nothing
  to say ([Estimates](#estimates-the-eta-and-the-late-mark)); the page's
  cards carry their beads' too.
- `flow` is absent for a bead no flow governs: it may move to any stage.
  `terminal` names those of `next` that close the bead.
- `outcomes` name in `to` where reporting the outcome takes the bead now. Where
  a [round limit](flows.md#a-limit-on-rounds) is in play, `note` says which round
  the report would be (`round 3 of 3`) or that the rounds are used (`the 3
  rounds back to new are used`), and `rounds_lines` are the rows the page shows,
  one for each limited outcome whose stage has rounds counted. The bead's own
  `rounds` are in `bead`, as the store has them.
- `history` is every event of the bead the log still has, the oldest first,
  as `yardr bead history <id> --json` prints it: an entry of
  [the feed](#the-feed), none left out, and under an update that changed
  the body, `diff`: the body before and after as a unified diff by line. An
  update logged before events kept the previous values has no `diff`. The
  `note` of an ask, or of an answer to one, is in words, as the notes say
  it. The history starts where pruning left the log
  ([configuration.md](configuration.md#retention-keeping-yarddb-bounded)):
  nothing else keeps what a bead was.
- `warnings` say what could not be read (a broken flow, an ambiguous
  train); the rest of the page still stands.

**Live.** The page reads itself again at each event of the yard (the
shell's stream, with `format=seq`), so a note added on the command line
shows without a reload, and so does a blocker that closes or a child that
moves.

**Untrusted text.** A bead's title, body and notes and a stage file are
text someone, or some agent, wrote. Every page writes them as text through
`html/template`, in a `<pre class="text">` that keeps their lines; nothing
renders them as markdown or HTML, so a `<script>` in a note is shown, not
run. A body or a note wraps at the column's width. A stage file (`<pre
class="text file">`) is wrapped by hand already, so it keeps its lines as
written, in the small size, and scrolls sideways inside its block where
the column is narrower than they are; the page itself never does. `TestBeadEscapes` feeds one through the title, the body, a note, a
note's author and a stage file, on every page and in the card stream.

**A summary card's file, in JSON.** The file's page answers `PackFilePage`
from the same request, and `TestPackFilePages` reads every page of one card
in HTML and in JSON:

```json
{
  "bead": "yardr-822r", "ask": 7, "pack": "starter", "digest": "…",
  "n": 4, "of": 42, "kind": "file", "name": "flows/default.yaml", "action": "change",
  "old_sha256": "…", "new_sha256": "…", "bytes": 2090, "insertions": 1, "deletions": 1,
  "diff": "--- was\n+++ is\n@@ -1,2 +1,2 @@\n…", "text": "…",
  "card": "/beads/yardr-822r",
  "prev": "/beads/yardr-822r/asks/7/files/3", "next": "/beads/yardr-822r/asks/7/files/5"
}
```

`kind` is `file`, `declaration` or `command file`. `action` (create or
change) and `old_sha256` belong to a file, and `new_sha256` to a file and a
command file; `diff` to a changed one. `prev` and `next` are absent at the
ends. A refusal is `{"error": "…"}`, as on every page.

### Probing the sandbox origin again

What the header does depends on the browser, and a browser changes, so
the account of the sandbox origin is checked by hand, when a new Chrome
comes out and when the policy or the header changes.
`TestSandboxServesNoteBlobs` holds that the origin sends the header and
the view does not. What the header stops shows only in a Chrome 152 or
later, driven by a person who reads a sink's log, so the probe is a
manual check and no test.

The probe is a page server with a sink and a UDP socket, and four pages.
Its sources are `pageframe-probes.tar`, a file on note 21247 of the bead
yardr-9wxg in the yard that builds yardr, SHA-256
`47bbf00508d3e26b21072038c6a7942bf37900f47d37f90d9f1dc5ec7f294715`.
`yardr bead show yardr-9wxg` prints where that yard keeps it.

`collect.go` is the server and the sink. It listens on three free
loopback ports and prints them as `pages=`, `sink=` and `udp=`. The sink
logs each request it takes and counts the TCP connections it accepts;
`/log` lists both and `/reset` clears them. The UDP socket logs each
datagram and says whether it is STUN. The page server answers
`/pages/<file>?policy=page|scripted|none` under the policy named, and
adds `Connection-Allowlist` only when the query has `cal=<value>`, so one
page opens with and without the header in the same browser. Build it and
give it the two policies, read from the source and never retyped:

```sh
go build -o collect collect.go
./collect -dir pages \
  -page-policy "$(sed -n 's/^const pagePolicy = "\(.*\)"$/\1/p' internal/web/beads.go)" \
  -scripted-policy "$(sed -n 's/^const scriptedPolicy = "\(.*\)"$/\1/p' internal/web/beads.go)"
```

The pages are four fragments. Each has `__SINK__` and `__STUN__` to
replace with the addresses `collect` printed, and is then dressed in the
default frame:

```sh
go run dress.go packs/pageframe/frames/page.html <fragment> <title> > pages/<name>.html
```

- `script` tries every way out a script has: fetch, XHR, WebSocket,
  EventSource, a worker, a beacon, an image, a CSS `url()`, an iframe, a
  preconnect, storage, a cookie, WebRTC, `window.open` and a form submit.
- `static` asks for the same in markup alone, as a page that runs no
  script can.
- `nav` navigates the page to the sink with its words in the address.
- `rtc` opens one peer connection with a STUN server at the UDP socket
  and records its ICE events.

Open each page two ways. Through `collect`, at
`http://<pages>/pages/<name>.html?policy=scripted` with and without
`&cal=%28response-origin%29`, the header is the only difference, so this
opening is the control. Through the product, make an isolated yard with
`contrib/isolated-yard/isolated-yard bare`, attach the dressed pages to
a bead's note there, start `yardr web serve --addr 127.0.0.1:0` in it
and open each page's run link, so the response is the one a reader
gets. Read the page's `#out` text, which says what the script saw, and
then the sink's `/log`. The probes connect to loopback ports and open a
WebRTC socket, so run them in isolation.

Measured on 7 Nov 2026 in HeadlessChrome 157, with the sink on another
loopback port than the page:

| Page | Policy alone | With the header |
|---|---|---|
| `nav`, a script navigates away | the sink gets `GET /nav?leak=…` | Chrome's error page, nothing at the sink |
| a link the reader clicks | the sink gets the request | Chrome's error page, nothing at the sink |
| a page whose head holds `<meta http-equiv="refresh" content="1;url=http://<sink>/refresh">` | the sink gets the request | Chrome's error page, nothing at the sink |
| `rtc`, one peer connection | 2 host candidates, 6 STUN requests | no candidate, 1 STUN request |
| `script`, every way out | 2 TCP connections, 6 STUN requests | no connection, 2 STUN requests |

In both columns `script` found every way out closed but preconnect and
WebRTC, and no HTTP request reached the sink. `static` opened on the
view, under the page policy and no header, made 2 TCP connections with
its `preconnect` and asked for nothing else.

Not probed: Firefox, Safari and other Chrome versions; TURN with
credentials; whether a hostname in a STUN URL is looked up before the
block takes hold; the header behind a proxy, with `--pages-host`; and a
service worker, which the policy forbids anyway.

## Estimates: the ETA and the late mark

Every open bead with enough history behind it carries an estimate: its
ETA as a usual range, and a late mark when its stage has run past its
slow time. The bead's page shows the ETA sentence and the mark under
the header; a row of `/flows` and a bead's row, as `/beads` draws it,
carry the word `late` in text colour with no sign before it and the whole
line as its title; `/line` lists late beads
under the waits. `yardr bead show` and `yardr prime --bead` print
the same two lines, and `bead show --json` carries the same two
objects. The socket's `Bead` call carries them too, so footplate reads
what the view shows.

The ETA counts the queue wait plus each machine stage ahead, timed for
its primary group — the first group of the route that would take the
bead there, since the quota's choice is made at the claim and never
predicted. The low end sums the stretched claim-to-exit medians, the
high end the stretched p90s: a component-wise usual, never a promise.
What it leaves out it names: people's stages (`after your decision`),
stages below 10 durations (`too new to time`), the yard's cap (`behind
the yard's cap`), and wherever the walk down the flow's `done` outcomes
stops (`then …`, `unclocked after …`). Below the floor everywhere, and
with no machine stage ahead, both objects stay absent. The queue itself
is a slot simulation over the order the dispatcher claims in
([line.md](line.md#how-long-the-line-is-the-eta)).

The cells behind them are kept as stages end, per group, `difficulty:`
label and stage
([groups.md](groups.md#what-a-groups-beads-cost-the-estimate-cells)); a
yard from before them replays its retained log once at upgrade, and its
open stays start their clocks then: a waiting bead counts its stage age
from the upgrade, while a running bead's clock is its live session's
start.

Late is past the stage's slow time: waiting past the whole-stay p90, or
running past the claimed-run p90. Stalled means the agent stopped —
its first prompt idle past the stall limit; late means it takes long. A
bead can be either, both, or neither, and late tells no one: there is no
event for it, only the mark.

The objects, as `eta` and `late` on the bead's page, on the cards of
`/flows` and the rows of `/beads`, and on `/line`'s late rows (`late`
always set there, `eta` beside it when there is more to say):

```json
"eta": {"low": "2h", "high": "5h", "queue": "1h", "ahead": 3,
        "stages": [{"stage": "new", "group": "muse-builders", "median": "30m"},
                   {"stage": "review", "group": "muse-builders", "median": "20m"}],
        "unclocked": ["approved"], "samples": 42,
        "line": "eta usual 2h–5h (queue ~1h behind 3 beads for muse-builders; new ~30m; review ~20m; approved after your decision)"},
"late": {"stage": "new", "clock": "waiting", "in_stage": "6h", "p90": "2h",
         "line": "late: waiting in new 6h, past the usual 2h (p90 entry-to-exit for difficulty:2 in muse-builders)"}
```

- `low` and `high` are the range ends; `queue` with `ahead` the wait
  and the beads ahead of it, absent when the wait is zero or
  unnumbered.
- `stages` names each clocked machine stage with its primary group and
  stretched median; `unclocked` the stages named but not timed.
- `samples` is the smallest cell count behind the range.
- `late`'s `clock` is `waiting` or `running`, `in_stage` the age
  against the p90.
- `line` is the sentence as the bead's page and `bead show` print it.

## Talk

`/talk` and `/crew` are the sixth of the window's six stage kinds
(`data-kind="talk"`, [The stage kinds](#the-stage)): a conversation's head, the
letters by day and sender, and the composer fixed under them. On a view that
acts, `/talk` is its user's conversation
(for a browser that holds the view's cookie, [The token and the cookie](#the-token-and-the-cookie))
with a crew member or another user — the web's `yardr chat` for one party
at a time — with
the form that sends it mail as them. `?with=` names either; without it
the page opens on the yardmaster, else on the first member. `/crew`, Crew's
root page, opens the conversation `/talk` opens without `?with=`: it takes no
query, and its JSON is the crew's rows ([`/crew` as JSON](#pages)), where
`/talk`'s is the conversation. The crew and the other users are Crew's list
([What each list holds](#what-each-list-holds)), each row linking to its
conversation, the one in conversation open, with `unread mail` in rust where
the user has unread mail from it.

The conversation opens with its head: the party's name and, under it for a
crew member, its state in the words footplate lists crew members with, the
agent it runs (its runner, kind and model) and, for a running one, how long it
has been up, with the time it started in the uptime's title (`running since
Oct 8 09:14`). A person shows none of these, and neither does a member that
has left the crew. In a window 900 px and wider the head is for a screen reader
alone: Crew's list beside the stage names the party and, for a crew member,
says its state, so the letters start the page and the `h1` with the party's
name stays in the page's markup. A narrow window, where the list is a drawer,
shows the head. A conversation has no back link: the list's open row is the way
back to a thread.

The mail stands in the stage's column, 760 pixels at most. Each letter has its
time in a gutter at the left, then its words with their lines kept, the files
it carries, and `read` under the user's own where the other party acknowledged
it.

Letters are grouped as footplate groups them. The day stands centred
between two hairlines above the first letter of a day (Today, Yesterday, or
the weekday with the date) and above the first letter of a page. A letter
reads under the head above it, with no sender on view, when it has the
same sender as that letter, comes within five minutes of it and falls on
the same day; its sender stays with a screen reader. Every other letter names
its sender above its words, dimmed for the user's own. Only the letter's `from`
is the sender. The device it came through, the name it speaks as and its
addressee are part of the line the page names it by, but they start no group; a
letter whose line differs from the letter above names it all the same.

Days and times are the reader's. Each time is a `<time datetime>`; `yard.js`
shows it in the browser's zone and groups the whole pane by the browser's
days, across the newest letters and any older pages loaded above them.
Without scripts the page stands as the server grouped it, by the server's
zone, which is the reader's where the view runs on the reader's own
machine. An older page read on its own (`?before=`) groups only its own
letters, and its first opens the day.

A page the mail carries is named without a link, never drawn as an image:
no link here opens one. A file downloads from its link, `file <name>`.
A file the yard no longer holds is a line saying so, never a broken image;
so is a file the peer's yard did not take (`not taken: <why>`).
With no user the page says the view does not act; on a view that acts, for a
browser that holds no cookie, it says that and where the token URL comes from
(`yardr web open`, or the terminal the view started in); with no crew it says
`yardr crew add` makes the first member. Each notice stands under a head of its
own, the page's name.

The page reads as a messaging app: the stage does not scroll, the head, where
it is drawn, stays above the letters and the composer below while the letters
scroll between them, the newest in view on open with the form under it. The
form posts to
`/talk?with=<member>`
([Acting as a user](#acting-as-a-user)): mail sent, the page lands back on
the conversation with the new letter at the bottom; mail refused stays in
the form with the reason. A text over one mail's size is sent as numbered
mails, as `yardr mail` sends it. The newest 50 letters are live: each event of
the yard reads them again, so an answer shows without a reload. Past them
an `Older mail` link, at the top of the letters, reads the next 50 older,
following itself as it scrolls into view, a page at a time; without scripts it
is a plain link to the older page under `?before=`, a snapshot read
undisturbed, with `Newest` above the letters to come back.

The form is a composer: a framed box fixed under the mail, on the raised ground
with a hairline and the card radius, as wide as the mail. It
holds the label `Mail to <member> as <user>`, the line to write in, and the
Send button, the page's one filled button. Enter sends the mail and Shift+Enter
breaks the line, as in
footplate, so that a person who moves between the two never sends half a
thought with the key that breaks a line in the other; Ctrl+Enter and
Cmd+Enter, which sent before the keys moved, still send. A pasted line break
still breaks the line, and an Enter that confirms what an input method is
composing sends nothing. The hint beside Send names Enter and Shift+Enter:
`yard.js` puts it in from the words on the page, so without scripts the page
names no key. There Enter breaks the line, as a text field's does, and the
button sends. Mail refused says why in a red line above the composer, and the
words stay in its line; the form it brings back has the id the page had, which
a read of the page again leaves where it is (`hx-preserve`).

As JSON:

```json
{
  "as": "mckean",
  "with": "yardmaster",
  "with_status": "idle",
  "member": {"name": "yardmaster", "state": "running", "running": true, "enabled": true,
             "status": "idle", "since": "2026-10-08T03:38:02Z", "up": "5h 52m",
             "agent": "herdr · claude · opus", "kind": "claude", "model": "opus", "unread": 3},
  "crew": [
    {"name": "yardmaster", "unread": true},
    {"name": "scribe", "unread": false}
  ],
  "people": [
    {"name": "jo", "unread": false}
  ],
  "letters": [
    {"seq": 13, "at": "2026-10-08T09:30:00Z", "from": "mckean", "to": "yardmaster",
     "text": "Paint the shed.", "read": true, "own": true, "sender": "mckean",
     "day": "Thursday 8 Oct"},
    {"seq": 35, "at": "2026-10-08T09:30:00Z", "from": "yardmaster", "to": "mckean",
     "text": "It is painted.", "read": false, "own": false, "sender": "yardmaster"}
  ],
  "head": 35,
  "max_mail": 65536
}
```

`letters` are the socket's [`Conversation`](api.md#conversation) newest
page, each with `own` (whether the view's user wrote it) and `sender` (who
the page names for it) beside them, and `grouped` (it reads under the head
above it), `day` (the words of the day it opens) and `differs` (a grouped
letter's `sender` differs from the one above it) where they hold, by the
server's zone; and `more` beside them where older mail
was left out. `member` is the crew member in conversation as `/crew` has it,
whose agent and uptime the head shows; it is absent for a person. `error` and
`draft` stand only on a POST that sent nothing:
why, and the words back in the form. `max_mail` is how many bytes the form
takes. `needs_token` stands, true, where `as` is empty because the view acts
and this request holds no cookie.

### A delegated run's record

`/delegations/<id>` is Crew's page too, in the same stage kind: the
conversation's head (the yardmaster the record names, with its state where it
is still a crew member) and under it the day's separator and one letter from the
yardmaster, whose body is the record, a card with the ask card's frame. No
thread stands there and no composer; the yardmaster's row is open in Crew's
list, and that is the way back to the conversation. Where the member has left
the crew the head has no state line and no row is open. The record is the mail
the yardmaster sends the operator in its long form, so its time is the
letter's: the minute in the gutter, the day in the separator, and the seconds
that a record of today prints (`15:04:05`; another day's reads `Jan 2 15:04`)
in the time's title. The card is a section head, `Record <id>: <yardmaster> for
<user>`, then what the record holds in the order `yardr delegation show` prints
it, each a fact where it has one: the mail it was made on (its number and
sender, none of its words), what changed, the command that ran, and for a line
or connector import the state (`started (unfinished)`, `done` or `failed`), the line or connector and its
digest, where it came from and the digest that stood before it, what was
written and why it failed (in red), and the command that takes the run back. The
settings the run changed are a table of the setting, what it held before and
what it holds now, `(unset)` for one that stood unset or is cleared, and the
objects in a line or connector import are notes, each by kind and name with what the import does to
it, and for an updated one its diff and before-state as file blocks. It is a
snapshot, and an operator's alone, any operator's: anyone else gets the 404
error page.

## The stream

`GET /events` is the yard's event log as server-sent events: one per
event, in order, the event's `seq` as its `id`.

```sh
curl -N 'localhost:8791/events?format=json'            # from now on
curl -N 'localhost:8791/events?format=json&after=0'    # every retained event, then live
curl -N -H 'Last-Event-ID: 1255' localhost:8791/events # after 1255, as HTML fragments
```

**Where it starts.** After the seq in the `Last-Event-ID` header, else
after `?after=<seq>`, else from now. From there it carries every event
once, with no gap, as `yardr watch --after` does. A browser's
`EventSource` sends `Last-Event-ID` by itself when it reconnects, and the
header wins over the URL, which still says where the page first started.
So:

- stopping and starting `yardr web serve` under an open page loses and
  repeats nothing: the browser reconnects (the stream tells it to retry
  after half a second) and the new process goes on after the last event
  the page got, including what happened while none was up;
- a restart of the yardr server is ridden out inside the stream: the
  connection to the browser stays open, and the stream resubscribes after
  the last event it sent once the server is back.

**What it carries.** `?format=` chooses; the feed's entries without it.

- By default the `data` is the entry of [the feed](#the-feed) as an HTML
  fragment, the page's own markup (`templates/entry.html`) after the head of
  its hour, which the page drops where it repeats the one above it. The shell
  names the stream (`sse-connect="/events?after=<head>"`) and htmx puts
  each fragment on top of Home's feed ([Live pages](#live-pages)). An
  event the feed leaves out is sent as its `id` with no `data`: no message
  for the page, but its cursor passes it.
- With `?format=home` the `data` is the entry as above, but only for an
  event home's feed keeps; every other is sent as its `id` with no `data`,
  as an event the feed leaves out is. Home hangs its feed on it, and
  `/?all=1` on the unfiltered stream.
- With `?format=json`, or an `Accept` that prefers JSON, the `data` is the
  event as the visitor is told it, as `yardr watch --json` prints it
  (`{"seq", "id", "bead", "kind", "actor", "data", "at"}`), and no event
  the visitor is told is left out. `EventSource` cannot set `Accept`; the
  parameter is for it.
- With `?format=seq` the `data` is the event's seq and nothing else, for a
  page that reads itself again when something happens (`/beads`, a bead's
  page, the depot, group, route, peer, edge and quota lists). No event the
  visitor is told is left out.
- With `?format=card` every event is what `format=seq` sends, and an event
  of a bead first moves the bead's card on `/flows`, in two messages named
  after elements of the page, which listen for them (`sse-swap`): first
  `event: bead/<id>`, at which the card the page has takes itself out,
  then `event: at/<depot>/<type>/<stage>` (the section of that stage in the
  depot's flow for that bead type, the type empty for the depot's own flow;
  `off/<depot>` for a bead off the flow), whose `data` is the card as the
  bead is now. A bead that closed gets the first alone. Only the last
  message, the unnamed one with the seq, carries the `id`, so a browser cut
  off between them is sent the whole move again. A note changes no card
  and is sent as its seq alone. The names are the elements' ids, each part
  escaped as a URL path segment.

**Whose events.** Every format above tells each visitor their own events:
the request's user in JWT mode, the view's user with `--as`, nobody
otherwise. Mail goes to its parties alone, a setting's value for a told
setting alone, and every other event whole to an operator and held to its
kind's row otherwise. An event the visitor is told nothing of is sent as
its `id` with no `data`, as one the feed leaves out is.

```
id: 1254
data: {"seq":1254,"id":"1254","bead":"yardr-tzzc","kind":"advanced","actor":"yardr-refinery","data":{"from":"approved","to":"merged"},"at":"2026-10-03T23:40:12.129659Z"}
```

```
event: bead/yardr-822r
data: left

event: at/yardr//review
data: <article class="card arrived" id="bead/yardr-822r" sse-swap="bead/yardr-822r" hx-swap="delete">
data: …

id: 1302
data: 1302
```

**Clients.** Each stream has its own subscription to the yard, so one
client never waits on another. A write to a client waits 10 seconds at
most: one that takes nothing for that long is dropped, and reconnects
where it stopped if it still lives. A quiet stream gets a comment line
every 20 seconds, which finds a client that went away without closing.

**How many.** The open streams are limited, since each holds a
subscription of the yard, and the count is of connections, not users:

| | limit | past it |
|---|---|---|
| one address off loopback | 16 | `429 Too Many Requests` |
| all addresses off loopback together | 128 | `503 Service Unavailable` |
| loopback (127.0.0.0/8 and ::1, one client) | 128, counted apart | `503 Service Unavailable` |

- Both answers carry `Retry-After: 5` and one line of text that says which
  limit it was; nothing of the yard is read for them. An address at its own
  limit is told that (429) even when the total is reached too.
- A stream that ends frees its place at once.
- Loopback is counted apart, so no number of machines on the network
  (`--unsafe`) takes a stream from a page on this machine, and loopback has
  no limit per address: it is one. That is also what every client is
  behind an ssh forward or a proxy on this machine, whose
  `X-Forwarded-For` is not read, since whoever asks writes it.
- An IPv4 address is counted as itself, whatever the port; an IPv6 address
  as its /64, of which one machine has every address.
- Only streams are limited, not pages: a page whose stream is refused is
  served and stands still. htmx's extension asks again by itself, after
  half a second and then twice as long each time up to 64 seconds, and the
  page is live again once a place is free (the next paragraph says what
  then repeats).
- The numbers are constants (`streamMax`, `streamPerAddr` in
  `internal/web/events.go`), not flags. A browser opens six connections to
  a host over all its tabs, so 16 is out of one person's reach, and it
  takes eight addresses to fill 128.

One case repeats entries in the page: htmx's extension opens a new
`EventSource` itself, with the page's first URL and no `Last-Event-ID`,
when the browser gives the old one up, which a browser does when a
reconnect is answered with anything but a stream (another program on the
port, for one). The entries since the page was loaded then come again.
Reload the page.

## Published pages

`/pages` lists published pages (`yardr page publish`) newest first, and `/pages/<id>` shows one page's current files (images inline, HTML pages opened inert on the view and runnable on the local sandbox origin, other files as downloads), its version list with every version openable, its `page_from` link to the bead that published it, its comments and a comment box (`POST /pages/<id>`). Both answer JSON under `Accept: application/json`. Run links are offered only from `/pages/<id>` on the yard's machine.

At the boundary (the web view and device calls) a published page is private to its originator by default. A user holds a reading leg when they are the page's originator (an empty originator reads as the yard's `operator` setting), when they are an operator, or when the page carries `page:shared` and they are a named user of the yard. A view with no acting user holds no leg and lists or serves no published pages. An unknown or forbidden id answers as missing on `/pages/<id>` and `/beads/<id>`, page-only blobs answer missing on `/blobs/<hash>` and `/blobs/note/<seq>/<n>`, pointer notes pointing to an unreadable or erased page are omitted on `/beads/<id>`, and `/events` and home's feed drop events for unreadable pages, their pointer notes and erased-page tombstones before sending or building entries. Over the edge link or through the hosted router, a device is served as on the yard's own machine: `Pages`, `Bead`, the blob routes and `/user/events` answer by the same reading leg. Page scripts never run on a device. Inside the yard, socket reads remain unchanged.

Published pages are dressed when published (`--page`), with no serve-time dressing or policy changes: they open inert under `pagePolicy` on the view and run under `scriptedPolicy` on the local sandbox origin, exactly as a note's page does. As with a note's page, running a page on the sandbox origin is trusting its author: the sandbox withholds the yard's cookies, storage and API and blocks fetches, frames, workers, forms and popups, but top-level self-navigation and WebRTC connections are not contained by the browser.

A published page has an address of its own at the [edge](edge.md#previews-through-the-edge) too. The yard keeps a preview row of kind `page` for each one (`yardr preview list`), made when the page is published, or when the server starts for a page published before pages had one, and dropped when the page is erased (`yardr page delete`). The row runs nothing: it takes none of the places an app preview takes, is never stopped for being idle or old, and `yardr preview stop` refuses it. The edge gives it a host, as for any preview, and lets in the account that owns the yard alone. The edge sends the yard no identity, so the yard asks for no reading leg there.

On that host `/` is the current version's page and `/v/<n>/` is version `<n>`'s, numbered as `/pages/<id>` numbers them. A version's page is the first of its files that is a page; a version without one, and every other path, is a 404. A version's other files stay on the view. A page runs there as it does on the sandbox origin, under `scriptedPolicy` with `Connection-Allowlist: (response-origin)`, `Referrer-Policy: no-referrer` and `nosniff`, and every answer also says `Cache-Control: no-store` and `X-Robots-Tag: noindex`.

## Health

`/health` is the yard's liveness facts for a monitor, a proxy or
footplate: the server's build and start time, whether the daemon holds
its lock, on which build, and when it last completed a pass, and the
view's own build (and `view.as`, the fixed user `--as` started the view
as, omitted in JWT mode or without `--as`). It is a machine route: JSON to every client, with no
template and no place in the window.

```sh
curl -s http://127.0.0.1:8791/health
```

```json
{
  "status": "ok",
  "server": {"build": "1904417", "since": "2026-10-14T09:02:11Z"},
  "daemon": {"running": true, "build": "1904417", "last_pass": "2026-10-14T09:01:44Z"},
  "view": {"build": "1904417"}
}
```

It answers 200 whenever the view serves it. `status` is `ok` when the
yard is whole — the server answers, the daemon holds its lock, its
build is on record and it stamped a pass — and `degraded` otherwise: a
proxy keeps routing to a view that answers, even over a yard whose
daemon is down, and the JSON says whether the yard is whole. A part
with nothing on record is left out, not guessed at: a daemon from
before its starts were recorded has no `build`, one that never stamped
a pass has no `last_pass`. Only a yard it cannot read at all fails,
with a 500 through the error path. Nothing it says is a secret, and it
is served to the same audience as the rest of the view; the store's
head sequence is deliberately not among it.

## Telemetry

`/telemetry` is the yard's opt-in telemetry switch for a browser: off
unless turned on, and turning on only on an explicit click. It is a sheet,
the fourth stage kind (`data-kind="table"`): every reader gets the consent
words the switch is
turned on under as its lede — the five questions the batch answers and where it
goes, the id-only profile, the pseudonymous sentence — while the
switch itself, the install id and the next payload are the operator's
alone: with the switch off the operator gets the words with the switch as a
setting row (its state, `Nothing is sent.` and the button that turns it on),
and with it on the row's state and the day it was turned on, the id and the
next request as facts, the next batch as a file block (or why there is none),
how to have the data deleted, and the button that turns it off. Anyone
else is shown the words and `Telemetry is the operator's to see and set`, with
no switch, no id and no control, and Settings' list has no row for them. The
page is not live: the
switch moves rarely, and a write answered lands on the page, a write the store
refused as a red line under its head. Where the
batch goes reads without its scheme, since a page names no host but the
yard's.

```sh
curl -s -H 'Accept: application/json' http://127.0.0.1:8791/telemetry
```

```json
{
  "as": "jo",
  "operator": true,
  "telemetry": "on",
  "questions": "When on, the daemon sends one batch a day to eu.i.posthog.com/batch/ answering five questions: …",
  "profile": "The batch carries the yard's random install id as PostHog's distinct_id, and …",
  "id_sentence": "This id is pseudonymous, not anonymous: …",
  "install_id": "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
  "since": "2026-10-08",
  "sending_day": "2026-10-08",
  "payload": "{\n  \"api_key\": \"phc_…\",\n  \"batch\": [\n    …\n  ]\n}",
  "deletion": "To have this yard's data deleted, send the project this install id.",
  "head": 175
}
```

`operator` says whether the request acts as an operator of the yard;
`telemetry`, `install_id`, `since`, `sending_day`, `source_days`,
`payload`, `no_batch` and `deletion` ride only then, the id and what
follows it only with the switch on, and `payload` only with a batch to
send (`no_batch` carries the reason in words where none follows).
`payload` is the exact next request as indented JSON, as `show` renders
it. `head` is the yard's newest seq from before the preview was read.

## The window

The view is one window at every width: a **rail** of four modes, the **list** of what stands in the open mode, and the **stage**, which holds the page. A page's address says which mode it stands in, not the link it was reached by: a bead opened from a flow's list shows Decide's list, with the bead's row open if it stands in one. Every address answers all three, the rail with its badges, the mode's list with the open row marked `aria-current="page"`, and the stage, so a pasted link, a reload and a first visit look as a click does. The list is in every page's HTML and is never fetched by script.

| tile | opens | what the mode is |
|---|---|---|
| Decide | `/` | what waits for the person, what runs, what happened |
| Lines | `/flows` | the yard's depots and flows, and every list of beads, sessions and previews |
| Crew | `/crew` | the crew and the people to talk with, the conversation, and the records of the runs the yardmaster made for the operator |
| Settings | `/config` | the yard's configuration, one page for each table |

The yard's chip, its name's first two letters, heads the rail and opens `/`; Settings stands at the rail's foot. Decide's tile carries the count of what waits for the person, the same number the list's head says (`1 waits for you`, `N wait for you`), and Crew's the person's unread letters, the inbox's aggregate, `9+` past nine, with `N unread letters` in its title. Lines and Settings carry none, and no badge stands at zero. An error page keeps the shell bare: the rail with no open tile and no badge, the list's head alone, and the sentence on the stage. Its stream is none.

### What opens which row

| address | mode | the row it opens |
|---|---|---|
| `/`, `/line` | Decide | none (the overview, [The overview](#the-overview)) |
| `/beads/<id>`, its file pages | Decide | the bead's first row of the list, where it stands in one |
| `/flows`, `/depots`, `/beads`, `/sessions`, `/previews`, `/pages`, `/pages/<id>`, `/deps` | Lines | the place's own row (`Pages` for `/pages/<id>`) |
| `/depots/<name>` | Lines | the depot's section, whose title is a link |
| `/depots/<name>/<flow>` | Lines | the flow's row |
| `/crew`, `/talk` | Crew | the conversation `/talk` opens: `?with=`, else the yardmaster's, else the first member's; none on a view that acts as no one |
| `/delegations` | Crew | none: the records are no one member's |
| `/delegations/<id>` | Crew | the row of the member the record names; none once the member has left the crew |
| `/config`, `/groups`, `/routes`, `/people`, `/peers`, `/limits`, `/telemetry` | Settings | the page's own row |
| `/pairing` and its requests | none: the bare shell | none |

### What each list holds

- **Decide**: `Waits for you` (everything something stops, held, given up, blocked or stranded, every open ask that names no default, and the parked beads past their flow's first stage that the reader has not answered, as [the line](#the-line) counts them; its count is the head's and the badge's), `Will take their default` (the open asks that name a default and a time, in the order the yard takes them: each row has the question, the bead and its title, `takes 2 · After Friday`, and its time at its end, as the card says it, and no dot), `Taken by default` (the asks the yard took in the last three days, newest first: the same, `took 2 · After Friday`, and how long ago at its end; a group with no row is left out, and neither is in the head's count), `Put aside` (folded: the asks the reader put aside that have not come back, the one that comes back first first, each row with the question, the bead and its title, `asked by <who>`, and when it comes back at its end, opening the card's own page, where it is answered early; no dot, and not in the head's count), `Parked` (folded: the beads parked where they start, and those the reader answered), `Running` (the sessions an agent or a command runs, the oldest first, with `waits on your answer` where the bead's ask waits, and the late line on `/` and `/line`) and `Depots` (each with its flows and their counts, and a rust dot where an ask waits). `/line` adds `Late` after Running, which home leaves out and the subline's `N late` is the way in to. A wait row has three lines: an ask by its question, the bead and its title, and who asked; a fault by the bead's title, the fault in red and the note that came with it, a fault that is also asked standing once with the question where the note would; a parked bead by its title, its id and stage, and the reason. The age ends the row, in rust for an ask.
- **Lines**: its head says how many depots and open beads, and under it the open count per stage; then the seven places no depot or flow opens (`Flows`, `Depots`, `Beads`, `Sessions`, `Previews`, `Pages`, `Deps`), then every depot as a section that opens its page, its flows as rows with their open beads per stage or `none open`, and a rust dot where an ask waits in the flow.
- **Crew**: `Crew`, each member with its agent, its state (`working`, `idle` or `blocked` with how long it has been up, `stopped` or `failed`, then `disabled`, `restart asked` with its reason and its own unread count) and `unread mail` in rust where the viewer has mail from it; and `People`, the other users, where the view acts. Only a page that stands in Crew reads the crew and the users for it.
- **Settings**: the pages by name, each with its blurb and its count at its end: the groups, the routes, the people (every user), the peers, the entries Limits draws, and Telemetry's switch (`on` or `off`). The pages are Config, Groups, Routes, People, Peers and Telemetry for the operator, Limits, and on a view behind an auth gateway Pair device; Config and Pair device carry no count, and a count of none is left out. Depots and Deps are Lines' rows.

The list is built from what the shell has read for the page already, the overview, the line and the acting user's inbox, once each, so a page costs no read for it, but Crew's, which reads the crew and the users, and Settings', which reads the groups, the routes, the users, the peers, the sources, what the yard burns and the settings for its counts. None of those reads runs a command: Limits' count is the entries the page draws, worked out without asking a provider or a source. It is `internal/web/list.go`; the rail and the mode of an address are `rail.go`, and both are drawn by `templates/shell.html`.

### The stage

`<main id="stage">` holds the phone's top bar, the page's leaf where it is live, the page's heading and the page's own content (a page of a stage kind, `Page.Kind`, draws its own head in place of the shell's heading): one column of 760 px at most, centred, with a 24 px gutter, and it starts 44 px down. The list and the stage scroll apart, each inside itself; the document does not. On load the list scrolls the open row to its middle, as far as its ends allow, in a browser that has `scroll-initial-target`, and opens at its top in one that has not. The stage of a conversation, which has a composer, fills the window instead and does not scroll: its letters do, between the head and the composer ([Talk](#talk)). Wide text that must not wrap (a stage file, `.wv-file`) scrolls sideways inside its block, and so does a table inside its own.

A page draws itself as one of six stage kinds, which its article names in `data-kind` and its template draws once:

| kind | `data-kind` | pages |
|---|---|---|
| 1 overview | `overview` | `/`, `/line` ([The overview](#the-overview)) |
| 2 one bead | `bead` | `/beads/<id>`, `/pages/<id>`, and a bead's line file page as the record form ([One bead](#one-bead), [Published pages](#published-pages)) |
| 3 list page | `list` | `/beads`, `/sessions`, `/previews`, `/pages`, `/deps` ([List pages](#list-pages)) |
| 4 table | `table` | `/depots`, `/groups`, `/routes`, `/people`, `/peers`, `/limits` and `/delegations` as tables; `/config` and `/telemetry` as sheets, a lede, setting rows and a table or a file block |
| 5 flow list | `flow` | `/flows`, `/depots/<name>`, `/depots/<name>/<flow>` ([Flows](#flows)) |
| 6 talk | `talk` | `/crew`, `/talk`, `/delegations/<id>` ([Talk](#talk)) |

A page in no row of the map (an error, `Not built yet`, the pairing pages) has no kind: the shell draws its heading over it, in the bare shell: the rail without counts, the list's head alone and no stream. A table is a list read across: one hairline a row, its header in quiet words, and it scrolls sideways inside its own block where it must. A sheet's setting row is the name of a setting, one line of what it does, its state and its button.

### Swaps

Nothing needs script to be read or used: every tile, row and link is a plain link that loads a whole page, a fold is a `<details>`, the drawer is `:target`, and the answer row is a form. htmx makes the same click cheaper, by the contract the shell carries:

```html
<div class="wv-shell" hx-ext="sse" sse-connect="/events?after=<head>&format=<stream>"
     hx-boost="true" hx-push-url="true" hx-target="#stage" hx-select="#stage > *"
     hx-select-oob="#rail:outerHTML,#drawer:outerHTML,#list-head:innerHTML,#list-rows:innerHTML"
     hx-swap="innerHTML scroll:top">
```

- A link inside the shell swaps `#stage` with the new page's and, out of band, the rail (its badges), the drawer's marker and the list's head and rows. The list element stays, so its scroll stays; the open row moves, the address is pushed and the title follows, and the stage scrolls to its top (`scroll:top`), as a page loaded plainly starts there. A link that leaves the view (a note's blob, a page's run address, a preview's address) says `hx-boost="false"`.
- A block whose links all leave the mode carries `hx-select-oob="#rail:outerHTML,#drawer:outerHTML,#list:outerHTML"`, which swaps the whole list, so the new mode's list starts at its top: the rail, Decide's depot rows, and the rows of a list page that open a bead's page (the block of rows, not the chips above them, whose links stay in Lines).
- The server sends the same whole page to an htmx request as to a plain one, a history restore's included, and `hx-select` picks the stage: there are no partial templates.
- The stream's `format` is the page's own (`Page.stream`): `home` on `/`, `card` on `/flows`, `seq` on most of the rest; an error page opens none. What swaps the fragments the stream sends into itself (home's feed, `/flows`' sections and cards) says `hx-target="this"`: the shell's target is the stage, which it would inherit otherwise, and a card told to delete itself would delete the stage.
- **One read per event.** A live page holds one childless element, its leaf, which reads the page's own address again at every event of the stream and puts the stage, the rail and the list's head and rows in place, with no marker, so a read keeps the list's scroll and an open drawer. It is childless because htmx's attributes inherit: on the page's root they would reach every link in it and stop them pushing an address.

  ```html
  <i class="wv-live" hidden hx-get="<this page's address>" hx-trigger="sse:message" hx-push-url="false"
     hx-swap="innerHTML ignoreTitle:true" hx-select-oob="#rail:outerHTML,#list-head:innerHTML,#list-rows:innerHTML"></i>
  ```

  A snapshot page has none: a depot, a flow's list, a line file, `/config`, `/delegations`, `/delegations/<id>`, `/telemetry`, an older page of the feed or the talk page. Two pages follow the yard in fragments instead. `/` takes each kept event's entry on top of its feed, and its overview stays a snapshot, so its leaf says `hx-swap="none ignoreTitle:true"` and refreshes the rail and the list alone. It takes no title from the response, so that a late read does not set the title of the page the person moved to. `/flows` moves a card out of the stage it left and into the one it entered (`format=card`) and has no leaf.
- A form on the page it posts for posts to its own action with `hx-post` and `hx-push-url="false"` and puts the page's answer in the stage. The composer's form has an id that names the conversation and the newest letter the user wrote, and `hx-preserve="true"`, so a read of the page again leaves what is typed, while the form a send brings and another conversation's are new and start empty. A card's words field (`words-<bead>-<ask>`) and its options' list (`options-<bead>-<ask>`, so the option a person chose stays chosen, and `yard.js` sets the answer button's words from it again after the swap) are kept the same way, and not the form around them: its revision is the bead's as of the read, and a form kept past the next event would post a stale one, refused again at every retry. The overview's card posts without `hx-post`: boosted by the shell, it loads the bead it lands on and pushes that address, where on the bead's own page it answers in place.
- The two infinite-scroll links, older mail and an older page of the feed, push no address and swap no rail (`hx-push-url="false"`, `hx-select-oob="unset"`).
- A click that the server answers with an error page is loaded as a link without script is, by `yard.js`: htmx swaps no 4xx or 5xx, so the click would do nothing.

### The phone

Under 900 px the stage is the page and the list is a drawer. The drawer comes from the left over a scrim, 340 px wide or 88% of the window. The stage's top bar holds the yard's chip, the mode's name and its count and a `List` link that opens it (`#drawer`, no script: a marker element beside the list becomes the `:target`, and `:has()` opens the list); choosing a row, the scrim or `Close` shuts it. A navigation swaps in a new marker, which is not the target, so the drawer shuts, and a live read leaves the marker alone. The rail is a bar of four tiles at the foot, the same links, and there is no More. Targets are 48 px: tiles, rows, fields, buttons, chips, the back link. Type steps up to the phone's (the page's title 22/28, a row's head 16/22).

## Look

The dusk palette, square corners, Plex faces. The tokens are custom properties
at the top of `internal/web/assets/yard.css`, the one stylesheet. Use them;
add none without need, and never write a colour, a face or a column width
anywhere else.

| token | value | for |
|---|---|---|
| `--ground` | `#161718` | the page |
| `--panel` | `#1c1d1f` | panels, the list |
| `--hairline` | `#27282b` | rules between entries, panel borders |
| `--hairline-strong` | `#333538` | a rule that must show on a panel |
| `--ink` | `#e9e9ea` | text |
| `--dim` | `#abadb0` | secondary text |
| `--faint` | `#808286` | labels, what is done |
| `--accent` | `#d3602f` | the one accent: the current page, a link in use, focus |
| `--accent-hover` | `#e2794a` | the accent's hover |
| `--shade` | `rgba(16, 17, 18, 0.45)` from `--dusk-950` | the scrim that dims the page under the phone's drawer |
| `--link` | `#7aa2f7` | links, and the depot page's transit counts |
| `--surface-sunken`, `--surface-hover`, `--surface-pressed`, `--border-hover` | `#101112`, `#232426`, `#2a2b2e`, `#46484c` | the design system's names, for the rail, the pointer's row, the open row and tile, and a control's hover |
| `--text-accent` | `#e2794a` (light: `#8f3c19`) | rust as text, where `--accent` fills a mark |
| `--chip`, `--chip-ink`, `--badge-ink` | rust 400 with the ground's ink (light: rust 600 with white) | the yard's chip, and the letters of a badge |
| `--pill`, `--pill-hover`, `--on-accent` | rust 600 and its hover, with white | the tile's badge fill and the one filled button, Send |
| `--running` | `#4cc38a` | status: running only |
| `--held` | `#e5675a` | status: blocked or held, and errors |
| `--mono` | | | the main face: `"IBM Plex Mono", ui-monospace, SFMono-Regular, Menlo, monospace` |
| `--sans` | | | human words — the overview's answer, reasons and titles — and longer prose: `"IBM Plex Sans", system-ui, sans-serif` |
| `--text`, `--small`, `--large` | | | 14px, 11px (labels), 20px (names and figures) |
| `--wv-answer`, `--wv-title` | | | the stage's two large roles: the overview's answer, 600 32/38px (26/32 on a phone), and a page's title, 600 26/32px (22/28) |
| `--gap` | | | 16px, the one spacing unit |
| `--label-spacing` | | | 0.14em, for uppercase labels |
| `--wv-rail`, `--wv-list`, `--wv-measure`, `--wv-bar` | | | the window's measures: 64px, 340px, 760px and 64px (the phone's bar) |
| `--radius-sm`, `--radius-md`, `--radius-lg`, `--radius-full` | | | the design system's corners, 4, 6, 8px and a circle |

The view is dark by default, with the design system's light theme for a
visitor whose system asks for light (`prefers-color-scheme`). Its colours
are the yardr design system's (dusk surfaces, one rust accent, green only
for running); each token in the stylesheet names the design token it came
from. The faces are the reader's own: none is downloaded, so a machine
without IBM Plex Sans or Plex Mono shows its system sans and monospace.

Rules the stylesheet holds to, and a test checks the second:

- Labels and table headers are in the plain face, in quiet words, never in
  capitals; values stand beside them.
- Weight: one large line per screen (`.wv-answer` on the overview,
  `--wv-answer`); human words (titles, reasons, the answer) in `--sans`, machine words
  (ids, counts, times, stages) monospace; every row and feed line one
  line, ending in an ellipsis.
- Corners are square in the pages' bodies (`border-radius: 0`). The
  window's parts, `.wv-*`, take the design system's: 4, 6, 8px and full, by
  token, and a circle for a dot (`.wv-dot`, with `--wait`, `--run`,
  `--idle` or `--fault`); the Beads filters' chips are pills.
- Words come from the yard: line, landed, held, waits for you.

The overview's parts are the stage kind's own (`wv-page`, `.wv-answer` with
`.wv-answer__sub`, `.wv-block` and `.wv-sh`, `.wv-feed` with `.wv-hour` and
`.wv-entry`, and the ask card's `.wv-ask*`, `.wv-opt*`, `.wv-field` and
`.wv-btn`, whose `--primary` is the one filled button, the card's answer), in the
design system's names for the roles, and the kit's measures.
A bead's page adds the stage head (`.wv-head`, `.wv-back`, `.wv-title`,
`.wv-meta`, the route's `.wv-route` with `.wv-stop` and its `--past` and `--now`,
`.wv-eta` and `.wv-callout`), the notes (`.wv-notes`, `.wv-note`), the body's
`.wv-prose`, the folds (`.wv-fold` with `__label`, `__value` and `__body`), `.wv-facts`,
`.wv-table`, the bead's rows (`.wv-srow`, the `srow` template) and the line file
pager (`.wv-pager`). The list pages add the chips (`.wv-chips` with its `.wv-chips__label`,
and `.wv-pill` with its `.wv-num` counts) and the edges under a blocked bead's row
(`.wv-waits`, with `.wv-waits__title`); a preview's buttons are the ask card's row
(`.wv-ask__row`) of `.wv-btn`, and its facts and log are a fold. The flow lists add the
groups (`.wv-group`, with `__head`, `__count`, `__note` and `__who`, and `--fold` and
`--off` for a stage `/flows` folds and the beads off the flow), `.wv-more` (`Show N
more`), a closed row's check (`.wv-check`, with `.wv-srow--quiet`), the depot's counts
(`.wv-counts`) and its stage strip (`.wv-strip`, with `.wv-strip__cell` and its `--open`,
`--ask` and `--merged`). The settings tables add the fold under a table's row
(`.wv-table__fold`, a group's config) and the sheet's parts: the lede (`.wv-lede`),
the setting row (`.wv-setting`, with `__text`, `__name` and `__help`), the state in
words (`.wv-state`, with `--on`) and a window's meter (`.wv-meter`). The talk pages add the
conversation (`.wv-talk`), its letters (`.wv-letters`, `.wv-day`, `.wv-letter` with
`__at`, `__who` and `__body` and `--own`, `.wv-read`, and `.wv-vh` for the sender a
grouped letter names to a screen reader alone), the composer (`.wv-compose` with
`__row`, `.wv-hint` and `.wv-btn--primary`) and a delegated run's record (`.wv-record`
with `__label`).

Classes the pages in no stage kind build from: `.item` (one entry of a page, with a
hairline under it), `.error`, `.faint`, `.held` and `.opens` (a summary card's sentence
that opens the text it names).

## Adding a page

A page is one template and one handler, in `internal/web`. It stands in the
window (`rail.go`, `list.go`) by its address.

1. **The data.** A struct with `json` tags: it is the page's JSON, so name
   its fields for a client, not for the template.
2. **The template**, `templates/<name>.html`, defining `content`:

   ```html
   {{define "content"}}
   {{range .Data.Beads}}<article class="item">…</article>{{end}}
   {{end}}
   ```

   It is rendered inside the shell with `.Data` (your struct), `.Title` and
   `.Yard`. Every file in `templates/` is picked up; no list to edit.
   Every address the template writes goes through `at`, a literal path or
   one the data holds: `href="{{at "/beads/"}}{{.ID}}"`, `href="{{at
   .Href}}"`, `src="{{at (asset "yard.css")}}"`, with any query after it
   (`{{at "/talk"}}?with=…`), so it stands under the base path the edge
   names ([Under a base path](#under-a-base-path-x-forwarded-prefix)). The
   data keeps the view's own paths, and a handler's redirect is
   `redirect(w, r, path)`.
3. **The handler** builds the data once and ends in `respond`, which picks
   JSON or HTML. It never looks at `Accept` itself, and hands an error to
   `fail` (404 for `store.ErrNotFound`, 500 otherwise):

   ```go
   func (s *Server) handleBeads(w http.ResponseWriter, r *http.Request) {
       beads, err := s.st.ListBeads(r.Context(), store.BeadFilter{})
       if err != nil {
           s.fail(w, r, err)
           return
       }
       s.respond(w, r, Page{Template: "beads", Title: "Beads", Data: Beads{Beads: beads}})
   }
   ```

   The window places the page by its address: `modeFor` (`rail.go`) says
   which tile stands open, and the mode's list in `list.go` says which row
   the page opens, by its path (a page with a place of its own, as the
   depot's and the flow's, sets `depot` and `flow` on its `Page`). A new
   address with no row of its own takes one in its mode's list.

   A live page reads the yard's head before its data and gives it to the
   page (`head`; `respond` reads one itself only for a page that gives
   none) and says it is live (`live: liveStage`): the shell then carries
   its leaf, which reads the page's own address again on every event
   ([Swaps](#swaps)). The template's own elements carry no `hx-get` or
   `hx-trigger` of their own, which would inherit the shell's target.
4. **The route**, in `routes` (`server.go`), with its method:
   `s.mux.HandleFunc("GET /beads", s.handleBeads)`. For a page the window
   already links to, take its name out of `unbuilt`.
5. **Tests** in `web_test.go`, with `httptest`: the JSON and the HTML of the
   same request. `TestNoOtherHost` walks every link from Home, so a new
   page is checked for other hosts and inline styles once the window or a
   page links to it; add the page to those the walk must reach.
   `TestEveryPageIsTheWholeShell`, `TestOneLiveLeaf` and
   `TestHtmxRequestGetsTheWholePage` (`window_test.go`) hold a page to the
   window: add its row to each.
6. **This file**: the row in Pages (`TestWebPagesListEveryRoute` fails
   while a GET route has none), and the JSON's shape.

A template that is a part of a page and no page (`shell`, `entry`,
`card`) is named in `partial` (`server.go`), and every page is parsed with
it.

A page that must follow the yard has two ways, both htmx's and neither a
script of its own, and both on the shell's one stream: a page never opens
a second. One that can simply be read again has a leaf, as `/beads` does
(`live: liveStage` on its `Page`); `stream: "seq"` keeps the stream to the
seqs. One where a single thing moves has the stream carry that
thing, as the feed and `/flows` (`stream: "card"`) do. Either way the
handler reads the head before the data and gives it to the `Page`, so
nothing between the page and the stream is lost.

A page adds no script and no stylesheet. If it needs a new class, it goes
in `yard.css` and uses the tokens.
