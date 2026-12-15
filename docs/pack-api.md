# The line and connector API

A directory the yard imports ([lines.md](lines.md)) is a **line** (a way of
working for a depot), a **connector** (`kind: source`, a service the yard
calls or hears), or a **frame alone** (`pageframe`, a page frame and nothing
else). The commands (`yardr pack`) and `pack.yaml` keep the word `pack` for
all three, and the record a connector declares stays a `source`. The
directories in yardr's binary change with it. A line, connector or frame
alone built elsewhere, read from a directory or a URL, has to keep working when
the Go inside yardr changes, and this page is the promise that lets it. It
does for an author of one of these directories what [api.md](api.md) does
for the author of a chat window: it lists what is stable, says that later
builds only add to that list, and gives the list a number, so each can say
which list it is written for.

Three words:

- A **seam** is one place where an imported directory meets the yard: a key it
  writes, a variable its script reads, a command its script runs, an event it
  hears.
- **Stable** means a seam is part of the contract. A later yardr keeps it, or
  raises the API number.
- **Internal** means a seam is yardr's own and may change with any build. A
  An imported directory that uses one works today and is promised nothing for
  tomorrow. The directories yardr ships use some, because they ship with the
  build that has them. An imported directory built outside this repository
  must not.

## What applying a line or connector runs

A line or connector that names a program authorizes yardr to run its author's code as the
user who runs the yard. A program is a script that a group runs with `run:`,
or a file that a command of a declaration names. The one program git runs
instead is the git credential helper (`git.credential`): the import
installs it with the rest, and a depot's git runs it once it is pointed
at the copy. `yardr pack check`, and
`pack apply` before it asks anything, print the plan and end it with one line
that names the programs, after the digest:

```
digest sha256:<hex>

runs 3 programs of the line or connector as you: acme/normalize, acme/thread, scripts/land
```

The paths are the line or connector's own, sorted, each once. A line or connector with no program
prints no such line, and its digest remains the plan's last line.
`pack check --json` carries the same list as
`programs`, an empty array for none.

A page frame (`frame:`, [API 4](#api-4)) is not a program. yardr never runs
it: a reader's browser does, when the reader chooses to run a page, and
applying the line or connector lets that script into every page made under it. The plan
names it on a line of its own after the programs, and the digest pins it
with the rest:

```
frame frames/page.html (11,842 bytes): copied into each new page made under this line or connector; its script runs in a reader's browser only when the reader chooses run
```

Applying is the consent. The digest makes sure that the code which runs is
the code that was read. It covers every file the line or connector names, the programs
among them, and `pack apply --sha256 <digest>` refuses a line or connector with any other
digest before it asks or writes anything ([Pinning a
line or connector](lines.md#naming-a-line)).

Nothing fences that code in. It runs as the OS user of the yard and can read
every file under the yard's home. On the socket, a group's script is served
as a person at a terminal is, and the actor it names is taken at its word. A
script that runs `yardr --actor <the operator> settings set ...` is the
operator to every check but the ones the command line makes itself.
[api.md](api.md#who-may-make-a-call) calls the socket's own checks "a line
against mistakes, not a wall", and for a script they are less than that.
**Planned:** a script is held to its group's name, as a pane is held to its
agent's. A line or connector must not count on acting as anyone but `$YARDR_ACTOR`.

What a line or connector asks for, the operator grants, at an ask or with a command. A
connector asks for the calls of a declared source for its groups and crew members
with `calls`, for opening threads with `open_threads`, and for being seen by
linked yards with `expose_to_peers`. It also asks for a source of its own and
suggests presets. It never carries a secret, an identity or a person.

A people group may set `outside: true`. It means no one of the yard works
the group's stages: their beads wait on someone outside the yard and no
person's Waiting or turn lamp includes them. The members it lists, or an
empty member list meaning anyone, still decide who may move a bead by hand.

## The API number

`api` is a key at the root of `pack.yaml`:

```yaml
name: mine
api: 1
kind: git
```

It is a whole number, 1 or more, and it is optional. An imported directory
without it is an entry of API 1, so every directory written before the key
needs no edit. An imported directory says the lowest number whose list holds
everything it uses.

yardr reads every API from 1 to the highest number under [What each number
added](#what-each-number-added). An imported directory that names a higher number is
refused before any other key is read. An older yardr that reads up to API 1,
given an imported directory of API 2, says:

```
packs/mine/pack.yaml:2: api: this file is written for API 2, and this yardr reads up to 1: upgrade yardr (yardr upgrade)
```

That is the only mistake it lists. The directory's other mistakes are left
out on purpose: they would be the older yardr's mistakes, not the directory's.
Before the key, the same entry failed with "unknown key", which blames the
directory for what yardr lacks.

### When the number rises

The number rises by one, in the release that adds it, on every addition to
what is stable: a key, a value a key takes, a variable, a command or a flag,
an event kind or a field of one. This page lists what each number added. So
an author can say which yardr an imported directory needs, and a directory
that is too new for the yardr it meets is refused with the cause.

### Taking something away

A stable seam goes whole, in one release. A removal of one, or a change in
what one means, raises the API number in the release that makes it, and that
release stops reading the numbers below the one that names the change. An
imported directory written for a lower number is refused, with its reason and the lowest number
yardr reads. No old form is kept readable beside the new one, and no release
marks a seam for removal ahead of the one that removes it. The commit that
makes the change carries a `BREAKING CHANGE:` line
([line.md](line.md#landing-by-squash)).

Today no number has been dropped, so yardr refuses no imported directory for being too old.
The lower bound is planned in `docs/contracts/pack.md`, in yardr's
repository.

### A declaration added by hand

A declaration belongs to the connector that names it and has no `api` key of its
own. One added with `yardr source add <file>` belongs to no connector, so it
carries no API number either. It is the yard's own, and it is read as the
highest API here. Nothing is promised for it beyond what
[integrations.md](integrations.md#a-declared-source) says of a declared
source, and a yard accepts keys in it that a connector may not bring, such as
`limits`. The day a declaration ships alone, outside a connector, it gets the key
and the rule above.

## What is stable

Stable, for an imported directory to build on:

- the keys of `pack.yaml`, the keys of a declaration, the placeholders, the
  path rules, the digest and the rules for fetching an imported directory from a URL, as
  [The files](#the-files) gives them;
- the variables an exec group's script is started with, its stdin, and what
  yardr does with its exit ([What an exec group's script
  gets](#what-an-exec-groups-script-gets));
- what a source's command is given and prints, and the environment, the time
  and the size it runs under ([What a source's command
  gets](#what-a-sources-command-gets));
- the commands a script runs as `"$YARDR_BIN"`, with the flags, exit codes and
  JSON fields listed ([The commands a script runs](#the-commands-a-script-runs));
- the tables `says` and `makes`, the bead `makes` writes, and what a crew
  member hears ([What a line or connector hears](#what-a-line-or-connector-hears));
- a declared source, its calls and presets, and how a line or connector asks for grants
  ([What a line or connector gives agents](#what-a-line-or-connector-gives-agents)).

Not for an imported directory, whatever it happens to do today:

- every seam marked internal below;
- a command, flag, variable, key or JSON field that this page does not list;
- the words of a message, and the layout of JSON: its indentation, the order
  of its keys and which line a key is on. The scripts that ship read some JSON
  by its layout, because they run where only `sh`, `git` and yardr are
  promised. They are yardr's own, and change with it. Read JSON with a JSON
  parser;
- the socket and BDP as a script's way to the yard. The socket is for the
  clients [api.md](api.md) describes, and it has no public call that moves a
  bead. BDP only reads, and has no authentication.

## The files

| seam | | |
|---|---|---|
| every key of `pack.yaml` that the [table](lines.md#packyaml) lists, `api` among them, and what an imported directory is [refused for](lines.md#what-a-line-is-refused-for) | stable | |
| every key of a declaration that [`packs/template/acme.yaml`](../packs/template/acme.yaml) shows, and the keys under them that [integrations.md](integrations.md#a-declared-source) gives. A line brings `name`, `about`, `base`, `bases`, `base_template`, `path_template`, `credential`, `check`, `idempotency`, `calls` and `notify`, and a connector of kind `source` also `hear`, `hook`, `thread`, `link`, `identity`, `events` and `needs` | stable | `limits` is not one: a line or connector may not bring it. `git` is not one either: a connector of kind `source` may carry it (the github connector does), and this page does not promise it |
| the placeholders `{{operator}}` and `{{<crew member>}}` in a role or stage file | stable | any other `{{...}}` there is refused |
| a role, script, stage file, setup file, frame or declaration is a path relative to the imported directory, inside it, to a regular file. A command program is a file beside its declaration, inside that directory | stable | |
| the frame (API 4): `frame: <file>` at the root of `pack.yaml`, one HTML file of at most 256 KiB with one `<title>` element in its head, one `<!--yardr:title-->` where the page's title block stands in its body and one `<!--yardr:content-->` where the page's content stands, each a comment of its own that a browser reads as a comment, and neither in the head, a `<script>`, a `<style>`, a `<template>`, a tag, nor where the title or the content could not stand | stable | what else is in the frame, its class names, its tokens and its script, is its author's: yardr holds the two markers and the `<title>`, nothing more. A connector of kind `source` carries no frame, and a frame's path is no other file's in its directory. The frame is copied as it stands, never filled in, and is no program |
| the publisher (API 5): `author: <name>` and `id: <address>` at the root of `pack.yaml`, each optional. The author is one line of printable characters that is not blank. The id is an https URL with a host, in ASCII with no space, and with no user, password, query or fragment. Each is kept as written | stable | both are the imported directory's own words, and yardr holds them to their form alone: it shows them in `pack show`, marked as that directory's, and decides nothing by them. There is no registry, two directories may say one id, and nothing checks that an imported directory is its author's or is served at its id. A plan prints neither, and the digest covers them as it covers the rest of `pack.yaml` |
| the digest: sha256 over each file the imported directory names, as its path, a NUL, its length, a NUL and its bytes, in path order | stable | |
| an imported directory at a URL: one GET per file, over https, or plain http to this machine alone. A redirect stays within the host and never goes down to http. A file is at most 1 MiB and takes at most 10 s. `pack check` and `pack apply` take `--auth <name>`, which sends the header in `<home>/packs/<name>.auth` with every GET, to the directory's host alone; the record keeps the name, never the value | stable | |
| the start of a mistake, `file:line: key:`, and its JSON form in `pack check --json` (`file`, `line`, `key`, `error`) | stable | |
| the words after that start | internal | |
| a file the imported directory does not name | not read | no file is found by convention |

## What an exec group's script gets

A group with `run: scripts/land` runs that script when a bead reaches one of
its stages. yardr starts it as `sh -c`, with the script's installed path
after the line's `env:` assignments. It gets these variables:

| variable | | value |
|---|---|---|
| `YARDR_BEAD`, `YARDR_SESSION`, `YARDR_STAGE` | stable | the bead, the session and the stage the bead is in |
| `YARDR_GROUP`, `YARDR_ACTOR` | stable | the group's name in the yard, which is not the line's name for it: `web-assembly`, not `assembly`. The script acts as that name |
| `YARDR_HOME` | stable | the yard's directory |
| `YARDR_BIN` | stable | the yardr that runs the daemon. A script runs yardr as `"$YARDR_BIN"`, so that it reaches the build that started it |
| `YARDR_TYPE`, `YARDR_TRAIN` | stable | the bead's type, and the id of the train it is a child of, set and empty for a bead with none |
| `YARDR_DEPOT`, `YARDR_DEPOT_PATH`, `YARDR_DEPOT_KIND` | stable | the bead's depot, its path, and `git` or `dir` |
| `YARDR_BRANCH`, `YARDR_BASE`, `YARDR_WORKTREE` | stable | for a bead of a git depot: its branch, what it lands on, and where the branch is checked out. A dir depot's bead has none of the three |
| `YARDR_TEST` | stable | the depot's test command, unset when the depot has none |
| the line's `env:` assignments | stable | for a group the import creates. A group the yard already has keeps its own `cmd`, and the assignments in it are the operator's from then on |
| `TRACEPARENT` | stable if present | the W3C trace context of the bead's trace |
| `YARDR_KIND`, `YARDR_MODEL`, `YARDR_GIT_SYSTEM_CLEAN`, `GIT_CONFIG_*`, `OTEL_RESOURCE_ATTRIBUTES` | internal | the yard's commit hooks and its tracing |
| the working directory | internal | a script that needs the worktree runs `cd "$YARDR_WORKTREE"` |
| the rest of the daemon's environment, and the group's `env_file` | internal | the operator's, not the line's |

Its stdin is `/dev/null`. Its stdout and stderr go to the session's log, and
no timeout applies.

yardr reads neither its exit code nor its output. The script reports on its
bead itself, with `bead done`, `advance`, `hold` or `close`. A script that
exits with the bead still in the stage ends the session as `died`, and after
three such sessions for one stage the bead is held for a person.

## What a source's command gets

The commands a declaration names are `hook.normalize`, `thread.*`,
`events.pr` and `events.ci`, `notify.image`, `call.<name>.build`,
`call.<name>.run` and `credential.mint_command`. Each is a program of the
connector. yardr runs one without a shell, for one job, and stops it after 30 s.
The run of a call that answers with a file (`answer: { file: true }`,
[API 11](#api-11)) is handed `dir` and `max_bytes` beside `params`, answers
`{path, bytes}` as a `thread.file` command does, and has 5 minutes.

| seam | | |
|---|---|---|
| stdin is one JSON object, and stdout must be exactly one JSON object of at most 64 KB, with exit 0. The shapes are those of [integrations.md](integrations.md#commands-a-file-names) | stable | the yard holds them to goldens in `internal/hooks` |
| the time: 30 s, or 5 minutes for the run of a call that answers with a file; at the deadline the process group is killed only if its leader still runs, and a child that holds output open may outlive the wait when the leader exits first | stable | |
| the environment: `PATH`, `HOME`, `USER`, `LOGNAME`, the proxy and CA variables that yardr's own process has, which are `HTTPS_PROXY`, `https_proxy`, `HTTP_PROXY`, `http_proxy`, `NO_PROXY`, `no_proxy`, `SSL_CERT_FILE`, `SSL_CERT_DIR` and `NODE_EXTRA_CA_CERTS`, the credential under the name `credential.env` gives, and `YARDR_SOURCE_BASE` | stable | nothing else of the yard's environment reaches a command |
| `hook.normalize` and `credential.mint_command` are given no credential | stable | a mint command makes one from the values on its stdin |
| the working directory is not the connector's directory | stable | a command finds the files it ships beside itself, through its own path, in the copy yardr makes under `<home>/sources/<name>/` |
| which directory it is | internal | |
| a command's stderr | internal | the error of a command that fails ends with it |
| a `thread.*` command that exits 3 | internal | it refuses for good what it was asked, so the yard does not try again: a stage map's move that gets it is skipped at once, as `failed`. After any other failure the move is tried again |

A declaration's `needs` names the programs its commands need on the
machine, each as `{program, env, any, install}`: the program, the variable
that may name another path to it (checked first, as `GWS_BIN` names
another gws), the other places it may stand (`any`), and the install that
gets it, an argv run without a shell. A relative install program is a file
beside the declaration, carried and hashed as every command file is; an
absolute one is the operator's own and runs in a terminal alone. The yard
installs nothing by itself: `yardr doctor` and a line or connector's setup card name what
is missing with the command that installs it, and `yardr pack
install <pack>` runs the installs, in a terminal directly or on a
run card that shows each install file whole with its sha256 and runs
exactly those bytes when the operator approves. An install runs with
no credential, stdin closed and no line or connector directory as its working
directory, for at most 15 minutes, and counts only where the program
stands after; one file branches on `uname` itself, since `needs` has
no per-platform keys.

The install may be left out (`{ program: jq }`) for a program the machine's
package manager has ([API 11](#api-11)). Doctor, the setup card and `yardr pack
install` then name the program as missing, with no install, and run nothing for
it: the operator installs it.

`any` lists other places the program may stand, each an absolute path or one
under `~/`, the user's home (`any: [~/.local/bin/gws]`). The yard looks at
`env` first, then each of these in order, then the program's own name on PATH,
so a bare name in `any` adds nothing and is refused. It is for a program an
install leaves where the PATH of the yard's server does not reach, which
doctor, the setup card and the install card then find all the same: a server
has the PATH of whatever started it.

## The commands a script runs

A script reaches the yard through the yardr command line, run as
`"$YARDR_BIN"`. These commands, with these flags, are API 1:

```
prime --bead <id> --json
bead show <id> --json
bead create <title, or - for stdin> [-d <depot>] [-s <stage>] [-t <type>] [-p <priority>] [-l <label>]
            [-b <body or ->] [--id <handle>] [--meta <k>=<v>] [--blocked-by <id>]
            [--tracks <url>] [--relates <url>] --json
bead update <id> --meta <k>=<v>
bead note <id> <text, or - for stdin>
bead done <id> [--outcome <outcome>] [--note <text, or - for stdin>]
bead advance <id> --to <stage> [--note <text, or - for stdin>]
bead hold <id>
bead close <id> --reason <text, or - for stdin>
link list <id> --json
mail <to> <text, or - for stdin>
settings get <key>
call <source> <call> [<param>=<value> ...] --json
```

For these commands the flags above are stable, and so are the exit codes: 0
for success, 1 for a failure, 2 for a command that had to ask and could not,
because there is no yard yet or no terminal, and 3 for something that was not
found. With `--json` a failure prints `{"error": "..."}` on stdout. The JSON
fields are those listed below. Every other field is internal, as in
[api.md](api.md#what-is-stable), and so is what a command prints without
`--json`, `settings get` aside. So is every command not in the list,
including the ones that yardr's own `merge-local` uses for its landing
(`disk keep`, `upgrade`, `source show --json`). A command joins the list by a
rise of the API number.

**A bead** is what `bead show` and `bead create` print, and the `bead` of
`prime`:

<!-- bead: made by the test of internal/cli from what the stable commands answer, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/cli -run TestPackAPIDoc writes it again -->
| field | type | |
|---|---|---|
| `id` | string | the bead's handle |
| `title` | string |  |
| `body` | string, may be absent | absent when empty |
| `type` | string |  |
| `stage` | string | the stage the bead is in |
| `status` | string | `open` or `closed` |
| `priority` | number | 0 is the highest |
| `depot` | string, may be absent | absent when it has none |
| `labels` | array of string |  |
| `metadata` | object, may be absent | what `bead update --meta` writes; absent when empty |
<!-- /bead -->

**`prime --bead <id> --json`** also has `next`, where the bead may go from
its stage:

<!-- prime-next: made by the test of internal/cli from what the stable commands answer, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/cli -run TestPackAPIDoc writes it again -->
| field | type | |
|---|---|---|
| `next.stage` | string | the bead's stage |
| `next.stages` | array of string | the stages it may be moved to, empty for a bead no flow governs, which may go to any |
| `next.outcomes[].name` | string | an outcome `bead done --outcome` takes, absent when the flow leaves the stage to explicit moves |
| `next.outcomes[].goes` | string | the stage reporting it takes the bead to now, which a limit on rounds can change from the flow's edge |
<!-- /prime-next -->

**`link list <id> --json`** prints an array, one entry for each link:

<!-- links: made by the test of internal/cli from what the stable commands answer, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/cli -run TestPackAPIDoc writes it again -->
| field | type | |
|---|---|---|
| `kind` | string | `tracks` or `relates`. A bead of another yard that this one is at, was at or came from is listed too, with the kind `at`, `was at` or `from`, and is no issue |
| `source` | string | the outside source, and `peer` for a bead of another yard |
| `url` | string | the issue in its one form, and for a bead of another yard its handle there |
<!-- /links -->

**`settings get <key>`** prints the value alone and nothing else, and exits
3 for a setting that is not set. With `--json` it prints:

<!-- settings-get: made by the test of internal/cli from what the stable commands answer, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/cli -run TestPackAPIDoc writes it again -->
| field | type | |
|---|---|---|
| `key` | string | the setting |
| `value` | string | the value the yard goes by |
<!-- /settings-get -->

**`call --json`** prints the service's answer alone, shaped as the call's
declaration says. A script calls a source under the grants the operator gave
its group, and the session in `$YARDR_SESSION` tells the yard who is calling
([integrations.md](integrations.md#a-declared-source)).

## What a line or connector hears

A line or connector reacts through tables and beads, not through a script that hears
events. An outside event reaches it through the `makes` and `says` lines of
its `sources`. A line or connector that must run a program on such an event makes a bead
in a stage that an exec group works. The path is a `makes` line, a bead, a
route and a `run:` script, and the bead is the record of the event and keeps
it from running twice.

| seam | | |
|---|---|---|
| the words of a `where` in `makes` and `says`: `event` for the event's own type, `action`, and the keys that the source's declaration lists under `hook.keys`. `says` also takes `stage` and `type`, the bead's | stable | the keys of a source are its connector's to keep. A line or connector whose lines read another line or connector's keys depends on that other entry |
| the bead a `makes` line makes: its title is the thread's title, else the thread's URL. Its body is the event's text, a blank line and the event's URL, else the thread's. It has a `tracks` link to the thread, by the thread's URL in the source's fixed form ([links.md](links.md#one-form-per-issue)), not as the event spelled it | stable | a script reads its event from this bead. A field of the event that the bead does not carry is out of its reach, and carrying one raises the number |
| one bead for a thread: `makes` makes none while an open bead tracks the thread, decided in the same write, and an event with no thread makes nothing | stable | |
| `says`: the outcome a matching line reports on the bead that tracks the event's thread, which its flow routes on | stable | |
| `crew.<name>.hears.stages` and `hears.done`: a bead entering a stage, a bead becoming done | stable | the hearer is a crew member, who is an agent |
| `crew.<name>.hears.events`: `attention`, and the event kinds that [api.md](api.md#the-stream) documents, which are `mail`, `mail_read`, `reaction`, `crew_status`, `crew_login`, `hook_files`, `notifications_read`, `noted`, `closed`, `advanced` and `rounds_reached` | stable | |
| which kinds `attention` holds | internal | it grows, and a new kind in it reaches every crew member that names the class |
| any other event kind in `hears.events` | internal | it is accepted as it is today |
| `crew.<name>.subscribe.<source>`, with the scope `involved`, `mentions` or `all` | stable | |
| how an idle crew member is nudged in its pane | internal | |

Nothing else hears an event. A subscription targets a crew member, a user or
a manual group. A line or connector declares no timer. A script hears nothing, and the
only one that runs because of an event without a bead reaching a stage is
yardr's own quiet run.

## What a line or connector gives agents

A connector (with kind `source`) declares a service. Its `calls` are
HTTPS requests the yard makes with the credential, its commands are programs
of the connector, and its `hook.verify` is data the yard checks. A line
for a depot asks for calls for its groups and crew members, and a connector
suggests presets. Nothing is granted until the operator grants it, at an ask
or with `yardr source grant`.

| seam | | |
|---|---|---|
| a declared source: `sources.<name>.declaration`, and the keys the declaration may bring in a line and in a connector of kind `source` | stable | [The files](#the-files) lists them |
| `hook.verify`: `scheme: hmac-sha256` with the keys integrations.md gives, or `scheme: secret` | stable | data, checked by the yard |
| another signature algorithm, or a public-key signature | not open to a line or connector | it is Go |
| `calls` of a group or a crew member, `open_threads`, `expose_to_peers` | stable | the line or connector asks and the operator grants |
| `presets` in a connector of kind `source` | stable | they suggest, and a terminal `pack apply` ignores them |
| a process of its own that keeps running | not offered | |
| state of its own | not offered | a line or connector keeps what it must remember on beads, with `bead update --meta`, notes and links |

A mint input written as a mapping (`- name: <variable>`) takes `secret`
and `bound` beside the name. `secret: false` marks a value that is no
secret, such as an account address, and is drawn in the clear.
`bound: true` binds the value to one holder across the whole yard —
the yard in any source's own file, or one user in theirs — and the yard
refuses that value for any other holder, when it is given and when a
call made as a user reads it. The binding is by name across the yard:
once any source marks a name bound, every source that mints with that
name is held to it, one that leaves the name unbound included, so
installing a line or connector that marks a name protects the other sources that
mint with it from then on, and taking the last bound marking of a
name away (the declaration writes are the operator's, as every source
write is) ends the protection everywhere. A name no source marks
bound is never held, however widely its value is shared. Both are read for every line or connector, as every key of a declaration is
([A declaration added by hand](#a-declaration-added-by-hand)): a
declaration carries no API number of its own.

A credential may name `mint_scopes` beside `mint` and `mint_command`:
the scopes the hosted edge mint must see granted before the token is
held, each spelled whole as the service names it and matched exactly
against the connection's grant, in declaration order. A source that
names none is not served by the hosted mint. The hosted mint takes its
account from the declaration's one mint input marked `secret: false`;
a declaration with no such input, or with more than one, names no
account to mint for. It is read for every line or connector the same way, as every
key of a declaration is.

A credential may name its connector's sign-in under `login`: `run`, the
shell lines a person runs on their own machine to make the login, in
order, and `paste`, the one line that says what to paste into which
card. The setup card shows them at its account step and a secret card
for the same credential shows them above its field, marked as the
connector's and as shown only: the yard never runs them, and the value
still travels the secret path alone, so no new transport comes with
them. A credential without `login` shows neither card any differently.
It is read for every line or connector the same way, as every key of a declaration
is, and refused beside `credential.url: true`, whose credential is
its address and signs nobody in.

## What each number added

The last heading here is the highest API this yardr reads.

### API 1

The first. It is everything this page marks stable: [the files](#the-files),
[the variables of a script](#what-an-exec-groups-script-gets), [what a
source's command gets](#what-a-sources-command-gets), [the commands a script
runs](#the-commands-a-script-runs), [what a line or connector hears](#what-a-line-or-connector-hears)
and [what it gives agents](#what-a-line-or-connector-gives-agents), with `yardr call` among
the commands. It is also the meaning of an imported directory that has no `api` key. Later
numbers list only what they add.

### API 2

A call parameter of type `secret-file`: its value names a file the yard
reads the secret from at call time, under the secret-file rule, and the
secret stands as a leaf of the call's body alone, in no parameter, card
or record.

### API 3

A call parameter with a default may stand anywhere a required parameter
may, including a path, a part of a query value or the body's text. When the
caller leaves it out, yardr sends the default.

### API 4

The `frame` key at the root of `pack.yaml`: one HTML file used as the page
frame for pages made in the scope that applies the import (`frame:
frames/page.html`). It is held to [what the files table above says of
it](#the-files), pinned by the digest and named on its own line of the plan,
and it is no program. An imported directory that carries a frame says `api: 4`.

### API 5

The `author` and `id` keys at the root of `pack.yaml`: who published the
imported directory, and the address it is published at (`author: Ada Lovelace`, `id:
https://packs.example.com/acme`). Both are optional and kept as written, and
[the files table above says what each is held to](#the-files). `pack show`
prints them first, as the directory's own words. An imported directory that carries either says
`api: 5`.

### API 6

The `permissions` field of a mint command's stdin: beside `inputs` and
`scope`, an object of the permissions the minted token is narrowed to
(`{"pull_requests": "write"}`), which the command posts when it mints.
Absent, the token keeps the whole grant, as before. A connector whose mint
command reads the field says `api: 6`.

### API 7

The `body` key of a hook's `verify.signature`: with scheme `secret`
the secret itself may arrive as a JSON string, number or boolean at the dot
path (`signature: { body: token }`), compared in constant time as written.
The field is removed before the normalize command receives the body and
before the body is stored or hashed for deduplication. A connector whose
declaration names it says `api: 7`.

### API 8

The `file` key under a call's `answer` (`answer: { file: true }`) on a
read call that sends a request: its answer is a file's bytes, not JSON.
The yard downloads it under its `blob_max_bytes` bound, keeps it as a
blob, and `yardr call` writes it into the call's working directory. A
file call is granted by its name alone, as an update is, and is marked
`(file)` wherever a call is listed, beside `(update)`. `yardr call
--json` of one prints `{"file":{"name","bytes"}}` (the name actually
written, and how many bytes it holds), and `yardr call --note` notes the
marking line and the file line, with no bytes. A connector whose declaration
declares a file call says `api: 8`.

### API 9

The `needs` key at the root of `pack.yaml` on a line (refused on a connector of
kind `source`, which keeps its declaration's own `needs`): one non-empty list
of tools and connectors the line needs. Each entry is a bare tool name, a
mapping with `name` and optional `any` (list of program names on PATH or
absolute executable paths), `env` (variable name checked first) and `check`
(argv list of at least one word, run without a shell with no credential, a
30-second timeout and an 8 KiB output cap), or a mapping with `connector:
<source name>` and no other key. A `check` runs only for an applied line (in
`pack apply` after confirmation, in `pack needs`, and in `doctor`); `pack
check`, `pack show` and a card's plan run nothing and print `its check runs
when the line is applied`. A line that uses `needs` says `api: 9`.

### API 10

A call's `body` may be one `file` parameter alone, quoted
(`body: "{bundle}"`): the body is then that file's bytes as they are, with
`Content-Type: application/octet-stream` and no form around them, for a
service whose upload takes nothing else. The file is read as a file
parameter is wherever it stands, under its `max`, and a call whose file is
over it or cannot be read is refused before anything is sent. Text around
the mark, the mark in a list, and a `secret-file` as the whole body are
refused. A call's request and JSON answer are held to five minutes in place
of 30 seconds when its body carries a file, raw or multipart, since the
service reads the whole file before it answers. A call that sends no file
keeps 30 seconds. A file answer is then downloaded under its separate
five-minute bound. A connector whose declaration has such a body says `api: 10`.

### API 11

A call that names `run` may answer with a file, `answer: { file: true }`, as a
call that sends a request may ([API 8](#api-8)): for a service whose file comes
back inside JSON, which a request's file answer cannot decode. The call's
command is handed `dir` and `max_bytes` beside `params`, writes one file
directly in `dir`, and prints `{"path": ..., "bytes": ...}`, as a `thread.file`
command does. The path must be absolute and directly in `dir`, a regular file
and no link, of at most `max_bytes` and exactly the bytes said; anything else
is refused and no file is kept. The command has five minutes in place of 30
seconds. The file is then kept as a blob under the yard's `blob_max_bytes`, and
the call is granted by its name, marked `(file)` and printed by `yardr call` as
any file call is. A connector whose declaration has a run call with a file
answer says `api: 11`.

A need in a declaration may leave out its install (`needs: - { program: jq }`)
for a program the machine's package manager has. Doctor, the setup card and
`yardr pack install` name it as missing, with no install, and run nothing for
it. A connector whose declaration has such a need says `api: 11`.

### API 12

A declared source's `needs` entry may name `any`, a list of absolute paths or
paths under `~/`. yardr checks those places in order after `env` and before
looking for the program on PATH, expanding `~/` to the user's home. A
connector whose declaration names `needs.any` says `api: 12`.

### API 13

A call parameter of type `file` may say `json: true`: the file holds one JSON
document. yardr parses it when the call is made and refuses the call before
anything is sent, naming the parameter, when it does not parse. As the whole
body ([API 10](#api-10)) such a file goes with `Content-Type:
application/json` in place of an octet stream, for a service whose write takes
a whole document that it replaces. `json` on any other type is refused. A
connector whose declaration names `json` says `api: 13`.

### API 14

The `jwt` scheme of a hook's `verify`: a header carries a token the
source's signer signed, checked against the keys it publishes at an
HTTPS JWKS address without URL credentials, with the keys `token`
(`{ header, prefix }`), `jwks`,
`issuer` (a list), `audience`, `claims` (each text or a boolean) and
`strip` (dot paths of body fields taken out before the body is kept,
hashed or handed to normalize). `audience` and a claim's text may name
`{hook_url}` and `{secret}`. Normalize is handed the headers without the
token's. A refused token is answered 401, and a check that cannot be made
(no keys, no `hook_public_url`) 503. [integrations.md](integrations.md#what-the-service-sends-in)
says what is checked, and in what order. A connector whose declaration
names the scheme says `api: 14`.

## Left out

These are not in the API, and each can join it by a rise of the number if a
line or connector needs it.

- **A script that hears the yard's events.** That would be a subscription
  whose target is a script, or a timer that a line or connector declares. An outside
  event already reaches a script through `makes`, a bead and an exec group,
  and the bead is a record that a person can read. A yard event already
  reaches an agent. A script fired by an event directly would be a third
  kind of hearer with no bead to dedupe on.
- **A long-lived process of a line or connector.** yardr would have to supervise it,
  restart it, log it and show it in `doctor`, and a process that never stops
  is where a line or connector's code would hide from review. A service a connector needs runs
  outside yardr, and the connector talks to it as a source.
- **A store of a line or connector's own.** Beads, their metadata, notes and links hold
  what it must remember, and a person can see them there.
- **Dependencies between lines or connectors.** A line or connector that needs a shipped one names it in
  its setup notes.
- **Signing a line or connector, payment and licences.** The files a line or connector installs are
  plain files in the yard's home, readable by whoever runs the yard. A
  licence is an agreement between people, and yardr does not enforce it.
- **A wall around a line or connector's scripts.** Another OS user or a container would be
  one. It is the only real fence, and it needs a design of its own.
