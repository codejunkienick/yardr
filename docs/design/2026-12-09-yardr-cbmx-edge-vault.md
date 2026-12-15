# An edge vault: a secret kept where no agent runs, used on a person's yes

Design yardr-cbmx, proposed 2026-12-09. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

Words used below:

- The *edge* is the service at `https://my.yardr.dev` that stands in front of yards. A yard keeps one link open to it.
- A *vault item* is a secret the edge keeps for one account, with its *grant*: what it may be used for, and how much. A *use* is one request a yard makes of the edge to spend it; a *held use* waits for a yes before the edge runs it.
- A *yes* is a person's answer to a page the edge wrote, given after a second factor such as a passkey (a login key held by a phone or a hardware key).
- An *agent* is a program the yard runs, as the operator's own user on their machine, or on a *hosted box*: a machine the service runs for a person, where the crew runs without permission prompts.
- The *hand* is today's release signing: five commands the operator runs on another machine of theirs (design yardr-ky5f).
- A *bead* is one piece of work the yard routes; section 6 lists the ones this design would become.

## 1. The question

Three rounds on signing a release (yardr-ky5f) ended with every form on the yard's Mac either giving the key to code an agent can change, or needing a yes at that Mac's keyboard. The operator then wrote, on 9 December 2026: "you don't provide access to the key, but access to execute the script that uses the key", and: "so maybe something like edge vault could become a thing, even for service api requests, like a proxy that holds the secret." Can the edge hold a secret and use it for a yard, so that the yard's agents never hold it, and a use that needs a person's yes gets it from their paired device straight to the edge, on a road the yard and its agents are not on? Two uses to design against: signing a release's `checksums.txt`, and a service's API calls. The answer is in 3.1, what a breach of the edge gets in 3.6, what was tried in 3.8, and the questions for the operator, with the one recommendation, in section 5.

## 2. What exists today

**What crosses the edge.** A device paired by QR, or sealed in place, speaks Noise to the yard, so the edge carries its calls as ciphertext. `crossesConnected` (a method in `internal/rpc/usersecret.go`) takes a secret down the link only from such a call; `inTheClear` (`internal/rpc/userclear.go`) refuses one from a plain call, a harness login's code apart.

**The one secret it holds for a yard: Google's.** In yardr-hosted, `internal/router/google.go` keeps a person's refresh token sealed with AES-256-GCM under a key file on a volume apart. `POST /mint/google` spends it for a yard that signs the call with its key, and answers a short-lived token. An agent's call also needs a one-use card (`internal/store/sourcecalls_hosted.go`) that only the yard checks: the edge cannot tell it was given.

**What a yard's signature proves.** `peer.key` is a mode 0600 file of the user the agents run as. A call signed with it proves "this yard's machine", never "a person".

**A source's credential today.** In the yard it reaches a service or a program in these places (`internal/source`). `doKeyed` (`call.go`, behind `Do` and its variants) makes the request of a call, a check, a notice or a hook's registration, with the credential in a header, in the path (`in_path`), in a body, or as the whole address (`url: true`). `doFile` (`download.go`, behind `DoFile`, reached from `internal/store/sourcecalls_file.go`) makes the request of a call whose answer is a file, with a transport of its own: the credential goes on the first request alone, and up to five redirects follow without it. The routine notifier (`internal/hooks/routine.go`) posts to an address that is the secret. A command the declaration names is handed the credential in its environment (`CommandEnvOf`): a call's `build` and `run`, `notify.image`, and the `events` and `thread` commands the yard runs; and a `mint` command makes it from long-lived material. Who may call what, how many calls, and that the credential goes only to its host are checked in the yard (`caller.may`, `w.count`, `CredentialHeld` in `internal/store/sourcecalls.go`), by a process agents run beside.

**Where a request may go today.** A redirected hop of a file call is held to `isPublicIP` and `publicOnly` (`download.go`). Run on 25 addresses, `isPublicIP` passes 100.64.0.0/10 (shared address space, which a tailnet uses), the documentation and reserved blocks, and the NAT64 and 6to4 forms of a private address (filed as yardr-hjcx). The edge's dialer for a yard has the opposite shape: `ownNetworks` in `internal/router/yarddial.go` allows only the machine's own networks (loopback and the private ranges), refuses the rest, takes no proxy, and checks each address in the dial's `Control` hook.

**The yes today.** An approval from a paired device is vouched for by the device's token, or by its channel key when the call is sealed, and by the client's word that its person saw the card. On a hosted yard a strong card needs a fresh sign-in at the edge (`/edge/reauth`; design yardr-2nb1). In that design a paired device may read a strong card and decline it but not approve it: the second possession is the account's sign-in in a browser, "on that same device, if that is the device they have", and the yard never counts devices (its section 5.3). The phone apps hold a channel key for sealed calls (a Noise library's, which the iOS app keeps in the Keychain, available after first unlock) and put a face, finger or passcode prompt before a weighty card, which the iOS app's own comment calls friction against approving on reflex and not a key. I found no key in either app that is made in secure hardware to sign a statement after a face or finger (read, not run). Kratos, the edge's account system, has a password and a mailed recovery link and no second factor; `reauth.go` says that step "belongs to the change that enables a second factor". The yard's web view is served at `my.yardr.dev/y/<name>/`, the same origin as the edge's own pages; a preview has an origin of its own, entered through a ticket bounce (`/preview/auth`).

**What the edge holds.** It runs on a small VPS in the mode yardr-hosted's README calls the box flow (`YARD_BACKEND=vps`, box hook set): a person approves each hosted box on the operator's yard, and scripts on the operator's own machine make it. In that mode, by the README, the edge holds neither the cloud provider's token nor the boxes' ssh key, and the operator's machine holds the key (`router/README.md`, the `vps` backend; `provision/README.md`, "The box flow"). The yard's notes of a read-only look at the live edge on 17 November 2026 name this mode. `router/rollout` lists the cloud token and the boxes' ssh key (`do-token`, `droplet-ssh-key`) among the paths its sync never overwrites, but that list guards any edge, and its test seeds both to show they are spared: it does not say they are there. What no source settles is whether an earlier backend left either in the edge's `provision/`. The edge box is the machine that once ran a trial yard on the operator's tailnet; its design says to remove a copied cloud token at once, and the boxes' ssh key and a tailnet key when the rows of the earlier `droplet` backend are drained (yardr-hosted-2kad, sections 2 and 8.3), and I found no note that this was done. I did not log in to look; the disagreement is filed as yardr-hosted-rd67. By `router/compose.yaml`, what each part can read:

- *The router process*, which faces the internet: the keys that sign each yard's web-view token (naming the person and when they last signed in); the edge's own key, which connected yards pin; Google's sealed tokens and their key; the push keys; the MCP, queue and preview stores; all of `provision/`, read-only (the map with each yard's key and pairing code, the invite list, the box hook's token, any file left there); and Kratos's admin API, which has no login. It holds no Docker socket.
- *The host's root*: all of that, Kratos's own secrets, the mail provider's credential, and the dated copies of the edge's directory that `router/rollout` makes.
- *No part* holds a customer's service key apart from Google's token. The service keeps no harness credential, and the one other credential it retains for a customer is the person's own GitHub token, in their box (yardr-hosted's README, D2).

**Who can reach it.** `router/rollout` ships the edge from a checkout on the yard's Mac and logs in as root over ssh, and the yard's notes record its yardmaster, an agent, doing so to read the edge's state: an agent running as the operator's user on the Mac can reach the edge's root. The Mac also holds the way into every hosted box, the cloud token and the boxes' ssh key, as files of that user (its config directory lists `do-token` and `droplet-ssh-key`, mode 0600; I opened neither), which yardr-hosted-2kad, 7.3, says any process running as the operator can read. A hosted box is treated as hostile: `provision/check-isolation --droplet` (yardr-hosted-9pnv) probes from inside one box for another box, the edge's private surfaces and keys; its live run on two droplets was left to the operator, and I found none recorded (yardr-hosted-0k14).

**The core's rules.** The core names no outside service (`docs/contracts/core.md`). `sh .yardr/test sizes` shows no room under the ceilings of `internal/store`, `rpc`, `dispatch` and `runner`, and 591 lines in `internal/server`.

## 3. The proposal

### 3.1 The answer

**Yes**, on three conditions: for the service calls of a source that is requests alone (3.2), and for release signing only with the key split in two (3.5).

1. The agents the vault guards against hold nothing that reaches the root of the machine it runs on. True of a hosted box's agents, subject to the live run in section 2; false of the agents on the operator's own Mac today: the way into the edge's root is on it (section 2).
2. The yes is given on a page the yard cannot script, after a second factor, to words the edge wrote (3.3).
3. A secret is spent, never shown. No call returns it, and the edge adds it only to a request that fits a grant a person approved.

It costs:

- It serves a source that is requests alone. Of the 15 shipped declarations that name a credential, one is: Cloudflare. Slack, GitHub, PostHog and Linear name commands that call their service themselves with the key in their environment, so the key stays on the box for them (3.2).
- The edge holds usable secrets: today Google's token alone, and then every vaulted key, which a breach of it would gain at once (3.6).
- It reads what it proxies. Today a yard calls a service directly; through the vault every request and answer crosses Cloudflare and the router in the clear.
- A vaulted source is down when the edge is.
- A second factor to enrol and recover, and a host of its own for the yes page.
- About 2,200 non-test lines in the router and 750 in yardr, none in a package without room (section 6).
- The notice and `docs/edge.md` ("What it never holds") must say the edge keeps customers' service secrets. Today only Google's token is one.

### 3.2 One mechanism for both uses

An item is the secret, sealed as Google's token is, with a grant written as data:

```
item: crm
yards: [mac]                    # who may ask
host: crm.example.com           # the only host; https, port 443
header: "Authorization: Bearer {credential}"
calls:
  - GET /me
  - POST /customers/{id}/notes  # approve: each
limits: 60 an hour, 500 a day   # uses that ran
holds: 6 an hour                # prompts asked; the number is question 6's
```

A source's file already says most of this, so the yard writes the grant from it and the person approves it. The edge reads no source file, and the core names no service. In the source, `credential: { vault: crm }` replaces `env: CRM_TOKEN`. `doKeyed` builds the request as today with the credential left out, and sends it as a use, signed with the yard's key as `/mint/google` is. The edge checks it against the grant, adds the credential in the header the grant names, sends it (https, no redirect, the time and size bounds `doKeyed` holds a call to) and returns the status and the answer.

**What a vaulted source may be.** A vaulted credential is spent in one place: the request `doKeyed` makes with the credential in a header. So a declaration that names `vault` is refused, when it is read, if the credential would be needed anywhere else on the box: `in_path`; `url: true`; `{credential}` in a body or a query; a `mint` or a mint command; a call that answers with a file or has `build` or `run`; a check that names `run`; or any command in `Commands()` (`internal/source/command.go`) that `CommandEnvOf` hands the credential to. `doFile` refuses a vaulted declaration too, so a route the parser missed fails closed. I grepped the 15 shipped declarations that name a credential for these routes, and one fits: Cloudflare. GitHub, Slack, PostHog and Linear name `thread`, `events`, `build` or git-helper commands that call their service with the key in their environment; Telegram puts its token in the path and Pushover in the body; the webhook and routine sources are their own address; the Google sources have their mint. For those the vault would guard `source call` while the key stayed on the box, which gains nothing.

What a person types and sees:

```
$ yardr vault propose crm
crm: grant sent. Waiting for your yes at
https://vault.example.net/g/Q4k...
```

On the phone, after a passkey tap:

```
Grant for "crm", asked by your yard "mac"
Secret goes only to https://crm.example.com
  in the header Authorization: Bearer
May be used for
  GET  /me
  POST /customers/{id}/notes  asks you each time
At most 60 an hour, 500 a day; asks you at most 6 times an hour
[ Type the secret ]       [ Confirm ]
```

### 3.3 The yes

The road is the person's browser to the edge: not the yard's link, and not its web view. The page is on a host of its own, a different origin from the yard's web view, so a page the yard serves cannot read it or its Confirm token. It is not on the previews' domain, which serves agents' apps; a domain of its own is the stronger form. The yes is tied to the account, not to a phone's pairing with the yard: the account's second factor is the whole credential, and footplate on the phone only opens the page in the phone's own browser (I did not check whether an app's embedded web view takes a passkey). A strong card on a hosted yard is approved so too (section 2). Question 7 asks whether that is what "a paired device" means.

**What the person sees.** A page the edge writes from what it holds: the item's name and, for a change, what it differs from; the grant, or the request exactly as the yard sent it (a body as text up to a bound, a file by size and SHA-256); the yard's name as the edge enrolled it; the time; and how many holds this item has had in the last hour. No word of the yard's own: free text is where an agent would write the person's decision. Beside Confirm stands *No, and pause this item*.

**What the person signs.** Only Kratos's own sign-in challenge: a passkey assertion for a login with `refresh=true&aal=aal2`, the step `/edge/reauth` already is, with `aal` added. It does not cover the statement; the edge's state binds the yes to the use:

1. The use is stored at the edge and cannot change; its digest is on the page and returns with Confirm.
2. Before showing anything the edge checks the session is aal2 and signed in after the use was made, and mints a ticket for this account and this use: single-use, two minutes.
3. Confirm is a POST on the vault host with a token bound to the ticket. A script on the yard's web view is on another origin: it cannot read the page, so it has no token to post.
4. The edge runs the stored use and no other. The yard gets the answer by its own signed call, so no yes passes through it.

**An agent can** make a use inside the grant and, for an `approve: each` call, cause a prompt for each held use, which the person may ignore. Question 6 asks what bounds them; the edge counts per account, since an agent can sign as the yard and skip any count the yard keeps. **It cannot** give a yes (it has no second factor), change the words after one, reuse one for another use, widen a grant (a change is a page needing its own yes), or read an item.

**What is left:** a person who taps without reading; a phone stolen with its passcode; and a yes given in a browser on the yard's own machine, where an agent can read the screen and cookies, and a synced passkey is present too. The page cannot tell which machine it is on, so give the yes on a phone.

### 3.4 Use 2: a service's API calls

**What it guards.** The credential is in no file of the box, no agent's memory and no log of the yard, so a stolen or prompt-injected box cannot read it or carry it off, and the edge sends it only to the declared host. The person ends all use at the vault page, without rotating the key at the service.

**What it does not guard.** Use inside the grant. Any process of the user on the box can sign as the yard, so while a grant stands it can make any request the grant lists, up to its limits. A service that echoes the credential back (a debug route, an error that quotes the header) hands it to the yard: the edge cuts the credential's own bytes from an answer, but not a form of them the service changes, and a grant for a route that echoes is the person's to see on the page. A breach of the edge (3.6): the key is then copied, and ending use at the vault page does not recall it; the person changes the key at the service.

**Where grants and limits are then enforced:**

- *Who may ask:* the yard, as today (`yardr source grant`). An agent that signs as the yard skips it: manners, not a wall.
- *What a request may be:* the edge, from the approved grant: host, method and path shapes, header names, sizes, no redirect.
- *Where it may go:* the edge, by the address policy below.
- *How many:* the edge, per item. The yard's count stays.
- *What the credential can do at the service:* the service's own scopes, the last wall. Use a read-only credential for reads and a second item for updates (`credential.update_env` splits them already), with `approve: each`.

**The address policy.** The edge adds a customer's credential to a request, so where it may send one is a boundary of its own, and not the opposite of the yard dialer's list (section 2), which would allow a cloud's metadata address and a tailnet's. It is an allowlist, applied twice. *At a grant*, when it is proposed and again when it is approved: https, port 443, a DNS name of two labels or more (no address literal, no user), and every address the name resolves to passes the table below, or the grant is refused whole. *At each connection*: the dial's `Control` hook checks the address about to be connected to, so a name that changes after the grant, or between a check and the connect, fails at the connect; there is no proxy and no redirect, and the certificate is checked for the grant's host.

An address passes if, for IPv4, it is outside the blocks below and, for IPv6, it lies in 2000::/3 outside them. The blocks are the entries of IANA's two special-purpose registries that are not globally reachable, their entries for anycast services (AS112, AMT), and multicast:

```
IPv4  0.0.0.0/8        10.0.0.0/8        100.64.0.0/10 (shared space)
      127.0.0.0/8      169.254.0.0/16    172.16.0.0/12
      192.0.0.0/24     192.0.2.0/24      192.31.196.0/24
      192.52.193.0/24  192.88.99.0/24    192.168.0.0/16
      192.175.48.0/24  198.18.0.0/15     198.51.100.0/24
      203.0.113.0/24   224.0.0.0/3 (multicast, reserved, broadcast)
IPv6  2001::/23 (Teredo among it)   2001:db8::/32   2002::/16 (6to4)
      2620:4f:8000::/48             3fff::/20
```

Everything outside 2000::/3 is refused: loopback, unspecified, unique-local, link-local, IPv4-mapped (`::ffff:0:0/96`, however public the IPv4 address in it) and NAT64 (`64:ff9b::/96`). A service on a private address or another port is called directly, as today.

### 3.5 Use 1: signing a release

The item is `signs: minisign`, `fetch: <the checksums.txt address, with {tag}>`, `lines: "<64 hex>  <name>"`, `approve: each`.

**What the person is shown.** The product and tag; where the edge fetched from, and the file's SHA-256; each line; that the release holds those files and no other, with the forge's own digest for a file where it publishes one; and what the edge could not check: the Apple signature and what is inside the archives. Files only the signer's machine vouches for, such as the darwin archives built there, are listed as such.

**What the edge fetches itself.** `checksums.txt` from the item's address with the tag the use names, and the release's file list; the yard sends a tag, never bytes or an address. A draft release's files need push access (as the earlier device design for signing found), so the release is a prerelease from build to publish, or the edge holds a read-only token as an item of its own.

**What the yard gets back.** The four lines of a minisign signature. It is public, and `verify` checks it against the pinned key as today, so a wrong one fails there.

**Where the key lives:**

- *Whole at the edge.* Works as a credential does. A breach of the edge then signs anything under the key every install pins, and today the way into the edge's root is on the Mac. Not proposed.
- *Split in two, one half at the edge and one on a person's device.* Tried: I split a throwaway minisign key, made without a password, 2-of-2 with FROST (RFC 9591, `bytemare/frost`), signed the BLAKE2b-512 of a `checksums.txt` and the trusted-comment signature across the two shares, and unmodified `minisign -V` with the key's own public file said "Signature and comment signature verified". A file changed afterwards, one share alone, and two holders signing different messages were each refused. So the pinned key and every verifier stay, the yes is the holder's signature share bound to what it signed, and the edge alone holds nothing usable. It costs a one-time dealer step on a machine that has the key and its password; a program on the device that holds its half behind a face or finger (the device signing the operator called "too specific and niche"); and a Go library with no tagged release and no audit claimed. Not proposed now.
- *By hand.* Stays as the fallback. Nothing in the release stage depends on the vault.

### 3.6 What a breach of the edge gets

Today (section 2), a breach of the router process or the host's root gets the keys that sign every yard's web-view token, so a sign-in as any person at their yards with a fresh-sign-in claim; the edge's own key; Google's tokens and their key; the push keys; the map. With the signing keys it acts as a person at their yards' web views, whose pages send their mail to the crew, answer asks and send beads on (`docs/web.md`): a hosted box's files are reachable by directing its crew, one yard at a time, in that yard's own log. It reads a device's plain-token calls, token included (`docs/edge.md`). It gets no other service's key than Google's, and by the README no key to a box.

With the vault, the same breach also gets:

- **Every vaulted key, for any service.** In the first version the items, their key and the code that asks for a yes are all in the router, which reaches Kratos's admin API too: every item usable at will, every yes bypassed, and for a whole signing key a signature on anything. It is taken in bulk, from one place, with no trace in any yard's log, and outlives a rebuilt box or a restored edge until the person changes the key at the service. Today's breach has nothing like it for any service but Google. If a cloud token and the boxes' ssh key were left on the edge (section 2 could not say they were not), a breach would already read every box's files and the vault would add little: question 3's listing settles which.
- A backup of the items without their key, or the dated copy of the edge's directory (which holds neither volume): nothing usable. A copy of the whole disk has the key beside the items.
- Cloudflare, where TLS ends: the deposit as typed, as it sees a sign-in password, and every use and answer; not the credential after the deposit, which the router adds behind it.
- The service's operator: what the host gets. For a hosted yard that adds no trust, since the service runs the box.
- A split key: one half, nothing usable.

What the vault takes away is the other loss: a crew on a box, prompt-injected by a page or an issue it reads, reads its own keys and sends them off. That happens to one box at a time and needs no breach of the edge; the edge's breach needs the edge taken, and a vault makes it worth taking. Question 1 is that trade.

Can a bearer secret be kept so the edge uses it only with something a device brings? Not without the edge holding it in memory while it does. A person could open each item for a window, as a database's master key is asked for at start; but every rollout then seals everything until they open it again, and a taken host reads what is open. Not proposed. For a signing key, yes: the split. What would narrow the new loss is the items, grant checks and yes in a service of their own that verifies the yard's signature and the sign-in itself, with the router only forwarding: a breach of the router alone would get the uses the grants allow and not the keys, and a breach of the host still gets all. More code than bead 2, not costed, not proposed for the first version.

In the first version: a volume and key only the router mounts; no call returns a secret; each use is logged as request line and status, never body or credential.

### 3.7 Where it runs

- **A hosted yard.** The box is the party to guard against, and it is meant to reach none of the edge's private surfaces. The vault keeps a prompt-injected crew from reading a customer's service keys, and a hosted crew runs without prompts, so this is where it matters most. The service already has root on the box, so the vault adds no trust in the service. It does widen what a breach of the edge gets (3.6): a trade for the operator (question 1), not a free one.
- **The trial edge, for the operator's own yard.** It runs apart from the agents, but its root does not: the Mac holds the way in. The vault would guard against nothing an agent cannot undo. Before the operator's own keys or the release key go there, the rollout must run from somewhere no agent can use, or the vault must sit on a host whose root the Mac does not hold (question 3).
- **A self-run edge on the yard's own machine.** Same user, same disk: a lock with its key beside it. The vault stays off unless that edge's operator turns it on knowing this, and its notice says so.

### 3.8 Existing pieces, and what was tried or only read

None of the cryptography is ours.

- **Reused (read, not run):** the router's sealed store (AES-256-GCM, a key file apart, a seam for another key provider); the previews' ticket bounce; yard-signed calls with a replay window; and Kratos for the second factor, whose documentation describes WebAuthn as a second factor, a step-up login with `refresh=true&aal=aal2`, and `required_aal: highest_available`, which `kratos.yml` already sets for settings. I did not read whether Kratos's second-factor WebAuthn requires user verification. Bead 1 must show that it does, and that a mailed recovery link cannot change the second factor of an account that has one.
- **A per-use passkey assertion** over the statement's digest, with `go-webauthn/webauthn` (the module proxy lists releases up to v0.18.2). It binds the yes in cryptography instead of the edge's state, at the cost of a second credential store beside Kratos's: the upgrade if the first form proves too loose. Not run.
- **WebAuthn's flag for a credential that cannot sync.** In WebAuthn Level 3 (W3C Recommendation of 25 August 2026), section 6.1, the authenticator data's backup-eligible flag, BE, is set if and only if the credential is a multi-device credential, and is fixed when the credential is made; 0 is a single-device one (section 1.2.2: "commonly referred to as device-bound passkeys"). I found no rule that a relying party refuse either kind, only advice that an account with a single-device credential hold a second authenticator or a recovery path. Read in the page's own text through a fetch agent that did not read the whole page; how Kratos or `go-webauthn` expose the flag I did not read. Question 7 (b) rests on it.
- **FROST (RFC 9591).** Tried (3.5). The audited implementation is Rust, the Zcash Foundation's (NCC Group, public report of 23 October 2023).
- **OpenBao**, the open-source fork of HashiCorp Vault, is the nearest piece, and covers part. Its Transit engine keeps an ed25519 key it does not give out, and takes one imported as PKCS8. Its 2.7.0 release added control groups: a policy on a path says a second party must approve a request, and an approver looks the request up (its path, its data, who made it) and authorizes it. As a yes it falls short here: its concepts page says it "does not send any notification to the approvers"; I found nothing on a second factor when authorizing, or on how long a request stays pending; the approver sees the request as the requester wrote it, so for a signature a digest no person reads, where here the edge fetches the file and shows its lines; and approvers are OpenBao identities, with a page still to build. It adds no credential to a request to a service, so it carries nothing of use 2. For use 1 it would hold the key and gate the use, behind a stateful server that starts sealed (Shamir key shares by default), while the page, notice, checks and second factor stay ours. Read, not run: its release page, control-group API and concepts pages, and Transit pages (part of the Transit API page reached me only as a summary, so I did not check the sign endpoint's parameters, nor whether a Transit ed25519 signature over a BLAKE2b digest verifies as a minisign one). HashiCorp's Vault has control groups as an Enterprise feature, by its documentation.
- **`code.dny.dev/ssrf`**, a Go `net.Dialer` `Control` hook kept in step with IANA's two special-purpose registries (MIT; v0.3.0, July 2026; before 1.0; 23 modules import it). By its package page its default refuses the blocks in 3.4, and allows only ports 80 and 443 and, for IPv6, only 2000::/3. Read, not run. Bead 3 may take it with `WithPorts(443)` or write the 30 lines; either way 3.4's table is the test, so an upgrade that changes the library's list fails a test.
- **A cloud key service** (KMS, an HSM) puts a provider in the path of every use: not read. **Signing with no long-lived key** (Sigstore-style attestations) removes the secret but changes every verifier that pins the key, and cannot vouch for the darwin archives built on the Mac: not read beyond what the repository says of its attestations.

**Tried**, on the yard's Mac with throwaway keys: the split signing (about 150 lines of Go, kept on the bead and not in the repository, since a design branch lands one document); `isPublicIP`'s body run on 25 addresses in a scratch program; a script over the shipped declarations that greps each for the routes in section 2; `sh .yardr/test sizes`; the file listings in section 2; the module proxy's listings. The rest is read.

## 4. Left out

- **Signing at the edge now.** Whole key: unsafe. Split: needs a share-holder the operator has refused once.
- **A lease**, one yes for several uses within a time. Add it if `each` proves too slow.
- **Moving the Google mint onto the vault.** `call` is the general form of `/mint/google`. Moving Google would take a service's name out of the core, as its rule asks. A move of its own.
- **Model credentials and a harness login.** The harness runs on the box and needs its key there.
- **Git over the vault.** Git runs from the box to the forge directly.
- **A source's own commands.** The `thread`, `events` and `build` commands of Slack, GitHub, PostHog and Linear call their service with the credential in their environment, so those sources keep their key on the box (3.2). The shipped ones take the service's address from `YARDR_SOURCE_BASE` and write no host into a request, so the yard might point them at a forwarder on its own loopback, with a placeholder where the token goes, and have the edge put the credential in: the packs unchanged. That is as far as I read; each pack's grant would list every route its commands call. A design of its own, after bead 6 shows the call use works.

## 5. Open questions

1. **Build it at all?**
   - (a) **Do not build the vault.** The hand stays and credentials stay in files, under the yard's grants and counts. Nothing to add or defend: no 2,950 lines, host, second factor to recover or notice, and no more customers' keys at the edge. For it: the vault serves a source that is requests alone, and one of the 15 shipped declarations that name a credential is (3.2); the one service key a hosted box holds today is the person's own GitHub token (yardr-hosted's README, D2), and the GitHub source is one the vault cannot serve; and the operator's own yard gains nothing until the edge's root leaves the Mac. Against it: a prompt-injected crew on a box can read and send away every key in its files, and the first customer who gives a box a service key has no answer.
   - (b) **Service calls first, for hosted yards; signing by hand.** Beads 1 to 6, a look, then 7. For it: a prompt-injected crew on a box can no longer read and send away a key that is not in its files, and the edge can stop after any bead. Against it: a breach of the edge then gains every vaulted key at once, with no trace in any yard's log, which it cannot today (3.6); and the coverage above, until section 4's route for commands is designed.
   - (c) **Both uses.** Adds bead 8 and question 4's share-holder.
   - (d) **Signing only.** Needs the split and a share-holder, and leaves the proxy's yard half unbuilt: beads 1 to 3 and the edge half of 7 come first, then 8.

   Bead 1 does not depend on the vault: it lets the fresh sign-in a strong card asks for require a second factor, and can be taken whichever is chosen. I would take (a) with bead 1 taken on its own. (b) is a trade and not a free move (3.6): it swaps a loss that can happen to any box on any day for one that needs the edge taken, which a vault makes worth taking. It is worth making once a customer has a request-only service key that a box's crew must not hold, and the operator accepts that loss knowing it, after question 3's listing. None is named yet, so the vault would guard a key nobody has asked it to.

2. **Whose secrets may the edge hold and read?** (a) Hosted yards only. (b) Hosted and connected yards, per item, with the notice and the privacy page saying that traffic crosses the edge. (c) None. A breach of the edge (3.6) gets whatever (a) or (b) lets it hold. I would take (a): there the service already runs the box, so a person is asked for no trust they have not given, while (b) would ask people who connect their own machine to trust the edge with what today it never holds (`docs/edge.md`).

3. **The edge's root.** The Mac holds the way in, and the way into every hosted box (section 2). Whichever is taken, first list the edge's `provision/` and `router/` directories, names only, and remove a cloud token, the boxes' ssh key or a tailnet key left there: section 2 could not say whether one is, and the box flow has no use for it. That step is the operator's, since a builder does not touch the live edge (the hosted depot's rule); yardr-hosted-rd67 would have `router/rollout` print it. (a) Leave the root where it is: the vault keeps a customer's key from that customer's box, not from an agent on the Mac, which reaches the edge's root as it reaches every box's. (b) Roll the edge forward from somewhere no agent can use: the operator's laptop, or a pull of a commit they approved. (c) A second small host for the vault whose root the Mac does not hold; one more machine to patch. I would take (a) now, and (b) before the first paying customer or any key of the operator's own goes in, whichever is first: the way into the edge's root is on the Mac where the operator's agents run.

4. **Release signing.** (a) By hand. (b) Split, the share on a phone: the device signing the operator called "too specific and niche". (c) Split, the share as a command on another machine: the hand with a step more. (d) Whole at the edge: not recommended. I would take (a); if the operator wants phone signing enough to accept signer code in the apps, (b).

5. **The second factor and its loss.** (a) A passkey, with a second one enrolled before the first yes is allowed. (b) One passkey: a lost one leaves recovery to the mailed link, which makes the mailbox the vault's recovery. (c) A time-based code. I would take (a).

6. **Held uses and prompt fatigue.** For an `approve: each` call an agent can make a use as often as it likes, and each held use asks the person; a tired person taps yes to make it stop. Two things need an answer: whether a held use counts against the item's `limits`, and what caps the prompts. (a) Holds count against the limits when made, with no cap of their own. Simplest; but with the example's limits an agent can cause 60 prompts an hour, and holds use up the hour the item's reads need. (b) Holds have a budget of their own, and the limits count only uses that ran. One hold pending per item (the same request again is the same hold; a different one is refused until the first is answered). At most `holds` prompts an hour for the account, 6 in the example; further holds wait on the vault page with no push. After three in a row with no yes the item pauses until the person resumes it on the page. Cost: two numbers on each grant to explain; an agent can pause an item by asking too much (it could exhaust the limits anyway); a person away for a day finds items paused. (c) A lease instead of a prompt for each use (section 4): fewer prompts, and one yes that covers uses nobody saw. I would take (b): the limits stay a rate at the service, the budget protects the person's attention, and neither starves the other.

7. **Which device gives the yes.** The bead asks for the yes "from their paired device". As proposed (3.3) it reaches the edge straight from the person's browser, on a road the yard is not on, tied to the account and not to the phone's pairing with the yard. That is the yard's rule for a strong card on a hosted yard, made on purpose: a thief with an unlocked phone holds its device token, not the account (design yardr-2nb1, 5.3). Is that what the operator meant?
   - (a) **The account's passkey in any browser, the phone's by advice.** Nothing beyond bead 1. It gives up the phone: anyone holding the passkey can give the yes from every device it has synced to, the yard's own machine among them (3.3).
   - (b) **(a), accepting only a single-device credential**: a device-bound passkey its authenticator will not back up (3.8). The yes can then come only from that key or device, not from a synced copy on the Mac. A lost device is a lost factor, so a second is enrolled first (question 5 (a)); and I did not read whether Kratos can refuse a credential by that flag, or which phones and keys make single-device ones. Bead 1 must show both, or this waits for the per-use assertion of 3.8.
   - (c) **The paired app's own key.** Footplate makes a key in the phone's secure hardware; the person, signed in at the edge with their second factor, enrols its public half there and not through the yard, since a key the yard names could be an agent's own; each yes is the app's signature over the statement, shown on the app's screen after a face or finger. This is "from the paired device" most literally. It costs signing, enrolment and recovery in each of the three apps (I read the two phone apps only as far as section 2 says, and the desktop one not at all), and a second credential store at the edge beside Kratos's, with a protocol of our own where (a) and (b) use WebAuthn's.

   A tie the yard vouches for is no tie: an agent can ask the yard to vouch. Only the edge's own record of the phone's key is one. I would take (a), and (b) if bead 1 shows Kratos can refuse a synced credential; (c) only if the operator wants the yes given inside the app, as beads of their own after the first six.

## 6. The beads it would become

Service calls (use 2) are built first. Under question 1 (b) the first six are filed, and 7 after a look; under (a) only bead 1; the last is filed only if question 4 says so. Question 7 changes bead 1 under (b) and adds beads under (c), after the list. yardr-hosted is the repository of the edge.

1. **Offer a second factor at the edge and ask for it in the fresh sign-in** (yardr-hosted). Goal: Kratos's WebAuthn as a second factor, a page to list and add one, and `/edge/reauth` taking `aal=aal2` where a card or the vault asks. Look at `router/kratos/kratos.yml`, `internal/router/reauth.go`. Done when tests show an aal2 sign-in carries a fresh time and its assertion requires user verification (a face, finger or PIN, not presence alone), an account with no second factor is refused where aal2 is asked, and a mailed recovery link cannot add, remove or replace the second factor of an account that has one. Under question 7 (b), also: a credential whose authenticator data says it may be backed up is refused, or the bead says why Kratos cannot and the per-use assertion of 3.8 takes its place. Depends on nothing.
2. **The vault's store and its yes page** (yardr-hosted). Goal: items sealed as Google's token is; the vault host with the ticket bounce; pages to show a grant, take the typed secret, change and revoke, each behind a yes; the notice's list of what the edge holds. Look at `google.go`, `preview.go`. Done when tests show a ticket works once, a post from another site is refused, a changed grant needs its own yes, no read returns a secret, and a revoke ends use at once; and the items and their key stand on volumes that only the router mounts, held by a gate check like the keys volume's (`.yardr/test.d/060-h4.sh`), so the rollout's dated copy of the edge's directory holds none of it. The host's name and route are the operator's steps. Depends on 1.
3. **The call use and the address policy** (yardr-hosted). Goal: a yard-signed use with a replay window, checked against the grant, the credential added in the grant's header and cut from the answer should the service echo it, the answer bounded, no redirect, no proxy, and the address policy of 3.4 at grant time and at every connection. A grant with an `approve: each` call is refused until bead 7. Look at `googlemint.go`, and `yarddial.go` for the shape of a `Control` hook (not for its list, which is the opposite). Done when tests show: the table of 3.4 as a function, with the first and last address of each block refused, an address just outside each end of 100.64.0.0/10 and 198.18.0.0/15 allowed, and `::ffff:100.64.0.1`, `64:ff9b::a00:1`, `2002:a00:1::1` and `2001::1` refused; a name with one refused address among public ones refused whole at grant time; a name that answers a public address at the grant and a refused one at the use refused at the connect, with no connection made; a request off the grant refused with its reason; the credential in no answer, log or error, and an echoing stand-in's answer returned with it cut; the limits held. A stand-in service on loopback is reached by a test-only allowance in the dialer, not by a row in the table. Depends on 2.
4. **A vaulted credential in a source's declaration** (yardr). Goal: `credential: { vault: <item> }`; `doKeyed` sends the request without the credential through a transport the server registers once, as `SetHostedMint` is, so `yardr call`, a check, a hook registration and a notify all go through it; `yardr source check` says "in the vault"; and every other route in section 2 is refused. Look at `internal/source/credential.go`, `internal/store/sourcehosted.go`, `internal/server/hostedmint.go`. Done when a stand-in edge and a stand-in service show the request arriving with the credential added there and none in the yard's files, logs or events; a declaration naming both a vault and a variable is refused; the answer's marking and screen are unchanged; a table test over the declaration (in a new file, `internal/source/vault.go`) has one row each for `in_path`, `url: true`, `{credential}` in a body and in a query, `mint`, a mint command, `answer.file`, a call with `build`, a call with `run`, a check that names `run`, and one for each key `Commands()` lists that `CommandEnvOf` hands the credential to, each refused with its reason; and `DoFile` refuses a vaulted declaration too, tested by a file call that reaches it with one. Depends on 3.
5. **`yardr vault`** (yardr). Goal: `propose` writes the grant from the source file and sends it; `status` says what stands. A new file in `internal/cli`, since `sourcecmd.go` is at its ceiling. Done when its test shows the grant sent equals what the source file implies and nothing more. Depends on 2 and 4.
6. **Prove it from a hosted box** (yardr-hosted). Goal: a mode of `provision/check-isolation` that, from inside a box as the yard user and as root, finds no file, variable, process listing or log holding an item's secret, a request off the grant refused, and the grant not widened from the box. Done when its fake-command harness fails on a box that holds the secret and passes on one that does not, and the operator's live run is on the bead. The run's grant is sent with `yardr vault propose` and approved on the vault page, and the harness stands in for that yes. Depends on 4 and 5.
7. **A use that waits for a yes** (yardr-hosted, then yardr). Goal: `approve: each`: the use is held, the person is told (a card in the yard with the page's address; the push relay wakes a phone where the account has push on), the yes runs it, and the agent's retry gets the answer, as a hosted-Google card works today; with the holds budget question 6 chooses. Done when tests show a yes for one use runs that use and no other, an unanswered use expires, a retry gets one answer, and the budget holds (one pending hold per item, the hourly number, the pause), and an end-to-end test sends a grant with `yardr vault propose`, approves it, holds a use and gets its answer. Depends on 1 and 3 for the edge half, on 4 for the yard half (its transport must carry a held answer and the retry), and on 5 for the end-to-end test.
8. **Signing through the vault** (filed only if question 4 says so). The `sign` use of 3.5: the fetch and the checks, the page, and the split or whole key; the release stage's note keeps the hand. Done when `minisign -V` accepts the output and the page lists what could not be checked. Depends on 1 (the second factor), 2 (the item store and the yes page), 3 (the signed use) and the edge half of 7 (the held use a signing waits in), and on question 4. Under question 1 (d), beads 4 to 6 and the yard half of 7 are not built.

Question 7 (c) adds beads that this list does not cost, since I read none of the apps beyond section 2: an enrolment page and key store at the edge, and the signing in each of the three apps (footplate on iOS, on Android and on the desktop). They come after bead 2 and before 7.

Lines, non-test. The router: about 400 (bead 1), 850 (2), 460 (3), 500 (7). Yardr: `internal/source` about 220, in new files (`declaration_parse.go` has 32 lines of room, enough for the call into the check); `internal/edgelink` about 250; `internal/cli` about 250, in a new file; `internal/server` about 20, of 591. `internal/store`, `rpc`, `dispatch` and `runner` have no room, and as far as I read the call sites bead 4 needs none there: the transport sits in `source`, so no store line changes. Carrying it in a store field as `SetHostedMint` does would take about 30, and bead 4 would then ask that raise of the week's allowance in its body.
