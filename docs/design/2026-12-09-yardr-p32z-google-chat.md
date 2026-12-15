# Google Chat as a connector: heard at an HTTP address, answered as the app

Design yardr-p32z, proposed 2026-12-09. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

**Not yet tried against Google.** Everything below about Google is read from its documentation on 9 December 2026, and no request was sent to it. Its pages give field tables and no sample of a message event, so the fixtures in the beads are built from those tables. Bead 7 replaces them with bodies recorded from a real app, and tries each point where a page was silent.

**In short.** A connector `google-chat` hears the people who mention a Chat app or message it, and a crew member answers them in the same thread, as that app. It copies the Slack connector. The yard hears by who spoke, maps people to its users by cards, and answers with `yardr reply`. Chat posts each event to an HTTP address and signs it with a token Google made. The yard already checks one token of that kind, for the web view's gateway, so the only new core is a hook scheme `jwt` that reuses that check. It costs about 270 lines, in `internal/hooks`, `internal/source`, `internal/store`, `internal/cli` and a new leaf package that takes over about 330 lines the web view holds today. Everything else is files in `packs/google-chat` and needs no core line. The app answers with a service account key and the scope `chat.bot`, through a mint script after snowflake's. Files come in by `thread.file`. The first version reads no history. Three questions are yours, next, each with my pick.

## Questions for the operator

Three. Each ends with my pick and what it costs.

**1. How do Chat's calls reach the yard, and who checks them?**

Chat posts each event to an HTTPS address and puts a token Google signed in the `Authorization` header. A Chat app made today is a Workspace add-on app (Google's default since July 2025), and its token is an OpenID Connect ID token whose audience is that address and whose `email` is the project's add-on service account. The bead assumed the older kind, which `chat@system.gserviceaccount.com` signs. Section 3.2 says why I build for the new one.

- (a) **A `jwt` hook scheme in core, over Chat's HTTP address.** The receiver checks the token before any program runs, as it does for every scheme. About 270 new lines: `internal/hooks` +100 (of its 492 lines of room), `internal/source` +120 (no ceiling, in a new file, since `hook.go` has 49 lines left), `internal/store` +10 (the hook card's sentence, a grant from this week's allowance), `internal/cli` +8, and a new leaf package that gains about 30 net after it takes over about 330 lines from `internal/web/jwt.go`. The web view already checks a signed token against a cached key set, and that is the costly part. The shaper's count of about 490 holds for a verifier written new. The scheme names no service: the issuer, the audience and the keys address are data in the connector. Pub/Sub push with an OIDC token (c) is the same block, later.
- (b) **Pub/Sub pull, with no public address.** Chat publishes to a topic and the yard calls Google for what is waiting. Nothing needs checking, since the yard's own call to Google brings the answer. But something must call Google every few seconds and feed what comes back into the hook path, and nothing in core does that. A timer tells a person and runs no command (docs/timers.md), and the daemon never polls. The parked yardr-pdmh, a listener the daemon would keep running, is that something, and it has no document yet. My estimate is at least 400 core lines for it, `internal/dispatch` among them, which has no room and would need more than the week has left (about 195). Its design would say. It is also the road to hearing a whole space, which Chat's own events never give.
- (c) **Pub/Sub push with an OIDC token.** The same check as (a), so no more core. It adds a topic, a subscription and a service account to set up. It gains Google's retries until the yard acknowledges, and it leaves the answer body out of the question (section 3.8). A later bead (10) on the same block, not instead of (a).
- (d) **The secret in the address.** The `secret` scheme learns to read its secret from the query string: about 30 lines, `internal/source` +10, `internal/hooks` +15 and `internal/store` +3 for the card's sentence. The secret then travels in every request line, so it may show in the edge's logs and in Google's console, and anyone who learns it can send any body, as any sender, until it is rotated. A header stays out of most logs, and Chat's own token expires within the hour and names one audience, which a leaked address does not. I do not recommend it.
- (e) **A check in the pack.** A normalize script cannot do it, and a verify command run before normalize costs about 130 lines of core and a second kind of verification (section 3.2 says why). It gives up the rule at `internal/source/hook.go:174`, and it puts RSA checks and key caching in shell.
- (f) **A relay the person deploys in their own Google Cloud project.** A Cloud Run function, which Google's own quickstart guards with the invoker role, forwards each event to the yard's hook with an HMAC signature. No core line. It adds a service to deploy and pay for, billing on the project, and a step the yard's cards and tests cannot see. It is the one way to a literal "none".

I pick (a), because it is the only one that keeps Google's proof of origin and the rule that no program sees an unchecked delivery, for lines the yard mostly holds already. *Costs:* about 270 lines of core where your rule would rather have none, and ten of them in `internal/store`. If that is too many, (d) is the floor at about 30 lines and weaker, and (f) is zero lines and the person's to run. Only bead 2 and one block of the declaration change with your answer. Beads 3 to 10 stay as written.

**2. Whose Google Workspace and Google Cloud project does the live proof run on?**

Google says a Chat app needs a Business or Enterprise Workspace account, that anyone who tries it must belong to the same organization, and that each app has its own Cloud project (the quickstart's project has billing on). So some person's domain and project carry the proof, and bead 7 waits for your answer.

- (a) **Yours.** Your own Workspace and a new project made for this. You, or someone you name, set it up once from SETUP.md, which should take under an hour. A bug costs only your time, and you can delete and remake the app. *Costs:* a Workspace seat if you have none, and the hour.
- (b) **The person who asked for the connector.** They use it for real, so they are the best acceptance. But the proof then waits on someone outside the yard, the steps may still be rough when they meet them, and the bodies recorded for the fixtures are their spaces' messages.
- (c) **A Workspace made for yardr's tests.** A spare domain, a project and two users, so one can be mapped to the other. *Costs:* a domain and seats, which later Google proofs (the gws sign-in design yardr-vdxa, the mail attachment bead yardr-wjt3) would also use.

I pick (a) for bead 7, then (b) as the acceptance run: they follow SETUP.md with no help, and each step they cannot do becomes a bead. (c) is worth it once a second Google proof needs live access.

**3. Does the first version read a thread's history?**

`yardr thread show` and `yardr reply --to` need the connector's `thread.read`.

- (a) **No history.** `thread.read` refuses in Google's words and says what would allow it. Hearing, replying and files work, and `reply --to` is refused as Telegram's is. *Costs:* no `thread show` on a Chat thread. A reply needs no read, since the envelope carries its thread.
- (b) **As the person, through their gws login.** A second source in the same connector, minted by the gws login with the Chat read scope (if gws can carry it), which a crew member granted it calls. No core line. It reads every space the person belongs to, not only the ones the app was added to, and it waits on yardr-vdxa, the gws sign-in by card on a hosted yard, still in draft.
- (c) **As the app, with `chat.app.messages.readonly`.** Google says it needs an administrator's one-time approval, that the app is published for that approval, and that it returns public messages only. No core line. A published private app is a heavy step for a thread listing.

I pick (a). Either of the others adds a source or a call later and changes nothing (a) builds.

**Words used below.** A *connector* is a directory under `packs/` that teaches the yard one outside service, and a *source* is the yard's record of that service, declared by one YAML file. A *hook* is an address on the yard, `POST /hooks/<name>`, that takes a source's deliveries, and the *receiver* is the part of the yard that serves it. *Normalize* is the connector's program that turns a verified delivery into an *envelope*, the source-neutral record the yard routes. A *card* is a command or a secret put to a person, who approves or types it. A *mint* is a connector's program that makes a short-lived access token from stored inputs. A *crew member* is one of the yard's always-on agents, and the *yardmaster* is the one that coordinates. The *edge* is the service in front of yards, and a *hosted* yard is one it runs, which takes hooks through the edge and has no open port. On Google's side, a *Chat app* is a program people message and add to *spaces*, and a *thread* is a run of replies in a space. A *Workspace add-on app* is the kind Google now makes for a new Chat app. An *ID token* is a signed token Google issues, and a *JWKS* is the list of public keys it is checked against. A *service account* is a Google identity for a program, with a private key. *gws* is Google's Workspace command line tool, whose login the five other Google connectors mint from.

## 1. The question

mckean's rule for everything Google here is that it comes as a connector, a line or a tool, not as core code (9 December 2026). The yard in question is hosted, and the person on it signs in to Google with gws, so nothing may rely on the edge's own Google connection. The bead asks for Google Chat as a source: a `google-chat` connector after the pattern of Slack, set up by cards, that hears a space, replies as the app, and brings files in. It ends with the beads that build it and the core lines each needs, where none is the aim.

## 2. What exists today

**The Slack connector is the pattern, and most of it is built.** `packs/slack/` holds `pack.yaml`, `slack.yaml`, `slack/normalize` (jq), `slack/thread` (curl and jq), `app-manifest.yaml` and `SETUP.md`. Design yardr-pcxd decided what it hears: mentions and one-to-one messages only, by who spoke (`hear: {field: sender, by: identity}`), with one word per hook for a sender nobody mapped (`hook add --unknown unknown|allow|ignore`), a mapping card, an ignore list, replies by `yardr reply` with the answering crew member's own copy of the credential, and the yardmaster subscribed with `--scope mentions` and `--scope all --where room=dm`. The receiver does all of it (`Receiver.speaker`, `ownMessage`, `ignored` and `HoldIdentity` in `internal/hooks/receiver.go`), so a second connector that hears by identity needs none of it again.

**A hook is checked before any program runs.** `Receiver.serve` (`internal/hooks/receiver.go:111`) reads the hook's secret file on every delivery and refuses an empty one, runs `Declared.Verify` (`internal/hooks/declared.go:185`), answers a declared handshake, removes a body-held secret from the stored copy (`storedBody`, :528), runs `Declared.Normalize` (:606), applies hearing, and records with the dedupe keys. `hookSchemes` is `hmac-sha256` and `secret` (`internal/source/hook.go:59`). The comment at `hook.go:174` is the rule: the signing secret reaches no command, and an unverified body reaches none. Normalize is handed the headers with a `secret`-scheme header removed (rule 11 of docs/contracts/source.md). `putHook` requires a source and a secret file (`internal/store/hooks.go:681`). `hook.go` has 951 of its 1,000 lines.

**The yard already checks a signed bearer token.** `internal/web/jwt.go`, 588 lines, puts the web view behind an auth gateway. It reads a token from a header and checks it against keys fetched from a JWKS address: RS256 or ES256, the issuer, the audience, expiry and not-before with a minute of leeway. It replaces the keys hourly and, for an unknown key id, at most once a minute, it answers 503 when it has no keys at all, and it refuses a redirect to plain HTTP. It uses `golang-jwt/jwt/v5`, which is in go.mod. `internal/web` and `internal/hooks` import neither the other, so that code can move to a leaf both import.

**On a hosted yard the edge carries hooks.** It hands the yard the sender's raw body and headers (docs/edge.md), waits two seconds for the yard's answer, and otherwise keeps the delivery and answers the sender 200 with a body of its own. A queued delivery is checked against the time the edge received it (`WithEdgeReceived`, `internal/hooks/declared.go:125`), so a timestamp window does not fail it. A hook's public address is `hook_public_url` and `/<hook name>`, and `hook_public_url` is `https://<edge>/hooks/<account>/<yard>` on a hosted or connected yard. The router removes only its own gateway header on a dialled yard and passes the sender's others, as far as its code shows.

**A credential that expires is minted.** `credential.mint` lists inputs, and `mint_command` names a program that reads `{inputs, scope}` on stdin and prints `{token, expires_at}`. The core keeps the token in memory until five minutes before it expires (`internal/source/mint.go`). A thread command is handed the inputs of the crew member who acts, so a reply is made with that crew member's own copy (`Declared.threadCredential`, `declared.go:683`), and the scope it passes is the thread id. google-mail's `google-mint` mints from a gws login. yardr-packs `snowflake/snowflake/mint` at d1f2145 builds an RS256 JWT with openssl from a key file and prints the token, with no core line.

**Secrets arrive by card.** `yardr bead ask --secret <source>` writes the mint's input names into the source's env file, `--for-crew` into a crew member's, `--secret-hook` into a hook's secret file. An env file line is `KEY=VALUE`, the rest of the line as written (`internal/store/envfile.go`), so a value of one line needs no quoting.

**Files have a contract.** An envelope may name files (`Envelope.Files`, refs of `{id, name, type, size}`). Once the delivery is kept, the receiver fetches each by the source's `thread.file`, which gets `{ref, dir, max_bytes}` and prints `{path, bytes}`, with the source's credential (`internal/hooks/files.go`, `Declared.File`). Telegram uses it. yardr-wcmq, Slack's files, now in review, uses the same contract, and yardr-wjt3 with yardr-7j0e gives a call the same one for mail attachments.

**Nothing runs on a schedule.** A timer tells a person (docs/timers.md), and the daemon wakes on a committed write and never polls (AGENTS.md). yardr-pdmh, the listener it would keep, is parked and has no document.

**The core's room** (docs/contracts/core.md, measured with `sh .yardr/test sizes`). `internal/hooks` has 3,772 of 4,264 lines. `internal/store` (104,723 on main now), `internal/rpc` (8,117) and `internal/dispatch` (20,189) stand at their ceilings. `internal/server` has 584 lines of room. `internal/source` has no row. This week's allowance had 230 lines left when the bead was written, and main has since drawn 35 of them for yardr-4eb9, which raised `internal/store` to 104,723, so about 195 remain. `pack.API` is 10, and it rises by one for each addition to what a connector may say (docs/pack-api.md).

**Google Chat, as its pages say.**

- *What an app is sent.* A message event comes when someone @mentions the app in a space or sends it a direct message. Slash commands are another trigger. An ordinary message in a space reaches no interaction app. To hear a whole space one subscribes through the Workspace Events API, which publishes to Pub/Sub and needs the subscriber to belong to the space, and for an app an administrator's approval.
- *The body.* New apps are add-on apps since July 2025, whose event is `{commonEventObject, chat: {user, eventTime, messagePayload: {space, message}}}`, with the token repeated at `authorizationEventObject.systemIdToken`. The flat shape (`type: MESSAGE`, `message`, `user`, `space`) is the earlier default. A message has `name` (`spaces/S/messages/M`), `sender` (`name` as `users/ID`, and a `type`), `createTime`, `text`, `argumentText` (the text with the app's mention removed), `annotations` (a user mention names the user and its type, BOT for an app), `attachment[]` and `thread.name` (`spaces/S/threads/T`). An attachment has `contentName`, `contentType`, a `source` of UPLOADED_CONTENT or DRIVE_FILE and, for an upload, `attachmentDataRef.resourceName`. A space has `spaceType` DIRECT_MESSAGE, SPACE or GROUP_CHAT, and `singleUserBotDm` for a direct message with an app.
- *Delivery.* A synchronous app has 30 seconds. After a timeout, a network failure or a non-2xx, Chat "might retry delivery a few times within a few minutes (but this isn't guaranteed)". A 2xx with a payload Chat cannot read is not retried. The pages name no event id, and say nothing on whether a retry repeats identifiers.
- *Checking a request.* The header is `Authorization: Bearer <token>`, an OIDC ID token Google signed. For an add-on app the page says `aud` is the endpoint URL set in the app and `email` is the project's add-on service account, `service-<project number>@gcp-sa-gsuiteaddons.iam.gserviceaccount.com`, and its samples also check `email_verified`. It does not give `iss`, the algorithm or the key address, and says nothing on caching keys, token lifetime, clock skew or whether the token is tied to the body. A standard Google ID token has `iss` `https://accounts.google.com`, RS256, and keys at `https://www.googleapis.com/oauth2/v3/certs`, a JWKS. That is Google's identity documentation and not the Chat page, so bead 7 reads a real token. An app that is not an add-on is signed by `chat@system.gserviceaccount.com`, as an ID token or as a self-signed JWT with the project number as audience, whose keys are a map of X.509 certificates. A bad request is to be answered 401.
- *Calling as the app.* App authentication is a service account. The scope `https://www.googleapis.com/auth/chat.bot` the app can grant itself with no approval, and the `chat.app.*` scopes need an administrator's one-time approval. The exchange is Google's standard one: a JWT with `iss` the account's address, `scope`, `aud` `https://oauth2.googleapis.com/token`, `iat` and an `exp` at most an hour on, signed RS256, posted form-encoded as `grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer` with `assertion`, answering `access_token` and `expires_in`. The Chat pages never mention `sub`.
- *Messages.* `spaces.messages.create` takes `requestId`, which "makes the request idempotent" so the same id returns the existing message, and `messageId`, a custom id that begins `client-` and holds up to 63 lowercase letters, digits and hyphens, unique in the space and set only at creation. A reply into a thread sends `thread.name` in the body and `messageReplyOption` in the query. Left out, the option starts a new thread and ignores the one named. `REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD` replies, and starts a new thread if that fails. `REPLY_MESSAGE_OR_FAIL` returns NOT_FOUND instead. A message is at most 32,000 bytes. `spaces.messages.get` takes the client id in place of the message id, with `chat.bot`. `spaces.messages.list` takes app authentication only with `chat.app.messages.readonly` and an administrator's approval, returns public messages, and filters by `thread.name`. The pages do not say that a `thread.name` reply works as the app, or that `chat.bot` can get the app's own message in a space.
- *Files.* `media.download` (`GET https://chat.googleapis.com/v1/media/{resourceName}?alt=media`) takes `chat.bot` or a user scope, and the resource name is `attachmentDataRef.resourceName`. An attachment's `downloadUri` is for people: Chat apps "shouldn't use this URL". No size limit is stated.
- *Setup.* A Business or Enterprise Workspace account, everyone who tries the app in the same organization, a Cloud project of the app's own. The app's connection settings take an HTTP endpoint URL, Apps Script, Dialogflow or Cloud Pub/Sub. Visibility is for named people and groups, five addresses while an administrator's allowlist is on. A private app is found by its name under New chat.

## 3. The proposal

### 3.1 The connector

```text
packs/google-chat/pack.yaml                # name: google-chat, kind: source, setup: SETUP.md, api: the number bead 2 adds
packs/google-chat/google-chat.yaml         # the declaration, below
packs/google-chat/google-chat/normalize    # an add-on event to the envelope (jq)
packs/google-chat/google-chat/thread       # reply, posted, read, file (curl and jq)
packs/google-chat/google-chat/chat-mint    # a service account key to an access token (openssl, curl, jq)
packs/google-chat/SETUP.md
```

It lives in the yard's `packs/`, embedded in the binary, and not in yardr-packs. A yard applies it by name on a card (`connector apply google-chat`), and a hosted yard has no checkout to apply a directory from. Slack and the five Google connectors live there too. Its name goes on the `//go:embed` line of `packs/packs.go` and in the list `packs/packs_test.go` pins. It is not one of the five that share a gws login: it needs none, and docs/google.md will say so (bead 6). Nothing in it uses the person's gws login or the edge's Google connection. The app signs in with its own service account.

The declaration, where it differs from Slack's in kind:

```yaml
name: google-chat
about: Mentions of a Google Chat app and messages to it, answered in their threads as that app.
base: https://chat.googleapis.com
credential:
  env: GOOGLE_CHAT_TOKEN
  header: "Authorization: Bearer {credential}"
  mint:
    - name: GOOGLE_CHAT_CLIENT_EMAIL     # the key account's address, no secret
      secret: false
    - name: GOOGLE_CHAT_PRIVATE_KEY      # its private key, typed unseen
  mint_command: [google-chat/chat-mint]
needs:                                   # as google-mail names gws
  - { program: openssl }
  - { program: curl }
  - { program: jq }
calls:                                   # a source with a base and a credential has a call, and this is its check
  spaces: { kind: read, request: { method: GET, path: /v1/spaces }, ... }   # spaces.list takes chat.bot
check: spaces
hook:
  verify: ...                            # section 3.2
  bodies: unique
  untimed: true
  normalize: [google-chat/normalize]
  keys: [channel, sender, room]
hear: { field: sender, by: identity }
thread:
  reply:  [google-chat/thread, reply]    # in {thread, parent, body, key}, out {id}
  posted: [google-chat/thread, posted]   # in {thread, key}, out {id} or {}
  read:   [google-chat/thread, read]     # refuses, section 3.4
  file:   [google-chat/thread, file]     # in {ref, dir, max_bytes}, out {path, bytes}
```

Hearing, mapping, the unmapped-sender word, the ignore list and what a mapped person's line weighs are Slack's, unchanged. They are about people and trust, not about the service, and you decided them for Slack (asks 6542 to 6548, in yardr-pcxd). I carry them over and ask nothing again. A hook's word is changed by making the hook again. The yardmaster is subscribed as for Slack, `--scope mentions --where type=message` and `--scope all --where type=message --where room=dm`.

### 3.2 How Chat's calls reach the yard, and how they are checked (question 1)

This section is written for my pick in question 1. Chat posts to `<hook_public_url>/google-chat`, which on a hosted yard is `https://<edge>/hooks/<account>/<yard>/google-chat`, and the person pastes that address into the app's connection settings as its HTTP endpoint URL. The hook is made as Slack's is, by a secret card and then a hook card. The block that changes with the answer to question 1 is `hook.verify`:

```yaml
verify:
  scheme: jwt
  token: { header: Authorization, prefix: "Bearer " }
  jwks: https://www.googleapis.com/oauth2/v3/certs      # fetched over HTTPS and kept
  issuer: [https://accounts.google.com, accounts.google.com]
  audience: "{hook_url}"                                # hook_public_url, a slash, the hook's name
  claims: { email: "{secret}", email_verified: true }   # {secret} is the hook's secret file
  strip:                                                # the body repeats the token, and may hold the person's own
    - authorizationEventObject.systemIdToken
    - authorizationEventObject.userIdToken
    - authorizationEventObject.userOAuthToken
  delivery: { body: chat.messagePayload.message.name }
```

The receiver checks, in this order, and answers the first that fails:

1. The header holds `Bearer` and a token of three parts. Anything else is 401 before a key is read.
2. The token names RS256 or ES256 and a key id. The key set comes from the declared address, is kept in memory, is replaced after an hour and, for an unknown key id, at most once a minute. With no key fetched and none kept the answer is 503, so Chat retries. It is not 401.
3. The signature, the issuer, the audience, and expiry and not-before with a minute of leeway. A delivery that came down the link from the edge's queue is judged at the time the edge received it.
4. The declared claims. `email` must equal the hook's secret file, which holds the add-on service account's address, and `email_verified` must be true.
5. Then the body without the tokens, the delivery id from the body, and normalize, handed no `Authorization` header.

The `email` claim has to be per hook. Any Google service account can ask Google for an ID token for any audience, and any Chat app can point its endpoint at any address. Without the exact address, a stranger's app aimed at this one passes the signature, issuer and audience checks, and a message it sends is heard as an unmapped sender. With it, only the app's own project does. That address is no secret, but it is the one value a hook keeps per hook, so it goes in the file a hook already has, on a secret card. The audience is derived, so that no second value needs typing. If `hook_public_url` is unset, the hook refuses every delivery with a 503 that says so.

What the check does not give is a tie between the token and the body. Google's page does not say there is one, and a token is good for about an hour. Whoever captures a live token can send any body with it until it expires, and the edge sees every token it carries. That holds for every bearer token, and for the edge's own replay limit with timestamps (docs/edge.md). The exact `email` and audience are what keep a stranger's app out, not what keep a captured token out.

The tokens come out of the stored body because the add-on body carries them: the one Google signed, and, where an event has them, the person's own ID and access tokens, which the connector does not use. The `secret` scheme already removes a body-held secret from the stored copy, the dedupe hash and normalize's input. `strip` generalizes that. A retry brings a fresh token, so a body that kept it would hash differently each time.

**Why a pack-side check cannot stand in.**

- *Order.* The receiver verifies, and then runs normalize. A check inside normalize runs after the body was handed to a program, which is the rule at `internal/source/hook.go:174`. That rule is what makes it safe to leave `/hooks/<name>` open to the internet: a request that fails costs the yard a comparison and no process.
- *Failing open.* The receiver records whatever a normalize returns that has a type. A check in shell that has a bug records a forged message. A normalize that refuses exits non-zero, and the receiver answers 400, which Chat retries as it does any non-2xx.
- *A separate command.* A verify command run before normalize, handed only the header, avoids the first two. It still runs a program on bytes a stranger chose, for every request. Making that safe (a charset filter, a time limit, a bound on how many run at once) is about 130 core lines and a second kind of verification, and the RSA check and the key cache would be shell. The `jwt` scheme costs about 140 lines more and keeps the rule.

**What each other answer changes.** Under (d) the block becomes `scheme: secret` with the secret read from the query, and bead 2 is the 30 lines. Under (f) the hook is an ordinary `hmac-sha256` hook and bead 2 is not built, while a relay directory joins the connector. Under (b) bead 2 waits for yardr-pdmh. Under (c) the same block serves a second hook, bead 10.

**The earlier app kind is left out** (section 4). It has other claims, a flat body and keys in X.509 form. A new app is not made that way by default.

### 3.3 Replying as the app

- *The credential.* A service account made in the app's project, with a key. Two values reach the yard: the account's address, `client_email`, and `private_key`, which is a PEM with `\n` written out as two characters. Each is one line, so each is one env file line. They arrive on cards, never in git or a note. Cards write them to the source's env file (`--secret google-chat`), which is what `yardr source check` and the file fetches read, and to the answering crew member's (`--secret google-chat --for-crew yardmaster`), because `yardr reply` runs with that crew member's own copy. The card says to copy each value as it stands in the key file, between its quotes. A Google organization can forbid making a service account key (an organization policy, `iam.disableServiceAccountKeyCreation`, which newer organizations may start with), and then the person's administrator lifts it for the project. Where that cannot be done this connector cannot answer, and bead 7 reports whether it stood in the way. Two Google service accounts are in play and must not be mixed. Google's add-on account sends Chat's requests, and its address goes in the hook's file. The app's key account answers, and its key goes on these cards.
- *One credential per source.* One key account is one Chat app, and one Chat app is one source. Every crew member who answers speaks as that app. A key that is in a crew member's environment can only act as the app in the spaces it was added to, and read what the app reads there, which is less than a person's gws login reaches. SETUP.md says so beside the card.
- *The scope.* `https://www.googleapis.com/auth/chat.bot` and no other. It is self-granted, with no administrator. The mint ignores the scope the core hands it, which for a thread command is the thread id, as `google-mint` does.
- *The mint.* `chat-mint` reads `{inputs, scope}`, builds the header `{"alg":"RS256","typ":"JWT"}` and the claims `iss` the account's address, `scope` `chat.bot`, `aud` `https://oauth2.googleapis.com/token`, `iat` now and `exp` an hour on. It signs with openssl from a key it never writes to an argument or a file that outlives it, posts the form to `${GOOGLE_TOKEN_ENDPOINT:-https://oauth2.googleapis.com/token}` through curl with the form on stdin, and prints `{token, expires_at}` from `expires_in`. The override takes a loopback address only, as `google-mint`'s does, so no key is ever sent anywhere else. It prints neither the key nor the assertion, and no `sub` goes in the claims. It is snowflake's mint with another claim set and an exchange added.
- *Reply.* `POST /v1/spaces/{S}/messages` with `messageReplyOption=REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD`, `requestId={key}` and `messageId=client-{key}`, and the body `{text, thread: {name}}`. `S` is the thread id up to `/threads/`. The key is the UUID the store made for this reply, 43 characters with the prefix, inside the 63 Chat allows and made only of lowercase hex and hyphens. `requestId` makes a retried create return the existing message, so a reply run again after a lost answer is posted once. That is better than Slack and Telegram can say. I choose the fallback option so an answer is never lost to a deleted thread, and the cost is that it then starts a new thread. If Chat refuses `requestId` and `messageId` together, the script drops `messageId` and `posted` answers `{}`.
- *Posted.* `GET /v1/spaces/{S}/messages/client-{key}`: 200 answers `{id: <message name>}`, 404 answers `{}`. A 403 also answers `{}`, since the pages list `chat.bot` for get but do not say it reaches the app's own message in a space, and `requestId` already keeps the retry from posting twice.
- *Limits.* A message is at most 32,000 bytes. The script refuses a longer body whole and does not cut it.

### 3.4 Reading (question 3)

This section is written for my pick in question 3. `thread.read` exits with a reason and prints no list: "google-chat: the app reads a space's messages only with chat.app.messages.readonly, which needs an administrator's approval". `yardr thread show` prints that, and `yardr reply --to` is refused as Telegram's is. A refusal says why, where an empty list would read as an empty thread. Plain `yardr reply` needs no read, because normalize sets the envelope's `parent` to the thread name.

### 3.5 Threads, ids and retries

Normalize maps an add-on message event to the envelope as follows. Any other body is answered as `type: event`, which matches no subscription and offers no mapping card, as Slack's does, since a non-zero exit would be answered 400 and retried.

| envelope | from |
|---|---|
| `type`, `action` | `message`, `create` |
| `actor.id`, `actor.name` | the sender's id without `users/`, and its display name |
| `thread.id`, `parent` | `message.thread.name`, for example `spaces/AAAA/threads/BBBB`, both |
| `message` | `message.name` |
| `text` | `message.text`, cut to 500 runes by the core, and `[file]` where there is no text |
| `mentions` | `app` where an annotation mentions a BOT user, and the other mentioned users' ids |
| `fields.channel` | the space name, `spaces/AAAA` |
| `fields.sender` | the sender's id without `users/`, the field hearing reads |
| `fields.room` | `dm` for `singleUserBotDm` or a `spaceType` of DIRECT_MESSAGE, else `channel` |
| `files` | each uploaded attachment, section 3.6 |

The yardmaster's identity is `yardr crew identity yardmaster --source google-chat --key app`. It is a key because Chat has no call that says who the app is, as Slack's `auth.test` does, so there is no id to look up. The constant is right because Chat sends an app only the messages that mention it and its direct messages, so a mention in an event is a mention of this app. A person is mapped by `yardr user identity ada --source google-chat --id <number>`. The mapping card shows the number, the space and 80 characters of the message, so it is as opaque as Slack's. The pages list no event for an app's own messages, so there is no echo to drop. Bead 7 checks that.

**What `bodies` and `delivery` say for Chat's retries.** Chat may send an event again after a timeout or a non-2xx, and the pages do not say whether the copy keeps its identifiers. The yard drops a copy in two ways. The message's name is the delivery id, so the same message again is the same delivery. And the body, once the token is taken out, hashes the same as its first. So `bodies` is `unique`: no two events share a body, since each carries a message name and a time. A body that is no message names no message, has no delivery id and is dropped by its hash alone. `bodies: repeat` would refuse those events with a 400, because a source whose bodies repeat takes no delivery that names none, and Chat would retry them.

### 3.6 Files

The contract is the one in section 2, `thread.file`, and the Chat command is its `file` case. It runs `GET https://chat.googleapis.com/v1/media/{resourceName}?alt=media` with the app's token, with curl's `--max-filesize` set to `max_bytes`, since the pages state no size and an attachment carries none. It writes `dir/<a name made from a hash of the id and the extension of the file's name>` and prints `{path, bytes}`. It leaves nothing behind on a failure. Normalize skips an attachment whose source is DRIVE_FILE, since its bytes are Drive's and need Drive's API with a person's login. The shared piece is the `{dir, max_bytes}` to `{path, bytes}` contract. yardr-wcmq uses it for Slack through `thread.file`, and yardr-wjt3 through yardr-7j0e for a call. Chat needs the first, since the receiver fetches the files of a delivery it keeps. No core line.

### 3.7 Setup by cards

The yard side is cards the whole way. The steps that are not are named as the person's: Google's pages in a browser, and adding the app to a space. Google gives the yard no call that makes a project, an app or a key.

1. **Apply the connector, on a card.** `R: connector apply google-chat`, shown whole with its scripts' checksums, as Slack's is. The card shows the declaration file as it stands, so the keys address the yard will fetch from is on it.
2. **The public hook address, on a card if it is not set.** `settings set hook_public_url …`. On a hosted or connected yard the edge connection sets it (docs/edge.md).
3. **The app, in a browser.** In a Google Cloud project, enable the Chat API and configure the app: a name, interactive features on, "Join spaces and group conversations" if wanted, the HTTP endpoint URL `<hook_public_url>/google-chat`, and visibility for the people who will use it. Save, and copy the service account address the connection settings then show. It is Google's add-on service account, `service-<project number>@gcp-sa-gsuiteaddons.iam.gserviceaccount.com`.
4. **The hook's value, on a secret card.** `--secret-hook google-chat --source google-chat`, typed with that address. The card's context says it is no secret and is the one value the hook keeps.
5. **The hook, on a card.** `hook add google-chat --source google-chat --unknown unknown`, the word decided for Slack, for the whole app.
6. **The key account, in a browser.** In the same project, a service account with a JSON key. Google's pages name no role for `chat.bot`, and bead 7 confirms that.
7. **The credential, on two secret cards.** `--secret google-chat`, which asks both mint inputs, then `--secret google-chat --for-crew yardmaster` for the same two, then `yardr crew restart yardmaster`. `yardr source check google-chat` proves the key by minting once the declaration names a check call, which bead 7 settles.
8. **The identity, on a card.** `crew identity yardmaster --source google-chat --key app`.
9. **The subscriptions**, which the yardmaster makes from its pane, as for Slack.
10. **The app into a space, in Chat.** Search the app's name under New chat for a direct message, or @mention it and choose Add to space. A mention then lands in the yardmaster's inbox:

```text
5210 12-09 18:02  hook (mentioned) google-chat message create by ada (1180…): @Yardr can the shed land on Monday?
```

and `yardr reply 5210 -` answers in that thread.

What is not a card, in one list: the Cloud project, the app, the service account and its key (a browser), adding the app to a space (Chat), and, on a yard with no edge, a public address reaching `hook_addr`.

### 3.8 Testing (question 5 of the bead)

Every stand-in is small and local, and none touches Google.

- *A signer and a key server.* A test helper makes an RSA key pair, serves its public key as a JWKS on a loopback address, and signs tokens with chosen claims. The matrix for the verifier: a valid token; expired; not yet valid; another issuer; another audience; another project's email; an unverified email; `alg` none; HS256 signed with the public key as the secret; an unknown key id (one refetch, then 401); a rotated key; the key server down with keys kept (still verifies) and with none kept (503); a delivery older than the token's life, judged at the time the edge received it; and the token absent from the stored body and from normalize's input. The reader's refusals go in the same bead.
- *A token endpoint.* It checks the mint's assertion against the key account's public key (`iss`, `scope`, `aud`, an `exp` within an hour of `iat`) and answers `{access_token, expires_in}`. The mint reads `GOOGLE_TOKEN_ENDPOINT` only for a loopback address.
- *A Chat API.* On loopback: `messages.create` with `requestId` replay, so the second call returns the first message, thread replies and the fallback, `get` by client id, `media` download with and without a size, and a 401, a 403 and a 404 each.
- *Bodies.* Written from Google's field tables: a direct message, a mention in a space, a reply in a thread, an upload, a Drive file, an added-to-space event, a slash command and a message with no text, each with its golden envelope.
- *The walk.* In an isolated yard (`contrib/isolated-yard`, every command as `D/e`), the stand-in posts a signed event to the hook, the inbox line appears, and `yardr reply` makes the stand-in see a create in that thread.

The tests that run a stand-in server run once under `go test -race`. What none of this proves, and bead 7 tries by hand on a real Workspace:

- that Google's real token carries the issuer, audience and email assumed, and that its audience is exactly `hook_public_url` and the hook's name;
- that the `Authorization` header survives the edge on a hosted yard;
- that Chat accepts the receiver's answer bodies (`{"seq":7}`, `{"dropped":true}`, the edge's answer for a queued delivery). An add-on app's answer is an action or empty, and Google says only that a 2xx it cannot read is not retried. It may show the person an error under their message;
- that a `thread.name` reply works as the app, that `chat.bot` can get the app's own message, and that `requestId` with `messageId` is accepted;
- that `spaces.list` works as the check call, and that `media.download` works for an upload in a space and in a direct message;
- that the key account needs no role, and whether the organization let the person make its key;
- the real body of each kind of message, which replaces the fixtures.

## 4. Left out

- **Building any of it.** The beads below do.
- **The earlier Chat app kind.** An app that is not an add-on has a flat body, is signed by `chat@system.gserviceaccount.com` as an ID token or as a self-signed JWT with the project number as audience, and for the second publishes its keys as X.509 certificates. It would be a second hook with its own `verify` block and a normalize case, and the certificate form would add about 25 lines to the leaf. New apps are not made that way by default, so it waits for someone with one.
- **Hearing every message of a space.** Chat sends an app only mentions and direct messages, as Slack's decision already settled. The Workspace Events API publishes every message of a space to Pub/Sub, to a subscriber who belongs to it, and an app needs an administrator's approval. It is the case for yardr-pdmh's listener, not for this connector.
- **Pub/Sub, push or pull.** Push is bead 10. Pull waits for yardr-pdmh.
- **History.** Question 3.
- **Speaking first and telling a person.** There is no `post` call and no `notify` key. The wish is to be answered in the thread, and a `post` is a write granted by name, which a later bead adds.
- **Cards, dialogs, buttons, slash commands, reactions, edits, deletes and App Home.** Each is answered as `type: event`, which matches no subscription.
- **Sending a file out in a reply.** Chat's upload flow needs more than `chat.bot`.
- **A Drive file in a message.** Its bytes are Drive's, fetched with a person's login.
- **Chat through the edge's Google connection.** The bead excludes it.
- **A second app per yard.** One source is one app.
- **The sender's name on the mapping card.** The event carries a display name, but the card has no place for it, and showing it is a store change where `internal/store` has no room. A small bead if the numbers prove too opaque.
- **Per-space policy.** As for Slack, a subscription's `--where channel=` is the finer grain.

## 5. Open questions

They are at the top of this document, so a phone reader meets them first.

## 6. The beads it would become

In the order they would land. Lines are estimates. Bead 4 follows bead 3, since both edit the declaration and the pack's tests. Bead 7 waits for your answer to question 2.

**1. yardr: Move the web view's token-key code into a leaf package.**

- *Goal:* a leaf package `jwtkeys`, which fetches a key set from a JWKS address, keeps it and replaces it, and checks a token against it with an issuer, an audience, a leeway and a clock the caller gives. `internal/web/jwt.go` calls it. No behaviour changes. The name is the builder's.
- *Look:* `internal/web/jwt.go` (`jwtVerifier`, `keyFor`, `refreshIfDue`, `fetchKeys`, `parseJWKS`, `jwkRSA`, `jwkEC`, `peekToken`, `invalidWhy`) and its tests `jwt_test.go`, `jwt_jwks_test.go` and `jwt_redirect_test.go`. AGENTS.md lists packages, and the Layers section of docs/contracts/core.md lists them by layer, which `TestLayersMatchCode` and the leaf list in `arch_test.go` hold.
- *Done when:* the web's JWT tests pass unchanged or move with the code and pass; the leaf imports no yardr package; `internal/web/jwt.go` shrinks by about what the leaf gains; AGENTS.md and the Layers section (the leaf list and the counts) name the leaf, since a change that adds a package says so in the same commit.
- *Lines:* product +340 and -310, tests +95 (the clock the caller gives, and the leaf list in `arch_test.go`), docs +12. *Core:* none, since neither package has a row in the ceilings table. *Depends on:* nothing. Small.

**2. yardr: Let a hook verify a signed bearer token, scheme `jwt`.**

- *Goal:* section 3.2's block for any declared source: the reader, the check, the `{hook_url}` and `{secret}` placeholders, `strip`, and the words on the hook card and in `hook list`.
- *Look:* `internal/source/hook.go` (`hookSchemes`, `hookVerify`) and a new `hookjwt.go`; `internal/hooks/declared.go` (`Verify`, `storedBody`, `Normalize`, `WithEdgeReceived`) and `receiver.go` (`serve`); `internal/store/runask_source.go:hookSays` and `internal/cli/hooks.go:verifyLine`, which both describe a hook's verification; docs/integrations.md ("What the service sends in" and Gaps item 3), docs/pack-api.md (the next free API number, since yardr-7j0e plans 11), docs/contracts/source.md rule 11.
- *Done when:* the matrix of section 3.8's first bullet passes against the stand-in signer; a hook whose `hook_public_url` is unset refuses with a 503 that says so; the reader refuses an unknown placeholder, a non-HTTPS `jwks`, an `issuer` list that is empty and a `claims` value that is neither text nor a boolean; `scheme: jwt` with `signed`, `signature`, `algorithm`, `key` or `timestamp` is refused; the hook card and `hook list` say what the scheme checks; normalize is handed no `Authorization` header and no stripped field, and the contract page has a rule and a test for it; a refusal says which claim failed and shows the audience the token named, in the hook's rejection record, so a mistyped endpoint address is found in one look; a connector that names the scheme says the new `api:` number, and an older yardr refuses it with the cause.
- *Lines:* `internal/hooks` +100 (room 492), `internal/source` +123 (no ceiling), `internal/store` +10 (at its ceiling, so a grant of 10 from the week's allowance, which the bead's commit raises the row for and names in docs/contracts/core.md), `internal/cli` +8, tests +650, docs +90. *Depends on:* 1. Medium.

**3. yardr: The connector hears: declaration, normalize and the setup of its hearing half.**

- *Goal:* `packs/google-chat` without the mint and the thread script: `pack.yaml`, the declaration with the `jwt` block, `normalize`, and SETUP.md steps 1 to 5 and 8 to 10 of section 3.7.
- *Look:* `packs/slack/` and `internal/hooks/slack_pack_test.go` for the pattern, `packs/packs.go` and the list in `packs/packs_test.go`.
- *Done when:* each body of section 3.8 normalizes to its golden envelope, including a body with no message, which is `type: event`; the declaration passes `yardr connector check`; a stand-in signed delivery is heard from a mapped sender and held on a mapping card from an unmapped one; no `room` of `group` is promised; the connector's name is on the embed line and in the pinned list.
- *Lines:* pack files +220, tests +450, SETUP.md +130. *Core:* none. *Depends on:* 2. Medium.

**4. yardr: The connector answers as the app: the mint, the thread script and the credential cards.**

- *Goal:* `chat-mint`, `thread` with `reply`, `posted` and a `read` that refuses, the `credential` and `needs` of the declaration, and SETUP.md steps 6 and 7.
- *Look:* yardr-packs `snowflake/snowflake/mint` at d1f2145 and `packs/google-mail/google-mint` for the contract and the loopback override, `packs/slack/slack/thread` for the script's shape and `internal/hooks/slack_pack_test.go` `TestSlackPackThread`, `packs/google_mint_test.go`.
- *Done when:* against the stand-in token endpoint the mint prints a token whose assertion verifies against the key account's public key, with the claims of section 3.3 and no `sub`, and prints neither the key nor the assertion; a refused key, a missing input and a non-loopback `GOOGLE_TOKEN_ENDPOINT` are each refused with one fixed line; against the stand-in Chat API a reply is posted in the thread with the key as `requestId`, run again it posts once, `posted` answers `{id}` and `{}`, and a body over 32,000 bytes is refused whole; `read` exits with its reason; the key reaches no argument list the stand-in records; and the two secret cards parse.
- *Lines:* pack files +300, tests +600, SETUP.md +90. *Core:* none. *Depends on:* 3. Medium.

**5. yardr: The connector brings files in.**

- *Goal:* the `file` case of `thread`, and `files` in normalize.
- *Look:* `packs/telegram/telegram/thread` `get)`, yardr-wcmq's `file)` for Slack if it has landed, `internal/hooks/files.go`.
- *Done when:* against the stand-in a message with an upload reaches the yard as a blob through `thread.file`, an upload over `max_bytes` is refused with nothing left behind, a Drive file is skipped, and the token reaches no argument list.
- *Lines:* pack files +70, tests +200, docs +15. *Core:* none. *Depends on:* 4. Small.

**6. yardr: The walk in an isolated yard, the stand-ins, and the words.**

- *Goal:* the stand-in Chat (the signer, the key server and the API of section 3.8) beside `internal/standin`, the walk, and the docs.
- *Look:* `internal/standin/`, `contrib/isolated-yard/README.md`, docs/integrations.md ("Slack, where it differs"), docs/crew.md ("What a line weighs"), docs/google.md.
- *Done when:* the walk of section 3.8 passes with `command -v claude` naming the stand-in and an empty agent list before it; docs/integrations.md has a "Google Chat, where it differs"; docs/crew.md gives a Chat line the same weights as Slack's; docs/google.md says the Chat connector is not one of the five that share a gws login.
- *Lines:* product +250 (the stand-in), tests +150, docs +155. *Core:* none. *Depends on:* 3, 4 and 5. Medium.

**7. yardr: Prove Chat by hand on a real Workspace.**

- *Goal:* try on a real app what the gate could only try on stand-ins, and mark the connector verified or say what failed.
- *Look:* section 3.8's list of what the stand-ins do not prove.
- *Done when,* with the run's output on the note and what it did not cover: each point in that list is tried and its answer is on the note; recorded bodies replace the written fixtures and the goldens are rerun; where `spaces.list` works as the app, the declaration gains it as its check call; and whoever owns the Workspace has followed SETUP.md from a clean yard with no help, each step they could not do filed as a bead. Where Chat refuses the receiver's answer body, bead 8 is made. *Depends on:* 6 and your answer to question 2. Small to run, and it needs a person.

**8. yardr, only if bead 7 finds Chat refuses the answer body: let a declaration say what a hook answers.**

- *Goal:* `hook.answer`, a fixed JSON body the receiver sends for a delivery it keeps, drops or finds repeated, in place of `{"seq":N}`.
- *Lines:* `internal/source` +25, `internal/hooks` +20, tests +100, docs +15. *Depends on:* 7. Small.

**9. yardr, later: Read a Chat thread as the person.**

- *Goal:* question 3 (b), a second source in the connector, minted from the gws login, with `spaces` and `messages` calls a crew member is granted.
- *Lines:* none in core. *Depends on:* yardr-vdxa, and your wish for it.

**10. yardr, later: Chat's events by Pub/Sub push, with the same check.**

- *Goal:* question 1 (c), a second hook of the connector that reads a pushed body's `message.data`, with the same `jwt` block and the push service account's address as its value.
- *Lines:* pack files +150, tests +250. *Core:* none. *Depends on:* 3 and 7.

**Core packages.** `internal/hooks` about +120 (100 in bead 2, 20 in bead 8 if made; room 492). `internal/source` about +148 (123 and 25). `internal/store` +10, a grant from this week's allowance. `internal/cli` +8. The new leaf and `internal/web` move about 330 lines and net about +30. `internal/rpc`, `internal/dispatch`, `internal/runner`, `internal/server`, `internal/yards` and `internal/notify` do not change. No ceiling rises except that grant, so nothing above has to wait for next week.

**Deploying.** The connector says the `api:` number bead 2 adds, so a yard built before it refuses `google-chat` with the cause, and a yard built after it takes the connector by `yardr connector apply google-chat` on a card. The hook cannot verify until bead 2 is in the yard's build, so the connector's setup cards come after `yardr upgrade`.
