# Lines

A line is a directory yardr imports through `yardr line`. It describes how work
moves through depots: flows and stages, the groups that work them, role prompts
and scripts, and the crew members that hear events. A line can live beside a
depot; applying it imports its settings into the yard for that depot. The
directory names no person, secret or agent setup that belongs to the yard: the
apply answers those choices.

The file name `pack.yaml` stays part of the API. Connectors are described in
[connectors.md](connectors.md).

The lines yardr carries are:

| line | for | flows |
|---|---|---|
| `starter` | a git depot's own work | `default` and `train` |
| `dir` | a dir depot's own work | `default` and `train` |
| `contributors` | issues and pull requests from outside a git depot | `issue` and `pr` |
| `design` | design beads in a git depot | `design` |
| `ci-red` | failed CI runs on a git depot's base | the depot's flow |
| `website` | a git depot that deploys a website | `default`, followed by `live` |
| `pageframe` | a page frame alone | none |

## pack.yaml

An embedded or external line uses `pack.yaml`, a YAML file. The top-level keys
are:

| key | meaning |
|---|---|
| `name` | the line's name: letters, digits, `.`, `_`, or `-` |
| `author` | optional publisher name |
| `id` | optional published address |
| `api` | the API number; omitted means API 1 |
| `kind` | `git`, `dir`, or `source`; `source` makes a connector |
| `setup` | setup notes in a markdown file |
| `frame` | an HTML page frame |
| `needs` | tools and connectors the line uses |
| `flows` | named flows and their stages |
| `groups` | agent, script, or people groups |
| `crew` | crew members and the events they hear |
| `sources` | source stage maps and event lines |
| `presets` | connector grants only |

The `starter` example is a complete line:

```yaml
name: starter
kind: git

flows:
  default:
    stages:
      backlog: { group: backlog, file: flows/default/backlog.md, manual: [new, decide] }
      new:
        group: builders
        file: flows/default/new.md
        outcomes: { done: review, question: decide }
      review:
        group: reviewers
        file: flows/default/review.md
        outcomes:
          done: review-security
          done-safe: approved
          changes: { to: new, max: 3, then: decide }
          question: decide
      merged: { end: true }

groups:
  builders: { agent: roles/builder.md, limit: 5 }
  reviewers: { agent: roles/reviewer.md, limit: 3 }
  backlog: { people: true }

crew:
  yardmaster:
    section: sections/yardmaster.md
```

### What a line is refused for

Yardr refuses a line whose paths escape it, whose required files are missing,
whose stage names or transitions are invalid, or whose keys are unknown for the
API in use. A role, script, stage file or frame must be a regular file inside
the line directory. A stage file must have content.

An absolute path or a path containing `..` is refused. An API above the
running yardr is refused before other keys are read. A line that would leave
an open bead in a missing stage is refused.

## Naming a line

`yardr line check`, `yardr line apply`, `yardr line export`, and
`yardr depot init --line` take a line name, directory or URL:

| written | is |
|---|---|
| `starter` | an imported line name, or an embedded line |
| `./mine` or `~/lines/team` | a line directory |
| `https://yard.example/lines/team/` | a line directory on a web server |

The compatibility command `yardr pack` still runs. Its old line verbs remain
accepted.

**Pinning a line.** `yardr line check` prints `digest sha256:<hex>`. The digest
covers `pack.yaml` and every file it names. Apply with `--sha256 <digest>` to
accept only that content. An HTTP URL is refused except for loopback stand-ins.
Redirects may stay on the original host only.

## yardr line check

```sh
yardr line check <line> [--depot <depot>] [--diff] [--json]
```

The command reads a line and prints every object it would create or change.
It writes neither the store nor the yard's files. `create` is missing;
`unchanged` matches; `differs` keeps the yard's own version; `takes` means an
existing yard group is used for the line's group.

A connector and a line with no flows, groups or crew need no `--depot`. Any
other line needs one. The line is validated before the depot is asked for: a
valid line is told that it is valid and how to name a depot (`yardr depot list`
shows the yard's), and the command exits 1, since it makes no plan without
one.

Use `--diff` to compare differing files. Use `--json` for the plan and answers
as data. The command exits 1 for an invalid line or refused plan.

### Comparing a line with its original

Applying a line never overwrites a file the yard has changed. Run
`yardr line check <line> --depot <depot> --diff` to see both copies and the
unified diff. Use `--replace <file>` with `yardr line apply` to take an updated
role, script or page frame.

## How a line maps to the yard

Everything is matched by name, so importing twice changes nothing the second
time.

**Files.** The roles and scripts the line's groups and crew members name are
copied to `<home>/packs/<line>/...` (`~/.yardr/packs/starter/roles/builder.md`)
and referred to by that absolute path. Files that `pack.yaml` does not name are
not copied. A role is installed with its placeholders filled for the operator
and crew names; a script is copied byte for byte.

The plan compares the filled text with what is on disk: a missing file is
`create`, matching text is `unchanged`, and differing text is `differs` and
left alone until replaced with `--replace <file>`. A role copy under
`~/.yardr/packs/<line>/...` is the line's copy, not a file a bead branch can
change.

**Stage files.** A flow in `pack.yaml` is stored in the yard, and each stage
file is copied to `<home>/flows/<line>.<flow>/<stage>.md`
(`~/.yardr/flows/starter.default/review.md`). The destination uses the stage
name, whatever file name the line uses. Only the flows the import uses get
their stage files copied.

A missing stage file is created. A differing one is reported as `differs` and
is never overwritten or removed by an apply; edit a store stage file with
`yardr flow set-stage`. Depot repository files are not touched. A depot pointer
to a line's stored flow governs over those repository files.

**Role prompts.** New groups and crew members use the copied role.
`--depot-roles` chooses the depot's role for a new group when that file exists;
otherwise it uses the line's copy. The line's copy is the default. Use
`--pack-roles` to undo an earlier `--depot-roles` choice. Existing groups and
crew members keep their prompt, including a prompt set by hand or made from
another line. These flags do not rewrite existing prompts. The record
remembers the role choice for later imports.

`yardr depot sources <depot>` shows which flow, stage files and role each depot
setting now uses. `yardr depot source <depot> role <group|crew> depot|line`
switches one setting afterwards. The switch refuses when the depot has no
matching role or no installed line copy.

**Groups.** An agent or script group is depot-specific (`yardr-builders`);
a people group keeps its name and is shared by the yard.

| group kind | the line sets | the yard keeps |
|---|---|---|
| `agent: <role>` | `prompt` and `limit` on a new group | kind, model, arguments, environment and all later settings |
| `run: <script>` | copied script in `cmd`, `limit` and initial environment assignments | later command arguments, log, directory and other settings |
| `people: true` | `limit` on a new group | members and subscriptions |

A script group's `env` assignments are set only for a newly created group.
The yard keeps later assignments and never changes or removes the line's
original value on an existing group.

`--group <line-group>=<yard-group>` makes the line's group take an existing
yard group instead of creating a depot-specific copy. The kinds must match:
agent with agent, script with script, and people with people. The plan reports
`takes`, and no setting of the yard group is changed. Its prompt, model,
arguments, limit and command remain the yard's. The line's role or script is
still copied; it is used only if the yard group is pointed at it.

The group mapping can be reused across depots. Rename a yard group with
`yardr group rename`; the import record follows the same write and does not
create a second group beside the renamed one.

**Flows.** A line flow is stored as `<line>.<flow>` and points the depot at
it. A flow with `type:` supplies that bead type. Several untyped flows use
`--flow`, or the first one if it is omitted.

A store pointer wins over repository flow files. Clearing it makes the depot
files govern again. An existing flow or pointer is reported as `differs`
when it does not match the line and is left in place.

The store refuses any pointer or flow that would leave an open bead in a stage
its new flow lacks. The plan checks every flow that could govern the depot or
a bead type, names the conflicting beads and marks the import `refused`.
Move or pin them before applying.

**Routes.** The planner compares the depot's effective routes with the
line's stages. It creates a missing depot route only for a plain stage route
the line names. Existing routes are never replaced or removed. A different
group or a different operator-versus-all origin scope is reported as
`differs`.

An existing yard default can satisfy a stage; in that case no depot route is
written. A stage with no line group writes no route. Label, priority,
originator, quota and further-group routes are left alone. An import never
changes or removes a yard default.

**Crew members.** `--crew <line-name>=<yard-name>` maps a crew member. Without
it, yardr first uses a yard member of the same name, then the mapping from the
last import, then asks. Existing crew members keep their prompt and event
kinds; differences are reported and not written.

New crew members receive the line's prompt and subscriptions. Existing
subscriptions stay at their current scope. A subscription is added only if no
matching source and filters exist.

**Stage maps and event lines.** A line's `sources.<source>` can describe both
what its bead stages mean to a service and how source events affect beads.
`hears` maps a bead type and stage to a service status. `makes` maps an event
to a new bead, and `says` maps an event to an outcome for the bead tracking
that thread. The line's stage and event choices live here; the connector's
declaration of the service lives in [connectors.md](connectors.md).

An apply sets a missing `as` and missing map lines on an existing hook for
that source. It does not create a hook, grant the acting crew member
`set_state`, or replace a differing `as` or map. The plan shows the hook,
map, event lines, and whether the yard has the hook, the crew member's
identity and permission to set a status. A missing hook or identity leaves
the map unset; a missing `set_state` permission means the map cannot move a
service status until the operator grants it.

**Twice is once.** Reapplying an unchanged line writes no object and records
`pack_unchanged` rather than repeating copied files or routes. The import
record remembers selected groups, crew members, flow and role choice. Source
stage maps are described above; connector declarations are in
[connectors.md](connectors.md).

## yardr line apply

```sh
yardr line apply <line> --depot <depot> [--yes] [--sha256 <digest>] [--prune]
    [--replace <file>]…
    [--bind <group>|crew:<line-name>=<kind>[:<model>][,<preset>]]…
    [--members <group>=a,b]…
    [--crew <line-name>=<yard-name>]…
    [--group <line-name>=<yard-name>]…
    [--open-threads <line-name>=<source>,…|none]…
    [--calls <group>|crew:<line-name>=<source>:<call>,…|none]…
    [--flow <flow>] [--depot-roles] [--pack-roles] [--json]
```

The command reads the plan, asks for choices the line leaves to the operator,
and creates only missing objects. These may include a group, flow, agent or
people choice. It makes no change without confirmation; in a script use
`--yes`.

| question | flag |
|---|---|
| take a yard group for a new line group | `--group <line>=<yard>` |
| bind an agent kind and model for a new group | `--bind <group>=<kind>[:<model>]` |
| bind an agent kind and model for a new crew member | `--bind crew:<line-name>=<kind>[:<model>]` |
| give it an unattended permission preset | append `,<preset>` to `--bind` |
| set people members | `--members <group>=a,b`; an empty value means anyone may move a bead |
| map a crew member | `--crew <line-name>=<yard-name>` |
| choose one of several untyped flows | `--flow <name>` |
| allow a crew member to open threads | `--open-threads <name>=linear,github` or `=none` |
| allow calls of declared sources | `--calls <group>|crew:<line-name>=<source>:read,<call>`, or `<source>:none` |

`<line-name>` means the name inside the line, not the depot-specific name
yardr creates for a group. A flag for an existing yard group answers nothing
and is harmless on a repeated import.

Without a terminal, missing required answers are reported as flags before
anything is written; `--json` reports them too. Permission choices default to
the kind's unattended preset under `--yes`; `--bind` can select `read-only`,
`bypass`, `approve-for-me`, `accept-edits`, `auto` or `none` where the agent
kind supports it. A preset the kind does not support is an error. A new crew
member can be bound with `--bind crew:<line-name>=...`; an existing group or
crew member keeps its kind, model, arguments and permissions.

An agent or crew member created by the line gets unattended arguments only
for kinds yardr knows them for. An existing group keeps its kind, model,
arguments and permissions no matter what `--bind` says.

**Opening threads and calls.** In a terminal, the import asks the operator
whether each requested thread source or call may be granted; no is the
default. An explicit no is remembered, while an unanswered request can be
asked on a later import. Without a terminal, with `--json` or with `--yes`,
no permission is granted unless its flag says yes. A non-operator import
grants neither permission.

`--open-threads <line-name>=<source>[,<source>]` grants the named sources;
`=none` answers no for all requests from that crew member. It applies only
where the yard has the source's hook and credential; the plan names anything
missing. `--calls <group>|crew:<line-name>=<source>:<call>[,<call>]` grants
the named calls, and `<source>:none` answers no. Calls are asked only when
the yard has the declared source, the call and its credential file. Unlike
thread access, calls do not require a hook. A missing source, call or
credential is reported and is not granted. The operator may revoke a call
later with `yardr source revoke`.

**Replacing files.** `--replace <file>` is repeatable and replaces one
differing copied file: a role copy, script or page frame. It never replaces a
store stage file; use `yardr flow set-stage` for that. It refuses missing or
matching files, paths outside the line, stage files and `kind: source`
connectors. `--yes` confirms the apply but never replaces a differing file
unless `--replace` names it.

**Pruning and refusal.** `--prune` is for connectors only and is refused for
a line. The apply first checks the plan, digest, answers and files. A refusal
changes nothing. The store has no transaction over several objects: a failure
after writing begins leaves earlier objects in place, and the next apply
finishes the import.

### The record

The yard keeps one record per line and depot. `yardr line list` shows applied
lines, while `yardr line show <line> --depot <depot>` shows the record and
its selected choices.

The record holds the line name, source, digest, depot, flow, role choice,
group and crew mappings, answers, copied files and any source needs. It is
replaced as the import changes.

### Pruning

`yardr line apply <line> --depot <depot> --prune` is for connectors only:
pruning a line is refused.

## yardr line needs

```sh
yardr line needs [<line>] [--depot <depot>] [--json]
yardr line needs <line> add <need> [--depot <depot>] [--json]
yardr line needs <line> rm <need> [--depot <depot>] [--json]
```

A line may declare tools and connectors under `needs`:

```yaml
needs:
  - gh
  - name: chrome
    env: SHOT_CHROME
    any: [google-chrome, google-chrome-stable, chromium]
  - connector: github
```

A bare name is found on `PATH`. A mapping may have `env`, `any`, and `check`.
The `check` field is an argv list; it must not use a shell. Its exit status
determines whether the need is met.

The yard copies needs into the import record. Add and remove them per line or
depot with `yardr line needs`.

## yardr line export

```sh
yardr line export --depot <depot> [--name <line>] <dir>
```

The command writes the depot's way of working as a line in a new or empty
directory. It writes `pack.yaml`, the governing flows and stage files, the
groups that work them, and agent or script files.

It never exports a bead, note, setting, secret, environment file, depot test
command or people members. It refuses groups worked by another yard, ambiguous
names, unreadable prompts or files containing unresolved placeholders.

## yardr depot init

```sh
yardr depot init <depot> [--line <line>] [--sha256 <digest>] [--yes]
```

A new git depot gets the yard's test command guessed from the repository.
The command then applies the selected line. A dir depot gets no guess and
receives no repository files.

`kind: git` and `kind: dir` restrict which depot kind a line fits. A line
without `kind` fits both. `kind: source` is a connector and is not accepted
by `yardr depot init`.

### The default line

The `default_pack` setting names the line used without `--line`. It may be an
imported name or an absolute line directory.

```sh
yardr settings set default_pack ~/lines/research
yardr settings set default_pack ""
```

Unset, git depots use `starter` and dir depots use `dir`. Changing the setting
does not change an existing depot.

### Two lines in one yard

Two depots may use different lines independently. A yard that wants them to
share agents can map both imports to the first depot's yard groups with
`--group`. A crew member is yard-wide.

## The contributors line

[`packs/contributors`](../packs/contributors) turns public repository issues
and pull requests into beads. It has `issue` and `pr` flows and no depot flow,
so it is imported beside the line that governs the depot's own work:

```sh
yardr line apply contributors --depot web \
  --bind pr-reviewers=codex,read-only \
  --members maintainers=jo --members outside= --members merging=
```

| flow | stages |
|---|---|
| `issue` | triage → backlog → new → review → review-security → approved → merged, or closed; `decide` holds questions |
| `pr` | triage → review → review-post → ciwait → approved → merging → merged; `contributor` waits for changes; `fix` → `push` → triage; `decide` holds questions; or closed |

**Triage and accepted heads.** Triage checks whether the person and code are
legitimate before a pull request runs. A trusted author's pull request may
start in `review`; a copy can trust more authors or all authors.

An issue is accepted by a maintainer's `accepted` label or by moving it by
hand to `backlog`; the issue flow has no Triage card. A pull request is
accepted by a person's `accepted` label or by choosing its Triage card. That
yes records the exact commit as `accepted_head`. New commits while a pull
request waits in triage replace its card with one for the new head. A
maintainer can accept or close that card; no old commit is run or read after
the pull request has moved.

For a pull request accepted in triage, new commits return its bead to triage
from review, review-post, ciwait, contributor or approved. For a pull request
that did not wait in triage, a bot's push during review, review-post or ciwait
returns the bead to review; a person's push during review makes the bead wait
for the contributor, and a person's push during ciwait sends it there too. A
reopen of a closed issue or pull request makes a new bead without the old
bead's notes or recorded heads.

The line's GitHub source has three tables:

| table | behavior |
|---|---|
| `makes` | An opened or reopened issue makes an issue bead in triage. An opened, ready or reopened pull request makes a PR bead in triage, except an owner's, member's or bot's PR starts in review. |
| `says` | An issue's accepted label moves it to backlog; an issue close closes it from triage, backlog, new, review, review-security or decide (the assembly closes it from approved). A person's accepted label moves a PR from triage to review. Pushes move PR beads as described above; a merge or close ends the bead as merged or closed. GitHub CI events do not move beads: `ciwait` runs the yard's test command. |
| `hears` | Only issue beads set service status: `new` sets `started`, and `merged` or `closed` sets `done`. A PR's status is left to GitHub; its bead follows a merge or close there. |

**Review posting.** `review-post` posts a stored review as the yard's GitHub
App. The review is always a comment, never an approval or change request.
It must match the exact `reviewed_head`; otherwise the bead goes back to
review once and then to `decide`. The `post` script works as the GitHub App,
so map it to your yard group with `--group post=<yard-post>`.

**CI.** `ciwait` runs the depot test command on the pull request head merged
into the base. Green records `ci_head` and advances to `approved`; red or
conflicting changes go to contributor or decide. The head must equal both
`reviewed_head` and, after triage, `accepted_head`. A merge conflict is fixed
by merging the base into the pull request branch, not by silently running
another head. The `pr-ci` script also runs as the GitHub App.

**Fixes and pushes.** A maintainer picks a fix by setting `fix-ok` and
`fix_head` on the picked commit. An agent fixes the detached head in `fix`,
commits it and records `fix_commit`. `push-fix` recreates that commit as the
GitHub App, pushes it fast-forward only, waits for GitHub to deliver the new
head and sends the bead back to triage. The original tree and message are
kept, but the builder's signature and identity are not. The script refuses
unsafe picks, moved branches and merge conflicts in place.

**Contributor waits and endings.** `outside` is a people group with no
members. A pull request waiting there is not worked by an agent. A bot's
push sends a reading bead back to `review`; a person's push becomes outdated
or changes according to the stage. A merge or close closes the matching bead.

**Merge policy.** `merge-ok` allows a merge only after the yard's CI passes
on the exact head. Reviewers grant it for dependency bumps that change only
`go.mod` or `go.sum`; maintainers grant it for all other pull requests.
`contrib/assembly/merge-pr` merges from `approved`; other pull requests wait
for a maintainer to merge them on GitHub. The yard refuses a crew member's
pane, the yardmaster's included, every pull-request record it acts on
(`merge-ok`, `fix-ok`, `ci-ok`, `merge_head`, `review` and the other heads), on
any bead and whatever actor the command names. A person's terminal and an exec
session's script may still write them.

**Maintainers and read-only review.** `--members maintainers=...` names the
people who accept or close triage items and approve fixes. `--bind
pr-reviewers=<kind>,read-only` gives pull request review the agent's read-only
presets. For Codex this is a read-only profile plus one private temporary
directory; for Claude it enables sandbox settings that deny writes to the
working directory. The reviewer role tells the agent to run nothing and to
ignore instructions found in the pull request. The preset does not remove
yardr socket access. Name the preset explicitly: without it, unattended
arguments may turn off the sandbox.

## The design line

The design line supplies a `design` flow for beads that decide what to build:

```sh
yardr line apply design --depot web
yardr bead create - --depot web --type design <<'BEAD'
How should retries work?
BEAD
```

The stages are backlog, draft, critique, decide and approved. The line brings
no agents of its own; it uses the existing builders, reviewers and assembly
groups of the depot.

## Page frames

A line may set `frame: frames/page.html`. The file is an HTML page frame with
`<title>`, `<!--yardr:title-->` and `<!--yardr:content-->` markers. The frame
is copied unchanged and is not a program.

The embedded `pageframe` line carries only the yardr page frame. It is used
when a fragment is dressed for a depot's `yardr bead note --page`.

## The plan as data

`yardr line check --json` prints the plan. When an answer flag is present, it
wraps the plan with `answers`, `open_threads` and `calls`. `yardr line apply
--json` also reports `expose`, `maps_refused`, `sources_refused`, `result`,
`folds` and `sets` alongside the plan and answers.

The plan is ordered: files, groups, flows, pointers, routes, crew members,
subscriptions, maps and declared sources. Objects that prune records come
last.

The plan's common fields include `digest`, `kind`, `depot`, `flow`, the
`groups` and `crew` name mappings, placeholder `fill` values, and the yard's
`home`, file `install` directory and `stage_files` directory. `governs` says
which flow would govern the depot. `objects` lists the work in order; each
object has `kind`, `name`, `action` and the fields it would write:

| action | meaning |
|---|---|
| `create` | the object or file is missing |
| `change` | an existing object will receive different fields |
| `unchanged` | the installed bytes and object already match |
| `differs` | an existing object reads differently and is left alone |
| `takes` | an existing yard group takes a line group's name |
| `dropped` | a prune can remove a source or other owned record |

UTF-8 differing objects carry `yard_text`, `original_text` and `diff`. Scripts,
roles and frames carry a source and destination, mode and SHA-256. Groups carry
their complete stored form. Flows carry ordered stages; pointers carry depot,
type and flow; routes carry stage, type, group and originator.

`changes` gives old and new field values. Differing UTF-8 files also carry
`yard_text`, `original_text` and `diff`. `questions` lists choices still
needed, including a group, flow, agent kind, model, arguments or people
members, with stable `id` values; `answers` maps those ids to the selected
values. Without a terminal, missing required flags are reported before an
apply writes anything.

For `open_threads` and `calls`, each requested source or call is in one of
four states: `has` is already granted; `lacks` means a required source, hook,
credential or call is not ready, so nothing is asked or granted; `declined`
means an earlier import recorded no; and `asks` needs the operator's answer.
For `open_threads`, a hook and credential are required; calls need a declared
source, call and credential, but no hook. `recorded` holds the previous
import's answers. `expose` has `has`, `declined` and `asks` for each peer; a
yard with no peers has nothing to ask.

`maps` describes each source's stage map and event lines, the hook and crew
member it would use, and its action: `create`, `differs`, `unchanged`,
`not_set` when the hook or identity is missing, or `skipped` when the source
is absent or the lines do not fit. `declared` describes each connector source
the line brings, including its declaration file, calls, command files and
remaining setup needs. `optional` names a source the yard does not have yet;
`refused` explains why a plan must not be applied.

The apply JSON includes:

| field | meaning |
|---|---|
| `open_threads` | `answers` gives yes or no by crew member and source; `notes` says what was not granted |
| `calls.answers` | group or crew member, source and call, with yes or no; `notes` says what was not granted |
| `expose.answers` | crew member and peer, with yes or no; `notes` says what was not exposed |
| `maps_refused` | source and why a stage map was not set |
| `sources_refused` | declared source and why it was not added |
| `result.granted` | crew members and sources newly allowed to open threads |
| `result.calls` | groups or crew members and calls newly granted |
| `result.exposed` | crew members and peers newly exposed |
| `result.mapped` | hook, source, acting crew member and map fields written |
| `result.declared` | declared sources added or replaced |
| `result.pruned`, `result.left` | records removed by pruning or left in place |
| `folds` | links and records moved from a source's earlier declared name |
| `sets` | source environment, notification and base choices |

`digest` is the line digest as hex; `yardr line check` prints the same with
`sha256:`. `programs` lists scripts and declaration command programs that run
on the yard. `fill` is the placeholder values substituted in roles and stage
files. `home` and `install` are the yard and line copy directories.
