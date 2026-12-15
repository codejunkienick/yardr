package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/notify"
	"yardr.dev/yardr/internal/store"
)

func (a *app) newBeadAskCmd() *cobra.Command {
	var askTo, askWhy string
	var askContext, askOptions, askMoves, askAbout, askFile, askOptionFile, askUses, askUntil []string
	var askNew, askSeveral bool
	var askRecommend, askDefault, askBy string
	var askBead store.NewBead
	var askSecret, askForUser, askForCrew, askAs, askRun, askRunTest, askRunRole, askSecretLogin, askSecretHook, askHookSource string
	var askRunFlow, askFollows, askRunShell, askRunDir, askRunCmd string
	var askRunSays, askRunMakes, askRunWords, askRunFlowLines []string
	var askDepotPush, askDepotPushOff string
	var askEnv []string
	var askTakeBack, askUse bool
	ask := &cobra.Command{
		Use:   "ask <id> <question|-> | ask --new <question|-> | ask --take-back <id> <ask> <reason|-> | ask --use <id> <ask> <what|->",
		Short: "Ask someone a question as data: options to pick, answered, put aside or declined, or taken back",
		Long: `Asks a person a question as data, on any bead in any stage: the question in
one line, who must answer, two to five lines of context, the options each
with its consequence in a line, the one recommended and why, and the other
beads it is about. The person answers by picking an option, puts the
question aside, or declines it (yardr bead answer); the answer is the
option, so it cannot be misread.

A run ask (--run) is proposed by a crew member or a user of the yard.
--actor only names who is asking: a name that is no crew member and no user
of the yard is refused. An ask is refused too when its asker may run the
command themselves, as the operator may, since a run ask proposes what its
asker may not run. The refusal says "needs no approval: run it yourself".

The question is the last argument, or - to read the ask from stdin, which is
how to write one that quotes code or file names: inside a double-quoted
argument the shell runs every backtick span and $( ) and puts what it prints
in the ask, where a heredoc with a quoted delimiter expands nothing. Stdin is
read once and holds every text of the ask. Its first line is the question and
each line after it a line of context:

  yardr bead ask <id> - <<'ASK'
  the question, in one line
  a line of context
  another line of context
  ASK

An ask with options, a recommendation or a command to run labels every line
instead, a letter and a space, in any order and one line a field, since no
field continues on the next:

  Q: the question, once
  C: a line of context (two to five, at least one)
  O: <label>: <consequence>, one line for each option (": " separates; a label cannot contain ": ")
  W: why the recommended one, once (--recommend names it)
  R: the command a run ask proposes, once (--run)
  G: one verbatim word of a general run ask's command, in order (--run-word)
  D: the absolute directory a shell card runs in, once, with X: (--run-dir)
  X: the /bin/sh line a shell card runs, once, with D: (--run-shell)
  T: its test command, once, with R: a depot test or depot add (--run-test)
  E: the cmd, once, with R: a group set or group add (--run-cmd)
  S: a says line of a hook add, in order, with R: a hook add (--run-says)
  M: a makes line of one, in order, with R: a hook add (--run-makes)
  F: a line of a flow set's flow, in order, with R: a flow set (--run-flow-line)

A line with no label among labeled ones, a label among unlabeled ones, an
unknown label and a label with no words are refused, and nothing is asked.
With - no text is a flag: --context, --option, --why, --run, --run-word,
--run-shell, --run-dir, --run-test, --run-cmd, --run-says, --run-makes and --run-flow-line are refused beside it, and so is --new's -b -,
which would read the same stdin. The flags that name no prose (--to,
--recommend, --about, the files --run-flow and --run-role name and the
rest) go beside it. The secret flags name a source, a user, a
crew member or a login, and never read stdin: the value is typed unseen
where it is given (yardr bead answer <id> <ask> --secret), so that no
history keeps it.

The ask is a note of kind ask; its text is JSON, one schema: question, to,
context, options (a label and a consequence each), recommend and why,
about. prime, review and chat render it as numbered text with the
recommendation marked and its state; nobody reads the raw form.

yardr adds the option "You decide" to every ask that has options; the
writer does not write it and cannot leave it out. Picking it records that
the person left the question to the asker, who decides and notes what it
took.

An ask with no --option wants words; it is answered with --words. An ask
needs --context (at least one line; write two to five) and a consequence
on every option, so the card is never empty; both are refused without.
--to defaults to the yard's operator. --recommend names an option by
number or exact label, case ignored, with --why saying why in a line;
without them no option is marked.

--several makes an ask whose answer is one or more of its options, for
"which of these get fixed" and the like. It needs options and takes no
--move. --recommend then names one option or several, as 1,3, with one why
for all of them; without --several an ask has one recommended option and
one pick. The person answers with a list of numbers (yardr bead answer
<id> <ask> 1,3), or one number, which is valid too. "You decide" is a pick
of its own, never beside another.

--option-file <n>=<path> gives option n a file, a picture or a longer text to
pick between, and --file <path> gives the whole question a file as context, a
before and an after. Each is repeatable, --option-file once for an option, and
they go beside - with the labeled lines. The files are put in the yard as a
note's are (yardr bead note --file) and stay with the ask: the type is what the
bytes say, and an ask carries 64 files at most, each under the yard's
blob_max_bytes. The web card shows pictures as a gallery, plain texts side by
side and any other file as a link. The label must still say what the option is,
since a client that does not know the field shows the label and the line alone.
prime, review and bead show give each file's path, so an agent can read it.
Files are refused on a secret, run or depot-push ask, with --move, and with
--to <person>@<peer>: they stay in the yard that asks, and a copy sent by reach
to a trusted name of another yard goes without them.

--default <n>[,<n>...] with --by <time> names what the yard takes if nobody has
answered by then: the option, or with --several the options. When the time comes
the yard picks it itself, marks the answer as taken by default and tells the
asker as it tells any answer; the person may change the pick after, while the
bead is open. --by is a span from now (4h, 1d) or a time (15:04, or RFC 3339),
at least the ask_default_min setting from now (1h unless set) and at most 30
days. It is for a question that costs no more to undo than to ask again: one
that costs more is a decision, and waits for its answer. The yard cannot tell
the two apart from the options, so the operator decides whether it takes
defaults at all: with ask_defaults off, as the yard ships, both flags are
refused, and the operator turns it on with yardr settings set ask_defaults on,
in a terminal or on a settings set run card. An ask with a default is told to
nobody: it stands in the person's queue and is pushed to no phone, source or
client, and no copy goes to a linked yard. It is refused for "You decide", for
a number the ask has no option for, with --move, --run, the secret flags,
--depot-push and --to <person>@<peer>, and on a closed bead.

--uses <n>=<count> and --until <n>=<time> limit option n: how many acts a pick
of it is good for, how long (a time is read as --by reads one, at most 30 days
ahead), or both, each once for an option, beside - with the labeled lines. The
yard writes the limit into the consequence, as "(good once)", and refuses a
pick of an option whose time has passed. Both are refused with --several or
--move, and --default may not name a limited option.

--use records one use of a limited pick before you act on it: yardr bead ask
--use <id> <ask> <what it is for|->. It fails, writing nothing, when the
standing answer is no pick of a limited option, its time has passed or its
count is used up, so a script can hold itself to it. Only uses since the person
last changed their pick count; for a new yes, ask again. It is the asker's to
do, and the operator's.

--move <name>, one for each --option in the order written or none, is for a
question that goes to decide with its bead (yardr bead done <id> --outcome
question --note -, the note one line that names this ask): where picking
that option sends the bead, a name decide's card of moves offers from the
stage the bead is in (a mistyped one is refused here, with what is
offered). At decide the question becomes the card: its options, each moving
the bead as named, the recommended one marked, and the pick reaches whoever
works the bead next as the option picked. With no --move the card of moves
quotes the question and its options instead. Either way the question is
taken back when the card is put. --move names no prose, so it goes beside -
with the labeled lines.

--to <person>@<peer> asks a person of a linked yard: the ask is stored on
the bead as any ask, and queued for the peer's yard in the same write,
where it stands among the person's decisions; their pick comes back onto
the bead. The link must carry asks out (yardr peer allow <peer> --send
ask). That is all a user of the yard needs; a crew member must be allowed
the peer as well (yardr crew set <crew member> peers=<peer>), and an
agent working a bead asks no other yard. The daemon delivers it, so the
command returns before it has arrived: yardr peer show <peer> lists what
still waits.

An ask for a user of this yard is also sent to each name of a linked yard
the operator gave reach for that user (yardr peer allow <peer> --reach
<name>@<peer>=<user>), whoever asks: it stands among their decisions there
too, and the answer from there lands on the bead as one given here does.
The command names where it was queued for.

--secret <source> asks the operator for the credential of a declared
source: an API key or a token, never a login. The ask says where its
answer goes and the answer is no words: the person types the value where
nothing shows it (yardr bead answer <id> <ask> --secret), the yard's server
writes it into the file the source's credential is read from, and the
answer on the bead holds the names that were given and never the value. So
the value is in no note, event, mail, brief or pane; an agent that needs a
key asks for it this way and never has the person paste it. The names are
what the source needs given: the mint's inputs where the declaration names
a mint (credential.mint), else every variable of its credential; the mint's
names and the static ones are alternatives, not all required, so a minted
token is never asked for. --env narrows the ask to any names the
declaration has. The asker names no path and invents no name. --context
says where the person gets the value. The card's line "a
secret: <names>, for the source <source> (<where its calls go>)" is the
yard's, from the declaration, whatever the question says. Under it the card
says what the value reaches, and the answer says it again: it lands in the
source's env_file (sources/<source>.env in the yard's home when none is
set), declared calls and the source's check read it from there at each call,
and a thread command (yardr reply, thread open, thread state) does not: it
reads its speaker's own file, a crew member's, which --for-crew gives. Where
the source mints, these names are the mint's inputs, and a static token
beside them is left as it is and not used while they are set.

A secret ask takes no --option, --recommend or --about. It is refused, and
nothing is stored, for a source the yard does not have (the operator adds
it: asking gives the asker nothing), for one whose declaration names no
credential, for --to anyone but the operator, and for --to <person>@<peer>:
nothing of a secret crosses a link, and no copy goes to a linked yard.

--secret <source> --for-user <user> asks for that user's own address in a
source that tells people instead: the one variable the source's notify key
names (notify.address.env), which the yard
reads from the user's env_file at each send. It is asked of the user, which
is where --to then defaults, or of the operator for them, and of nobody
else. The value typed goes into the user's env_file, or with none set into
~/.yardr/users/<user>.env, which is then set as yardr user set sets it. It
is --for-user beside --secret because the source still names the variable
and where the value is sent, and the user only whose file it is kept in.
Giving it does not say the user is told through the source: the card and
the answer name the command that does (yardr user set <user>
notify=<source>). They say too that the yard reads the file at each message
it sends the user, and that no call or thread command does. It takes no
--env, and is refused for a source with no notify key and for a user the yard
does not have.

--secret <source> --for-crew <crew member> asks for that crew member's own
credential in the source, which a reply answers with: what --secret takes
(the mint's inputs where the declaration names a mint, else every variable
of its credential), which --env narrows to any names the declaration has.
The value typed goes into the crew member's env_file, or
with none set into ~/.yardr/crew/<name>.env, which is then set as yardr
crew set sets it. The crew member's running session does not see the new
value: it takes effect when it next starts (rotation or yardr crew restart
<name>), as the card and the answer say. They say too what the value
reaches: that crew member's thread commands (yardr reply, thread open,
thread state). Declared calls read the source's own file; other crew
members' files are untouched. It is --for-crew
beside --secret because the source still names the variables, and the crew
member only whose file they are kept in. It is asked of the operator only, and is
refused for a crew member the yard has not and for a source with no
credential. A crew member with an env_command as well keeps both: the
env_file line is the one written, and for a name both set the command's
value is what its session runs with.

--secret <source> --as <user> asks for that user's own credential in the
source, which a call made as them reads: every name under credential.mint
where the declaration names a mint, else the static ones (credential.env,
and credential.update_env where it names one), which --env narrows to any
name the declaration has. The value typed goes into the user's env_file,
or with none set into ~/.yardr/users/<user>.env, which is then set as
yardr user set sets it. It is --as beside --secret because the source
still names the variables, and the user only whose file they are kept in
and whose calls read them. It is asked of the user, which is where --to
then defaults, or of the operator for them, and of nobody else. It is
refused for a source with no credential and for a user the yard does not
have. It is not --for-user: that asks for the user's own address in a
source that tells people, and this for the credential a call made as them
reads; a source may have both to ask for. The card and the answer say what
the value reaches: calls made as the user (yardr call --as, yardr source
check --as), or each message the yard sends that user through a source in
Go that tells them; never a call without --as, a thread or another file.

--secret-login <login> asks for the input of the harness login that waits under that reference: the login its leader's input need names. The value
typed goes to the waiting login and is kept nowhere, not even in the answer, which holds the names as any giving does. It is asked of the
operator. With --as <user> the login is that user's own, led for the group
that carries it (yardr user add --login, yardr user login): the code its
sign-in page shows is the person's to read, so it is asked of them, where
--to then defaults, or of the operator for them, and they give it. It takes
no --env, no --for-user and no --for-crew. At the giving it is refused when
no login waits under the reference, and when the login that waits is another user's than the one the ask is for (the --as user, else the
operator): the yard records whose login each wait is when its leader
registers it, from the group the leader was given, and a giving it refuses
leaves the wait waiting. The yardmaster asks one per input need of a login
it relays.

--secret-hook <hook> --source <source> asks the operator for the signing secret
of the hook <hook> of the declared source <source>: the value the service signs
its webhooks with, pasted from where the service shows it.
The yard's server writes it to the file it owns for the hook, <home>/hooks/<hook>.secret (mode 0600), which the hook then names; the
value is in no note, event, mail, brief or pane, as for --secret, and the
card says it is read to check each delivery of the hook and by no call or
thread command. It is asked of the operator, takes no --env, no --for-user,
no --for-crew and no --as, and is refused for a source the yard does not declare, one whose declaration has no hook key,
a hook that serves another source, or a standing hook with a custom secret file. A standing hook that uses the yard's
file is rotated by this ask: giving replaces what the file holds. For a new hook, this is the first ask; the hook itself
is the second ask on the same bead (--run hook add <hook> --source <source>, or R: on stdin): the operator gives the
secret first, then approves the hook, whose approval runs only with the secret standing in its file.

--run <command>, or R: <command> on stdin, proposes one yardr command that is
the operator's to give, for the operator to approve: a crew member that needs it asks this way instead
of mailing the person a line to paste into a terminal. The
command is written as it is typed, with or without the leading yardr, and is
one of the list the yard runs from a card:

` + askRunList + `
Whether each is the operator's is the command's own check: when the asker
may run the command themselves the ask is refused with that. What is the
operator's alone is refused as a run ask: what defines what the yard runs
(a source's command, a change to what a group runs beyond its prompt,
command and a permission preset that never asks, a device added or paired,
another yard paired or called elsewhere), what takes a file path, and what
reaches another yard.
Such a command is typed in a terminal. A link card (peer add, peer allow,
peer intake, peer identity, peer rm, peer set) can be approved from this
yard in a terminal or from a paired device. Peer add and peer set are
always strong (trust): the hosted web approves them only under a fresh
sign-in, and a paired device approves them as it approves any card.
Approval through a peer's own reach is refused: it cannot add, widen, move
or remove its link, route its beads or identify its crew.
The subscription, the tell, the user's identity and the test
message to them are a user's own as they are the operator's, since a
crew member does not decide what a person is told or who they are in
a source: the ask is for that user or for the operator (--to), and
the one asked approves it. The yard splits the command at spaces and nowhere
else: it never interprets quotes or shell punctuation. A peer-add invite
stays one word and the yardkey invite reader validates all of it, including
its URL; line breaks are refused. A comma is accepted only in a list the
command takes or in the peer-add invite (the parts of tell=, the kinds peer
allow carries, the grants crew set gives). A depot's test command, and a depot add's where it names one, go beside --run, in --run-test <command> or T: <command>, since they need those
characters, and so does a group set's or group add's cmd of more than one word, in --run-cmd <command> or E: <command>, and a hook add's says and makes lines go beside it in --run-says <line> and --run-makes <line>
(S: and M:), each repeatable in order, since a line needs spaces, -> and free-text notes. A flow set's flow goes beside
it from the file --run-flow <file> names, read once, or as F: lines in order, since a flow line needs the same;
a flow set-stage's stage file text goes beside it from --run-flow <file> alone, since F: trims lines and drops blank ones. It checks the
command against the yard as it stands, and refuses one the yard would
refuse and one that would change nothing (a peer, source, group, crew
member, user, setting, timer or bead the yard has not, a number out of
range, what stands already, a grant or a subscription that is held
already, the parts a user is told of already; what the asker may run
needs no approval). The ask is stored with the command in the yard's own form and with the yard's
sentences for what it changes, made from the yard's records, whatever the
question says. The card shows the command whole and those sentences, and
each --context line with the asker's name before it. Nothing runs until
the operator approves (yardr bead answer <id> <ask> --approve), and then
the yard runs exactly the command shown, as the operator; an approval is
refused when the yard changed since the ask, which is then asked again:
what the command changes is not what the card says it is, or what it
names was replaced or set under its name since: the source, the link,
the group, the crew member, the user, the setting, the bead or the
timer.

A run ask takes no --option, --recommend or --about, and at most five
--context lines: why the asker wants it. It is refused, and nothing is
stored, for --to anyone but the operator (for a user's subscription,
tell, identity or test message, that user or the operator) and for
--to <person>@<peer>; no copy goes to a
linked yard. A crew member or a user writes one. An agent
working a bead does not: it says what it needs in a note on the bead.

--follows <ask>[:<option>] files a run ask as a follow-on of another card on
the same bead, its lead: a run ask, or with :<option> the option of a
question whose pick runs it. The person sees one card, the lead first and
then each follow-on whole and numbered, weighed as the strongest of them.
Approving the lead, or picking the option, runs the lead and then its
follow-ons in order, each as if approved alone, and stops at the first one
refused, which waits with the ones after it as cards of their own. Declining
the lead declines them, and picking another option takes back the
follow-ons of the options not picked. It is refused for a lead that is
answered, closed or a follow-on itself, one asked of someone else, one that
names a default, and a sixth follow-on of one lead or option: every command
on a card is shown whole on a phone and read aloud by voice clients, and
five still fit one screen and one hearing. More than that is a plan, which
yardr line apply carries. A follow-on is checked against the yard as it
stands when it is filed, so one that needs what the lead makes is a card of
its own after the lead runs.

--run-word <word>, repeatable, or G: <word> on stdin, proposes any
yardr command no card of the list fits, as verbatim words, one word a
use and in order: no line is split and no quoting is parsed, so a
command with spaces rides as one word. Only the yardmaster files one,
only for the operator, and only while general_cards stands true: it
stands true until the operator turns it off in a terminal (yardr
settings set general_cards false), and never rides a card itself. The card
shows the command whole and unchecked, one word a line with its
length, says the yard has not checked it and that no way back is
shown, and is good for one hour. What the list carries is refused,
naming its own card as the only door; what settles another ask, what
rewrites the yard and what acts on a seq, thread, file or credential
the card does not show never rides. Approving runs the words as
typed, as the operator, once, and what the command prints is told to
the asker. --run-word goes with no --run and no --run-test,
--run-role, --run-says or --run-makes.

--run-shell <line> with --run-dir <dir>, or X: <line> and D: <dir> on
stdin, proposes a shell card: one /bin/sh line run in an absolute
directory. Only the yardmaster files one, only for an operator, and only
while shell_cards stands true: it is off until the operator turns it on
(yardr settings set shell_cards true in a terminal), and never rides a
card itself. The card shows cd <dir> && <line> whole and says the yard
has not checked it and that no way back is shown; it weighs code and is
good for one hour. Approving runs the line once on the yard's machine as
the user the yard runs as, with no stdin, a short environment and a
two-minute stop, and its output is told to the agents that read the
bead. Never put a credential in the line, because the line is stored on
the ask and printed on the card. Both flags need each other, and neither
goes beside --run, --run-word, --run-test, --run-role, --run-says,
--run-makes, --run-flow, --run-flow-line or --depot-push.

--depot-push <depot> turns one depot's push to its origin on as one
decision, and --depot-push-off <depot> turns it off again: the yard's
server, on the operator's approval, adds YARDR_PUSH=origin at the front
of the cmd of the group <depot>-assembly (the rest of the cmd standing
untouched, YARDR_LAND as it was) and points that depot's own git at the
credential helper of the source whose host its origin is on, for that
host alone, through git -C <depot> config; the off card takes exactly
those two back out. Which source that is, its host, its helper and
the variable its token is in are the connector's to say, read from its
declaration. The card carries the outside weight, is refused on a yard
with no edge, for a depot whose origin is not https on such a host,
with no token of that source standing, already fully on (or, off, not
on), with no <depot>-assembly group, or with YARDR_PUSH of another
value standing, and where a helper already answers for the host the
approval verifies it is the connector's helper answering with the source's
token and writes nothing. A carry that failed after one half is
completed by filing the card again. Nothing here runs git push, and
no token stands in the card, the cmd, the config or a log.

A depot-push ask takes no --option, --about or --as, and at most five
--context lines. It is refused, and nothing is stored, for --to anyone
but the operator and for --to <person>@<peer>; no copy goes to a linked
yard. A crew member or a user writes one. An agent working a bead does
not: it says what it needs in a note on the bead.

--new asks a question that is about no bead: it takes the question alone,
makes a bead titled with it and the ask on that bead in one write, and
prints both. An ask that would be refused makes no bead. -b gives the bead
a body and --label its labels (a topic: label is where the question shows
among the person's decisions). The bead is of the type question: it exists
to carry the question, so nothing routes it, no agent is started on it and
no group is told of it, in whatever stage it stands. Whoever asked closes
it when the answer is on it, with what they did with the answer as the
reason (yardr bead close). Without --depot it is of no depot and under no
flow, in the stage new; with --depot it stands where that depot's beads
start. --stage places the bead instead, as bead create does and as a task:
it is routed from that stage like any bead (a depot's decide stage, where
the group of people that stage is routed to holds it), and a stage the
depot's flow does not have is refused.

--take-back takes an open ask back: yardr bead ask --take-back <id> <ask> -,
with the reason on stdin, for a question that is asked no more (it was settled another
way, or asked again in other words). It is the asker's to do, and the
operator's; anyone else is refused, since nobody ends a question in the
person's place. A crew member a stage ask addresses takes that ask back
to pass it up to the stage's people, with its words in the reason's place. The ask leaves the person's open decisions wherever it
stands and shows among the decided ones as "taken back by <who>: <reason>",
never as an answer of theirs; the bead's notes say the same. It takes no
answer afterwards: a pick that arrives late is refused with who took it
back and why. An ask that is answered, declined or taken back already is
refused; one put aside is taken back as an open one is. Where the ask was
also sent to a linked yard (--to <person>@<peer>, or by reach) that yard is
told in the same write, and it leaves the decisions there with "it was
taken back in <yard>'s yard". It is a flag of ask, not of answer: answer is
what the person asked does, and this is the asker's own.`,
		Example: `  yardr bead ask yardr-n8ta - --to mckean --recommend 1 <<'ASK'
  Q: Move this yard's links to the declared source now?
  C: The links file declares the new source; 64 links still point at the old one.
  C: The move was tested on a copy just now and passed; the old source goes away Friday.
  O: Move them now: all 64 links point at the new source tonight
  O: After Friday: keep the old source until the release is out
  W: the test passed; waiting only risks Friday's rush
  ASK
  yardr bead ask yardr-n8ta - --several --recommend 1,3 <<'ASK'
  Q: Which of the findings get fixed in this change?
  C: The review found three; the first and the third sit in the code this change touches.
  O: The race in the queue: fixed here, with a test
  O: The stale comment: left for its own change
  O: The slow test: fixed here
  W: both are in the code the change already touches
  ASK
  yardr bead ask yardr-n8ta - --default 2 --by 4h <<'ASK'
  Q: Which name does the new flag take?
  C: Both read well and nothing else depends on it; renaming later is one commit.
  O: --keep: matches the other flags of this command
  O: --retain: matches the docs' word for it
  ASK
  yardr bead ask yardr-n8ta - --uses 1=1 --until 2=23:59 <<'ASK'
  Q: Upload the build to the testers' track?
  C: The build is verified, and two more changes may land today.
  O: This build: it goes to the testers
  O: Any build today: each build landed today goes to the testers
  ASK
  yardr bead ask --use yardr-n8ta 2913 - <<'USE'
  upload of build 131
  USE
  yardr bead ask yardr-n8ta - --option-file 1=dark.png --option-file 2=light.png --file before.png <<'ASK'
  Q: Which of the two looks right?
  C: The shot before the change is attached to the question.
  O: The dark one: it keeps the page's own colours
  O: The light one: it matches the docs
  ASK
  yardr bead ask yardr-n8ta - --move new --move backlog <<'ASK'
  Q: Ship it, or drop it?
  C: The export ignores the locale setting.
  O: Ship it: the bead goes back to build as it is
  O: Drop it: the bead goes back to backlog
  ASK
  yardr bead ask yardr-n8ta - --to mckean@airy <<'ASK'
  Q: Move them now?
  C: The links file declares the new source.
  O: Move them now: all 64 links point at the new source tonight
  ASK
  yardr bead ask yardr-k3vd - --secret crm <<'ASK'
  The API key for the CRM
  Create one at https://crm.example.com/account/api (read only).
  ASK
  yardr bead ask yardr-k3vd - --secret phone --for-user mckean <<'ASK'
  Your id at the phone service
  It is on the first page of the service after login.
  ASK
  yardr bead ask yardr-k3vd - --secret phone --for-crew yardmaster <<'ASK'
  The token it answers with
  Create one at https://phone.example.com/account/api.
  ASK
  yardr bead ask yardr-k3vd - --secret google-mail --as ada <<'ASK'
  Your Google account for your mail?
  The yard reads your mail as you when it is granted it as you.
  ASK
  yardr bead ask yardr-k3vd - --secret-login claude-a1b2c3d4 <<'ASK'
  The code the sign-in page showed
  The login waits for what the sign-in page showed.
  ASK
  yardr bead ask yardr-k3vd - --secret-hook <hook> --source <source> <<'ASK'
  The signing secret for it
  It is shown once where the webhook is made in the service.
  ASK
  yardr bead ask yardr-k3vd - <<'ASK'
  Q: Set up the webhook?
  C: The signing secret is asked for on the ask above; give it first.
  R: hook add <hook> --source <source>
  ASK
  yardr bead ask yardr-k3vd - <<'ASK'
  Q: Set up acme for the yardmaster?
  C: The yardmaster reads acme to work beads; reading only.
  R: connector setup acme --crew yardmaster --preset read --account new
  ASK
  yardr bead ask yardr-k3vd - <<'ASK'
  Q: Take more mail from airy?
  C: airy's yard was refused 4 mails in the last hour: the link takes 30.
  R: peer allow airy --mail-limit 300
  ASK
  yardr bead ask --new - --label topic:words <<'ASK'
  Q: Rename 'depot'?
  C: The glossary keeps it as the yard's word for a repository.
  O: Keep depot: nothing changes
  O: Rename it: every command, page and document changes once
  ASK
  yardr bead ask --take-back yardr-n8ta 2913 - <<'REASON'
  the design went back to draft; a new question follows
  REASON`,
		Args: func(c *cobra.Command, args []string) error {
			// Neither asks anything.
			if askTakeBack {
				return ownAskFlags(c, args, "take-back", "why", "the reason")
			}
			if askUse {
				return ownAskFlags(c, args, "use", "what it is for", "that")
			}
			if askNew {
				if len(args) != 1 {
					return fmt.Errorf("--new takes the question alone: it makes the bead the question stands on (got %d arguments)", len(args))
				}
				return nil
			}
			for _, name := range []string{"body", "depot", "stage", "label"} {
				if c.Flags().Changed(name) {
					return fmt.Errorf("--%s is for the bead --new makes; the bead %s names is changed with yardr bead update", name, c.CommandPath())
				}
			}
			return cobra.ExactArgs(2)(c, args)
		},
		PreRunE: func(c *cobra.Command, args []string) error {
			// An ask on stdin first: the texts it holds are what the checks
			// below judge, as if they were typed.
			if err := askFromStdin(c, args); err != nil {
				return err
			}
			if err := checkShellAskFlags(c); err != nil {
				return err
			}
			if len(askEnv) > 0 && askSecret == "" && !c.Flags().Changed("secret-login") && !c.Flags().Changed("secret-hook") {
				return fmt.Errorf("--env narrows a secret ask: it goes with --secret <source>")
			}
			switch {
			case c.Flags().Changed("depot-push") && c.Flags().Changed("depot-push-off"):
				return fmt.Errorf("--depot-push turns a depot's push on and --depot-push-off turns it off: one of the two")
			case (c.Flags().Changed("depot-push") || c.Flags().Changed("depot-push-off")) && c.Flags().Changed("run"):
				return fmt.Errorf("--depot-push turns a depot's push on or off and --run proposes a command: one of the two")
			case (c.Flags().Changed("depot-push") || c.Flags().Changed("depot-push-off")) && c.Flags().Changed("secret"):
				return fmt.Errorf("--depot-push turns a depot's push on or off and --secret asks for a value: one of the two")
			case (c.Flags().Changed("depot-push") || c.Flags().Changed("depot-push-off")) && c.Flags().Changed("secret-login"):
				return fmt.Errorf("--depot-push turns a depot's push on or off and --secret-login asks for a value: one of the two")
			case (c.Flags().Changed("depot-push") || c.Flags().Changed("depot-push-off")) && c.Flags().Changed("secret-hook"):
				return fmt.Errorf("--depot-push turns a depot's push on or off and --secret-hook asks for a value: one of the two")
			case (c.Flags().Changed("depot-push") || c.Flags().Changed("depot-push-off")) && askAs != "":
				return fmt.Errorf("--depot-push refuses --as: this card is the operator's")
			case askForUser != "" && askSecret == "" && !c.Flags().Changed("secret-login"):
				return fmt.Errorf("--for-user says whose own address in a source is asked for: it goes with --secret <source>")
			case askForUser != "" && len(askEnv) > 0:
				return fmt.Errorf("--for-user takes no --env: the source's notify key names the one variable that is a user's address")
			case askForCrew != "" && askSecret == "" && !c.Flags().Changed("secret-login"):
				return fmt.Errorf("--for-crew says whose own credential in a source is asked for: it goes with --secret <source>")
			case askAs != "" && askSecret == "" && !c.Flags().Changed("secret-login"):
				return fmt.Errorf("--as says whose own credential in a source is asked for: it goes with --secret <source>, or whose login a waiting login is: --secret-login <login>")
			case askForUser != "" && askForCrew != "":
				return fmt.Errorf("--for-user asks for a user's own address and --for-crew for a crew member's credential: one of the two")
			case askForUser != "" && askAs != "":
				return fmt.Errorf("--for-user asks for a user's own address and --as for a user's own credential: one of the two")
			case askForCrew != "" && askAs != "":
				return fmt.Errorf("--for-crew asks for a crew member's credential and --as for a user's own credential: one of the two")
			case c.Flags().Changed("secret") && c.Flags().Changed("secret-login"):
				return fmt.Errorf("--secret asks for a source's credential and --secret-login for a waiting login's input: one of the two")
			case c.Flags().Changed("secret") && c.Flags().Changed("secret-hook"):
				return fmt.Errorf("--secret asks for a source's credential and --secret-hook for a hook's signing secret: one of the two")
			case c.Flags().Changed("secret-login") && c.Flags().Changed("secret-hook"):
				return fmt.Errorf("--secret-login asks for a waiting login's input and --secret-hook for a hook's signing secret: one of the two")
			case c.Flags().Changed("secret-login") && len(askEnv) > 0:
				return fmt.Errorf("--secret-login takes no --env: a login input is the one name it is asked for")
			case c.Flags().Changed("secret-login") && askForUser != "":
				return fmt.Errorf("--secret-login takes no --for-user: a login input is the login's to take, not a user's address")
			case c.Flags().Changed("secret-login") && askForCrew != "":
				return fmt.Errorf("--secret-login takes no --for-crew: a login input is the login's to take, not a crew member's credential")
			case c.Flags().Changed("secret-hook") && len(askEnv) > 0:
				return fmt.Errorf("--secret-hook takes no --env: the signing secret is one value")
			case c.Flags().Changed("secret-hook") && askForUser != "":
				return fmt.Errorf("--secret-hook takes no --for-user: a signing secret is the operator's to give")
			case c.Flags().Changed("secret-hook") && askForCrew != "":
				return fmt.Errorf("--secret-hook takes no --for-crew: a signing secret is the operator's to give")
			case c.Flags().Changed("secret-hook") && askAs != "":
				return fmt.Errorf("--secret-hook takes no --as: a signing secret is the operator's to give")
			case c.Flags().Changed("secret-hook") && strings.TrimSpace(askSecretHook) == "":
				return fmt.Errorf("--secret-hook needs a hook name: lowercase letters, digits, - and _")
			case c.Flags().Changed("secret-hook") && askHookSource == "":
				return fmt.Errorf("--secret-hook needs --source <source>: the declared source the hook serves")
			case !c.Flags().Changed("secret-hook") && c.Flags().Changed("source"):
				return fmt.Errorf("--source names the hook's source: it goes with --secret-hook <hook>")
			case c.Flags().Changed("run") && c.Flags().Changed("secret"):
				return fmt.Errorf("--run proposes a command and --secret asks for a value: one of the two")
			case c.Flags().Changed("run") && c.Flags().Changed("secret-login"):
				return fmt.Errorf("--run proposes a command and --secret-login asks for a value: one of the two")
			case c.Flags().Changed("run") && c.Flags().Changed("secret-hook"):
				return fmt.Errorf("--run proposes a command and --secret-hook asks for a value: one of the two; for a new hook, use two asks with the secret first")
			case (c.Flags().Changed("depot-push") || c.Flags().Changed("depot-push-off")) && c.Flags().Changed("run-word"):
				return fmt.Errorf("--depot-push turns a depot's push on or off and --run-word gives a general card's words: one of the two")
			case c.Flags().Changed("run-word") && c.Flags().Changed("run"):
				return fmt.Errorf("--run proposes a command of the list and --run-word gives a general card's words: one of the two")
			case c.Flags().Changed("run-word") && (c.Flags().Changed("secret") || c.Flags().Changed("secret-login") || c.Flags().Changed("secret-hook")):
				return fmt.Errorf("--run-word gives a general card's words and a secret flag asks for a value: one of the two")
			case c.Flags().Changed("run-word") && (c.Flags().Changed("run-test") || c.Flags().Changed("run-role") || c.Flags().Changed("run-says") || c.Flags().Changed("run-makes") || c.Flags().Changed("run-flow") || c.Flags().Changed("run-flow-line")):
				return fmt.Errorf("--run-word gives a general card's words whole: --run-test, --run-role, --run-says, --run-makes and --run-flow go beside --run, not beside it")
			case c.Flags().Changed("run-flow") && c.Flags().Changed("run-flow-line"):
				return fmt.Errorf("--run-flow reads a flow file and --run-flow-line gives its lines: one of the two")
			case c.Flags().Changed("run-flow") && (!c.Flags().Changed("run") || !flowSetCommand(askRun) && !flowSetStageCommand(askRun) && !flowCopyRepoCommand(askRun)):
				return fmt.Errorf("--run-flow is the flow the run ask flow set <name> or flow copy-repo <depot> <place> proposes, or the stage file text flow set-stage <flow> <stage> proposes: it goes with one of those commands")
			case c.Flags().Changed("run-flow-line") && (!c.Flags().Changed("run") || !flowSetCommand(askRun)):
				return fmt.Errorf("--run-flow-line is a line of the flow the run ask flow set <name> proposes: it goes with that command")
			case c.Flags().Changed("run-test") && (!c.Flags().Changed("run") || !depotTestCommand(askRun) && !depotAddCommand(askRun)):
				return fmt.Errorf("--run-test is the command the run ask depot test <depot> or depot add proposes: it goes with that command")
			case c.Flags().Changed("run-cmd") && (!c.Flags().Changed("run") || !groupAddCommand(askRun) && !groupSetCommand(askRun)):
				return fmt.Errorf("--run-cmd is the cmd the run ask group set <name> or group add <name> ... carries: it goes with that command")
			case c.Flags().Changed("run-role") && (!c.Flags().Changed("run") || !crewAddCommand(askRun)):
				return fmt.Errorf("--run-role is the role file the run ask crew add <name> ... carries: it goes with that command")
			case c.Flags().Changed("run-says") && (!c.Flags().Changed("run") || !hookAddCommand(askRun)):
				return fmt.Errorf("--run-says is a says line the run ask hook add <name> ... carries: it goes with that command")
			case c.Flags().Changed("run-makes") && (!c.Flags().Changed("run") || !hookAddCommand(askRun)):
				return fmt.Errorf("--run-makes is a makes line the run ask hook add <name> ... carries: it goes with that command")
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			if askTakeBack {
				return a.takeBackAsk(c, st, args)
			}
			if askUse {
				return a.useAsk(c, st, args)
			}
			question := args[len(args)-1]
			var b *store.Bead
			if !askNew {
				if b, err = st.GetBead(c.Context(), args[0]); err != nil {
					return err
				}
			}
			who := askTo
			if who == "" {
				// Their own address or credential is theirs to give
				// before it is the operator's.
				who = askForUser
			}
			if who == "" {
				who = askAs
			}
			if who == "" {
				// The operator setting names whom an ask with no --to
				// goes to, whichever users hold the operator role.
				who = yardOperator(c.Context(), st)
			}
			var options []store.AskOption
			for _, o := range askOptions {
				label, consequence, ok := strings.Cut(o, ": ")
				label = strings.TrimSpace(label)
				consequence = strings.TrimSpace(consequence)
				if !ok || label == "" {
					return fmt.Errorf("option %q: want <label>: <consequence>, a colon and a space after the label", o)
				}
				options = append(options, store.AskOption{Label: label, Consequence: consequence})
			}
			recommend, recommended, err := recommendArg(askRecommend, options)
			if err != nil {
				return err
			}
			dflt, err := askDefaultOf(askDefault, askBy, time.Now())
			if err != nil {
				return err
			}
			ends, err := askLimitsOf(options, askUses, askUntil, time.Now())
			if err != nil {
				return err
			}
			q := store.Ask{
				Question: question, To: who, Context: askContext, Several: askSeveral,
				Options: options, Move: askMoves, Recommend: recommend, Recommended: recommended, Why: askWhy, About: askAbout,
			}
			if c.Flags().Changed("secret") {
				q.Secret = &store.AskSecret{Source: askSecret, Env: askEnv, User: askForUser, Crew: askForCrew, As: askAs}
			}
			if c.Flags().Changed("secret-login") {
				q.Secret = &store.AskSecret{Login: askSecretLogin, As: askAs}
			}
			if c.Flags().Changed("secret-hook") {
				q.Secret = &store.AskSecret{Source: askHookSource, Hook: askSecretHook}
			}
			if c.Flags().Changed("depot-push") {
				q.DepotPush = &store.AskDepotPush{Depot: askDepotPush}
			}
			if c.Flags().Changed("depot-push-off") {
				q.DepotPush = &store.AskDepotPush{Depot: askDepotPushOff, Off: true}
			}
			if c.Flags().Changed("run-shell") {
				q.Run = &store.AskRun{General: []string{askRunDir, askRunShell}, Shell: true}
			} else if c.Flags().Changed("run") || c.Flags().Changed("run-word") {
				if q.Run, err = askRunCarried(askRun, askRunWords, askRunTest, c.Flags().Changed("run-test"), askRunRole, c.Flags().Changed("run-role"), askRunSays, askRunMakes, askRunFlow, c.Flags().Changed("run-flow"), askRunFlowLines); err != nil {
					return err
				}
				q.Run.Cmd = askRunCmd
			}
			if c.Flags().Changed("follows") {
				if q.Run == nil {
					return fmt.Errorf("--follows files a run ask that follows a card: it goes with --run (R: on stdin)")
				}
				if q.Run.Follows, err = followsArg(askFollows); err != nil {
					return err
				}
			}
			if err := askFiles(c.Context(), st, &q, askFile, askOptionFile); err != nil {
				return err
			}
			if dflt != nil {
				q.AskDefault = dflt(time.Now())
			}
			ends(time.Now())
			var seq uint64
			if askNew {
				nb := askBead
				nb.Priority = defaultPriority
				if nb.Body == "-" {
					b, err := io.ReadAll(c.InOrStdin())
					if err != nil {
						return err
					}
					nb.Body = strings.TrimRight(string(b), "\n")
				}
				// One call, so one write: a server from before it knows
				// no such call and makes nothing.
				made, err := st.AskNew(c.Context(), nb, q, a.who())
				if err != nil {
					return err
				}
				b, seq = made.Bead, made.Ask
			} else if seq, err = st.AddAsk(c.Context(), b.ID, q, a.who()); err != nil {
				return err
			}
			out := map[string]any{"bead": b.ID, "ask": seq, "to": who}
			card, err := cardLink(c.Context(), st, who, b.ID, seq)
			if err != nil {
				return err
			}
			if card != "" {
				out["card"] = card
			}
			if askNew {
				out["created"] = true
			}
			// Where the yard queued a copy of it, by the rule the write
			// that stored it went by (store.AskReach).
			var also []string
			// What the yard stored of a secret ask: the names are its own,
			// from the source's declaration.
			var secret *store.AskSecret
			if q.Secret != nil {
				if secret, err = askedSecret(c.Context(), st, b.ID, seq); err != nil {
					return err
				}
				out["secret"] = secret
			}
			// What the yard stored of a run ask: the command in its own
			// form, which is what an approval runs.
			var run *store.AskRun
			if q.Run != nil {
				if run, err = askedRun(c.Context(), st, b.ID, seq); err != nil {
					return err
				}
				out["run"] = run
			}
			var depotPush *store.AskDepotPush
			if q.DepotPush != nil {
				if depotPush, err = askedDepotPush(c.Context(), st, b.ID, seq); err != nil {
					return err
				}
				out["depot_push"] = depotPush
			}
			if !strings.Contains(who, "@") && secret == nil && run == nil && depotPush == nil {
				peers, err := st.Peers(c.Context())
				if err != nil {
					return err
				}
				for _, t := range store.AskReach(peers, who, a.who()) {
					also = append(also, t.Address())
				}
				if len(also) > 0 {
					out["also"] = also
				}
			}
			return a.out(c.OutOrStdout(), out, func(w io.Writer) {
				if run != nil {
					on := fmt.Sprintf("ask %d on %s", seq, b.ID)
					if askNew {
						on = fmt.Sprintf("%s created; ask %d on it", b.ID, seq)
					}
					fmt.Fprintf(w, "%s for %s: to approve, %s\n", on, who, run.Command())
					return
				}
				if secret != nil {
					on := fmt.Sprintf("ask %d on %s", seq, b.ID)
					if askNew {
						on = fmt.Sprintf("%s created; ask %d on it", b.ID, seq)
					}
					if secret.Hook != "" {
						fmt.Fprintf(w, "%s for %s: a secret, the signing secret for the hook %s (POST /hooks/%s)\n", on, who, secret.Hook, secret.Hook)
						return
					}
					if secret.Login != "" {
						whose := "the"
						if secret.As != "" {
							whose = secret.As + "'s"
						}
						fmt.Fprintf(w, "%s for %s: a secret, %s for %s waiting login %s\n", on, who, secret.Names(), whose, secret.Login)
						return
					}
					if secret.User != "" {
						fmt.Fprintf(w, "%s for %s: a secret, %s, %s's own address in the source %s\n", on, who, secret.Names(), secret.User, secret.Source)
						return
					}
					if secret.Harness != "" {
						label := secret.Harness
						if h, ok := agents.Lookup(secret.Harness); ok && h.Label != "" {
							label = h.Label
						}
						fmt.Fprintf(w, "%s for %s: a secret, %s, the API key %s runs with on the operator's login, %s\n", on, who, secret.Names(), label, secret.KeyAskedFor())
						return
					}
					if secret.Crew != "" {
						fmt.Fprintf(w, "%s for %s: a secret, %s, for crew member %s in the source %s\n", on, who, secret.Names(), secret.Crew, secret.Source)
						return
					}
					if secret.As != "" {
						fmt.Fprintf(w, "%s for %s: a secret, %s of the source %s, as %s\n", on, who, secret.Names(), secret.Source, secret.As)
						return
					}
					fmt.Fprintf(w, "%s for %s: a secret, %s of the source %s\n", on, who, secret.Names(), secret.Source)
					return
				}
				if depotPush != nil {
					on := fmt.Sprintf("ask %d on %s", seq, b.ID)
					if askNew {
						on = fmt.Sprintf("%s created; ask %d on it", b.ID, seq)
					}
					verb := "on"
					if depotPush.Off {
						verb = "off"
					}
					fmt.Fprintf(w, "%s for %s: to approve, yardr bead answer %s %d --approve (turns push %s for depot %s)\n", on, who, b.ID, seq, verb, depotPush.Depot)
					return
				}
				printAsk(w, c.ErrOrStderr(), c.Context(), st, b.ID, seq)
				if card != "" {
					fmt.Fprintf(w, "card: %s\n", card)
				}
				if _, peer, outside := strings.Cut(who, "@"); outside {
					fmt.Fprintf(w, "ask for %s queued; the daemon delivers it, and yardr peer show %s lists it while it waits\n", who, peer)
				}
				switch {
				case askNew && len(also) > 0:
					fmt.Fprintf(w, "%s created; ask %d on it for %s; also queued for %s\n", b.ID, seq, who, strings.Join(also, ", "))
				case askNew:
					fmt.Fprintf(w, "%s created; ask %d on it for %s\n", b.ID, seq, who)
				case len(also) > 0:
					fmt.Fprintf(w, "ask %d on %s for %s; also queued for %s\n", seq, b.ID, who, strings.Join(also, ", "))
				}
			})
		},
	}
	ask.Flags().StringVar(&askTo, "to", "", "who must answer (default the yard's operator)")
	ask.Flags().StringArrayVar(&askContext, "context", nil, "what the question is about, a line (repeatable; write two to five, at least one; C: on stdin)")
	ask.Flags().StringArrayVar(&askOptions, "option", nil, "an option as \"<label>: <consequence>\" (repeatable; none wants words; O: on stdin)")
	ask.Flags().StringArrayVar(&askMoves, "move", nil, "where picking an option sends the bead at decide, one for each --option in the order written or none (repeatable)")
	ask.Flags().StringVar(&askRecommend, "recommend", "", "the recommended option's number or exact label (case ignored), or with --several a list of numbers or labels as Toast,2, with --why")
	ask.Flags().BoolVar(&askSeveral, "several", false, "the answer is one or more of the options, picked as a list: yardr bead answer <id> <ask> 1,3")
	ask.Flags().StringVar(&askDefault, "default", "", "with --by: the option the yard takes if nobody has answered by then, or with --several options as 1,3 (needs the ask_defaults setting on)")
	ask.Flags().StringVar(&askBy, "by", "", "with --default: when the yard takes it, a span from now (4h, 1d) or a time (15:04, RFC 3339)")
	ask.Flags().StringArrayVar(&askOptionFile, "option-file", nil, "a file for an option, \"<n>=<path>\": a picture or a longer text to pick between (repeatable, once for an option; the label must still say what it is)")
	ask.Flags().StringArrayVar(&askFile, "file", nil, "a file as context for the whole question, a before and an after (repeatable)")
	ask.Flags().StringArrayVar(&askUses, "uses", nil, "how many acts a pick of an option is good for, \"<n>=<count>\" (repeatable, once for an option)")
	ask.Flags().StringArrayVar(&askUntil, "until", nil, "until when a pick of an option is good, \"<n>=<time>\", a span from now (4h, 1d) or a time (15:04, RFC 3339) (repeatable, once for an option)")
	ask.Flags().StringVar(&askWhy, "why", "", "why the recommended option, in a line (W: on stdin)")
	ask.Flags().StringSliceVar(&askAbout, "about", nil, "the other beads the question is about")
	ask.Flags().StringVar(&askSecret, "secret", "", "ask for the credential of this declared source: answered with a value typed unseen, never with words")
	ask.Flags().StringVar(&askSecretHook, "secret-hook", "", "with --source: ask for the signing secret of this hook of a declared source: answered with a value typed unseen, kept in the hook's secret file")
	ask.Flags().StringVar(&askHookSource, "source", "", "with --secret-hook: the declared source the hook serves")
	ask.Flags().StringVar(&askSecretLogin, "secret-login", "", "ask for the input of the harness login waiting under this reference (its leader's input need names it): handed to the login, kept nowhere; with --as, the login is that user's own")
	ask.Flags().StringVar(&askForUser, "for-user", "", "with --secret: ask for this user's own address in the source (the variable its notify key names), kept in the user's env_file")
	ask.Flags().StringVar(&askForCrew, "for-crew", "", "with --secret: ask for this crew member's own credential in the source (the variables its credential names), kept in the crew member's env_file")
	ask.Flags().StringVar(&askAs, "as", "", "with --secret: ask for this user's own credential in the source (the names a call made as them reads), kept in the user's env_file; with --secret-login: the login is this user's own, and theirs to give")
	ask.Flags().StringVar(&askRun, "run", "", "propose this yardr command for the operator to approve, as it is typed: one the yard runs from a card (yardr bead ask --help; R: on stdin)")
	ask.Flags().StringVar(&askFollows, "follows", "", "with --run (R:): <ask>[:<option>], the card on the same bead this run ask follows, run after it on its approval or after that option's pick")
	ask.Flags().StringArrayVar(&askRunWords, "run-word", nil, "with a general run ask: one verbatim word of the command, in order, no line split and no quoting parsed (repeatable; G: on stdin): the yardmaster proposes any command no card fits, while general_cards stands true")
	ask.Flags().StringVar(&askRunShell, "run-shell", "", "with --run-dir: one /bin/sh line for a shell card, shown whole and unchecked (X: on stdin): the yardmaster proposes it while shell_cards stands true")
	ask.Flags().StringVar(&askRunDir, "run-dir", "", "with --run-shell: the absolute directory the shell card's line runs in (D: on stdin)")
	ask.Flags().StringVar(&askRunTest, "run-test", "", "with --run depot test <depot> or depot add (R:): the test command the ask proposes (T:), carried beside the command since --run quotes nothing")
	ask.Flags().StringVar(&askRunCmd, "run-cmd", "", "with --run group set <name> or group add <name> ... (R:): the whole cmd the ask proposes (E:), carried beside the command since --run quotes nothing")
	ask.Flags().StringVar(&askRunRole, "run-role", "", "with --run crew add <name> ... (R:): the file whose role text the ask carries beside the command, shown whole on the card")
	ask.Flags().StringArrayVar(&askRunSays, "run-says", nil, "with --run hook add <name> ... (R:): a says line the ask proposes (S:), repeatable in order, carried beside the command since a line needs spaces, -> and notes")
	ask.Flags().StringArrayVar(&askRunMakes, "run-makes", nil, "with --run hook add <name> ... (R:): a makes line the ask proposes (M:), repeatable in order, carried beside the command since a line needs spaces and ->")
	ask.Flags().StringVar(&askRunFlow, "run-flow", "", "with --run flow set <name> or flow set-stage <flow> <stage> (R:): the file whose flow or stage file text the ask carries beside the command, shown whole on the card")
	ask.Flags().StringArrayVar(&askRunFlowLines, "run-flow-line", nil, "with --run flow set <name> (R:): one line of the flow the ask carries (F: on stdin), repeatable in order, instead of --run-flow <file>")
	ask.Flags().StringVar(&askDepotPush, "depot-push", "", "turn this depot's push to its origin on as one decision for the operator to approve: YARDR_PUSH=origin in <depot>-assembly's cmd and the connector's helper in the depot's git config, carried out by the server")
	ask.Flags().StringVar(&askDepotPushOff, "depot-push-off", "", "turn this depot's push off as one decision for the operator to approve: the exact reverse of --depot-push for the depot")
	ask.Flags().StringSliceVar(&askEnv, "env", nil, "with --secret: only these variables of the source's credential (default the mint's inputs where the declaration names a mint, else every one it names)")
	ask.Flags().BoolVar(&askTakeBack, "take-back", false, "take an open ask back instead of asking: <id> <ask> <reason|-> (the asker's, the operator's, or a crew member passing a stage ask up)")
	ask.Flags().BoolVar(&askUse, "use", false, "record a use of a limited pick instead of asking: <id> <ask> <what|-> (the asker's or the operator's)")
	ask.Flags().BoolVar(&askNew, "new", false, "the question is about no bead: make one titled with it, and the ask on it, in one write")
	// The bead of --new, by bead create's flags and defaults.
	ask.Flags().StringVarP(&askBead.Body, "body", "b", "", "with --new: the bead's description (- reads stdin)")
	ask.Flags().StringVarP(&askBead.Depot, "depot", "d", "", "with --new: the depot the bead is of (default none: under no flow, in stage new)")
	ask.Flags().StringVarP(&askBead.Stage, "stage", "s", "", "with --new: place the bead in this stage as a task, routed as bead create's is (decide, for a depot's); default a question nothing routes")
	ask.Flags().StringSliceVarP(&askBead.Labels, "label", "l", nil, "with --new: the bead's labels")
	return ask
}

// cardLink is the address of the card ask seq on bead makes, for whoever
// asked to paste where the person reads: an ask of this yard to an operator,
// while the yard is connected to an edge, which opens the view to the
// operator alone (notify.CardLink). "" for any other.
func cardLink(ctx context.Context, st store.API, who, bead string, seq uint64) (string, error) {
	if strings.Contains(who, "@") {
		return "", nil
	}
	u, err := st.GetUser(ctx, who)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !u.IsOperator()) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return "", err
	}
	return notify.CardLink(settings, bead, seq), nil
}
