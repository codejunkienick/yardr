# A demo line that shows yardr at work in a few minutes

Design yardr-ymgc, proposed 2026-12-15. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

**In short.** A depot called `demo` on the yard that builds yardr, with a small toy repository made for it and a short line of its own: backlog, new, review, a stage where a person approves, the landing, merged. Four prepared beads go through it in a few minutes each. One is written so that the reviewer sends it back once. The demo has two ways to run, chosen by one label that the reset puts on every bead. Without the label, a cheap real model builds and reviews. With it, the stand-in agent of the isolated yard plays a prepared script for each bead and each stage. Every title then starts with `Replayed ·`, so every surface that shows the bead says it is a replay. Every agent group of the demo is paused (limit 0) unless the demo is being shown, so it takes no slot and no quota from real work. One command resets the depot, its repository and its beads, and touches nothing else; it waits for the demo's sessions to end and refuses while one still works. The room sees a second signalbox server of its own, which serves the `demo` depot alone and, with a new flag, also cuts what the public page shows of the whole yard today: groups, crew, peers, yard default routes, events of no bead, the status counts, the providers' quota, the slots kept for other depots, and the yard's sequence numbers, which it replaces with its own. Two things conflict with the yardmaster's rule that nothing of another depot appear beside the demo, and they are mckean's to settle (5.1). The public signalbox.yardr.dev already shows five other depots. And footplate cannot be scoped to one depot: any device reads every bead of the yard. So footplate stays off the shared screen unless mckean takes one of the costs 5.1 names. The isolated yard is the fallback for a stage with no network: one paragraph (3.9), not the design. Section 5 holds five open questions that are mckean's.

**Words used below.** A *depot* is a repository (or directory) that beads are worked in. A *bead* is one piece of work. A *flow* is the list of stages a bead passes through, and a *line* is a flow with the groups that work it, their roles and scripts, written as one pack that `yardr line apply` imports (docs/lines.md). A *group* is who works a stage: agents of one kind and model, a script, or people. A *route* sends the beads of a stage to a group. A *card* is something waiting for a person to answer in footplate or the web view: an ask, or a *parked bead* that waits in a stage worked by people for one of them to move it. *Footplate* is the yard's app, desktop and phone. A *device* is one footplate paired to one user. *Signalbox* is the yard drawn as a railway; signalbox.yardr.dev is its public copy, served from this Mac. The *stand-in* is the program `contrib/isolated-yard/fake`, built as `claude`: it starts no model. A *replayed run* is one whose agents are the stand-in.

## 1. The question

mckean, mail 354780 of 14 December 2026: "is it possible to setup a demo line? to showcase yardr?" The yardmaster asked who it is for (ask 40972). mckean picked "You, live" and wrote: "can be on the yardr yard, then we can also show it on public signalbox". So the demo is a depot on this yard. mckean shows it live in footplate, and its beads also show on signalbox.yardr.dev, the public build-in-public view. The yardmaster's note of 15 December adds what the design must answer. It must say, surface by surface, what of the demo is public and what is shown live, and show that nothing of the yard's other depots, mail, journal, memories or cards can appear beside it. It must say whether a demo card's text shows on signalbox, and how the pick is shown. It must say what it takes for a group on this yard to run the stand-in, labelled as replayed wherever it shows, with one switch to a real cheap model. And it must keep the demo from taking a builder slot or quota from real work when it is not shown, with a reset that touches no other depot.

## 2. What exists today

### 2.1 Signalbox, public and private

The signalbox repository (`scripts/serve.mjs`, `scripts/yard.mjs`, `src/project.ts`) is a client of the yard's web view. It runs no yardr command and opens no store or socket. `serve.mjs` serves the built page and four routes: `/api/snapshot`, `/api/feed`, `/api/bead/<id>` and `/api/status` (with `/api/badge`).

- `--depot <names>` serves those depots alone. A depot not named is not in the snapshot or the feed, and its beads answer 404 on `/api/bead/<id>`. A name that is no depot yet is no error. The filter cuts `depots`, `flows`, `routes`, `beads`, `edges` and the log's beads and events (`routes()` in `serve.mjs`, lines 419 to 445). It does **not** cut `groups`, `crew` or `peers`: every group's name, runner, limit, members, provider and kind, and every crew member's name, kind, state and status, are public whatever the list says (`yardOf` in `src/project.ts`, lines 132 to 135). It keeps a route with no depot, a yard default, which names the yard's groups and labels. It keeps an event with neither a bead nor a depot, a crew member's, a peer's or the quota's (`passes`, lines 226 to 236). And `/api/status` counts the beads at work and waiting in every depot, served or not (lines 419 to 425).
- Four things the depot filter does not reach at all, because they are not lists of a depot's things. **The cursor:** the snapshot's `log.seq` is the newest sequence number of the whole yard's log, taken before the cut (lines 417 and 418), and the feed sends each event with the yard's own sequence number as its SSE id (lines 594 and 602). The page orders events by that number and resumes the feed with `after=<seq>` (`src/player.ts`, `src/main.ts` line 670), so the gap between two events it is sent counts the events of the rest of the yard between them. **The quota:** what aiquokka says is left of each provider's allowances (`quotaOf` in `src/project.ts`: provider, plan, weekly and short windows) goes in every snapshot (line 463) and as an `event: quota` to every listener of the feed (lines 384 and 672); it is the whole subscription's, spent by every depot. **The peers:** `yard.peers` is cut by nothing. **The kept layout:** the slots the page is drawn from are kept in one file in the yard's home (`layoutFile`, line 270), and `place` (`src/layout.ts`, lines 550 to 566) keeps every flow and stage slot it ever saw, by depot, and seats peers and towers (providers); with `--depot`, only the depot slots are packed to the served ones (line 453), and the rest of the remembered slots are sent as they are.
- `--hide notes` keeps a note's text back and sends its author and time. The public server runs with it.
- An event keeps only its sequence number, time, kind, bead and a few names from its data: group, depot, type, peer, kind, crew, and for an advance its from, to and outcome. No free text leaves (`eventOf`). A close keeps its reason only when that reason is `merged`.
- A bead with no depot, which is how the yard keeps its journal and memories, never answers on `/api/bead/<id>`.

The public server is a launch agent on this Mac: `serve.mjs --host 0.0.0.0 --port 8792 --depot footplate,footplate-android,footplate-ios,signalbox,yardr --hide notes`, behind a tunnel at signalbox.yardr.dev (memories mem-2986, mem-7par, mem-c134). It reads a web view on port 8793. Adding a depot is an edit of the launch agent's argument list and a restart (mem-2986 says how). The page also carries a made-up yard of its own (`src/demo.ts`, `scripts/demo.mjs`), which it plays when nothing serves it a yard. That one is a recording in all but name: no yard runs it.

So signalbox already covers the public case of a link anyone can watch. What it lacks is a depot whose work is short, finishes while someone watches, and starts again.

### 2.2 Footplate

Footplate reads the yard through the socket API or, from another machine, through the edge, as the user its device is paired to (`docs/users.md`, "Devices"). Its Decide place lists what waits for that user: open asks addressed to them, and parked beads in stages worked by a manual group they are a member of, or a group that lists no members (`footplate/docs/window.md`, "The window"). Decide is not filtered by depot. mckean's own window therefore holds his cards from every depot. Under a parked bead's card stand its body and notes. Footplate's Line place shows one depot's line at a time, and switches to any other. The Yard heads are the operator's alone.

A user who is not the operator is no narrower in what they read: the pairing tells them "the device reads every bead in the yard, with its notes, and the mail of that user alone" (`docs/users.md`, the pairing's "What it says of the device"). The store's gates (`internal/store/policy.go`, the `Action` list) decide who may change what; none limits what a user reads to some depots. So a footplate paired as any user can open every depot's beads and notes. Only Decide narrows by user, and it narrows by group membership, not by depot.

### 2.3 The stand-in agent

`contrib/isolated-yard/fake/main.go` is a program built as `claude`. It draws Claude Code's idle prompt box, so herdr reads it as an idle agent and the session reaches `running`. It starts no model. Its behaviour is set by files in the directory above its `bin/`: `run`, `answer`, `busy`, `login-needed`, `print-fails`. With a file `run`, it runs each line of that file with `/bin/sh -c` when it takes its first prompt (`runFile`). The lines run with the session's environment (`YARDR_BEAD`, `YARDR_SESSION`, `YARDR_BIN`) and in its working directory, the bead's worktree. They run as children of the pane's shell, so the yard takes their `yardr` calls as the session's own. Their output goes to `run.out` beside it, never to the screen. `contrib/isolated-yard/isolated-yard up` builds it into a throwaway yard with its own herdr. `down` removes that yard.

### 2.4 Starting an agent on this yard

The herdr runner starts an agent as `herdr agent start <name> --kind <kind> --pane <pane>` (`internal/runner/herdr/herdr.go`, `brief`). herdr runs the kind's program by name, `claude` for kind claude (`agents.Executable`), in the pane's shell. The pane's environment is yardr's (`agentEnvWithHook`) plus the group's `env_file` (`runner.WithEnvFile`). The env file may add any key yardr does not set itself, and yardr does not set `PATH`. On this Mac the pane's shell is zsh, and `~/.zshrc` puts `~/.local/bin`, where the real Claude Code is installed, at the front of `PATH`. A `PATH` entry in an env file alone therefore loses to the real `claude`. `ZDOTDIR`, also from the env file, makes zsh read its startup files from another directory and not `~/.zshrc`.

### 2.5 Lines, groups and routes

- `packs/starter/pack.yaml` is the line yardr ships: flows, groups (`agent:`, `run:` or `people:`), crew. `yardr line apply <dir> --depot <depot>` imports a line from a directory. A group the line makes is named `<depot>-<group>` unless `--group` maps it to one the yard has (`yardr line apply --help`).
- The import writes a depot's own route for a stage only where no route the yard has already serves that stage (docs/lines.md, "Routes"). This yard has yard default routes for `new`, `review` and other stages, some with labels (`claude`, `opus`, `muse`, `difficulty:1`, …) and machine conditions (`yardr route list`). A new depot inherits them. Unless its own routes are added by hand, a `demo` bead in `new` goes to `builders`, the yard's real builders.
- Among the routes that match a bead, the one with more labels that are not estimates wins first, then the one with more estimate labels (`difficulty:`, `size:`), and only later the depot's own over a yard default (`yardr route add --help`). A demo bead labelled `claude` would therefore go to the yard's `claude` route even with a depot route of the demo's own.
- `yardr group add --limit 0` or `yardr group set <g> --limit 0` pauses a group: its beads wait.
- A route may carry a condition on usage windows and on the machine (`builders@machine.load<80,machine.mem<90,machine.pressure<50 else wait`), as this yard's builder routes do.
- `packs/starter/scripts/merge-local` lands a bead: it runs the depot's test command on the rebased branch and moves the base. With no remote it pushes nothing, and it closes the bead with the reason `merged`.

### 2.6 Beads

`yardr bead close <id> --reason <text>` closes a bead. `yardr bead rm` removes memory beads only, so a bead is never deleted, only closed. `yardr bead list --depot <depot> --json` lists one depot's open beads. `yardr bead hold` ends a bead's session and reaches the yardmaster's inbox. `yardr session list --running --json` lists the sessions an agent or a script is working now, one per claimed bead.

Closing a bead does not stop an agent in the middle of a turn. The daemon stops a closed bead's session once its agent is idle, and removes the worktree when no session of the bead is left; while the agent still works, both stay (`internal/dispatch/dispatch_test.go`, the case from line 776, "teardown leaves that session unstopped"). A report the agent makes after the close is refused as stale.

## 3. The proposal

### 3.1 Where it lives

One directory in this repository, `contrib/demo-line/`, holds everything:

- `pack.yaml`, `roles/`, `flows/demo/`: the line.
- `seed/`: the toy project's files.
- `beads/`: the four prepared beads, one Markdown file each, title on the first line.
- `acts/`: the stand-in's scripts, one directory per bead, one file per stage and round.
- `demo-line`: the command, a POSIX sh script like `isolated-yard`.
- `README.md`.

It is in `contrib` because it is an operator's tool that builds the stand-in from the same checkout (`go build -o … ./contrib/isolated-yard/fake`) and is tested beside it. It is not a line every yard's binary carries; whether it should become one is open question 5.4.

### 3.2 The toy repository

`demo-line up` creates a git repository at `<home>/demo/repo` from `seed/`, with one commit tagged `demo-start`, and adds it as depot `demo` with its test command (`yardr depot add demo <home>/demo/repo --test ./test`). The project is a small Go command, `tally`, which counts the words of its input, with a README, a handful of tests and a `test` script that runs `gofmt -l` and `go test ./...` in a few seconds. Nothing in it is mckean's or the yard's, and it names no customer or person. It has no remote, so nothing of it leaves the machine. Whether it should be a public repository is open question 5.3.

### 3.3 The line

```yaml
name: demo
kind: git
flows:
  demo:
    stages:
      backlog:  { group: decisions, file: flows/demo/backlog.md, manual: [new] }
      new:      { group: builders,  file: flows/demo/new.md,     outcomes: { done: review, question: approve } }
      review:   { group: reviewers, file: flows/demo/review.md,  outcomes: { done: approve, changes: { to: new, max: 2, then: approve } } }
      approve:  { group: decisions, file: flows/demo/approve.md, outcomes: { done: approved, changes: new } }
      approved: { group: assembly,  file: flows/demo/approved.md, outcomes: { done: merged, failed: { to: new, max: 2, then: approve } } }
      merged:   { end: true }
groups:
  builders:  { agent: roles/builder.md,  limit: 1 }
  reviewers: { agent: roles/reviewer.md, limit: 1 }
  replay:    { agent: roles/replay.md,   limit: 2 }
  assembly:  { run: scripts/merge-local, limit: 1, env: { YARDR_LAND: squash } }
  decisions: { people: true }
```

`approve` is the stage where a person decides. A bead that waits there is a parked bead, so it is the card in footplate. The move the person picks is the pick, and the next stage is the landing. The roles are short and written for strangers to read: they say what the stage is for and nothing of this yard. The reviewer's role carries one rule the bead bodies do not repeat: a new flag is named in the README. Bead 3 adds a flag and does not say so. A real builder that reads only its brief tends to miss the rule, so the first review sends it back. With the stand-in, the act for bead 3's first review always sends it back. With a real model, the loop back is likely but not certain, and the design says so rather than force it.

The import makes `demo-builders`, `demo-reviewers`, `demo-replay`, `demo-assembly` and `demo-decisions`. `demo-line up` then binds and adds what the import does not:

- `demo-builders` and `demo-reviewers`: kind `claude`, the cheapest model the yard's limits source shows for it (Haiku at the time of writing; open question 5.2), the unattended preset, limit **0**.
- `demo-replay`: kind `claude`, no model, `env_file=<home>/demo/stand-in/env`, limit **0** (3.5).
- `demo-decisions`: the operator as its one member, so the demo's cards wait in mckean's own Decide and in no one else's (3.7).
- The depot's own routes, by hand, because the import does not write them where a yard default already serves a stage (2.5): `new` and `review` to `demo-builders` and `demo-reviewers` with the yard's machine condition and `else wait`; `new` and `review` with `--label replayed` to `demo-replay`; `backlog` and `approve` to `demo-decisions`; `approved` to `demo-assembly`. `up` prints `yardr route list --depot demo` and checks that each stage of the flow has one.

### 3.4 The beads

`demo-line reset` creates four beads in `backlog` from `beads/`, in order, with `--depot demo` and priority 2. They carry no label except `replayed` (3.5), so no labelled yard default can outrank the depot's own routes (2.5). Each is a few lines that a cheap model finishes in two or three minutes:

1. Count lines with `-l`.
2. Read files named as arguments, not only standard input.
3. Add `--top N`, which prints the N most common words. (The README rule makes the first review send it back.)
4. Say "no input" on an empty input and exit with status 1.

Each body is written for a stranger who opens it on signalbox: what to change, and how to see it work.

### 3.5 Two ways to run, one switch

The switch is the label `replayed`. `demo-line reset --replayed` puts it on every bead it creates and starts each title with `Replayed · `. `demo-line reset` without the flag does neither. The label routes the bead (3.3), and the title tells every surface. So the routing and what the viewer reads cannot disagree.

- **Real.** `demo-builders` and `demo-reviewers` run Claude Code on the cheap model. The run is live: it may be slow and it may fail. The bead shows what happened, as any bead does.
- **Replayed.** `demo-replay` runs the stand-in. `up` builds it to `<home>/demo/stand-in/bin/claude`. It writes `<home>/demo/stand-in/env` with `PATH=<home>/demo/stand-in/bin:/usr/bin:/bin` and `ZDOTDIR=<home>/demo/stand-in/zdot`, an empty directory, so the pane's zsh reads no `~/.zshrc` and finds the stand-in first (2.4). It writes `<home>/demo/stand-in/run` with one line, `sh <home>/demo/act`. That script reads `YARDR_BEAD`, finds the bead's act from the map that `reset` wrote (`<home>/demo/acts.map`, bead id to act name), finds its stage with `"$YARDR_BIN" bead show "$YARDR_BEAD" --json`, and runs `acts/<act>/<stage>.sh`, or `<stage>.2.sh` on the second round. An act for `new` applies a prepared patch, runs `./test`, commits, writes a note in the words a builder would write and reports `yardr bead done`. An act for `review` writes the reviewer's note and reports `done` or `changes`. Each act waits a few seconds between steps, so a bead stays at work for about a minute and the viewer sees it move. A replayed run is deterministic, costs nothing and cannot stall. Its commits name no model.

`isolated-yard up` proves in a pane that `command -v claude` is the stand-in. `demo-line up` proves the same in a `demo-replay` pane before it reports ready, and stops if it fails. If `ZDOTDIR` turns out not to be enough on this Mac (a login shell, or a herdr that starts a shell other than zsh), the stand-in cannot run on this yard without a new group setting naming the program herdr runs. That would be a change to yardr and is open question 5.5. Until it is answered, a replayed run is the isolated yard's alone (3.9).

The stand-in is the fallback and the default in front of people. A real run is never replaced by a replay presented as live: the title says `Replayed ·` on every surface, and `demo-line status` says which way the open beads run.

### 3.6 Starting, pausing, resetting

```text
$ contrib/demo-line/demo-line up            # once: repo, depot, line, groups, routes, stand-in
demo: depot demo at ~/.yardr/demo/repo, 5 groups (all agent groups paused), 7 routes, stand-in proven
$ contrib/demo-line/demo-line reset --replayed
demo: closed 4 beads of depot demo (reason reset); no session left; repo back at demo-start; 4 beads in backlog, replayed
$ contrib/demo-line/demo-line go            # unpause the groups of this run's kind
demo: demo-replay limit 2; move a bead to new to start (Decide, or demo-line send)
$ contrib/demo-line/demo-line stop          # pause every demo agent group
$ contrib/demo-line/demo-line status
```

- `reset` works in four steps, and stops at the first that fails.
  1. It refuses to run if the depot `demo` points anywhere but `<home>/demo/repo`.
  2. It pauses every demo agent group (limit 0), so no new session starts. It lists the open beads of depot `demo` (`yardr bead list --depot demo --json`) and closes each with the reason `reset`. It never holds them, since a hold reaches the yardmaster's inbox, and never picks beads by id prefix.
  3. It waits for the demo's sessions to end. Closing a bead stops its session only once the agent is idle (2.6), so `reset` reads `yardr session list --running --json` and `git -C <home>/demo/repo worktree list` until no session is of a bead of depot `demo` and the repository has no worktree but its own, which is what the daemon leaves once each session has ended. It waits two minutes at most. A replayed act ends well within that; a real agent mid-turn may not. If a session is still there at the end, `reset` prints each one (bead, group, how long it has run) and exits with status 1. It then has removed no branch or worktree, moved no base and created no bead, so a second `reset` a little later starts from the same place. `reset --stop` is not offered: stopping an agent mid-turn is the daemon's to do, and it does so once the agent is idle.
  4. With no session and no worktree left, it removes the `yard/*` branches of `<home>/demo/repo` alone, puts its base back at `demo-start`, creates the four beads and writes `acts.map`. The groups stay paused until `go`.

  It reads or writes nothing of another depot.
- `go` sets the limit of the groups of this run's kind to 1 (2 for `demo-replay`). `stop` sets every demo agent group back to 0. A real run's groups also carry the yard's machine condition (`machine.load<80,…`) with `else wait`, so a demo never starts on a loaded machine. A demo left running ends paused at the next `reset`.
- Beads start in `backlog`, which people work. mckean moves them to `new` from footplate as the demo begins, which shows a pick before any agent runs. `demo-line send` moves all four from a terminal.

Closed demo beads stay in the store, as every closed bead does. On signalbox they show in the log window as closed with the reason hidden, since only `merged` passes. That is a demo's history and does no harm.

### 3.7 What each surface shows

The boundary is the yardmaster's: nothing of the yard's other depots, mail, journal, memories or cards appears beside the demo. A surface meets it only where the data never reaches the screen's process, not where the presenter avoids a place. Section 2 shows that today no surface of this yard meets it as it stands: the public signalbox serves five other depots and the whole yard's groups, crew and counts (2.1), and footplate reads every bead of every depot whoever it is paired as (2.2). The proposal therefore adds one surface that meets it, and leaves the two that cannot to mckean (5.1).

**A signalbox of the demo's own.** A second server of the signalbox checkout, `serve.mjs --depot demo --hide notes --only depots`, on its own port, behind its own tunnel hostname, as a launch agent beside the public one. `--only depots` is new, in the signalbox repository (bead 4). With it, what the server sends holds nothing that no served depot names:

- `groups`: only the groups a served depot's routes or flow stages name (here the five `demo-` groups);
- `routes`: only the served depots' own; a yard default route goes, since the demo's own routes serve every stage of its flow (3.3);
- `crew` and `peers`: none, since they are the yard's and no depot's;
- events: only those whose depot is served; an event with neither bead nor depot goes;
- the cursor: numbers of the server's own. Each event it sends, in the snapshot's log window and on the feed, carries a number the server gives it, one more than the last it sent, and the snapshot's `log.seq` is the newest of those, not the yard's. The server keeps which yard sequence number each of its numbers stands for, and reads `after=<n>` through that. A run starts its numbers above any an earlier run gave (from its start time), so a page left open across a restart names a number the new run does not know; it is followed from the head, and the page catches up at its next snapshot. Nothing in an id then says how much else the yard did between two events of the demo;
- the quota: none. The snapshot carries no `quota` field and the feed sends no `quota` event, since the allowances are the whole subscription's, spent by every depot. The page draws no quota tower then, as it does today when aiquokka is not set up;
- the layout: its own file (`--layout`, in the demo's home, not the public server's), and the slots sent cut to the served depots' flows and stages, with no peers and only the towers of the served groups' providers;
- `/api/status` and `/api/badge`: counted over the served depots alone.

Without the flag the server behaves as today, so the public page does not change by this bead.

| Surface | Who sees it | What of the demo | What of the rest of the yard |
|---|---|---|---|
| the demo's signalbox (`--depot demo --hide notes --only depots`) | the room, and anyone with its address | the demo depot, its flow and routes; its five groups (name, kind, limit, members: the operator's name); each bead's title, stage, labels, group and body; its notes' authors and times; events as moves; a landing as `merged`; counts of the demo's beads | nothing: no other depot, group, crew member, peer, yard default route, count, quota, kept slot, mail, journal, memory or ask, and no sequence number that counts the yard's other events. Bead 4 proves it against a yard that holds a second depot |
| signalbox.yardr.dev, the public page | anyone | if mckean adds `demo` to its list (5.1), the same as the line above | the five depots it shows today, and the whole yard's groups, crew and counts, as today |
| footplate | mckean, on his own device, off the shared screen | his Decide holds the demo's cards, since `demo-decisions` lists him alone; he makes the pick there | everything he can read today; it is never the window shown, unless 5.1 takes one of its costs |
| the web view | nobody, in the demo | — | it reads the whole yard; not shown (section 4) |

**Asks and cards on signalbox.** A card's text does not show on signalbox. The demo files no ask. Its card is a parked bead, whose words are its body (public, and written for that) and its moves. Were an ask filed on a demo bead, the ask event would reach signalbox with its kind and bead alone, and its question would not. The pick shows on the demo's signalbox as the bead's move from `approve` to `approved`. The landing shows as the bead closing `merged`. The card itself is on the shared screen only if 5.1 puts footplate there.

**Written for strangers.** Everything on a demo bead is public or may become so. That covers the body, the notes, a reviewer's words and an act's note. Notes are hidden today, but a later change to a server's arguments would show them. The roles, the bead bodies and the acts' notes are written as such: no name of this yard's people, depots, beads or memories.

### 3.8 What the room sees, in order

1. The demo's signalbox, the `demo` line empty but for four wagons in backlog, titled `Replayed · …` in a replayed run.
2. mckean moves the four to `new`, on his own footplate off the screen or with `demo-line send`. Each wagon leaves backlog: the first pick.
3. A builder claims one: a wagon at work. The agent's pane is not put on the shared screen: herdr's window lists every pane of the yard's session, other depots' agents among them. In a replayed run the pane would show only the stand-in's idle box anyway.
4. Reviews: bead 3 goes back to `new` once, the loop back.
5. Each reviewed bead parks in `approve`, the stage a person works. mckean picks "done" on his device; the wagon moves on.
6. The landing: `demo-assembly` runs the toy's test and merges; the wagon leaves as `merged`.
7. `demo-line reset` for the next showing.

### 3.9 The isolated yard, for a stage with no network

Where the room has no network, footplate cannot reach the edge and signalbox.yardr.dev is out of reach. There the same directory runs in an isolated yard: `isolated-yard up` then `D/e contrib/demo-line/demo-line up --home …`, every agent the stand-in, signalbox served from the checkout on a free loopback port against that yard's web view. Nothing private can show, since that yard holds nothing else. The run is a replay, and the titles say so as on this yard.

### 3.10 The picks not taken

A **link to watch** (pick 2) is mostly here already: the demo's signalbox (3.7) is a public link that shows the demo whenever it runs. What pick 2 adds is a timer that runs it unattended. That is `demo-line reset --replayed && demo-line go` from a timer, on the yard that builds yardr, and it needs no hosted yard. A **hands-on trial** (pick 3) shares the line, the seed and the beads, and differs in everything else: a yard per visitor, sign-up, isolation and a spend cap. The `contrib/demo-line` directory is what it would import.

## 4. Left out

- **The web view.** It reads the whole yard, and `web_as` sets who it acts as, not which depots it reads. Filtering it is new code for a surface the demo does not need, since the demo's signalbox shows the line.
- **A user `demo` paired to a footplate on the shared screen, as the default.** The first draft of this design proposed it. Decide would hold the demo alone, but every other place of that device can open any depot's beads and notes (2.2), so it does not meet the boundary; it is one of 5.1's options, with that cost named.
- **A per-user depot scope in yardr, as part of this design.** It is the one change that would let footplate meet the boundary on this yard. It is a change to every read a device makes (beads, notes, events, lines, groups, crew), on the socket and through the edge, and to what a pairing promises: a security change of its own, larger than the demo. 5.1 names it as an option and the bead it would start.
- **A yardr command for reset** (`yardr depot reset`). A depot's work is closed, not deleted, and what "start again" means is this demo's own. It belongs in its script, not in the core.
- **A reset that stops a working agent.** The daemon stops a closed bead's session once its agent is idle (2.6). A script that killed a pane mid-turn would race the daemon's own teardown; `reset` waits for it, or refuses (3.6).
- **The yard's own sequence numbers and the quota on the demo's signalbox.** Keeping them would spare bead 4 its numbering, but the gaps would say how busy the rest of the yard is between two of the demo's moves, and the quota how much the whole subscription has spent. Neither names another depot, yet both are the yard's and not the demo's, so the server the room sees sends neither. The public page keeps both, as today.
- **A recording.** The stand-in replays the yard's real mechanics, with real moves, routes, a card and a landing. A video would show none of them live and could not be paused for questions.
- **Forcing the loop back in a real run.** A role that always sends back the first review would be a staged run presented as real.
- **A separate yard as the main road.** mckean picked this yard so the demo shows on signalbox.

## 5. Open questions

### 5.1 The boundary, against "show it on public signalbox" and a card in the room

mckean's answer and the yardmaster's rule pull apart in two places, and the design cannot settle either for him.

**Signalbox.** mckean wrote "then we can also show it on public signalbox". The public page shows five other depots and the whole yard's groups, crew and counts (2.1), so a demo shown there has the yard's other work beside it, by mckean's own earlier choice to build in public.

- **(a) The demo's own signalbox only** (3.7): a second server with `--only depots`, at a hostname of its own. It meets the boundary. It costs bead 4 (a signalbox flag, with its test) and a second launch agent and tunnel hostname, which are the operator's to add.
- **(b) `demo` added to the public page's list only.** No new code. The room sees the demo beside the yard's other depots, which are public already; the boundary is not met.
- **(c) Both.** The room is shown (a); anyone who opens signalbox.yardr.dev also finds the demo there.

I would take (c): (a) is what goes on a shared screen, and adding the demo to a page that is already public exposes nothing new.

**Footplate.** No footplate of this yard meets the boundary, whoever it is paired as (2.2).

- **(a) No footplate on the shared screen.** The picks are made on mckean's own device or with `demo-line send`, and show on the demo's signalbox as moves (3.8). It meets the boundary at no cost. The room sees no card.
- **(b) A footplate paired as a user `demo`, sole member of `demo-decisions`**, on a second device. Its Decide holds the demo alone; its other places can open every depot's beads and notes. It meets the boundary only as long as the presenter opens no other place, which is a habit, not a guard. It costs one `yardr user add` and one pairing.
- **(c) A per-user depot scope in yardr** (section 4): a user's reads limited to named depots, so the `demo` device of (b) reads the demo and nothing else. It meets the boundary for good. It is its own design bead before any build, and would come after the demo ships.
- **(d) The card shown from the isolated yard** (3.9) on a second screen, beside this yard's run on the demo's signalbox. It meets the boundary, but the card is not the one the public page shows moving, which the presenter has to say.

I would take (a) now, and (c) as a separate design if mckean wants the card in the room for good.

### 5.2 The model of a real run

- **(a) Claude Haiku** through the existing Claude login: cheapest of what the yard has, quick, and likely to miss the README rule once.
- **(b) The model of the yard's builders** (Sonnet): surer, slower, dearer.
- **(c) Another provider's cheap model**, to show a second harness.

I would take (a).

### 5.3 Where the toy repository lives

- **(a) Local only**, `<home>/demo/repo`, made by `up` from `seed/`. Nothing leaves the machine; the code is seen only in footplate's notes and herdr.
- **(b) A public repository** (`yardr-dev/demo-tally`), so a viewer can open the commits. That needs a remote the landing pushes to, and a reset that force-pushes, which a public repository's history would show.

I would take (a).

### 5.4 Where the line lives

- **(a) `contrib/demo-line/`** in this repository, built and tested beside the stand-in.
- **(b) `packs/demo`**, embedded, so any yard can `yardr line apply demo`. That puts a toy line, a seed and acts into every binary, and the stand-in would still need a checkout.
- **(c) yardr-packs**, apart from yardr, where the stand-in is not.

I would take (a).

### 5.5 If the stand-in cannot run on this yard

If `ZDOTDIR` does not put the stand-in first in a pane (3.5):

- **(a) Replays only in the isolated yard**; this yard runs only real demos. Nothing new.
- **(b) A group setting naming the program herdr starts.** herdr 0.9's `agent start` takes the kind as its "canonical executable" and has no option for another program (`herdr agent start --help`), and yardr's kinds are the kinds herdr starts (`HerdrKinds` in `internal/agents/kinds.go`), so a kind of its own for the stand-in is not open either. (b) therefore takes two changes, in order: herdr gains an option to start a kind's agent with a named program; then yardr's herdr runner passes a group's `program=` setting to it (`internal/runner/herdr/herdr.go`, `brief`). They would be beads 6 and 7 of section 6, shaped when (b) is taken.

I would take (a) first, and (b) only if mckean wants replays on this yard's signalbox.

## 6. The beads it would become

In the order they would land. Each is tested in an isolated yard (`contrib/isolated-yard`) or, for bead 4, against a yard of its own, never on this yard; the operator runs `demo-line up` and adds the launch agent on this yard after the last one lands. Beads 1, 2, 3 and 5 are of depot `yardr` and change `contrib/demo-line/`; each changes the files the one before it left, so each waits for the one before. Bead 4 is of depot `signalbox` and changes no file of the others.

1. **Add the demo line's toy project and prepared beads.** Goal: `contrib/demo-line/seed/` (the `tally` command, README, tests, `test` script) and `beads/` (the four bodies, 3.4), with a README. Where to look: 3.2 and 3.4; `contrib/isolated-yard/README.md` for the shape of a contrib tool. Done when `seed/test` passes in a copy, each bead's change, made by hand in a scratch copy, passes it too (bead 3's only with the README line), and the bodies name nothing of this yard. Depends on nothing.
2. **Add the demo line and `demo-line up`, `reset`, `go`, `stop`, `status`.** Goal: `pack.yaml`, roles, stage files and the script of 3.3 and 3.6, for real runs only; `demo-decisions` lists the operator alone. Where to look: `packs/starter/pack.yaml`, `docs/lines.md` (Routes), `yardr route add --help`, `yardr session list --help`, 2.6. Done when, in an isolated yard with a stand-in builder: `up` makes the depot, groups and routes with every agent group at limit 0; `reset` twice in a row leaves four open beads and the repository at `demo-start`; a second depot's beads, branches and worktrees are untouched by `reset`; `yardr bead show` on a `demo` bead in `new` names the demo's own route; and with a demo bead's agent kept in its turn (the stand-in's `busy` file), `reset` exits 1 naming that session and leaves the bead's branch, its worktree and the repository's base as they were, and a `reset` after the agent goes idle succeeds. The last three are tests beside the script. Depends on 1.
3. **Play the demo with the stand-in: `reset --replayed`, the acts.** Goal: the `replayed` label, the `Replayed · ` titles, the stand-in's env file and `run` line, `act`, and the acts of 3.5. Where to look: `contrib/isolated-yard/fake/main.go` (`runFile`), 2.4. Done when, in an isolated yard, `reset --replayed && go` and a move of all four beads to `new` brings each to `approve` with bead 3 sent back once, and a pick lands all four as `merged` in under ten minutes; and `up` proves `command -v claude` in a `demo-replay` pane, and stops with what the shell read where it is not the stand-in. Depends on 2.
4. **Serve the named depots and nothing of the rest of the yard: signalbox `--only depots`.** Depot `signalbox`. Goal: the flag of 3.7, which cuts groups to those a served depot's routes or flow stages name, routes to the served depots' own, crew and peers to none, events to those of a served depot, the quota to none, the layout to the served depots' slots, and the status and badge counts to the served depots, and numbers what it sends with its own sequence. Without it the server behaves as today. Where to look: signalbox `scripts/serve.mjs` (`routes()`, `takeSnapshot`, `relay`, `answerFeed`, `refuel`, `passes`, the status counts), `src/project.ts` (`yardOf`, `quotaOf`), `src/layout.ts` (`place`), `src/player.ts` (how the page orders and resumes by number). Done when a test serves a yard of two depots, each with its own group, route, crew member, bead and note, plus a yard default route, a crew event, a peer, a quota command that answers, and a layout file that remembers the other depot's flow and stages, with `--depot <one> --only depots`, and finds no name, id, title or count of the other depot, its group, the yard default route, the crew, the peer or the provider's allowances in `/api/snapshot`, `/api/feed`, `/api/bead/<id>`, `/api/status` or `/api/badge`; with events of the other depot between two of the served one's, in the snapshot's window and again on the feed, the two are sent with consecutive numbers and the snapshot's `log.seq` is the second's; a page that resumes with `after=` the first gets the second and nothing else; the feed sends no `quota` event; and the same yard served without the flag answers as before. Depends on nothing; it may land at any time before 5.
5. **Show the demo to the room: the demo's signalbox.** Goal: the README says how to run the second signalbox (`--depot demo --hide notes --only depots`, a free port, a launch agent and a tunnel hostname, the operator's steps as mem-2986 gives them for the public one), what each surface shows (3.7), and the footplate answer of 5.1; `demo-line status` prints the demo's signalbox address where the README's step set one. Where to look: 3.7 and 3.8, signalbox's README. Done when, in an isolated yard that holds a second depot with beads at work, a demo run served this way shows the demo's line moving and nothing of the second depot, checked by reading the server's snapshot and feed for that depot's name. Depends on 3 and 4. A footplate option of 5.1 other than (a) adds a bead here, shaped when it is taken; beads 6 and 7 of 5.5(b) come after 3, also shaped then.
