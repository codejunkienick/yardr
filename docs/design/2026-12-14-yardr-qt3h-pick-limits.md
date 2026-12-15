# A pick that is good once, or until a time, is recorded on the ask

Design yardr-qt3h, proposed 2026-12-14. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

## 1. The question

mckean picks "1" on a card, and the yes is good for one act or for one day. An *ask* is a question the yard puts to a person as a card, and a *pick* is the number of the option the person chooses. On 12 December 2026 there were picks for a Play internal build (ask 40043, "12 Dec only") and for TestFlight uploads (ask 40100, used for build 129, and ask 40208, used for build 130). The yard records "picked 1" and nothing else. That the pick is spent, or dies at midnight, is a sentence in the *handoff* of the yardmaster, the agent that works for the *operator*, who runs the yard. A handoff is the note a session leaves for the one that takes over from it. A later session that misreads it uploads on an old yes, and nothing refuses it. The bead asks where the reach of a pick lives, what marks it used, and whether an expired pick shows to the person at all. Below, *the asker* is whoever put the card, here the yardmaster, and *the person* is whoever answers it. The yardmaster leans to the smallest form first, since it removes the handoff prose and costs one field and one command, and to a form that refuses later, for calls to outside services that change something.

## 2. What exists today

### 2.1 Asks and answers

An ask is a note on a *bead*, the yard's unit of work. It is `Ask` in `internal/store/asks.go`, holding a question, context and options. Each option (`AskOption`) is a label and a consequence, and the yard adds "You decide" as a last option. An answer is a second note (`Answer`, same file) holding the pick. An ask with options takes no answer in words alone, and once answered it takes only a newer pick, which replaces the old one (`answerable`).

The asker's own later write on an ask is `yardr bead ask --take-back <bead> <ask> -` (`internal/cli/bead_ask_takeback.go`). It is stored as an answer with `TakeBack` set, and it is refused once the ask is answered. Nothing records that the asker acted on an answer.

A *crew member* is a named agent, such as the yardmaster, whose sessions follow one another. *Prime* is the briefing each of those sessions starts with. Its "## Open asks: N waiting" section (`internal/cli/crew.go`) comes from `WriterAsks` (`internal/store/decisions.go`), which returns open and put-aside asks only. `yardr bead list --asked-by <name>` uses the same read. So an ask leaves the asker's lists the moment it is answered, whatever the answer was a yes to. On the person's side it moves to their decided asks.

The only permission the yard holds here is a lasting one. The yardmaster may make the `google-play` calls on any day (`yardr source show google-play`). That it should upload only on a pick for that day or build is a line in its own written procedure.

### 2.2 What already bounds a yes

Four things in the yard bound a yes today.

- **A run card** asks the person to approve one command, and approving has the yard run it once. The general card (for a yardr command with no card of its own) and the shell card (for one line of `/bin/sh`) are good for an hour (`generalTTL` in `internal/store/runask_general.go`). The card says until when, a late approval is refused, and a timed pass takes the stale card back (`ExpireGeneralCards`).
- **A call to Google through the hosting service's sign-in**, made by an agent, is refused until a person approves a card of those exact words. The approval writes an allowance that one retry spends within 30 minutes (`allowHostedCall` and `spendAllowance` in `internal/store/sourcecalls_hosted.go`). This yes is spent by the act and refused afterwards. It is bound to one exact call by one agent, and no other calls work this way.
- **A default** (`--default` with `--by`) has a time, but it is when the yard picks for a person who has not answered, not when an answer stops holding.
- **A memory with `--expires`** (`yardr remember`), a lasting note that prime lists, is closed at its date. The asker could write the yes there, but it counts nothing, it is not tied to the pick, and nothing shows it on the person's card. It is the handoff sentence in another place.

A run card is the right answer when the act is one command the yard can run at the approval. It does not cover these cases. A Play internal upload is five `google-play` calls (open, track, upload, rollout, commit). A day's builds are not known when the card is put. `scripts/testflight` uploads the iOS build of footplate, the family of apps a person can answer cards in. It is a script in that app's repository, not a yardr command. A shell card could run it only if the operator has turned shell cards on and it finishes in two minutes (`internal/server/carry_general.go`), and only at the moment of approval.

### 2.3 Room in the code

At 1961e5858, `internal/store` holds 105,725 lines of its ceiling of 105,725 (`sh .yardr/test sizes`), so every line this adds needs a raise from the week's allowance (`docs/contracts/core.md`). `internal/store/asks.go`, `internal/store/crew.go`, `internal/cli/crew.go` and `internal/cli/beads.go` are each at their own ceiling, so a change to one has to move code out of it in the same commit.

## 3. The proposal

The smallest form is a limit on an option, one command that records a use and refuses a spent or ended pick, and a list in prime of the picks still good.

### 3.1 A limit on an option

An option may carry a *limit*: how many acts a pick of it allows (`Uses`), the time until which it is good (`Until`), or both. These are two new fields on `AskOption`. An option without a limit behaves as it does today. The asker sets limits when it puts the card:

```
yardr bead ask footplate-android-ab12 - --uses 1=1 --until 2=23:59 <<'ASK'
Q: Put footplate-android builds on Play's internal track?
C: Build 235 is verified and ready, and two more changes may land today.
C: Testers on the internal track get whatever is rolled out.
O: This build: build 235 goes to internal testers
O: Any build today: each build landed today goes to internal testers
O: Not today: nothing is uploaded
ASK
```

`--uses <option>=<count>` and `--until <option>=<time>` go beside `-`, once per option at most, as `--option-file` does. The time is read as `--by` reads one: a span from now (`4h`, `1d`), a clock time such as `23:59` (tomorrow if it has passed), or RFC 3339, at most 30 days ahead.

The yard writes the limit into the option's consequence, much as it adds "You decide" itself:

```
1. This build: build 235 goes to internal testers (good once)
2. Any build today: each build landed today goes to internal testers (good until Sat 12 Dec 23:59)
3. Not today: nothing is uploaded
4. You decide: leave it to yardmaster
```

The card data that apps read already carries the consequence (`internal/cards`), and the web view and the MCP tools draw it, so nothing new has to be drawn. I did not read the phone and desktop apps.

The limit belongs to the option and not to the whole ask, so that "Not today" carries no yes at all, and so that the person can choose how far the yes goes.

The yard refuses the ask, and stores nothing, when:

- a count is under 1;
- a time has passed, or is more than 30 days ahead;
- the option number is not on the card;
- either flag comes with `--several` or `--move`;
- `--default` names an option with a limit, since the yard never gives a limited yes by itself.

A pick of an option whose time has passed is refused and says why, as a late approval of a general card is. A stage that asks where a bead goes next can fold a waiting question into its own card (`handQuestion`). It leaves an ask with a limit alone, as it leaves one with files.

### 3.2 Recording a use

A *use* is one act the asker does on a pick. As proposed here, the asker records it before it acts (5.2 puts that question):

```
yardr bead ask --use <bead> <ask> <what it is for, or - for stdin>
```

Only the asker or the operator may record one, by the rule `--take-back` has. The command writes nothing and exits with an error when:

- the standing answer is not a pick of an option with a limit (the ask is open, put aside, declined or taken back, or the pick is "Not today" or "You decide");
- the option's time has passed;
- every use in its count is already recorded.

```
$ yardr bead ask --use footplate-ios-cd34 40512 "TestFlight upload of build 131"
ask 40512 · answered · to mckean · asked by yardmaster · 2h ago
  Upload build 131 to TestFlight?
  ...
    mckean picked 1 (Upload build 131) · good once · used up
    used 12 Dec 15:40 by yardmaster: TestFlight upload of build 131

$ yardr bead ask --use footplate-ios-cd34 40512 "TestFlight upload of build 132"
yardr: ask 40512 was good once and is used up (yardmaster, 12 Dec 15:40: TestFlight upload of build 131). Ask again
```

A refusal exits non-zero, so a script can hold itself to it: `yardr bead ask --use ... && scripts/testflight`.

Only the uses recorded since the person last changed their pick are counted. A pick that repeats the standing one, such as a tap sent twice, changes nothing, so a spent yes is not renewed by accident. A new yes is a new card. A person takes a yes back by picking an option without a limit, such as "Not today". If an act fails, the asker tries the same act again and records nothing more.

A use is stored as an answer note on the ask, `Answer{Ask: 40512, Used: "TestFlight upload of build 131"}`, the way a take-back is already the asker's own record on its ask. It changes nothing else. The ask stays answered with the same pick, nothing reaches the person's queue or phone, and no put-aside card comes back. `AddAnswer` refuses a caller that sends `Used`, as it refuses `TakeBack`.

### 3.3 What prime shows

"## Open asks" stays as it is, the list of what is waiting. A new section after it lists each answered ask whose pick is still good, one line each, with what is left:

```
## Picks still good: 2 (before you act on one: yardr bead ask --use <bead> <ask> "<what>")

footplate-android-ab12 ask 40503 · mckean picked 2 (Any build today) · until Sat 12 Dec 23:59 · Put footplate-android builds on Play's internal track? · 3h ago
footplate-ios-cd34 ask 40512 · mckean picked 1 (Upload build 131) · 1 use left · Upload build 131 to TestFlight? · 2h ago
```

`yardr bead list --asked-by <name>` prints the same lines. A pick leaves the list by itself when its last use is recorded or its time passes, so there is nothing to clear and nothing for a handoff to repeat. One with a count and no time stays until it is used up (5.4 puts that question). The read behind the list already loads every bead's notes, so keeping these asks adds no reads.

### 3.4 What the person sees afterwards

As proposed, nothing new (5.3 asks whether there should be more). The ask sits among their decided asks as "picked 1", and its bead's page shows "good once · used up" or "ended", with a line for each use. It never returns to their queue.

### 3.5 What this does not stop

It guards against a later session forgetting, not against an agent that means to get round it. An upload that records no use is not stopped. The yard can refuse the act itself only for its own commands. 3.6 gives that form, and 5.1 asks whether to build it.

### 3.6 The form that refuses at the act

For comparison: `yardr call <source> <call> ... --ask <bead>:<ask>` would cite the pick, as `--for` with `--mail` cites a message today (`internal/cli/delegation.go`). The yard would record a use before it sends the call, and would not send one on a spent or ended pick. A caller that leaves `--ask` out is not refused. To refuse that caller too, a *grant* (the record that lets a crew member make a call) would have to demand a pick with a use left. That changes grants and their cards, and needs a rule for an act made of many calls, such as which of the five Play calls spends the use. It never reaches `scripts/testflight`. The hosted-Google allowance in 2.2 is the shape it would copy.

## 4. Left out

- **One limit for the whole ask.** A "no" would carry it, and prime would list the no as a yes.
- **Limits with `--several` or `--move`.** With several picks there is no obvious option for a count to cover, and a move carries itself out, so nothing is left to use.
- **Taking back an unanswered card once its times have passed**, as the yard takes back a general card. The late pick is refused instead, and the asker can take the card back.
- **A yes that starts later**, such as "12 Dec only" asked on the 11th. Only an end is kept.
- **A use recorded by someone else**, such as a builder acting on the yardmaster's card. The asker records it.
- **Giving a use back after a failed act.** The same act needs no second use, and anything else needs a new card.
- **Counting across yards.** A peer yard's copy of the ask shows the limit, in the consequence. The uses stay on the asking yard.
- **Limits on run cards.** The yard already runs their command once.
- **A public API call.** A script records a use with the command, so `docs/api.md` does not list a new call.

## 5. Open questions

### 5.1 Which form comes first?

- (a) The record alone: limits on options, `--use`, the list in prime. It covers every act, yardr command or not, for about 200 lines of `internal/store`. The asker has to record the use and heed a refusal.
- (b) The record, plus `--ask` on `yardr call`. A cited call on a spent pick is not sent, which (a) cannot do. It is some tens of lines more, covers yardr calls only, and a caller that leaves `--ask` out is not refused.
- (c) The record, plus grants that demand a pick with a use left. The yard refuses the call itself, cited or not. It costs a change to grants and their cards and a rule for acts of many calls, and it still does not reach a script.

I would take (a), and come back to (c) if a spent yes is ever acted on all the same.

### 5.2 Is a use recorded before the act or after it?

- (a) Before. A spent or ended yes is refused before anything happens. If the act then fails, the use is gone, though the same act may be tried again.
- (b) After, as the bead sketches. Only acts that happened are counted. Nothing is refused in time, since the act is done when the yard hears of it, so the command would have to record and warn rather than refuse. A session that dies between the act and the record leaves the yes looking unused, which is the failure this bead is about.

I would take (a).

### 5.3 What does the person see of a pick that is spent or ended?

- (a) Nothing new (3.4). To learn whether the act happened, they open the bead's page.
- (b) The uses and the end are also in the card data, so footplate draws them beside the pick. It costs new fields and a build of each app.
- (c) The yard tells them when a yes ends unused. It costs a timed pass in the daemon, whose package is at its ceiling too, and a message about something that did not happen, which the asker can send itself.

I would take (a).

### 5.4 Does an unused yes with a count and no end time ever end?

- (a) No. It stays in the list, with its age, until it is used up. The asker retires one by recording a use that says it is not needed. A yes weeks old can still be used, in plain sight.
- (b) Every count gets an end, seven days unless the card says otherwise. A number nobody chose then ends a yes the person gave.
- (c) It ends when its bead closes. A yes asked on the bead that lands a change would be dead by the time of an upload made after the merge.

I would take (a).

## 6. The beads it would become

In landing order, taking (a) on each question in section 5. A different answer to 5.2 would turn the refusals of 6.2 into warnings. The line counts are estimates for `internal/store`, which has no room, so each bead needs that raise granted.

### 6.1 Put a limit on an option and show it on the card

**Goal.** `yardr bead ask --uses <n>=<count>` and `--until <n>=<time>` store the limit on the option and write it into the consequence. The refusals in 3.1 hold, and a pick of an ended option is refused. About 60 lines.

**Where to look.** `internal/store/asks.go` (`AskOption`, `newAsk`, `answerable`; at its ceiling), `askfiles.go` (`askShape`), `askmoves.go` (`handQuestion`), `internal/cli/bead_ask.go`, `bead_askdefault.go` (how `--by` reads a time), `docs/flows.md` (Ask).

**Done when.** A card filed with either flag shows the limit in `yardr bead show` and on the web card. Each refusal in 3.1 has a test, and so does a stage's card leaving such an ask standing. An ask without the flags is unchanged, and `docs/flows.md` says what the flags do.

Depends on nothing.

### 6.2 Record a use and refuse a spent or ended pick

**Goal.** `yardr bead ask --use`, `Answer.Used`, and the lines on the ask that show what is left and each use. About 110 lines of store and 10 of `internal/rpc`.

**Where to look.** `internal/cli/bead_ask_takeback.go` (the shape to copy), `internal/store/asks.go` (`ResolveAsks`, `answerShape`, `laterBack`), `askseveral.go` (`previousPicks`), `yardrsource.go` (`answerSentence`), `footplate.go` (the push when an asker writes after a put-aside), `api.go`, then `go generate ./internal/rpc` and `internal/rpc/access.go`.

**Done when.** Tests show a use, then a refusal once the pick is spent and once it has ended. A repeated pick changes no count and a different pick starts its own. A caller that is neither the asker nor the operator is refused. A use leaves the ask answered, reaches no queue and brings back no put-aside card. `docs/flows.md` describes the command.

Depends on 6.1.

### 6.3 List the picks still good in prime

**Goal.** The section in 3.3 in the crew prime, and the same lines in `bead list --asked-by`. About 35 lines of store.

**Where to look.** `internal/store/decisions.go` (`WriterAsks`; 14 lines under 1000), `internal/store/crew.go` (`CrewPrime`; at its ceiling), `internal/cli/crew.go` ("## Open asks"; at its ceiling, so move that block into a new file with the new section), `internal/cli/beads.go` (`writerAskLine`; at its ceiling), `docs/crew.md`.

**Done when.** A prime after a limited pick lists it with what is left, the line goes after the last use or at its end time, and "Open asks" is unchanged. `docs/crew.md` says when to record a use (as 5.2 is decided) and that a handoff need not repeat picks.

Depends on 6.2.

If 5.1 goes to (c), a fourth bead for grants is shaped then.
