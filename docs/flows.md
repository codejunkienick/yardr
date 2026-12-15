# Flows: bead lifecycles

Routes say who works a stage; a **flow** says where a bead may go next. A
bead no flow governs may move to any stage. A flow file has one rule per
line:

```
# flows/code.flow
backlog -> new
new -> review | backlog
review -> approved | new
approved -> merged | merge | new
merge -> review | new | decide
decide -> backlog
merged terminal
```

## Named flows and pointers

Flows are stored once under a name, and depots point at them, so several depots
share one flow instead of copying it:

```sh
yardr flow set code -f flows/code.flow        # store (replace) the named flow
yardr flow list                               # store and repo flows, and what each governs
yardr flow show code                          # one named flow and who points at it
yardr flow rm code                            # refused while a depot, type or open bead uses it

yardr depot flow yardr code                     # depot yardr's beads follow code
yardr depot flow webapp code                    # and webapp's
yardr depot flow yardr --type decision decide   # yardr's decisions follow decide
yardr depot flow yardr --type decision --clear  # back to the depot's flow
yardr depot list                                # shows each depot's flow and its source

yardr flow show yardr                         # a depot: every flow governing it, per stage
```

Changing a named flow with `flow set` changes it for every depot and type
pointing at it, and every bead pinning it, at once. The card of a `flow set`
ask says so each time: it names every depot and type that points at the flow
(or that none does) and the open beads pinned to it, so that whoever approves
it sees how far the change reaches. `flow rm` names what still uses the flow (`depot
yardr`, `depot yardr type decision`, `bead yardr-x` for an open bead pinning it)
and removes nothing until they point elsewhere.

`depot flow`, setting or clearing a pointer, checks every open bead the
change would hand to another flow: the depot's beads, or the type's, that
are not pinned and, for the depot's pointer, whose type has no pointer of its
own. A bead sitting in a stage the new flow lacks is named and the change
refused, so a configuration command never moves a bead or leaves one in a
stage nobody is routed to:

```
flow code lacks the stage of open beads in depot yardr: yardr-x (triage),
yardr-y (triage); advance them to a stage the flow has, or pin them to the
flow they follow now (yardr bead update <id> --meta flow=<name>), then
point the depot again
```

Clearing a pointer checks against whatever would govern next (the depot's
pointer, the repository's `type/<type>.flow` or `default.flow`), and
names that flow per bead (`yardr-x (triage, not in flow default)`). A depot
whose flows would come from a checkout git cannot read is refused with
git's error.

`flow set`, replacing a named flow, makes the same check for every open
bead that follows the name: those a depot's or type's pointer at it reaches
(as above), and those pinning it. A bead in a stage the new version lacks
is named with what leads it to the flow, and the stored flow is kept:

```
the new flow code lacks the stage of open beads in depot yardr: yardr-x
(triage); in depot webapp type bug: webapp-y (triage); pinning it: yardr-z
(triage); advance them to a stage it has, or pin them to another flow
(yardr bead update <id> --meta flow=<name>), then set the flow again
```

A yard that trusts the line drops a stage the same way. The starter line's
default flow holds a reviewed bead in `clear` for the person's yes before it
lands; once the person would always say yes, the yard edits the flow with
`yardr flow set` so `review-security`'s `done` and review's `done-safe` point
at `approved` again. `flow set` refuses while any open bead sits in `clear`,
so those are sent on or back first.

A flow in a depot's repository has no such check, since no command changes
it and yardr cannot refuse a commit on the base branch: when the base moves
to a version of the file without a stage, an open bead in that stage stays
there, **stranded**. yardr reports it instead (see
[A base change that drops a stage](#a-base-change-that-drops-a-stage)).

### Stage order

A flow's stages are ordered as its rules first name them, and the order
matters: the **first stage** is where a bead in a stage the flow does not
know may rejoin it, by an explicit `yardr bead advance`, and `yardr flow
show` lists stages in it. Such a bead
comes from a repository flow that lost a stage on the base branch, or
from before the depot had a flow: `flow set` and `depot flow` refuse a change
that would leave one (above). The line
format carries the order as written. A JSON flow lists it under
`"stages"`, in full or in part; stages left out follow in the order the
rules reach them from the listed ones (each stage's next stages, in
order). Two or more source stages that no listed or reached stage leads
to have no order, and `yardr flow set` refuses the flow rather than sort
it (`the order of stages alpha, zeta is ambiguous ... list every stage
under "stages" in order`). That includes a plain chain (`a` to `b`, `b` to
`c`) when no stage is listed: nothing says the flow starts at `a`. A JSON
flow with a single source stage needs no list. A JSON flow file in a
repository is held to the same rule; an ambiguous one counts as a file
that does not parse (below).

Flow names use letters, digits, `.`, `_` and `-`. Stores from before named
flows were migrated when the server first opened them: each depot's flow
became the named flow `<depot>`, each type flow `<depot>.<type>`, with the depot
and type pointing at them, so no bead changed lifecycle.

## Repo flows

A depot's repository can carry its flows under `.yardr/flows/`:

```
.yardr/flows/default.flow          the depot's flow
.yardr/flows/type/<type>.flow      the flow for the depot's beads of <type>
.yardr/flows/<name>.flow           a named flow, for pins and pointers
```

yardr reads them from the tip of the depot's **base branch**
(`git cat-file blob <base>:.yardr/flows/...`), never from a bead's branch
or the checkout's working tree: a builder who edits a flow on `yard/<bead>`
changes nothing for that bead. The edit applies once it has been reviewed
and landed on the base. That review applies to a depot that keeps its flow
in its repository; a depot set up by `yardr depot init` follows a line's flow in
the store ([below](#named-flows-and-pointers)), which is reviewed where the
line is kept. Re-applying a line leaves an existing stored flow as it is;
use `yardr flow set` to change it
([configuration.md](configuration.md#why-the-repo-holds-what-the-work-is)). yardr resolves the base on every check and re-reads
the files when its commit moves (it caches them by commit). A depot without a
path, or whose base does not exist in its checkout (`git rev-parse --verify
--quiet` finds nothing), has no repo flows. Any other git failure, such as a
path that is not a checkout, is an error for the beads that need the repo's
flows, not "no flows".

A file that does not parse is shown by `yardr flow list` with its error;
a bead it would govern cannot be created or moved until the base is fixed,
rather than silently running without its flow.

## Copying a repository's flows into the store

A flow in a depot's repository is changed on a branch and landed, and `yardr
flow set` and `yardr flow set-stage` change the store's flows only. To edit
the flows of a depot, and what their stages say, in the yard, copy them there
when you choose to, with one command:

```sh
yardr flow copy-repo yardr
```

```
copied the flows of depot yardr into the store, from repo@3f2a1c9:
  .yardr/flows/default.flow -> yardr.default (7 stage files)
  .yardr/flows/yardr.train.flow -> yardr.train.local (4 stage files)
to point back at the repository, in this order:
  yardr depot source yardr flow depot
  yardr depot flow yardr --type train yardr.train
```

The command copies **every flow that governs the depot from its repository**:
`default.flow`, each `type/<type>.flow`, and each named flow that a pointer of
the depot or of a type leads to (depot yardr's `train` beads follow
`yardr.train`, a file of its repository). A flow that governs from the store
already stays as it is, and the output names it (`left as they are, in the
store already`). A file that does not govern, such as a named flow that only a
bead's pin names, or a type's file that a pointer of the depot stands in
front of, is not copied. A depot with nothing to copy is refused, naming what
it has, and so is one whose governing file does not parse.

- **The names.** A flow is copied as `<depot>.default` or `<depot>.<type>`,
  and with `.local` after the name where the repository has a flow of that
  name (`yardr.train` above): the store is looked up before the repository, so
  a copy under the repository flow's own name would stand in front of it for
  every pointer and pin that names it, and pointing back would lead to the copy.
- **The stage files.** The repository's stage files of each flow, the ones with
  something in them, are written to `<home>/flows/<flow>/<stage>.md` at
  `rw-r--r--`, as `flow set-stage` writes them: whole, never through a symbolic
  link, and left alone where the file already holds the text.
- **All at once.** The flows are saved and the depot and each of those types
  are pointed at the copies in one write, since a pointer of the depot stands
  in front of the repository's type files (`Which flow governs a bead`): a depot
  pointed at its copy of `default.flow` alone would stop reading the type
  files it has not copied. Beads store no flow name unless a pin names one, so
  they follow the copies and nothing moves; the copy is refused, naming the
  beads, if one that is open sits in a stage its flow lacks, as pointing a
  depot at a flow is.
- **After it.** The repository's files no longer govern those flows while the
  copies stand: a change that lands in `.yardr/flows/` is not read for them,
  and the copies change in the yard only. `yardr depot sources <depot>` shows
  where each flow and stage comes from.
- **Whether they still agree.** The yard keeps no record of what a copy was
  copied from, so `yardr depot sources <depot>` and the [`Line`](api.md#line)
  compare each store flow and its stage files in the home with the repository's
  files it stands in front of, as both stand when asked, and say `differs from
  the repository` where they do not (`differs` in `--json`, `differs_from_repo`
  in the `Line`, on the flow and on each stage whose file differs). A copy as it
  was made says nothing; one whose stage file was saved since with `flow
  set-stage`, or whose repository file changed since, says so, and says
  nothing again when the two read alike. The flow is compared as its text reads
  back (comments, blank lines and spacing do not count), each stage's file byte
  for byte (a stage with no file and one with nothing in it are the same), and
  a repository file that does not parse differs. For the depot's own flow, so
  does a `type/<type>.flow` that landed in the repository after the copy and
  that no pointer of that type answers for, since nothing reads it. It does not
  say which side moved. A type's copy is compared with the repository's
  `type/<type>.flow`, else with the flow file named like the copy with `.local`
  taken off (`yardr.train.local` against `yardr.train.flow`); a copy under
  another name, such as `box.flow` as `crates.box`, is compared with nothing.
  The same words stand beside a line's flow that stands in front of a file of
  the depot's repository and reads otherwise. The `Line` also names, as
  `shadows` on each such flow, whether or not anything differs, that file, the
  source the repository is read at now and the command that points the depot
  back at it: the pointer to the flow for a type's copy of a named flow
  (`yardr depot flow yardr --type train yardr.train`), the clearing of the
  pointer for any other. It is read off the file and does not say what stood
  there before a copy.
- **Pointing back.** The commands the output prints point each pointer at the
  repository again, the depot's before the types' (the depot's pointer stands in
  front of their files), and leave the copy in the store and its stage files in
  the home, unused. A pointer that led to a named repository flow is pointed at
  that flow, not cleared.
- **Copying again.** A store flow of a copy's name that nothing follows is an
  earlier copy that was pointed back, and is replaced: the flow as the
  repository has it now, its stage files written over, and the files of the old
  copy that the new one has no file for removed (a file that is no markdown is
  left). The output says `replacing an unused earlier copy`. The text of each
  stage file it writes over or removes is kept first, in
  `<home>/stage-history/<sha256>`, as [a save keeps
  its own](#stage-files-what-a-stage-is-for): an edit made to the earlier copy
  with `flow set-stage`, which is in no repository, can be put back with
  `flow set-stage <flow> <stage> -f <file>`. A text the copy cannot keep stops
  it, with that file as it was. A markdown file among the old copy's files whose
  name no stage can have (one with a space in it, say), which the copy would
  remove and could not keep the text of, refuses the whole copy, naming the
  file, and nothing is written: move the file out of the flow's directory, or
  rename it, and copy again. One that a pointer of any depot or type, or an
  open bead's pin, follows, or that a line manages, is not replaced: the whole
  copy is refused, naming who follows it, and nothing is written, in the store
  or on disk.

Only the operator copies, as only the operator writes a stage file (`flow
set-stage`): the store refuses a crew member or a user, who propose it as a
card instead, which the operator approves: `yardr bead ask <id> -`, with `R:
flow copy-repo <depot>` on stdin. The operator's paired device makes the same
copy with no card ([`CopyRepoFlows`](api.md#copyrepoflows)). It says `weighed`,
as the save of a stage file does, and what it writes carries `via`.
The card is weighty `code`, always. It shows
each file and the store flow it becomes, with its stage files and, for a
pointer, the flow it led to; which copy replaces an unused earlier one and
removes its files; the flows that stay as they are; that the repository's files
stop governing; and the commands that point each pointer back, which only the
operator runs. The approval is held to the repository as the card read it (the
base commit, or a dir depot's files), to the depot's pointers and to the
targets as they stood: a commit that landed, a pointer set or a leftover copy
that appeared since is refused as stale, and a store flow of a copy's name that
a depot, a type or a pin follows since is refused in the card's own words, with
nothing written. The copy is recorded as `flow_set` for each flow and
`flow_pointer_set` for each pointer, and as a `flow_set` of the stage, with its
`digest` (`none` for a file removed) and `prev_digest`, for each stage file it
writes over or removes, as a save of the file is recorded, so that the
[`Line`](api.md#line) carries the text the copy replaced as the stage file's
`prior_text`. `--json` prints the store's answer (`depot`, `source`, `flows`,
`kept`) alone.

## A base change that drops a stage

A commit on the base branch that removes a stage from a repository flow
(`default.flow`, a type's file, or a named file a pin or pointer follows)
takes effect as soon as yardr sees the base move. An open bead sitting in
the removed stage is **stranded**: its stage is not in the flow that governs
it. yardr does not move it and does not refuse the commit; it says so in
two places until someone moves the bead:

- `yardr flow show <depot>` prints a warning per bead under the flow that
  lacks its stage, next to "stage has no route".
- The dispatcher logs one `stranded` event for the bead (`stage`, `flow`,
  `source` with the commit), which a crew member hears like `unrouted` (it is
  of the class `attention`, which is the default `--on` and the starter
  line's `hears.events`). It is
  logged again only when the stage or the flow changes, not when the base
  merely moves on, and once more after a daemon restart.

A stranded bead is **not routed**: the removed stage's route usually still
exists, and would hand the bead to its old group. No group claims it until
someone advances it to the flow's first stage, the one move the flow
allows from a stage it does not know
(`yardr bead advance <id> --to <first stage>`, see
[What a flow enforces](#what-a-flow-enforces)); from there it is routed
like any bead. A bead a session already holds when the stage goes is left
to that session: its `yardr bead done` is refused with the allowed move,
and it is reported once the session ends.

To drop a stage without stranding anything, move its beads out first, or
keep the stage in the flow with only a way out (`triage -> new`) until it
is empty.

## A flow that does not resolve

A pin naming a flow that is gone, a repo flow that does not parse, or a
checkout git cannot read leaves the bead where it is, never ungoverned:

- its moves (`advance`, `done`) are refused with the error;
- the dispatcher records one `bad_flow` event for it (again only if the
  reason changes), does not claim it, and goes on dispatching every other
  bead;
- `yardr bead show` and `yardr prime --bead` print `flow error: ...` in place
  of the flow, and `yardr review` shows the error with only diff and skip.

## Which flow governs a bead

```
pin on the bead  >  store pointer  >  repo .yardr/flows  >  none
```

- **Pin**: the bead names its flow in its metadata
  (`yardr bead update <id> --meta flow=<name>`, or `bead create --meta`).
  The pin governs even a bead without a depot. `create` and `update` refuse a
  pin naming no flow (`the bead pins flow ghost: not found`); a pin that
  stops resolving later, say a repo flow removed from the base, refuses the
  bead's moves (see above).
- **Store pointer**: the type's pointer, else the depot's (`yardr depot flow`).
- **Repo**: `type/<type>.flow`, else `default.flow`, on the base branch.
- **None**: any stage is allowed.

The store wins as a whole: a depot pointer in the store overrides the repo's
type files too. A name, pinned or pointed at, is looked up among the store's
named flows, then in the depot's repository (`.yardr/flows/<name>.flow`).
Journals and memories are never governed.

`yardr bead show` and `yardr prime --bead` say which flow governs a bead
and where it came from:

```
  flow code (store)                       a store pointer for the depot
  flow decide (store, type decision)      a store pointer for the type
  flow default (repo@9bf658a)             the repo's default.flow at that base commit
  flow type/bug (repo@9bf658a, type bug)
  flow hotfix (pin)                       the bead's own pin
  flow alt (pin, from repo@9bf658a)       a pin naming a repo flow
```

## What a flow enforces

With a flow in place:

- `yardr bead advance` refuses a move the flow does not allow and lists the
  allowed next stages (`allowed next: approved, new`).
- Entering a **terminal** stage closes the bead in the same write, with the
  stage as close reason (`closed: merged`).
- `yardr bead create -s <stage>` must name a non-terminal stage of the flow.
  Filing in a stage past the first honors the members gates exactly as
  `advance` does: when every stage the flow's transitions lead into it from
  is held by a group with members, only a member of one of those groups may
  file there (an exec session counts as its group, as it does for a move
  out), and the refusal names the blocking groups. A hand fold's carrier
  (`yardr bead fold --to <stage>`) is filed the same way; a siding's own
  fold is not. Where any stage before
  it is held by no members group — most flows — `-s` files as before, and
  the first stage takes a bead from anyone.
  Without `-s` a bead starts in the flow's first stage (`backlog` in the
  example and in the starter flow, where the yardmaster shapes it before
  advancing it to `new`); a bead no flow governs starts in `new`. The
  `created` event says where (`"stage"`, with the bead's `"title"`, `"type"`
  and, when it has one, `"depot"`), as `advanced` says `"from"` and `"to"`:
  the event log alone places a bead in its stage.
- A bead in a stage the flow has no way out of (a stage the flow does not
  know, or a terminal stage after `yardr bead reopen`) may move only to the
  flow's first stage (`backlog` in the example), so it is never stuck but
  cannot skip ahead to `approved` or `merged`.
- `yardr prime --bead` prints the stage's outcomes, or the allowed next
  stages when it has none; the store API exposes both as `NextStages`.
  Agents' briefs list them the same way, with the exact command for each.

## Outcomes: agents say how the work ended

Agents should not choose stages: they report how their work ended, and the
flow decides where the bead goes. An edge may carry an **outcome** with
`on <outcome>`:

```
new      -> review on done | decide on question | backlog
review   -> approved on done | new on changes | decide on question
approved -> new on failed | merged
```

```sh
yardr bead done <id>                             # outcome done
yardr bead done <id> --outcome question --note - # the edge "on question"
yardr bead done <id> --outcome changes --note -  # the note on stdin: rename the flag
```

The question outcome is refused without a note: the note is the question, and
the card the person gets quotes it.

`yardr bead done` resolves the outcome for the bead's current stage under
the flow that governs it and makes the same move `advance` would (members
checked, session ended, a terminal stage closes the bead, the note added in
the same write). The `advanced` event records the outcome (`"outcome":
"changes"`).

- **Implicit done.** A stage that names no outcomes but has exactly one way
  out offers `done` for it: `backlog -> new` needs no `on done`. A single edge
  that names its outcome (`approved -> new on failed`) offers only that one.
- **Bare edges** (no `on`) are not outcomes: `review -> backlog` or
  `approved -> merged` above are reachable only by an explicit
  `yardr bead advance --to`, for humans and the yardmaster. `advance --to` still
  works for every edge and is still checked against the flow.
- **Unique per stage.** A stage may name each outcome once (two outcomes may
  lead to the same stage); `flow set`, and a repo flow, refuse duplicates and
  outcomes on terminal stages. Outcome names use letters, digits, `.`, `_`
  and `-`.
- **Errors.** An unknown outcome is refused with the stage's outcomes
  (`outcomes: done, question`); a stage without outcomes, or a bead no flow
  governs, is refused with a pointer to `advance --to`.

In JSON a flow carries them per stage, in order:
`"outcomes": {"review": [{"name": "done", "to": "approved"}, ...]}`; an
outcome's stage becomes a transition if it is not one already.

Agents' briefs list the stage's outcomes, one line each saying where the
bead goes and who picks it up there, with the exact `yardr bead done`
command, instead of stage names; `yardr prime --bead` prints them under
`OUTCOMES:`. `yardr review` offers a stage's outcomes as its actions
(`changes: send back to new (note required)`). `yardr flow show` writes each
edge with its outcome. A stage without outcomes keeps listing its next
stages, so flows without outcomes behave as before.

A gate is a stage whose group runs a check: route it to a script group
([groups.md](groups.md#runners)), and the flow says where its `done` and its
`failed` lead.

### A limit on rounds

An outcome that sends a bead back to a stage it has been in (`changes` from
review, `failed` from the assembly) may limit how many times it may, and say
where the bead goes instead. The words follow `on <outcome>`:

```
review -> approved on done | new on changes max 3 then decide | decide on question
```

`changes` may send the bead back to `new` three times (`max 3`); after that it
sends it to `decide` (`then decide`). In JSON the outcome carries the words as
`"max": 3, "then": "decide"`; `yardr flow show` writes them as the flow file
does.

`then` names a stage as any edge does, so it may be a stage that closes the
bead, or one no other edge names, which the edge then adds to the flow. It
becomes a transition of the stage, like the outcome's own stage, so `yardr
bead advance --to` allows the move too. A flow is refused, by `flow set` or
as a repo flow that does not parse, when a limit:

- gives `max` without `then`, or `then` without `max`;
- has a `max` that is not a whole number of rounds, 1 or more (leave the
  words out for no limit; `max 0` is refused, not read as one);
- has a `then` equal to the stage the outcome already leads to, which would
  send the bead where it was going;
- is on `done`, or on a bare edge, which is no outcome. The arrival estimate
  follows `done` on and does not count rounds, so a `done` that went elsewhere
  would make it name a stage the bead does not reach; a limit belongs on an
  outcome that sends work back.

yardr counts a bead's rounds (`rounds` in `yardr bead show --json`: for each
stage the bead has reached, how many times an outcome brought it back to that
stage, a same-stage outcome included; a move by hand adds none) and sends it to
`then` once they are used. The count is the stage's, whichever outcomes made
it: `changes` from review and `failed` from the assembly, both back to `new`,
add to one count for `new`, and each one's limit reads it. An outcome whose
stage has a count of its `max` or more sends the bead to `then` instead. It is
"or more" because two outcomes back to one stage may carry different limits
(`changes max 2` and `failed max 3`, both to `draft`): the higher one can raise
the count past the lower, and the lower still sends the bead on. In the same
write:

- the `advanced` event has `"to"` as `then`, and beside `"outcome"` three
  fields: `"rounds"`, the count; `"max"`; and `"instead_of"`, the stage the
  bead did not go back to;
- the count for that stage starts again at zero, and keeps its key. A person
  who sends the bead back (`yardr bead advance --to`) has granted it a fresh
  allowance by doing so. Nothing else resets a count: a bead that asks a
  question in the middle of a loop (`question`, to `decide`) keeps it, so
  asking once a round does not keep the bead going;
- a `rounds_reached` event is logged on the bead, of the class `attention`
  ([subscriptions.md](subscriptions.md#the-class-attention)), by `yard`, with
  `"stage"` (where the outcome was reported), `"outcome"`, `"rounds"`, `"to"`
  (the stage the bead did not go back to) and `"then"`.

The bead is not held: it is moved, and a `then` that people work stops the
sessions on its own (`decide`, in the starter flow). The note given with the
outcome is attached as usual, so whoever the bead goes to reads why the last
round was asked for. The move is made as any other is: only members of the
stage's group may move a bead out of it (and only a member of such a group
may file a bead past it in the first place: `bead create -s`, above), and a
wagon with no train may not be put in any stage but its flow's first. A refusal leaves the count and the
stage as they were, and a stage ask answered with a pick that fires a limited
outcome redirects the bead the same way.

The lines that ship with yardr carry limits ([lines.md](lines.md#packyaml)).
The starter line's default flow limits its four ways back to `new` (`changes`
from `review`, from `review-security` and from `clear`, `failed` from
`approved`) to 3 rounds, counted together, and sends the fourth round to
`decide`. The website line's default flow, the starter's with a deploy stage,
has the same four. The design line's
flow limits `changes` from `critique` to 2 rounds and `failed` from `approved`
to 3, both back to `draft`, then `decide`. The train flow has none. A yard that
has the flow gets the limits when it imports the line again (`yardr line check`
shows the change first), and a flow in a depot's repository has them when its
file does: depot yardr's own,
[`.yardr/flows/default.flow`](../.yardr/flows/default.flow), carries the
starter's three.

Where a limit is in play, the bead and whoever works it see it:

- `yardr bead show` and `yardr prime` print a line under the stage for each
  limited outcome of it whose stage has rounds counted, and nothing for a
  stage without a limited way back or a bead that has not gone round:
  `rounds new 2 of 3 (the next changes from review goes to new)`. It is the
  stage's count over the outcome's `max`, and where the next report of the
  outcome goes. Two rounds of three are used, so that report is still the
  third and goes back to `new`; with three used it goes to `decide`.
- `OUTCOMES:` in `yardr prime` and `## Outcomes` in an agent's brief name the
  stage a report will really take the bead to, with the round it is while the
  bead is within the limit (`changes (to new, round 3 of 3)`) and that the
  rounds are used once they are (`changes (to decide: the 3 rounds back to new
  are used)`), and the brief says who picks the bead up there. A reviewer whose
  `changes` would reach a person can write the note for them.
- `yardr prime --json` carries each outcome of the stage under `next.outcomes`
  as the flow has it (`name`, `to`, `max`, `then`) and as it stands for the bead:
  `goes`, the stage a report takes it to now; `used`, the rounds counted; and
  `round`, which round the report would be. The bead's own `rounds` are as they
  were. The web bead page shows the same, and says why a bead that a limit sent
  to a stage people work waits there ([web.md](web.md#the-right-column)).

The stage a report goes to is decided in one place, which the move and these
displays both ask, so what is shown cannot differ from what happens.

### done-safe and the security paths

A flow may offer a way past a stage that only some beads need. Depot yardr's
`review` does: `done` sends a bead on to `review-security`, a second review
for security alone, and `done-safe` sends it straight to `approved`
([line.md](line.md#then-once-more-for-security-alone)); the starter line's
default flow has the same two, except both end in `clear`: `done` goes
through `review-security` and `done-safe` past it, and the bead waits there
for the person's yes before it is landed from `approved`; and the contributors
line's `issue` flow has them as depot yardr's does, both ending in
`approved`. Which one a reviewer reports is its judgment,
by the list its stage file has. A depot can hold that judgment to its code
with a file in its repository, `.yardr/security_paths`:

```
# Paths whose change always has the security review.
internal/store/**
internal/source*/**
go.mod
```

One pattern a line; blank lines and lines starting with `#` are left out.
A pattern is a git pathspec read as a glob from the repository's root, as
git's `:(glob)` magic reads it: `*` stays within a directory, `**` crosses
directories, `internal/store/**` is everything under that directory and
`go.mod` that file alone. A line that starts with a colon is given to git as
it is, with the magic it carries (`:(exclude)docs/**`). Depot yardr's own file
is [`.yardr/security_paths`](../.yardr/security_paths).

When `done-safe` is reported (`yardr bead done <id> --outcome done-safe`, by a
session, a person or the web view) and the bead's diff touches a file a
pattern matches, the report is refused: the refusal names the files, the bead
stays where it is, and the message says to report `done` instead, which goes
to the second review. For a session the refusal is also a `move_refused`
event on the bead, as for any move an agent is refused.

- **The diff** is the one `yardr review` shows, the bead's branch from where it
  left its base (`git diff <base>...yard/<bead>`). The base is the depot's;
  for a child of a train it is the train's branch, so a child answers for its
  own changes and not for what the train's earlier children landed; for a bead
  that came from a linked yard, the commit that yard named. A rename counts as
  the deletion and the addition it is, so a file moved out of a listed path is
  a change to it.
- **Where the list is read.** From the tip of the depot's base branch, as a
  repository flow is ([Repo flows](#repo-flows)), and never from a bead's
  branch or worktree: a bead that empties the list on its branch is still held
  to the list as the base has it, and the edit applies once it has been
  reviewed and landed. A depot that lists `.yardr/**`, as depot yardr does,
  sends a change to the list itself through both reviews.
- **No list, no check.** A depot without the file takes `done-safe` as its flow
  says, and so does a dir depot, which has no branches to compare. The check is
  made for the outcome named `done-safe` alone, and only when the bead's stage
  has it: a stage without it gets the flow's own refusal, which names the
  outcomes it has.
- **What cannot be told holds the report too.** A list git refuses (a pathspec
  it does not know, more than 500 lines), a base or branch git cannot resolve,
  a branch it cannot compare, a git that is slower than 30 seconds: the report
  is refused with the reason, since a depot that lists paths wants the check
  made. `done` is always there to report instead.
- **A line against mistakes, not a wall.** The check is on the outcome, which
  is how a reviewer reports. `yardr bead advance <id> --to approved` is the
  manual move, for a person or the yardmaster, and is not held to the list;
  nothing here stops an agent that runs it, and the roles tell agents to
  report outcomes.

The starter line ships no list: the paths are the depot's, and a line writes
nothing into a repository
([packs/starter](../packs/starter/README.md#the-second-review-for-security-alone)).

## Stage files: what a stage is for

A stage can carry a markdown **stage file**: what the stage is for, what
must be true to leave it, and when each outcome applies. Whoever works a
bead in the stage is shown it, whichever group they belong to: an agent in
its brief, a person or a crew member with `yardr prime --bead`. Stage files are
optional; a stage without one behaves as it always did: its brief has no
stage section, `prime` no `STAGE` block, and its line on
[the map of the flow](#the-map-of-the-flow) says only who works it.

A stage file belongs to one flow, not to a stage name: `review` in `default`
and `review` in `yardr.train` are two files. It lives where its flow lives.

**A flow in a depot's repository** has them beside the flow file, in a
directory of the flow's name:

```
.yardr/flows/default.flow
.yardr/flows/default/review.md         review, in the depot's flow
.yardr/flows/type/train.flow
.yardr/flows/type/train/review.md       review, in the flow of type train
.yardr/flows/<name>.flow
.yardr/flows/<name>/<stage>.md
```

They are read like the flow itself: from the tip of the depot's base branch,
never from a bead's branch or the working tree, so a bead cannot rewrite the
definition of the stage it is in. An edit applies once it has landed on the
base. A dir depot has no base and reads the directory as it is.

**A flow in the store** (`yardr flow set <name>`, followed with `yardr depot
flow <depot> <name>`) has them as plain files in the yard's home, outside any
depot:

```
~/.yardr/flows/<name>/<stage>.md       e.g. ~/.yardr/flows/code/review.md
```

The store holds no prose, as with role prompts. Every depot that follows the
flow reads the same files, as they are on disk when the brief is written,
and no bead's branch can change them. A line's import copies the stage
files of its flows there ([lines.md](lines.md#how-a-line-maps-to-the-yard)).
The depot's repository is not asked: a
`.yardr/flows/code/review.md` in a depot that follows the store flow `code` is
shown to nobody (`yardr flow show <depot>` warns of it, below). A name that a pin or a
pointer finds only in the depot's repository is a repository flow.

A stage whose name holds a slash has its file a directory deeper
(`default/qa/smoke.md` for `qa/smoke`). An empty file counts as none.

**Setting a store flow's stage file.** The files are yours to edit in the
home, and `yardr flow set-stage <flow> <stage> -f <file>` does it for you:
it creates or replaces `<home>/flows/<flow>/<stage>.md`, and is the
operator's. The text is written whole, in one step, so that a reader sees
the old file or the new, and at the mode of the file it replaces (a new one
is `rw-r--r--`); `-f -` takes stdin as it is, trailing newlines too. A stage
the flow does not have is refused, naming the stages it has, and so is text
with nothing in it, since an empty file counts as none (a stage's file is
taken away by removing it in a terminal). Nothing is written through a
symbolic link: one in the flows directory, in the flow's own or at the file
is refused.

`--digest` holds the write to the file as you read it, so that a change made
since is not written over. `--digest none` creates the file and is refused
where one stands. `--digest <sha256>`, the digest `sha256sum <file>` prints
on Linux and `shasum -a 256 <file>` on macOS, replaces only the file with
that digest, and is refused where the file moved, naming both. With neither,
whatever stands is replaced. A file that already holds exactly the text is
left as it is.

```
yardr flow set-stage code review -f review.md
yardr flow set-stage code qa/smoke -f smoke.md --digest none
```

**The text a save replaces is kept.** Before the file is replaced, the yard
puts the text that stands in `<home>/stage-history/<sha256>`: one read-only
file for each text, named by the SHA-256 of its bytes (the digest `--digest`
takes), in one flat directory beside `flows/`, whatever the stage's name (one
that holds a slash has no directory there). A file that stood as none, with no
file or nothing in it, leaves nothing to keep. A save that cannot keep the
text it replaces is refused, with the stage file as it was: a symbolic link,
a file that is no plain one or other text stands at the name its digest gives,
or `stage-history` is a symbolic link or no directory. Nothing prunes the
directory (`yardr store prune` sweeps `blobs/` alone), so a kept text stays
until its file is removed. An import of a line that writes a stage file over
a text that stands keeps it the same way ([A line is a starting
point](lines.md#yardr-line-apply)), and so does a `flow copy-repo` that writes
over a stage file or removes one of the earlier copy it replaces
([Copying again](#copying-a-repositorys-flows-into-the-store)). Saving a kept
file puts its text back:

```
yardr flow set-stage code review -f <home>/stage-history/<sha256>
```

The `flow_set` event of a save holds no prose either: it names by digest the
text it wrote (`digest`) and the one it replaced (`prev_digest`, absent where
none was). `--json` answers with the stage file as the [`Line`](api.md#line)
carries it: `path`, `text` and `digest`, and, for the text the save replaced,
`prior_digest` and `prior_text`. A text whose `## Ask` section is broken is
saved all the same, since refusing it would stop an edit part way through:
the answer says so as `warning`, and the command prints it on stderr.

A flow in a depot's repository has its stage files in the repository, so
`flow set-stage` refuses it, naming the path to change there:
`.yardr/flows/<flow>/<stage>.md` for a flow, and
`.yardr/flows/type/<type>/<stage>.md` for a type's, edited on a branch and
committed. Nothing here writes a branch or a commit. To edit a repository
flow's stage files in the yard instead, copy the flow into the store first
([Copying a repository's flows into the store](#copying-a-repositorys-flows-into-the-store)).

A crew member or a user proposes the same change as a card, which the
operator approves: `yardr bead ask <id> - --run-flow <file>`, with the command
on an `R:` line of stdin (`R: flow set-stage <flow> <stage>
[--digest <sha256|none>]`). The text goes beside the command, from the file as
it is when the ask is made, and never as `F:` lines, which trim and drop the
blank lines a stage file has. The card is weighty `code`, always: it shows the
text that stands and the text proposed, each whole, and a warning where the
proposed text breaks its `## Ask` section. It refuses at the ask a text past
32 KiB or with a control character other than a tab or a newline (those are
set in a terminal), a file that is not what `--digest` says, and a file that
holds the text already. The approval is held to the file as the card saw it,
so one that appeared, changed, was removed or was emptied since is refused
with nothing written. Shown whole or not, the text that stands is kept as a
save keeps it, and the card's take-back names the file: `yardr flow set-stage
<flow> <stage> -f <home>/stage-history/<sha256>`. For a flow copied from a line the card says so: it sets the yard's copy of
the stage file and changes nothing of the line, and `yardr line apply` writes
only what the yard lacks, leaving the yard's copy as it is and reporting it as
`differs`. A line apply does not write a `flow_set` event. A save through `yardr flow set-stage` is recorded
as `flow_set`, with the `stage` beside the `flow`, and the `digest` and
`prev_digest` above.

The operator's paired device makes the same save with no card
([`PutStageFile`](api.md#putstagefile)). The call says `weighed`, which its
client sends once its person has passed its gate, and the `flow_set` it writes
carries `via`, the device's name. The store holds the save to the operator, as
it does for the command. [users.md](users.md#devices) says what a stolen device
can do with it.

Where it shows:

- **The brief.** Under `## Stage <stage>`, after the role prompt and the
  bead, right before the outcomes. The heading is the brief's, so the file
  needs none; a file that uses headings should start at `###`.
- **`yardr prime --bead <id>`.** As `STAGE <stage> (<path>):` before
  `OUTCOMES:`, and in `--json` as `next.stage_file` (`path`, `text`). Above
  it, the `FLOW` block has one line of every stage's file
  ([The map of the flow](#the-map-of-the-flow)).
- **`yardr flow show <depot>`.** The `FILE` column says per stage whether it
  has one (`stage_file`, the path, in `--json`). `yardr flow show <name>`
  lists the stages of a store flow that have one and where the files live.
  A file of a store flow in the yard's home that is named after no stage of
  it (`reveiw.md`) is a warning there, since nobody would ever be shown it.
  So is such a file on the depot's base: one in a repository flow's
  directory named after no stage of that flow, or in a directory with no
  flow file beside it. A file on a bead's branch is not read. A file whose
  `## Ask` section is broken is a warning there too, beside the file.
- **`yardr depot sources <depot>`.** One line per non-terminal stage of the
  flows governing the depot: where its stage file comes from, or `none`, the
  repository's stage file it shadows when a store flow governs, and `differs
  from the repository` where the yard's file reads other than that one
  ([configuration.md](configuration.md#where-a-depots-flows-stage-files-and-roles-come-from),
  [Whether they still agree](#copying-a-repositorys-flows-into-the-store)).

What goes in a stage file and what in a role prompt is in
[groups.md](groups.md#role-file-or-stage-file). The lines yardr carries have a
stage file for every stage of their flows, which `yardr depot init` installs
in the yard's home
([configuration.md](configuration.md#seeding-a-depot-yardr-depot-init)), and depot
yardr has one for every stage of its flows
([`.yardr/flows/default/`](../.yardr/flows/default),
[`.yardr/flows/yardr.public/`](../.yardr/flows/yardr.public),
[`.yardr/flows/yardr.train/`](../.yardr/flows/yardr.train)).

### The ask template: `## Ask`

A stage file may end in an `## Ask` section: the stage's ask template. When a
bead enters the stage, the yard puts an ask on it built from the template, to
the stage's people, and the person's answer moves the bead. A stage file
without the section has no template, and its beads behave as they always did;
a stage a manual group serves, past the flow's first stage and not terminal,
whose file has no section is a warning in `yardr flow show` of its depot and
of the flow and after `yardr flow set`, never a refusal, since its beads reach
no one's Decide and only `yardr review` moves them.

So a stage a person moves carries an `## Ask`. The bead waiting there is then
a card in footplate's Decide, with the stage's moves as buttons, and the
answer moves the bead; `yardr review` is the terminal's way to the same
moves, not the only one. The kind is usually `moves`, or `choice` where the
outcomes need their consequences spelled. What waits on a person is a card
in the same way, this one or the ask `yardr bead ask` puts on a bead, and
never a "waiting on you" list in chat, in a pane or by mail: asks are
answered at the yard, and an answer given in a list answers nothing.

Four kinds answer four wants: `choice` offers outcomes the file names, `moves`
offers the stage's moves as the flow has them, `input` asks for words, `check`
asks whether something has been done.

```
## Ask
kind: choice
question: Where should this bead go next?
context:
- The builder asked for a decision; the question is in their note.
- The branch is ready to review either way.
recommend: 1
why: The question is small and the branch is green.
done: The bead moves to new with your words as the note.
backlog: The bead goes back to be reshaped by the yardmaster.
```

- `kind` is required: `choice`, `moves`, `input`, or `check`.
- `question` is required, one line; `context` is required, at least one `- `
  line.
- `choice` offers one option per line of the form `<outcome>: <consequence>`,
  at least one line. The option's label is the outcome's name; each outcome
  must resolve under the flow. `recommend` and `why` follow the ask's rules.
  An outcome named like a field takes `options:`, below.
- `moves` offers the moves of the stage and writes none of them: the section
  is `kind`, `question` and `context`, with no option line, `recommend`, `why`
  or `move`. The options are read from the flow when the ask is put, as
  `yardr review` offers a stage's moves: one for each outcome the flow names
  for the stage, else one for each stage it allows next; the card is put from
  flow and the bead's current `NextStages`, including a return to the stage
  whose question brought the bead, put first (below). A stage with no
  outcome to name its way out, as `decide` is, is left by `yardr bead advance
  --to`, and picking its option advances the bead there with the checks that
  advance makes: a move the flow has dropped since is refused as it would be
  by hand, and the `advanced` event records no outcome. Each option says
  where it goes in the flow's words: "The bead moves to X.", "The bead goes
  back to X, with your words as the note." for a stage earlier in the flow,
  "The bead finishes as X and closes." for a terminal one, and for a limited
  outcome the current round and where the bead goes after the limit. Where
  the stage an option goes to has a `summary:` line in its stage file, the
  option ends with it after a colon, in the place of its full stop ("The bead
  moves to approved: The assembly tests the bead and lands it on `main`, one
  bead at a time."); a stage without one adds nothing, and the first sentence
  that a flow map falls back on is not used. On a card put by a question
  (below) an option adds what it does to the work of the stage that asked, by
  the flow's order of stages alone: "It comes through <stage> again." for a
  stage earlier than it, and "It skips X, Y." for a later one, naming the
  stages between, but for the stage the bead waits in. The stage must have a
  way out in the flow, or the section is broken.

  A card put because an agent's outcome was `question` says which stage asked.
  Its question reads "<stage> asks a question before the bead goes on", then
  the bead's id and title, in place of the stage file's question. The line
  after the one that names the bead reads "Asked at <stage> by <group>.",
  naming the group that owned the bead when the question was reported, and
  "by <actor>" where none did (a person who reported it by hand), with "The
  change is built and its tests passed." after it where the bead carries a
  finish note with a passing test line. The asker's note is quoted next, its
  first three lines within 600 runes: only the first line is ever cut,
  and a later line that would cross the cap is left out whole. The return to
  the stage that asked is the first option and is recommended. Its label is
  the stage's name, and it is worded as an answer: "Answer: the bead goes back
  to X, which goes on with your words as the answer." Where the stage's moves
  are edges, as `decide`'s are, the edge to that stage is this option and is
  not listed again. A bead moved to the stage by hand, and a card that is a
  hand question's own (below), read as before.

  A card put because an agent's outcome was `failed` says which stage failed,
  as one put by a question says which asked, and so does one put by a limited
  outcome that has used its rounds and sent the bead to its `then` stage. Its
  question reads "<stage> failed before the bead went on", then the bead's id
  and title, in place of the stage file's question, and the line after the one
  that names the bead reads "Failed at <stage> by <group>.", naming the group
  that owned the bead when it reported the outcome, and "by <actor>" where none
  did. The failing session's note is quoted next, as a question's is. The move
  back to the stage that failed is the first option, worded as trying again:
  "Try again: the bead goes back to X, which runs its step again." The bead is
  in X again and its group takes it as on any entry. Nothing is recommended,
  since the yard cannot tell whether what failed is fixed, and where the
  stage's moves do not list X no way back is added: the card offers the flow's
  moves. A stage whose card is a `choice`, a card that is a hand question's own
  and a bead moved to the stage by hand read as before.
- `input` asks for words: no options and no recommendation. `move:` names the
  outcome the words fire, default `done`; `move: none` records the words and
  moves nothing, for a stage with no outcomes.
- `check` asks "has X been done?": `move:` names the outcome Done fires
  (default `done`). There is no explicit Not-yet option: Put aside, the existing
  action, is the not-yet.
- `accepts: <outcome>`, on a `choice` alone, is for a stage whose beads are
  pull requests: the card shows the head the bead tracks, and picking that
  outcome, which must be one of the options, records the head shown as the
  bead's `accepted_head` in the write that moves it (below). Beside it alone,
  `records: <field>` names the field the head goes into instead, `accepted_head`
  or `merge_head` and no other, and `labels: <label>` one label the same write
  adds, `merge-ok` and no other: the contributors line's `approved` card says
  `records: merge_head` and `labels: merge-ok`, the yes merge-pr merges on.

A `moves` section, for a `decide` stage whose flow lists no outcomes for it,
writes the question and nothing of the moves:

```
## Ask
kind: moves
question: Where should this bead go next?
context:
- The bead waits for a person; what it needs is in its notes.
```

A line named like a field is that field, so an outcome called `question`,
`kind`, `context`, `recommend`, `why`, `move`, `accepts`, `records`, `labels` or `options` cannot be
offered as a bare option line: `question: <consequence>` reads as the question a second
time and is refused, and every stage of the starter flows that has outcomes has
one named `question`. A line of `options:`, which takes no value, opens the
options: every line after it is an option, whatever its name, to the end of
the section.

```
## Ask
kind: choice
question: Where should this bead go next?
context:
- The reviewer left a question in their note.
recommend: 1
why: Landing it is the usual answer once the checks are green.
options:
done: The bead goes to approved, where it lands.
changes: The bead goes back to new with your words as the note.
question: The bead parks in decide for a longer look.
```

Write the fields first and `options:` last. After it there is no way back to
the fields: a `kind:`, `context:` or `recommend:` line there is an option, and
is refused as one when the flow has no outcome of that name, and a `- ` line
there is refused, since context lines go under `context:`. Option lines above
`options:` stay options, so a template that parses without it needs the line
only for the outcomes named like a field, and `recommend` counts the options
in the order they stand, above the line and below it. `options:` takes no
value, as `context:` takes none, so an outcome named `options` is offered
below the line like any other.

The question and context are literal text; nothing is interpolated. The card
the yard puts has a fixed bead header of its own before the template's text,
written when the card is put and frozen into it, so that a person answering
away from the bead (on paper, on the hosted screen, from a notification) knows
what the card is about. The question gains ` — <id>: <title>`. The context
starts with `Bead: <id> — <title> (branch yard/<id>)`, or with `Bead: <id> —
<title>` alone for a bead of a dir depot, which has no branch; then, where the
bead carries a finish note, that note's first line as its writer wrote it (cut at
600 characters); then the template's lines, word for word. A finish note is a
plain note with a line of its own `test: <command> @ <commit>: pass, ...`, and
the one shown is the latest by the author of the bead's first, the builder's,
so that a reviewer's verdict after it does not take its place. Where the bead
entered on a `question` or `failed` outcome, the header quotes the sending
session's note (the question, or what failed) instead of the finish line:
the latest plain note by the session that reported the outcome, else the
latest plain note, in its first three non-empty lines (cut at 600 characters
whole). An entry with no note to quote keeps the finish line. Only a question is put on the issue the bead
tracks. A bead with no finish note, as one made in the stage, gets the header
without that line, and a card put before keeps the text it has. The card offers
the template's options and no more: a stage's card has no `You decide`, which an ask a person
writes still gets, since on a card that moves the bead it recorded words and
moved nothing.

A card that shows a head. A `choice` template that says `accepts: <outcome>`
puts one more line of the yard's own on its card, after the bead header and
the finish line: `Head: <short commit>, pushed by <who> at <time> UTC, +<added>
-<removed> in <n> files, as the delivery that told it said.` It is drawn from
what the bead records of the deliveries about its pull request and from
nothing else (`pr_head`, and `pr_head_told`, which the dispatcher writes
before it moves the bead on a delivery that tells a head, so the card a move
puts names the head that brought the bead there): nothing of the pull request
is fetched or run to draw it, and a part the delivery did not tell (who, when,
how large) is left out. A bead with no head recorded gets a line that says so.
The card freezes the head it showed, and the field and label it records.
Picking the outcome records that head as the bead's `accepted_head` (or the
field `records:` names, with the label `labels:` names) in the write that
moves the bead, as the pick of a
mapping card writes its identity in the answer's write; a pick that arrives
from a linked yard is held to the same. It is refused whole, with nothing
recorded and the answer rolled back, when the pull request has another head
than the card showed (a push came after the card was put) or the card showed
none: the yes is of the commit the person saw. Any other option takes no head,
and leaving is Put aside or Decline. A card of an old head goes by the rules
of any stage ask: where a move makes the stay again, as the contributors line's
`pushed` outcome does for a push in `triage`, the old card is taken back and a
card of the new head is put. No bead's agent may write `accepted_head`,
`merge_head` or `merge-ok` this way, nor answer the card; a maintainer's pick
is theirs.

The section is stripped wherever the stage file is shown (the brief, prime, the
web view), as the `summary:` line already is. A section that is present must
parse fully; `yardr flow show` reports a broken one beside its file, as it
warns of stray files.

A `moves` card is for a bead nobody has asked about, or whose one question of
options it takes over (below). Where another ask that someone put is open or
put aside on the bead when it arrives, no card is put: that question is what
the person is asked, and the bead is moved by hand once it is answered. A card
that stands is taken back, in the write that puts an ask on the bead, authored
`yard` with the number of the ask that is on the bead now. A card taken back is
not put back when the ask is answered. No other kind of template gives way to
an ask. Which stages get a card is the stage file's to say, as for any
template, so a people stage without the section behaves as it did: `backlog`
and the sidings, where beads wait by design, ask nothing. Every `decide` stage
that yardr ships, depot yardr's own and each line's, carries one.

An ask whose answer is one or more of its options, as "which of these findings get
fixed" is, says so with `yardr bead ask --several`: the person answers with a list of
numbers (`yardr bead answer <id> <ask> 1,3`), or with one, which is valid too. Its
`--recommend` names one option or several, as `1,3`, with one `W:` why for all of them. The
answer is stored as the first pick, `option`, and every pick in card order, `picks`, when
there are two or more, so that whatever reads a pick still reads one. A pick named twice,
a number past the options, `You decide` beside another pick and a list for an ask that
takes one are refused. A stage's own `## Ask` card stays one pick.

An ask may carry files, for a question that is answered by looking: pictures or longer
texts to pick between, or a before and an after. `yardr bead ask --option-file <n>=<path>`
gives option `n` a file and `--file <path>` gives the whole question one as context; each
is repeatable, `--option-file` once for an option, and both go beside `-` with the labeled
lines, since they name paths and no prose. The files are put in the yard as a note's are
(`yardr bead note --file`) and stay with the ask's own note, the context first and then each
option's in the order of the options, so the yard keeps and serves them as it does any
note's: a prune keeps a blob the ask names, `yardr bead files <id>` lists them, and the web
serves each at `/blobs/<hash>`. The type is what the bytes say and the limits are a note's:
`blob_max_bytes` for each file and 64 files at most for one ask. Any file is carried: an
image (PNG, JPEG) and plain UTF-8 text are shown on the web card, any other file, a page
included, as a link ([web.md](web.md#the-ask-card)). prime, review and `yardr bead show` end
an option's line with its file's name, `(file: dark.png)`, the first 8 of its hash where it
has none, and give every file's path on a marked line under the ask, so an agent can read it
with what it reads any file with; `yardr chat` names the file on the option's line. The local
MCP (`yardr mcp`, and the channel's push of a question) names the files in words, as it names a
note's or a letter's: `(with: before.png, a text)` under the question's context and `(with:
dark.png)` at the end of an option's line, a file with no name by its kind, `a picture`, `a
text` or `a file`. `what_waits_for_me` carries them as `files` on the question and `file` on a
choice, each with its `name` (where it has one), `type` and `bytes`, and never the bytes. The
label must still say what the option is, since a client that does not know the field
(footplate, the phones, the hosted MCP) shows the label and the line alone.

Files are refused on a secret, run or depot-push ask, with `--move` (the card of moves at
decide quotes the question in words and would lose them, so an ask with files is never taken
over by it, and stands beside the bead as an ask that takes several does), and with
`--to <person>@<peer>`: the files stay in the yard that asks, since a link carries no blobs
with an ask. A copy sent by [reach](peers.md#reach-a-users-asks-are-also-sent-to-the-name) to
a trusted name of another yard goes without them and shows each option's label and line alone.
A stage's own `## Ask` card has none.

A yes may be good for one act, or only for a day. `yardr bead ask --uses <n>=<count>` limits how
many acts a pick of option `n` is good for and `--until <n>=<time>` until when, or both, each once
for an option and beside `-` with the labeled lines; the time is read as `--by` reads one, at most
30 days ahead. The yard writes the limit into the option's consequence, `(good once)`,
`(good for 3 uses)` or `(good until Sat 12 Dec 23:59)`, so every card and `yardr bead show` say it,
and an option with none reads as written: a "Not today" carries no yes. A pick of an option whose
time has passed is refused, saying why. The ask is refused, and nothing is stored, for a count under
1, a time that has passed or is more than 30 days ahead, an option the ask has not, either flag with
`--several` or `--move`, and a `--default` naming a limited option, since the yard never gives a
limited yes by itself. A stage's card of moves leaves an ask with a limit standing, as it does one
with files.

The asker records each act before doing it: `yardr bead ask --use <bead> <ask> <what it is for, or -
for stdin>`, the asker's or the operator's alone, by the rule `--take-back` has. It writes nothing
and exits non-zero when the standing answer is no pick of a limited option (the ask is open, put
aside, declined or taken back, or the pick is one with no limit), when the option's time has passed
and when every use of its count is recorded, so a script can hold itself to it: `yardr bead ask
--use <bead> <ask> - && ./upload.sh`, with what it is for on stdin. Only the uses since the person
last changed their pick count, so a tap sent twice does not renew a spent yes; a new yes is a new
ask, and picking an option with no limit takes a yes back. An act that fails is tried again under
the use already recorded. `yardr bead show` and the bead's page then say what is left on the pick,
`1 use left`, `good once · used up`, `until Sat 12 Dec 23:59` or `ended`, with a line for each use.
A use changes nothing else: the ask stays answered with the same pick, nothing reaches the person's
queue or phone, and no question put aside comes back. The yard refuses only the record, never the
act itself.

An ask may name what the yard takes if nobody answers it: `yardr bead ask --default <n> --by <time>`,
both or neither, and a list, `--default 1,3`, on an ask that takes several. At that time the yard
answers the ask itself with that option, as `yard` and marked as taken by default; the asker is
told as it is of any answer, in the words `<bead> ask <n> "<question>" was taken by default: 2 (label)`,
and the ask reads `taken by default at 15:04: 2 (label)`, never as a pick of the yard's. The person
may change the pick after, as any pick is changed, while the bead is open; once it is closed the
default the yard took stands and a pick is refused. The yard takes a default only while its bead is
open, so closing the bead drops the defaults of its asks, and tells the clients with a `noted` event by
`yard` beside the `closed` one: an ask the yard had not taken is a plain
ask from then on, and takes a pick as any ask of a closed bead does. An answer drawn from a card
that was read before the yard took the default (the web's revision, or a card's turn) is refused as
stale, and the person reads the card again and sees it taken: exactly one of the two writes is
recorded, whichever came first, and neither is recorded over or under the other's name. An ask put
aside when its time comes is answered too: the aside does not hold work. It is the daemon's pass
that takes it, the one that fires timers, so it needs no other clock.

`--by` is a span from now (`4h`, `1d`) or a time (`15:04`, or RFC 3339), at least `ask_default_min`
ahead (1h unless set) and at most 30 days. A default is for a question that costs no more to undo
than to ask again; a question that costs more is a decision, and waits for its answer. The yard
cannot tell the two apart from the options an agent wrote, since an ask with plain options can still
be weighty, so the operator decides whether it takes defaults at all. `ask_defaults` is `off` as the
yard ships, and with it off both flags are refused, saying so. `yardr settings set ask_defaults on`
accepts that an agent's ask may be answered by the yard itself, with nobody told of it. An agent may
propose a value for either `ask_defaults` or `ask_default_min` on a `settings set` run card, for an
operator with no terminal to approve. Turning `ask_defaults` on, and any `ask_default_min`, weighs
trust, so its approval takes a strong card's gate; turning `ask_defaults` off weighs nothing. Unsetting
either is the operator's alone, at a terminal, and no general card carries it. Turning `ask_defaults`
off stops the yard taking defaults: the defaults it was to take are dropped in that write, and each of
those asks stays open for the person, a plain wait from then on. The clients read the queue again on
the `noted` event by `yard` that tells it, as for a close ([api.md](api.md#a-note-on-a-bead-noted)).

An ask with a default is told to nobody: it stands in the person's queue and is pushed to no source,
no phone and no MCP client, and no copy goes to a linked yard by reach. The person finds it where
they look, and the agent that asked goes on with what it takes. It is refused for an option the ask
has not, for `You decide` or an option with a limit, for more than one option on an ask that takes
one, with `--move`, `--run`, the secret flags and `--depot-push`, with `--to <person>@<peer>` (the yard
that asks keeps the clock), and on a closed bead, where no pick would be taken either. A stage's own
`## Ask` card has none, and an ask another yard sends that names a default is refused as no ask.
prime, review, `yardr chat` and `yardr bead show` read a line under the options of an ask that waits:
`no answer by Tue 9 Dec 15:04: takes 2 (label)`, and the socket's `Bead` and `UserAsks` carry the ask's
`default`, `default_at`, whether the answer that stands is the yard's, `by_default`, and when it took
it, `answered_at` ([api.md](api.md)).
An ask that waits is no wait while the yard will take its default, which is while the ask names one and the
yard has not dropped it, and every read says so through the same fields: the open row of `UserAsks` and
`UserOpenAsks`, the ask of `Bead` and the card carry `default` and `default_at` only then, so a client draws
such an ask apart from the waits with no rule of its own, and an ask whose default was dropped is counted and
drawn as any plain wait, with no line of it in `yardr bead show`. A bead whose only open asks are
such ones lights no lamp on the flows board, and it keeps its row and its moves in the person's
`Waiting` and `BeadMoves`. A bead with an ask that waits has none.

A run ask may follow another card on the same bead, its lead: `yardr bead ask <bead> - --follows <ask>`
for a lead that is itself a run ask, or `--follows <ask>:<option>` for the option of a question whose pick runs
it. The person sees one card: the lead, then "then, on approval:" and each follow-on's command whole and
numbered, weighed as the strongest of them all, so one weighty follow-on puts the whole card behind the hosted
web's fresh sign-in and a terminal's typed-back number. Approving the lead, or picking the option, runs the lead
and then its follow-ons in order, each as if approved alone and in a write of its own, and stops at the first one
refused: that one and the ones after it stay open, as cards of their own. Declining the lead declines its
follow-ons in the same write, and a pick takes back the follow-ons of the options it did not pick. Every surface
that approves a card says how many follow-ons it showed (`shown`, [api.md](api.md#for-the-operator-alone)), and
an approval or a pick that showed fewer than the card carries is refused and runs nothing: "this card carries N
more commands that were not shown here; approve it where they are shown, or update this client". So a client
written before follow-ons cannot approve such a card, and neither can one that read the card before a follow-on
was filed. An MCP client's `answer` takes `shown` from the card it told the person (`what_waits_for_me` gives it
as each question's `shown`), not from the yard as the answer arrives. A follow-on is checked when it is filed, against the yard as it stands then, so a command that needs
what the lead makes is a card of its own after the lead runs. It is refused for a lead that is answered,
declined, taken back or a follow-on itself, one asked of someone else, one that names a default (a default never
runs a command), a device pairing (its code is shown only to whoever approves its own card), and a sixth follow-on of one lead or option. Five is the cap because every command on a card is
shown whole on a phone and read aloud by voice clients, and five still fit one screen and one hearing; more than
that is a plan, which `line apply` carries.

A bead's agent that sends its bead to decide with a question of options says,
with `yardr bead ask --move <name>` beside each `--option`, where picking that
option sends the bead: a stage or an outcome the card of moves offers from the
stage the bead is in (the stage that asked is among them), for every option or
for none. It is checked when the ask is filed, against the flow, and refused
with what the stage offers. When the bead arrives in a stage with a `moves`
card and that question is the only ask standing on it, open or put aside, the
question becomes the card. Where every option named a move the stage still
offers, the card is the question's own: its question, context, options with the
recommendation marked and about-beads, each option firing its move, with no
`You decide` and no move of the stage appended, one card for each person of the
stage as every card is. Each option's consequence is the asker's words followed
by the yard's own for the move, in parentheses, so that a label cannot hide
where its pick sends the bead. The pick is recorded as the option picked, with
the person's words beside it, and is what whoever works the bead next reads. Where
it named none, or a move is no longer offered (the bead was moved there by hand,
so the stage that asked is no way back; the card says which), the card is the
stage's card of moves, put for a question as above, with the question, its
context and its numbered options, the recommendation marked, quoted in its
lines. Either way the question is taken back in the same write, authored `yard`,
naming the card, so that nothing stays answerable on the bead; it is answered
once, on the card. An ask that wants words, a secret, a command, a setup or a
depot-push, an ask that takes several picks (`yardr bead ask --several`, which takes no
`--move`: several picks name no one place), and a bead with two asks standing, are not
taken over and keep the rule above. The moves on an ask move nothing by themselves: the question
answered anywhere else records the pick, as an ask always did, and `--new` takes
none.

Every entry into a manual stage with a template puts one ask per
user-member of the stage's group, authored `yard`, in the move's write: a
bead created in the stage, advanced or done into it, and reopened in it.
A member naming another yard gets one ask addressed across; a remote
member whose link is missing or carries no ask out gets none, and the put
logs one `ask_unreachable` event naming the bead, the stage and the
member. Crew members are skipped. When no member got an ask, the ask goes
to the operator. A local user's ask also follows the existing reach grants
to linked yards, and a later take-back settles those copies. The ask carries
the stage, the move per option and the entry event's seq, frozen at ask
time. Entering a stage that already has an open ask of that stage puts none.

Where the group sets `ask_crew_first` ([groups.md](groups.md#a-crew-member-asked-first))
and its members name a crew member, the entry puts the ask to the first
crew member in members order alone, and no person is asked. The crew
member answers as a member, as any member does. It passes the ask up by
taking it back with its words, which stand as its authored answer note
where the person reads them; on the daemon's next pass the stage's people
are asked the same card. If it does neither within the group's `wait` —
an hour where the group sets none — the yard takes its ask back on that
pass, with the silence named in the reason, and asks the people in the
same write. Before the wait, silence asks nobody new. A person who was
asked for the stay, and answered or declined, is never asked again for
it: the placed asks are what remember the fall-through happened, and a
person's decline stands. Leaving the stage and coming back is a new
stay: the crew member is asked first again, and its silence falls
through anew. A group whose members name no crew member, and one that
does not set the key, asks its people on entry as above.

Any move out takes the stage's open and put-aside asks back in the same
write, authored `yard` with the reason `moved to <to> by <actor>`;
answered and declined asks stay as history. A same-stage transition is a
fresh stay: the old stage ask is taken back and a fresh ask is put.
Closing takes back open stage asks with `closed` as the reason, and
reopening into a templated stage asks fresh. A broken template puts no
ask: the bead enters as today, and the yard logs one `bad_template`
event naming the stage and the error. Prime and review show the error
where the ask would stand; the bead still moves by hand.

An answer on a stage ask is its members' to give: a pick, words, Put aside or
Decline from anyone else is refused whole, with the membership reason. A
name the links trust as a member answers as them, and where the yard put
the ask to the operator as fallback, the operator answers it. A pick or
words that fire an outcome move the bead in the same write, through the
flow's existing outcomes; the `advanced` event records the outcome, and
the answer's words stay on the answer note, so the move carries no
separate note. A pick of a stage on a `moves` card advances the bead there in
the same write, as `yardr bead advance` does. Words with `move: none` record
without moving, and so does a pick of the `You decide` that a card put before
the yard dropped it from stage cards still holds. Put aside sets the ask aside
and Decline ends it; the bead waits as today in both cases, and the yard never
re-asks on its own.
Several members resolve as first answer wins: the winner's move takes the
other members' open asks back. A stage ask takes picks only for the stay
that put it: a re-pick after one that moved, a pick from another stage,
and a pick for an earlier stay are each refused, the last naming the
fresh ask where one stands, or saying the template went or broke and the
bead is moved by hand. An answer arriving from a linked yard moves the
bead the same way. A closed bead moves no more.

### The map of the flow

`yardr prime --bead <id>` draws the whole flow before the `STAGE` block, so
whoever works a bead sees how big the flow is, who works each stage, where
the bead stands and where it has been. The brief an agent is started with
has the same block, under `## Flow <name>` directly before its stage
section, so a bead sent back says so in the first text its new session
reads:

```
FLOW default · 10 stages (context: your stage's file below says what you must do)
  backlog           people   New beads wait here, where `yardr bead create` puts them, until the yardmaster or a person picks…
  shape             agents   A shaper reads the bead and the code it names, and shapes it for a builder.
  siding            people   Shaped small beads wait here for company, and leave folded into one bead.
> new               agents   A builder implements the bead here, on branch `yard/<bead>` in the bead's own worktree.   <- you are here
  decide            people   A bead here waits for a person: Christopher decides.
  ready             people   Folded carriers wait here for a person to send them to build.
  review            agents   The finished bead is reviewed against its goal; what the reviewer can fix is fixed, not sent back.
  review-security   agents   The reviewed bead is reviewed once more, for security alone, by another agent.
  approved          script   The assembly tests the bead and lands it on `main`, one bead at a time.
  merged            end
PATH  backlog -> shape -> new
```

The map is context: with a testing stage later in the flow, a builder can
see what is not its job. What must hold before the bead leaves its stage is
in that stage's file, which is the only one printed in full; the heading
says so, or `(context: it does not say what you must do)` when the stage has
no file. The block is the same whoever asks and the same in the brief,
drawn as the bead is handed out; a bead no flow governs has none, in prime
and in its brief. An exec group's script gets no brief and no map.

- **Order.** The flow's stages in the order its file first names them, so
  what a rule leads to comes before the stage of the next rule (`decide`
  above, which `backlog -> shape | new | decide` names). A train, or any bead of a
  type with its own flow, gets the map of that flow.
- **Who.** From the route a bead of this depot and type (and these labels)
  would take in the stage, by the group's runner: `agents`, `script` for an
  exec group, `people` for a manual one, `end` for a terminal stage whatever
  is routed there, `nobody` for a stage without a route. Groups are not
  named, so a route with several
  ([groups.md](groups.md#a-route-with-further-groups-and-quota-conditions))
  reads as any other: they all start agents.
- **The line.** The first sentence of the stage's file: its first
  paragraph up to the first `.`, `!` or `?` that a space or the paragraph's
  end follows, on one line. A line longer than 100 characters is cut on a
  word and ends in `…`. When the first sentence does not serve, the file
  starts with a line `summary: <text>`: that is the line then, and it is
  for the map alone: the `STAGE` block, the brief and the web view leave it
  out (`next.stage_file.text` in `--json` is the whole file). A stage
  without a file has no line.
- **`>` and `<- you are here`** mark the stage the bead is in.
- **`PATH`.** Every stage the bead entered, oldest first, from its
  `advanced` events; a bead that never moved has no `PATH` line. A move to
  a stage that is not later in the flow's order (the bead was sent back, or
  stayed for another try) names the outcome that took it there, or `by
  hand` for a move that reported none (`yardr bead advance --to`). Of more
  than eight stages the first two and the last five are printed, with `…`
  between.
- **`--json`.** `flow`: `name`, `stages` (each `name`, `who`, `summary`,
  `current`) and `path` (each `stage`, and `back` where the move went
  against the order: the outcome, or `by hand`), which is never shortened.

## Type flows

A type's flow governs that type's beads in the depot; every other type
follows the depot's flow. `yardr flow show <depot>` lists the depot's flow first,
then one per type, and warns about non-terminal stages no route sends
anywhere: beads there wait for a human.

Type `train` has its own flow in depot yardr, `yardr.train` (below), for
integrating a train's branch and landing it on main. Its children follow the
depot's flow like any bead; what a train changes for them is only their base,
see [line.md](line.md#trains).

Type `wagon` has its own flow in depot yardr too, the repository's
[`.yardr/flows/type/wagon.flow`](../.yardr/flows/type/wagon.flow), with its
stage files in `.yardr/flows/type/wagon/`. No pointer is needed: a
`type/<type>.flow` governs the type by being there. It is the depot's flow
without the review stage:

```
# type/wagon.flow
backlog -> new
new -> approved on done | decide on question | backlog
approved -> merged on done | new on failed | decide on question
decide -> backlog | new
merged terminal
```

A wagon is a child of a train that lands on the train's branch with no
review of its own and tested for what it changed alone; the whole suite and
the review are the train's ([line.md](line.md#wagons)). The stage names are the
depot's, so the depot's routes send wagons to the same groups. One rule is
yardr's, whatever the flow says: a wagon with no parent train stays in its
flow's first stage. Moving or creating it anywhere else is refused.

## Terminal stages

A line `<stage> terminal` marks a stage that ends the bead: advancing into it
closes the bead with the stage name as its reason, in one write. A terminal
stage has no outgoing rules and needs no route. `yardr bead close` still
works without one, for beads that end outside the flow (the reference
assembly falls back to it when the flow has no `merged`, see
[line.md](line.md#4-approved-the-assembly-lands-it-on-main)).

## A siding

A stage whose route reaches a siding, a manual group that sets `fold`,
`fold_after` or `fold_max` ([groups.md](groups.md#a-siding)), is where small
beads wait to be folded into one ([line.md](line.md#folding-beads)).
`yardr flow show <depot>` says so under the table, two lines for each such
stage of the flow:

```
STAGE    GROUP    MEMBERS         OPEN  FILE  NEXT
backlog  backlog  ada,yardmaster  6     yes   siding | new | decide
siding   siding   ada,yardmaster  3     yes   new | ready | backlog
ready    ready    ada,yardmaster  0     yes   new | backlog
...
siding: folds at 4 beads, or 8h after the latest arrives; at most 6 points; the carrier goes to new
        now 3 waiting, 4 points, 1 stuck; folds at 4 or at 09:40
```

The first line is the group's numbers (4, 8h and 6 where it states none) and
the stage the carrier goes to, the first stage the flow leads on to from the
siding. The second is where the siding stands: the open beads in the stage
that this flow governs, what they weigh in points, how many of them a fold
would leave where they are, and when it folds, at the count or at the end of
`fold_after` from the latest bead to enter, whichever comes first. A bead is
**stuck** when it is held, claimed by a session that works it, another
yard's, a train or a train's child, blocked by a bead that has not released
it, in its stage or another, or has a question to a person open; a bead that
a manual group holds, as it holds the beads of its stage up to its `--limit`,
is not. The time is the clock alone for today and has its day otherwise, and
is left out when nothing waits.

A stage that no rule of the flow leaves, or a terminal one, has no stage for the
carrier to go to. It has a `warning:` in place of the second line:

```
siding: folds at 4 beads, or 8h after the latest arrives; at most 6 points
warning: siding has fold=4 but no next stage; nothing will fold here
```

A group that works two stages of a flow has a pair under each, counting that
stage's beads. With `--json` each such stage has a `siding` object: `fold`,
`fold_after`, `fold_max`, `to`, `waiting`, `points`, `stuck`, `folds_at` and
`warning`, of which `to`, `folds_at` and `warning` are absent when there is
nothing to say.

## Designing a process

A person who describes a process with steps, handoffs or approvals (a
release, an onboarding, a report) is answered with the yard's own pieces
before any script or ask is proposed:

- **One bead type with its own flow** (`yardr flow set`, then `yardr depot
  flow <depot> --type <type> <flow>`, [above](#named-flows-and-pointers)), and
  **one bead per run** of the process, so that its history sits in one place.
- **An exec group per scripted step** (runner `exec`, a `cmd`, the `YARDR_*`
  environment; `yardr group add --help`), each script carrying only that
  step ([groups.md](groups.md#runners)).
- **A manual group where a person says yes.** Its stage carries an `## Ask`
  ([the ask template](#the-ask-template--ask), above), so the bead waiting
  there is a card for the person and the answer moves it.
- `decide` catches a step that fails, [timers](timers.md) bring a crew member
  back by the clock, sources (`yardr call`) reach outside services
  ([integrations.md](integrations.md)), and
  [subscriptions](subscriptions.md) tell people.

Then each script is named for what it must do and the secrets it needs. What
names what runs is the operator's to set: a group's runner changing to or from
`exec`, its `cmd`, `env_file`, `prompt` and free `args`; a crew member's
`env_file`, `env_command`, `prompt` and free `args`; a test command on a depot
the yard has not. The yardmaster puts the design, with each such command
whole, in an ask to the operator, and sets the rest itself: a `kind`, `dir`,
`worktrees`, or a permission preset that keeps the agent's prompts, which it
sets for them on their mail where the yard lets it
([users.md](users.md#the-yardmaster-for-the-operator)). Where a run ask names
the change (a held depot's test command or base, a crew member's grants, a
prompt, a group's `cmd`, a preset that skips permission prompts), it proposes
that instead ([chat.md](chat.md#questions-for-you)). An ask stays for a
one-off decision, never for a gate that recurs, which is a manual group's
stage. `yardr flow --help` and `yardr group --help` check the syntax.

## Worked example: depot yardr

This is the depot flow yardr reports in `yardr flow show yardr` (as of
2026-10-03). The live `OPEN` counts are omitted because they change as beads
move:

```
flow default (repo@2c2a589)
STAGE            GROUP            MEMBERS            NEXT
backlog          backlog          mckean,yardmaster  shape | siding | new | decide
shape            shapers          -                  siding on small | new on done | decide on question | backlog
siding           siding           mckean,yardmaster  new | ready | backlog
new              yardr-builders   -                  review on done | decide on question | backlog
decide           decisions        mckean,yardmaster  backlog | new
ready            ready            mckean,yardmaster  new | backlog
review           yardr-reviewers  -                  review-security on done | approved on done-safe | new on changes | decide on question
review-security  yardr-security   -                  approved on done | new on changes | decide on question
approved         yardr-refinery   -                  merged on done | new on failed | decide on question
merged           -                -                  (terminal: closes the bead)
```

The depot's flow is the repository's
[`.yardr/flows/default.flow`](../.yardr/flows/default.flow), read from main;
no store pointer overrides it. It governs every bead that is not a train
(tasks, features, bugs):

```
# default.flow
backlog -> shape | siding | new | decide
shape -> siding on small | new on done | decide on question | backlog
siding -> new | ready | backlog
ready -> new | backlog
new -> review on done | decide on question | backlog
review -> review-security on done | approved on done-safe | new on changes max 3 then decide | decide on question
review-security -> approved on done | new on changes max 3 then decide | decide on question
approved -> merged on done | new on failed max 3 then decide | decide on question
decide -> backlog | new
merged terminal
```

The `flow show` snapshot above predates the limits: the file's three ways back
to `new` now carry `max 3 then decide`, as the [starter line's](#a-limit-on-rounds)
do.

| stage | group | runner |
|---|---|---|
| backlog | `backlog` | manual (Christopher and the yardmaster, who picks which beads go to `shape`) |
| shape | `shapers` | herdr, Muse, limit 2, `prompt=roles/shaper.md` |
| siding | `siding` | manual (Christopher and the yardmaster; `fold=4`, `fold_after=8h`, `fold_max=6`: the yard folds the waiting beads into one carrier by itself) |
| ready | `ready` | manual (Christopher and the yardmaster; for a bead a person sends to `new` by hand — carriers no longer wait here) |
| new | `yardr-builders` | herdr, Claude Code, limit 5, `prompt=roles/builder.md` |
| review | `yardr-reviewers` | herdr, Codex, limit 3, `prompt=roles/reviewer.md` |
| review-security | `yardr-security` | herdr, `prompt=roles/review-security.md`: the second review, for security alone ([line.md](line.md#then-once-more-for-security-alone)) |
| approved | `yardr-refinery` | exec, limit 1, [`contrib/assembly/merge-local`](../contrib/assembly/merge-local) |
| decide | `decisions` | manual (Christopher and the yardmaster) |

`shape` is where a backlog bead is specified before a builder takes it: a
shaper reads the bead and the code it names, rewrites the body in the yard's
shape (goal, where to look, what to do, left out, done when) and estimates
it, changing no code. The move from `backlog` to `shape` stays a person's
or the yardmaster's pick, never a route. A bead shaped at `difficulty:1`
and `size:small` goes to `siding` on `small`, to wait for company and leave
folded with it; any other `difficulty:1` bead goes to `new` on `done`; a
heavier one, a duplicate, or one needing a decision only a person can make
goes to `decide` on `question`, with the question asked on the bead first.
Beads in `siding` leave folded into one carrier, which goes to `new` by
itself; `ready` stays for a bead a person sends to `new` by hand.

The assembly lands an approved bead and advances it to `merged`, which
closes it; a red run of the tests sends it back to `new`. The flow has no `merge`
stage, so a rebase that conflicts goes back to `new` as well: merge-local
asks the flow first and reports the `failed` outcome, raising no refused
move. A flow with a `merge` stage and a merger group resolves conflicts
without a builder ([line.md](line.md#5-merge-a-merger-resolves-conflicts)).

Before the rename the depot was `yard`, and its flows lived in the store as
the named flows `yard` and `yard.decision` (migrated from the depot and type
flows they were), the second a type flow for decision beads (`decide ->
decided`, `decided terminal`). Depot yardr has neither: a decision is a bead
in `decide`, closed with the answer as its reason.

The public line is a second flow of the repository, the default flow with the
bead's branch published as a pull request,
[`.yardr/flows/yardr.public.flow`](../.yardr/flows/yardr.public.flow): a `pr`
stage after `new`, a stage that posts each review after the reviewer that wrote
it (`review-post`, `review-security-post`), a `ciwait` stage before `approved`,
and every stage name the default flow has, so that taking the pin off puts a bead
back on the default line. A bead follows it when it is pinned
(`yardr bead update <id> --meta flow=yardr.public`), as a pin wins over a
pointer; see [line.md](line.md#the-public-line).

Trains follow `yardr.train`, which the repository carries as
[`.yardr/flows/yardr.train.flow`](../.yardr/flows/yardr.train.flow) (a named
repo flow, read from main; `yardr depot flow yardr --type train yardr.train`
points the type at it, which `flow show` prints as `flow yardr.train (store,
type train, from repo@2c2a589)`):

```
# yardr.train.flow
backlog -> open
open -> review on done | open on failed | merge on conflict | backlog
review -> review-security on done | open on changes | decide on question
review-security -> approved on done | open on changes | decide on question
approved -> in-pr on done | open on failed | merge on conflict | merged
in-pr -> land on done | open on changes | decide on question
land -> merged on done | open on failed
merge -> open on done | open on rework | decide on question
decide -> open | backlog
merged terminal
```

Depot yardr has the flow but, as of 2026-10-03, only the depot's stage routes:
a train in `backlog`, `review`, `review-security`, `approved` or `decide` goes to the same
group as any bead, and `open`, `merge`, `in-pr` and `land` have no route
(`flow show` warns for each: beads there wait for a human). The groups in
the table that the depot lacks are the ones
[line.md](line.md#setup-2) sets up.

| stage | group | runner |
|---|---|---|
| backlog | `backlog` | manual (the yardmaster adds children, then advances to open) |
| open | none yet; `yardr-integrators` (route `--type train`) | exec, limit 1, [`contrib/assembly/integrate-train`](../contrib/assembly/integrate-train) |
| review | `yardr-reviewers` | as for any bead; the brief says it is a train and gives the range |
| review-security | `yardr-security` | as for any bead; the second review reads the whole diff, every wagon, for security alone (there is no `done-safe` for a train) |
| approved | `yardr-refinery` | merge-local, as for any bead; on the PR path `yardr-pr` (route `--type train`): exec, limit 1, [`contrib/assembly/pr-train`](../contrib/assembly/pr-train) with `YARDR_PR=1` |
| in-pr | none yet; `decisions` (route `--type train`), PR path only | manual: the check "Is the PR merged?"; Done, or `yardr bead done <train>` by hand, means "merge it" (to `land`) |
| land | none yet; `yardr-pr-merge` (route `--type train`), PR path only | exec, limit 1, [`contrib/assembly/pr-merge`](../contrib/assembly/pr-merge) with `YARDR_PR=1` |
| merge | none yet; `mergers` | herdr, Claude Code, `prompt=roles/merger.md`, on branch `yard/<train>`; `done` goes back to `open`, where the integrator tests and pushes it again |
| decide | `decisions` | manual |

A train waits in `open` while any child is open: each child blocks it
(`dep add -k parent` adds that edge too), and routes only send ready beads.
Where `new` is a bead's way back to its builders, `open` is a train's: the
fix is a new child, which blocks the train until it lands.

A train lands one of two ways from `approved`. Locally, the default (no
`YARDR_PR`, `approved` routed to `yardr-refinery`): merge-local
fast-forwards main and advances the train straight to `merged` by the bare
edge, which no outcome offers, so an agent reporting `done` in `approved`
always means the PR path. Through a pull request, experimental and off
unless `YARDR_PR=1` is in the cmd of integrate-train, pr-train and pr-merge:
pr-train pushes the reviewed branch and updates the PR, reporting `done` to
`in-pr`; a human there reports `done` to `land`, and pr-merge merges the PR
with a rebase (a squash where its group sets `YARDR_LAND=squash`) and reports
`done` to `merged`. Without the switch pr-train
and pr-merge hold the train with a note instead, so nothing reports `done`
in `approved` and `in-pr` is not reached. The details are
in [line.md](line.md#trains).

`in-pr` is the first stage with an ask template (above): a check, "Is the
PR merged?", whose Done reports `done`, moving the train to `land`. Put aside
is the not-yet, and reporting by hand takes the ask back.

How beads actually move through these stages is in [line.md](line.md).
