# A kept page opens at an address of its own under yardr.page

Design yardr-2az5, proposed 2026-12-14. A proposal as it was decided on, not a
description of what the code does today; the decision is on the bead.

## 1. The question

On 13 Dec 2026 the operator moved previews to `yardr.page`
(yardr-hosted-929s), a domain he took for content the yard's users make, and
asked "is pages setup?" and "link to my page on .page?". The goal of the
bead: a person holds one link to a kept page, under `yardr.page`, as a
preview has `p-<id>.yardr.page`, and the link opens the page's current
version in a browser. The bead asks five things: who may open it (the
page's person, the yard's users it is shared with, or anyone with the link,
and if anyone, what that new door costs and how it is taken back); what the
host is (a label per page, per yard, or a path under one host), given that
a page's scripts run on that site and pages of two people must not share
one; what a page of a yard that is away answers; what yardr prints as the
page's address and what footplate opens; and whether anything more is
needed at Cloudflare. Since the bead was written the operator decided that
kept pages, public ones included, are served under `yardr.page` and never
under `my.yardr.dev` or `yardr.dev` (note of 13 Dec, mails 347142 to
347156); this design keeps to that.

A **kept page** is a bead of type `kept-page` whose notes with files are its
versions (`yardr page publish`). The **edge** is the hosted router in the
yardr-hosted depot, which a yard reaches over an outbound link it keeps open
(`yardr edge connect`). A **preview** is something the yard serves that the
edge gives a host of its own: an app the yard runs, or a **watch**, a bead's
files served read-only.

## 2. What exists today

**How a kept page is stored and who reads it.** A kept page is a bead of
type `kept-page` (`internal/store/keptpage.go`: `NewPage`, `PublishPage`,
`IsPageVersion`). At the boundary (the web view and device calls) it is
private to its originator: a user holds a reading leg when they are the
originator, an operator, or a named user of the yard and the page carries
`page:shared` (docs/web.md, "Published pages"; `yardr page share`). The
device call `Pages` answers `store.PageRow` (`internal/store/pagesee.go`:
id, title, originator, version, published_at, author, shared) through
`internal/rpc/userpages.go`.

**How it is served on the yard.** The web view serves `/pages` and
`/pages/<id>` (`internal/web/keptpages.go`). A page opens there inert under
`pagePolicy` (`internal/web/beads.go`): a `sandbox` with no `allow-scripts`,
no network, inline styles and `data:` images only. Beside the view is the
**sandbox origin**, a second listener (`--pages-addr`, setting
`web_pages_addr`; its public name `--pages-host`, setting `web_pages_host`;
`internal/cli/web.go`, `PagesHandler` in `internal/web/server.go`), where a
page runs its inline script under `scriptedPolicy`: `sandbox allow-scripts`
without `allow-same-origin`, `connect-src`, frames, workers and
`form-action` all `'none'`, plus `Connection-Allowlist: (response-origin)`,
which in Chromium 152 and later also stops a running page navigating itself
away (docs/web.md, the section on the sandbox origin's policy). The sandbox
origin answers blob bytes by hash or by note address to whoever reaches it,
admits no acting user, and is fenced to loopback, to `--host` names and to
the gateway's token in JWT mode. `runBase` in `internal/web/server.go`
leaves Run links out when the request came through the edge, since the edge
carries the view's address only.

**What yardr prints.** `yardr page show <id>` and `yardr page publish` print
`url:`, built by `pageViewURL` (`internal/cli/pagekept.go`) from the view's
listen address: a loopback address such as
`http://127.0.0.1:8791/pages/<id>`. Through the edge the same page is
`https://my.yardr.dev/y/<name>/pages/<id>`, the web view of a connected
yard, served to the account that owns the yard alone (docs/edge.md, "The
web view of a connected yard"). Nothing under `yardr.page` names a page.

**Previews and watches at the edge.** The yard reports each approved,
running or stopped preview to the edge on a signed call
(`internal/preview/report.go`, `edgelink.PreviewReport`), and keeps the
host the edge answers with on the preview's row (`store.Preview.Host`);
`yardr preview list` and the Previews page show it. A watch is a preview row
of kind `watch` (`store.PreviewKindWatch`, `internal/store/previewwatch.go`)
that runs nothing: the supervisor serves its files itself at the yard-side
endpoint `/preview/<app>/` (`internal/preview/proxy.go`, `servePreview`,
which hands a watch to `servePreviewWatch` in `watch.go`). On the edge
(`router/internal/router/preview.go` in yardr-hosted), `servePreviewReport`
checks the report's kind (`checkPreviewKind`: an app with a port, or
`watch` with none), allocates a numbered id once per yard and app, and
answers the host `p-<id>.yardr.page`. `ServeHTTP` in `router.go` dispatches
by host first: any host under `yardr.page` takes the preview route and no
other. `servePreviewHost` parses only `p-<id>`; anything else under the base
is a 404, and the bare `yardr.page` shows what the domain is
(yardr-hosted-jr8d). A preview host opens only for the account that owns
the yard: the login is checked on `my.yardr.dev`, carried by a sixty-second
ticket bound to the host, redeemed against the same session, and kept in a
host-only `__Host-edge_preview` cookie (`Secure`, `HttpOnly`,
`SameSite=Lax`). The edge strips its own credentials before a request goes
down the link, and while the yard's link is down the host answers an
"away" page with 503 (`servePreviewOffline`). Previews are served for yards
on a server of their own (`vps`) and for connected yards
(`previewBackendOK`).

**The site boundary.** `yardr.page` is not on the public suffix list
(yardr-hosted `docs/psl.md`: the entry is prepared, unsent, and likely to be
declined for a service this small), so every host under it is one browser
site. The previews design (yardr-hosted
`docs/design/2026-10-27-yardr-hosted-q0xp-previews.md`, section 10, the
"Smaller" boundary) states what holds without the entry: routes, names and
the edge's login cookie are kept apart between people, but a script on one
host can set cookies on `yardr.page` that its siblings receive and can make
same-site requests that carry a sibling's own cookies.

**Links for outsiders.** The artifacts design
(`docs/design/2026-10-26-yardr-0tkn-artifacts.md`, section 4, "Edge pages,
and links for outsiders") settled the rules of a link that shows one page
to someone outside the yard: a random token of at least 32 bytes shown once,
only its SHA-256 kept, with the page's id, a pinned version or the current
one, an expiry of seven days by default and thirty at most, and its maker;
made by a person, or by an agent only through a weighty run card the
operator approves; revocable by anyone in the yard; `link`, `links` and
`unlink` kept apart from `share` and `unshare`; erasing a page removes its
links; served inert. yardr-7hqe is the bead that builds it, waiting on the
edge. The same design left running a page over the edge out, until a design
named its reader.

**Cloudflare.** Since 13 Dec 2026 `yardr.page` has a wildcard record and a
record on the bare name, tunnel routes for both to the router, and a
bypass-cache rule; `https://p-1.yardr.page/` reaches the router (note of 13
Dec on yardr-hosted-929s). Cloudflare's free Universal SSL certificate
covers the bare name and one label under it. The `cloudflare` connector can
read the zone's DNS records, the tunnel's routes and the zone's cache rules
(yardr-ysep, merged).

**Room in the code.** `internal/store` stands at 105,689 lines against a
ceiling of 105,701 (`sh .yardr/test sizes`, 14 Dec 2026): twelve lines of
room.

## 3. The proposal

### 3.1 The shape: a kept page is a preview of a third kind

A kept page gets its address the way a watch does. The yard keeps a preview
row of a new kind, `page`, for each live kept page, reports it to the edge
as it reports any preview, and keeps the host the edge answers with on the
row. The edge gives it `p-<id>.yardr.page` behind the yard owner's login,
exactly as it gives a watch. A request to that host comes down the preview
link to `/preview/<app>/`, and the supervisor serves the page's current
version there itself, as it serves a watch's files, with nothing to run and
nothing to approve.

What exists carries almost all of it: the preview row and its `Host`, the
report and its retries, the edge's registry, host-first dispatch, the login
bounce and its cookie, credential stripping, the away page, and the
supervisor's endpoint and request counting. What is new is the kind (one
constant on each side), the yard keeping one row per live page, and a
handler that answers a page's bytes at that endpoint.

The other shape the yardmaster's note asked to weigh is the sandbox origin
reached under a name under `yardr.page` (setting `web_pages_host` to such a
name and having the edge carry that listener). It is not proposed, for three
reasons. The sandbox origin answers any note's blob to whoever reaches it by
hash and admits no acting user (section 2), a capability that is safe on the
yard's own machine and is not one to put on the internet. It would put every
page of the yard on one host, so the pages of two users of one yard would
share an origin and, with scripts, a site. And the edge would need a second
kind of host-to-yard mapping beside the preview one. Self-hosted yards keep
`--pages-host` on their own domain as today; nothing here changes it.

The handler's policy is the sandbox origin's, applied by the same code: the
server hands the supervisor a page handler from `internal/web`, built beside
`PagesHandler`, so the policy strings stay in one place. Which policy, inert
or run, is open question 1 (section 5); the proposal is written for run
(`scriptedPolicy` with `Connection-Allowlist`), which open question 1
recommends.

### 3.2 Who may open it (question 1)

In this design's first phase, the account that owns the yard, signed in at
the edge, and no one else: the audience every preview host has. No new
door is opened. On a connected yard that account is the person whose
machine it is, and `web_jwt_users` maps it to a user of the yard who is,
in practice, the operator and so holds a reading leg on every page
(section 2). The yard does not check a reading leg on this endpoint,
because the edge forwards no identity down the preview link; it relies on
the edge's owner check, as the watch does. A member of the yard, or a user
a page is shared with by `yardr page share`, is refused at the edge as
they are refused the web view today; widening the audience to a yard's
members is yardr-hosted-vqvf's question, for every host at once, and is
left out here.

Anyone with the link is the second phase (section 3.6), built on the 0tkn
rules as they stand.

### 3.3 The host (question 2)

A label per page: `p-<id>.yardr.page`, the edge's numbered preview id, one
label deep. Each page is then its own origin, and once the public suffix
entry stands, its own site. Pages of two people never share a host: the
edge allocates an id per yard and app, and a yard is one person's. A label
per yard was weighed and set aside, because a team yard's users would share
it; a path under one host was set aside because every page of every yard
would share one origin.

The page's name among the previews is its id folded as `WatchApp` folds a
bead's id (`internal/store/previewwatch.go`), so it fits the edge's app
rule (lowercase letters, digits and `-`, at most 30). A row of another kind
under the same name is refused, as `previewwatch.go` already refuses one.

Lifetime: a page row never idles out and has no seven-day end. It is made
when a page is first published and, for pages that exist, on the
supervisor's first reconcile after the change lands; it is forgotten when
the page is erased, which tells the edge to drop the host. It takes none of
the three places a yard keeps for previews that run, as a watch takes none.
Whether every page gets a row, or only one a person asks an address for, is
open question 2.

What the host serves:

| Address | Answer |
|---|---|
| `https://p-<id>.yardr.page/` | the current version's page, under the chosen policy |
| `https://p-<id>.yardr.page/v/<n>/` | version `n`'s page, so an old version can be named |
| anything else | 404 |

Every answer carries `Cache-Control: no-store`, `X-Robots-Tag: noindex`,
`Referrer-Policy: no-referrer` and `X-Content-Type-Options: nosniff`. A
version's other files (an image beside the page, a download) stay on the
web view's `/pages/<id>`; serving them on the host is left out (section 4).

What a page's script can do on that host, before the public suffix entry,
is what a watch's or a preview app's script can already do on its own host
today, and less: under `scriptedPolicy` it makes no request (`connect-src`,
`img-src` beyond `data:`, frames and forms are all closed), holds no
storage or cookie of its own origin (the sandbox makes the origin opaque),
and so can neither send a same-site request to a sibling preview nor set a
cookie on `yardr.page`. Its one way out is a top-level navigation, which
Chromium's `Connection-Allowlist` stops and other browsers do not. Before
the entry that navigation is the one place the site boundary matters: a
navigation from one host under `yardr.page` to another is same-site, so it
carries the target's `SameSite=Strict` cookies too, where the same click
from an unrelated site would carry only `Lax` ones (the router keeps a
preview app's own cookies, `SameSite=Strict` included, and drops only the
edge's and those naming a foreign domain:
`router/internal/router/preview.go`, `previewAnswerHeader`). On a
signed-in page host this reaches nothing new: the reader is the yard's
owner, the page is their own yard's, and the only preview hosts whose
cookies their browser holds are their own, which their own page could
already link to. It is the boundary that decides public links (section
3.6).

### 3.4 A page of a yard that is away (question 3)

Refused, as a preview is: the edge answers its away page with 503 and
`X-Edge-Refusal: away`, and keeps no copy. The edge holds no page today
(docs/edge.md, "What the edge reads, and what it never holds"), and a copy
would make it a store of the yard's content, with sizes, retention and
erasure to carry (0tkn sections 3.3 and 3.7). Whether public links in
particular should be served from an edge copy is open question 5.

### 3.5 What yardr prints and what footplate opens (question 4)

`yardr page show <id>` and `yardr page publish` print the page's address
under the view's url once the edge has given one, and say why where it has
not, in the words the preview card already uses:

```text
$ yardr page show yd-jgdg
...
  url: http://127.0.0.1:8791/pages/yd-jgdg
  address: https://p-41.yardr.page/

Versions (3):
...

$ yardr page show yd-k7m2          # on a yard connected to no edge
...
  url: http://127.0.0.1:8791/pages/yd-k7m2
  address: none (this yard is connected to no edge)
```

With `--json` the address is `host`, as in `yardr preview list --json`. The
web view's `/pages/<id>` shows the address as a link beside Open, on the
yard's machine and through the edge alike: it is a plain link to another
site, so it needs nothing the edge does not carry. `store.PageRow` gains
`host`, so the device call `Pages` carries it.

Footplate keeps drawing a page itself from its bytes, scripts off, as the
Android and iOS page views do today (`PageView.kt`, `PageWebView.swift`),
and gains one action, "Open in browser", which opens the host where the row
has one and is absent where it has none. The browser asks for the edge
login the first time, as for a preview. Desktop footplate, whose Open
today goes to the local web view and only when the view acts as the
window's user (`src/window/pages.rs`), opens the host instead where the row
has one, which also lets a desktop footplate away from the yard's machine
open a page at all.

### 3.6 Anyone with the link (question 1, second phase)

yardr-7hqe, built to the 0tkn rules unchanged (section 2), with the route
those rules left open answered: a link is served on a host of its own
namespace, `s-<id>.<domain>`, with its token in the path,
`https://s-<id>.<domain>/<token>`. The domain is `yardr.page` once its
public suffix entry is in browsers, or a second domain bought for links;
the reason it cannot be `yardr.page` before the entry, and the choice, are
at the end of this section and in open question 3.

- **The namespace.** `s-` labels are parsed by their own function on the
  edge, never by `previewHost`, so host-first dispatch cannot take a link
  host for a preview, `/preview/auth?to=` never accepts one (its parse is
  `previewHost`'s), and no preview cookie is ever set or read there. An
  unknown host, an unknown id or a request with no token answers 404, and
  nothing reaches a yard until the host names a link the edge holds.
- **The host per page, the token in the path.** The edge allocates one `s-`
  id per page that has links, as it allocates `p-` ids, from a report the
  yard makes when the first link is minted and forgets when the last is
  revoked or expires. Every link to that page shares that host; the token
  tells them apart. The token is never in the host name, which a browser
  sends in clear in TLS's server name and to its resolver.
- **Who checks the token.** The yard: the edge forwards the request down
  the preview link as `/preview/<app>/shared/<token>`, and the yard looks up the token's hash, its expiry
  and revocation on every request, and answers 404 for any failure. The
  edge holds no token record, and writes no token to any log. Today the
  edge names a request's escaped path in more than one log line, each
  taken from `r.URL.EscapedPath()` where it is written: the link log
  (`EDGE_LINK_LOG=1`, `router/internal/router/linkcall.go`, which leaves out
  only the query), a streamed answer's timeout and cut lines (`serveStreamed`
  in `router/internal/router/router.go`), and a stalled device's cut line
  (`idleBound` and `idleWriter`, same file); these last two are written
  whether the link log is on or not. A token in the path would stay in any
  of them. So on an `s-` host the edge computes the path's log form once, at
  dispatch, with the token's segment replaced (`/<token>` as the literal
  word), and every line that names a path takes that form instead of
  reading the request's own: H2 does it, and tests each of the lines above.
  Cloudflare, which ends TLS in front of the edge, sees the whole address:
  its HTTP analytics can show a request's path to whoever reads the zone's
  dashboard, and a log push, if one were turned on, would carry it. The
  zone's reader is the edge's operator, who can already end any link
  (below); whether that is acceptable for a bearer token is part of open
  question 3, and any log push on the zone must drop the path of `s-`
  hosts or be left off.
- **What is served.** The page inert, under `pagePolicy`, enforced by the
  response's own `Content-Security-Policy: sandbox` with no `allow-scripts`
  and no `allow-forms`, with `Referrer-Policy: no-referrer` (so a reader's
  click on a link in the page does not send the token in the address),
  `X-Robots-Tag: noindex` and `Cache-Control: no-store`. Inert holds
  because the browser enforces the sandbox, not because the page is
  trusted.

**What this door costs.** A stranger's requests reach the person's yard,
over the link, and on a connected yard the person's machine and its
upload; the router's caps on a preview (20 requests in flight) hold them.
Content under `yardr.page` that anyone can open shares the domain's
reputation with the signed-in previews: a page reported as abusive to a
browser's blocklist can take the whole domain with it. That cost is named
and was accepted (note of 13 Dec); on a second domain it falls on links
alone. Before the first link there must be an
abuse contact that is published and read (yardr.dev-dcbs), named on the bare
`yardr.page` page, and a takedown the edge's operator can make without the
yard: forgetting the `s-` host in the edge's registry, which ends every link
to that page at once.

**How it is taken back.** By the yard: `yardr page unlink` (anyone in the
yard), the link's expiry, or erasing the page. By the edge's operator: the
takedown above. A holder may have kept what they were shown; the minting
words say so, as 0tkn requires.

**Why inert is not enough under `yardr.page` before the entry.** The
brakeman's critique (note of 13 Dec) asked that no public link go out
before the entry is accepted and in browsers, because a public page could
send credentialed requests to a signed-in person's preview while the two
are one site. An inert link page runs no script, makes no subrequest (the
policy allows `data:` images and inline styles only) and posts no form,
but `pagePolicy` keeps `allow-top-navigation-by-user-activation`
(`internal/web/beads.go`), so the reader can click a link in it, and the
page is written by a stranger. A crafted page can offer a link to a
`p-<id>.yardr.page` preview; while `s-` and `p-` hosts are one site
(yardr-hosted `docs/psl.md`), that click is a same-site navigation and
carries the preview app's `SameSite=Strict` cookies, which the same link
on any other site would not. Closing navigation in the page is not an
enforceable answer: removing that sandbox flag still lets a plain link
navigate the page's own window, and rewriting the page's links is a filter
a page can evade. Two defences are enforceable: the public suffix entry,
or serving link hosts under a second registrable domain bought for them
(written here as `<links-domain>`), which no signed-in host shares, so a
click from a link page to any preview is cross-site whatever the list
says. Which, or none, is open question 3; this section's host shape holds
under either domain.

### 3.7 Cloudflare (question 5)

Nothing more is needed for page hosts. `p-<id>` is one label under
`yardr.page`, which the wildcard record, the tunnel route and Universal SSL
already cover, and `.page` is on browsers' HSTS preload list as a whole, so
every host is HTTPS only. Public links (phase two) need nothing more if
they are served as `s-<id>.yardr.page` after the entry (open question 3
(a)); served under a second domain (open question 3 (b)) they need that
domain's zone with its own wildcard record, tunnel route and cache rule,
and the same checks below. Three checks, made once by the edge's operator
for each zone, and recorded on the first yardr-hosted bead:

- The cache rule's expression covers every host under `yardr.page`, not
  `p-*` alone (`yardr call cloudflare cache_rules zone=<zone id>`). The
  rule is never an access control: every answer above also carries
  `no-store`.
- The zone's features that rewrite HTML are off: Email Address
  Obfuscation (on by default for a new zone, and it injects a script),
  Rocket Loader, and any automatic analytics injection. A page's bytes
  should reach the browser as the yard sent them. These are zone settings,
  which the connector does not read; the check is made in the dashboard.
- Always Online is off, so Cloudflare never answers a page of an away yard
  from a copy of its own.

## 4. Left out

- **Page kinds** (decks, boards), and which kinds run scripts: yardr-mpps.
  This design serves whatever bytes a version holds, under one policy.
- **Each yard's web view on its own host**, and a yard's members as an
  audience: yardr-hosted-vqvf. A page host follows whatever audience that
  bead gives preview hosts.
- **A page that acts** (forms, a server side): yardr-212y and yardr-mpps
  question 7. Both policies here close forms and requests.
- **A version's other files on the host.** A screenshot set or a download
  stays on the web view's `/pages/<id>`; serving them on the host would add
  a path rule per file for no case the goal names.
- **A readable or chosen host name** (`release-notes.yardr.page`): names
  are the edge's to issue, as decided for previews and yards (yardr-hosted-vqvf,
  asks 17683 and 17695), and a chosen name is a name someone can squat.
- **Public links that run scripts.** They would need a reason no inert
  page meets, and their own boundary from each other's links.
- **Sending the public suffix entry.** The operator's, in yardr-hosted
  `docs/psl.md`; phase one does not wait on it, and phase two waits on it
  only if open question 3 is answered (a).
- **Minting or revoking links from footplate**: left out by 0tkn section 4,
  and still.

## 5. Open questions

1. **Inert or run on the signed-in host.** (a) Run: `scriptedPolicy` with
   `Connection-Allowlist`, as the sandbox origin serves a page locally. A
   deck or a page with a small script works in the browser; the reader is
   the yard's owner, who can Run the same page on their own machine today;
   0tkn's condition for running remotely, a design that names its reader,
   is met by section 3.2. The cost is the known residual of a running page
   (it can carry its own words away by navigation outside Chromium, and by
   one STUN request in it). (b) Inert: `pagePolicy`, what the web view
   shows through the edge today. No new residual, and no script works.
   I would take (a): it is the same policy the yard already trusts for
   the same reader, and yardr-mpps can still narrow it by kind.
2. **Every page, or on request.** (a) Every live page gets a row and an
   address: the person's link exists before they ask, at one edge registry
   row per page. (b) An address only when asked (`yardr page show
   --address`, or a button on `/pages/<id>`): fewer rows, and one step
   before the person holds a link. I would take (a): the goal is a person
   holding one link without asking for it, and a row costs the edge a line
   in a table.
3. **What keeps a public link page apart from signed-in previews.** An
   inert page under `yardr.page` is not enough before the public suffix
   entry (section 3.6). (a) Wait until the entry is accepted and in
   browsers, then serve `s-<id>.yardr.page`: no new domain, and it may mean
   never, since the list is likely to decline a service this small.
   (b) Serve link hosts as `s-<id>.<links-domain>`, a second registrable
   domain bought for links alone, carrying no signed-in host and no cookie:
   a click from a link page to a preview is cross-site from the first day.
   It costs a domain, a Cloudflare zone of its own (wildcard record, tunnel
   route, cache rule, the checks of section 3.7, its abuse contact), and a
   second name whose reputation is links' alone, which also keeps a
   blocklisted link page from taking `yardr.page`'s previews with it.
   (c) No public links. Under (a) or (b) the abuse contact and takedown
   come first, and the operator accepts that the zone's analytics can show
   a link's token to whoever reads the dashboard (section 3.6). I would
   take (b).
4. **The public host's shape.** (a) A host per page, `s-<id>`, token in the
   path (section 3.6): the edge keeps a row per linked page. (b) One host,
   `shared.<domain>/<token>`: no edge row, but every public page of every
   yard shares one origin, harmless only while every one stays inert.
   (c) A host per link with the token in the path: as (a) with a row per
   link, and a revoked link's host dies with it. I would take (a). Separate
   `s-` hosts are separate origins, so a page's storage and the browser's
   per-origin state are its own; under one registrable domain without its
   public suffix entry they are not separate sites, so they share
   `SameSite` cookies and the domain's cookie scope with each other, which
   matters only for a page that could set or read a cookie, and an inert
   one can do neither.
5. **A public link while its yard is away.** (a) Refused with the away
   page, as everything else (section 3.4). (b) The edge keeps a copy of
   each linked page's served version, so a link answers while the yard
   sleeps: the edge then holds content, must drop it on revocation,
   expiry and erasure, and grows by the sizes 0tkn section 3.7 allows.
   I would take (a), and revisit when someone sends a link that fails
   because a laptop was closed.

## 6. The beads it would become

In the order they would land. H is the yardr-hosted depot, Y is yardr, F
footplate, A footplate-android, I footplate-ios. Phase one is H1 to I1;
phase two, public links, is H2 to Y4, and is built only if open question 3
is answered (a) or (b).

**H1. The edge gives a kept page a preview host.** Goal: a report of kind
`page` with no port is accepted and answered with a `p-<id>` host, served
exactly as a watch's. Where to look: `router/internal/router/preview.go`
(`checkPreviewKind`, `previewReportBadBody`, `previewKindWatch`), its tests
beside the watch's, `router/README.md`. Also record the three Cloudflare
checks of section 3.7 in the README's Cloudflare section. Done when: the
router's tests show a `page` report with port 0 answered with a host, a
`page` report with a port refused, a request on that host reaching the yard
as `/preview/<app>/` for the owner and refused for another account;
`router/test.sh` passes.

**Y1. A kept page is a preview row of kind page, served at the yard's
endpoint.** Goal: each live kept page has a preview row of kind `page`
(made on publish, and for existing pages on the supervisor's first
reconcile; forgotten on erasure), reported to the edge as any preview, and
the supervisor answers `/preview/<app>/` and `/preview/<app>/v/<n>/` with
the page's bytes under the policy open question 1 chose, through a handler
`internal/web` builds beside `PagesHandler`. Where to look:
`internal/store/previews.go` and `previewwatch.go` (the kind, the row, the
name folding), `internal/store/keptpage.go` (publish and erasure),
`internal/preview/proxy.go` and `watch.go` (the endpoint and the reaper,
which must leave a page row alone), `internal/preview/report.go`,
`internal/web/server.go` and `beads.go` (the policies), docs/edge.md
"Previews through the edge" and docs/web.md "Published pages". The store
has twelve lines of room under its ceiling (`sh .yardr/test sizes
internal/store/previews.go`): the builder moves lines within the package or
writes the row-making outside it, and says which in the note. Depends on
H1 being deployed on the edge: an edge that does not know the kind
refuses the report as not retryable (`router/internal/router/preview.go`
`checkPreviewKind`), the yard keeps that refusal as the row's last answer
and asks again only when the preview changes or the link comes up
(`internal/preview/report.go`, `report` and `LinkUp`), so a page reported
before H1 could stay without a host after it. Y1 lands after H1 is live.
Done
when: a test yard's publish makes a `page` row; the stand-in edge's report
carries kind `page` and no port; the endpoint answers the current version
with the chosen policy's headers and `no-store`, version `n` at `/v/<n>/`,
and 404 for anything else; an erased page's row is forgotten and reported
so; the preview reaper and the idle end leave a page row running; `yardr
preview list` shows it with KIND `page`, and the Previews page leaves it
out; `sh .yardr/test` passes.

**Y2. yardr shows a kept page's address.** Goal: `yardr page show` and
`yardr page publish` print `address:` (JSON `host`) or why there is none;
`/pages/<id>` shows the address as a link; `store.PageRow` carries `host`
for the device call `Pages`. Where to look: `internal/cli/pagekept.go`
(`pageViewURL`, `showKeptPage`, `pagePublishOut`), `internal/web/keptpages.go`
and its template, `internal/store/pagesee.go`, `docs/api.md` (the generated
section, by its golden command). Depends on Y1. Done when: the CLI and web
tests show the address for a page whose row has a host and the reason for
one without; `Pages` answers `host`; `sh .yardr/test` passes.

**F1, A1, I1. footplate opens a page at its address.** Goal: where a page's
row carries `host`, an "Open in browser" action opens it; desktop's Open
goes to the host where there is one. Where to look: footplate
`src/window/pages.rs`; footplate-android `ui/PagesScreen.kt` and
`PageView.kt`; footplate-ios `UI/PagesScreen.swift` and `PageWebView.swift`.
Each depends on Y2 and not on the others. Done when: with a stand-in yard
whose `Pages` answers a host, the action opens that address in the system
browser, and with none the action is absent; each depot's tests pass.

**H2. The edge serves link hosts, `s-<id>`, to anyone.** Goal: on the
domain open question 3 chose, the
namespace of section 3.6: a report of kind `shared` allocates an `s-` id per
page; a request on that host with a path of one token segment goes down the
preview link as `/preview/<app>/shared/<token>` with no session asked and every edge
credential stripped; anything else 404; an `s-` host is never a
`/preview/auth` target; the edge's operator can forget an `s-` host by hand,
which ends its links. Where to look: `router.go` `ServeHTTP` and `preview.go`
(dispatch, `previewHost`, the registry's `allocate` and `forget`, the
caps, and every log line that names a request's path: `linkcall.go`,
`serveStreamed`, `idleBound` and `idleWriter`), `router/README.md`. Blocked
by the abuse contact (yardr.dev-dcbs) being published, and by open
question 3: under (a) by the entry being in browsers, under (b) by the
second domain's zone standing. Done when: the router's tests show
an `s-` host forwarding a token request without a session, refusing a
request with no token or an unknown id with 404 and nothing reaching a
yard; a token request's link log line (link log on), a streamed answer cut
for the yard's silence, a stream cut by the yard, and a stalled device's
cut line each holding the path with the token replaced and not the token;
`/preview/auth?to=https://s-1.yardr.page/` answering 404, a `p-` and
an `s-` host of the same yard never answering for each other, and the
operator's forget ending the host; `router/test.sh` passes.

**Y3. yardr-7hqe, reshaped: a link that shows one page to anyone holding
it.** Goal: the 0tkn section 4 rules as they stand (`yardr page link`,
`links`, `unlink`, the token record, the run card for agents), served at
the yard's `/preview/<app>/shared/<token>` behind an `s-` host, inert under
the headers of section 3.6, with the report of kind `shared` made on the
first link and forgotten after the last. Where to look: yardr-7hqe's body
and note, 0tkn section 4, the files of Y1. Depends on Y1 and H2. Done when
7hqe's own done-when holds and a test shows a revoked, expired or unknown
token answering 404 and a good one answering the page with `sandbox`
without `allow-scripts` and `no-referrer`.

**Y4, optional, by open question 5 (b): an edge copy of a linked page.**
Not drafted further unless the operator picks (b).

Dependencies, in short: H1 deployed, then Y1, then Y2, then F1, A1
and I1 in parallel. H2 after the abuse contact, then Y3.
