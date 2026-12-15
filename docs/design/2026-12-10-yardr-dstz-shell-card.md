# A card that runs one shell command, as an option the operator turns on

Design yardr-dstz, proposed 2026-12-10. A proposal as it was decided on, not a description of what the code does today; the decision is on the bead.

**In short.** A card today runs a yardr command and nothing else. The general card, which carries any yardr command that no specific card fits, accepts the words of a program such as `git`, shows them as `yardr git ...`, and fails when the server runs them, because the server starts the yard's own binary and that binary has no `git` command (2.6, trials 1 and 2). This design gives the general card a second form, the shell card, that carries a directory and one line for `/bin/sh`. The yardmaster files it for the operator as it files a general card. The card shows `cd <directory> && <line>` whole and says in its own words that the yard has not checked it, that nothing shows what a program it starts will do, and that it runs as the user the yard runs as. The operator approves it from footplate through the edge, or on the hosted web after a fresh sign-in, as any strong card is approved. The server runs the line with no stdin and a short environment, stops it after two minutes, and writes the exit status, the first 8 KiB of what it printed and the last 2 KiB of its stderr on the card's result, where the operator and the yardmaster that asked read them.

**The option.** It is off until the operator turns it on, in a setting called `shell_cards` that no card can carry. A person with no terminal turns it on in footplate or on the hosted web, then allows each command on its card. The switch shows the app's own sentence and never a word an agent wrote, and the yard accepts the change only from a paired device of an operator or from the hosted web after a fresh sign-in, never from a pane (3.6). A hosted yard starts with it off, as every yard does.

**What it cannot do.** The general card refuses at filing what settles another ask and what acts on a credential it does not show. A shell line can run `yardr` as the user, so none of that can be refused for it, and the card says so on its face (3.7). It also lets a person's yes run what a builder's harness refused, and says that too (3.8). Beads 1 and 2 add about 100 lines to `internal/store` and 12 to `internal/rpc`, both at their ceilings, and about 90 to `internal/server`, which has room for them. Section 6 counts each bead. The bead's seven questions are answered in 3.2 to 3.8, one a section in order. Section 5 holds seven open questions that are mckean's, and the text says "open question" where it means one of them.

**Decided on the bead.** mckean wrote on 10 December 2026 (mails 336157 and 336175): "I've continuously made it clear that yardr needs to work for people without cli access", and then "design it, it could be an option." By mail 336182, passed on in note 39472: "like via footplate, to enable and allow it." So the option is turned on in footplate and on the web with no terminal line, and each command is allowed there too (3.5 and 3.6). Three earlier decisions stand. One general card carries any yardr command, and per-command cards were called over-engineered (yardr-066m, ask 24638). Run cards become the plain command as typed (yardr-8dbf, ask 35426). And the machine is the operator's: a card that shows a command and takes their yes is the whole safeguard, with no extra limits, signing or security-question framing on what an operator runs on their own machine. Every limit below shows the command whole, bounds the run or keeps a secret from someone else. None keeps the operator from running what a line can say: a line past the length a card can show whole goes in a file, and the line runs the file.

**Words used below.** A *card* is an ask a person answers, and a *run ask* is a card whose approval has the yard run something (docs/glossary.md). The *general card* is the run ask that carries any yardr command no specific card fits. The *shell card* is this design's second form of it. The *operator* is the person who runs the yard. The *yardmaster* is the crew member that works for the operator. A *builder* is an agent that works one bead in its own worktree. A *harness* is the program that runs an agent, such as Claude Code, and has permission checks of its own. *Footplate* is the family of apps, desktop, Android and iOS, in which a person answers cards. A *device* is one such app, paired to a user by a token. The *edge* is the service a yard's server keeps a link to, so that a phone reaches a yard with no port of its own. A *hosted yard* is one the hosting service made and runs. A card is *strong* when its approval widens what the yard does, as one that runs code does, and a device approves one by saying that its person saw the weight (`weighed`). The *carrying out* is what the server does after an approval is recorded: it claims a record and runs the command, one at a time. The *core* is the part of yardr whose size is capped by a ceiling for each package, and the *allowance* is the 1,000 core lines a week that the yardmaster may grant as raises (docs/contracts/core.md). A *switch* is a setting that turns an option on.

## 1. The question

mckean: "I've continuously made it clear that yardr needs to work for people without cli access." The case that raised it was a builder whose worktree needed `git -C <worktree> stash push ...`. The operator of that yard has a phone and no terminal. A general card for the command was accepted and showed `yardr git ...`, which is no command. The builder set the files aside in its own session instead (yardr-dqx4), so that case needed no card. The general need stands, and the open question is ask 39467, "Should a card be able to run a shell command, not only a yardr command?", which mckean answered with "design it, it could be an option." This document shows how a person with no terminal approves, from footplate or the web, a card that runs one command that is not a yardr command on the yard's machine, and reads what it printed, and how the operator turns that on.

## 2. What exists today

### 2.1 The general card

The general card is a run ask whose approval has the yard run any yardr command that no row of the list fits (`internal/store/runask_general.go`, `internal/server/carry_general.go`, `internal/cli/generalcard.go`, `--run-word` in `internal/cli/bead_ask.go`, the row of the general card in `docs/users.md`, `docs/chat.md` under "Questions for you"). The writer sends the command as verbatim words in `AskRun.General`, one `--run-word` a word or one `G:` line on stdin. The store files it only for an asker that is the yardmaster (`yardmasterIn`), for an operator, from no bead's agent pane, and while `general_cards` is not false. It refuses a command that has a specific card, and a never-list (`generalNever`): answering another ask, `upgrade`, `watch`, the commands that stop the server, `reply`, `react`, `inbox`, `user key`, mail with a thread or a file, `call --as`, a setting no card may set, a source's `env_file` and `mint_command`. It refuses `--actor` and `--home`, a control character, a lone `-` and a relative file word. It keeps nothing the writer sent beside the words.

The card says what `generalDoes` writes: the yard has not checked it, no way back is shown, it is good until a time one hour away (`generalTTL`), what it prints is told to the asker, and then the words, one a line with their lengths. It always weighs `code`, so it is strong. Approving records the answer as carried out later (`runGeneral` returns `CarryPending`) and leaves a carrying record with `General` set (`recordCarry`). The server's one carrying-out loop then runs the yard's own binary as `yardr --home <home> --actor <approver> <words>` from the yard's home, with the server's environment less `YARDR_SESSION`, `YARDR_BEAD`, `YARDR_ACTOR`, `YARDR_HOME` and `YARDR_CREW`, stdin closed, a two-minute limit and a 64 KiB cap on stdout (`carryGeneral`). A record that a dead boot had claimed is failed and never retaken (`ResumeCarry`), so a command runs at most once.

The setting is on unless the operator turns it off, and only a terminal turns it off, because a setting no card may carry is `Alone` (`settingAsk`). The store cannot tell a yardr command from a program, because the table of commands is in `internal/cli`, which the core may not import. So an unknown first word is filed and fails at the carrying out, which is how `git` got as far as it did.

The general card is already a shell line, by a longer road. `group add` and `group set <name> cmd=` carry the command of an exec group on their own cards, and the general card carries what they do not (yardr-066m, note 24661; docs/users.md, rows for `group add` and `group set`). The yardmaster said so when it asked mckean about the card (ask 24638): "A group's command is shell that later runs as you, so 'any yardr command' means 'any command on this machine', one tap away." The shell card removes the detour. It does not add a power the operator's yard lacks.

### 2.2 What else runs a program from a card

Two things run a program on a card, and neither is this.

- **A pack's install** (`pack install <name>`, `internal/store/runask_packinstall.go`, and a connector's `needs` with an `install` in `internal/source/declaration.go`). Its card shows each missing program, the pack it is from and the install file whole with its sha256, and approving runs exactly those bytes, for up to 15 minutes. The file is the pack author's, fixed, for a program the machine lacks. No one can hand it a line of their own.
- **An exec group's command** (`internal/runner/exec.go`). The runner starts `sh -c` of the group's `cmd` for every bead a route sends to the group, in the group's `dir` or the depot, with the daemon's environment less the server's settings and the group's env file. Running one line once this way takes a group, a route and a bead, so three cards, and it leaves a group that runs the line again for the next bead.

A source's call answered by a command (`run:` in a declaration) is no card's work: the program is the declaration's and the credential is the source's.

### 2.3 What a person with no terminal can do and see

- **Approve.** A paired device approves any card from wherever it reaches the yard, down the link from the edge included, strong cards among them, with `weighed` for a weighty one (docs/users.md, "Approvals cross the edge"). The hosted web approves a weighty card for an operator after a fresh sign-in inside the gateway's window. A self-hosted yard's web view approves none and names footplate and the terminal (docs/web.md).
- **Read a card.** A device that is no operator's is told a run card as its asker typed it, except where the words are held. A general card's words are held whole, and so is what it printed (`withoutRunWords` and `store.RunHeld`, `internal/rpc/beadview.go`), so a member's device reads the question and the help line and no more.
- **Read what ran.** The answer of a carried card holds what it printed (`AskRan.Result`). Finishing a carried card rewrites that answer in place and writes no event of its own (`finishCarry`, `updateCarryAnswer`). The asker's inbox line is written at the approval, with the command, before there is any result (docs/chat.md).
- **Be told to type.** A failed carrying out ends "Finish it with <terminal command> in a terminal, or ask again" (`failWords`, `internal/server/carry.go`). docs/users.md, "Which door a command takes", says a hosted yard's people are never mailed a line to type, and this sentence is one.
- **The web view reads more than a device does.** The web view reads the store with a viewer and never goes through `withoutRunWords`. `BeadPage.Card` draws `a.Run.Command` and `Does` for whoever opens the bead, `readAsks` words each ask through `LinesMarked`, which prints the command whole and, once it ran, what it printed (`resultLines`), and `ruleSee` lets every user see every bead. Trial 5 (2.6) shows a member's page holding both the words and the result of an approved general card. docs/web.md does not say whether a member is meant to read a held card there. I filed it as yardr-16wb (bead 6).

### 2.4 Switches a person with no terminal can reach

- **A card for a few settings.** `settingSetAsk` makes `yardmaster_delegation` and `ask_defaults` and `ask_default_min` cardable by value, and the card is strong (`trust`) when it widens.
- **`TelemetrySet`.** A device call for the one switch of telemetry, for a device of an operator, never down the edge link. A hosted person uses the web view's control, which verifies the gateway's token (`internal/rpc/api.go`, `internal/web/telemetry.go`). Footplate's desktop app has a row for it (`telemetry_setting`).
- **The delegation switch.** A toggle on the web's configuration page. On a hosted yard raising it takes a fresh sign-in; on a yard that is not hosted the page names the terminal command (`raiseDelegation`, `delegationTerminal`).
- **`PutStageFile`, `CopyRepoFlows`, `PutPrompt`, `PutGroupSettings` and `PutRoute`.** Device calls that make with no card what a card would. The weighty ones take `weighed` and are refused without it. Each is the operator's in the store whoever calls, and each is served down the edge link on a hosted yard and, on any other, only when the call came sealed (docs/api.md).
- **`general_cards`.** Not on the list. Turning the general card off is a terminal line, so a person with no terminal cannot turn it off today.

### 2.5 Room in the core

From `sh .yardr/test sizes` at 12ceb451f: `internal/store` holds 104,810 lines of its 104,810, `internal/rpc` 8,117 of 8,117, and `internal/server` 5,435 of 5,910, so 475 lines of room. `internal/store/settings.go` holds 997 of its 1,000 and `internal/cli/bead_ask.go` 933 of its 1,000, and `internal/cli`, `internal/config` and `internal/source` have no package ceiling. The yardmaster grants a raise from the allowance when it shapes a bead. The design of 9 December (yardr-vdxa) counted 230 lines left that week, and I did not read what is left now, so every count below is for the yardmaster to restate against the allowance.

### 2.6 What was tried

Run on 10 December 2026, on macOS, at 12ceb451f, in scratch tests that were deleted after (nothing of them is in this branch).

1. **A general card with a program.** On a throwaway store with `general_cards` true, the yardmaster filed words `git -C /tmp/worktree stash push --include-untracked` for an operator. It was accepted. Its command read `yardr git -C /tmp/worktree stash push --include-untracked`, its description read "a yardr command no card fits, shown whole and unchecked", its first sentence read "The yard has not checked this command: approving runs it as typed, as the operator.", and its weight read `code: brings a program the yard will run`. A general card for `settings set general_cards true` was refused, "setting general_cards is the operator's alone, typed in a terminal and never proposed as a run ask".
2. **That card at the carrying out.** The built binary, under `env -i` with a throwaway home and `YARDR_GENERAL_CARD=1` as the server sets it, run as `yardr --home <h> --actor <operator> git -C /tmp stash push --include-untracked`, exited 1 with `yardr: unknown shorthand flag: 'C' in -C`. So the card fails closed, as yardr-066m said an unknown form would, and what it showed was not what could run.
3. **`config.Command`, the runner the general card uses.** An exit status 3 with `out` on stdout and `err` on stderr gave no stdout and the error `exit status 3; its stderr ended: err`. Five thousand bytes of stdout against a cap of a thousand gave no output and the error `printed more than 1000 bytes`. `cat` with no stdin returned at once. A timeout of one second on `sh -c 'sleep 60 & echo $! > f; sleep 30'` left the background sleep dead, since it stood in the same process group. A child that called `setsid` (through perl) was alive after the timeout, and I killed it by its pid.
4. **How a general card reads when narrated** (`ResolvedAsk.LinesMarked`, what `yardr prime` and `yardr bead show` print). It opens "when you approve, the yard runs this as <person>, and nothing else:" and ends with the line "anyone can take it back:" followed by nothing, since a general card has no way back. Both are wrong for a shell card and are in bead 1.
5. **What the web view draws for a member.** In `internal/web`, with its fixtures: an operator, a user with no role, and the yardmaster. A general card for `bead list <a word>` was filed to the operator, approved by them with `weighed`, claimed and completed with a result. The bead page, served as the operator and as the member, answered 200 each time with a body that held both the word and the result. `Users` showed the member's role empty and `IsOperator` false. The device API cuts both for that user (`withoutRunWords`), and the web view does not.

### 2.7 Only read

`internal/store/runask.go` (`askedRun`, `approveAsk`), `carry.go`, `weight.go`, `settings.go`, `eventtold.go`, `asks.go` (`lines`), `internal/rpc/access.go`, `userself.go`, `userclear.go`, `internal/web/delegation.go`, `telemetry.go`, `askcard.go`, `beadpage.go`, `internal/source/command.go` and `egress.go`, `internal/server/server.go` (`ServerEnv`), `internal/peer`, the card contract (`docs/contracts/card.md`), yardr-066m, yardr-8dbf, yardr-dqx4, and footplate's telemetry row and how it draws a decided card (`src/window/chrome.rs`, `src/model.rs`). **Not read:** `internal/cards` and `internal/mcp`, which also list a person's cards (bead 1 reads them for the same fields), the hosting service's edge and router, and the Android and iOS apps beyond a search for the telemetry call.

## 3. The proposal

### 3.1 What a person does and sees

Once, in footplate's settings, a switch called Shell cards, off. Its sentence is the app's own: "The yardmaster may ask you to run a shell command on this yard's machine. You see the whole command before you approve it. The yard cannot check what it does." Turning it on asks for the phone's gate, as approving a strong card does. The hosted web has the same switch on its configuration page.

Then, for each command, four steps.

1. A builder whose harness refuses a command cannot file a card, because a bead's agent pane may not (2.1). It tells the yardmaster, with the command and its worktree, in mail: `yardr mail yardmaster "yardr-ab12: my harness refused git stash in my worktree, please ask for it"`.
2. The yardmaster files the card on the builder's bead. Two new labels carry the line and the directory, `X:` and `D:`, and the flags `--run-shell` and `--run-dir` carry them without stdin.

   ```
   yardr bead ask yardr-ab12 - <<'ASK'
   Q: Set aside the uncommitted files in yardr-ab12's worktree?
   C: The builder of yardr-ab12 says its harness refused git stash here. Its stage cannot finish while the files are changed.
   C: git stash keeps them in the repository, so nothing is deleted.
   D: /home/ada/.yardr/worktrees/webapp/yardr-ab12
   X: git stash push --include-untracked -m 'yardr-ab12: stray edits'
   ASK
   ```
3. The operator sees the card in footplate. A terminal would print it like this, and the apps draw the same lines:

   ```
   ask 2990 · open · to ada · asked by yardmaster · 1m ago
     WEIGHTY · code: brings a program the yard will run: a shell line of the yard's machine, shown whole and unchecked: cd /home/ada/.yardr/worktrees/webapp/yardr-ab12 && git stash push --include-untracked -m 'yardr-ab12: stray edits'
     Set aside the uncommitted files in yardr-ab12's worktree?
     yardmaster says: The builder of yardr-ab12 says its harness refused git stash here. Its stage cannot finish while the files are changed.
     yardmaster says: git stash keeps them in the repository, so nothing is deleted.
     when you approve, the yard runs this on its machine as the user the yard runs as, and nothing else:
         cd /home/ada/.yardr/worktrees/webapp/yardr-ab12 && git stash push --include-untracked -m 'yardr-ab12: stray edits'
     what the command does: a shell line, not a yardr command, shown whole and unchecked
     the yard says: The yard has not checked this command: approving runs it as typed, as the user the yard runs as.
     the yard says: It cannot show what a program or script it starts will do. It can read every file that user reads, the yard's own among them, and it can run yardr as that user.
     the yard says: Your agent's own permission checks do not apply to it: your yes stands in their place.
     the yard says: No way back is shown: nothing here says how to undo it.
     the yard says: It stops after 2 minutes. What it prints is told to the yardmaster that asked.
     the yard says: It is good until 07:42.
     approve with: yardr bead answer yardr-ab12 2990 --approve
   ```
4. The operator approves. A moment later the card reads, for the operator and for the yardmaster that asked, and for the builder in `yardr prime`:

   ```
     ada approved, ran: cd /home/ada/.yardr/worktrees/webapp/yardr-ab12 && git stash push --include-untracked -m 'yardr-ab12: stray edits'
         exit 0
         Saved working directory and index state On yardr-ab12: yardr-ab12: stray edits
   ```

If the line fails the card reads "approved, failed" with `exit 128` or `stopped after 2m0s` first, and what it printed under it. The words say "ask again if it is still wanted" and no more: a hosted person has no terminal to finish it in.

### 3.2 One card or two (question 1)

The general card learns a mark, not a first word and not a second kind. The mark is one new field, `AskRun.Shell`, which says that the words of `General` are two: an absolute directory and one line. Everything else the general card has stays: the filing guards, the deadline, the strong weight, the carrying record, the held words, the expiry pass, the at-most-once rule. Three ways were weighed, by the lines they would add to the core.

| | first word decides | a mark on the general card | a second card with its own fields |
|---|---|---|---|
| `internal/store` | about +35 | about +70 | about +120 |
| runs the right thing | no | yes | yes |
| older build that meets it | runs a yardr command of the same name | fails: the first word is a path | fails: no words, no row |
| reads on a phone | worst: one card, two meanings | one card with its own sentences | the same |

A first word cannot decide. `mail` and `watch` are yardr commands and are also programs, and the store has no table of commands to look in. A second card with its own fields would read the same on a phone and would fail closed on an older build, which finds no row for it. The mark fails closed too, because the first of its two words is a path. An older build would run `yardr /home/ada/... 'git ...'`, and the CLI refuses that as it refused `git` in trial 2. The second card costs about 50 core lines more, in the dozen places that test `General != nil` (`runask.go`, `carry.go`, `weight.go`, `runask_proposed.go`, `runask_parse.go`, `internal/rpc/beadview.go`, `internal/server/carry.go`), so I propose the mark. The phone reads either as well as the other, because the apps draw the yard's own lines (`command`, `description`, `does`, `weight`) and need no change to show or approve a card.

**Read:** 2.1, the sites that test `General`, yardr-066m. **Tried:** trials 1 and 2. **Not tried:** a build of either form. The counts are from reading, with an error of about a third.

### 3.3 Where it runs (question 2)

- **Directory.** The asker names it, absolute and clean, and the card shows it as `cd <directory> &&` in front of the line. There is no default: a card that does not say where it runs does not file. It is a bead's worktree, a depot, or the yard's home, and the yard checks nothing more at filing, since the machine is the operator's. The server checks at the carrying out that it is still a directory and runs nothing if it is gone. It does not run the `cd`: it sets the directory and runs the line, which is what typing the `cd` first does. It also runs nothing where a typed `cd` that failed would let a `;` in the line run the next command in the wrong place.
- **The line.** `/bin/sh -c <line>`, with the directory as the process's working directory. What a person would type after the `cd` is what runs, quotes and pipes and `&&` and all. One line of at most 4,096 bytes with no control character, the limit `MaxRunDepotTest` already sets for a command a card shows whole. A longer script goes in a file the line runs, and the card says it cannot show a file's content.
- **User.** The user the yard's server runs as, which on a yard you run is you and on a hosted yard is its `yard` user. Not the yard's operator identity: there is none in a shell line.
- **Environment.** `PATH`, `HOME`, `USER`, `LOGNAME` and the proxy and CA variables, as a source's commands get them (`CommandEnvOf`), and nothing else: no `YARDR_*`, none of the server's settings. No credential of the yard is in it, since the yard keeps its credentials in files and not in the server's environment (`ServerEnv` hands the server `PATH`, `HOME`, the proxy variables and its settings). A line that wants `YARDR_HOME` writes it, and the card shows it. The files are another matter, and the card says so (3.7).
- **Stdin.** Closed.
- **Time.** Two minutes, the limit the general card has, in the one carrying-out loop, which a longer run would hold up for pack applies and setups (question 3 of section 5). At the limit the process group is killed, again 50 ms later, and its pipes given up after a second (`config.Command`).
- **What outlives it.** A process in the line's group dies with it. A process that made its own session, with `setsid` or a launcher that does, does not (trial 3), and the card says that a line cannot be stopped from leaving something running.

**Read:** `internal/config/command.go`, `internal/runner/exec.go`, `internal/source/command.go`, `internal/server/server.go`. **Tried:** trial 3, on macOS. **Not tried:** the hosted image, which has `sh`, `git` and `curl` (yardr-vdxa, 2.2) and which I did not run a line in; the `PATH` of a server a service manager started, which can lack the directories of a package manager's programs; and whether the system asks a person at the machine before a server it started reads a protected folder, which no one is there to answer.

### 3.4 What the card shows and what comes back (question 3)

**Shown.** Section 3.1 has the card. The command is the yard's own rendering of what runs: `cd <directory> && <line>`, never cut, in its own block. The numbered words of a general card are dropped for this form, since a long line cut to its first and last 64 characters, as `generalWordShown` does, would hide the part that matters. The card says plainly that nothing shows what a script it calls does, and that it runs as the user and can read every file that user can, the yard's credentials and its store among them.

**Comes back.** The result text is the exit status on a first line, then what it printed on stdout (the first 8,192 bytes, a cut marked with its length), then the word `stderr:` and the last 2,048 bytes of stderr where there is any. An exit status 0 reads "approved, ran" and any other ending reads "approved, failed" (a non-zero status, `stopped after 2m0s`, a directory that is gone, a program that did not start). It is the answer's `Result`, as every carried card's is, and not a note on the bead. A note is read by every reader of the bead and a held card's result is held from a member's device, so the result is the better place. `config.Command` cannot give this: it drops stdout when the status is not zero and drops all of it when it passes the cap (trial 3). Bead 1 adds a `Run` beside `OutputWithStderr`, which returns both streams and the status whatever the ending. The failure words of the general card end "in a terminal", and the shell card's do not.

**Who reads it.** The operator, on any device, in the terminal and on the hosted web. The yardmaster that asked, and any agent that reads the bead through the socket, since the socket reads the whole card as it always has. The builder, in `yardr prime` on its bead. A member's device reads nothing, because the words are held (2.3). A member's web view reads all of it today, as trial 5 shows, and that is yardr-16wb (bead 6) and question 1 of section 5. No event carries it (`finishCarry` writes none of its own), and the event sentence of the approval is held with the card. The card says that what it prints is told to the yardmaster that asked, and so reaches the model that runs the yardmaster, because output can hold a secret and the operator is the one who knows what the line will print.

**Read:** 2.3, `internal/store/carry.go`, `asks.go`, `askran.go`, `internal/rpc/beadview.go`. **Tried:** trial 3 for the runner, trial 4 for the narration. **Not tried:** how footplate draws ten kilobytes of result, whether the yardmaster reads the card before the result is written (its inbox line is written at the approval, and the carrying loop wakes on that same event, so a quick line should end first, but I did not time it), and whether a general card's result crosses a link to another yard, which yardr-066m asked its builder to pin and I did not look for.

### 3.5 Who proposes and who approves (question 4)

- **Propose.** Only the yardmaster files one, only for an operator, as for the general card. A builder asks the yardmaster by mail and names its worktree, and the card goes on the builder's bead, so the card names the bead and the builder reads the result in its own `prime`. Whether a builder may file for itself is question 2 of section 5.
- **Approve.** A paired device of an operator through the edge, with `weighed`, and the hosted web after a fresh sign-in. Nothing new: it is a strong card (2.3). A member approves no strong card of someone else's.
- **A hosted yard.** The same, in the yard's container as its `yard` user, on a volume the hosting service backs and can read, as it can read every credential the yard holds (yardr-vdxa, 3.8). A builder's harness can already run `sh` in that container, subject to its checks, so the card adds a door and no capability the container lacks. Whether the hosting service's edge carries the switch's call is its decision and its code, which is not in this repository.

**Read:** `internal/store/runask_general.go`, docs/users.md and docs/web.md as in 2.3, yardr-vdxa 2.2 and 3.8. **Tried:** nothing, since nothing here is built. **Not tried:** a member's footplate, a real hosted yard, the hosting service's edge.

### 3.6 The option (question 5)

A setting, `shell_cards`, true or false, unset reading as off, that `settingAsk` classes `Alone` as it does every new setting. So no run ask and no general card can set it: `generalNever` already refuses `settings set` of an `Alone` key (trial 1 shows the refusal). The yardmaster's delegation covers a list of yardr commands and a shell line is no row of it, so no delegated run sets it either.

A person with no terminal turns it on by two doors and turns it off by the same two.

- **A device call, `SetSwitch(key, on, actor, weighed)`**, modelled on `TelemetrySet` and served like `PutStageFile`: the listener takes it for a device of an operator and for no one else, down the edge link on a hosted yard and, on any other yard, only when the call came sealed, and never from the router's peer. It names a key from a short list, which holds `shell_cards`. Turning it on takes `weighed` and is refused without it before anything is written. Turning it off takes none, as a narrowing weighs nothing. The store writes the setting as the device's user through the gate every setting has, which the operator alone passes. The device's `Settings` read tells a device of an operator the value of `shell_cards`, so the app can draw the switch where it stands. Footplate gets a row, as its desktop app has for telemetry, and so do the Android and iOS apps (bead 4).
- **The hosted web's control**, modelled on the delegation switch: a row on the configuration page whose change takes a fresh sign-in. A yard that is not hosted names footplate and the terminal command, as the delegation switch does.

**Told apart from an agent.** `general_cards` never rides a card, and I read the reason as this: a card carries words an agent wrote, and a card that turned on the power to run more cards would let one agent that has been talked into it ask for both, one after the other. A switch carries no such words. The app draws its own sentence, and the person turns it on in their own settings before any agent has asked for anything. An agent has no device token, and the new call is a class the socket refuses a pane (`rpc.Access`, `Operator`), whoever the pane names, because a pane's author comes from its process tree and not from what it says (`paneAuthor`). An agent whose shell line the operator already approved could run `yardr settings set shell_cards true`, as any program on the machine can, and the card says it can run yardr as the user. That is the machine being the operator's (3.7).

**Hosted default.** Off, as on every yard. The hosting service does not set it, and the person turns it on in the app after reading its sentence.

**Off again.** Turning it off stops filing and, at approval, refuses any card still open: "shell cards are off: nothing ran". So the switch is the person's way to stop a card they no longer trust.

**What it costs.** A stolen phone that is paired and unlocked can turn the switch on and approve a card, as it can approve any strong card today, and the same `yardr user device rm` ends it (docs/users.md, "Strong cards").

**Read:** 2.4, `internal/store/settings.go`, `delegation.go`, `internal/rpc/access.go`, `userself.go`, `userclear.go`, docs/api.md on `TelemetrySet` and `PutStageFile`, footplate's telemetry row. **Tried:** the refusal of a card for an `Alone` setting (trial 1). **Not tried:** a real phone's gate, the hosted web page, any app's row.

### 3.7 What it must never carry (question 6)

The general card refuses at filing what settles another ask and what acts on a credential the card does not show (2.1). Those checks read the words of a yardr command. A shell line is read by a shell, and a check on its text is beaten by `$(echo yar)dr`, a script or an alias. So they do not hold for a shell line, and the card does not pretend they do. Its words say that the line can run yardr as the user, as a person at a terminal can, and that the yard cannot stop it or check for it.

What holds by construction, not by reading the line:

- **No delegated run.** The yardmaster cannot run a shell line on the operator's mail. A card is the only door.
- **No follow-on.** The writer's `follows` is dropped, as the general card drops everything beside its words, so one approval is one line.
- **No switch.** `shell_cards` and `general_cards` change only by the operator's own acts (3.6).
- **One approval, one run, an hour.** The record is at most once and the card expires in an hour (2.1).
- **No input.** Stdin is closed, so a line cannot wait for the person.
- **No secret by design.** The yardmaster's role says never to put a credential in a line, because the line is stored in the ask and printed on the card. The yard cannot check that either.

I did not try whether a program started this way can approve a weighty card, since the terminal's gate asks for the ask's number on stdin, which is closed here, and I did not look for a flag that skips it. A mark on the carrying out's process tree, so that the store refuses the never-list's calls from it, is question 7 of section 5. It would stop a mistake and not a line that leaves the tree, as trial 3 shows a child can, and docs/chat.md already says of the pane check that it "stops an agent that calls the yard as it was given to, not one that sets out to escape."

**Read:** `generalNever`, docs/chat.md, `internal/peer`, `internal/store/caller.go`. **Tried:** trials 1 and 3. **Not tried:** the approval from a closed stdin, and whether a child that leaves a card's tree reaches the store as a person.

### 3.8 The harness's checks (question 7)

A harness has permission checks of its own. Claude Code's auto mode, which a yard's agents start in (`harnesses/claude.yaml`, the unattended flags), refused `git checkout -- <files>` in a yard worktree (yardr-dqx4). Its other presets ask or skip every check (docs/groups.md). A shell card lets a person's yes run what the harness would not, by design: the card is the permission prompt the harness would have asked, moved to the operator's phone. So the card says it, in the yard's words and always: "Your agent's own permission checks do not apply to it: your yes stands in their place."

The card names two things from the yard's own records. The asker is the yardmaster, and the card is on a bead, whose title the card's page shows. The asker's own words, which the yard marks "<asker> says:", carry why the builder could not run it, and a shell card needs at least one context line, as every card does. Whether the harness really refused cannot be checked: the yard reads a harness's pane for its dialogs and errors (`dialogs` in `harnesses/claude.yaml` holds only the auto-mode setup offer) and nothing in it reads a refused tool call. So the card shows the asker's claim as the asker's claim.

**Read:** `harnesses/claude.yaml`, docs/groups.md, yardr-dqx4, `lines` in `asks.go`. **Tried:** nothing. **Not tried:** Claude Code's auto mode against `git checkout --` in a yard worktree. yardr-dqx4 ran `git stash` under auto mode in a throwaway repository and says it is "not proven inside a yard worktree".

### 3.9 What does not change

Every other card, every row, the general card's own rules and its setting stay as they are. The ask and its card gain one field, which an older build ignores (docs/contracts/card.md, "Stored data"), and a carrying record gains one mark. Footplate, Android and iOS draw the card from the yard's lines and approve it with `ApproveAsk(bead, ask)`, so they need no build to show or approve a shell card. They need a row to turn the switch on and off (bead 4).

## 4. Left out

- **A terminal in footplate or on the web**, and **commands on another machine than the yard's.** The bead leaves both out.
- **A card for each need,** as ask 39467's second option had it: put a worktree back, and the next. mckean called per-command cards over-engineered (yardr-066m), and the need is general.
- **Words with no shell.** A line of words run as `git`, `-C`, ... one a line would show exactly what is exec'd and nothing of a shell's reading. A pipe or `&&` needs `sh -c` anyway, a phone reads a line better than seven words, and the person who types a line in a terminal reads it the same way.
- **A second card with its own fields.** About 50 core lines more than the mark, and it fails closed on an older build outright. Kept as the alternative (3.2).
- **A guard on the process tree of a carrying out.** Open question 7.
- **A way back, a dry run, or the hash of a script the line names.** The card says no way back is shown and that it cannot show a script. Binding a file by its hash was left out of the general card for the same reason (yardr-066m).
- **A longer or detached run.** Open question 3, and bead 7.
- **A shell line for a member.** A command is the operator's to approve.
- **A distinct look and a second step on approve** in the apps (mckean's wish of 13 November for the general card, yardr-066m note 24647). Open question 6.
- **The hosting service's side.** Whether its edge carries `SetSwitch`, and any policy of its own on what runs in a box, are its design and are not in this folder.
- **Output kept in a file or on a note.** The result stays the answer's own.

## 5. Open questions

**1. Who reads what the command printed?**
(a) The operator, the yardmaster that asked, any agent that reads the bead, and, until the filed bead lands, a member's web view. A member's device reads nothing. This is the general card's reach today. (b) The same, after yardr-16wb holds a held card's words and result from a member's web view as the device API does, so the readers are the operator, the agents and the operator's own views. (c) The operator and the asker only. That needs every reader of the store (`Bead`, `UserAsks`, `prime`, the web, the events) to cut a held result by who asks, about 60 core lines I have not designed, and the asker is an agent that can pass it on.
I would take (b). *Costs:* (a) leaves a secret in a line's output readable by a member of a team yard. (b) costs the filed bead, about 80 lines of `internal/web`, and no core line. (c) is the only one that keeps it from the other agents, who run as the same user and can run the same line themselves if their harness lets them.

**2. May a builder file the card for its own worktree, or only the yardmaster?**
(a) Only the yardmaster, as for the general card, and a builder asks by mail. (b) A builder files for the bead it works.
I would take (a). *Costs:* (a) puts one more agent and one more mail between the builder and the phone. The yardmaster can relay a builder's words verbatim, so this is friction more than a check. (b) removes one refusal (`askedGeneral`'s pane check). A builder reads strangers' text, so it is the agent most likely to be talked into proposing something, and its proposal would then reach the operator's phone without the yardmaster reading it first.

**3. How long may a line run?**
(a) Two minutes, in the one carrying-out loop. (b) The asker names up to 15 minutes, and the loop holds for that long. (c) Detached, with the result written on the card when it ends (bead 7).
I would take (a) for the first version. *Costs:* (a) cannot run a build or an install, which a pack's install card does for a program a connector needs. (b) holds up pack applies, setups and `up` for that long. (c) needs a program to write the result, so a command of yardr's own, about 90 lines of `internal/server` and 55 of `internal/cli` and `internal/config`, and I have not designed it.

**4. Does the switch also carry `general_cards`?**
(a) No: `general_cards` stays a terminal setting, on by default. (b) Yes: one more key in the list `SetSwitch` accepts, so a person with no terminal can turn the general card off and on.
I would take (b). *Costs:* one list entry, a row in each app and a line of docs. A stolen unlocked phone could turn the general card back on, and it can approve any card anyway. Without it the plain door can be shut and the longer road of 2.1 cannot.

**5. May beads 1 and 2 draw their core lines from the allowance?**
They need about 100 lines in `internal/store` and 12 in `internal/rpc`, both at their ceilings. (a) The yardmaster grants them from the week's allowance when it shapes the beads. (b) They wait for lines to leave the store. Part 3 of yardr-8dbf would free about 12,000 of them, and the code still holds the `Does` and `Back` it would remove.
I would take (a). *Costs:* (a) spends part of a week's 1,000 lines. (b) leaves the question open for as long as the cut takes.

**6. Does the shell card get a look and a second step of its own in the apps?**
(a) Not in the first version. The weight line and the card's sentences say what it is. (b) A distinct look and a hold or a retyped command before approving, in the three apps: three beads, size not read.
I would take (a). *Costs:* (a) leaves a shell card looking like any strong card on a phone. (b) is mckean's wish of 13 November for the general card, left then to view beads after it landed, and I did not find whether any was built.

**7. Should the yard refuse a card's own process the calls the general card never carries?**
(a) No. The card says it can run yardr as the user (3.7). (b) Mark the process tree of a carrying out and have the store refuse, from that tree, answering another ask, changing a setting no card may set, upgrading and the rest of the never-list.
I would take (a). *Costs:* (b) is about 60 core lines in `internal/store` and a call from the server that records the run's pid. It stops a mistake and not a line that leaves the tree with `setsid`, and it is a limit on what the operator can run on their own machine, which they asked not to have.

## 6. The beads it would become

In the order they would land. Lines are estimates from reading, with an error of about a third. Beads 1, 2 and 3 touch `internal/store`, `internal/rpc`, `internal/web` or `internal/source`, so they go to review-security (`.yardr/security_paths`). The depot is yardr for all but bead 4, which is three beads in the apps' own repositories. A size and a difficulty follow the repository's labels.

**1. Carry a shell line on the general card, when `shell_cards` is on.** *The smallest first version, with bead 2.*

- *Goal:* the mark of 3.2, the card of 3.1, the carrying out of 3.3 and 3.4, and the setting, which a terminal can turn on until bead 2.
- *Look:* `internal/store/runask_general.go` (`askedGeneral`, `generalCardFor`, `generalDoes`, `generalWeight`, `generalStale`), `runask.go` (`AskRun`), `runask_proposed.go` (`Command`, `CommandOf`), `asks.go` (`lines`), `carry.go` (`Carry`, `recordCarry`), `settings.go`; `internal/server/carry_general.go` and `carry.go` (`carryNext`); `internal/config/command.go`; `internal/source/command.go` (`CommandEnvOf`); `internal/cli/bead_ask.go`, `bead_ask_run.go`, `askstdin.go`; `.yardr/roles/yardmaster.md`; docs/users.md, docs/chat.md, docs/configuration.md and docs/api.md; `internal/cards` and `internal/mcp`, for the same fields.
- *Done when:*
  - **Filing.** It is refused with the switch off, "shell cards are off", and for an asker that is not the yardmaster, an ask for anyone but an operator, a bead's agent's pane, an empty line, a control character, a line over 4,096 bytes, and a directory that is relative, unclean or holds a control character. The writer's `follows` and everything beside the words are thrown away. `general_cards` false does not refuse a shell card, and `shell_cards` true does not allow a general card.
  - **The card.** Its command reads `cd <quoted directory> && <line>`, never cut. Its description, sentences and weight are the yard's, as 3.1 has them, and it is strong. The narration reads "runs this on its machine as the user the yard runs as" and no empty take-back line.
  - **Approval.** It is held to the one-hour deadline, and refused with "shell cards are off: nothing ran" when the switch went off since. It carries once, and a record claimed by a dead boot fails with the general card's words. The stored card with `Shell` stripped and `General` kept is refused by an older build's carrying out, because its first word is a path.
  - **The carrying out,** through a real `/bin/sh` in a test: exit 0, exit 3 with both streams, stdout past 8 KiB cut with its length, stderr past 2 KiB cut, stdin closed, the environment exactly 3.3's list with no `YARDR_*`, a timeout that kills the group and says so, a directory that is gone, and a program that does not start. The result text is 3.4's, and its failure words do not say "in a terminal".
  - **Held words.** A member's device is told neither the line nor the result, in `UserAsks`, `Bead` and the approval's event sentence, with no change to `withoutRunWords`. Every reader of a card reads this one: `prime`, `bead show`, the rpc view, footplate's fields.
  - **Filing by hand.** `--run-shell` and `--run-dir`, and `X:` and `D:` on stdin, are refused beside any other `--run*` flag, with the help paragraph and its test.
  - **The race.** The test of the carrying out and the one that files from two goroutines run once under `-race`.
- *Lines:* `internal/store` +70, `internal/server` +88, `internal/config` +45, `internal/source` +10, `internal/cli` +50, tests +500, docs +55. *Core:* `internal/store` +70, a raise from the allowance. `internal/server` stays under its ceiling. *Size:* large, difficulty 4. *Depends on:* nothing.

**2. Let a device of the operator turn the switch on and off.** *The smallest first version, with bead 1.*

- *Goal:* `SetSwitch` of 3.6, and the switch told to a device of an operator.
- *Look:* `internal/store/telemetry.go`, `settings.go`, `eventtold.go` (`deviceSettings`, `DeviceTold`), `internal/rpc/api.go` (`Calls`), `access.go`, `userself.go`, `userclear.go` (`stageWriteInTheClear`), `internal/rpc/api_test.go` (`apiCalls`), docs/api.md and its generated sections (`YARDR_UPDATE_GOLDEN=1`).
- *Done when:* a device of an operator turns `shell_cards` on with `weighed` and off without it, and is refused on without it before anything is written. A member's device, a pane on the socket (whoever it names), a key outside the list, and the router's peer are refused. On a hosted yard it is served down the edge link, and on any other only when the call came sealed. The write says it came by the device, as `PutStageFile`'s does, and the `setting_changed` event carries its value to a device of an operator and to no other. The call is on `Calls` and in docs/api.md.
- *Lines:* `internal/store` +30, `internal/rpc` +12, tests +230, docs +50. *Core:* `internal/store` +30 and `internal/rpc` +12, from the allowance. *Size:* medium, difficulty 3. *Depends on:* 1.

**3. A control for the option on the hosted web's configuration page.**

- *Goal:* the second door of 3.6, for a person on the hosted web with no app update.
- *Look:* `internal/web/delegation.go` (`raiseDelegation`, `handleDelegationFresh`, `delegationTerminal`), `telemetry.go`, `internal/web/assets`, docs/web.md.
- *Done when:* an operator on a hosted yard turns it on after a fresh sign-in and off at once, on the page's own words, and a member sees no control. A yard that is not hosted draws none and names footplate and the terminal command. The fresh sign-in the delegation switch uses serves both, with the challenge named by the switch, and the delegation switch's tests pass unchanged.
- *Lines:* `internal/web` +140, tests +170, docs +25. *Core:* none. *Size:* medium, difficulty 3. *Depends on:* 1.

**4. A switch row in footplate, footplate-android and footplate-ios.** Three beads, one in each repository, each after bead 2.

- *Goal:* the app reads `shell_cards` from `Settings`, draws the 3.1 switch with its sentence, asks for the phone's gate before turning it on, and calls `SetSwitch` with `weighed`. A yard from before the call answers "no such method", and the app says so as footplate does for telemetry.
- *Look:* footplate's `telemetry_setting` in `src/window/chrome.rs`, `telemetry_set` in `src/api.rs`, and the matching code of the other two apps.
- *Done when:* the row draws on, off and not offered, turns the switch, and reads the refusal in words. A shot of each at 1280 by 800 for the desktop app.
- *Lines:* not counted here; each app is its own repository and I read only footplate's telemetry row. *Core:* none. *Depends on:* 2.

**5. Prove it by hand on a hosted yard from a phone.** A person's bead, with nothing to build.

- *Goal:* try what this design could not: the switch from a real phone through the edge, one real shell card approved there, and its output read there.
- *Look:* this document's "Not tried" lines in 3.3 to 3.8.
- *Done when,* with the run on the note: the switch turns on from the phone and off again, and a card for a line that prints about 10 KiB and one that exits 1 read right on the phone. The line's `PATH` finds `git` on the hosted image. The builder's `yardr prime` shows the result. A member's footplate and web view read neither the line nor the result. The yardmaster is woken after the result is written, or says it was not.
- *Lines:* none. *Core:* none. *Size:* medium, difficulty 2. *Depends on:* 1, 2 and one app row or bead 3.

**6. Filed beside this design: the web view holds a held card's words and result from a member** (yardr-16wb). It stands without the shell card, since it is about the general card, and 2.3 and trial 5 say what I saw. *Lines:* `internal/web` +80, tests +100. *Core:* none. *Size:* medium, difficulty 2.

**7. Later, if a second case comes: a line that runs longer than two minutes.** Not shaped. Open question 3's (c): the server starts the line detached and a command of yardr's own writes the result on the card when it ends, as a tool install's `pack install --bead` does. About `internal/server` +90 and `internal/cli` and `internal/config` +55. *Core:* none.

**Core packages.** Beads 1 and 2 together draw about 100 lines from `internal/store` and 12 from `internal/rpc`, 112 in all, against ceilings that stand at their counts. They add about 90 lines to `internal/server`, which has room for them. Bead 3 and the app beads draw nothing. Nothing else is core. Bead 2 needs the setting that bead 1 defines, and bead 5 follows them both.

**Deploying.** The ask gains one optional field and the carrying record one mark, and an older build ignores both. An older build that meets a shell card refuses it at the carrying out, because its first word is a path, and leaves the answer failed. A yard that has the setting unset has the option off, so a build that lands changes nothing for it.
