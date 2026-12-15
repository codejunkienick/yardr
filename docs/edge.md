# The edge: webhooks with no open port

The edge is the service at `https://my.yardr.dev` that stands in front of
yards. A yard that is connected to it takes its webhooks through it: GitHub,
Linear, Slack and the rest post to
`https://my.yardr.dev/hooks/<account>/<yard>/<hook>`, and the edge hands each
delivery to the yard connected under that account and name. The
yard dials out, so a laptop on any network, with no open port and no tunnel of
its own, is reachable for webhooks and for its devices' calls. What the edge
hands over of a delivery is the sender's raw body and headers, and the yard
verifies every delivery itself, with secrets only it holds. Today the edge
carries webhooks, the calls of peers and devices, the web view
([below](#the-web-view-of-a-connected-yard)), and the previews of the yards it
serves them for ([below](#previews-through-the-edge)).

```sh
yardr edge connect https://my.yardr.dev   # fetch the edge's key, show it, enrol by a code
yardr edge status                          # what this yard is connected to, how its link is, and its MCP address
yardr edge disconnect                      # leave the edge, and put back the hook address from before
```

A connected yard is a yard you run on your own machine that keeps one link
open to the edge. A hosted yard is a yard the service runs for you
([below](#hosted-and-connected)). Both take webhooks at the same URLs.
Connecting needs a verified account, not the invite: an account the invite
list does not name may connect its own yard, up to the account cap below,
and gets no hosted yard, which still needs the invite list. People who have
no yard of their own
read the same on the edge's public notice,
`https://my.yardr.dev/edge/notice`, which needs no sign-in.

## Connecting a yard

Only the operator connects a yard, and a yard connects to one edge at a time.

```text
$ yardr edge connect https://my.yardr.dev --as airy
The edge's key: ed25519:9bR…T1  (fetched over HTTPS from my.yardr.dev; compare it with https://yardr.dev/edge)
This yard's key: ed25519:Hk3…q9
Open https://my.yardr.dev/connect and enter the code  WQ4F-7K2M
Waiting for you to approve this yard there. Ctrl+C stops, and writes nothing.
… approved by you@example.net as mckean/airy
Connected: webhooks reach this yard at https://my.yardr.dev/hooks/mckean/airy/<hook>
hook_public_url set to https://my.yardr.dev/hooks/mckean/airy
The server opens the link to the edge now: yardr edge status says when it is up.
```

`yardr edge status` also prints the address an MCP client takes for this yard,
`<edge>/mcp/<handle>/<yard>`. An agent on a person's own machine that connects
there can take a piece of work waiting for that person in a stage worked by
hand, push its branch and show them the question that ends it
([groups.md](groups.md#work-taken-to-another-machine)).

**The first step is trust.** The yard has no edge key yet, so the command
fetches it over HTTPS, with the system's certificate checks, before anything
is signed, and prints it. Whoever holds a valid certificate for the address at
that moment is taken for the edge. A plain `http` address is refused except
on this machine, for a stand-in. After that moment the pin holds on its own:
a different certificate, a different machine behind the name, or a different
key served later moves nothing, and the link refuses an edge that cannot sign
with the pinned key. It is trust on first use, as `ssh` does with a host
key, with the web's certificates making the first use hard to intercept. A
person who does not want to take the certificate's word compares the printed
key with the one published at `https://yardr.dev/edge`, a page outside the
edge's own hosting.

**Then the yard enrols.** It sends its public key and the name it proposes
for itself at the edge — the yard's own name, or `--as <name>` to choose
another, in lower case letters, digits and `-` — signed to the pinned key,
and gets a code back. You sign in at `/connect` and enter the code, and the
page shows the proposed name and the start of the yard's key before you
approve it, and you may change the name there; what the edge answers back,
your account's handle and the yard's name, is what is kept. You type and
paste nothing on this machine: the yard's key is its credential, and every
answer from the edge is checked against the pinned key.
Connecting needs a verified account, not the invite: an account the invite
list does not name may connect its own yard, up to the account cap below,
and gets no hosted yard, which still needs the invite list. An account whose
email is not verified is refused.

**Connecting sets two settings.** The `edge` setting holds the edge's
address, its pinned key, the account's handle and this yard's name, and the
`hook_public_url` it replaced
([configuration.md](configuration.md#settings)). `hook_public_url` becomes
`<url>/hooks/<account>/<yard>`, so `yardr hook add` and the connectors that
register their own webhooks print or register the right URL with no change.
The running server dials at once; no restart. The web process (`yardr web
start`) keeps a second socket with `Yardr-Link-Role: web`, serving the web
view's requests and event streams through its own handler. Both sockets use
the same pinned edge key and yard key and follow the `edge` setting.
`edge_link_up` and `edge_link_down` events carry `role` (`yard` or `web`),
with why a link went down. Only the yard link writes `edge.state`:
`yardr edge status`, `yardr status` and `yardr doctor` show the yard link,
not the web link.

The edge no longer accepts the previous one-segment webhook URL
`/hooks/<handle>/<hook>`. A setting saved before yards had names reads its
yard name as the account handle, so update `hook_public_url` and each
registered webhook URL to `/hooks/<handle>/<handle>/<hook>`.

**Disconnecting puts it back.** `yardr edge disconnect` asks the edge to drop
its row for the yard, clears `edge`, and restores the `hook_public_url` from
before connecting, or clears it when there was none. One you changed after
connecting stays as you left it. The settings are cleared whether or not the
edge answers; when it does not, the command says so, and its row waits for
its operator.

## What the edge reads, and what it never holds

TLS ends at Cloudflare and at the router, so the edge reads every webhook
payload and its headers, and the yard's answer, in the clear. A device's
plain-token calls pass it in the clear too
([below](#footplate-through-the-link)). The yard-key
signatures prove who sent a frame; they hide nothing. End-to-end
encryption holds for a sealed channel's calls alone: they cross as
ciphertext the edge carries but cannot open.

It never holds:

- **repositories**: git runs from the yard to GitHub directly, never through
  the link;
- **hook signing secrets**: they are in the yard's secret files, and the yard
  verifies every delivery itself; the edge cannot verify one;
- **the yard's private key**: the key never leaves the yard's machine;
- **model credentials of a connected yard**: the harness logs in on the
  person's machine.

For a hosted yard the service keeps no harness credential either: the person
signs each login in, and states at sign-up that their provider's terms allow
that use. The edge's public notice says the same for both kinds of yard, for
people who have no yard of their own.

It keeps one secret, and only when you connect Google at the edge: your
Google account's refresh token. The edge keeps it encrypted (AES-256-GCM),
under a key held apart from its store, so that a yard can ask the edge for
short-lived access tokens. The edge makes those on demand and never stores
them. Disconnecting Google deletes the stored token, and revokes it at
Google first when it can. [google.md](google.md) covers connecting Google.

Peers are carried through the edge when a yard is called at its peer URL,
`https://my.yardr.dev/peers/<account>/<yard>`: the edge passes the requests
down the yard's link and the answers back, keeping nothing of either
([peers.md](peers.md#linking-two-yards)). Each message's body is sealed to the
receiving yard's encryption key
([peers.md](peers.md#what-a-signature-does-and-what-a-seal-hides)), so the
edge reads the method, path and query, the signature headers (including the
sending yard's signing key and the receiver's key), the answer's status, and
the arrival time and size of each request and answer. It does not read the
body or the kind of message inside it. A pairing's three requests are the
exception ([peers.md](peers.md#a-pairings-requests)): they cross outside the
seal, and the edge can read the names, keys and address they carry. The code
that made the pairing never crosses. Two yards that reach each other directly
still call each other directly. A device's calls are carried through the same
link ([below](#footplate-through-the-link)).

## footplate through the link

A device of yours, such as footplate, the native window over a yard, reaches
a connected yard through the same link, with no listener of the yard's own.
`yardr user device pair <user> footplate` counts a link that is up as a
listener and gives the edge's address with the code, beside this yard's
handle and name at the edge, so pairing is pairing by code as on the LAN:
the device is given the address, the yard's handle and name and the code,
and asks once for its token ([users.md](users.md#enrolled-by-a-code)). The
device says which of the account's yards it means with each call, in
`X-Edge-Yard`. For that one call the edge also names the account that
presents it, in `X-Edge-Presenter`, and the yard redeems the code for the
user the pairing was opened for alone.

Two gates, as for a hosted yard: the edge's (your account's session) and the
yard's (the device's token). Every call but the stream waits up to 30
seconds for the yard's answer; past that, or with no link up, the edge
answers 504 or 503 and keeps nothing: a device asks again, and only
webhooks are queued. `GET /user/events` stays open as it does on the
listener; while nothing arrives for 30 seconds the edge writes an empty
line, which is no event and which a client skips
([api.md](api.md#the-stream-of-a-device)).
An answer larger than one frame of the link, such as a blob download,
crosses as a stream — the head, then the body in pieces — up to the
edge's 16 MiB bound; past it the edge cuts the response.

What the edge reads of it depends on the call. A plain token call it
reads whole — the call and its answer, conversations, beads, mail,
asks, notes — and the device token the call carries, with which the
edge could act as that device within what the device may do. A sealed
channel call (`POST /user/e2e`) keeps its contents from the edge: the
call and its answer cross as ciphertext the edge carries but cannot
open. The edge still sees the outer request and its envelope metadata,
but no token is handed over — the channel key authenticates the call
instead, so nothing the edge holds lets it act as the device.
The edge is ours, and connecting needs a verified account, not the
invite: an account the invite list does not name may connect its own yard,
up to the account
cap below, and gets no hosted yard, which still needs the invite list. A
token is revoked per device on the yard: `yardr user device rm <user> <device>`.

**A lost phone, with no terminal at hand.** `yardr user device rm` needs a
terminal on the yard's machine, and the operator of a hosted yard has none
there. Ask the yardmaster to file the command as a general card (`user device
rm <user> <device>`, [chat.md](chat.md#questions-for-you)) and approve it from
another paired device: the yard then refuses the phone's token itself. You can
also cut the phone off at the edge, whose gate is your
account's session. On another device, sign in at the edge, open `/ready` and
sign the phone out in the list of the other places the account is signed in.
The edge then refuses the phone's next call to every yard behind it, hosted
or connected, within about a minute, and ends an event stream the phone holds
open within about two minutes. The phone's token stays valid, so a yard the
phone reaches without the edge, at the yard's own listener, still answers it
until `yardr user device rm` removes it.

Approvals cross the link: `ApproveAsk` is taken from a paired device of the
operator down the link, as from the yard's own machine — pairing is the grant, and `yardr user device rm` is the revoke.
Each approval and its answer reads as any call does: whole, with the
token, on a plain call; ciphertext, with no token, over a sealed channel.
`GiveSecret` carries a secret. Which secrets cross depends on whose device gives and on whether its call came
sealed: inside the channel of a
device paired with the QR, or [sealed in place](users.md#sealed-in-place). A
sealed call crosses as ciphertext and no token crosses with it, so the edge
reads nothing of what it carries; a plain call it reads whole, with the
device's token, as it reads every plain call.

The operator's sealed device gives any secret the yard asks for, on a connected
yard as on a hosted one: a source's credential, a model credential such as an
API key, a hook's signing secret, a person's address, and every name an ask
wants at once, an application's id and its secret among them. A phone with no
terminal behind it can set a source up and sign the assistant in, and what it
gives crosses as ciphertext. A device sealed in place is held to less than one
paired with the QR, and the yard takes it as sealed all the same: it registered
its key in the clear with its token, so an edge active at that one call could
sit in the middle of every call after it, and the yard cannot tell. Pairing the
device again with the QR lifts that, and is never required. What a phone held so,
or stolen, can do is supply, and never read: with an ask pending it can
overwrite the credential asked for, point an address-like secret at one of its
own (a webhook's URL is the sharp case) or swap the application a minted
credential is made from. `yardr user device pair` says what a sealed device of
the operator may give when it pairs one, and `yardr user device list` says it
under a device of the operator that is sealed in place.

The code a harness's sign-in page shows crosses on every yard whether or not
the call came sealed
([crew.md](crew.md#the-yard-leads-a-harnesss-login)). The operator's, when the
yard leads the harness's login for the operator: a paired device of the
operator gives it with `GiveSecret`, so a phone with no terminal behind it
can sign the assistant in. On a plain call the edge reads the code with the
device's token; over a sealed channel the code crosses as ciphertext and no
token crosses with it. A member's own, when the yard leads a login for them
([users.md](users.md#the-record)): the member gives it from their own device,
which may be the only way into the yard they have, and it is taken only when
the call came sealed, so the edge carries it as ciphertext and reads nothing of
it. The same call from a plain device is refused, and pairing it again with the
QR makes its calls sealed. Each code is used once, within minutes, and the yard
hands it to the waiting login in its memory and keeps it nowhere.
A session's screen crosses with the approvals: `SessionScreen` is taken from
a paired device of the operator down the link, as from the yard's own
machine. On a plain call the edge reads the screen with the device's
token, as it reads every plain call; over a sealed channel the screen
crosses as ciphertext and no token crosses with it. `Line`, a depot's line,
and `Providers` and `ProviderStatus`, the providers board and what the daemon
last read of their limits, and `Groups` and `Routes`, the yard's groups and
routes, cross the same way. A member's device
is answered as for a method the yard does not have.
Teammates cross with them too: `Teammates`, `UninviteTeammate` and
`InviteTeammate` are taken from a paired device of the operator down the
link, as from the yard's own machine, so the operator's paired device reads
the yard's teammates and files a removal or an invite through the edge. So do the reads of what strangers sent:
`IdentityHeldPayloads`, the messages a mapping card holds, and `HookPayload`,
the stored body of a hook delivery. The edge reads a plain call and its reply
with the device's token, so a person who does not trust the edge with those
messages reads them from a sealed device, whose calls cross as ciphertext, or
on the yard's own machine.
The operator's own writes, a stage file's save, a prompt's, a group's settings,
a yard-default route's change and a copy of a depot's flows (`PutStageFile`,
`PutPrompt`, `PutGroupSettings`, `PutRoute`, `CopyRepoFlows`), need no card and
cross the link too. A
hosted yard takes them from a paired device of the operator. Any other yard
takes them only when the call came sealed, because the edge reads the token of
a plain call and with it could save text or settings that the yard's agents are
then told or started with, or send the yard's work somewhere else.
A plain call down the link of such a yard is refused, in words that name a
sealed device (pairing the device with the QR makes one) and the yard's own
machine, and say the token crossed in plain. `yardr user device rm` removes the
device.
On a connected yard a plain call gives no other secret: model credentials such
as an API key, and hook signing secrets, are answered from a sealed device
(above) or at the yard's own machine, as on a LAN without TLS, and `GiveSecret`
is refused down the link in a plain call for every other ask, in words that name
both. On a hosted yard every secret crosses, sealed or
plain, from a paired device of the operator: the service runs the edge and the
machine the yard lives on, and the operator has no shell there to answer at (the
yard's `hosted` setting, [configuration.md](configuration.md#settings)). A
device of a user who is not the operator gives no secret down the link on
either, but the code of their own sign-in on a sealed call. The grant list,
`SourceGrants`, carries no credential but is never read through the edge, on
either. A device call cannot read or change the telemetry switch through the
yard link: `TelemetryShow` and `TelemetrySet` are refused there. A hosted
customer uses the web view's control over its separate `web` link; the view
checks the gateway's JWT and acts as the mapped yard user.

## Hosted and connected

| | hosted yard | connected yard |
|---|---|---|
| account, handle, sign-up | the edge's, by invite | the edge's, by verified sign-up |
| webhook URL | `https://my.yardr.dev/hooks/<account>/<yard>/<hook>` | the same |
| peer URL | `https://my.yardr.dev/peers/<account>/<yard>` | the same |
| how the edge reaches it | TCP to its container or droplet | the link the yard opened |
| footplate | Kratos session plus device token, pairing by code | the same, through the link |
| web view | `https://my.yardr.dev/y/<name>/`, signed in as the account that owns the yard | the same, through the socket the view keeps to the edge ([below](#the-web-view-of-a-connected-yard)) |
| secrets given from a device | every secret, from the operator's devices, the account a setup types among them; a member's own sign-in code, from their sealed device | every secret, from the operator's sealed devices, and the code of a harness login from any of their devices; the account a setup types is answered at the yard's machine; a member's own sign-in code, from their sealed device |
| who runs it, upgrades, backs up | the service | the person |
| invite list | yes, for the trial | no: any verified account connects its own yard, and gets no hosted yard |

One account holds up to three yards in the trial, hosted and connected
side by side, each under a name of its own. A fourth yard is refused, and
so is a name the account already has a yard under. A connected yard leaves
with `yardr edge disconnect`; a hosted yard is deleted by the operator on
request.

**Amended: a hosted yard has a name of its own.** A hosted yard takes the
account's own name unless its person gives it another at `/ready`, and the
cap of three counts hosted and connected yards of any name. To change a
yard's kind, leave it first — `yardr edge disconnect` for a connected yard,
the operator's delete for a hosted one — then choose the other kind under
the same name. Nothing converts in place and no data moves. The hook URLs
carry the account and the yard's name, so they are the same across the
change. The deliveries the edge kept for a connected yard follow its name
and account and not its kind, but only a connected yard's link reads them,
so a hosted yard under a former connected yard's name inherits none.

A yard's web view is at `/y/<name>/`, and the name in the path is the yard. A
link, a bookmark and a card's own address (`/y/<name>/beads/<id>/asks/<n>`)
each name their yard, so two tabs on two yards of one account stay on their
own. The edge refuses a name that is no yard of the account, and does not
fall back to another yard. A signed-in browser's `GET /` goes to the
account's own yard, the one named as the account. A device's calls pick their
yard with `X-Edge-Yard` and not with the path. The edge names the prefix to
the yard in `X-Forwarded-Prefix: /y/<name>`, and the yard writes its
addresses under it
([Under a base path](web.md#under-a-base-path-x-forwarded-prefix)).

## The web view of a connected yard

A connected yard's web view opens in a browser at
`https://my.yardr.dev/y/<name>/`, once the browser is signed in as the
account that owns the yard. `<name>` is the yard's name at the edge, which
`yardr edge status` shows after the handle. The view stays on loopback. It
keeps the second socket to the edge
([Connecting a yard](#connecting-a-yard)), and the edge carries the browser's
requests and event streams down it. The view is the owner's alone, and the
edge refuses a member of the yard.

The yard needs two things for that:

- **The `edge` setting.** `yardr edge connect` sets it.
- **A running view that answers to `my.yardr.dev`.** A request that comes
  down the link carries the edge's host as its `Host`, and a view on loopback
  answers `421` to a name it was not given. `yardr web install --host
  my.yardr.dev` starts the view now and at every login. `yardr web start` and
  `yardr web serve` take the same flag
  ([Behind a proxy](web.md#behind-a-proxy)). The view still listens on
  loopback only. While no view runs, the yard is away for the browser, and
  the edge answers `503` with `X-Edge-Refusal: away`.

Only one view of a yard keeps the link. A second view on the same yard, such
as `yardr web serve --addr 127.0.0.1:9000` beside the one that runs, serves on
its own address and keeps no link: the edge closes a yard's older web link
when a newer one arrives, so two views would close each other's for as long
as both ran. The view passed over says so in its log, and takes the link only
when it is started again after the other has stopped.

The `web_jwt_*` settings are the operator's to set by hand
([Behind an auth gateway](web.md#behind-an-auth-gateway)). While
`web_jwt_issuer` is unset, JWT mode is off. The view checks no token, and the
edge's session and owner check is the only gate.

With the edge as the view's gateway, the edge mints a token for each request,
good for a minute, and sends it in `X-Edge-JWT`. The view verifies it and
acts as the yard user its email maps to. The operator turns that on with
these settings:

```sh
yardr settings set web_jwt_issuer http://router:8080/
yardr settings set web_jwt_audience yardr-web
yardr settings set web_jwt_jwks https://my.yardr.dev/jwks.json
yardr settings set web_jwt_header X-Edge-JWT
yardr settings set web_jwt_users ada@example.com=ada
yardr web install --host my.yardr.dev
```

`ada@example.com` is the email of the account that owns the yard, and `ada`
is the yard user it acts as. The issuer is the `iss` the edge writes in its
tokens. It is a name, not an address the yard calls. The keys come from
`web_jwt_jwks`. `web_jwt_header` defaults to `Cf-Access-Jwt-Assertion`, so a
view that keeps it finds no token from the edge and answers `401`.

With `web_jwt_issuer` set, the view's own address asks every request but
`/health` for that token. A process on the machine, such as a script or a
dashboard's server-side fetch, holds none. Start the view with `--local-read
<addr>` and it opens a loopback listener beside its own that answers its
read-only JSON with no token
([A reader on this machine](web.md#a-reader-on-this-machine---local-read)).
A browser on the machine opens the view at the edge, like any other.

## Previews through the edge

A [preview](web.md#the-lists) is an app the yard keeps running, a
[watch](watch.md) is a bead's site served live, and a
[published page](web.md#published-pages) has a preview row of its own, of kind
`page`. A person opens any of them on a host of its own at the edge, behind
their login, such as `p-12.preview.example.net`. The yard does not choose that
host. It reports each preview to the edge, on a signed call like the other
reports a yard makes, and **the host comes from the edge's answer to the
report**: the edge issues the preview an id, once, and answers with the host it
is opened at. The yard keeps the host on the preview's row and shows it: on the
Previews page, as the card's address, which its Open goes to (a kept page has
no card there); in `yardr preview list` (the `HOST` column, and `host` with
`--json`); and as the address `yardr preview watch` prints for the bead's note.
The path `/preview/<app>/` is no address: it is the endpoint on the yard that
the edge forwards to over the preview link, and the web view serves nothing at
it.

What is reported is the app, the port it binds (a watch and a kept page bind
none), its kind and its state, for a preview that is approved, running or
stopped. A proposal
that waits for approval, and a refused, crashed or failed preview, have no
address, and the edge keeps what it was last told of one. A preview the yard
forgets is reported forgotten, and the edge drops its address. The yard's own
list of previews is the source and the edge's copy of it a cache that may be
lost, so the server reports a preview within a moment of its changing, and
every preview again each time its link to the edge comes up. A report the edge
does not answer is made again a minute later, or when the link comes up.

A preview app's WebSocket crosses the same preview link as a stream kind
beside its requests. The edge opens one with a `socket` frame — the yard-side
path, the sanitised headers and the subprotocols the browser offered —
numbered and signed as a `request` frame is, and the yard answers one
`socket-head`: 101 and the subprotocol the app chose, or the refusal's own
status and a short body. The two ends then exchange `socket-data` in chunks
of at most 64 KiB, each side reassembling a whole message before handing it
over; a message is at most 1 MiB, past which its socket is closed 1009, and
a socket queues at most 256 KiB a direction for the side not taking it,
past a 30-second grace closed 1013. `socket-close` carries the close code
and reason and is final. When the preview link drops, every socket it
carried ends at both ends, 1012, and nothing is queued for its return. The
same frames serve a yard app's socket when one is carried; they are defined
for the served-app endpoint, not for previews as a kind. Ping, pong and
WebSocket extensions are not carried: each hop answers its own.

A yard connected to no edge reports nothing, so its previews have no host and
a card on the Previews page has no Open for them. An edge that does not take
previews from a yard (it serves them for some kinds of yard alone) refuses the
report. The edge's words are kept in the preview's state detail, where the
Previews page and `yardr preview list` show them beside the state of a preview
that is approved or running (a stopped one shows the reason it stopped), and
nothing else about the preview changes. A host the edge gave goes when the yard
leaves the edge. A card without a host draws no Open: where it would be, the
card says there is no address from the edge yet, with the state detail after
it.

## While the yard is away: the queue

The edge forwards live first: with the yard connected, it sends the delivery
down the link and waits up to 2 seconds for the answer, which it passes back
to the sender byte for byte. That keeps the yard's own answers working: a
handshake answered from the verified body, a 401 for a bad signature, a 200
for a dropped stranger. With the yard not connected, or no answer in time,
the edge keeps the delivery and answers the sender `200` with the queued
entry's id. The answer is `200` and not `202`: Linear takes nothing else
as delivered, so the router keeps `200` for every kept delivery. GitHub
does not redeliver on its own, so keeping it is the only way it is not
lost. On reconnect the edge sends the queue oldest first; the
yard serves each and sends `ack` once it is recorded or refused, and only
then does the edge delete it. A live frame that ran out of time is the same
queued entry: if the yard's answer arrives later, it counts as that entry's
ack. An answer that recorded nothing and may succeed when sent again — the
yard's 5xx, from its store or a blocked secret file — is no ack on either
path: for a queued entry the yard sends no ack, and for a live delivery it
sends no answer at all, so the entry stays queued and is sent again on the
next connect. From the edge's side the rule is the status: a late answer
counts as the kept entry's ack only at 200-499, recorded or refused, and a
5xx or missing status keeps the entry for the next connect.

**What bounds the queue.** Anyone on the internet can post to a hook URL, and
the edge cannot tell a real delivery from junk, since only the yard holds the
secret. So every bound is checked before the `200`, and a request past one is
refused, never kept:

- **a body of at most 1 MiB**, the yard's own limit; a larger one is answered
  `413`, live or away;
- **per yard, at most 1,000 deliveries and 64 MiB queued**, and nothing kept
  past 7 days;
- **across the edge, at most 2 GiB queued**, so one yard's flood cannot fill
  the disk the edge lives on.

Past a per-yard or edge-wide bound the edge answers `503` with
`X-Edge-Refusal: queue-full` and keeps what it has: the newest is refused
rather than the oldest dropped, so a stranger's flood pushes no real delivery
out. Entries older than 7 days are dropped. The numbers are the router's
flags.

**Junk in the queue, accepted for the trial.** The bounds cap what a stranger
can cost the edge, but not what they can cost one yard: while a yard is away,
anyone who knows its account and yard name can post junk to its hook URLs
until its queue is full, and its real deliveries are then refused until the
junk is delivered (and refused by the yard) or expires. That risk is accepted
for the trial,
with two guards: the [Cloudflare rule](#the-edges-operator-the-cloudflare-rule)
below, which slows any one sender, and an event to the edge's operator, at
the first refusal for a yard and then at most one an hour, through the
router's notify command or its log. Each refusal and each drop is counted on
the yard's row.

**Twice, and caught.** A delivery can reach the yard twice: an ack lost with
the link, or a late live answer beside the queued copy. The yard catches the
second with its existing dedupe, which holds for every delivery it records:
each has a key, the sender's delivery id or a body the source declares
unique. A source whose bodies repeat, a `token` hook for one, takes no
delivery that names no id, so the sender sets `Yard-Delivery` and a delivery
without one is refused (and acked, so the edge does not send it again). The
edge does not dedupe: judging which two bodies are one delivery is the yard's
knowledge.

**A queued delivery's timestamp.** A declared source may refuse a delivery
whose timestamp is further than its window from now, which would fail every
queued delivery on arrival. So for a queued frame the yard checks the
sender's timestamp against the edge-signed time the edge received it, instead
of its own clock. The window keeps its job at the edge's door instead of the
yard's, with the stated limit that the edge could replay a captured delivery
with a fresh time.

**Save a Slack URL with the yard connected.** Slack sends `url_verification`
when the URL is saved in its app settings, and expects the challenge back in
the answer. The edge never answers a handshake, since it cannot verify one,
so one that arrives while the yard is away is queued and answered `200`, and
Slack shows the URL as not verified. Save the URL with the yard connected,
which is when the hook is being set up anyway, and save it again if Slack
refuses.

## The edge's operator: the Cloudflare rule

The rule is set in Cloudflare's dashboard, not in code: zone `yardr.dev` >
Security > WAF > Rate limiting rules > Create. It is the zone's one
rate-limiting rule. The zone is on Cloudflare's Free plan, whose
rate-limiting rules match on the path alone, count by IP, and count and block
over a fixed 10 seconds:

- **expression:** `starts_with(http.request.uri.path, "/hooks/")`
- **count by IP**, 100 requests per 10 seconds
- **action:** Block for 10 seconds

The period and the block are the Free plan's fixed 10 seconds; the count is
proposed. It covers `/hooks/` on every host of the zone, not only
my.yardr.dev; no other host of the zone serves `/hooks/` today, so the wider
scope costs nothing now, and whoever adds one reads this first.

The rule is best effort. Cloudflare counts requests per data center, and
enforcement can lag
(`https://developers.cloudflare.com/waf/rate-limiting-rules/request-rate/`),
so a short burst past the count still reaches the edge. That fits the
queue-abuse risk accepted for the trial above. The rule is set before a yard
is pointed at the edge, so junk is throttled before it reaches the queue.
