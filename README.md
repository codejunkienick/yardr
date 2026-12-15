<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/yardr-lockup-stacked-light.svg"><img alt="yardr" src="docs/assets/yardr-lockup-stacked-dark.svg" width="128"></picture></p>
<p align="center"><a href="https://github.com/yardr-dev/yardr/actions/workflows/ci.yml"><img alt="ci status" src="https://github.com/yardr-dev/yardr/actions/workflows/ci.yml/badge.svg?branch=main"></a>
<a href="https://signalbox.yardr.dev"><img alt="yard status" src="https://img.shields.io/endpoint?url=https://signalbox.yardr.dev/api/badge"></a></p>

Your coding agents' changes, reviewed, tested and merged.
Why it exists: [I made fire: the rise of the 0x human](https://yardr.dev/why).

yardr carries each change through the review and tests your depot configures. The tests run on exactly what will merge, on your machine, with your logins.

Route beads of work to whoever works them. A **bead** is a durable unit of
work. **Routes** send open, unblocked beads in a **stage** to a **group**; a
group's **runner** starts the work (an agent in herdr, a shell command, or
nobody: a human). Whoever works the bead advances it to the next stage or
closes it, and the next route takes over. A **depot** is where a bead is
worked: a git repository, or a plain directory. Roles are not built in:
"builder" or "reviewer" is just a group plus a prompt file.

## How you use it

Once the yard runs, you talk to the yardmaster: in a terminal (`yardr chat`), in the web view
(`yardr web start`, then `yardr web open`), or in [footplate](https://github.com/yardr-dev/footplate),
the desktop app, which also answers the yard's questions and shows the line. What waits for you shows in each.

## Principles

A design or a change to yardr is judged by three things.

- **Generalization.** Few concepts, each carrying many cases.
- **Composability.** The concepts combine without knowing each other.
- **Simplicity.** One store, one writer, events in order; the smaller
  mechanism is chosen and the special case is left out until use asks for it.
  Nothing polls the store: the dispatcher wakes on a committed write,
  re-reads state and acts idempotently, so a restart is just another pass.

## Install

On macOS and Linux, arm64 and amd64, with no Go needed; it fetches the latest release, checks it and installs into `~/.local/bin`:

```sh
curl -fsSL https://yardr.dev/install.sh | sh
```

From a checkout, with Go: `./install.sh --from-source`.

yardr needs git, herdr and an agent harness (claude, codex, …) on PATH; `yardr doctor`
says which are missing, and [docs/install.md](docs/install.md) has the rest.

## Core concepts

- <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/pictograms/track-plan-bead-light.svg"><img alt="Bead" src="docs/assets/pictograms/track-plan-bead-dark.svg" height="24"></picture> **Bead**: one durable piece of work, with a type, a stage, notes and
  dependencies. Not a branch or an agent's session: those come and go while
  the bead is worked.
- **Stage and flow**: a stage is one step of a bead's life (`new`, `review`);
  a flow is the stages and the moves allowed between them. A flow does not
  say who works a stage.
- **Route**: which group takes the beads of a stage. A rule, not an
  assignment of one bead.
- **Group and runner**: a group is who works a stage, and its runner is how
  the work starts: `herdr` (an agent), `exec` (a command), `manual` (people)
  or `peer` (another yard). Not a role: a role is a group plus a prompt file.
- <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/pictograms/track-plan-depot-light.svg"><img alt="Depot" src="docs/assets/pictograms/track-plan-depot-dark.svg" height="24"></picture> **Depot**: a git repository or a plain directory that beads are worked in.
  Not a project kept in the store: the code stays in the repository, and
  the store holds where it is and what tests it.
- **Line**: a depot's way of working: flows, groups, roles and crew.
- **Connector**: a service the yard calls or hears, with declarations and mint programs.
- **Page frame**: the HTML template around pages in the browser view.
- <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/pictograms/track-plan-crew-light.svg"><img alt="Crew" src="docs/assets/pictograms/track-plan-crew-dark.svg" height="24"></picture> **Crew**: the always-on agents of the yard, tied to no bead; the yardmaster
  is the one that coordinates. Not the agents that work beads: those are
  sessions a group starts for one stage.
- **User**: a person of the yard, a name and an inbox; the operator is the
  one who runs it. Not an account: there is no password, and who acts is
  `$YARDR_ACTOR`, else the login name.
- **Peer**: another yard this one is linked with by its key; signed messages
  and mail cross the link. Not a shared store: each yard keeps its own.
- **Source**: the record a connector declares for a service outside the yard
  (Linear, GitHub, Pushover) that hooks receive from and calls go to. Not
  built in one by one: a new service is declared by one file.

[docs/glossary.md](docs/glossary.md) has all of yardr's words, each with what it is.

## Quick start

```sh
yardr                                   # the onboarding: answer the form; it starts the yard and the yardmaster

# what either sets up, by hand, for a repository in ~/projects/webapp:
yardr depot add webapp ~/projects/webapp --base main
yardr depot init webapp                 # flow, groups, roles and routes from the starter line, and a guess at what tests it
yardr depot show webapp                 # test: the command builders, reviewers and the assembly run; none is set when the repository does not say

# one bead down the line: backlog, new, review (then review-security, if its diff needs it), clear (your yes to land it), approved, merged
id=$(printf '%s\n\n%s\n' 'Add login page' 'Use the OAuth flow' | yardr bead create - --depot webapp -b -) # title and body on stdin; it starts in backlog
yardr bead advance "$id" --to new       # a builder takes it from here, then a reviewer, then the assembly lands it
yardr watch                             # every event as it happens
yardr session list --running            # what agents and scripts work on now
yardr bead show "$id"                   # the bead, its notes and where it stands
yardr doctor                            # at any time: what the yard has and what it lacks
```

[docs/setup.md](docs/setup.md) has the setup as forms and as a script,
[docs/line.md](docs/line.md) how a bead moves and how one is worked, and
[docs/README.md](docs/README.md) every page and the code's layout.

## Commands

Every command takes `--json`, and `yardr <command> --help` says the rest; the retained `yardr pack` verbs still run, and use `yardr line` for lines and `yardr connector` for connectors.

| for | commands | what they are for |
|---|---|---|
| the work | `bead`, `dep`, `ready`, `session`, `flow`, `route`, `group`, `depot`, `line`, `connector` | beads and the edges between them, what is ready and what is being worked; the stages a bead goes through, who works each, where, and the depot lines and service connectors |
| people and crew | `crew`, `user`, `mail`, `inbox`, `chat`, `react`, `timer`, `review`, `prime`, `remember`, `recall` | the always-on agents and the people of the yard: mail between them, what waits on you, what an agent reads when it starts, what the yard remembers |
| outside | `hook`, `source`, `call`, `reply`, `thread`, `link`, `subscribe`, `unsubscribe`, `limits`, `peer`, `edge` | services outside the yard and other yards: what comes in, what goes out, the issues beads belong to, who is told what |
| the yard | `init`, `setup`, `doctor`, `status`, `up`, `down`, `server`, `daemon`, `store`, `settings`, `events`, `watch`, `web`, `bdp`, `otel`, `harness`, `version` | creating a yard and setting it up, what it has and what runs, its processes, its store and settings, its events, and the views of it |

## Acknowledgements

- **Required.** yardr needs [herdr](https://herdr.dev): it starts every
  agent through it, and reads its agents' state and panes from it.
- **Implemented, in part.** [BDP](https://github.com/gastownhall/bdp),
  the Bead Protocol: `yardr bdp serve` serves its Core reads;
  yardr claims no conformance to its profiles ([conformance](docs/bdp.md#conformance)).
- **Inspiration.** [Beads](https://github.com/steveyegge/beads), where the
  bead comes from, and [Gas Town](https://github.com/steveyegge/gastown), by
  Steve Yegge, and [Gas City](https://github.com/gastownhall/gascity): the
  town of agents with a mayor and roles. yardr owes them its ideas and its
  vocabulary.

Thank you to everyone who built them.

## Contributing

Issues and pull requests from outside are welcome. For work beyond a small
fix, open an issue first. Small changes that do not grow the codebase are
likeliest to be taken. A contribution is given under the project's
[licence](#licence); no sign-off or agreement is asked. A maintainer first
says yes to one commit before it is read or run. The yard reviews it and posts
its review as a comment, then runs its own CI; a maintainer merges. The yard
may push a fix onto your pull request's branch as its GitHub App, so keep
"Allow edits by maintainers" on. [More](docs/lines.md#the-contributors-line).

## Licence

Source-available under the Functional Source License, FSL-1.1-ALv2
([LICENSE](LICENSE)): use, change and run it for anything except a competing
product or service; each release becomes Apache 2.0 two years after it was
made available.

The licence covers the code. It does not cover the name yardr or the ram,
which are the project's marks (the FSL's Trademarks clause): a fork takes a
name and a mark of its own.
