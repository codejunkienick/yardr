# The core

This page is the norm for what the core is and what may import what. It
states the rule that puts a file inside or outside the core, the core's
types, the split of `store.API`, the layers of `internal/`, the import
rules, the line ceilings of the packages that hold core code and the names
the core may not name. The Rules table names the check of each rule.
`TestImportRules` and `TestLayersMatchCode` in `arch_test.go` (package main,
at the repository root) hold the code to the import rules and the layers,
`TestCorePackagesKeepUnderTheirCeilings` in `ceilings_test.go` holds each
package to its ceiling, and `TestCoreNamesNothingOnTheList` in
`corenames_test.go` holds the code to the list of names. The page and its
checks change together, so a new import that breaks the rules, a package
that outgrows its ceiling or a new hit of a listed name fails the gate. The
contracts at the core's edge each have a page beside this one, listed under
The contracts, with a Rules table of the same form.

## What is core

The core is the part of yardr that the contracts are written around. The
how-and-what is everything else. Two questions put a file on one side. They
are written for Go, and the end of this section says how they place every
other kind of file.

**Q1. Does it keep, deliver or move a record of the yard?** A record is a
bead, note, ask, answer, event, mail, session, flow, route, group, depot,
source record, peer record, user, device, timer or setting. Keeping means
storing it, migrating it and deciding who may change it. Delivering means a
subscriber, an inbox or a push learning of it. Moving means the flow engine
taking a bead from stage to stage, or the dispatch pass starting, watching
and ending a session through the runner interface. A subscription, a
preview and a delegation are not in the list of records, because each has a
part that is how-and-what. The two lists below sort them by part.

**Q2. Does it know something that changes when something outside yardr's
own model changes?** That means a harness program and its versions,
herdr's commands, a service's API, the words, flags or sentences of one
yardr command, or the layout of one page, window or terminal view.

A file is **core** when Q1 is yes and Q2 is no. It is **how-and-what** when
Q2 is yes. A file where both answers are no is a **library** (config,
version, otel, yardkey, the rpc transport). A library sits with whoever
imports it, and with the core when the core imports it. Device enrolment
(`internal/store/devicepair.go`) is a library, as the pairing wire between
yards is.

By this rule these are core:

- the store's transaction, bucket and event machinery
- beads and their gates
- notes, asks and answers as data (the `Ask` record, approve, put aside, decline, take back)
- the carry record that an approved command waits in (`internal/store/carry.go`)
- mail and notifications
- sessions and claims
- flows and their moves
- routes and groups as records
- the permission gates (`policy.go`)
- migrations
- the dispatch pass
- the runner interface
- peering as delivery
- the store API with its socket
- timers (`internal/store/timers.go`)
- subscriptions as generic delivery state
- the preview registry, its states and its two permission gates (`internal/store/previews.go`, `previewwatch.go`, `previewpolicy.go`)
- the delegation gate and its kept record (`internal/store/delegation.go`'s gate, `delegation_repo.go`, `delegation_view.go`)
- the device record (`internal/store/devices.go`)

These are how-and-what:

- harness knowledge in any package
- the herdr runner (`internal/runner/herdr`), which reaches herdr, an outside program
- every run-ask row's parser, card sentences and run
- line, connector and frame content and the import planner
- the provider logic of source declarations
- the web pages, chat and the wording of mcp's tools
- doctor
- onboarding (`init`, `setup`, `guide`)
- upgrade and release
- the daemon's housekeeping passes that know about the machine (`internal/dispatch/gocache.go`, `internal/diskkeep`, `internal/dispatch/telemetry.go`)
- the per-source parts of `internal/store/subscriptions.go` (who a crew member is in a source, the `--where` matching)
- the preview supervisor (`internal/preview/preview.go`)
- delegated line and connector imports (`internal/store/delegation_pack.go`, `delegation_pack_record.go`, `delegation_pack_target.go`)
- ETA cells (`internal/store/eta.go`)

Three of these stand on a side the code does not show yet:

- The per-source parts of subscriptions still sit in
  `internal/store/subscriptions.go`, beside the generic state, and moving
  them out is **planned**.
- The core still writes ETA cells inside a bead's move, and taking them out
  of it is **planned**.
- Device enrolment still sits in the store, and moving it out is
  **planned**.

### Where the rule cannot decide

Seven cases are mixed. Each holds both sides in one file, so the rule sorts
it by function and gives the file no single side.

1. **The run-ask machinery.** Proposing, approving, re-drawing and
   staleness are core, because an approval moves state. The rows are
   how-and-what, because each knows one command's words. Both are written
   into the same functions, and `approveAsk` calls a row's `card` and `run`
   inside the core's write.
2. **Routing by quota.** `Route.Choose` is core. The quotas it judges by
   come from a harness subscription's limits (`internal/limits`,
   `dispatch/quota.go`, `dispatch/harness_limits.go`), which is
   how-and-what. `Route.Quotaed` and `Route.Gated` depend on which groups
   start agents, a fact about the runner.
3. **Reads shaped for one view.** `line.go`, `flowsboard.go`, `flowmap.go`
   and `decisions.go` in `internal/store` assemble records (core) in the
   shape of one footplate window or web page (Q2). They live in the store
   because the read must be consistent in one transaction.
4. **The prompt a session is given.** Choosing the stage file is core.
   Reading a brief for one harness is how-and-what. The lookup is
   `promptlook.go` in the store, which says in its first lines that it is
   there because the Line read is built in the store and the store cannot
   import the runner.
5. **Peers.** Peer records, the outbox and settlement are core, because
   they are delivery to another yard. The wire format, signing and sealing
   are a contract (`peer.md`).
6. **The dispatch harness passes** (`internal/dispatch/harness*.go`). They
   ride the core's pass and record on the core's session handle, but what
   they match is harness output.
7. **Housekeeping.** Backups and pruning of the store are core (Maintenance,
   under The split of `store.API`). GOCACHE rotation and the disk floor are
   how-and-what, although `dispatch` runs them.

### Files that are not product Go

The same two questions place every other file, with one rule for each kind.

- **A test file** (`*_test.go`) takes the side of the code it tests. A test
  of a core function is core, and a test of one harness, one command's card
  or one page is how-and-what. A test file that tests both sides is mixed,
  like the file it tests. The fixtures a test reads (`testdata/`) go with
  the test.
- **A file the core reads as data** is how-and-what when it holds knowledge
  of something outside (Q2): the harness files (`harnesses/*.yaml`), the
  line, connector and frame files under `packs/`, and the
  yard's own `.yardr/flows/` and `.yardr/roles/`. The format such a file is
  written in belongs to the core, and so does its norm page, but the file
  itself does not.
- **A page** is on the side of what it describes. The pages of
  `docs/contracts/` are core. A user page about one command, line, connector, frame or service
  is how-and-what. A design document is neither, because it records a
  decision.
- **Scripts and tools** outside the binary (`contrib/`, `install.sh`,
  `.yardr/test`, the release workflow) are how-and-what. The gate's checks
  of the core's rules are the exception: they carry the core's norm and sit
  with it.

## Core types

Seven of the eight live in `internal/store`, where the records live:

| type | owning package | what it is |
|---|---|---|
| bead | `internal/store` | one durable piece of work: type, stage, notes, edges |
| flow | `internal/store` | the stages of a bead's life and the moves allowed |
| route | `internal/store` | which group takes the beads of a stage |
| group | `internal/store` | who works a stage, and its runner |
| runner | `internal/dispatch` | how the work starts: the `Runner` interface, implemented in `internal/runner` and `internal/runner/herdr` |
| event | `internal/store` | the ordered log of what happened |
| depot | `internal/store` | where a bead is worked: the repository and what tests it |
| source | `internal/store` | a service outside the yard: the `Source` record, declared and called through `internal/source` |

Other packages keep minimal shapes where they must (eta); the store's
are canonical.

Three more words from the [core concepts](../../README.md#core-concepts)
are not types of their own:

- a line carries a depot's flows, groups, roles, routes and any sources it
  needs; the store holds the records they become.
- a connector carries a service's source declaration and command files; the
  store holds its source record.
- the crew is the sessions that do the work, tied to no bead; runners start them, the store records them as sessions and events.
- a user is who mail goes to; identity is an actor string on beads, notes and events, not a type the core passes around.

## The split of `store.API`

One named interface per concept, for the future split of the 296-method
`store.API` (the split itself is later work; the names are decided
here). Runner has no interface: the store holds no runner records, and
sessions carry runner state. The full map of all 296 methods to these
interfaces is `docs/design/2026-10-29-yardr-x0gg-store-api-split.md`.

Beads (beads and everything bead-scoped: notes, deps, links, asks,
folds), Flows (flows, their pointers, flow-scoped reads), Routes,
Groups, Sessions (claims and the work's state), Events (the log and its
streams), Depots, Sources (declarations, keys, grants, calls), Users
(users, devices, teams), Mail (mail, inboxes, notifications, the push
queue), Crew, Peers (peers, pairing, beads across the link), Hooks
(hooks, deliveries, issue moves), Threads (participation in outside
threads), Subscriptions, Timers, Memories (remembered beads and crew
journals), Previews, Packs, Blobs, Settings (settings and the telemetry
switch), Permissions (`May`), Maintenance (snapshot, prune, backup,
close, cache rotation).

Each cross-concept verb is owned by exactly one interface:

- Beads: `Advance`, `AdvanceNote`, `Done` (a bead's stage moves,
  validated against flows); `Release` (frees the bead's session);
  `Ready`, `Dispatchable`, `Waiting`, `SidingBeads`, `FoldSidings`
  (routing reads over beads); `MoveLink`, `MoveLinkSource` (a bead's
  tracked issue); `GiveSecret` (a secret ask keys its source);
  `UserAsks` (asks awaiting a user); `Estimate`, `EstimateMany`,
  `Arrivals` (a bead's ETA); `Family` (a bead's train and base).
- Flows: `NextStages`, `FlowMap`, `Stranded` (a bead read through its
  flow); `SetFlowPointer`, `RepoFlows`, `DepotFlows` (a depot's flows);
  `Flows` (the travelling board).
- Sessions: `Claim` (a bead, group and stage become a session).
- Sources: `SourceCalls`, `SessionCalls` (what a session may call);
  `KeyUser`, `KeyUserCredential` (a user's credentials for a source);
  `MoveSourceRecords` (a source's rename).
- Users: `CheckFor` (`--for` names a user); `SetUser` (notify names a
  source); `Teammates`, `UninviteTeammate`, `InviteTeammate` (the mapping
  joined to users);
  the `DevicePair` methods (a user's device enrolment).
- Mail: `Conversation`; `UserInbox`, `AckUserInbox`, `UserNotifications`,
  `AckUserNotifications`; `Pushes`, `DropPushes`, `PushTried` (the
  outbound queue).
- Crew: the `*For` methods (a crew member serving a user);
  `RecordCrewUsage`, `CrewPrime`, `CrewPrimeFor`.
- Peers: `PeerBeadSend`, `SettlePeerBeads`, `PeerFetches`,
  `PeerFetched`, `PeerFetchFailed`, `PeerBases`, `PeerPulled` (beads
  across the link); `PeerRead`, `PeerReadKept`, `PeerNote` (reading and
  noting a peer's bead); `MailPeer`; `SetPeerIntake`,
  `RemovePeerIntake` (a peer's depots); `SetPeerIdentity`,
  `RemovePeerIdentity` (who a peer acts as).
- Hooks: the `IssueMove` methods (a hook's map moves the tracked issue).
- Threads: `FollowThread` through `StateSet` (a crew member's or user's
  participation in an outside thread).
- Subscriptions: `SetIdentity`; the `Add/RemoveSubscription` methods
  (names subscribed to sources).
- Timers: `FireTimers` (due timers fire, reading bead state).
- Memories: `Remember` (a memory is kept as a bead); `Journal`,
  `RecallJournal` (a crew member's journal).
- Maintenance: `Snapshot`, `Prune`, `Backup` (the whole store).
- Permissions: `May` (every record's gate).
- Unassigned: `LoginWait`, `LoginWaitReady` (an in-memory rendezvous
  between a leader and waiters; no record, so no interface).

## Layers

41 packages under `internal/`, each in one layer (40 at 0df71115a before
`jwtkeys`; 39 at eb0423ab7 before `cards`; 38 at f75abf88; `shared` and
`udiff` folded into `store` since, `pprof` moved out of `server`, `mcp`,
`previewtest` and `blobpart` added, `flowdraw` removed, `runner/herdr` split
out of `runner`):

- leaves, importing no internal package (8): `jwtkeys`, `pairing`, `peer`, `pprof`, `previewtest`, `rpc/clientgen`, `scripttest`, `version`.
- store (1): `store`. Measured: 220 non-test Go files, a 310-method `store.API`, 2 internal imports — the peer and source exceptions under the rules. Shared types the leaf splits move stay in store itself: there is no separate types package.
- services (27): `agents`, `bdp`, `blobpart`, `cards`, `chat`, `config`, `depotfile`, `diskkeep`, `edgelink`, `eta`, `hooks`, `limits`, `mcp`, `notify`, `otel`, `pack`, `preview`, `rpc`, `rpc/gen`, `source`, `standin`, `storetest`, `telemetry`, `testload`, `web`, `yardkey`, `yards`. (`storetest` and `testload` are test-only helpers; `rpc/gen` is a generator.)
- `dispatch`, `runner`, `runner/herdr`, `server` (4): the control loop and the process owners.
- cli (1): `cli`. Measured: imports 29 of the 41 internal packages.
- main: the root package, the binary; the only importer of `cli`.

## Import rules

Three rules; the test holds them:

(a) `internal/store` imports no `internal` package, except
`internal/peer`, which stays: it is OS process code with no yard
types, so the edge carries none of the coupling the rule is there to
stop; and `internal/source`, which stays: the store executes run asks
through its functions, not only its types, so cutting the edge would
make the two import each other, while source itself imports only
`internal/config`.

(b) A leaf imports no internal package.

(c) No internal package imports `internal/cli`; only the root `main` may.

The rules cover `internal/` only; `contrib/` and the lines, connectors and frames are outside
them, as is moving any code, which the split beads do.

## Line ceilings

The import rules stop a cycle and not a package's growth, and rule 3 caps
one file, so a package can still grow by adding files. So each package that
holds core code has a ceiling in non-test Go lines, counted over the whole
package. Its lines are every non-test `.go` file in its directory, not its
subdirectories, with each line counted as `wc -l` counts it. The table has a
row for each package under `internal/` where What is core puts some lines on
the core side. A package's ceiling is its row's ceiling cell and the sum of
its raise lines. The measured cell says how many lines the package held, and
at which commit, when the ceiling cell was set, and lists the raises that were
written into the row before a raise had a file of its own.

| package | ceiling | measured |
|---|---:|---|
| `internal/store` | 105,727 | 102,432 lines at f43d08d4c, +66 by yardr-b700 (mckean, ask 33704), +200 by yardr-55a8 (mckean, ask 33727, for the Providers chain), +16 by yardr-b7fj (mckean, ask 33925: a harness key asked with no crew member, scoped to Providers); 102,712 lines at 86cc67d19, +284 by yardr-v9h2 (mckean, ask 33925, "Raise by 300": provider off and on, and harness logout); 102,998 lines at 30f4de5fa, +22 by yardr-449y (mckean, ask 34044, "Raise by 150": for yardr-449y, yardr-k49v and yardr-gfrx); 103,020 lines at 0302d1013, +208 by yardr-k49v (mckean, ask 34143, "Raise by 105": PutPrompt, leaving 25 for yardr-gfrx); 103,228 lines at 745935a06, +25 by yardr-gfrx (the 25 that ask left, no raise: the on line of a mail); 103,253 lines at 148bca4b3, +91 by yardr-1nxf (mckean, ask 34203, "Raise by 150": the Agents view saves at once, shared with yardr-68tv; ask 34233, "Raise by 30 more": PutGroupSettings ran 16 over its 75, leaving 89 for yardr-68tv); 103,429 lines at de3ce2191, +15 by yardr-nzse (mckean, ask 34367, "Raise by 30": the operator's device turns a provider off or on and removes its sign-in at once, shared with yardr-kcpr); 103,459 lines at 9ba095cf1, +34 by yardr-nav2 (mckean, ask 34500, "Raise by 50": the card of a question entry names the stage that asked and offers the answer first); 103,512 lines at ee90bdaac, +405 by yardr-5jw0 (yardmaster, ask 34815, "Raise by 250" from the week's allowance: an agent's hosted-Google call on a call card; mckean, ask 35102, "Raise by 155" more); 103,915 lines at e55909892, +39 by yardr-9dfs (yardmaster, "Raise by 40" from the week's allowance to Mon 7 Dec: the setup card's choice of sign-in); 103,955 lines at 41366a166, +4 by yardr-e6ee (yardmaster, mail 294293, granted +10 from the week's allowance: quote failed entries; ceiling raised by 1); 103,957 lines at c632aa490, +29 by yardr-2s2s (yardmaster, ask 34815, granted up to +30 from the week's allowance to Mon 14 Dec: the defaults of an ask dropped when its bead closes; ceiling raised by 27); 103,986 lines at d5b6fd8e6, +32 by yardr-pdg3 (yardmaster, ask 34815, granted up to +40 from the week's allowance to Mon 14 Dec: the clients told by a noted event when the yard drops an ask's default; ceiling raised by 32); 104,018 lines at 6dab73a3d, +6 by yardr-pfmy (yardmaster, ask 34815, granted +8 from the week's allowance: the bead's type and train on a Flows row; ceiling raised by 6); 104,024 lines at 18710cd3f, +38 by yardr-f4f2 (yardmaster, ask 34815, granted +40 from the week's allowance: the last answer of each source, and a check logged as a source_call; ceiling raised by 38); 104,062 lines at a9d6e8ddf, +29 by yardr-9c9f (yardmaster, ask 34815, granted +30 from the week's allowance: a crew member's pane refused the pull-request records a bead's agent is refused; ceiling raised by 29); 104,091 lines at da03d6af6, +43 by yardr-gbq5 (yardmaster, ask 34815, granted +45 from the week's allowance: the list of the delegated records; ceiling raised by 43); 104,134 lines at b1db2721d, +340 by yardr-tcvw (yardmaster, ask 34815, granted +185 and then +175 more from the week's allowance: follow-on run asks on one card; ceiling raised by 340, by 5 more in its security review: a card that lost a follow-on is approved no more, and by 5 more after it: a device pairing is no follow-on; 350 of the 360 granted); 104,484 lines at f18a9fdaf, +42 by yardr-7fe1 (yardmaster, ask 34815, granted +45 from the week's allowance: the steps off, mail and timed of the delegation switch; ceiling raised by 42); 104,526 lines at 94fde8bd5, +6 by pull request 70 (merged on GitHub; yardmaster, ask 34815, granted up to +6 from the week's allowance, by yardr-r6a0: the parent message ID on a reply hook line; ceiling raised by 6); 104,532 lines at 5826c4dd3, +18 by yardr-zha5 (yardmaster, ask 34815, granted up to +20 from the week's allowance: the two settings of an ask's default proposed on a settings set card; ceiling raised by 18); 104,550 lines at 0df7b6dfb, +49 by yardr-p22z (yardmaster, ask 34815, granted up to +50 from the week's allowance: the card of a failed outcome names the stage that failed and offers the way back first, and each option of a card of moves says what its stage is for; ceiling raised by 49); 104,599 lines at 17115d8ad, +90 by yardr-xnrs (yardmaster, ask 34815, granted up to +90 from the week's allowance: an invite filed from a device, and a person's own pairing card filed for the web; ceiling raised by 90); 104,689 lines at 9aab7d9fa, +34 by yardr-4eb9 (yardmaster, note 38850, granted up to +35 from the week's allowance: where each teammate stands at the edge, invited, accepted, paired or unknown, in Teammates; ceiling raised by 34); 104,723 lines at 686dcf0d0, +2 by yardr-7j0e (yardmaster, note 38827, granted +2 from the week's allowance: a call that names run answers with a file, made by source.RunFile from fetchFileCall; ceiling raised by 2); 104,725 lines at 1d3bfdaf9, +28 by yardr-mwp8 (yardmaster, note 38828, granted up to +35 from the week's allowance: a run card for depot add of a dir depot; ceiling raised by 28); 104,753 lines at f7e054de0, +6 by yardr-nd05 (yardmaster, note 38829, granted up to +6 from the week's allowance: a need a connector declares with no install is named as missing on the setup card and left off the install card; ceiling raised by 6); 104,759 lines at c082c8952, +30 by yardr-gkc9 (yardmaster, note 38918, granted up to +30 from the week's allowance to Mon 14 Dec: a stage card's accepting pick records merge_head and adds merge-ok, for the contributors line's approved card; ceiling raised by 30); 104,789 lines at cc8901a27, +18 by yardr-hwzp (yardmaster, ask 34815, granted up to +20 from the week's allowance: Teammate.Says and teammateSays word each teammate's state once at the yard; ceiling raised by 18); 104,807 lines at ae4387997, +3 by yardr-pm8e (yardmaster, ask 34815, granted +3 from the week's allowance: fileExt asks source.ContainerExt for Office Open XML and OpenDocument zip containers; ceiling raised by 3); 104,810 lines at e3e67e751, +70 by yardr-kt6q (yardmaster, note 39481, granted up to +70 from the week's allowance: a shell line on the general card when shell_cards is on; ceiling raised by 70); 104,880 lines at a65bc0ce2, +30 by yardr-y8jj (yardmaster, note 39496, granted up to +30 from the week's allowance: SetSwitch, an operator's device turning shell_cards on and off; ceiling raised by 30); 104,910 lines at 21ad8dcf, +40 by pull request (multi-word cmd on run asks, issue #78): asked of the maintainers in the pull request, not yet granted; 104,950 lines at 1795aa063, +396 by yardr-trre (mckean, mail 339822, granted over the week's allowance: kept pages with versions, PublishPage, SharePage, ErasePage, comment pointers and erasure tombstones; ceiling raised by 396; +5 by yardr-trre review: generic creation fixes the page stage and UpdateBead keeps page type fixed so page rules cannot be bypassed; ceiling raised by 5); 105,351 lines at 1d12c7d2d, +300 by yardr-bv0w (mckean, mail 339822, granted over the week's allowance: kept-page boundary leg checks, event/pointer filtering, KeptPageBlob/KeptPageNoteFileBlob, SandboxBlob/SandboxNoteFileBlob, Pages list and BeadView page_from/ref; ceiling raised by 300); 105,651 lines at f6b8bea04, +40 by yardr-chff (yardmaster, reply to mail 341372, repairing yardr-trre: schema 38 migration migrateKeptPage rewrites published pages from type page to kept-page; ceiling raised by 40); 105,681 lines at 0028a1a43, +20 by yardr-3mxc (yardmaster, note 40257, granted up to +10 from the week's allowance to Mon 14 Dec: the cause of a quota_wait and the one more told of a machine wait that lasts; ceiling raised by 10); 105,689 lines at 92d0ddb97, +36 by yardr-zrtf (yardmaster, note 40493, granted up to +60 from the week's allowance: recall ranks the entries that answer a query and leaves out those that only hold common words; ceiling raised by 24); 105,725 lines at 1961e5858, +2 by yardr-jgbc (yardmaster, note 40553, granted up to +10 from the week's allowance: hookSays words a hook of scheme jwt; ceiling raised by 2) |
| `internal/dispatch` | 20,251 | 18,381 lines at 606fd3bf5; 20,180 lines at a84243a7a, +8 by yardr-ydek (yardmaster, mail 311201, granted +10 from the week's allowance, ask 34815: a single ask's push to the operator carries its card's address); 20,182 lines at 0028a1a43, +64 by yardr-3mxc (yardmaster, note 40257, granted up to +57 from the week's allowance to Mon 14 Dec: the cause of a quota_wait and the one more told of a machine wait that lasts; ceiling raised by 57); 20,246 lines at 1961e5858, +5 by yardr-8vpd (yardmaster, note 40667, granted up to +10 from the week's allowance of 14 Dec: a limits reading is told again only when a reset moves by more than 10 seconds; ceiling raised by 5) |
| `internal/rpc` | 8,305 | 7,526 lines at f43d08d4c, raised by 450 for the Providers chain by yardr-55a8 (mckean, ask 33727), of which +182 is this bead's; 7,993 lines at 86cc67d19, +100 by yardr-v9h2 (mckean, ask 33989, for four Providers beads); 8,095 lines at 5bccc8972, +5 by yardr-shby (yardmaster, ask 34815, granted up to +5 from the week's allowance: an ActCard approve is held to the approval's transport rule; ceiling raised by 5); 8,100 lines at 94fde8bd5, +5 by yardr-0kbg (yardmaster, ask 34815, granted up to +5 from the week's allowance: a pick that runs commands is refused in its own words; ceiling raised by 5); 8,105 lines at 6de4d55f4, +12 by yardr-xnrs (yardmaster, ask 34815, granted up to +6 and then +6 more, note 38701, from the week's allowance: InviteTeammate on the listener and DevicePairAskOwn on the socket; ceiling raised by 12); 8,117 lines at b354d0b5c, +5 by yardr-16wb (yardmaster, granted up to +6 from the week's allowance: export MemberAsk and WithoutRunWords for internal/web; ceiling raised by 5); 8,122 lines at a65bc0ce2, +11 by yardr-y8jj (yardmaster, note 39496, granted up to +12 from the week's allowance: SetSwitch on the socket and the listener; ceiling raised by 11); 8,133 lines at 1795aa063, +12 by yardr-trre (mckean, mail 339822, granted over the week's allowance: PublishPage, SharePage and ErasePage on the socket; ceiling raised by 12); 8,145 lines at 1d12c7d2d, +135 by yardr-bv0w (mckean, mail 339822, granted over the week's allowance: Pages public call, device bead/blob/event page boundary and edge gating, and splitting device blob serving out of user.go; ceiling raised by 135); 8,280 lines at the security review of yardr-bv0w, +11 (the device AddNote answers a page the user holds no leg to as a missing bead; the yardmaster's grant above covers the bead's boundary gating; ceiling raised by 11); 8,305 lines at yardr-bv0w review, +14: the edge checks the operator leg before serving a staged page blob; ceiling raised by 14) |
| `internal/server` | 5,910 | 5,410 lines at 606fd3bf5 |
| `internal/runner` | 2,282 | 2,092 lines at 51cd88cd5, +190 by yardr-1j10 |
| `internal/hooks` | 4,264 | 3,764 lines at 606fd3bf5 |
| `internal/yards` | 1,749 | 1,249 lines at 606fd3bf5 |
| `internal/notify` | 889 | 389 lines at 606fd3bf5 |

A raise is a file of its own, `docs/contracts/raises/<bead id>.md`, so that
two beads that raise ceilings, whichever packages, never edit the same lines.
A raise never touches the table. Each line of the file is a package as the
table writes it, the lines added, and the grant, which says who allowed them
and where:

```
`internal/store` +40: yardmaster, mail 1234
`internal/dispatch` +10: yardmaster, mail 1234
```

A bead that raises two packages writes two lines in its one file. A raise is a
delta, the lines granted, and is never "set to the package's size": a ceiling
set to what a package holds leaves no room for the bead that lands beside
this one. A lowering is a line with `-<n>`, or a bead that writes the
package's count in the row's ceiling cell, with `<lines> lines at <main
commit>` in its measured cell, and deletes the raise files it absorbs.

A ceiling is a budget for the whole package, core and how-and-what alike,
and not a ceiling of the core lines in it, so it falls as how-and-what moves
out. A ceiling is first set at the package's lines plus a room of 6,000 for
`internal/store`, 1,800 for `internal/dispatch` and 500 for any other
package. New core work makes room by moving how-and-what out first; a
ceiling is lowered to the package's count by a bead of its own after a move
has landed. A raise comes out of an allowance. The core's packages together
get 1,000 lines of room a week, counted from Monday. The yardmaster grants a
raise from the allowance when shaping the bead that needs one. The bead's
body names the package and the lines granted. The bead's commit adds its raise
file, each line naming the grant. When the week's allowance is spent, a bead
that grows a core package waits for the next week, or says why on a card to
the operator. A raise beyond what the body grants is refused. The bead stops
and asks.

`TestCorePackagesKeepUnderTheirCeilings` fails when a package holds more
lines than its ceiling, and says the package, its count and its ceiling. It
fails when a row names a directory where no package stands, when this page
names a package as core and the table has no row for it, and when a raise line
cannot be read, names a package with no row, raises by nothing or lowers a
ceiling to nothing. The page names a package as core by a file's path in the
list of what is core, and by the owning package of a type in Core types. A
package under its ceiling by any amount passes, and the test never raises,
lowers or rewrites a ceiling.

A branch may fit at its branch point and not once it is rebased onto main, so
the gate's plain run holds it to what it will meet there too. When main, since
the branch point, changed this page, a raise file or a non-test `.go` file of
a package in the table, it runs this test once more with main's page and raise
files, the branch point's, and the lines main added to each package
since, in `YARDR_CEILINGS_BASE`. A package is refused when its lines here and
those main added together are over main's ceiling with what the branch itself
raised or lowered it by, so a branch's own raise file counts. The test judges
nothing else of main's copy.

## Names the core may not name

A name written in the core's code is knowledge of something that changes
without the core: the harness a session runs, the service a source calls, the
program that holds the panes. The table lists the names the core may not
write, and `TestCoreNamesNothingOnTheList` holds the code to it. The list is
written out here and not read from the names of directories under `packs/`,
which would also stop words that are the yard's own (`design`, `dir`,
`routine`, `starter`). For the same reason a word that is also a plain word of
the yard's own model stays off it: `herdr` is the name of a runner, and `pane`
is where a session runs and which one a call came from.

| group | names |
|---|---|
| harness kinds | `agy`, `claude`, `codex`, `copilot`, `grok`, `kimi`, `kiro`, `muse`, `opencode`, `pi` |
| providers | `github`, `google`, `linear`, `pushover`, `telegram` |
| herdr's command words | `tab`, `workspace` |
| yardr's commands outside the core | `bdp`, `footplate`, `mcp`, `otel`, `pprof` |
| the hosted edge | `edgelink`, `supervisor` |
| the import planner's objects | `delegatedpack`, `shadows` |
| a source's identity forms | `bot`, `profile`, `slug`, `team` |

`telemetry`, `packobject` and `assignee` are not on the list yet. Each waits
for the move that touches its files to show which side it falls on, core or
how-and-what.

`TestCoreNamesNothingOnTheList` does not replace four other tests, because
each holds more than it does. It reads the non-test Go of the packages in Line
ceilings and skips comments. `main_test.go:TestCoreComparesNoSourceName` keeps
`github` and `linear` out of all of `internal/` but `internal/hooks` and
`internal/standin`. `main_test.go:TestNoGoCodeNamesANotifyService` keeps
`telegram` and `pushover` out of the non-test Go of the whole repository,
comments included. `main_test.go:TestNoGoCodeNamesGitHub` keeps `github` out
of the same files, except those it lists, and keeps the names of GitHub's
credentials out of all of them. `main_test.go:TestNoGoCodeNamesARole` keeps
the file names of a line or connector's roles out of the non-test Go outside
`internal/pack` and `packs/`, and no row of the list holds them. Each has
exceptions of its own, named in its comment.

The harness kinds row holds the kind of each file in `harnesses/`, which is
named for it (`claude.yaml` is `claude`), so that a new kind joins the list in
the commit that adds its file (rule 7).

A group joins the list as a row, and a name as an entry in a row's cell: one
lowercase word of letters and digits. The test reads the table and knows
nothing of the groups but the harness kinds row.

The test reads the non-test Go of each package in Line ceilings, the files in
the package's own directory, less the files under Files the name scan does
not read, and skips comments. A name matches a whole string literal (`"pi"`)
and a whole part of an identifier, or several whole parts in a row, and never
the inside of a part: `kindPi` and `Pi` name `pi`, `OpenCode` names
`opencode`, and `pick` and `PID` do not name `pi`. A name's case is ignored.
A hit fails with its file, its line and the name.

Today's hits are the allow-list, `coreNamesAllowed` in `corenames_test.go`:
one row for a file and a name, with the number of hits the file may keep. A
file with more hits of a name than its row holds fails, and so does a row that
holds more hits than its file has, with the number to lower it to, so that a
count only falls as the code that names the name moves out and a hit that has
gone cannot come back. A row is added only in the commit that adds its name
to the list, at the hits that name has that day, and a file that moves or
splits takes its rows to its new paths with no more hits in all.

## Files the name scan does not read

A file that the how-and-what list in What is core names by its path is
how-and-what, so it may name the listed words, and the name scan does not
read it. The table gives each such file's path and the entry of that list
that names it. A file that the list names for part of it only, such as
`internal/store/subscriptions.go` for its per-source parts, stays in the scan,
because the rest of it is core. The test fails when a row names a file that
is not there or that stands in no package of Line ceilings.

| file | listed as |
|---|---|
| `internal/dispatch/gocache.go` | the daemon's housekeeping passes |
| `internal/dispatch/telemetry.go` | the daemon's housekeeping passes |
| `internal/store/delegation_pack.go` | delegated import records |
| `internal/store/delegation_pack_record.go` | delegated import records |
| `internal/store/delegation_pack_target.go` | delegated import records |
| `internal/store/eta.go` | ETA cells |

## The contracts

A contract is a form that crosses between the core and the how-and-what:
data, a file format, a command, an RPC call or a Go interface. It has an
owner, a version and a change rule, which says what a change to it must do.
Eight contracts cross the core's edge. Each has a norm page in
`docs/contracts/`, named on its line below, that states the contract's rules
as a table with a check for each rule. The line also names the section of
[the design](../design/2026-11-24-yardr-h5wn-core-contracts.md) that decides
the contract. A name that is not a link is a page not yet written
(**planned**).

- [`harness.md`](harness.md): what the core asks of an agent program (design 3.2.1)
- [`source.md`](source.md): calls and hooks, the declaration format, the command protocol and the hook envelope (design 3.2.2)
- [`runner.md`](runner.md): starting and reading a session, the `Runner` interface and the session handle (design 3.2.3)
- [`flow.md`](flow.md): flows and stages, the files the flow engine reads (design 3.2.4)

- [`pack.md`](pack.md): the pack API, the `api:` number of `pack.yaml` (design 3.2.5)
- [`card.md`](card.md): the card and the ask, the ask as the core's data and what one command supplies to be proposed (design 3.2.6)
- [`view.md`](view.md): what web, chat, mcp and footplate read (design 3.2.7)
- [`peer.md`](peer.md): the protocol between two yards, with the edge link (design 3.2.8)

## Rules

Every page in `docs/contracts/` has one Rules section holding one table. Each
row is one rule, numbered 1, 2 and so on in order, and its check cell says
what fails when the code breaks it. The header row is `| # | rule | check |`.
A check cell is one of these:

- The word `unchecked`, for a rule that no test or gate step holds yet. The
  gap shows and can be counted.
- One or more names in backticks, separated by `, `. A name is a Go test
  that a `*_test.go` file of the module declares (`TestImportRules`), or a
  step of the gate written `gate:<word>`, where the word occurs in
  `.yardr/test` (`gate:filesizes`).

The check of rule 4 reads each page and fails a row whose check does not
exist. It does not judge whether a named test holds the rule. The page's
author and its reviewer read the test for that.

A page cites the code it is about as file and symbol, in one span of
backticks on one line: the path from the repository root, a colon and the
symbol, as `internal/store/asks.go:Ask`. The symbol is a func, type, var or
const that the file declares at its top level, or `Type.Method` for a method,
as `internal/store/flows.go:Store.PutFlow`. The path is always whole, never a
bare file name. Code inside a declaration, such as a line in the middle of a
function, is cited by the declaration. A line in a comment that no declaration
holds, such as the package comment, is cited by the declaration that does what
the comment says. A line in the doc comment of a const or var group is cited by
the group's first name. A line number is no citation, because it moves with
every edit above it and nothing goes red when it does. A sentence that names
the symbol in backticks keeps the name, and the citation follows in
parentheses. A sentence or table row that cites several declared names, such as
the consts that hold two keys, gives each its own citation, in the same
parentheses or cell and separated by commas, as
(`internal/store/crew.go:HarnessLoginKey`,
`internal/store/crew.go:HarnessLoginAskKey`). A name with no citation of its
own can be renamed or moved, and nothing goes red.

The check of rule 8 reads each page and fails a citation whose file does not
exist or does not declare the symbol, and a citation whose span breaks across
lines. It also fails a line number on any page. The check does not judge
whether the symbol is what the sentence says. The page's author and its
reviewer read that.

| # | rule | check |
|---|---|---|
| 1 | No import between `internal` packages breaks rule (a), (b) or (c) under Import rules. | `TestImportRules` |
| 2 | The Layers section names every `internal` package in its layer, and its counts are true. | `TestLayersMatchCode` |
| 3 | A non-test Go file over 1,000 lines has a row in the `filesizes` table and may not grow past the row's ceiling. | `gate:filesizes` |
| 4 | A page in `docs/contracts/` holds each of its rules to a check that exists. | `TestContractPagesNameTheirChecks` |
| 5 | A package with a row in Line ceilings holds no more non-test Go lines than its ceiling, each row names a package that exists, and each package this page names as core has a row. | `TestCorePackagesKeepUnderTheirCeilings` |
| 6 | A non-test Go file in a package of Line ceilings, less the files under Files the name scan does not read, names no word of the list under Names the core may not name as a whole string literal or as whole parts of an identifier, beyond what its row of the allow-list holds; a row holds no more hits than its file has. | `TestCoreNamesNothingOnTheList` |
| 7 | A file of `harnesses/` is named for a kind in the harness kinds row of the list under Names the core may not name. | `TestHarnessFilesNameOnlyListedKinds` |
| 8 | A page in `docs/contracts/` cites code as file and symbol, and the file declares the symbol. | `TestContractPagesCiteDeclaredSymbols` |
