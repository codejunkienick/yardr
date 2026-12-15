package rpc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/telemetry"
	"yardr.dev/yardr/internal/yardkey"
)

// docs/api.md is what a program that is not yardr may rely on. This file is
// the same contract as a test: apiCalls and apiEvents name every call and
// event of the doc with the fields it promises, the test makes each call
// through a socket with the JSON the doc shows and checks that every
// promised field is there with its type, and the doc's sections on the
// calls and the events are made from what came back (TestAPIDoc). So a
// field renamed in the store fails here, and the doc cannot show a reply
// the server does not give.

// field is one promised field: where it is in the answer ("mail[].seq",
// "[].name", "" for the answer itself; "given{}.at" for the at of each
// value of the object given, whose keys are data), its type, and what it
// says. A type ending in "?" is of a field that is absent when it has
// nothing to say.
type field struct{ path, typ, says string }

// apiCall is one call of the doc. Its args are named as Calls names them;
// each of its requests is made, in order, and shown with its reply.
type apiCall struct {
	method   string
	says     string
	args     []field
	requests []string
	fields   []field
	after    string // said below the fields
}

const (
	// A letter is the same wherever it is read.
	letterSeq  = "the seq of the mail's event: what an acknowledgement goes through, and what `after` is compared with"
	letterRead = "whether its receiver acknowledged it"
)

func letter(prefix string) []field {
	var out []field
	for _, f := range sentLetter(prefix) {
		if f.path != prefix+"via" && f.path != prefix+"on" {
			out = append(out, f)
		}
	}
	return out
}

// exchangeLetter is a letter of an exchange: a letter as Conversation
// reads one but for the trusted name and the device, which the doc's one
// exchange holds none of; the after-words say they ride where they are.
func exchangeLetter(prefix string) []field {
	var out []field
	for _, f := range sentLetter(prefix) {
		if f.path != prefix+"as" && f.path != prefix+"via" && f.path != prefix+"on" {
			out = append(out, f)
		}
	}
	return out
}

// sentLetter is a letter where the user's own are read too (Conversation):
// one of those may have come through a device.
func sentLetter(prefix string) []field {
	return []field{
		{prefix + "seq", "number", letterSeq},
		{prefix + "at", "time", "when it was sent"},
		{prefix + "from", "string", "the sender: a crew member, a user, or `<name>@<peer>`"},
		{prefix + "to", "string", "the receiver, as `from`"},
		{prefix + "text", "string", "the mail"},
		{prefix + "read", "bool", letterRead},
		{prefix + "reactions", "array?", "the parties' emoji on the mail, by who put them, as [`React`](#react) put them; absent on mail without any"},
		{prefix + "reactions[].from", "string", "who put it: the sender or the receiver"},
		{prefix + "reactions[].emoji", "string", "which of 👍 👎 ❤️ 🎉 👀 ✅ it is"},
		{prefix + "as", "string?", "on mail from `<name>@<peer>` only: the user of this yard the link trusted that name as when the mail came, to be shown behind the sender, `josephine@north (as jo)`; absent on any other mail. Whom the links trust now is `trust` of [`Peers`](#peers)"},
		{prefix + "via", "string?", "the [device](#over-the-network) the mail was written through, to be shown behind the sender, `jo (via phone)`; absent on mail written on the yard's own machine"},
		{prefix + "on", "string?", "what the sender's client said its window showed when the mail was written, to be shown behind the sender and after `via`, `jo (via phone) (on Line · footplate · default · review)`; absent when it said nothing. Shown as stored, never checked"},
		{prefix + "files", "array?", "the files the mail carries, each an image, a page or a file, in the order it was sent with them; absent on mail without any"},
		{prefix + "files[].hash", "string", "the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes"},
		{prefix + "files[].type", "string", "what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page"},
		{prefix + "files[].name", "string?", "the file's base name as the sender gave it; absent on a paste and on a letter from before names"},
		{prefix + "files[].bytes", "number", "how many bytes it is"},
	}
}

// apiPNG is the image of the doc, one transparent pixel, as PutBlob takes
// it: in base64. apiPNGHash is its name.
const apiPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

var apiPNGHash = func() string {
	data, err := base64.StdEncoding.DecodeString(apiPNG)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}()

// apiPNGParts are the doc's image as PutBlobPart takes it: its first 40
// bytes, then the rest.
var apiPNGParts = func() []string {
	data, err := base64.StdEncoding.DecodeString(apiPNG)
	if err != nil {
		panic(err)
	}
	part := func(offset int, chunk []byte) string {
		return fmt.Sprintf(`{"hash":%q,"bytes":%d,"offset":%d,"data":%q}`, apiPNGHash, len(data), offset, base64.StdEncoding.EncodeToString(chunk))
	}
	return []string{part(0, data[:40]), part(40, data[40:])}
}()

// turnSays is what an ask's turn says, on a row of the queue and an ask of
// a bead.
const turnSays = "how many answers the ask has taken: every pick, words answer, put-aside, decline and take-back written on it, `0` for none. It only grows, and is the same while nothing is written on the ask, so it is what a guarded write names: [`AnswerAskExpected`](#answeraskexpected), [`DeferAskExpected`](#deferaskexpected) and [`DeclineAskExpected`](#declineaskexpected). A put-aside ask that came back stays at the turn of its put-aside. `0` on a question another yard asked, which takes no guarded write"

// guardIntro is what the three guarded writes share.
const guardIntro = "A guarded write names the turn the client read (`turn` of the ask in [`UserAsks`](#userasks) or [`Bead`](#bead)), and the yard checks it in the same write as the answer, after it has asked who may answer: when anyone has written on the ask since (a pick, words, a put-aside, a decline or a take-back, from any client), the call is refused with the code `conflict`, writes nothing, moves nothing and tells nobody, and the client reads the ask again before it asks its person again. A retry of a write that landed is refused so too, so a reply lost on the way is never an answer written twice. A caller the yard turns away is never told that anyone wrote: a bead it may not see is `not-found`, and an ask it may not answer is refused in the unguarded call's words, whatever turn it names. The ask's question, options, addressee and, on a card the yard put for a stage, its stage and stay are never rewritten under its seq, so `ask` with `turn` names what the person saw. Every other rule is the unguarded call's, and is refused with its own words and code `error`: what the ask takes, the weight's word, a stage card's own stage. A `bead@peer` is refused: a question another yard asked is answered with the unguarded call. A yard from before the guarded writes answers each as a method it does not have (`no such method`), and the unguarded calls refuse `turn` as an argument they do not have, so a client never falls back to an unguarded write: it says the yard is too old and answers nothing."

// A queue row is the same open and decided.
func queueRow(prefix string) []field {
	return append([]field{
		{prefix + "bead", "string", "the bead the question stands on: a handle, or `bead@peer` for a question another yard asked"},
		{prefix + "bead_title", "string", "the bead's title"},
		{prefix + "topic", "string", "the bead's topic: its first `topic:` label, `\"\"` when it has none"},
		{prefix + "ask", "number", "the ask's seq on its bead: what an answer names"},
		{prefix + "question", "string", "the question in one line, as a person would ask it"},
		{prefix + "asker", "string", "who asked: a name, or `name@peer` for a question another yard asked"},
		{prefix + "since", "time", "when the ask was written: how long it waits (as sent, for a question another yard asked)"},
		{prefix + "turn", "number", turnSays},
	}, weighed(prefix)...)
}

// weighed is a card's weight, on a row of the queue and an ask of a bead.
func weighed(prefix string) []field {
	return []field{
		{prefix + "weight", "array?", "the card's weight as the yard weighed it when it wrote the card, with every class of its follow-ons' while it waits (`follows` of [`Bead`](#bead)'s `asks[].run`): one entry a class, each a way approving it widens what the yard does ([weighty cards](#weighty-cards)). Absent on a routine card"},
		{prefix + "weight[].class", "string", "`credential`, `as-user`, `outside`, `code`, `trust` or `reads`. A later build may add a class: draw one a client does not know as weighty, with its line"},
		{prefix + "weight[].line", "string", "the yard's line for the class with what this card does, as a terminal card prints it after `WEIGHTY · <class>: `"},
	}
}

// showsCode marks a code card, on an open row of the queue and an ask of a bead.
func showsCode(prefix string) field {
	return field{prefix + "shows_code", "bool?", "`true` on a code card, an open ask the yard asked that shows a sign-in code it holds in memory: read the code with [`LoginCode`](#for-the-operator-alone) and show it, large and selectable, under the question, or the refusal in its place. The code is in no field of the ask. Absent on any other ask, and on a row that is no longer open"}
}

// openDefault is the default the yard takes of an ask that waits, on an open row
// of the queue: it says whether the yard will take the ask, so a client needs no
// rule of its own to draw it apart from the waits.
func openDefault(prefix string) []field {
	return []field{
		{prefix + "default", "array of number?", "the option the asker named for the yard to take if nobody answers by `default_at` (`yardr bead ask --default`), every one on an ask that takes several, in card order, **while the yard will take it**: such an ask is no wait, since the yard answers it itself and the agent that asked goes on with what it takes, so draw it quietly, apart from the ones that wait for the person, and count it in no \"N wait for you\". A person may still answer it. Absent on an ask that names no default, and on one that names a default the yard no longer takes: the yard dropped it when the operator switched `ask_defaults` off or its bead closed, and told it as a `noted` event by `yard`. That ask is a plain wait, and is drawn and counted as one"},
		{prefix + "default_at", "time?", "when the yard takes `default`; present with it. Where the daemon was not running at that time the yard takes the ask when it next runs, and until then the ask stays quiet"},
	}
}

// secretAsked is what a secret ask asks for, on a row of the queue.
func secretAsked(prefix string) []field {
	return []field{
		{prefix + "secret", "object?", "what a secret ask asks for, as `Bead` says it; absent on any other ask"},
		{prefix + "secret.source", "string", "the declared source the secret is the credential of; with `user`, `crew` or `as`, the source the address or credential is in; empty on a login or harness-key ask"},
		{prefix + "secret.env", "array of string", "the names to ask the person a value for; with a harness-key ask, variables in that harness kind's `login_env`"},
		{prefix + "secret.user", "string?", "the user whose own address in the source is asked for; absent on an ask for the source's credential"},
		{prefix + "secret.crew", "string?", "the crew member whose own credential in the source is asked for, or on a harness-key ask the crew member whose harness, not logged in, it is asked for (the key goes to the operator's key file of the kind, which every session on the operator's login reads); absent on any other secret ask"},
		{prefix + "secret.as", "string?", "with `login`, the user whose login that is; otherwise the user whose own credential in the source is asked for; absent on any other secret ask"},
		{prefix + "secret.login", "string?", "the waiting login the value goes to; with `as`, the login is that user's own; absent on any other secret ask"},
		{prefix + "secret.harness", "string?", "the harness kind whose API key is asked for; absent on any other secret ask"},
		{prefix + "secret.line", "string", "what the card says is asked for, in the yard's words"},
		{prefix + "secret.reach", "array of string?", "what the value reaches once it is given, in short lines under the line: where it lands, which reads use it, and which do not; absent on a harness-key ask and a waiting login's input, whose line already says where the value goes"},
		{prefix + "concealed", "bool?", "whether a secret ask's value is drawn hidden: false where the source marks every asked name as no secret; absent (concealed) on any other ask"},
	}
}

// runAsked is the command a run ask proposes, on a row of the queue.
func runAsked(prefix string) []field {
	return []field{
		{prefix + "run", "object?", "the command a run ask proposes, as `Bead` says it; absent on any other ask. The row carries the card's follow-ons as `follows` beside it, as `Bead` says them"},
		{prefix + "run.argv", "array of string", "the command in words, without the leading `yardr`. On a run ask that sets a setting, adds a source, sets up a connector, or applies a line with a depot or mappings named, a device of the current operator is told them, whoever the ask was put to. Any other device is told `[]`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card"},
		{prefix + "run.command", "string", "the command whole, as it is typed in a terminal. Never shorten it. On a run ask that sets a setting, adds a source, sets up a connector, or applies a line with a depot or mappings named, a device of the current operator is told it, whoever the ask was put to. Any other device is told `\"\"`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card"},
		{prefix + "run.does", "array of string", "what the command changes, in the yard's words"},
		{prefix + "run.back", "string", "the command that takes the change back"},
		{prefix + "run.back_by", "string?", "who may run it, as `Bead` says it; absent where that is anyone"},
	}
}

// depotPushAsked is the yard's operator-only card for turning one depot's
// push to its origin on or off.
func depotPushAsked(prefix string) []field {
	return []field{
		{prefix + "depot_push", "object?", "the yard's depot-push card; absent on any other ask, and on a device that is not the current operator's. The socket tells the whole card"},
		{prefix + "depot_push.depot", "string", "the depot whose push is changed"},
		{prefix + "depot_push.off", "bool?", "true when the card turns push off; absent when it turns push on"},
		{prefix + "depot_push.does", "array of string", "what approving changes and what stands now, in the yard's words"},
		{prefix + "depot_push.back", "string", "the filing that takes the change back"},
		{prefix + "depot_push.back_by", "string?", "who may file `back`, in words that stand before `can take it back`; absent where that is anyone"},
	}
}

// runFiles is the texts an open run ask carries beside argv, on a row of
// the queue. A decided ask's run carries them too; the yard of the test
// decides none that carries any, so the doc promises them on open rows.
func runFiles(prefix string) []field {
	return []field{{prefix + "run.files", "array?", "each text the ask carries beside `argv`, as `Bead` says it, on an open ask and a decided one alike; absent where it carries none, and on a device that is no operator's"}}
}

func queueCard(prefix string) []field {
	fields := queueRow(prefix)
	fields = append(fields, secretAsked(prefix)...)
	fields = append(fields, runAsked(prefix)...)
	return append(fields, depotPushAsked(prefix)...)
}

// A flow bead is the same on a stage, off the line and travelling with no
// line: the bead with its Arrivals row.
func flowBead(prefix string) []field {
	return []field{
		{prefix + "bead", "string", "the bead's handle"},
		{prefix + "title", "string", "the bead's title"},
		{prefix + "type", "string?", "the bead's type as the bead has it: `task` for a bead made with no type, `train` for a train, `wagon` for a wagon, another name where its maker gave one; absent where the bead has none"},
		{prefix + "train", "string?", "the handle of the train the bead is a child of: the train a wagon travels with; absent where the bead is no train's child, a train's own row included, since a train is never a child"},
		{prefix + "expected", "string", "the expected arrival as the yard prints it: the usual range, one span when both ends agree, `—` where the yard serves none, or the bead is blocked by an open bead"},
		{prefix + "remark", "string", "held (`held by <name>` where the yard knows who holds the bead), stalled, blocked by an open bead, waits for a person, late (`late by 40m`: how far past its usual time, in the yard's span format; plain `late` where the yard cannot tell by how much), in that order; `\"\"` when there is none"},
		{prefix + "tone", "string", "`red` for a hold and a stall, `amber` for a block, a wait and a late mark, `none` with no remark"},
		{prefix + "held_by", "string?", "who holds a held bead, as the remark names them: the person who held it, the agent of the session or the crew member whose pane held it, `yard` where the yard held it itself, `peer:<name>` where the outcome a linked yard sent back held it. Absent where the bead is not held, and where the yard does not know who held it (a hold from before it kept the holder): the remark is then `held`"},
		{prefix + "working", "bool", "an agent's or a command's session claimed it; a manual group's claim is a person's turn and no work"},
		{prefix + "worker", "string?", "who works it, as `yardr session list` shows the claiming session: the runner with the agent's name or pid; absent where no session claimed it, and on a manual group's claim"},
		{prefix + "group", "string?", "the group working it, as the claiming session recorded it at claim; absent wherever no worker can be named, including where no session claimed it and on a manual group's claim"},
		{prefix + "kind", "string?", "the harness kind the claiming session started with (`claude`, `codex`, ...), as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none (an exec or peer claim, or a session from before kinds were recorded)"},
		{prefix + "model", "string?", "the model the claiming session started with, as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none"},
		{prefix + "entered_stage_at", "time?", "when the bead entered its stage, as an RFC 3339 time; absent where no session claimed it, and where the stay has no clock"},
	}
}

// A crew member is the same in the list and alone.
func crewMember(prefix string) []field {
	return []field{
		{prefix + "name", "string", "the name mail to the crew member is addressed to"},
		{prefix + "enabled", "bool", "whether the yard keeps a session of it running"},
		{prefix + "state", "string", "`stopped`, `running` or `failed`"},
		{prefix + "status", "string?", "what a running session does, as the daemon last saw it: `working`, `idle`, `blocked` (it waits at a prompt only a person in its pane can answer) or `unknown`; absent when none runs or the daemon has not looked yet"},
		{prefix + "started_at", "time?", "when the running session started"},
		{prefix + "model", "string?", "the model its config names; absent when it names none, and the harness's own is then used"},
		{prefix + "kind", "string?", "the harness kind its config names (`claude`, `codex`, ...); absent when it names none, and the yard's `default_kind` is then used"},
		{prefix + "login_screen", "bool?", "`true` while the running session's harness is not logged in, whether its pane shows the harness's login screen or the harness answered a nudge that it is not logged in; it reads no mail until the harness is logged in; `status` may read `idle` or `blocked` there, and a client says \"not logged in\" instead, as `yardr chat` does. Absent while it does not, and while no session runs"},
		{prefix + "login_led", "bool?", "`true` while the yard leads a login for the session: it asked the operator how to log in, and the operator answers at their asks ([`UserAsks`](#userasks)) until the login is made and the session starts again. Absent otherwise. Only the session the yard asked for says it: another session of the same harness that is not logged in is logged in by the same login, and says only `login_screen`"},
	}
}

// A waiting row is the same in Waiting and alone in BeadMoves.
func waitingRow(prefix string) []field {
	return []field{
		{prefix + "bead", "string", "the bead's handle"},
		{prefix + "title", "string", "the bead's title"},
		{prefix + "depot", "string?", "the depot it is worked in; absent where it has none"},
		{prefix + "stage", "string", "where it stands"},
		{prefix + "group", "string", "the manual group whose stage it is"},
		{prefix + "since", "time", "when the bead last changed: about when it began to wait"},
		{prefix + "revision", "string", "the bead's revision when the row was read: a move is checked against it, and one made from a row the bead has changed since is refused"},
		{prefix + "actions", "array", "the moves offered to the person, in `yardr review`'s order; empty where `flow_error` stands"},
		{prefix + "actions[].kind", "string", "`done`, which reports an outcome the flow names, or `advance`, which sends the bead to a stage by hand"},
		{prefix + "actions[].label", "string", "the move in the yard's words, as `yardr review` prints it (`done: move to review`, `changes: send back to draft (note required)`): show it as it is"},
		{prefix + "actions[].outcome", "string?", "the outcome a `done` move reports; absent on `advance`"},
		{prefix + "actions[].to", "string", "the stage the move enters"},
		{prefix + "actions[].note_required", "bool?", "`true` where the move needs a note saying what should change: a move back to an earlier stage, but for the return to a question's asker, whose answer is on the bead already; absent otherwise"},
		{prefix + "actions[].terminal", "bool?", "`true` where entering the stage closes the bead; absent otherwise"},
	}
}

var apiCalls = []apiCall{
	{
		method:   "Head",
		says:     "The seq of the newest event, `0` in a yard that has none. Read it before the rest, then follow the stream from after it: what happens while you read comes again from the stream.",
		requests: []string{`{}`},
		fields:   []field{{"", "number", "the seq"}},
	},
	{
		method:   "Settings",
		says:     "The yard's operator setting, when set, its description in the operator's words, and its caps on a file; to the devices of an operator, also the operator's words to their agents whether the yard is a hosted one and whether shell cards may be filed. `yardr chat` reads the operator only to name them when the current name is not a user of the yard; a client can omit this call when it already knows who it is for and sends no file.",
		requests: []string{`{}`},
		fields: []field{
			{"operator", "string?", "the user name of the operator an ask with no `--to` goes to (one of the users whose role is `operator`); absent when the yard has not set one"},
			{"operator_style", "string?", "how the operator asked agents to work with them: `guide`, `show`, `work` or `report`; absent when the operator has not set one, and to a device of any user who is not an operator"},
			{"operator_note", "string?", "the one line the operator asked agents to know about them; absent as `operator_style` is"},
			{"hosted", "string?", "`true` where the yard is a hosted one, which the hosting service made and runs (its provisioner writes it when it makes the yard, [configuration.md](configuration.md#settings)); `false` or absent where its operator runs the yard. Absent too to a device of any user who is not an operator, whatever the yard is. Only `true` says the yard is hosted"},
			{"shell_cards", "string?", "`true` where the yardmaster may file a shell card, which a device of the operator turns on and off with [`SetSwitch`](#setswitch); `false` or absent where it may not. Absent too to a device of any user who is not an operator"},
			{"yard_description", "string?", "the yard's description in the operator's words, two or three sentences; absent when the operator has not set one"},
			{"yardmaster", "string?", "the name of the yard's yardmaster, the crew member that `ask_the_yardmaster` writes to; absent when the yard has not set one"},
			{"blob_max_bytes", "string?", "the most bytes `PutBlob` takes, and the most a file may be that is put with `PutBlobPart`, a whole number in a string; absent when the yard has not set one, and the cap is then 8388608 (8 MiB)"},
			{"files_max", "string", "how many files one mail or note may carry, a whole number in a string; the yard's own count, so a client needs no copy of the number"},
		},
		after: "The operator's words are what every session of an agent reads when it starts (`yardr prime`), so the socket tells them to whoever calls, and every other setting with them. Over the network a device is told these keys alone: the words, `hosted` and `shell_cards` to a device of an operator and to no other, and to none in a yard with no operator; `yard_description` and `yardmaster` to every device. A `setting_changed` in a device's stream has its `value` only for a key the device is told; for any other it has the `key` and no `value`.\n\n" +
			"`hosted` is how a client down the link from the edge learns which yard it has reached: a hosted yard takes `GiveSecret` there from the operator's device for every secret, and any other yard for every secret when the call came sealed and for a harness login's code alone when it came plain; either takes a member's own sign-in code from their sealed device ([TLS is yours](#tls-is-yours-and-the-clients-rule)).",
	},
	{
		method:   "Users",
		says:     "The users of the yard, by name and role.",
		requests: []string{`{}`},
		fields: []field{
			{"[].name", "string", "the name mail to the user is addressed to"},
			{"[].role", "string?", "the user's role: `operator` or `member`; absent reads as `member`"},
			{"[].cursor", "number", "the user's mail is read through this seq"},
			{"[].notification_cursor", "number", "the same for the user's notifications"},
		},
		after: "The reply carries each user whole, as `curl` shows it, but only the table above is promised. The rest is yardr's own, and a client ignores what it does not know. " +
			"Over the network a device is sent the records without two fields of the operator's configuration: `env_file`, the file the user's address is read from, and `last_push.error`, the words of a send that found that file unfit, which name it. " +
			"That holds for the user's own device too. A device of an operator is sent both ([over the network](#over-the-network)).",
	},
	{
		method:   "GetUser",
		says:     "One user. It is how a client learns whether the name it runs as is a user of the yard (see [Who you are](#who-you-are)): one that is not is answered with the error `not-found`.",
		args:     []field{{"name", "string", "the user"}},
		requests: []string{`{"name":"jo"}`},
		fields: []field{
			{"name", "string", "the name"},
			{"role", "string?", "the user's role: `operator` or `member`; absent reads as `member`"},
			{"cursor", "number", "the user's mail is read through this seq"},
			{"notification_cursor", "number", "the same for the user's notifications"},
		},
		after: "The record is the one [`Users`](#users) lists, and it is sent as `Users` sends it: over the network without `env_file` and `last_push.error`, unless the device is an operator's. A device that is no operator's gets its own record without them too.",
	},
	{
		method:   "Crew",
		says:     "The crew, running or not, by name.",
		requests: []string{`{}`},
		fields:   crewMember("[]."),
		after: "Mail to a crew member that is not running is kept, and read when it next starts. A session whose harness is not logged in reads none either: " +
			"`login_screen` says it, and `login_led` that the yard leads the login. Both change with no change to the crew member's definition: read `Crew` again on a `crew_login` event, as on any other whose kind begins `crew_`.\n\n" +
			"The reply carries each crew member whole, as `curl` shows it, but only the table above is promised. `model` and `kind` are what a client reads of the config. The rest is yardr's own, and a client ignores what it does not know. " +
			"Over the network a device is sent the records without the operator's configuration: `dir`, the directory the crew member runs in; every key of `config` but `kind`, `model`, `provider`, `trust`, `greet`, `for`, `open_threads`, `set_state` and `mail_peers`, which leaves out the files and commands it names; " +
			"and the handles of its sessions (`handle`, `starting` and `left`, in the member and in each of its `conversations`), which name that directory too. " +
			"A device of an operator is sent all of it ([over the network](#over-the-network)).",
	},
	{
		method:   "GetCrew",
		says:     "One crew member, as `Crew` lists it; the error `not-found` for a name the crew does not have.",
		args:     []field{{"name", "string", "the crew member"}},
		requests: []string{`{"name":"yardmaster"}`, `{"name":"signalman"}`},
		fields:   crewMember(""),
		after:    "The record is the one [`Crew`](#crew) lists, and it is sent as `Crew` sends it: over the network without `dir`, the files and commands of `config` and the handles of its sessions, unless the device is an operator's.",
	},
	{
		method:   "Peers",
		says:     "The linked yards, by name, each with the roster it last said: whom of that yard this one may see and write to. A client lists each entry as `<name>@<peer>`, which is what `Conversation` and the events call them.",
		requests: []string{`{}`},
		fields: []field{
			{"[].name", "string", "this yard's name for the link: the `<peer>` of an address"},
			{"[].send", "array of string", "the kinds of message the link carries out; mail can be written to the peer's roster only when `mail` is among them"},
			{"[].receive", "array of string", "the kinds it takes in"},
			{"[].said", "object?", "what the peer last said of itself; absent for a yard that has not said, which exposes nobody"},
			{"[].said.at", "time", "when this yard heard it"},
			{"[].said.roster", "array?", "whom the peer exposes; absent when nobody"},
			{"[].said.roster[].name", "string", "the `<name>` of the address"},
			{"[].said.roster[].kind", "string", "`crew` or `user`"},
			{"[].said.roster[].role", "string?", "one line of what they do, in the peer's words: text from another yard, to be shown as text and nothing else"},
			{"[].said.roster[].mail", "bool", "whether the peer's side of the link takes mail for them"},
			{"[].trust", "object?", "the names of the peer's roster the operator trusts as a user of this yard (`yardr peer allow north --trust josephine@north=jo`, [peers.md](peers.md#trusting-a-name-as-a-person-of-this-yard)): each key a `<name>` of the roster, its value, a string, the user. Mail from `<name>@<peer>` is that user speaking, and [`Conversation`](#conversation) with the user has it ([chat.md](chat.md#a-name-trusted-as-a-user-of-this-yard)). Absent when the link trusts nobody"},
		},
		after: "A roster changes with no event of its own, and so does `trust`: read `Peers` again on any event whose kind begins `peer_`. That is `peer_allowed` when the operator gives or takes a grant and `peer_trust_dropped` when the peer's roster has the name no more. A grant also goes with its user, on `user_removed`.\n\n" +
			"The reply carries the link whole, as `curl` shows it: `reach` ([a user's asks are also sent to the name](peers.md#reach-a-users-asks-are-also-sent-to-the-name)), `key`, the counts and the rest are in it too, but only the table above is promised. The rest is yardr's own, and a client ignores what it does not know.",
	},
	{
		method: "UserInbox",
		says:   "The mail to a user: the unread, oldest first, then the read, newest first. Only the user reads their inbox, and an operator reads any user's.",
		args: []field{
			{"name", "string", "the user"},
			{"limit", "number", "at most this many letters, the unread first; `0` is all"},
			{"actor", "string", "who reads: the user's name, or an operator's; left out, the user"},
		},
		requests: []string{`{"name":"jo","limit":10,"actor":"jo"}`},
		fields: append(letter("mail[]."),
			field{"unread", "number", "all the unread, shown or not"},
			field{"last", "number", "the seq of the newest unread, `0` when none is"},
			field{"from", "array of string", "who the unread are from, in the order they first wrote"},
		),
	},
	{
		method:   "PutBlob",
		says:     "Gives the yard a file, so that mail or a note can carry it. `Mail`, `MailPeer` and `AddNote` name files by the hash this answers, each with a name; `yardr bead note --file` attaches a blob to a note. The bytes go in the JSON of the call, in base64. What kind it is is read from the bytes themselves: a PNG or a JPEG is an image, HTML a page, anything else a file. One over the yard's cap is refused (`blob_max_bytes` of `Settings`). The yard keeps a file once, under the SHA-256 of its bytes: putting the same bytes again answers the same and stores nothing new. A file no mail or note names is removed by `yardr store prune`, though not within an hour of being put, so put it when the mail or note is about to be written, and put it again when that was longer ago.",
		args:     []field{{"data", "string", "the file's bytes, in base64 (the standard alphabet, padded)"}},
		requests: []string{`{"data":"` + apiPNG + `"}`},
		fields: []field{
			{"hash", "string", "the file's name: the SHA-256 of its bytes, in hex"},
			{"type", "string", "what the bytes say"},
			{"bytes", "number", "how many bytes it is"},
		},
	},
	{
		method: "PutBlobPart",
		says:   "Gives the yard a file in parts, each part one call, as `PutBlob` gives it whole. A client uses it when a whole `PutBlob` would pass 1 MiB, which is the bound on a call through the edge: `PutBlob` carries the file in base64, a third larger than the file, in one call. A file of up to the yard's cap (`blob_max_bytes` of `Settings`) goes in parts of at most 384 KiB of raw bytes, which leaves room for the base64 and the link's frame. Every part names the file by the SHA-256 of the whole of it and its size, and says where it starts in it.",
		args: []field{
			{"hash", "string", "the SHA-256 of the whole file, in lowercase hex: the name `PutBlob` would answer for its bytes"},
			{"bytes", "number", "how many bytes the whole file is, from 1 to the yard's cap; the same in every part of it"},
			{"offset", "number", "where this part starts in the file, from 0"},
			{"data", "string", "this part's bytes, in base64 (the standard alphabet, padded); at most 384 KiB of them"},
		},
		requests: apiPNGParts,
		fields: []field{
			{"received", "number", "how many bytes of the file the yard holds from its start, which is where the next part starts"},
			{"blob", "object?", "the file as `PutBlob` answers for it, with the part that makes the file whole; absent in the answer to any other part"},
			{"blob.hash", "string", "the file's name: the SHA-256 of its bytes, in hex"},
			{"blob.type", "string", "what the bytes say"},
			{"blob.bytes", "number", "how many bytes it is"},
		},
		after: "The yard keeps what it is sent of a file, for each user and hash, until the file is whole. A part that starts where the bytes it holds end is added to them. A part that lies within them is a resend: it is answered with how many the yard holds and nothing is written, so a part sent again after its answer was lost does no harm. A part with no `data` is a resend too, and is how a client asks where the yard is: send one at `offset` 0. Any other part is refused, with the number of bytes held in the words, and the client sends the part that starts there. A part that would run past `bytes` is refused. A file over the yard's cap is refused at its first part, in the words `PutBlob` refuses one in.\n\n" +
			"When the bytes held are the whole file, the yard checks their SHA-256 against `hash`. If they differ, the yard drops what it held of the file and refuses the part, and the client sends the file again from `offset` 0. If they match, the file is kept as [`PutBlob`](#putblob) keeps one, its kind read from the bytes, and the answer carries its `blob`. A file no mail or note names is pruned, though not within an hour of the last part. What the yard holds of a file that no part has been added to for an hour is removed, and the client then sends it again from `offset` 0.\n\n" +
			"A yard from before `PutBlobPart` answers it as a method it does not have (`no such method`), and a client has no way there to put a file past 1 MiB through the edge.",
	},
	{
		method: "Mail",
		says:   "Sends mail to a crew member or a user of this yard. It answers nothing; the mail is then a `mail` event in the stream. A text over one mail's size is sent as numbered mails, each led by a line `(1/3)` that says which of how many it is, as [`yardr chat`](chat.md#a-long-text) sends a long text; past 16 mails it is refused.",
		args: []field{
			{"to", "string", "the receiver's name"},
			{"text", "string", "the mail; a text over 4096 bytes is sent as numbered parts, up to 16 (about 64 KB). It may be empty when the mail carries a file"},
			{"actor", "string", "who sends it: the user's name"},
			{"files", "array of object", "the files the mail carries, at most 64: each `{hash, name}`, the hash as `PutBlob` answered it with the file's base name. Left out, the mail carries none. One the yard does not hold, or a name no letter may carry, refuses the mail. On a text sent as several mails, the files go with the first alone"},
			{"on", "string", "one short line from the sending client of what its window showed as the mail was written, such as `Line · footplate · default · review`; every reader shows it behind the sender, after `via`: `jo (via phone) (on Line · footplate · default · review)`. Left out, the mail says nothing of the kind. The yard records it and decides nothing by it: a line break in it becomes a space and a parenthesis a bracket, so that it cannot close the mark it stands in and open another, and one over 200 bytes is dropped while the mail still goes. On a text sent as several mails, each carries it"},
		},
		requests: []string{`{"to":"yardmaster","text":"Thanks. Land it.","actor":"jo","on":"Line · footplate · default · review"}`,
			`{"to":"yardmaster","text":"Paint the fence like this.","actor":"jo","files":[{"hash":"` + apiPNGHash + `","name":"fence.png"}]}`},
	},
	{
		method: "MailPeer",
		says:   "Queues mail to one of a linked yard, `<to>@<peer>`. It is refused when the link does not carry mail out. The answer is the message as it waits in the outbox for the peer.",
		args: []field{
			{"to", "string", "the receiver's name in the peer's yard"},
			{"peer", "string", "this yard's name for the link"},
			{"text", "string", "the mail"},
			{"actor", "string", "who sends it: the user's name"},
			{"files", "array of object", "the files the mail carries, each `{hash, name}` as for `Mail`; `text` may then be empty. Each crosses to the peer as a message of kind `file` before the mail. Refused, with nothing queued, when the link does not carry `file` out, when the peer's yardr has not said it understands `file`, and when a file is over `peer_file_max_bytes`"},
		},
		requests: []string{`{"to":"clerk","peer":"north","text":"Is the ledger closed?","actor":"jo"}`},
		fields: []field{
			{"peer", "string", "the link it waits for"},
			{"kind", "string", "`mail`"},
			{"at", "time", "when it was queued"},
		},
		after: "Where it stands afterwards is `delivery` in the conversation.",
	},
	{
		method: "React",
		says:   "Puts the party's reaction on the mail `seq`: one of 👍 👎 ❤️ 🎉 👀 ✅, or `\"\"` to take it away. Only the letter's sender or receiver may react, and only mail its sender wrote takes one. One party holds one reaction: a new one replaces the old one. It answers nothing; the reaction is then a `reaction` event in the stream, and `reactions` on the letter in [`UserInbox`](#userinbox) and [`Conversation`](#conversation).",
		args: []field{
			{"seq", "number", "the seq of the mail's event"},
			{"emoji", "string", "one of 👍 👎 ❤️ 🎉 👀 ✅; `\"\"` takes the party's reaction away"},
			{"actor", "string", "who reacts: the user's name"},
		},
		requests: []string{`{"seq":%d,"emoji":"🎉","actor":"jo"}`},
	},
	{
		method: "Conversation",
		says:   "The mail between two parties, both directions, oldest first: what `yardr mail --with <name>` prints. A user of this yard has one history, whatever name they wrote under: when a party is a user, the conversation has also the mail between the other party and each name of a linked yard that the link [trusts as that user](peers.md#trusting-a-name-as-a-person-of-this-yard), in the same order and the same pages, so a client joins nothing itself. Asking again with the last seq seen costs what is new. A long conversation is read from its newest end, a page at a time: with `limit` alone first, then with `limit` and, as `before`, the `seq` of the oldest letter of the page before, for as long as the reply says `more`.",
		args: []field{
			{"a", "string", "one party: the user"},
			{"b", "string", "the other: a crew member, a user, or `<name>@<peer>` for one of a linked yard. As `<name>@<peer>` it is the mail with that address alone, trusted or not"},
			{"after", "number", "leave out what is not newer than this seq; `0` for all"},
			{"limit", "number", "at most this many: the newest of what `after` and `before` leave, oldest first as ever; `0` for all"},
			{"before", "number", "leave out what is not older than this seq; `0` for none left out"},
		},
		requests: []string{`{"a":"jo","b":"yardmaster","after":0}`, `{"a":"jo","b":"yardmaster","limit":2}`, `{"a":"jo","b":"clerk@north","after":0}`, `{"a":"jo","b":"josephine@north","after":0}`},
		fields: append(sentLetter("[]."),
			field{"[].delivery", "string?", "on mail to a linked yard only, whose reading of it this yard never learns of: `queued` while it waits here for the peer, `sent` once the peer has it, `failed` when it was given up"},
		),
		after: "`more`, beside `result` in the reply and not in it, is `true` when `limit` left out mail older than the oldest letter answered (and newer than `after`, when that is given). It is absent otherwise: on the oldest page, and on every call without `limit`.\n\n" +
			"A letter of a trusted name says how it went, and is otherwise a letter like any other. What the user wrote under the name has the address as its `from`, and `as` when the link trusted the name as it came: the letter from `josephine@north` above, which jo wrote to the yardmaster from there. Its `read` is its receiver's, as ever. What was written to the name has the address as its `to`, and a `delivery` in place of a reading. Neither is in the user's inbox in this yard: [`UserInbox`](#userinbox) counts and lists none of it, no `mail` event of it is to the user, and [`AckUserInbox`](#ackuserinbox) through its seq marks none of it. So a client counts unread from the inbox and the events, as before, and never from `read` of a conversation.\n\n" +
			"The letters go by what the link said of the name when the mail was logged: a grant taken back later keeps them in the user's conversation, and what the name writes afterwards, or is written, is the name's alone (`b` as `<name>@<peer>`). Mail from before the grant is in it too, without `as`. Mail of a yard that is linked no more is in neither.",
	},
	{
		// Before AckUserInbox, so the letter it names is still unread and
		// the acknowledgement is an event of its own.
		method: "AckUserMail",
		says:   "Marks the user's single mail read: the named letter alone, where [`AckUserInbox`](#ackuserinbox) through it would take older unread with it. It answers nothing; when the letter was newly marked it is a `mail_read` event in the stream, naming the letter in `seq`. Only the user acknowledges their inbox, and an operator any user's.",
		args: []field{
			{"user", "string", "the user"},
			{"seq", "number", "the seq of the letter read"},
			{"actor", "string", "who acknowledges: the user's name, or an operator's; left out, the user"},
		},
		requests: []string{`{"user":"jo","seq":%d,"actor":"jo"}`},
	},
	{
		method: "AckUserInbox",
		says:   "Marks the user's mail read through a seq. It answers nothing; when mail was in between it is a `mail_read` event in the stream. Only the user acknowledges their inbox, and an operator any user's.",
		args: []field{
			{"name", "string", "the user"},
			{"through", "number", "the seq of the newest letter shown"},
			{"actor", "string", "who acknowledges: the user's name, or an operator's; left out, the user"},
		},
		requests: []string{`{"name":"jo","through":%d,"actor":"jo"}`},
	},
	{
		method: "UserNotifications",
		says:   "What the yard reports to a user, apart from every conversation: the events the user subscribed to, oldest first. Only the user reads their notifications, and an operator reads any user's.",
		args: []field{
			{"name", "string", "the user"},
			{"limit", "number", "at most this many; `0` is all the inbox keeps"},
			{"actor", "string", "who reads: the user's name, or an operator's; left out, the user"},
		},
		requests: []string{`{"name":"jo","limit":0,"actor":"jo"}`},
		fields: []field{
			{"notifications[].seq", "number", "the seq of the event it tells of"},
			{"notifications[].at", "time", "when that happened"},
			{"notifications[].kind", "string", "the event's kind"},
			{"notifications[].bead", "string?", "the bead it is about, when it is about one"},
			{"notifications[].text", "string", "the whole of it in one line"},
			{"notifications[].read", "bool", "whether the user acknowledged it"},
			{"unread", "number", "all the unread, shown or not"},
			{"last", "number", "the seq of the newest unread"},
		},
	},
	{
		method: "AckUserNotifications",
		says:   "Marks the user's notifications read through a seq: a position of its own, which the mail's does not move. It answers nothing; it is a `notifications_read` event in the stream. Only the user acknowledges their notifications, and an operator any user's.",
		args: []field{
			{"name", "string", "the user"},
			{"through", "number", "the seq of the newest notification shown"},
			{"actor", "string", "who acknowledges: the user's name, or an operator's; left out, the user"},
		},
		requests: []string{`{"name":"jo","through":%d,"actor":"jo"}`},
	},
	{
		method:   "UserAsks",
		says:     "The person's decisions: every open ask addressed to them, on beads the viewer may see in any stage and of any type, the journal of a crew member among them (where the yard asks the operator how to log its harness in), and from the linked yards, oldest first, with what they have dealt with beside it. Only the user reads their queue, and an operator reads any user's. A question another yard asked stands as `bead@peer`, placed by when this yard took it; answered, put aside or declined here it is among the decided by what this yard knows of it, since the answer lands in the other yard. It is not `yardr review`'s queue, which walks beads in manual stages by bead age. A device's viewer is always its user.",
		args:     []field{{"name", "string", "the user"}, {"actor", "string", "who reads: the user's name, or an operator's; left out, the user"}, {"viewer", "string", "who reads the queue; a device's viewer is its user; left out, the yard itself"}},
		requests: []string{`{"name":"jo","actor":"jo","viewer":"jo"}`},
		fields: append(append(append(queueCard("open[]."), runFiles("open[].")...), append(append(queueCard("decided[]."), runFiles("decided[].")...), showsCode("open[]."))...),
			openDefault("open[].")[0], openDefault("open[].")[1],
			field{"decided[].given", "array of string?", "the names a secret ask was given values for, which reads \"gave `<names>`\"; absent on any other ask"},
			field{"decided[].ran", "object?", "the command the yard ran when a run ask was approved, which reads \"approved, ran: `<command>`\"; or the carrying out of a depot-push card, which reads \"approved, to be carried out\", \"approved, ran\" or \"approved, failed\". Absent on any other ask and on an ask that was declined or put aside. A depot-push card and its `ran` are told only to a device of the current operator; other devices are told neither"},
			field{"decided[].ran.argv", "array of string", "the command that ran, in words: the one the ask proposed. On a run ask that set a setting, added a source or set up a connector, a device of the current operator is told them, whoever the ask was put to. Any other device is told `[]`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. A depot-push card and its `ran` are absent for devices of nonoperators. The socket tells the whole result"},
			field{"decided[].ran.result", "string", "what the command printed; on a run ask the server carries out (a line or connector apply, a connector setup) not yet carried out, or a depot-push ask, `approved, to be carried out`, and afterwards what the carrying out printed. A run ask's result and a depot-push result are told to a device of the current operator alone, whoever the ask was put to ([over the network](#over-the-network)); any other device is told `\"\"`, and so is every device of a yard with no operator. The socket tells the whole result"},
			field{"decided[].ran.pending_reason", "string?", "while an approved member invite or removal is still owed after a signed 429 or 503, why the edge refused its report, in the edge's words. It is cleared when the report lands or the carrying out fails, and is told to a device of the current operator alone; other devices are told none"},
			field{"decided[].state", "string", "`answered`, `put aside`, `declined` or `taken back`. A later build may add a state: one a client does not know is still not open, and is shown by its word"},
			field{"decided[].option", "number?", "the picked option's number; absent on a words answer, an aside ask, a declined one and one taken back"},
			field{"decided[].option_label", "string?", "the picked option's label; absent with `option`"},
			field{"decided[].several", "bool?", "`true` on an ask that took one or more picks, as `asks[].several` of [`Bead`](#bead); absent on any other ask"},
			field{"decided[].recommended", "array of number?", "every option the asker recommended, in card order, when there were two or more, as `asks[].recommended` of [`Bead`](#bead); absent otherwise"},
			field{"decided[].picks", "array of number?", "every option picked, in card order, when there are two or more; `option` is the first. Absent for one pick"},
			field{"decided[].pick_labels", "array of string?", "the labels of `picks`, in the same order, since a decided row carries no options; absent with `picks`"},
			field{"decided[].default", "array of number?", "the option the asker named for the yard to take if nobody answered by `default_at` (`yardr bead ask --default`), every one on an ask that took several, in card order; the ask's, whether the yard took it or a person answered first. On a put-aside ask only while the yard will take it, as on `open[]`. Absent on an ask with no default"},
			field{"decided[].default_at", "time?", "when the yard was to take `default`; present with it"},
			field{"decided[].by_default", "bool?", "`true` when the answer that stands is the yard's, taken by default at its time and no person's: show it as taken by default, not as picked. A person's later pick takes it away. Absent otherwise"},
			field{"decided[].answered_at", "time?", "when the yard took it: the time of the answer that stands, which is later than `default_at` where the daemon was not running at that time. Present with `by_default`, so a client draws \"taken at 15:04\" from this row alone, and absent where the answer is a person's"},
			field{"decided[].words", "string?", "what went with the pick, the words answer, or why the question is declined or taken back; for a question another yard asked that ended there, how it ended; for one put aside there, `put aside in <peer>'s yard until <when>`; absent when there are none"},
			field{"decided[].by", "string?", "who took the ask back, its asker or the operator: it reads \"taken back by `<by>`: `<words>`\", and is no answer of the person. Absent on every other state, and on a question another yard took back, whose `words` say where"},
			field{"decided[].return_at", "time?", "when a put-aside ask comes back, here or in the yard that asked it; absent otherwise"},
			field{"decided[].delivered", "array of number?", "on an answered mapping ask (`identity`), the `seq`s of the hook events its pick released from the messages the card held, oldest first: `HookPayload` reads each whole. Absent on any other ask, and on a mapping ask whose card held nothing or ended with no pick of the person's (a sender mapped by hand, ignored, or a pick of nobody or you decide)"},
		),
		after: "Read it again on every `noted` event: a question asked, answered, put aside, declined or taken back, and the asker's next note, all arrive as `noted`. A put-aside ask also comes back on its own after 24 hours, with no event: its decided entry carries `return_at`, so read again then. The ask the yard will take the default of needs no read at its `default_at`: the yard answers it then, which arrives as `noted` by `yard`. Where the yard drops the default instead, so that the ask is a plain wait from then on with no `default` on its row, that arrives as `noted` by `yard` too, with `ask` and no `note`: in the write that switches `ask_defaults` off, once for each bead whose asks lose their default, and in the write that closes a bead, beside its `closed`. An answer to a question another yard asked that did not land arrives as `noted` by `yard`: the question is open again, or decided with how it ended there, and the person has mail from `yard` that says which.",
	},
	{
		method:   "UserOpenAsks",
		says:     "The open questions of [`UserAsks`](#userasks) alone: every open ask addressed to the person, oldest first, shaped as that call shapes it, without the decided history. A client that only needs what waits for the person reads this and downloads no decided bytes; one that shows what they dealt with reads `UserAsks`. Only the user reads their queue, and an operator reads any user's. A device's viewer is always its user. A yard from before this call answers it as a method it does not have (`no such method`), and the client reads `UserAsks` there instead.",
		args:     []field{{"name", "string", "the user"}, {"actor", "string", "who reads: the user's name, or an operator's; left out, the user"}, {"viewer", "string", "who reads the queue; a device's viewer is its user; left out, the yard itself"}},
		requests: []string{`{"name":"jo","actor":"jo","viewer":"jo"}`},
		fields:   append(append(append(queueCard("open[]."), runFiles("open[].")...), showsCode("open[].")), openDefault("open[].")...),
		after:    "Read it again on every `noted` event, as [`UserAsks`](#userasks): a question asked, answered, put aside, declined or taken back arrives as `noted`. A put-aside ask also comes back on its own after 24 hours with no event, open again: read again then, as for [`UserAsks`](#userasks). The ask the yard will take the default of needs no read at its `default_at`, as there: its answer and its drop of the default arrive as `noted`.",
	},
	{
		method:   "Waiting",
		says:     "The beads parked for the person, longest waiting first, each with the moves they may make of it: open beads in a stage a manual group works, the person one of its members where the group lists any, past the first stage of the flow that governs the bead, so that a backlog, where beads start, is never here. It is the part of `yardr review`'s queue that is the person's to move, with the same moves in the same words. Only the user reads their queue, and an operator any user's. A device's viewer is always its user.",
		args:     []field{{"name", "string", "the user"}, {"actor", "string", "who reads: the user's name, or an operator's; left out, the user"}, {"viewer", "string", "who reads the queue: it holds no bead they may not see; a device's viewer is its user; left out, the yard itself"}},
		requests: []string{`{"name":"jo","actor":"jo","viewer":"jo"}`},
		fields:   waitingRow("[]."),
		after: "A bead stands in one list only, with one exception, and these are the cases that leave it out. While an open ask to the person that waits stands on it, it is among their decisions ([`UserAsks`](#userasks)) and not here. The exception is an ask the yard will take the default of. It is no wait, and `default` on its row in `UserAsks` says which. Its bead stays here with its moves, and the ask stands beside it among the decisions, drawn quietly, until the yard takes the default or drops it. In a group of several members, once the person has answered, put aside or declined an ask to them on it, it is another member's move now. An open ask to them that the yard will take the default of keeps it theirs to answer meanwhile. An ask its asker took back is no answer of the person, and does not take the bead from their list. A held bead, and one in a stage its flow lacks, are faults to mend and not moves to make, and are never here, whatever stage they stand in: a bead that is both parked and held stands here when the hold is lifted and not before, though `yardr review` lists it with its hold marked.\n\n" +
			"A row may carry two fields more, which the example does not show. `flow_error` says why the bead's flow does not resolve: `actions` is then empty, as no move exists until the flow is fixed, and the bead is shown all the same, so that it is not lost. `template_error` says why entering the stage put no ask for its people, where that ask would stand; the bead still moves by hand, and `actions` are its moves.\n\n" +
			"Read it again on every event that carries a bead, `noted` among them, and on the events without one that move its inputs: `group_set`, `group_renamed` and `group_removed`, `route_added`, `route_set` and `route_removed`, `flow_set`, `flow_removed`, `flow_pointer_set` and `flow_pointer_cleared`, `depot_updated` and `depot_removed`, and `setting_changed` whose `key` is `operator`. A put-aside ask also comes back on its own after 24 hours, with no event, and takes its bead from this list with it: read again then, as for [`UserAsks`](#userasks). So does an ask whose default the yard drops, which arrives as `noted` by `yard`, with `ask` and no `note`, so that no read at its `default_at` is needed. The yard's answer by default arrives as `noted` too.",
	},
	{
		method: "BeadMoves",
		says:   "One bead's moves for the person: the same row [`Waiting`](#waiting) gives, with a flow's first stage served too. Answers `null` when the bead has no row for the person: closed, held, non-work, stranded in a stage its flow lacks, not in a manual stage of theirs, carrying an open ask to them that waits, answered with another member left, missing, or hidden from the viewer. Only the user reads their own, and an operator any user's. A device's viewer is always its user.",
		args: []field{
			{"bead", "string", "the bead"},
			{"name", "string", "the user"},
			{"actor", "string", "who reads: the user's name, or an operator's; left out, the user"},
			{"viewer", "string", "who reads the bead: a bead they may not see answers `null`, never an error naming it; a device's viewer is its user; left out, the yard itself"},
		},
		requests: []string{`{"bead":"yd-notes","name":"jo","actor":"jo","viewer":"jo"}`},
		fields:   waitingRow(""),
		after: "Every rule of [`Waiting`](#waiting) holds here, except that a bead at its flow's first stage is served too where the person is a member of its stage's manual group (or the group lists none). So a bead detail view can offer a person the moves of a bead in `backlog` or `triage` without putting every first-stage bead into their `Waiting` list. A bead the viewer may not see, or one that does not exist, answers `null` rather than `not-found`.\n\n" +
			"`flow_error` and `template_error` ride on the row as in [`Waiting`](#waiting). Read it again on the same events as [`Waiting`](#waiting) for this bead.",
	},
	{
		method: "Cards",
		says:   "The person's decisions as one card model, so a client draws every kind of them without telling the calls apart: each open ask addressed to them, of any kind (a question, a stage's card, a run, a secret, a depot push, a mapping, a pairing), as [`UserAsks`](#userasks) lists it; each bead parked for them, as [`Waiting`](#waiting) lists it; and, in an operator's list, each app preview waiting for approval. Each card says what it is (`kind`), where it stands (`state`), the guard its write names (`turn`, `held` or `revision`), and what the caller may do with it (`actions`), each action one write of this page that [`ActCard`](#actcard) makes. It is a translation over those calls, with their gates: only the user reads their queue, and an operator any user's. In another user's queue a parked bead stands as the reader's own card on it, the one [`GetCard`](#getcard) and [`ActCard`](#actcard) read by its `id`, and is left out where the reader has no moves of it. Each card stands in the `state` asked for as it was read: an ask decided between the queue's read and its own is left out. Over the network the cards are an operator's device's alone, as the device's user, and offer no approval and no preview, which the device makes by their own calls; any other device reads [`UserAsks`](#userasks), [`Waiting`](#waiting) and [`Bead`](#bead), which the listener shapes for it.",
		args: []field{
			{"user", "string", "the user"},
			{"state", "string", "`open` (left out, the same), `decided` or `all`; open cards come first, the asks, then the parked beads, then the previews, and the decided follow, newest first"},
			{"kinds", "array of string", "the families kept: `ask`, `move` and `preview`; left out, all three"},
			{"limit", "number", "the most cards answered; left out, `0`: no limit"},
			{"actor", "string", "who reads: the user's name, or an operator's; left out, the user"},
			{"viewer", "string", "who reads the cards: no bead they may not see stands among them; a device's viewer is its user; left out, the yard itself"},
		},
		requests: []string{`{"user":"jo","kinds":["move"],"actor":"jo","viewer":"jo"}`, `{"user":"jo","state":"decided","kinds":["ask"],"limit":1,"actor":"jo","viewer":"jo"}`},
		fields: []field{
			{"[].id", "string", "what names the card to [`GetCard`](#getcard) and [`ActCard`](#actcard): `ask:<bead>:<seq>`, `move:<bead>` or `preview:<app>`"},
			{"[].kind", "string", "`ask`, `stage_ask`, `run`, `secret`, `depot_push`, `identity`, `pairing`, `move` or `preview`. A later build may add a kind: one a client does not know is drawn by its `title` and `actions`"},
			{"[].state", "string", "an ask's state as [`Bead`](#bead) tells it, `carrying` or `failed` for an approval the yard carries out or whose carrying out failed; `open` on a parked bead; on a preview `open`, `answered` once approved and `declined` once refused"},
			{"[].turn", "number", "an ask's `turn`, which a guarded write names; `0` on any other card"},
			{"[].revision", "string?", "a parked bead's revision, or a preview's proposal, which a write on it must name; absent on an ask"},
			{"[].bead", "string", "the bead the card stands on"},
			{"[].bead_title", "string", "the bead's title"},
			{"[].stage", "string", "the stage the bead stands in"},
			{"[].to", "string", "whose decision it is"},
			{"[].since", "time", "when it began to wait"},
			{"[].title", "string", "the card's headline: an ask's question, a bead's title, a preview's app"},
			{"[].summary", "string", "the card's line beneath, in the yard's words. An ask card that carries follow-ons has them as `follows`, each with its `ask`, `option`, `command`, `does` and `weight` as `Bead` says them, and its `weight` is the strongest of them all"},
			{"[].moves", "array?", "a parked bead's moves, as `actions` of its [`Waiting`](#waiting) row; absent on any other card"},
			{"[].group", "string?", "the manual group whose stage it is, on a parked bead's card; absent on any other"},
			{"[].actions", "array", "what the caller may do with the card; empty where nothing"},
			{"[].actions[].action", "string", "the write: `pick`, `words`, `defer`, `decline`, `take_back`, `approve`, `give_secret`, `move`, `approve_preview` or `refuse_preview`"},
			{"[].actions[].label", "string", "a label for its button"},
			{"[].actions[].moves", "array?", "on `move`, the moves the caller makes, one of which the write names"},
			{"[].default", "array of number?", "the option the yard takes if nobody answers by `default_at`, on an ask card open or decided, as `asks[].default` of [`Bead`](#bead) says it: on an open ask only while the yard will take it, so a card with it is drawn quietly, apart from the ones that wait, and one without it is a plain wait"},
			{"[].default_at", "time?", "when the yard takes `default`; present with it"},
			{"[].decision.by_default", "bool?", "`true` when the answer that stands is the yard's, taken by default and no person's. Its card offers `pick`, labelled `Change`, while its bead is open, and none once the bead is closed, since the default stands. A pick drawn at the turn of the card read before the yard took the default is refused as `conflict`. Absent otherwise"},
			{"[].decision.answered_at", "time?", "when the yard took the default: the answer's own time, later than `default_at` where the daemon was not running at that time. Present with `by_default`"},
		},
		after: "An ask's card carries its blocks as [`Bead`](#bead) tells the ask: `context` (and `says` on a run card), `options` with `recommend` and `why` (an option's `file` is its picture or text as a ref, as `Bead` tells it), `files`, the ask's context files as refs, and `several` and `recommended` where it takes several picks (each recommended option is marked in the `pick` action's `options` too, with its `file`), `about`, `secret`, `run`, `ran`, `depot_push` and `identity` (whose `held` count stands at `held` too), with `weight`, `weighty`, `strong` and `fields`, the inputs an approval takes, and `decision`, what was done with an ask that is not open, with `picks` and `pick_labels` where it was answered with several. A preview's carries its row as `app`. An action carries what its write takes: `options`, numbered as the pick names them, `fields`, `moves`, `requires_words`, `requires_weighed` (send `weighed` once the person passed the weight) and `operator_only`. A question another yard asked stands among them with no action: it is answered by its own calls. Read it again on the events of the calls it is made of.",
	},
	{
		method: "GetCard",
		says:   "One card of [`Cards`](#cards) by its `id`, with its bead's `body`. A `move:<bead>` card is the bead's moves for the caller, as [`BeadMoves`](#beadmoves) reads them. A card that stands no more is `not-found`; an `id` of no card's shape is refused by its shape.",
		args: []field{
			{"id", "string", "the card's `id`"},
			{"actor", "string", "who reads: whose actions the card offers"},
			{"viewer", "string", "who reads the card: a bead they may not see is `not-found`; a device's viewer is its user; left out, the yard itself"},
		},
		requests: []string{`{"id":"ask:yd-greet:%d","actor":"jo","viewer":"jo"}`},
		fields: []field{
			{"id", "string", "as in [`Cards`](#cards)"},
			{"kind", "string", "as in [`Cards`](#cards)"},
			{"state", "string", "as in [`Cards`](#cards)"},
			{"turn", "number", "the ask's `turn`"},
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"asker", "string", "who asked"},
			{"title", "string", "the question"},
			{"context", "array of string", "what the question is about"},
			{"options", "array", "the options, in order"},
			{"actions[].action", "string", "as in [`Cards`](#cards)"},
			{"actions[].options[].number", "number?", "on `pick`, the number the write names"},
		},
	},
	{
		method: "MoveBead",
		says:   "Makes one move [`BeadMoves`](#beadmoves) offers the person, with its note, from the revision its row was read at, and nothing else. Exactly one of `outcome` (a `done` action) and `to` (an `advance` action) names the move, as the row's action names it. The yard refuses, with nothing written, a stale revision, a move not among the ones the row offers the person, a note missing where the move needs one, and both or neither of `outcome` and `to`. The note goes with the move in the same write, so a refused move leaves none behind. The answer names the bead, the stage it entered, and whether it closed.",
		args: []field{
			{"bead", "string", "the bead"},
			{"outcome", "string", "the outcome a `done` move reports, as `actions[].outcome` of its `BeadMoves` or `Waiting` row; left out on an advance move"},
			{"to", "string", "the stage an `advance` move enters, as `actions[].to` of its `BeadMoves` or `Waiting` row; left out on a done move"},
			{"note", "string", "what goes with the move, in the same write; left out where the note line is empty. A move whose action says `note_required` is refused without words"},
			{"revision", "string", "the bead's revision when its `BeadMoves` or `Waiting` row was read, as `revision` of the row"},
			{"actor", "string", "who moves it: the user's name"},
		},
		requests: []string{`{"bead":"yd-notes","outcome":"done","note":"read on the train: the notes are good to publish","revision":"%s","actor":"jo"}`},
		fields: []field{
			{"bead", "string", "the bead"},
			{"stage", "string", "the stage the move entered"},
			{"closed", "bool?", "`true` where entering the stage closed the bead; absent otherwise"},
		},
		after: "[`BeadMoves`](#beadmoves) is the whole of what is offered, read for the person who moves the bead: a bead with no row offers no move here. A bead at its flow's first stage is moved as any other where the person is a member of its stage's manual group; it is only left out of the [`Waiting`](#waiting) list. A held bead, and one in a stage its flow lacks, have no row and cannot be moved with this call, though the store refuses no move for a held bead by its own calls: release the hold, or mend the flow (`yardr review` offers a stranded bead its move to the first stage there), read `BeadMoves` again, and then move. One carrying an open ask to the person that waits, and one the person has answered with another member left are not offered either: the first is answered at its ask, and the second is the other member's to move. A bead whose only open ask to the person is one the yard will take the default of is offered its moves. A row whose `flow_error` stands offers no move, and the refusal says why the flow does not resolve.\n\n" +
			"Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else, another member of the bead's stage group included, is refused with no call made and nothing written; on the socket it is the caller's word, as for [`AnswerAsk`](#answerask). Either way the offered moves are rebuilt for that actor, and inside the write the stage group's members are judged again, so a non-member's move is refused as not offered to them. The move is then an `advanced` event in the stream: read `Waiting` or `BeadMoves` again on it. When the call ends without a reply (the yard went away), the move may have run: say \"the yard did not answer; read the bead again\", never that the bead moved, and read `Waiting`, `BeadMoves` and [`Bead`](#bead) again; making the same move twice by hand is refused by the revision, not by remembering.",
	},
	{
		method:   "Bead",
		says:     "One bead whole: body, stage, status, labels, notes, its asks with their options, recommendation and state, its stage moves, who works it now, and for each about-bead its id, title and stage. On a `bead@peer` ref, a question another yard asked, the view is synthesized from what that yard carried: its title, stage, topic and labels, its body under one first line saying the bead lives in the other yard and at which stage, no notes, the asks whole with their state as this yard knows it, and the about-beads as carried.",
		args:     []field{{"bead", "string", "the bead: a handle, or `bead@peer` for a question another yard asked"}, {"viewer", "string", "who reads it: what they may not see reads as missing; left out, the yard itself, which sees every bead"}},
		requests: []string{`{"bead":"yd-links","viewer":"jo"}`, `{"bead":"yd-ledger@north"}`, `{"bead":"yd-crm"}`, `{"bead":"%s","viewer":"jo"}`, `{"bead":"%s","viewer":"jo"}`},
		fields: []field{
			{"id", "string", "the bead's handle, or `bead@peer` for a question another yard asked"},
			{"title", "string", "the bead's title"},
			{"body", "string", "the bead's body; on a `bead@peer`, one first line saying the bead lives in the other yard and at which stage, then the body as carried"},
			{"stage", "string", "the bead's stage"},
			{"status", "string?", "the bead's status: `open` or `closed`. A pick changes the default the yard took only while the bead is `open`: once it is `closed` the default stands and the yard refuses the pick, so a client offers no `Change` on an ask taken by default, as [`Cards`](#cards) offers none. Absent on a `bead@peer`, whose bead's status this yard is not told"},
			{"topic", "string", "the bead's topic: its first `topic:` label, `\"\"` when it has none"},
			{"labels", "array of string", "the bead's labels"},
			{"rounds", "object?", "the stages the bead has reached, each with the rounds counted for it: how many times an outcome brought the bead back to a stage it had been in (a reviewer's `changes`, a failed landing), a same-stage outcome included. A stage reached for the first time reads `0`, and a move by hand (`yardr bead advance --to`) adds none. Absent on a bead from before the record, and on a `bead@peer`"},
			{"visited", "array of string?", "the stages the bead reached, first visit order, at most 64. Kept as history for a bead from before rounds were recorded. Absent on a `bead@peer`"},
			{"moves", "array?", "the bead's recorded stage moves still in the event log, oldest first, at most 100: the stages each left and entered and when, with the outcome that moved it where one did. Absent when none remain, and on a `bead@peer`"},
			{"moves[].from", "string", "the stage the move left"},
			{"moves[].to", "string", "the stage the move entered"},
			{"moves[].at", "time", "when the move was made"},
			{"moves[].outcome", "string?", "the outcome that moved the bead, as the flow names it; absent on a move by hand"},
			{"moves[].instead_of", "string?", "the stage a round limit kept the bead from, which `to` stands in for; absent where no limit sent the bead on"},
			{"now", "object?", "the live session, if any, and the latest event still in the log. Absent when neither remains, and on a `bead@peer`"},
			{"now.session", "object?", "the live session working the bead; absent where none is"},
			{"now.session.group", "string", "the group the session works for"},
			{"now.session.kind", "string", "the harness kind the session started with"},
			{"now.session.model", "string", "the model the session started with"},
			{"now.session.state", "string", "the session's state: `starting` or `running`"},
			{"now.session.started_at", "time", "when the session started"},
			{"now.activity", "object?", "the bead's latest recorded activity: its newest event still in the log, with its bare kind and time and no content. Absent when no event remains"},
			{"now.activity.kind", "string", "the kind of the bead's newest event"},
			{"now.activity.at", "time", "when the bead's newest event was written"},
			{"page_from", "string?", "on a published page bead, the bead that published it; absent otherwise"},
			{"notes[].seq", "number", "the note's seq"},
			{"notes[].kind", "string", "the note's kind: `note`, `journal` or `handoff`"},
			{"notes[].author", "string", "who wrote it"},
			{"notes[].text", "string", "the note"},
			{"notes[].at", "time", "when it was written"},
			{"notes[].via", "string?", "the [device](#over-the-network) the note was written through; absent on a note written on the yard's own machine"},
			{"notes[].files", "array?", "the files the note carries, each an image, a page or a file, in the order it was written with them; absent on a note without any"},
			{"notes[].files[].hash", "string", "the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes"},
			{"notes[].files[].type", "string", "what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page"},
			{"notes[].files[].name", "string?", "the file's base name as the sender gave it; absent on a paste and on a letter from before names"},
			{"notes[].files[].bytes", "number", "how many bytes it is"},
			{"notes[].ref", "string?", "the bead this note points at: the publishing bead on a page version, or the page bead on a publish or comment pointer note; absent otherwise"},
			{"asks[].ask", "number", "the ask note's seq: what an answer names"},
			{"asks[].to", "string", "who must answer"},
			{"asks[].asker", "string", "who asked: a name, or `name@peer` for a question another yard asked"},
			{"asks[].since", "time", "when the ask was written (as sent, for a question another yard asked)"},
			{"asks[].question", "string", "the question in one line, as a person would ask it"},
			{"asks[].context", "array of string", "what the question is about, two to five lines"},
			{"asks[].says", "array of string?", "a run ask's annotations (`yardr bead ask --says`), each `<who> says: <line>`, kept out of `context`, whose lines a client heads with the asker's name; on any other ask they end `context`"},
			{"asks[].options", "array", "the options in order, `you decide` last, except on a card the yard puts for a stage, which offers its own options alone (one put before still ends in it); none wants words"},
			{"asks[].options[].label", "string", "the option's label"},
			{"asks[].options[].consequence", "string", "what picking it does, in a line; an option with a limit ends in it, as `(good once)`"},
			{"asks[].options[].uses", "number?", "how many acts a pick of the option is good for (`yardr bead ask --uses`); absent on an option with no count. The yard records no use of it"},
			{"asks[].options[].until", "time?", "when a pick of the option stops being good (`yardr bead ask --until`): from then a pick of it is refused. Absent on an option with no end"},
			{"asks[].options[].file", "object?", "the picture or text the option carries (`yardr bead ask --option-file`), as the yard holds it: `hash`, `type`, `bytes` and `name`, as `notes[].files[]` has them. `GET /blobs/<hash>` answers the bytes, and `GET /blobs/<hash>/<name>` under its name. Draw it by `type`: `image/png` and `image/jpeg` a picture, `text/plain; charset=utf-8` a text to show, any other type, `text/html` included, a link to open. Read a text's first 64 KiB, as the web card does. A client that does not know the field draws the label and the line alone, which stay the option's own words; absent on an option with none, and on `you decide`"},
			{"asks[].files", "array?", "the ask's context files, a before and an after (`yardr bead ask --file`), each as `asks[].options[].file`; absent on an ask with none. Files stay in the yard that asks: a question another yard asked carries none"},
			{"asks[].recommend", "number?", "the recommended option's number; absent when nothing is recommended"},
			{"asks[].why", "string?", "why the recommended option, in a line; absent with `recommend`; one why for every recommended option of an ask that takes several"},
			{"asks[].several", "bool?", "`true` on an ask that takes one or more picks (`yardr bead ask --several`): draw a box for each option and answer with `picks`. A client that does not know it draws the ask as a plain one and answers with one pick, which is valid; absent on any other ask"},
			{"asks[].recommended", "array of number?", "every recommended option's number, in card order, when there are two or more; `recommend` is the first of them. Absent for one recommended option or none"},
			{"asks[].picks", "array of number?", "every option the current answer picked, in card order, when there are two or more; `option` is the first. Absent for one pick and for no answer"},
			{"asks[].default", "array of number?", "the option the asker named for the yard to take if nobody answers by `default_at` (`yardr bead ask --default`), every one on an ask that takes several, in card order. On an ask that is open or put aside it is there only while the yard will take it, as on `open[]` of [`UserAsks`](#userasks): the ask is no wait then, and a plain wait where the yard dropped the default, as it does when the bead closes. Once the ask is answered it is the ask's own, whether the yard took it or a person answered first, and a person may change the pick after, while the bead is open. Absent on an ask with no default, and on a question another yard asked"},
			{"asks[].default_at", "time?", "when the yard takes `default` if the ask is still open; present with it. An ask with a default is told to nobody: it stands in the person's queue and is pushed to no phone, source or client, so a client draws it quietly, with this time"},
			{"asks[].by_default", "bool?", "`true` when the answer that stands (`option`, `picks`) is the yard's, taken by default at its time and no person's; a person's later pick takes it away, and a pick drawn from a card read before the yard took it is refused as `conflict`. Absent otherwise"},
			{"asks[].answered_at", "time?", "when the yard took the default: the time of the answer that stands, later than `default_at` where the daemon was not running at that time. Present with `by_default`, absent where the answer is a person's"},
			{"asks[].about", "array?", "the other beads the question is about; absent when there are none"},
			{"asks[].about[].id", "string", "the bead's handle"},
			{"asks[].about[].title", "string", "the bead's title"},
			{"asks[].about[].stage", "string", "the bead's stage"},
			{"asks[].state", "string", "`open`, `answered`, `put aside`, `declined` or `taken back`. One a client does not know is not open: it takes no answer"},
			{"asks[].option", "number?", "the picked option's number; absent until one is picked"},
			{"asks[].words", "string?", "what went with the pick, the words answer, or why the question is declined or taken back; on a question another yard asked, how it ended or stands put aside there; absent when there are none"},
			{"asks[].by", "string?", "who took the ask back, its asker or the operator; absent on every other state"},
			{"asks[].return_at", "time?", "when a put-aside ask comes back, here or in the yard that asked it; absent otherwise"},
			{"asks[].delivered", "array of number?", "on an answered mapping ask (`identity`), the `seq`s of the hook events its pick released from the messages the card held, oldest first: `HookPayload` reads each whole. Absent on any other ask, and on a mapping ask whose card held nothing or ended with no pick of the person's"},
			{"asks[].turn", "number", turnSays},
			{"asks[].picks_before", "number?", "how many picks there were before the current one, so a client can say \"changed\"; absent when there were none"},
			weighed("asks[].")[0], weighed("asks[].")[1], weighed("asks[].")[2], showsCode("asks[]."),
			{"asks[].secret", "object?", "what a secret ask asks for; absent on any other ask. Such an ask has no options and takes no words: show it with a field that does not echo, and answer it with [`GiveSecret`](#for-the-operator-alone). `AnswerAsk` refuses a pick and words on it, and `DeclineAsk` words"},
			{"asks[].secret.source", "string", "the declared source the secret is the credential of; with `user`, `crew` or `as`, the source the address or credential is in; empty on a login or harness-key ask"},
			{"asks[].secret.env", "array of string", "the names to ask the person a value for, each a variable of the source's credential; with `user`, the one variable the source reads of a user's file; with `crew`, variables of the source's credential; with `as`, the names a call as that user mints or uses; on a login ask, the one name the input is asked for; on a harness-key ask, variables of the kind's `login_env`"},
			{"asks[].secret.user", "string?", "the user whose own address in the source is asked for (`yardr bead ask --secret <source> --for-user <user>`): the value goes to a file of that user's, and is theirs to give or the operator's. Absent on an ask for the source's credential. A client needs nothing new for it: the field, the call and `line` are the same"},
			{"asks[].secret.crew", "string?", "the crew member whose own credential in the source is asked for, or on a harness-key ask the crew member whose harness, not logged in, it is asked for; the value is the operator's to give. A source credential goes to a file of that crew member's and takes effect when the crew member next starts; a harness key goes to the operator's key file of the kind, which every session on the operator's login reads, and restarts the sessions of that kind on that login whose harness is not logged in (at its login screen, or answering a nudge that it is not) when given. Absent on any other secret ask"},
			{"asks[].secret.as", "string?", "with `login`, the user whose login that is; otherwise the user whose own credential in the source is asked for (`yardr bead ask --secret <source> --as <user>`): the value goes to a file of that user's, and is theirs to give or the operator's. Absent on any other secret ask. A client needs nothing new for it: the field, the call and `line` are the same"},
			{"asks[].secret.login", "string?", "the waiting login the value goes to (`yardr bead ask --secret-login <login>`): the reference the login's leader printed in its input need, handed the value and kept nowhere; with `as`, the login is that user's own and theirs to give. Absent on any other secret ask. A client needs nothing new for it: the field, the call and `line` are the same"},
			{"asks[].secret.harness", "string?", "the harness kind whose API key is asked for; absent on any other secret ask"},
			{"asks[].secret.line", "string", "what the card says is asked for, in the yard's words and never the asker's: the names, the source, and where the source's calls go; with `user`, whose address it is and the command that tells them through the source; with `crew`, whose credential it is, that the env_file line is the one written, and when it takes effect; with `as`, whose credential it is and that a call made as them reads it; with `login`, the waiting login the value goes to, and whose it is where `as` names a user; with `harness`, whose API key it is and when it takes effect. Show it as it is"},
			{"asks[].secret.reach", "array of string?", "what the value reaches once it is given, in short lines under the line: where it lands, which reads use it, and which do not. Absent on a harness-key ask and a waiting login's input, whose line already says where the value goes"},
			{"asks[].concealed", "bool?", "whether a secret ask's value is drawn hidden: false where the source marks every asked name as no secret, which is shown with a field that echoes; absent (concealed) on any other ask"},
			{"asks[].given", "array of string?", "the names a secret ask was given values for, which reads \"gave `<names>`\"; absent on any other ask and until it is given"},
			{"asks[].depot_push", "object?", "the yard's depot-push card for turning one depot's push to its HTTPS origin on or off. Absent on any other ask, and on a device that is not the current operator's; the socket tells the whole card. It has no options and takes no words: `AnswerAsk` refuses a pick and words on it, and it is approved with [`ApproveAsk`](#for-the-operator-alone), by the operator, at the yard or from a device of the operator. Approval carries the change out after the call; it never runs `git push`"},
			{"asks[].depot_push.depot", "string", "the depot whose push is changed"},
			{"asks[].depot_push.off", "bool?", "true when the card turns push off; absent when it turns push on"},
			{"asks[].depot_push.does", "array of string", "what approving changes and what stands now, in the yard's words"},
			{"asks[].depot_push.back", "string", "the filing that takes the change back"},
			{"asks[].depot_push.back_by", "string?", "who may file `back`, in words that stand before `can take it back`; absent where that is anyone"},
			{"asks[].run", "object?", "the command a run ask proposes: one yardr command that is the operator's to give, which the yard runs when the operator approves the ask. Absent on any other ask. Such an ask has no options and takes no words: `AnswerAsk` refuses a pick and words on it, `DeferAsk` and `DeclineAsk` take it as any ask, and it is approved with [`ApproveAsk`](#for-the-operator-alone), by the operator: at the yard (`yardr bead answer <bead> <ask> --approve`, with `--value <name>=<value>` where the card asks for values in the clear), or from a device of the operator. A strong card ([weighty cards](#weighty-cards)) is approved from a device as any weighty card is; the bead page approves it only on a hosted yard, under a fresh sign-in. A command that is a user's own (`subscribe <user> yardr`, `user set <user> tell=<parts>`, `user key <user> <source>`, `user device pair <user> <device>`) is approved at the yard by the one it was asked of, that user or the operator. All of `run` is the yard's, made when the ask was written, and none of it the asker's: show it apart from `question` and `context`, which are the asker's words, and draw those as plain text. A run ask, or an option of a question, may carry follow-ons, run asks filed to follow it (`yardr bead ask --follows <ask>[:<option>]`): while it waits they are its `follows`, an array beside `run`, each with the follow-on's own `ask`, the `option` whose pick runs it (absent under a run ask), its `command` and `argv`, its `general` words where it is a general run card (an operator's response carries them and a member's omits them), its `does` and its own `weight`, in the order they run, and the card's `weight` holds every class of theirs. A client that approves or picks such a card shows each command whole and numbered under the card's own, after \"then, on approval:\", and sends how many it showed as `shown`. A follow-on is no card of its own while its lead waits: it is absent from [`UserAsks`](#userasks), stands in `asks` beside its lead, and is not approved alone; once the lead is answered one still open is a card of its own."},
			{"asks[].run.argv", "array of string", "the command in words, without the leading `yardr`, as the yard parsed it. On a run ask that sets a setting, adds a source, sets up a connector, or applies a line with a depot or mappings named, told to a device of the operator alone ([over the network](#over-the-network)): `[]` on any other device's card, and on every device's of a yard with no operator. The socket tells the whole card"},
			{"asks[].run.command", "string", "the command whole, as it is typed in a terminal and as it would run. Never shorten it: a view that cannot show it whole says where the ask can be read instead. On a run ask that sets a setting, adds a source, sets up a connector, or applies a line with a depot or mappings named, told to a device of the operator alone ([over the network](#over-the-network)): `\"\"` on any other device's card, and on every device's of a yard with no operator. The socket tells the whole card"},
			{"asks[].run.does", "array of string", "what the command changes and what is there now, in the yard's words, a sentence each, with what it names as the yard knows it"},
			{"asks[].run.back", "string", "the command that takes the change back"},
			{"asks[].run.back_by", "string?", "who may run `back`, in words that stand before \"can take it back\": `only the operator` for a source's limits, `<user> or the operator` for a user's subscription and for what they are told of. Absent where that is anyone, which reads \"anyone can take it back\""},
			{"asks[].run.ask", "array of string?", "the names the approval gives values for in the clear, one field on the card each, in this order: a hook add the yard registers itself asks for its register call's asked parameters, and the approval carries them to the call. Absent on any other run ask"},
			{"asks[].run.files", "array?", "each text the ask carries beside `argv`, whole, for a client to draw under `command` without reading `does`, in this order: a source's declaration and then each of its command files, for each source the ask adds; the role; the flow or stage file; the test command; the hook table; the address. Absent where the ask carries none, and on a device that is no operator's ([over the network](#over-the-network)); the socket tells them all"},
			{"asks[].run.files[].name", "string", "what the text is: `<source>.yaml` for a source's declaration, the program as the declaration names it for a command file, else `role`, `flow`, `test`, `hook table` or `address`"},
			{"asks[].run.files[].text", "string", "the text whole, as the approval uses it. A hook table is its lines as `bead ask` reads them on stdin, one `S: <line>` for each says line and then one `M: <line>` for each makes line, in the order given"},
			{"asks[].ran", "object?", "the command the yard ran when a run ask was approved, which reads \"approved, ran: `<command>`\" with `result` under it; or the carrying out of a depot-push card, which reads \"approved, to be carried out\", \"approved, ran\" or \"approved, failed\". Absent on any other ask and until it is approved. A depot-push card and its `ran` are absent for devices of nonoperators; the socket tells the whole card"},
			{"asks[].ran.argv", "array of string", "the command that ran, in words: the one the ask proposed. On a run ask that set a setting, added a source or set up a connector, told to a device of the operator alone ([over the network](#over-the-network)): `[]` on any other device's card, and on every device's of a yard with no operator. A depot-push card and its `ran` are absent for devices of nonoperators. The socket tells the whole card"},
			{"asks[].ran.result", "string", "what the command printed, made by the yard: a line for each thing it changed, with a line break between them; on a run ask the server carries out (a line or connector apply, a connector setup) or a depot-push ask not yet carried out, `approved, to be carried out`, and afterwards what the carrying out printed. A run ask's result and a depot-push result are told to a device of the operator alone ([over the network](#over-the-network)); any other device is told `\"\"`, and so is every device of a yard with no operator. The socket tells the whole result"},
			{"asks[].ran.pending_reason", "string?", "while an approved member invite or removal is still owed after a signed 429 or 503, why the edge refused its report, in the edge's words. It is cleared when the report lands or the carrying out fails, and is told to a device of the current operator alone; other devices are told none"},
		},
		after: "Read it again on every event whose `bead` is the bead: `noted` and the bead's other events, whose kinds are yardr's own.",
	},
	{
		method:   "Arrivals",
		says:     "The arrivals board: the open beads still travelling, everything but the backlog, up to 15 rows in arrival order, beside the platforms in the order the beads travel. It is what footplate draws: the yard computes the board once so the readers draw without computing. A row is the bead, its title, its platform (stage) and line (depot), the expected arrival as the yard's printed range, and the remark with its tone, and for a held bead who holds it; no via, no badge.",
		args:     []field{{"viewer", "string", "who reads the board: it holds no row they may not see; left out, the yard itself, which sees every bead"}},
		requests: []string{`{"viewer":"jo"}`},
		fields: []field{
			{"rows[].bead", "string", "the bead's handle"},
			{"rows[].title", "string", "the bead's title"},
			{"rows[].platform", "string", "the stage the bead stands at"},
			{"rows[].line", "string", "the depot the bead is worked in, `\"\"` when it has none"},
			{"rows[].expected", "string", "the expected arrival as the yard prints it: the usual range, one span when both ends agree, `—` where the yard serves none, or the bead is blocked by an open bead"},
			{"rows[].remark", "string", "held (`held by <name>` where the yard knows who holds the bead), stalled, blocked by an open bead, waits for a person, late (`late by 40m`: how far past its usual time, in the yard's span format; plain `late` where the yard cannot tell by how much), in that order; `\"\"` when there is none"},
			{"rows[].tone", "string", "`red` for a hold and a stall, `amber` for a block, a wait and a late mark, `none` with no remark"},
			{"rows[].held_by", "string?", "who holds a held bead, as the remark names them: the person who held it, the agent of the session or the crew member whose pane held it, `yard` where the yard held it itself, `peer:<name>` where the outcome a linked yard sent back held it. Absent where the bead is not held, and where the yard does not know who held it (a hold from before it kept the holder): the remark is then `held`"},
			{"platforms", "array of string", "the stages the rows stand on, in the order the beads travel: group the rows by this list"},
		},
		after: "The order is the board's: beads with a running session first, then by the low end of the expected arrival in minutes, then by how long the bead has stood at its stage, oldest first, then by id. A low that reads as no span — `under a minute` among it — sorts with the beads the yard serves no ETA for. The remark is the board's too, but for a hold's holder: held (`held by <name>`, or `held` where the yard does not know who held the bead), stalled (the latest ended session came to no good end), blocked by an open bead, waits for a person, late, in that order. A late bead says by how much where the yard can tell: its time in its stage past the usual, in the yard's span format (`late by 1h 5m`), else `late`.\n\n" +
			"Platforms lists the stages the rows stand on, in the order the beads travel: each depot's flow stage order, as the yard draws it on its flows page. Where depots' flows order the same stages differently, the depot with the most travelling beads sets the order and the others' extra stages stand where their own flows put them after the last stage they share with it, and a stage no flow has stands last, in row order.\n\n" +
			"Read it again on every event that carries a bead, and on the events without one that move its inputs: `group_set`, `group_renamed` and `group_removed`, `route_added`, `route_set` and `route_removed`, `flow_set`, `flow_removed`, `flow_pointer_set` and `flow_pointer_cleared`, `depot_updated`, and `setting_changed` whose `key` is `max_sessions` or `operator`. One minute is the ETA's grain: no timed refresh.",
	},
	{
		method:   "Flows",
		says:     "The flows view: the yard's depots as lines, each with its travelling total, its flows, each flow its stages in travel order with the open beads on each and its lamp, each flow its landings of the trailing 24 hours, and its Elsewhere rows; the beads travelling with no line; and the yard-wide travelling total. A device's board holds only beads its user may see and the totals count those beads; the yard itself sees every bead. It is what footplate's timetable draws: the yard computes the view once so the readers draw without computing. Each bead's row is its Arrivals row, with whether it is worked, its type and the train it is a child of, so that a client draws a train and its wagons from this call alone; each stage's lamp is the panel's: none while a bead is worked with no fault of its own, fault where a session waits on a prompt or a bead lacks what its route needs, turn where only a held bead or a person's turn does (an open ask the yard will take the default of is no one's turn), none otherwise. A stage whose group is [a siding](groups.md#a-siding) says its `fold`, how many waiting beads fill one; the field is absent on every other stage. A flow's landings are the beads that entered merged in the trailing 24 hours, newest first, at most 30: what landed under its landed station.",
		args:     []field{{"viewer", "string", "who reads the board: it holds no row they may not see; a device's viewer is its user; left out, the yard itself"}},
		requests: []string{`{"viewer":"jo"}`, `{}`},
		fields: slices.Concat([]field{
			{"travelling", "number", "the yard's open beads outside the backlog: the depots' totals plus the unassigned count, complete, not capped"},
			{"depots[].name", "string", "the depot"},
			{"depots[].kind", "string", "`git` or `dir`, as the depot is"},
			{"depots[].travelling", "number", "the depot's open beads outside the backlog"},
			{"depots[].flows[].name", "string", "the flow"},
			{"depots[].flows[].type", "string", "the bead type it governs, `\"\"` for the depot's own"},
			{"depots[].flows[].source", "string", "where the flow comes from, as `yardr flow show` says it: `store`, `repo@<sha>`, `repo (directory)`"},
			{"depots[].flows[].stages[].stage", "string", "the stage"},
			{"depots[].flows[].stages[].group", "string", "the group a bead of the flow's type would be routed to here, `\"\"` when no route matches"},
			{"depots[].flows[].stages[].human", "bool", "the group is a manual one"},
			{"depots[].flows[].stages[].lamp", "string", "`none` while a bead is worked here with no fault of its own, `fault` where a session waits on a prompt or a bead lacks what its route needs, `turn` where only a held bead or a person's turn does (an open ask the yard will take the default of is no one's turn), `none` otherwise"},
			{"depots[].flows[].stages[].terminal", "bool", "the stage closes the bead entering it"},
			{"depots[].flows[].stages[].limit", "number?", "the routed group's seat limit, `0` pausing the group; absent where no route matches"},
			{"depots[].flows[].stages[].taken", "number?", "how many of the routed group's seats live sessions hold across the whole yard, the same number on every stage routed to the group; absent where no route matches"},
		},
			flowBead("depots[].flows[].stages[].beads[]."),
			[]field{
				{"depots[].flows[].landings[].bead", "string", "the landed bead's handle"},
				{"depots[].flows[].landings[].title", "string", "the landed bead's title, as it stands now"},
				{"depots[].flows[].landings[].landed_at", "time", "when the bead entered merged, as an RFC 3339 time"},
			},
			flowBead("depots[].elsewhere[]."),
			[]field{
				{"depots[].error", "string?", "why the depot's flows could not be read; its beads are then all in Elsewhere; absent when they read"},
			},
			flowBead("unassigned[].")),
		after: "What group a client sees for a bead depends on its claim. A bead no session has claimed shows no group of its own. The only group Flows gives for it is the `group` of its stage, the one a route sends a bead of the flow's type to. A bead an agent's or a command's session claimed shows `group` as that session recorded it at claim, next to its `worker`. A bead a manual group claimed shows no group. That claim is a person's turn and no work, so `working` is false and `worker`, `group`, `kind` and `model` are absent. The bead's row names no manual group, though its stage's `group` may be one.\n\n" +
			"`yardr review` serves a bead by its own manual group, which is the group working it, else the one its routes send it to. Flows does not expose that group where a manual group claimed the bead. A stage's `group` is the route's for a bead of the flow's type, which need not be the bead's own. So a hint drawn for a stage cannot name the group review will serve from Flows alone. [`Waiting`](#waiting) names it for each bead that is a person's to move.\n\n" +
			"Every depot stands here, travelling or not, and a removed depot's line leaves with it: `DeleteDepot` refuses while open beads remain. The unassigned rows are the open beads outside the backlog with no depot, the newest change first.\n\n" +
			"Read it again on every event that carries a bead, and on the events without one that move its inputs: `group_set`, `group_renamed` and `group_removed`, `route_added`, `route_set` and `route_removed`, `flow_set`, `flow_removed`, `flow_pointer_set` and `flow_pointer_cleared`, `depot_updated` and `depot_removed`, and `setting_changed` whose `key` is `max_sessions` or `operator`. One minute is the ETA's grain: no timed refresh.",
	},
	{
		method: "TakeBead",
		says:   "Takes a piece of work for the person, to work it on another machine: the bead a manual group holds in its stage, which waits for the person's pick on that stage's card of moves. It is what `take_this_work` does over MCP. The take is written on the group's session, so `yardr bead show` and `yardr session list` name who has the bead, and it ends with that session: a move, a close, a hold or `yardr bead release`. The first take of a bead in a git depot keeps the commit its branch starts from as the bead's `take.base`, which a later take starts from again and nothing else may write. A second take by the same person writes nothing and answers as the first. It moves nothing: the person says how the work ended by answering the card `card` names. The yard refuses, with nothing written, a person with no open card of moves for the stay the bead is in, a bead no manual session holds or whose session is still starting, a person who may not move the bead out of its stage, a bead from another yard or in a train, a bead someone else has taken (naming them, their connection and since when), and a git depot with no `origin` another machine can push to.",
		args: []field{
			{"bead", "string", "the bead"},
			{"actor", "string", "who takes it: the user's name"},
		},
		requests: []string{`{"bead":"yd-footer","actor":"jo"}`, `{"bead":"yd-header","actor":"jo"}`},
		fields: []field{
			{"by", "string", "who has it"},
			{"via", "string?", "the connection or device the take came through; absent for one that came through neither"},
			{"at", "time", "since when"},
			{"card", "number", "the number of the card of moves the person answers to say how the work ended"},
			{"earlier", "bool?", "`true` where `base` was kept by an earlier take; absent otherwise"},
			{"repeat", "bool?", "`true` where this answered the same person's take on the same session again; absent otherwise. `earlier` without `repeat` is a later take, after the bead was given back"},
			{"branch", "string?", "the branch the work goes on, `yard/<bead>`; absent for a bead with no git depot"},
			{"base", "string?", "the commit the branch starts from; absent for a bead with no git depot"},
			{"remote", "string?", "the depot's `origin`, as its host and path, with no scheme, login or port; absent for a bead with no git depot"},
		},
		after: "The answer carries none of the bead's words: read them with [`Bead`](#bead). Over the network `actor` is the device's user, as for [`AnswerAsk`](#answerask). The take is then a `taken` event in the stream, with its `group` and `session`.",
	},
	{
		method: "AnswerAsk",
		says:   "Answers an ask: picks an option with words alongside, or answers an ask with no options with words. An ask that takes several picks (`several` on the ask, `yardr bead ask --several`) is answered with `picks`, the numbers of the options picked in any order, or with `option` for one of them: the yard keeps them in card order, `option` the first and `picks` every one when there are two or more. A pick named twice, a number outside the options, `you decide` beside another pick and two picks or more on an ask that takes one are refused, and `option` with `picks` is refused. It is what `yardr bead answer` does with an option, a list `1,3` or `--words`: words alone on an ask with options are refused, and go as a plain note instead. On a `bead@peer`, a question another yard asked, the answer is queued home for that yard instead of written as a note: only the person the question is for may give it, the link must carry `ask` out, and words alone on an ask with options are refused with the address to mail the asker at. A pick on a mapping ask (an ask of `Bead` with `identity`) that writes a user's identity, a user's pick or someone new's, is a weighty approval: the call is refused unless it says `weighed` ([weighty cards](#weighty-cards)), and the ask stays open. Nobody and you decide write no identity; let in once writes none either, but it answers its ask, delivers what the card held as `outside` and closes the card, so the sender's next message offers a fresh card, and no other answer asks for the word. A pick of a card that carries follow-ons runs, once it is recorded, those of the options it picked, each as [`ApproveAsk`](#for-the-operator-alone) runs them, and takes back those of the options it did not pick in the same write. The call returns no data; its answer is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"option", "number", "the picked option's number, as the bead shows it; `0` with words answers an ask with no options"},
			{"words", "string", "what goes with the pick, or the answer; left out, the pick stands alone"},
			{"actor", "string", "who answers: the user's name"},
			{"weighed", "bool", "`true` for a pick that writes a user's identity on a mapping ask, once the person has seen the card's weight and passed the client's gate; left out, `false`, and every other answer takes it so"},
			{"picks", "array of number", "the picked options' numbers, as the bead shows them, for an ask that takes several; one number is valid there too, and means `option`. Not with `option`; left out, none, and the call is what it was before there were picks"},
			{"shown", "number", "on a pick of a card with follow-ons (`follows` of the ask), how many of them the client put in front of the person; a pick whose `shown` is not the card's count is refused and writes nothing, and the card's weight is theirs too, so a weighty follow-on asks for `weighed`. A pick that names `shown` runs commands and is taken where [`ApproveAsk`](#for-the-operator-alone) is taken. Left out, `0`, which every card without follow-ons takes"},
		},
		requests: []string{`{"bead":"yd-links","ask":3,"option":1,"words":"move them tonight","actor":"jo"}`},
	},
	{
		method: "DeferAsk",
		says:   "Puts the ask aside: it leaves the person's queue for 24 hours or until the asker's next note on the bead, whichever is first. It is what `yardr bead answer` does with `--later`. A plain ask, and a run, secret or depot-push ask, is put aside by its addressee or an operator and refused for anyone else, naming the addressee. On a `bead@peer` it is 24 hours by this yard's clock and nothing else, and the put-aside travels home as an answer does. It answers nothing; putting it aside is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"actor", "string", "who puts it aside: the user's name"},
		},
		requests: []string{`{"bead":"yd-links","ask":4,"actor":"jo"}`},
	},
	{
		method: "DeclineAsk",
		says:   "Ends the ask with no option picked: the person will not decide it. It is what `yardr bead answer` does with `--decline`, and reads wherever the ask is shown as \"`<user>` declined to decide this: `<words>`\". A plain ask, and a run, secret or depot-push ask, is declined by its addressee or an operator and refused for anyone else, naming the addressee. On a `bead@peer` the decline travels home as an answer does, and ends the ask in both yards. It answers nothing; declining is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"words", "string", "why they will not decide it"},
			{"actor", "string", "who declines: the user's name"},
		},
		requests: []string{`{"bead":"yd-greet","ask":5,"words":"the greeting can wait","actor":"jo"}`},
	},
	{
		method: "AnswerAskExpected",
		says:   "`AnswerAsk` guarded by the ask's turn: it picks or answers with words as `AnswerAsk` does, only while the ask is at the turn the client read. " + guardIntro + " On a mapping ask (an ask of `Bead` with `identity`) it also names the count of held deliveries the client read: a card that holds another count is refused with the code `conflict` so too, before the pick delivers anything it holds, and the client reads the card again. A pick drawn from an answered ask at its turn replaces the pick, as the person chose having seen it; the examples are a first pick at turn 0 and a changed pick at turn 1. It answers nothing; the answer is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"turn", "number", "the ask's `turn` as the client read it; left out, `0`: an ask nobody has written on"},
			{"option", "number", "as `AnswerAsk`'s"},
			{"words", "string", "as `AnswerAsk`'s"},
			{"actor", "string", "who answers: the user's name"},
			{"weighed", "bool", "as `AnswerAsk`'s"},
			{"held", "number", "on a mapping ask, the count of held deliveries the client read (`held` of the ask's `identity`); a card that holds another count is refused with `conflict`, before anything it holds is delivered or dropped. Ignored on any other ask; left out, `0`"},
			{"picks", "array of number", "as `AnswerAsk`'s"},
			{"shown", "number", "as `AnswerAsk`'s"},
		},
		requests: []string{`{"bead":"yd-greet","ask":%d,"turn":0,"option":1,"words":"Monday it is","actor":"jo"}`,
			`{"bead":"yd-greet","ask":%d,"turn":1,"option":2,"actor":"jo"}`},
	},
	{
		method: "DeferAskExpected",
		says:   "`DeferAsk` guarded by the ask's turn: it puts the ask aside as `DeferAsk` does, only while the ask is at the turn the client read. " + guardIntro + " It answers nothing; putting it aside is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"turn", "number", "the ask's `turn` as the client read it; left out, `0`: an ask nobody has written on"},
			{"actor", "string", "who puts it aside: the user's name"},
		},
		requests: []string{`{"bead":"yd-greet","ask":%d,"turn":0,"actor":"jo"}`},
	},
	{
		method: "DeclineAskExpected",
		says:   "`DeclineAsk` guarded by the ask's turn: it declines the ask as `DeclineAsk` does, only while the ask is at the turn the client read. " + guardIntro + " On a mapping ask (an ask of `Bead` with `identity`) it also names the count of held deliveries the client read: a card that holds another count is refused with the code `conflict` so too, before the decline drops anything it holds, and the client reads the card again. It answers nothing; declining is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"turn", "number", "the ask's `turn` as the client read it; left out, `0`: an ask nobody has written on"},
			{"words", "string", "why they will not decide it"},
			{"actor", "string", "who declines: the user's name"},
			{"held", "number", "on a mapping ask, the count of held deliveries the client read (`held` of the ask's `identity`); a card that holds another count is refused with `conflict`, before anything it holds is dropped. Ignored on any other ask; left out, `0`"},
		},
		requests: []string{`{"bead":"yd-greet","ask":%d,"turn":0,"words":"the desk is taken","actor":"jo"}`},
	},
	{
		method: "TakeBackAsk",
		says:   "Takes an open ask back: its asker asks it no more, and says why. It is what `yardr bead ask --take-back` does. The ask leaves the person's open decisions and stands among the decided as `taken back`, with `by` and the reason as `words`: \"taken back by `<by>`: `<words>`\", never an answer of the person. It is the asker's to do and the operator's, and a crew member addressed by a stage ask takes that ask back to pass it up to the stage's people ([flows.md](flows.md#the-ask-template--ask)); it is refused for anyone else; refused too on an ask that is answered, declined or taken back already, and on a `bead@peer`, which is taken back in the yard that asked. An ask put aside is taken back as an open one is. `AnswerAsk`, `DeferAsk`, `DeclineAsk` and `GiveSecret` refuse it afterwards, naming who took it back and why. Where the ask also stands in a linked yard it leaves the decisions there as well, with `it was taken back in <peer>'s yard`. It answers nothing; taking it back is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"reason", "string", "why it is asked no more, in a line: the person reads it where the question stood"},
			{"actor", "string", "who takes it back: the asker's name, the operator's, or the crew member a stage ask addresses passing it up"},
		},
		requests: []string{`{"bead":"yd-greet","ask":%d,"reason":"the design settles the greeting","actor":"jo"}`},
	},
	{
		method: "AddNote",
		says:   "Puts a plain note on the bead, as `yardr bead note` does. Words about a question with no option chosen go here, and leave the ask open. On a `bead@peer`, a question another yard asked, it is refused: notes stay local, and words for the asker go as mail to `asker@peer`. With `files` the note carries files, as one written with `yardr bead note --file` does. A note with no words, empty or only white space, is refused, with files or without. It answers nothing; the note is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"text", "string", "the note; it may not be empty or only white space"},
			{"actor", "string", "who writes it: the user's name"},
			{"files", "array of object", "the files the note carries, at most 64: each `{hash, name}`, the hash as `PutBlob` answered it with the file's base name. Left out, the note carries none. One the yard does not hold, or a name no letter may carry, refuses the note"},
		},
		requests: []string{`{"bead":"yd-greet","text":"the newcomer arrives Monday","actor":"jo"}`,
			`{"bead":"yd-greet","text":"the newcomer arrives Monday, in this doorway","actor":"jo","files":[{"hash":"` + apiPNGHash + `","name":"doorway.png"}]}`},
	},
	{
		method: "DeliveryFiles",
		says: "The files a kept hook delivery carried, as the yard fetched them: a photo, a document, a voice note a chat service's message names. The source names them by its own refs and the yard fetches the bytes after it has kept and answered the delivery, so a client that reads this at the delivery's notification may read none: " +
			"it reads again on the delivery's [`hook_files`](#a-hook-deliverys-files-arrived-hook_files) event. A file the yard holds is read with `GET /blobs/<hash>`; one it did not take (over `blob_max_bytes`, or its fetch failed) has `not_taken`, the reason, and no bytes to ask for. " +
			"A delivery whose files were not fetched (none carried, a source with no credential set, a fetch the server's restart cut short, which is not tried again) answers `null`, a list with nothing in it, and so does a `seq` that is no delivery's or whose delivery has left the log. " +
			"The files are the yard's, not one user's: a device of any user reads them, as it is sent the delivery.",
		args:     []field{{"seq", "number", "the delivery's: the `seq` of its `hook` event, which is the `seq` of its notification where `kind` is `hook`"}},
		requests: []string{`{"seq":%d}`},
		fields: []field{
			{"[].hash", "string", "the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes. `\"\"` on a file not taken"},
			{"[].type", "string", "what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page. `\"\"` on a file not taken"},
			{"[].bytes", "number", "how many bytes it is; on a file not taken, the size the source gave, `0` where it gave none"},
			{"[].name", "string?", "the file's base name as the source gave it; absent where it gave none, as for a photo"},
			{"[].not_taken", "string?", "why the yard did not take the file, in its words; absent on a file the yard holds"},
		},
		after: "The list is in the order the source named the files. A file is recorded once the fetch of all the delivery's files has ended, so the list is whole when it is there at all.",
	},
	{
		method: "RegisterChannelKey",
		says: "Registers the calling device's channel public key in place: the one call a device paired before the yard had a channel makes, with the token it holds, to seal its calls from then on ([in place](#a-channel-key-registered-in-place)). The yard pins the key on the device's record, recorded as pinned in place, and answers its own channel public key signed by its identity. It registers only the device whose token makes it; no argument names a device. " +
			"It is served on the listener alone, and down the link from the edge plain: the socket, which holds no device token, answers it as a method the yard does not have. It answers no voucher: the device asks for one afterwards, sealed ([`POST /user/push/voucher`](#a-registration-voucher)). " +
			"A device that registered its key in place but never had the answer sends the same key again, and the yard answers it with its keys as they stand. The record does not change and nothing is pinned twice, so the repeat grants nothing new. " +
			"Refused, with the record unchanged: a device that pins a key already, whether a pairing or an earlier registration pinned it, unless the call repeats that registration (`conflict`). These are no repeat: another key, the same key of a device a pairing pinned, and a call that came sealed, which is from such a device and is refused whatever key it sends. Also refused: a key another device pins (`conflict`); a key that is no base64url of 32 bytes; and by a yard that cannot read or make its channel key, or read its identity key to sign it with, which says which.",
		args:     []field{{"channel_key", "string", "the device's X25519 channel public key: the base64url, unpadded, of its 32 bytes"}},
		requests: []string{`{"channel_key":"` + apiDeviceChannelKey + `"}`},
		fields: []field{
			{"user", "string", "the device's user"},
			{"device", "string", "the device's name"},
			{"channel_key", "string", "the yard's channel public key, base64url: the key the device handshakes to from then on"},
			{"channel_signature", "string", "the yard identity's ed25519 signature over `yardr channel key v1`, a line break, and `channel_key`, base64url"},
			{"yard_key", "string", "the yard identity's public key, base64url, which `channel_signature` verifies against"},
		},
		after: "The device list says `sealed (in place)` of the device from then on, against `sealed (paired)` for one that pinned its key at a pairing: an edge active at this one call could put its own key in place of the device's, or of the yard's, and so hold the device's channel until it is re-paired by QR. Re-pairing lifts the label, and is never required.",
	},
	{
		method: "DevicePairCloseSelf",
		says:   "Ends the open pairing of the user it names, as that user ends it from their own yard screen: nothing is added, and the code is good for nothing then. Another user's pairing, and none, are both no pairing to them, with the error `not-found`. On the socket its Operator class refuses agent and crew panes; on the listener it is served to any device, with its user held to the device's own (asUser), so a device ends its own user's pairing and no other.",
		args: []field{
			{"user", "string", "the user whose pairing ends: the caller's own"},
		},
		requests: []string{`{"user":"jo"}`},
		fields: []field{
			{"user", "string", "the user the pairing was for"},
			{"device", "string", "the device's name"},
			{"state", "string", "`ended`"},
			{"expires", "time", "when the code would have run out"},
		},
	},
	{
		// OwnBeads stands before FileBead, so its examples list the
		// yard's own beads and no minted handle stands in the doc: a
		// handle is random on every run, and FileBead's replies below
		// are stood for (filedDocBead).
		method: "OwnBeads",
		says:   "The user's own work alone: the open beads whose originator is them, whole, and the beads of theirs that finished inside the window `since` opens, with no read cursor and no last-view state kept anywhere. Each call is answered from the window it is given, so a longer look names an earlier time. It is the person's slice of the boards: what is under way, just filed, finished inside the window, and stuck, theirs alone.",
		args: []field{
			{"user", "string", "whose work: the user's name"},
			{"since", "time", "how far back finished work is shown, as 2026-11-01T09:00:00Z; left out, the last 24 hours. Open work is listed whole whatever it says"},
			{"actor", "string", "who reads: the user's name, or the operator's for any user's"},
		},
		requests: []string{`{"user":"jo","actor":"jo"}`, `{"user":"jo","since":"2999-01-01T00:00:00Z","actor":"jo"}`},
		fields: []field{
			{"[].id", "string", "the bead's handle"},
			{"[].title", "string", "the bead's title"},
			{"[].type", "string", "the bead's type"},
			{"[].stage", "string", "the bead's stage"},
			{"[].status", "string", "the bead's status: `open` or `closed`"},
			{"[].blocked_by", "string?", "the first open bead holding it, by handle; absent where none holds it, and where the holder is one the reader may not see"},
			{"[].depot", "string?", "the project the bead is worked in; absent on one with none"},
			{"[].labels", "array of string", "the bead's labels"},
			{"[].hold", "bool?", "`true` where the bead is on hold; absent otherwise"},
			{"[].created_by", "string", "who filed it"},
			{"[].created_at", "time", "when it was filed"},
			{"[].updated_at", "time", "when it last changed"},
			{"[].closed_at", "time?", "when it finished; absent on open work"},
			{"[].close_reason", "string?", "why it was closed, as written; absent where none was given, and on open work"},
		},
		after: "The window bounds finished work alone: open work is listed whole, whatever `since` says, so a `since` past every close lists the open work alone, as the second example does. A bead without an originator reads as the operator's, as it does everywhere else; journals and memories are no work and are left out, as a listing leaves them.\n\n" +
			"Over the network `user` and `actor` are the device's user: left out they are filled in, and one naming anyone else is refused with no call made; on the socket `actor` is the caller's word, as for [`UserAsks`](#userasks), and only the user reads their list, and an operator any user's. Either way what the reader may not see is left out, as if it were not there. Each row names the first open bead holding it in `blocked_by`, absent where none holds it; a holder the reader may not see is left out with the row reading unblocked. Read it again on every event that carries a bead of theirs.",
	},
	{
		method: "FileBead",
		says:   "Files one piece of work for the caller alone, as a task with no stage named, so it starts where its depot's flow starts, exactly as a bead filed by any client does: there is no filing rule of its own. The project is matched against the yard's depot names: the yard's one depot where it has one and no project is given, the depot an equal name (in any case) picks, else the depot a partial name picks where it picks exactly one. Where the project is missing on a yard with several depots, names none, or names several, and where the yard has no depot at all, nothing is filed and the refusal lists the person's projects by name, so they can name one in the next call.",
		args: []field{
			{"title", "string", "the request's title: one line naming the thing wanted; it may not be empty or only white space"},
			{"body", "string", "the request's details: what done looks like, and anything it is not; left out, none"},
			{"project", "string", "which of the person's projects it belongs to, in their words; left out where they have one project"},
			{"actor", "string", "who files: the user's name, whose work it becomes"},
		},
		requests: []string{`{"title":"Water the allotment","project":"yard","actor":"jo"}`,
			`{"title":"Mend the noticeboard","body":"The latch sticks when it rains.","project":"yard","actor":"jo"}`},
		fields: []field{
			{"id", "string", "the filed bead's handle"},
			{"title", "string", "the filed bead's title"},
			{"body", "string?", "the filed bead's body; absent where none was given"},
			{"type", "string", "`task`"},
			{"stage", "string", "the stage it starts at: its depot flow's first"},
			{"status", "string", "`open`"},
			{"priority", "number", "the priority of a bead made without one"},
			{"depot", "string", "the project it was filed in"},
			{"labels", "array of string", "none: a filing carries no labels"},
			{"originator", "string", "who it is for: who filed it"},
			{"created_by", "string", "who filed it"},
			{"created_at", "time", "when it was filed"},
			{"updated_at", "time", "when it last changed"},
		},
		after: "The bead is filed for the actor through the same path every filing takes: from a bead agent's pane it is refused, since a pane files for its own bead's originator alone, and the members gate holds. Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing filed; on the socket it is the caller's word, as for [`AddNote`](#addnote). The filing is then a `created` event in the stream: read [`OwnBeads`](#ownbeads) again on it.",
	},
	{
		method: "RewordBead",
		says:   "Replaces the title, the body or both of a request the caller filed themselves with the words given, and nothing else about it changes. A blank title or body is one not given, so a client that sends `\"\"` for what it leaves out cannot wipe a body; both blank, and a title of more than one line, are refused, and a long title is cut as filing cuts it. It reaches a request the caller filed and no other, told as [`WithdrawBead`](#withdrawbead) tells one it does not reach, and it is refused while any session holds the request: a builder at work would be judged against words it never read.",
		args: []field{
			{"bead", "string", "the request: the work name of an earlier answer"},
			{"title", "string", "the new title; left out or blank, the title stands. A title of more than one line is refused, and a long one is cut as filing cuts it"},
			{"body", "string", "the new details; left out or blank, the details stand"},
			{"actor", "string", "who rewords: the user's name, whose filing it is"},
		},
		requests: []string{`{"bead":"yd-bench","title":"Mend the bench","actor":"jo"}`,
			`{"bead":"yd-bench","body":"The slats are loose.","actor":"jo"}`},
		fields: []field{
			{"bead", "object", "the bead after the write"},
			{"bead.id", "string", "the reworded work's handle"},
			{"bead.title", "string", "the bead's title after the write"},
			{"bead.body", "string", "the bead's body after the write"},
			{"bead.type", "string", "`task`"},
			{"bead.stage", "string", "the bead's stage: a reword moves no stage"},
			{"bead.status", "string", "`open`"},
			{"bead.priority", "number", "the bead's priority"},
			{"bead.depot", "string", "the project it was filed in"},
			{"bead.labels", "array of string", "the bead's labels"},
			{"bead.originator", "string", "who it is for: who filed it"},
			{"bead.created_by", "string", "who filed it"},
			{"bead.created_at", "time", "when it was filed"},
			{"bead.updated_at", "time", "when it last changed"},
			{"changed", "bool?", "whether the write changed the title or the body; absent where it changed neither, and then nothing was written and no event was logged"},
		},
		after: "Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing changed; on the socket it is the caller's word, as for [`AddNote`](#addnote). A reword that changed the words is then an `updated` event in the stream: read [`Bead`](#bead) again on it. A reword the bead already says answers the bead with no `changed`: the second request above is one.",
	},
	{
		method: "WithdrawBead",
		says:   "Closes a request the caller filed themselves, with their reason as the close reason, as `yardr bead close` would close it: the same close, the same history, ending the session it closes under. It is allowed in any open stage, under a live session too; a request that is landing is the exception, refused in words that send the person to the yardmaster. A request the caller did not file, a name that matches nothing and a prefix that matches several are refused in one blind sentence, and a request finished or withdrawn already is refused too, so a second close cannot write over the reason it was closed with.",
		args: []field{
			{"bead", "string", "the request: the work name of an earlier answer"},
			{"reason", "string", "why it is withdrawn, in the person's words; it may not be empty or only white space"},
			{"actor", "string", "who withdraws: the user's name, whose filing it is"},
		},
		requests: []string{`{"bead":"yd-plaque","reason":"the figures are in already","actor":"jo"}`,
			`{"bead":"yd-lantern","reason":"not needed any more","actor":"jo"}`,
			`{"bead":"yd-bench","reason":"the bench is mended","actor":"jo"}`},
		fields: []field{
			{"bead", "object", "the closed bead"},
			{"bead.id", "string", "the withdrawn work's handle"},
			{"bead.title", "string", "the withdrawn work's title"},
			{"bead.body", "string?", "the withdrawn work's body; absent where it had none"},
			{"bead.type", "string", "`task`"},
			{"bead.stage", "string", "the open stage it was withdrawn from"},
			{"bead.status", "string", "`closed`"},
			{"bead.priority", "number", "the bead's priority"},
			{"bead.depot", "string", "the project it was filed in"},
			{"bead.labels", "array of string", "the bead's labels"},
			{"bead.originator", "string", "who it is for: who filed it"},
			{"bead.created_by", "string", "who filed it"},
			{"bead.created_at", "time", "when it was filed"},
			{"bead.updated_at", "time", "when it last changed"},
			{"bead.closed_at", "time", "when it was withdrawn"},
			{"bead.close_reason", "string", "why: the reason given"},
			{"stopped", "bool?", "whether the close stopped a session that held the request; absent where none held it"},
		},
		after: "Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing closed; on the socket it is the caller's word, as for [`AddNote`](#addnote). The close is then a `closed` event in the stream: read [`Bead`](#bead) again on it.",
	},
	{
		// ReplyMail stands last, so the mail it sends lands after every
		// listing has read the yard: the earlier examples are untouched.
		method: "ReplyMail",
		says:   "Answers one message of the caller's own mail, by its number, as mail to whoever wrote it, so the answer stands as a reply to it. The recipient is read from the letter itself: a number that is no mail of theirs — missing, what is not mail, and another's — is refused in one blind sentence that tells nothing of what the number is. Mail from another yard, from a session doing their work, and from a yard no longer linked are refused as `yardr reply` refuses them.",
		args: []field{
			{"mail", "number", "the message's number, as `UserInbox` lists it"},
			{"message", "string", "the answer, in the person's words; it may not be empty or only white space"},
			{"actor", "string", "who answers: the user's name, whose mail it is"},
		},
		requests: []string{`{"mail":%d,"message":"Land it.","actor":"jo"}`},
		fields: []field{
			{"to", "string", "who the reply went to: whoever wrote the letter"},
			{"reply_to", "number", "the number answered"},
		},
		after: "Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing sent; on the socket it is the caller's word, as for [`AddNote`](#addnote). The reply is then a `mail` event in the stream: read [`Conversation`](#conversation) again on it.",
	},
	{
		// After ReplyMail, so the reply it sends is in the exchange the
		// example reads back. A read, so nothing after it moves.
		method: "MailExchange",
		says:   "One letter of the user's mail with the exchange it belongs to, oldest first: the letters it answers and the answers it drew, both directions, the user's own sent replies among them. A number that is no mail of theirs — missing, what is not mail, and another's — is refused in one blind sentence that tells nothing of what the number is, as [`ReplyMail`](#replymail) refuses it. Only the user reads their exchange, and an operator any user's.",
		args: []field{
			{"user", "string", "the user, whose mail it is"},
			{"seq", "number", "the letter's number, as `UserInbox` lists it"},
			{"actor", "string", "who reads: the user's name, or an operator's; left out, the user"},
		},
		requests: []string{`{"user":"jo","seq":%d,"actor":"jo"}`},
		fields: append(exchangeLetter("letters[]."),
			field{"letters[].answered", "number?", "the seq of the mail this answers; absent on mail that starts a conversation"},
			field{"letters[].answered_preview", "string?", "the answered mail's first-line preview, at most 60 runes plus `…` when cut; absent on old replies and replies written without one"},
			field{"truncated", "bool", "`true` when an ancestor was pruned from the log, so earlier mail of the thread is no longer in the yard"},
		),
		after: "Over the network `user` and `actor` are the device's user: left out they are filled in, and one naming anyone else is refused with no call made; on the socket `actor` is the caller's word, as for [`UserInbox`](#userinbox). A letter from a name a linked yard trusts as the user, or one written through a device, carries `as` and `via`, and `on` where its client said what its window showed, as a letter of [`Conversation`](#conversation) does.",
	},
	{
		// Last, so the pick writes after every other example.
		method: "ActCard",
		says:   "Makes one action a card of [`Cards`](#cards) offers, through the write of this page it stands for: `pick` and `words` are [`AnswerAskExpected`](#answeraskexpected), `defer` [`DeferAskExpected`](#deferaskexpected), `decline` [`DeclineAskExpected`](#declineaskexpected), `take_back` [`TakeBackAsk`](#takebackask), `approve` `ApproveAsk`, `give_secret` `GiveSecret`, `move` [`MoveBead`](#movebead), and `approve_preview` and `refuse_preview` the preview's approval and refusal. The card is read again first: a `turn`, `held` or `revision` that is not the card's now is refused with the code `conflict` and writes nothing, and an action the card does not offer the caller is refused. The write keeps every rule of its own, and every write checks its guard again inside its store write, so two decisions from one read make one and the other is a `conflict`. On the socket the call is held to the class of the write it stands for, so a bead's agent takes its own ask back and makes no other; over the network it makes the writes of the calls above alone, as the device's user.",
		args: []field{
			{"req", "object", "the action: `id` and `action`; `turn` on an ask, with `held` on a mapping card's `pick` and `decline` (refused on any other card), and `revision` on a move or a preview, as the card was read; then what the write takes: `option` or `picks` (`pick`: `picks` for a card that is `several`, not beside `option`), `words` (`words`, and a `decline`'s and a `take_back`'s reason), `values` (`approve`, `give_secret`), `outcome`, `to` and `note` (`move`), `weighed` (`pick`, `words`, `approve`, `give_secret`), and `shown` (`pick`, `approve`: how many of the card's `follows` the client showed its person; a card with more is refused, and a pick that names it is taken where [`ApproveAsk`](#for-the-operator-alone) is taken). Over the network an `approve` is made by `ApproveAsk` alone: through `ActCard` it is refused, and a request in the clear is refused in that call's words. A field the action does not take is refused, a zero one too; a field no action has is refused without being named"},
			{"actor", "string", "who acts"},
		},
		requests: []string{`{"req":{"id":"ask:yd-greet:%d","action":"pick","turn":0,"option":1},"actor":"jo"}`},
		fields: []field{
			{"id", "string", "the card"},
			{"action", "string", "the action made"},
			{"state", "string", "the card's state read after the write; `answered` for a card that stands no more, a moved bead's"},
			{"turn", "number", "the card's turn read after the write"},
		},
		after: "The write's own answer rides beside, where it has one: `approved` (`ApproveAsk`'s), `keyed` (`GiveSecret`'s), `moved` ([`MoveBead`](#movebead)'s) and `preview`, the preview's row. A retry is safe: the request names the guard its card was read at, the ask's `turn`, the parked bead's `revision` or the preview's `revision`, and once the write is made the card stands at another, so the same request again is refused with `conflict` and writes nothing, a moved bead's included. When the call ends without a reply, read the card again to learn whether the write ran.",
	},
	{
		// After ActCard, so publishing its fixture page perturbs no earlier listing.
		method:   "Pages",
		says:     "Published pages the viewer holds a boundary leg to, newest publication first: pages whose originator is the viewer (empty originator reads as the yard's operator), any page for an operator, or pages shared with `page:shared` for any named user of the yard. An empty viewer gets no rows.",
		args:     []field{{"viewer", "string", "who reads the list; over the network this is filled in with the device's own user and naming anyone else is refused"}},
		requests: []string{`{"viewer":"jo"}`},
		fields: []field{
			{"[].id", "string", "the page bead's handle"},
			{"[].title", "string", "the page's title"},
			{"[].originator", "string?", "who the page is for; absent when empty (reads as the yard's operator)"},
			{"[].version", "number", "the current version number, derived from file-carrying notes"},
			{"[].published_at", "time", "when the current version was published (or when the page was created if it has no version yet)"},
			{"[].author", "string?", "who published the current version"},
			{"[].shared", "bool?", "`true` when the page carries `page:shared`; absent when private"},
			{"[].host", "string?", "the host the edge gave the page, where it opens (`https://<host>/`), behind the edge's login: told to an operator alone, since the edge lets in the account that owns the yard, so absent for any other reader and while the yard has none from the edge"},
		},
		after: "Published pages are stored as beads of type `kept-page` in stage `page` (a `created` event logged before schema 38 keeps the old `page` type word as written). Over the network, `Pages` is served for the device's own user (naming another user is refused as for `UserAsks`). Over the edge link or through the hosted router, a device is served as on the yard's own machine: `Pages`, `Bead`, the blob routes and `/user/events` answer by the same reading leg. Page scripts never run on a device. Open one row through [`Bead`](#bead) and read its files through `/user/blobs/<hash>` or `/user/blobs/note/<seq>/<n>`.",
	},
}

// apiDeviceChannelKey is the channel public key the doc's device
// registers: the base64url of the 32 bytes 65 to 96.
var apiDeviceChannelKey = func() string {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(65 + i)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}()

// apiOperatorCalls are the calls of the doc that OperatorCalls names:
// documented and held to the server as apiCalls are, on the socket and on
// the listener, where the device of the doc is the operator's. The
// socket-only calls (socketOnly) are held on the socket alone: on the
// listener the device half is refused each as a method the yard does not
// have (networkRefusal).
var apiOperatorCalls = []apiCall{
	{
		method: "LoginCode",
		says:   "Reads the code a code card shows: the code a harness's device-code sign-in printed for the person to type on its page, which the yard holds in the server's memory while the login waits for it ([crew.md](crew.md#the-yard-leads-a-harnesss-login)). A code card is an ask the yard asked with `shows_code`; its question and context name the page and never the code, which is in no note, event, mail, log or file, and no other call reads it. The daemon's lead holds the code with `ShowLoginCode`, a call of the yard's own (as `LoginWait` is): the code is forgotten when the login goes on, ends, or the server stops, and a login whose code was forgotten starts again with a new one. It is the operator's: on the socket for the user the card is to, and on the listener for a device of the operator and no other caller, from the yard's own machine, over https, or down the link from the edge in a call sealed or plain, as the code a sign-in page shows is given: it is used once, within minutes. The answer goes into no log.",
		args: []field{
			{"bead", "string", "the bead's handle or UUID"},
			{"ask", "number", "the code card's ask seq"},
			{"actor", "string", "the user reading it, the one the card is to; a device's is its user"},
		},
		requests: []string{`{"bead":"yd-crm","ask":%d,"actor":"jo"}`},
		fields: []field{
			{"code", "string", "the code to type on the sign-in page"},
		},
		after: "Refused with `This code is gone: the login it was for has ended.` for a card answered, declined or taken back (at once, though its login may run on), for a code the yard no longer holds, for an ask that is no code card, and for a user the card is not to; a client shows the refusal in the code's place.",
	},
	{
		method: "GiveSecret",
		says:   "Answers a secret ask (an ask of `Bead` with `secret`): the values go into the file the source's credential is read from, and the answer on the bead holds the names and never a value. A value is kept in that file and nowhere else: not in the store, an event, a note or the log, and no call reads one back. It is what `yardr bead answer --secret` does. It is the operator's to give: on the socket it is refused for anyone else and for a call that comes from the pane of an agent, whatever `actor` says, and on the listener it is there for a device of the operator and for no other caller. An ask with `secret.user` asks for that user's own address in the source instead: the value goes into the user's `env_file`, or with none set into `users/<user>.env` in the yard's home, which is then set; it is that user's to give or the operator's, on the socket and from a device of either, and it does not set the user's `notify`. An ask with `secret.crew` asks for that crew member's own credential in the source instead: the value goes into the crew member's `env_file`, or with none set into `crew/<name>.env` in the yard's home, which is then set; it is the operator's to give, on the socket and from a device of the operator, restarts nothing, and takes effect when the crew member next starts. An ask with `secret.harness` asks for that harness kind's API key instead: the names come from the kind's `login_env`; the values go into the operator's key file of the kind, `harness/<kind>/<operator>.env` in the yard's home, which every session of the kind on the operator's login reads as it starts (the crew, groups without `login_for`, the operator's conversations), and no crew member's `env_file` is set. It is the operator's to give, on the socket and from a device of the operator; it is kept in that file and not in the store, an event, a note or the log. Giving it restarts the sessions of that kind on the operator's login whose harness is not logged in (at its login screen, or answering a nudge that it is not), and new sessions use the key. An ask with `secret.as` asks for that user's own credential in the source instead: the value goes into the user's `env_file`, or with none set into `users/<user>.env` in the yard's home, which is then set; it is that user's to give or the operator's, on the socket and from a device of either, and the source needs no `notify` key. An ask with `secret.login` asks for the input of the harness login that waits under that reference instead: the value is handed to the waiting login and kept nowhere — not in a file, the store, an event, a note or the log — and the answer holds the names as any giving does; it is the operator's to give, on the socket and from a device of the operator, and is refused when no login waits under the reference. With `secret.as` beside it the login is that user's own (the sign-in `yardr user add --login` leads for them): the code its sign-in page shows is theirs to give, or the operator's for them, on the socket and from a device of either. A wait is the login of one user, recorded when its leader registers it (the user whose login the group it is led for carries, the operator's for a login led with no group), so a giving is refused, and the login left waiting, when the ask is for another user's login: `secret.as`, else the user it is asked of. Refused too: an ask that is declined or taken back, names that are not exactly `asks[].secret.env`, an empty value, and one with a line break or white space at either end; a refusal never repeats a value. Giving again replaces what was given. Every secret ask is weighty ([weighty cards](#weighty-cards)): the call is refused unless it says `weighed`, before anything is written, and the ask stays open. The answer is then a `noted` event in the stream.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"values", "object", "each name of `asks[].secret.env` to the value the person typed"},
			{"actor", "string", "who gives: the operator's name, or for an ask with `secret.user` or `secret.as` (a login's too) that user's"},
			{"weighed", "bool", "`true` once the person has seen the card's weight and passed the client's gate; left out, `false`, and a weighty card, which every secret ask is, is refused"},
		},
		requests: []string{
			`{"bead":"yd-crm","ask":%d,"values":{"CRM_UPDATE_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}`,
			`{"bead":"yd-crm","ask":%d,"values":{"CRM_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}`,
			`{"bead":"yd-crm","ask":%d,"values":{"PHONE_USER":"what-the-person-typed"},"actor":"jo","weighed":true}`,
			`{"bead":"yd-crm","ask":%d,"values":{"INPUT":"what-the-person-typed"},"actor":"jo","weighed":true}`,
			`{"bead":"yd-crm","ask":%d,"values":{"CRM_UPDATE_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}`,
			`{"bead":"yd-crm","ask":%d,"values":{"CRM_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}`,
			`{"bead":"yd-crm","ask":%d,"values":{"ANTHROPIC_API_KEY":"what-the-person-typed"},"actor":"jo","weighed":true}`,
		},
		fields: []field{
			{"given", "array of string", "the names that were written"},
			{"file", "string", "the file they are in, on the yard's machine; empty when the value went to a waiting login instead"},
			{"login", "string?", "the waiting login the value was handed to; absent for a source's credential"},
			{"credential", "string?", "where every variable of the source's credential is set now, in words; absent while one is still missing. With `user`, where the address is set; with `crew` or `as`, where the credential is set"},
			{"missing", "string?", "what the credential still wants, in words; absent when it is whole"},
			{"user", "string?", "whose own address was given, and whose file `file` is; with `harness`, whose login's key file `file` is; absent for a source's credential"},
			{"crew", "string?", "whose own credential was given, and whose file `file` is; absent for a source's credential, a user's address and a harness key"},
			{"harness", "string?", "the harness kind whose API key was given; absent for any other secret"},
			{"as", "string?", "whose own credential was given, and whose file `file` is; absent for a source's credential and for a user's address"},
			{"next", "string?", "with `user`: the command that comes next, in a line to show as it is: the one that tells the user through the source, or once that is set the one that sends a test message; with `crew` or `harness`: when the value takes effect, in a line to show as it is; with `as`: the command that tries it as that user, in a line to show as it is; absent for a source's credential"},
		},
		after: "The file and the store are two writes. When the yard wrote the file and could not record it, the error's message says so with the names and the file, and the ask is open still: give it again. When the call ends without a reply (the server went away), the value may be written: say so, never \"sent\", and give it again.",
	},
	{
		method: "ApproveAsk",
		says:   "Approves a run ask (an ask of `Bead` with `run`), and the yard runs the command the ask holds, as the one who approves: `run.command`, whole, and nothing else. It is what `yardr bead answer --approve` does, with `--value <name>=<value>` where the card asks for values in the clear (`run.ask`): a hook add the yard registers itself carries them to its register call with the URL and the secret, and keeps none; where the declaration names a check, a retry first lists what stands and adopts a webhook already aimed at the hook. In one write the yard checks that it would write the same card now, makes the change under the command's own check, and records the answer, which holds `ran`. A refused approval changes nothing, records nothing and leaves the ask open. It is the operator's to approve: on the socket it is refused for anyone else and for a call that comes from the pane of an agent, whatever `actor` says, and on the listener it is there for a device of the operator and for no other caller. A command that is a user's own (`subscribe <user> yardr`, `user set <user> tell=<parts>`, `user key <user> <source>`, `user device pair <user> <device>`) is approved by the one it was asked of, that user or the operator, on the socket; a device of that user is not served the call, except for a device pair approval for their own device, which the listener serves to it as it serves a giving of their own address, judged from the call's body, and `DevicePairCloseSelf`, which ends their own open pairing from their own device the same way. Refused too: an ask that proposes no command; one that was declined, taken back or approved already, since a command runs once for one ask; a `bead@peer`, since a command is approved in the yard that asked and never over a link; values the card asks for nothing of, and a missing one where it asks for any; and an ask whose card is from before the yard changed, where what the command names was replaced under its name or what it changes is no longer what `run.does` says. That one is declined, and asked again if it is still wanted. A weighty card ([weighty cards](#weighty-cards)) is refused unless the call says `weighed`; that refusal changes nothing and leaves the ask open, as it is. A routine card asks for no such word. A card that carries follow-ons (`follows` of the ask) is approved whole: the call names how many of them the client put in front of the person (`shown`), and one that names fewer is refused in the words \"this card carries N more commands that were not shown here; approve it where they are shown, or update this client\", changes nothing and leaves the card open, as a client written before follow-ons is refused on such a card alone; one that names more than the card carries now is refused with `conflict`. Its weight is the card's, every class of its follow-ons' with its own. Once the lead's own write is done, each follow-on is approved as if alone, in order and in a write of its own, until one is refused: that one and the ones after it stay open, as cards of their own, and the answer's `follows` says which ran (`ran`, each as this answer is), which wait (`wait`, their asks) and why the first of them was refused (`refused`). A follow-on is not approved alone while its lead waits. A strong card — one the yard weighs `trust` or `code` ([weighty cards](#weighty-cards)) — is approved from a device as any weighty card is, with `weighed`: the command runs, and the answer's event carries `via` and no `data.witness`. On a hosted yard the bead page approves it only under a fresh sign-in, which the answer's event records (`data.witness`); a stale witness, or another user's, refuses with the ask open. The answer is then a `noted` event in the stream, and the change is the command's own event, which carries `approved` with the bead and the ask.",
		args: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask note's seq"},
			{"actor", "string", "who approves: the operator's name, or for a command that is a user's own the name of the one it was asked of"},
			{"weighed", "bool", "`true` once the person has seen the card's weight and passed the client's gate; left out, `false`, and a weighty card is refused. A routine card takes it so"},
			{"values", "object", "each name of `run.ask` to the value the person gave in the clear; left out where the card asks for none"},
			{"shown", "number", "how many of the card's follow-ons (`follows` of the ask) the client showed the person whole; left out, `0`, and a card that carries any is refused"},
		},
		requests: []string{`{"bead":"yd-crm","ask":%d,"actor":"jo","weighed":true}`, `{"bead":"yd-crm","ask":%d,"actor":"jo","weighed":true}`},
		fields: []field{
			{"bead", "string", "the bead"},
			{"ask", "number", "the ask that was approved"},
			{"asker", "string", "who proposed the command"},
			{"argv", "array of string", "the command as it ran, in words, without the leading `yardr`: the one the ask proposed"},
			{"does", "array of string", "what the command changed, in the yard's words, as the card had them"},
			{"result", "string", "what the command printed, made by the yard: a line for each thing it changed, with a line break between them"},
			{"command", "string", "the command as it ran, whole, in the words its card says it: `yardr` and `argv`, with `connector` or `line` in place of a leading `pack` where the card names which it is. It is what `yardr bead answer --approve` prints, and a return value of this call alone: the stored answer keeps `argv` as it ran, and the ask's thread and the yard's inbox line say these words from the card"},
			{"pairing", "object?", "a pairing just opened, on the approval of a `user device pair` ask alone: beside the fields below it carries `yard`, this yard's name at the edge where the address is the edge's, and `channel_key`, the yard's channel public key where it has one, each absent where there is none. It is the direct return of this call alone: it stands in no note, answer, event or later read, the recorded `result` keeps only that a pairing was opened and that the code was shown to the approver alone, and a client that logs its calls drops this field as it drops a secret's values"},
			{"pairing.user", "string", "the user the pairing is for"},
			{"pairing.device", "string", "the device's name"},
			{"pairing.code", "string", "the code as it is shown (`XXXX-XXXX`), answered to the approver alone"},
			{"pairing.address", "string", "the address the device reaches the yard at"},
			{"pairing.expires", "time", "when the code runs out"},
			{"pairing.qr", "string", "what a QR code of the pairing holds: `<address>#<code>`, with `#<yard>` where the address is the edge's and the channel key as a fourth field where the yard has one"},
		},
		after: "The change and the answer are one write: the command ran and the ask is approved, or neither. For a `user device pair` approval the pairing opens in that same write and is published to the server's memory only once it commits: a refused approval — a stale card, a pairing already open (refused in the pairing's words, the ask staying open), a refused leave, a taken device name, a removed user — opens none and answers no code, and a pairing whose time has run out is ended in the transaction that opens the next. For a depot-push ask, the approval records `ran` as pending; the server then checks the card, source and token again before writing the assembly command and the depot's local Git config. It verifies both writes, never runs `git push`, and updates `ran` to say whether it ran or failed. A depot-push card and its answer are sent to the current operator alone on the listener, and its approval sentence is held from nonoperator devices in the event stream. When the call ends without a reply (the server went away), a client cannot know which: say \"the yard did not answer; read the card again\", never \"approved\", and read `Bead` again, where `asks[].ran` is there once the command ran.",
	},
	{
		method: "SourceGrants",
		says: "Every grant of the yard's sources: who may make which calls of each, and as whom, with when, by whom and on which card each call was given. It is what `yardr source grants` prints. It changes nothing. A record is one source, one holder (a group or a crew member) and one user called as, `as`, absent for a plain grant: a holder's plain grant and its grant as a user are two records. " +
			"`calls` holds `read`, the grant of every read call of the source, and the names of calls granted one by one, an update call always so. " +
			"`kinds` maps each entry of `calls` to its kind, `read` or `update`, as the source's file declares it, for a client that has not the file: `read` is `read`, and a call granted by name has the kind its declaration gives it, so a read call granted by name is not taken for an update. A call whose kind the yard cannot tell has no entry, because its source is gone, its file is one this yard does not read, or the file no longer has the call: take it for an update, as a client does that does not read `kinds`. " +
			"`given` maps each entry of `calls` to that call's own grant: `at` and `by`, and where it was approved on a card `bead`, `ask` and `asker`, who asked it, absent where the ask's note is gone. A call granted before the yard kept `given`, whose history was pruned by then, has no entry: show it as not kept, and never with the record's `at` and `by`, which are when the record last gained a call and who gave it, for no call in particular. " +
			"It is the operator's to read: on the socket it is a read, served as every read of the store is to a caller on the yard's machine, and on the listener it is there for a device of the operator and for no other caller, since the whole grant graph is theirs. It changes nothing, but the operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list.",
		args: []field{
			{"source", "string", "the source whose grants are read; empty or left out for every source's"},
		},
		requests: []string{`{}`},
		fields: []field{
			{"[].source", "string", "the source"},
			{"[].group", "string?", "the group that holds it, each session it starts; absent for a crew member's"},
			{"[].crew", "string?", "the crew member that holds it; absent for a group's"},
			{"[].as", "string?", "the user whose credential a call under it is made with; absent for a plain grant"},
			{"[].calls", "array of string", "`read` and the names of calls granted, sorted"},
			{"[].kinds", "object?", "each entry of `calls` to its kind, `read` or `update`, as the source's file declares it, keyed by the entry; a call with no key is one whose kind the yard cannot tell (its source is gone, its file is one this yard does not read, or the file no longer has the call): take it for an update. A record with none has no `kinds`"},
			{"[].at", "time", "when the record last gained a call: the record's, for no call in particular"},
			{"[].by", "string", "who gave the last call added to the record; it is the record's, for no call in particular"},
			{"[].given", "object?", "each entry of `calls` to its own grant, keyed by the entry; a call with no key was granted before its history was kept, and a record with none has no `given`"},
			{"[].given{}.at", "time", "when the call was granted"},
			{"[].given{}.by", "string", "who granted it"},
			{"[].given{}.bead", "string?", "the bead of the card it was approved on; absent for a grant given at a terminal"},
			{"[].given{}.ask", "number?", "the ask it was approved on; absent for a grant at a terminal"},
			{"[].given{}.asker", "string?", "who asked it; absent for a grant at a terminal, and where the ask's note is gone"},
		},
	},
	{
		method: "SessionScreen",
		says:   "Reads what a running session's pane shows: its visible screen with the terminal's ANSI styling, so the operator sees whether something hangs (a dialog, a login screen, a spinner). `session` is a session id, the herdr agent name of a live session (starting or running), or a crew member's name, in that order; the agent name is the name the board shows, and a crew member's is its own session's screen. The read is passive: it moves nothing in the pane, on the alternate screen or off it. The reply is the screen alone: no width or height rides with it, and a client that draws it measures them itself. It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller. A screen can show what an agent printed, a secret among it, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).",
		args: []field{
			{"session", "string", "a session id, a live session's herdr agent name, or a crew member's name for its own session's screen"},
		},
		requests: []string{`{"session":"yardmaster"}`},
		fields: []field{
			{"screen", "string", "the pane's visible screen, with the terminal's ANSI styling"},
		},
	},
	{
		method: "InterruptSession",
		says:   "Soft-cancels the turn of a running agent: presses Escape once in its pane, through the runner, and never ends the pane or the process. `session` is a session id, the herdr agent name of a live session, or a crew member's name, as for [`SessionScreen`](#sessionscreen); a crew member's name is its line session, else its one live conversation session (several are refused, naming their agents). It is refused, with nothing sent, for a session that is not running, one with no pane, a yard whose server has no runner to send with, a pane that is no longer the session's (the herdr session or shell recorded for it is not the pane's now, checked before the read and again at the key, so a reused pane gets none), an agent a fresh read does not show working, and a harness other than `claude`, `codex` and `agy`. A reply says the key was sent, not that the turn has ended: read the session's screen or status for that. It is the operator's alone, on the socket alone: refused from every agent's pane, a crew member's included, and not served on the listener.",
		args: []field{
			{"session", "string", "a session id, a live session's herdr agent name, or a crew member's name"},
		},
		requests: []string{`{"session":"yardmaster"}`},
		fields: []field{
			{"sent", "bool", "`true`: the interrupt key was sent; a call that sends none is an error"},
		},
	},
	{
		method:   "Providers",
		says:     "Lists the yard's harness kinds in display order with where each is used, and the maker of each provider word the yard's sources map a kind to. One row names the kind, label and provider (its maker), whether a herdr group or crew member runs it, the groups and crew members on it with each one's model (empty when the harness's own default applies) and the provider it burns, and the installed agent's available models. Model listers run only for kinds in use, concurrently, under the lister's 20-second bound. A kind not in use has no models and `models_unknown` is `not in use`; a kind in use has no lister or a failing lister names that result in `models_unknown`. It changes nothing. It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller.",
		requests: []string{`{}`},
		fields: []field{
			{"kinds", "array", "the harness kinds in display order"},
			{"kinds[].kind", "string", "the harness kind"},
			{"kinds[].label", "string", "the harness's display label"},
			{"kinds[].provider", "string", "who provides the harness: its maker, not the provider a group or crew member of it burns"},
			{"kinds[].installed", "bool", "whether the kind's executable is on the daemon's PATH"},
			{"kinds[].fetch", "bool", "whether yardr pins a file of this kind for the yard's system and architecture"},
			{"kinds[].ways", "array", "the sign-in ways offered first, in order: each login_recipe method's label, then API key when login_env names variables"},
			{"kinds[].signed_in", "string", "`key` when every login_env variable is set in the operator's key file, `login` when the kind is in use and not signed out or a latest login_led proves it, otherwise empty; a kind logged in by hand and never run has no such evidence and reads empty"},
			{"kinds[].in_use", "bool", "whether a herdr group or crew member runs this kind"},
			{"kinds[].groups", "array", "the herdr groups that run this kind"},
			{"kinds[].groups[].name", "string", "the group name"},
			{"kinds[].groups[].model", "string", "the configured model, empty for the harness's own default"},
			{"kinds[].groups[].provider", "string", "the provider the group burns: its `provider` setting, else its kind's mapping in a source's limits table, else empty"},
			{"kinds[].groups[].routed", "bool", "whether any route names the group"},
			{"kinds[].crew", "array", "the crew members that run this kind"},
			{"kinds[].crew[].name", "string", "the crew member name"},
			{"kinds[].crew[].model", "string", "the configured model, empty for the harness's own default"},
			{"kinds[].crew[].provider", "string", "the provider the crew member burns, as a group's is"},
			{"kinds[].crew[].routed", "bool", "always false: routes name groups, not crew members"},
			{"kinds[].models", "array", "models the installed agent offers, empty while not in use or unavailable"},
			{"kinds[].models_unknown", "string", "`not in use`, `no model lister`, or the lister's error; empty when models were listed"},
			{"providers", "array", "each provider word a source's limits table maps a kind to, by name; empty where none does"},
			{"providers[].name", "string", "the word"},
			{"providers[].label", "string", "the maker of the first kind that maps to the word and has one, such as `Anthropic`"},
		},
		after: "`provider` of a group or crew member is the name of what it burns, read from the sources' limits tables alone, with no command run: its `provider` setting where it has one, even where no source lists it, else the mapping of its kind in the limits table of the first source by name that lists the kind, else empty. Its kind is that of the row that lists it, so a member that names none is read under the yard's default kind. The groups and crew pages of the web UI show the same name, except that they apply no default kind.\n\n" +
			"`providers` names the maker of each word, once, for a client that shows a provider by it: the words are those of every source's table, whether a group or crew member burns them or not, so the words `ProviderStatus` keys its `limits` by find their label here too. A client shows the `label` and falls back to the `name`. The `label` is the maker of the first kind that maps to the word and has one, reading the sources by name, the order a kind is resolved to its word in, and each source's kinds by name: where kinds of different makers map to one word, the first wins. A word none of whose kinds has a maker is absent, and so is a `provider` setting that no source maps.",
	},
	{
		method: "ProviderStatus",
		says: "Reads what the store holds of the yard's providers: the usage windows the daemon last told of each, which source answers for each harness kind, the groups that are paused and the harness kinds whose sign-in was lost. " +
			"It answers from the store alone and runs no agent and no limits command, so a client may ask as often as it likes, where `Providers` runs the installed agents and takes up to 20 seconds. It changes nothing. " +
			"It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller, to whom it is a method the yard does not have. " +
			"The words of a limits command that failed, which `unknown` carries, name its program and end with what it printed on stderr. The listener takes it over https or from the yard's own machine. A paired device of the operator can also read it down the edge link, as it can an approval ([edge.md](edge.md#footplate-through-the-link)); the listener refuses it when the proxy in front of the yard says the request came in plain. " +
			"A call that came down the link plain lets the edge read those words; one that came sealed it cannot. " +
			"Every list is an array, empty where there is nothing to say.",
		requests: []string{`{}`},
		fields: []field{
			{"limits", "array", "the latest answer told of each provider under each login, by source, provider and login; none for a provider the daemon has told of no answer"},
			{"limits[].source", "string", "the source of the yard that answered"},
			{"limits[].provider", "string", "the provider as the source's file names it, which the `provider` of a `kinds` row is"},
			{"limits[].login", "string", "whose login was read: `ambient` for the one the provider reads on the yard's machine, `env:` and a digest for a group's own, taken from the entries of its env file that carry its kind's login (`login_env` and `home_env` in the kind's harness file), which says nothing of what they hold. A group whose file sets none of them is read as `ambient`"},
			{"limits[].at", "time", "when the daemon told this answer: when it last changed in one of the ways below, which is long ago for a provider that stays quiet, and not when it was last read"},
			{"limits[].plan", "string", "the plan the provider names; empty where it names none, and for an answer that failed"},
			{"limits[].windows", "array", "the provider's usage windows as it reported them; empty for an answer that failed"},
			{"limits[].windows[].label", "string", "the provider's name for the window: `5h`, `weekly`"},
			{"limits[].windows[].model", "string?", "the one model the window counts for, in the provider's words; absent for a window every model draws from"},
			{"limits[].windows[].used_percent", "number?", "how far the window is used, as a percent; absent where the provider counts instead (`used` and `limit`)"},
			{"limits[].windows[].target_percent", "number?", "the share of the window that has passed, where the provider says"},
			{"limits[].windows[].resets_at", "time?", "when the window resets, where the provider says"},
			{"limits[].windows[].used", "number?", "how much of the window is used, where the provider counts"},
			{"limits[].windows[].limit", "number?", "how much the window allows, where the provider counts"},
			{"limits[].unknown", "string", "why the provider gave no answer, in the words of its failure; empty for an answer"},
			{"kinds", "array", "every harness kind, in display order"},
			{"kinds[].kind", "string", "the harness kind"},
			{"kinds[].source", "string", "the source of the yard that says the limits of the kind; empty where none does"},
			{"kinds[].provider", "string", "the provider that source names for the kind, whose `limits` rows under the login `ambient` are the kind's; empty where no source says"},
			{"kinds[].unknown", "string", "where no source says the limits of the kind, the words that say so; empty otherwise"},
			{"paused", "array", "each group that starts agents and has a limit of 0, which claims no bead until its limit is raised and lets the sessions it has run on"},
			{"paused[].group", "string", "the group"},
			{"paused[].kind", "string", "the harness kind its agents are: the group's own, or the yard's default"},
			{"paused[].paused_limit", "number?", "the limit `provider off` paused the group from, which `provider on` gives it back; absent where nothing is remembered, and on gives 1 ([groups.md](groups.md#a-provider-turned-off-and-on))"},
			{"signed_out", "array", "each harness kind whose sign-in was lost, by kind"},
			{"signed_out[].kind", "string", "the harness kind"},
			{"signed_out[].at", "time", "when a session of it last stopped because its harness is not logged in"},
			{"signed_out[].crew", "string", "the crew member whose session it was; empty for a bead's session"},
			{"signed_out[].group", "string", "the group whose session it was; empty for a crew member's"},
		},
		after: "`limits` is what the daemon told, not what it reads now. The daemon asks a provider for its windows when it starts and when a source comes to answer for other kinds (for every group of agents and crew member), when a harness has stopped on a usage limit, at the reset it waited for and for a route that gates on them, and keeps each answer for a minute or five. It tells the store, as a `limits_read` event, only when what it read differs from what it last told: the first answer after it starts, the plan, which windows there are, a window used up or no longer, a window's reset moving by more than 10 seconds, a window's used share moving into another step of five points (41% after 42% tells nothing, 46% does), and a failure beginning, ending or changing its words. A failed read has no plan and no windows, and its `unknown` says why. The latest 500 `limits_read` events are read, so a provider none of them names is not in `limits`. A login the daemon did not carry when it last started is left out unless it was told after that start, since one it no longer reads is told no more: the daemon says at each start which logins it carries, `ambient` and the login of each group of agents whose env file sets one, and a daemon from before it said so leaves every login in. What a source says of itself, the machine's load among it, is told by the same rule as a `source_read` event instead, in steps of ten points and not five, so that a load moving every few minutes does not push providers out of those 500: it has no row in `limits`, and [`Routes`](#routes) reads it.\n\n" +
			"`kinds` says which source and provider answer for a kind by what the yard's sources declare, as the daemon resolves one, and asks nothing: the row of `limits` with that `source` and `provider` under the login `ambient` is the kind's answer. A group whose own `provider` setting or env file reads another login is not mapped here. A kind no source declares has no source and no provider, and `unknown` says so.\n\n" +
			"`signed_out` reads the latest 500 `session_harness_error` and the latest 500 `login_led` events: a kind is listed while its latest `session_harness_error` of the reason `not_logged_in` is later than its latest `login_led` of the step `logged_in` or `logged_in_elsewhere`. The yard logs the first when a login it led is made. The daemon logs the second the first time a session of the kind is seen working after the error, so a login the operator makes by hand in another terminal, followed by `yardr bead release` or `yardr crew restart`, ends it too. A daemon that starts again takes up the kinds the events still list, so a session of the kind seen working ends the listing after a restart too.",
	},
	{
		method: "SourceStatus",
		says: "Reads what the store holds of the yard's declared sources: for each, whether a call of it can be made now and how its service last answered, so that a view can show which sources are connected. " +
			"It makes no call and runs no command, so a client may ask as often as it likes. It looks at the file a source's credential is read from as a call does, and says only what that comes to, never the file, its path or why a credential is not there. It changes nothing. " +
			"It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller, to whom it is a method the yard does not have. " +
			"The listener takes it over https or from the yard's own machine. A paired device of the operator can also read it down the edge link, as it can an approval ([edge.md](edge.md#footplate-through-the-link)); the listener refuses it when the proxy in front of the yard says the request came in plain. " +
			"The list is an array, empty where the yard declares no source.",
		requests: []string{`{}`},
		fields: []field{
			{"sources", "array", "every declared source, by name"},
			{"sources[].source", "string", "the source's name"},
			{"sources[].credential", "string", "whether a call of the source can be made now: `set` where a read call can (a source whose file names no credential is `set`), `missing` where it cannot for want of the credential (the file it is read from is not set, is gone, is open to others or does not set the name) or of the command that mints it (the file names a mint, and the source has no command to make it), `held` where the credential was given for another host than the source's calls go to now, so that it is not sent there, or `unread` where this yardr does not read the source's file. An update call may still lack its own credential where a read call can be made: the row says the read"},
			{"sources[].check", "string", "the call the source's file names as its check, which `yardr source check` and `yardr doctor --try` make; empty where it names none"},
			{"sources[].last", "object?", "the last call of the source that its service answered, `yardr source check` included; absent where no call of it has been answered"},
			{"sources[].last.call", "string", "the call"},
			{"sources[].last.status", "number", "the status the service answered with (200 for the answer of a command)"},
			{"sources[].last.at", "time", "when the answer was logged"},
		},
		after: "`last` is the newest `source_call` event of the source whose call a service answered, among the yard's latest 500: a call refused before it was sent or left without an answer is passed over, and so is a check that was not sent or got no answer. A refusal is as likely as a success, so a client shows `status` with `credential`: a credential that is `set` and was answered `401` is one the service does not take. The yard asks no source by itself, so `last` is as old as the last call or check, and `yardr source check <name>` gives a fresh one.\n\n" +
			"`credential` is what `yardr doctor` says of a source in its `sources:` notes, as a word: `missing` and `held` are its `no call of it can be made`, and `unread` its `file is not read by this yardr`.",
	},
	{
		method: "ProviderStep",
		says: "Takes one step of one harness kind. `install` and `sign_in` file the yard's next card on the provider journal `yard-providers` and answer the journal bead handle and open ask seq; `off`, `on` and `remove` are the operator's own writes, done at once with no card, and answer what they did. " +
			"It is the operator's device call. On the socket it takes `actor` as UninviteTeammate does, and on the listener the authenticated device user is the recipient and an `actor` in the body is ignored; a member's device and a credential with no device are answered as for a method the yard does not have. " +
			"The yard is the asker of a card, never the calling operator. `requested_by` records the calling user and the filing carries the device as its audit. " +
			"For `install` and a `sign_in` that files a card, the same open kind-and-step card is returned on replay and for another operator; only the first operator receives it. For those steps, dedupe precedes refusals about their current state; `off`, `on` and `remove` read no journal. " +
			"`install` files a weighty card to install the harness pinned for this machine. Approval downloads the pinned file over https, checks its size and sha256, extracts its named archive member when specified, and runs any pinned installer arguments directly without a shell; the resulting executable must answer `--version`. It runs on the yard's machine, whichever operator device approved it, and is refused when the harness is already installed or has no pin for this system and architecture. " +
			"`sign_in` files the yard's own ask `How should <label> sign in?`, one option per way of the kind (its login recipe's methods, then `API key` where it names a `login_env`), marks it on the journal's metadata as `harness_login_ask:<kind>`, and logs `login_led` `asked` there; the daemon takes the mark up and leads the login on the journal as it leads a crew member's ([crew.md](crew.md#the-yard-leads-a-harnesss-login)): the page and code asks or the `secret.harness` key ask, then the check. While a login of the kind is led, from Providers or for a crew session whose harness is not logged in, `sign_in` answers that lead's ask (on the crew member's journal for a seat's) and files nothing. " +
			"`off` pauses every herdr group whose own kind, or the yard's default kind, is the kind, each remembering the limit it had (`paused_limit`), and sets each limit to 0. `on` gives each paused group of the kind its remembered limit back and clears it, and 1 to a group with nothing remembered. Neither takes `weighed`: each changes only group limits, as a save of a group's limit alone does ([`PutGroupSettings`](#putgroupsettings)), and each is the undo of the other, which the yard keeps no record of. `remove` deletes the operator's API key file of the kind and runs the harness's own logout (`logout` in its harness file) where it is installed; its groups stay paused and the harness stays installed. It cannot be undone, so it is refused without `weighed`, before it reads or deletes anything of the kind, in the words of a weighty card of the class outside. `off` and `on` are written as the operator, as a save of a group is, and each `group_set` they write says the device it came by (`via`). A call from the pane of a crew member or of a bead's agent on the socket is made as that member or session, whatever `actor` names: `off` and `on` are written as them, as a group's limit set there is, and `remove` is refused, as it is to anyone but the operator. A card the yard filed for one of them before it did them at once stays open and is approved as before, and a terminal files one with `yardr ask --run provider off <kind>` and `yardr ask --run harness logout <kind>`. " +
			"The operator's device token goes with the request. A plain call down the link may expose it to the edge; if the edge says it came in plain HTTP, the listener refuses and warns that the token may have crossed in the clear, so remove and pair the device again. " +
			"The listener otherwise takes the call only over https or from the yard's own machine, and down the edge link from a paired operator device.",
		args: []field{
			{"kind", "string", "the harness kind"},
			{"step", "string", "the provider step: `install`, `sign_in`, `off`, `on` or `remove`"},
			{"actor", "string", "who calls: the operator's name on the socket"},
			{"weighed", "bool", "`true` once the person has seen that removing a sign-in cannot be undone and has passed the client's gate; left out, `false`, and `remove` is refused with `removing <label>'s sign-in is weighty (outside)`; no other step asks for it"},
		},
		requests: []string{`{"kind":"codex","step":"on","actor":"jo"}`},
		fields: []field{
			{"bead", "string", "the `yard-providers` journal handle of the card `install` or `sign_in` filed; empty for any other step"},
			{"ask", "number", "the seq of the open ask on that journal; `0` for any other step"},
			{"done", "string?", "for `off`, `on` and `remove`, what the step did, a line for each: `group <name>: limit <was> -> <is>` for each group `off` or `on` changed, and `deleted <file>` or `no API key file at <file>`, then `ran <logout>: <what it printed>` or `ran no logout`, for `remove`; absent for a card"},
		},
		after: "An unknown kind and an unsupported step are refused without doing or filing anything. Each refusal of `off`, `on` and `remove` is one line: `off` and `remove` while a crew member runs the kind (`Codex is run by crew porter: move them to another harness first`; `crew set <name> kind=<other>` moves one), `off` for a kind no group runs (`No group runs Codex: nothing to turn off`) or whose groups are all paused (`Codex is off already`), `on` for a kind no group runs (`No group runs Codex: make one in Build`) or none of whose groups is paused (`Codex is on already`), and `remove` while a group of the kind is not paused (`Codex is on: turn it off first`); a kind no group runs is off. `sign_in` is refused for a kind not installed on the yard's machine or with no way to sign in; after a replay, an existing open card is returned before that refusal. The approval of a card for `off` or `on` is refused as stale if the kind's group set, limits or remembered limits changed after filing, and one for `remove` if the key file appears or disappears, or its logout command changes. A card is marked `provider_step: {kind, step}` in its journal and ask context. Only an open ask the yard wrote is returned as the standing card, and a bead named `yard-providers` that the yard did not make as its journal refuses `install` and `sign_in`: any agent can make that bead, or put an ask on it, before the first step is asked. `off`, `on` and `remove` read no journal.",
	},
	{
		method: "Line",
		says:   "Reads one depot's line: every flow that governs the depot, the depot's own first and then one per type, with its stages in the flow's order, who serves each stage, its stage file and the prompts of its groups and of the crew, whole. A stage file carries the digest a save of it is held to and, where its `## Ask` section is broken, the warning of it; a store flow's also carries the text its latest save replaced, which the yard keeps in its `stage-history/` directory, so that one more save puts it back. A store flow that stands in front of a file of the depot's repository says which file it is, the source the repository is read at now and the command that points the depot back at it (`shadows`), whether or not anything differs, and where it differs from it (`differs_from_repo`, on the flow and on each stage whose file differs), compared as both stand now, so it does not say which side moved. It changes nothing. The representative route of a stage is the route a probe bead of the depot, of the flow's type (the default type where the flow has none) at the default priority with no labels reading as the operator's would take, answered whole; every other effective route of the stage stands behind it with its id, scope, filters and first group, so a stage whose labelled, urgent or another user's beads take a different rule shows that rule. A rule's scope is `this depot's own` where it names the depot and `yard-wide` where it names none: a yard-wide rule serves every depot with no own route of its match key. Each filter is named and shown as unset where it is unset: an empty `type` takes any type, empty `labels` no label, an empty `priority` any priority, and an empty `originator` the operator's beads alone. A prompt a card cannot carry says why, by the card's own rules, and one that cannot be read names the paths tried and fails nothing else; no env file path stands anywhere in the answer. It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller. A `cmd` and a prompt are the operator's to read alone, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)). A depot the yard has not is `not-found`.",
		args: []field{
			{"depot", "string", "the depot whose line is read"},
		},
		requests: []string{`{"depot":"yard"}`, `{"depot":"notes"}`, `{"depot":"linegit"}`},
		fields: []field{
			{"depot", "string", "the depot"},
			{"kind", "string", "the depot's kind: `git` or `dir`"},
			{"flows", "array", "the flows governing the depot, its own first, then one per type"},
			{"flows[].name", "string", "the flow's name"},
			{"flows[].type", "string", "the bead type the flow governs; `\"\"` for the depot's own"},
			{"flows[].source", "string", "`repo@<commit>` for a git depot's repository flow, `repo (directory)` for a dir depot's directory flow, `pack <name>` for a line-managed store flow, `store` for any other store flow"},
			{"flows[].directory", "string?", "the directory a dir depot's directory flow was read from; absent on any other flow"},
			{"flows[].shadows", "object?", "the repository file this store flow stands in front of, the source it was read at now, and the command that points the depot back at it; absent on a repository flow and on a store flow that shadows nothing"},
			{"flows[].shadows.file", "string", "the file as the depot's repository names it: `.yardr/flows/default.flow` for the depot's own flow, `.yardr/flows/type/<type>.flow` for a type's, or the named flow file a type's copy was made from"},
			{"flows[].shadows.source", "string", "where the repository is read now, as `source` says it of a repository flow: `repo@<commit>` for a git depot, `repo (directory)` for a dir depot; it moves with the base, and is kept nowhere"},
			{"flows[].shadows.back", "string", "the command that points the depot's flow, or its type's, back at the repository: for a type whose flow stands in front of a named flow of the repository (the depot's own `default.flow` among them), the pointer back at that flow (`yardr depot flow <depot> --type <type> <flow>`, as `flow copy-repo` answers it for a copy); empty where a store flow of that name stands in front of the file, since a pointer to the name would lead to it, so that flow has to be removed or renamed first; and for any other flow the clearing of its pointer (`yardr depot source <depot> flow [--type <type>] depot`). It is read off the file the flow stands in front of and does not say what a pointer led to before a copy, which the yard keeps no record of"},
			{"flows[].differs_from_repo", "bool?", "`true` where a flow in the store reads other than the files of the depot's repository it stands in front of, compared as both stand now: its stages and transitions, the file of one of its stages, a flow file there that does not parse, or, for the depot's own flow, a type's file there that no pointer of its own answers for. It does not say which side moved, since the yard records nothing of what a copy was made from. Absent where nothing differs, on a repository flow and on a store flow that stands in front of no file"},
			{"flows[].stages", "array", "the stages in the flow's order"},
			{"flows[].stages[].stage", "string", "the stage"},
			{"flows[].stages[].next", "array of string", "the stages a bead in it may move to, in the flow's order; empty where the flow allows none"},
			{"flows[].stages[].outcomes", "array?", "how work in the stage can end, as the flow offers it; absent where it offers none"},
			{"flows[].stages[].outcomes[].name", "string", "the outcome's name"},
			{"flows[].stages[].outcomes[].to", "string", "the stage it sends the bead to"},
			{"flows[].stages[].outcomes[].max", "number?", "how many rounds back to `to` this outcome allows; absent where there is no limit"},
			{"flows[].stages[].outcomes[].then", "string?", "the stage it sends the bead to once `max` rounds are used; absent where there is no limit"},
			{"flows[].stages[].terminal", "bool", "whether entering the stage closes the bead"},
			{"flows[].stages[].route", "object?", "the stage's representative route, whole; absent where no route serves the stage, which `warnings` then says"},
			{"flows[].stages[].route.id", "string", "the route's id"},
			{"flows[].stages[].route.scope", "string", "`this depot's own` or `yard-wide`"},
			{"flows[].stages[].route.filters.type", "string", "the bead type it takes; `\"\"` takes any"},
			{"flows[].stages[].route.filters.labels", "array of string", "every label a bead must have; empty takes none in particular"},
			{"flows[].stages[].route.filters.priority", "string", "`P0-P1`, `P0`, or `\"\"` for any priority"},
			{"flows[].stages[].route.filters.originator", "string", "the user whose beads it takes; `\"\"` takes the operator's alone, `any` every originator's"},
			{"flows[].stages[].route.chain", "array", "the route's groups in order, each with its quota condition where it carries one (`when`, absent where it always holds)"},
			{"flows[].stages[].route.chain[].name", "string", "the group"},
			{"flows[].stages[].route.chain[].when", "string?", "the quota condition for this group in the chain; absent where it always holds"},
			{"flows[].stages[].route.chain[].runner", "string", "`herdr`, `exec`, `manual` or `peer`"},
			{"flows[].stages[].route.chain[].cmd", "string?", "an exec group's command, whole; absent on any other runner"},
			{"flows[].stages[].route.chain[].kind", "string?", "a herdr group's kind, as its sessions start; absent on any other runner and where neither the group nor the yard names one"},
			{"flows[].stages[].route.chain[].model", "string?", "a herdr group's model; absent where it names none"},
			{"flows[].stages[].route.chain[].yard", "string?", "the linked yard for a peer group; absent on any other runner"},
			{"flows[].stages[].route.chain[].members", "array of string?", "a manual group's members; absent on any other runner, and where none are listed anyone may move a bead on"},
			{"flows[].stages[].route.chain[].prompt", "object?", "a herdr group's prompt where its config names one; absent otherwise"},
			{"flows[].stages[].route.chain[].prompt.path", "string", "the prompt file as the config names it"},
			{"flows[].stages[].route.chain[].prompt.source", "string?", "`depot`, `home`, `pack <name>` for a line's installed copy, or `file` for a file as it stands; absent where the prompt was not found"},
			{"flows[].stages[].route.chain[].prompt.found", "string?", "where the text was found: relative to the depot's root for a file of the depot, else absolute; absent where none was"},
			{"flows[].stages[].route.chain[].prompt.commit", "string?", "the depot base commit the prompt was read at; absent where it was read from elsewhere or a directory"},
			{"flows[].stages[].route.chain[].prompt.text", "string", "the prompt whole; `\"\"` where it cannot be read, which `tried` and `error` then say"},
			{"flows[].stages[].route.chain[].prompt.digest", "string?", "the digest a yard-written prompt file is named by, in hex; for any other prompt a card can carry, the SHA-256 of its text: what a save by `PutPrompt` is held to; absent otherwise"},
			{"flows[].stages[].route.chain[].prompt.carriable", "bool", "whether a card can carry the prompt whole"},
			{"flows[].stages[].route.chain[].prompt.why", "string?", "why a card cannot carry it, by the card's own rules; absent where it can"},
			{"flows[].stages[].route.chain[].prompt.tried", "array of string?", "the paths the lookup tried, in order; an unreadable prompt names every path whose read failed; absent where none were tried"},
			{"flows[].stages[].route.chain[].prompt.error", "string?", "why the lookup could not read the prompt; absent where it could"},
			{"flows[].stages[].route.limit", "number?", "the first group's seat limit, `0` pausing the group; absent where the first group is not in the yard's groups"},
			{"flows[].stages[].other_routes", "array", "every other effective route serving the stage, each with its `id`, `scope` and `filters` as the representative's, and its `group`, the chain's first group"},
			{"flows[].stages[].other_routes[].id", "string", "the route's id"},
			{"flows[].stages[].other_routes[].scope", "string", "`this depot's own` or `yard-wide`"},
			{"flows[].stages[].other_routes[].filters", "object", "the route's filters, with each unset one shown"},
			{"flows[].stages[].other_routes[].filters.type", "string", "the bead type it takes; `\"\"` takes any"},
			{"flows[].stages[].other_routes[].filters.labels", "array of string", "every label a bead must have; empty takes none in particular"},
			{"flows[].stages[].other_routes[].filters.priority", "string", "`P0-P1`, `P0`, or `\"\"` for any priority"},
			{"flows[].stages[].other_routes[].filters.originator", "string", "the user whose beads it takes; `\"\"` takes the operator's alone, `any` every originator's"},
			{"flows[].stages[].other_routes[].group", "string", "the chain's first group"},
			{"flows[].stages[].open", "number", "the open beads in the stage that this flow governs, counted once and split by no rule"},
			{"flows[].stages[].warnings", "array?", "why beads in the stage wait, as `flow show` prints them; absent where nothing waits so"},
			{"flows[].stages[].stage_file", "object?", "the stage's file where it has one; absent where it has none"},
			{"flows[].stages[].stage_file.path", "string", "the file, as `flow show` names it"},
			{"flows[].stages[].stage_file.text", "string", "the file whole"},
			{"flows[].stages[].stage_file.digest", "string", "the SHA-256 of `text` in lower case hex, as `sha256sum` prints it: what a save of the file is held to (`--digest` of `yardr flow set-stage`)"},
			{"flows[].stages[].stage_file.prior_digest", "string?", "the SHA-256 of the text the latest save of a store flow's stage file replaced (a `yardr flow copy-repo` that wrote over the file counts as one), which the yard keeps (`<home>/stage-history/<sha256>`); absent where that save created the file, where the kept text is gone, is not what its name says or is longer than 32 KiB, and on a flow of a depot's repository"},
			{"flows[].stages[].stage_file.prior_text", "string?", "that text whole, as `yardr flow set-stage <flow> <stage> -f <home>/stage-history/<sha256>` puts it back; absent where `prior_digest` is"},
			{"flows[].stages[].stage_file.warning", "string?", "where the file's `## Ask` section is broken, as `<path>: <why>`, which `yardr flow show` warns of too; a save is never refused for it; absent where it is not"},
			{"flows[].stages[].differs_from_repo", "bool?", "`true` where the stage file of a store flow, or its lack of one, differs from the repository's file for the stage, byte for byte (a file with nothing in it is none); absent where it does not, and on a repository flow"},
			{"crew", "array", "the crew members, each with its prompt where its config names one (as a stage's prompt says it); a member with none carries its name alone"},
			{"crew[].name", "string", "the crew member"},
			{"crew[].prompt", "object?", "the crew member's prompt where its config names one; absent otherwise"},
			{"crew[].prompt.path", "string", "the prompt file as the config names it"},
			{"crew[].prompt.source", "string?", "`depot`, `home`, `pack <name>` for a line's installed copy, or `file` for a file as it stands; absent where the prompt was not found"},
			{"crew[].prompt.found", "string?", "where the text was found: relative to the depot's root for a file of the depot, else absolute; absent where none was"},
			{"crew[].prompt.text", "string", "the prompt whole; `\"\"` where it cannot be read, which `tried` and `error` then say"},
			{"crew[].prompt.digest", "string?", "the digest a yard-written prompt file is named by, in hex; for any other prompt a card can carry, the SHA-256 of its text: what a save by `PutPrompt` is held to; absent otherwise"},
			{"crew[].prompt.carriable", "bool", "whether a card can carry the prompt whole"},
			{"crew[].prompt.why", "string?", "why a card cannot carry it, by the card's own rules; absent where it can"},
			{"crew[].prompt.tried", "array of string?", "the prompt path the crew read; present where that file could not be read"},
			{"crew[].prompt.error", "string?", "why the lookup could not read the prompt; absent where it could"},
		},
	},
	{
		method: "ReadyStages",
		says:   "Lists every reusable, non-terminal stage of every line this yard knows, in name order. Each imported record of a line name stands once, with the most recently applied record winning, and each embedded line whose name no record imported stands after it. A record whose source directory cannot be read is listed with `error` and no stages. The optional `type` filters the mapped stage type: `ai` for herdr, `human` for manual or ungrouped, `script` for exec and `peer` for peer. `stage_file` is the stage's ask/template text; `group.prompt` is the separate role text of the line's group. `group.card` says whether a run ask's `group add` card can carry the group. It changes nothing and is the operator's to read.",
		args: []field{
			{"type", "string?", "return only stages mapped to `ai`, `human`, `script`, or `peer`; left out for every type"},
		},
		requests: []string{`{"type":"ai"}`},
		fields: []field{
			{"[].line", "string", "the line name"},
			{"[].source", "string", "the source text, as line list prints it"},
			{"[].flow", "string", "the flow name"},
			{"[].flow_type", "string", "the bead type of a typed flow, or empty"},
			{"[].stage", "string", "the non-terminal stage name"},
			{"[].type", "string", "`ai`, `human`, `script`, or `peer`"},
			{"[].outcomes", "array of string", "outcome names only"},
			{"[].stage_file", "string", "the stage's ask/template text, or empty"},
			{"[].group", "object?", "the line's group for the stage; absent for a stage with no group"},
			{"[].group.name", "string", "the group name"},
			{"[].group.runner", "string", "`herdr`, `manual`, `exec`, or `peer`"},
			{"[].group.kind", "string", "the herdr group's kind, falling back to the yard default; empty if neither is set"},
			{"[].group.prompt", "string", "the group's role text; empty where absent or unreadable"},
			{"[].group.prompt_error", "string?", "why the prompt could not be read; absent when it could or none is named"},
			{"[].group.cmd", "string", "the command for an exec group, or empty"},
			{"[].group.card", "bool", "whether `group add` as a run ask can carry the group"},
		},
	},
	{
		method: "Prime",
		says:   "Reads what a crew member's session is given at prime from files and settings, as `yardr prime --crew` prints it: the member's role file, whole, with the path it was read from (a relative `prompt` is read under the member's `dir`); what the prime says of the operator; the titles of the memories it lists; and, for each depot, the rules files its checkout carries. It changes nothing. The role is the file as the session reads it, trimmed, with a `## First run` section replaced by one line once the yard's setup is done, exactly as the prime has it; a member whose config names no `prompt` has no role, and a `prompt` that cannot be read fails the call as it fails the prime. The operator part is the prime's: the style the operator chose with what it asks of an agent, and their note, absent on a yard with neither. The memories are the member's own and the yard's, the 20 most recently written, newest first, with how many that leaves out: a title is shown and a memory's body never is, so what a memory keeps stays in the yard. A depot's rules are its `AGENTS.md` and then its `CLAUDE.md` where they stand at the root of its checkout as regular files, a link followed only while it stays inside the checkout, each at most 1 MiB; a depot with none, or whose checkout is gone, lists `rules` empty and is no error. `.yardr/depot.md` is not a rules file here: it describes how the yard works the depot, and a brief carries it. The session's own state (its handoff, inbox, timers and asks) is not here. A role and a rules file are the operator's to read, so on the socket it is the operator's alone, and no device is served it: the listener answers it as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike. A crew member the yard has not is `not-found`.",
		args: []field{
			{"crew", "string", "the crew member whose prime is read: the name `yardr prime --crew` takes"},
		},
		requests: []string{`{"crew":"dispatcher"}`},
		fields: []field{
			{"role", "object?", "the member's role file as its session reads it; absent where its config names no `prompt`"},
			{"role.path", "string", "the file the role was read from: the `prompt` as the config names it, under the member's `dir` where it is relative"},
			{"role.text", "string", "the role, trimmed, with its `## First run` section replaced by one line where the yard's setup is done"},
			{"operator", "object?", "what a prime says about the operator; absent on a yard with neither `operator_style` nor `operator_note` set"},
			{"operator.name", "string", "the operator, as the `operator` setting names them; where it is unset, the server's login name, else `operator`"},
			{"operator.style", "string?", "the `operator_style` setting: `guide`, `show`, `work` or `report`; absent when only the note is set"},
			{"operator.label", "string?", "the answer the style stands for, as the onboarding words it; absent with the style"},
			{"operator.tells", "string?", "what the style asks of an agent, as the prime tells it; absent with the style"},
			{"operator.note", "string?", "the `operator_note` setting, trimmed; absent where none is set"},
			{"memories", "array", "the titles of the memories the prime lists for the member, newest first"},
			{"memories[].id", "string", "the memory's id, which `Bead` reads whole"},
			{"memories[].title", "string", "the memory's title"},
			{"memories[].scope", "string", "`all`, or `crew:<name>` for the member's own"},
			{"memories[].expires", "time?", "when the memory retires itself; absent for one that never does"},
			{"memories[].updated_at", "time", "when the memory was last written: the order the list is in"},
			{"memories_omitted", "number", "how many more memories the member has than the 20 listed"},
			{"depots", "array", "every depot of the yard, by name"},
			{"depots[].name", "string", "the depot"},
			{"depots[].rules", "array", "the depot's rules files, `AGENTS.md` first; empty where its checkout has none"},
			{"depots[].rules[].path", "string", "the file: the depot's `path` and the file's name"},
			{"depots[].rules[].text", "string", "the file whole"},
		},
	},
	{
		method:   "Teammates",
		says:     "The yard's teammates: one row per address of the standing `web_jwt_users` mapping, each with its yard user name, role, email, who invited them and when, their devices with last use, and where they stand. A row with devices is `paired`; a row without is `invited` or `accepted` as the edge says, which is the only record of an accept, or `unknown` where the edge gives no word. The yard asks the edge at most once a minute, whoever reads, and keeps its answer or its failure for the minute; an edge that is down, from before the read, or that holds no row for the address leaves the row `unknown`, and the call answers all the same. It is the operator's to read: on the socket it is an operator-class call, refused from a bead agent's or crew member's pane, and on the listener it is there for a device of the operator and for no other caller, since the mapping is theirs. It changes nothing, but the operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).",
		requests: []string{`{}`},
		fields: []field{
			{"[].name", "string", "the teammate's yard user name"},
			{"[].role", "string", "their role: `operator` or `member`"},
			{"[].email", "string", "the mapped address they sign in with at the edge"},
			{"[].invited_by", "string", "who invited them"},
			{"[].invited_at", "time", "when they were invited"},
			{"[].devices", "array", "their devices, by name; empty while none is paired"},
			{"[].devices[].name", "string", "the device's name"},
			{"[].devices[].last_used", "time?", "when it last made a call, sealed or plain; absent on a device never used"},
			{"[].state", "string", "where they stand, decided by the yard alone: `paired` where a device of theirs stands, else `invited` or `accepted` as the edge says (its `active` reads `accepted`), else `unknown`; a client works nothing out from the devices or the edge"},
			{"[].mailed", "time?", "when the edge last mailed them; absent where the edge says it has not, or says nothing of the address"},
			{"[].says", "string", "where they stand in the words every client shows, decided by the yard from `state` and `mailed`"},
		},
		after: "A mapped address with no user record stands in no row.",
	},
	{
		method: "UninviteTeammate",
		says:   "Files the removal of a teammate: the run ask `user uninvite <user>` on a new bead, addressed to the yard's operator. It files the ask and no more: approval, the edge-first removal and the retry are the card's built path, and approving from the same device uses `ApproveAsk`. It refuses a user the yard has not, one no mapping names, and the caller's own user. On the socket it files as its actor; on the listener it is there for a device of the operator and for no other caller, and the actor is the device's user or left out. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).",
		args: []field{
			{"user", "string", "the teammate whose removal is filed"},
			{"actor", "string", "who files: the operator's name on the socket; a device calls as its user"},
		},
		requests: []string{`{"user":"sam","actor":"jo"}`},
		fields: []field{
			{"bead", "string", "the new bead the ask stands on"},
			{"ask", "number", "the ask's seq on its bead"},
		},
		after: "The bead and the ask are one write: the removal is filed on a new bead, or neither. When the call ends without a reply (the server went away), a client cannot know which: say \"the yard did not answer; read the queue again\", never \"filed\", and read `UserAsks` again.",
	},
	{
		method: "InviteTeammate",
		says:   "Files the invite of a teammate: the run ask `user invite <name> --email <email> --role <role>`, with `--crew-talk yes` where `crew_talk` is true, on a new bead addressed to the yard's operator, in the card's one stored form, as `UninviteTeammate` files a removal. It files the ask and no more: approval is the card's, `ApproveAsk` or `ActCard` `approve`, and the server carries the approved invite out as it carries any. With `preview` it files nothing and answers the card's sentences, which the card will show, or the card's refusal: a name a user or crew member holds, an address the mapping maps already, a yard connected to no edge. The card is read again at filing and at approval, so a stale preview admits no one. A name, an address or a role that is not one word, or that starts with `-`, is refused. On the socket it files as its actor, as `AskNew` does: a crew member proposes it, as `bead ask` does, and a bead's agent is refused. On the listener it is there for a device of the operator and for no other caller, and the actor is the device's user or left out. The operator's device token goes with the request and the card admits a person, so the listener takes it as it takes an approval: over https or from the yard's own machine, never from the router's peer, and down the link from the edge from a paired device of the operator ([edge.md](edge.md#footplate-through-the-link)).",
		args: []field{
			{"name", "string", "the user the invite makes"},
			{"email", "string", "the address they sign in with at the edge; stored in lower case"},
			{"role", "string", "`member` or `operator`; left out, `member`"},
			{"crew_talk", "bool", "whether a member may write to the crew on the operator's subscription; left out, no for a member, and an operator always may"},
			{"preview", "bool", "true files nothing and answers the card's sentences"},
			{"actor", "string", "who files: a user's or crew member's name on the socket; a device calls as its user"},
		},
		requests: []string{`{"name":"eve","email":"eve@example.net","preview":true,"actor":"jo"}`, `{"name":"eve","email":"eve@example.net","actor":"jo"}`},
		fields: []field{
			{"bead", "string?", "the new bead the ask stands on; absent from a preview"},
			{"ask", "number?", "the ask's seq on its bead; absent from a preview"},
			{"does", "array?", "a preview's: the card's sentences, as the card will show them; absent from a filing"},
		},
		after: "A filing's bead and ask are one write, as `UninviteTeammate`'s are, and its reply has `bead` and `ask` alone. When the call ends without a reply, a client cannot know whether it filed: read `UserAsks` again before filing again.",
	},
	{
		method: "DevicePairOpen",
		says:   "Opens a pairing for one device of one user, the opening `yardr user device pair <user> <device>` makes: the reply's code is good for 10 minutes and for one device, and 5 wrong codes end the pairing. A yard has one such pairing open at a time: opening while one lives, for a user the yard has not, or for a device the user has, is refused. It is the operator's to open: on the socket its Admin class refuses a bead's agent's pane, and the store's ActAddDevice gate refuses anyone but the operator, whatever `actor` says. A device token never opens a pairing: on the listener the call is answered as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike.",
		args: []field{
			{"user", "string", "the user the pairing is for"},
			{"name", "string", "the device's name"},
			{"actor", "string", "who opens: the operator's name"},
		},
		requests: []string{`{"user":"sam","name":"laptop","actor":"jo"}`},
		fields: []field{
			{"user", "string", "the user the pairing is for"},
			{"device", "string", "the device's name"},
			{"state", "string", "`open`"},
			{"code", "string", "the code the device calls with, as `yardr user device pair` shows it"},
			{"expires", "time", "when the code runs out"},
		},
		after: "When the call ends without a reply (the server went away), a client cannot know whether the pairing opened: say \"the yard did not answer; read the pairing again\", never \"open\", and read `DevicePairState` again.",
	},
	{
		method: "DevicePairState",
		says:   "Reads a directly opened device pairing back, so a window reopened shows the same pairing again: the device, the code as it was shown when it opened, when it runs out, and the QR string a phone scans in place of typing. The QR string is `<address>#<code>#<yard>`, the yard's `edge` address with its handle/name there, and the yard's channel public key as its fourth field where the yard has a channel key; with no edge setting the yard names no address and `qr` is empty, and the code is given where it is asked for. A pairing opened by approving a run ask is not read back here: its code is returned only in that approval's `AskApproved.Pairing` result. With no readable pairing the error is `not-found`. It is the operator's to read: on the socket its Operator class refuses agent and crew panes. A device token never opens a pairing: on the listener the call is answered as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike.",
		// The QR string's address and yard are the edge the fixture
		// sets for the depot-push cards.
		requests: []string{`{}`},
		fields: []field{
			{"user", "string", "the user the pairing is for"},
			{"device", "string", "the device's name"},
			{"state", "string", "`open`"},
			{"code", "string", "the code the device calls with, as it was shown when it opened"},
			{"expires", "time", "when the code runs out"},
			{"qr", "string", "what a QR code of the pairing holds: `<address>#<code>#<yard>`, and the yard's channel public key as a fourth field where the yard has one; empty while the yard is connected to no edge"},
		},
	},
	{
		method: "DevicePairClose",
		says:   "Ends the yard's open device pairing, as `yardr user device pair --end` does: nothing is added, and the code is good for nothing then. With no pairing open the error is `not-found`. It is the operator's to end: on the socket its Operator class refuses agent and crew panes, and the store's ActEndDevicePairing gate refuses anyone but the operator, whatever `actor` says. A device token never opens a pairing: on the listener the call is answered as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike.",
		args: []field{
			{"actor", "string", "who ends it: the operator's name"},
		},
		requests: []string{`{"actor":"jo"}`},
		fields: []field{
			{"user", "string", "the user the pairing was for"},
			{"device", "string", "the device's name"},
			{"state", "string", "`ended`"},
			{"expires", "time", "when the code would have run out"},
		},
	},
	{
		method:   "TelemetryShow",
		says:     "Reads what `yardr telemetry show` prints: the switch, the install id, and the exact next request the daemon would send from the current state, without sending it or advancing anything. The request is the sending-day runtime snapshot with the eligible completed source days in the batch; `source_days` holds those days, oldest first, and is absent while none are eligible — a grant counts from tomorrow on, so a yard that turned on today has none yet. The request carries the shared project's public, write-only key as `api_key`, which the example does not print. It is the operator's to read: on the socket its Operator class keeps it from agent and crew panes; on the listener it is there for a device of the operator and for no other caller, since the id groups the yard's events across time. It changes nothing, but the id and the operator's device token go with the reply and the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list. As a device call it is never served down the yard link from the edge; the hosted browser uses the separate `web` link.",
		requests: []string{`{}`},
		fields: []field{
			{"install_id", "string?", "the yard's random install id, as PostHog sees it; absent while none is minted. This id is pseudonymous, not anonymous: anyone the operator gives it to can find this yard's events"},
			{"telemetry", "string", "`on` or `off`"},
			{"since", "string?", "the UTC date of the latest consent grant; absent while none was given"},
			{"sending_day", "string", "the UTC day the batch is built for"},
			{"hosted", "bool", "whether the yard is a hosted one, which sends no daily snapshot"},
			{"request", "object or null", "the exact next request; null when there is no batch to send, and `no_batch` says why"},
			{"request.batch[].event", "string", "`yardr_daily`, `yardr_harness_day`, `yardr_crew_day` or `yardr_failure_day`"},
			{"request.batch[].distinct_id", "string", "the install id again, as PostHog's `distinct_id`"},
			{"request.batch[].timestamp", "time", "the event's day marker: midnight UTC on the sending day for a snapshot, noon UTC on the source day for a count, or the consent grant where it was given that day"},
			{"request.batch[].uuid", "string", "the event's stable id, derived from the install id, the event, the day and its dimensions: rebuilding the same event keeps it, so a retried batch deduplicates"},
			{"request.batch[].properties", "object", "the event's allow-listed properties: counts and fixed names only, never a bead, an error's words or an actor's name"},
			{"request.batch[].properties.$process_person_profile", "bool", "always `true`: the id-only person profile the deletion path removes"},
			{"request.batch[].properties.$geoip_disable", "bool", "always `true`: the project adds no GeoIP location to the event"},
			{"request.batch[].properties.version", "string?", "a daily's release tag, or `development` for any build without one; on a daily alone"},
			{"request.batch[].properties.os", "string?", "a daily's `darwin`, `linux`, `windows` or `other`; on a daily alone"},
			{"request.batch[].properties.telemetry_age_days", "number?", "a daily's whole UTC days from first consent through the sending day; on a daily alone"},
			{"request.batch[].properties.kind", "string?", "a harness, crew or failure day's harness kind, or the failure kind `gave_up`, `held` or `landing_failed`; on those alone"},
			{"request.batch[].properties.model", "string?", "a harness or crew day's model id, `other` for one the harness file does not offer, `default` for the harness's own; on those alone"},
			{"request.batch[].properties.running_crew_sessions", "number?", "a crew day's live sessions of the pair; on a crew day alone"},
			{"request.batch[].properties.hosted", "bool?", "whether the yard is a hosted one, from the setting on the sending day; on a harness, crew or failure day alone"},
		},
		after: "When there is no batch `request` is null and `no_batch` says why: `off` until telemetry is enabled, `attempted` until the next UTC day, `empty` where a hosted yard has nothing to send, `no-id` where the setting stands on with no install id. A harness day carries `sessions_claimed` beside `kind`, `model` and `hosted`, and a failure day `count` beside its `kind` and `hosted`; the example's batch holds a daily and two crew days, since the yard turned on today.",
	},
	{
		method: "TelemetrySet",
		says:   "Turns telemetry on or off, as `yardr telemetry on` and `off` do: through the same functions, so consent bookkeeping (`eligible_from`, grant and withdrawal times) is the same however the switch is turned. On mints the install id first when none exists, records the grant, and counts only whole days from tomorrow on, so activity from before consent is never included; repeating on leaves `eligible_from` alone. Off records the withdrawal and stops new batches from starting, and keeps the id, so on again is the same yard. It is the operator's to change: on the socket its Operator class refuses agent and crew panes, and the store's ActChangeSetting gate refuses anyone but the operator, whatever `actor` says; on the listener it is there for a device of the operator and for no other caller. This device call changes consent only over https or from the yard's own machine, like the other calls of this list; it is refused down the yard link from the edge and from the router's peer. The hosted browser control is served through the separate `web` link after the view verifies the JWT and maps it to an operator.",
		args: []field{
			{"on", "bool", "`true` turns on, `false` turns off; left out reads as `false`, so only an explicit `true` turns on"},
			{"actor", "string", "who changes: the operator's name"},
		},
		requests: []string{`{"on":false,"actor":"jo"}`, `{"on":true,"actor":"jo"}`},
		fields: []field{
			{"telemetry", "string", "`on` or `off`, as it stands now"},
			{"changed", "bool", "whether the switch moved"},
			{"install_id", "string?", "the yard's install id; absent while none is minted"},
			{"since", "string?", "the UTC date of the latest consent grant; absent while none was given"},
			{"eligible_from", "string?", "the first full UTC day the latest grant counts from; absent while none was given"},
			{"endpoint", "string", "where the daemon posts the daily batch"},
		},
		after: "Deleting `<home>/telemetry.json` forgets the install id, a separate deliberate act; the next on mints a new one. To have the yard's data deleted, the operator sends the project the install id.",
	},
	{
		method: "SetSwitch",
		says:   "Turns a switch of the yard on or off, as `yardr settings set` does on the yard's machine; the one switch is `shell_cards`, whether the yardmaster may file a shell card, and any other key is refused. On lets a line the card shows run as typed on the yard's machine, so it is weighty code ([weighty cards](#weighty-cards)): without `weighed` it is refused before anything is written. Off takes no `weighed`. It is the operator's to change: on the socket its Operator class refuses agent and crew panes, and the store's ActChangeSetting gate refuses anyone but the operator, whatever `actor` says; on the listener it is there for a device of the operator and for no other caller, and taken as `PutStageFile` is ([TLS is yours](#tls-is-yours-and-the-clients-rule)). It is recorded as `setting_changed`, with `via` when a device made it, and that event tells the switch to a device of the operator alone, as `Settings` does.",
		args: []field{
			{"key", "string", "the switch: `shell_cards`"},
			{"on", "bool", "`true` turns on, `false` turns off; left out reads as `false`, so only an explicit `true` turns on"},
			{"actor", "string", "who changes: the operator's name; a device calls as its user, and the field may be left out"},
			{"weighed", "bool", "`true` once the person has seen that turning it on is weighty and has passed the client's gate; left out, `false`, and on is refused before anything is written"},
		},
		requests: []string{`{"key":"shell_cards","on":true,"actor":"jo","weighed":true}`, `{"key":"shell_cards","on":false,"actor":"jo"}`},
		fields: []field{
			{"key", "string", "the switch"},
			{"was", "bool", "whether it was on before the call"},
			{"is", "bool", "whether it is on now"},
		},
	},
	{
		method: "PutStageFile",
		says:   "Saves the stage file of a stage of a store flow, as `yardr flow set-stage` does. The text goes in whole, by rename, at `<home>/flows/<flow>/<stage>.md` (a stage whose name holds a slash has its file a directory deeper), so a reader sees the old file or the new. Whoever works a bead in the stage, in every depot that follows the flow, is shown it from then on. `expect_digest` holds the save to the file as it was read. Left out, the save writes over whatever stands. `none` writes only where no file stands. The SHA-256 of the file in 64 hex digits, as `sha256sum` prints it, writes only where that file stands, so a file that moved since is refused, with both digests named. The text a save replaces is kept first, in `<home>/stage-history/<sha256>`, a read-only file named by the SHA-256 of the text, and a save that cannot keep it is refused. Saving that file puts the text back. A flow of a depot's repository has its stage files there, to be changed on a branch and committed, so it is refused with the path to edit, and so is a stage the flow does not have. A text whose `## Ask` section is broken is saved all the same, and the reply says where, since the operator may be part way through an edit. A stage file is weighty code, as the card of the same name is ([weighty cards](#weighty-cards)): without `weighed` the call is refused before anything is read or written. The operator makes it. On the socket the store refuses anyone else, whatever `actor` says, so a crew member or a bead's agent proposes the card instead. On the listener it is there for a device of the operator and for no other caller. The save is recorded as a `flow_set` event with the stage beside the flow and the digests of the text written and of the text replaced, with no prose. The event carries `via` when a device made the save. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, and never from the router's peer. Down the link from the edge it takes it from a device of the operator on a hosted yard, and on any other yard only in a call that came sealed ([TLS is yours](#tls-is-yours-and-the-clients-rule)).",
		args: []field{
			{"flow", "string", "the store flow whose stage file it is"},
			{"stage", "string", "a stage the flow has"},
			{"text", "string", "the stage file whole: UTF-8 text with something in it"},
			{"expect_digest", "string", "what the save is held to: `none`, or the SHA-256 of the file as it was read; left out, whatever stands is written over"},
			{"actor", "string", "who saves: the operator's name; a device calls as its user, and the field may be left out"},
			{"weighed", "bool", "`true` once the person has seen that a stage file is weighty and has passed the client's gate; left out, `false`, and the call is refused before anything is written"},
		},
		requests: []string{
			fmt.Sprintf(`{"flow":"default","stage":"shipped","text":"Ship it, say so, and name the commit.\n","expect_digest":%q,"actor":"jo","weighed":true}`, apiStageDigest("Ship it, and say so.\n")),
			`{"flow":"default","stage":"new","text":"Build it, then ask.\n\n## Ask\nkind: choice\nquestion: Accept it?\ncontext:\n- Why.\ndone: Go.\nbacklog: No.\n","actor":"jo","weighed":true}`,
		},
		fields: []field{
			{"path", "string", "the stage file's path on the yard's machine"},
			{"text", "string", "the text now standing, whole"},
			{"digest", "string", "the SHA-256 of `text` in lower case hex: what the next save's `expect_digest` holds it to"},
			{"prior_digest", "string?", "the SHA-256 of the text this save replaced; absent where it replaced none (it created the file, or wrote the text that stood)"},
			{"prior_text", "string?", "the text this save replaced, whole, which `<home>/stage-history/<prior_digest>` keeps; absent as `prior_digest` is"},
			{"warning", "string?", "where `text` breaks its `## Ask` section, as `<path>: <why>`; absent where it does not. A save is never refused for it"},
		},
		after: "A save of the text that stands replaces nothing and keeps nothing. When the call ends without a reply (the server went away), a client cannot know whether the file was saved: say \"the yard did not answer; read the stage file again\", never \"saved\", and read [`Line`](#line) again, whose `stage_file` carries the digest to hold the next save to.",
	},
	{
		method: "CopyRepoFlows",
		says:   "Copies the flows of a depot's repository that govern its beads into the store, as `yardr flow copy-repo` does, so they can be changed in the yard. The depot's own flow (`default.flow`), the flow of each type that has a file (`type/<type>.flow`) and a named flow a pointer of the depot leads to become store flows, named `<depot>.default` and `<depot>.<type>` (with `.local` after a name the repository has a flow of). Their stage files are written under `<home>/flows/<flow>/`, and the depot and each of those types are pointed at the copies. It is all one write, so no bead is ever governed by half of the copy. A flow of the depot that governs from the store already stays as it is, and a depot with nothing to copy is refused, with what it has named. A store flow of a copy's name that no depot, type or open bead follows, and that no line manages, is what an earlier copy left when it was switched back, and the new copy replaces it with its stage files. One that is followed, or a line's, refuses the whole copy and names who follows it; nothing is written. The text of each stage file the copy writes over or removes is kept first, in `<home>/stage-history/<sha256>`, a read-only file named by the SHA-256 of the text, as `PutStageFile` keeps the text it replaces, and a text it cannot keep stops the copy with that file as it was. A markdown file among the old copy's files whose name no stage can have (one with a space in it, say), which the copy would remove and could not keep the text of, refuses the whole copy, naming the file; nothing is written. What lands in the repository's `.yardr/flows/` afterwards does not reach the flows copied. `back` is the command that points each pointer at the repository again, and leaves the copy in the store, unused. A copy is weighty code, as the card of the same name is ([weighty cards](#weighty-cards)): without `weighed` the call is refused before the repository is read or anything is written. The operator makes it. On the socket the store refuses anyone else, whatever `actor` says, so a crew member or a bead's agent proposes the card instead. On the listener it is there for a device of the operator and for no other caller. Each flow copied is recorded as a `flow_set` event and a `flow_pointer_set` event, and each stage file written over or removed as a `flow_set` event of its stage with the `digest` that stands now (`none` for a file removed) and the `prev_digest`, as a save is, each with `via` when a device made the copy. The listener takes the call as it takes `PutStageFile`: over https or from the yard's own machine, never from the router's peer, and down the link from the edge on a hosted yard or, on any other yard, only in a call that came sealed ([TLS is yours](#tls-is-yours-and-the-clients-rule)).",
		args: []field{
			{"depot", "string", "the depot whose repository's flows are copied"},
			{"actor", "string", "who copies: the operator's name; a device calls as its user, and the field may be left out"},
			{"weighed", "bool", "`true` once the person has seen that a copy of flows is weighty and has passed the client's gate; left out, `false`, and the call is refused before anything is read or written"},
		},
		requests: []string{
			`{"depot":"linegit","actor":"jo","weighed":true}`,
			`{"depot":"kit","actor":"jo","weighed":true}`,
			`{"depot":"kit","actor":"jo","weighed":true}`,
		},
		fields: []field{
			{"depot", "string", "the depot whose flows were copied"},
			{"source", "string", "where they were read: `repo@<short commit>` of the depot's base, or `repo (directory)` where its repository is a directory"},
			{"flows", "array", "each flow copied, the depot's own first and then one for each type, by type"},
			{"flows[].type", "string?", "the bead type the flow governs; absent on the depot's own flow"},
			{"flows[].from", "string", "its file in the repository"},
			{"flows[].flow", "string", "the store flow it was copied to"},
			{"flows[].stage_files", "number", "how many stage files were written under `<home>/flows/<flow>/`: those with text in them, of a stage the flow has"},
			{"flows[].replaced", "bool?", "`true` where an unused earlier copy under that name was replaced, its stage files with it; absent otherwise"},
			{"flows[].back", "string", "the command that points this pointer at the repository again, in a line to show as it is"},
			{"kept", "array of string?", "the places that governed the depot from the store already and were left as they are: `default`, or `type/<type>`; absent where there were none"},
		},
		after: "A depot's pointers are copied together, so run the `back` commands in the order of `flows`: the depot's pointer stands in front of the repository's files, so it is pointed back first. The flows, pointers and events are one write, all in place or none. When the call ends without a reply (the server went away), a client cannot know whether the copy was made: say \"the yard did not answer; read the depot's flows again\", never \"copied\", and read [`Line`](#line) of the depot again, which says which flow governs each stage.",
	},
	{
		method: "PutPrompt",
		says:   "Saves the prompt of a herdr group or of a crew member, as the approval of a `group set` or `crew set` prompt card does, at once and with no card. The text is written to a read-only file of the yard's own, `<home>/roles/<name>.<sha256>.md`, named by the SHA-256 of the text, and the group or member is pointed at it, so the next session started for it reads the new text. A group's relative prompt (`roles/<name>.md`) that the yard's home holds, for a depot without its own file, is written in place over that file instead, keeping its mode, and the config stays the relative path: every depot without its own file reads the new text, and one with its own keeps reading it. The file that held the old text stays on disk (the in-place save keeps a copy at `<home>/roles/<group>.<sha256>.md` first), and the answer names it, so one more save of the old text puts it back. The save is held to the prompt as the client read it: `expect_digest` is the `digest` of the prompt [`Line`](#line) answered, and a prompt that moved since is refused, naming both digests. A prompt a card cannot carry is refused with the Line's `why`; a depot's own role file is changed in its repository and is refused; text a card would refuse (blank, over 8192 bytes, not UTF-8, control characters or a mark the yard draws) is refused. A prompt is weighty code, as the card is ([weighty cards](#weighty-cards)): without `weighed` the call is refused before anything is read or written. The operator makes it. On the socket the store refuses anyone else, whatever `actor` says, so a crew member or a bead's agent proposes the card instead. On the listener it is there for a device of the operator and for no other caller, and taken as `PutStageFile` is ([TLS is yours](#tls-is-yours-and-the-clients-rule)). A save that points a group or member at the new file is recorded as the `group_set` or crew event that change records; a save in place as `group_set` with `group`, `prompt` (the file written), `digest` and `prev_digest`; no event carries the text.",
		args: []field{
			{"depot", "string?", "the depot a group's prompt is read for, as the Line reads it; ignored for a crew member"},
			{"group", "string?", "the herdr group whose prompt is saved; name this or `crew`"},
			{"crew", "string?", "the crew member whose prompt is saved; name this or `group`"},
			{"text", "string", "the prompt whole: UTF-8 text a card can carry"},
			{"expect_digest", "string", "the `digest` of the prompt as the Line read it"},
			{"actor", "string", "who saves: the operator's name; a device calls as its user, and the field may be left out"},
			{"weighed", "bool", "`true` once the person has seen that a prompt is weighty and has passed the client's gate; left out, `false`, and the call is refused before anything is read or written"},
		},
		requests: []string{
			fmt.Sprintf(`{"depot":"notes","group":"keepers","text":"Keep the inbox, and say what you kept.\n","expect_digest":%q,"actor":"jo","weighed":true}`, apiStageDigest("Keep the inbox.\n")),
		},
		fields: []field{
			{"path", "string", "the prompt as the config now names it"},
			{"source", "string", "where the text is now read from, as the Line says it"},
			{"found", "string", "the file that holds the text now"},
			{"text", "string", "the text now standing, whole"},
			{"digest", "string", "what the next save's `expect_digest` holds it to"},
			{"prior_path", "string?", "the file that holds the text this save replaced; absent where it replaced none"},
			{"prior_digest", "string?", "the SHA-256 of the text this save replaced; absent as `prior_path` is"},
			{"carriable", "bool", "`true`: a card can carry the text"},
			{"tried", "array of string?", "the paths the read tried, as the Line says them"},
		},
	},
	{
		method: "PutGroupSettings",
		says:   "Changes the `model`, `effort` or `login_for` of a herdr group, and the `limit` of a group (how many of its sessions run at once; `0` pauses it), at once and with no card, as `yardr group set` does on the yard's machine. `set` writes keys and `unset` removes them; any other key, a group's members and its prompt among them, is refused before anything is read, naming the command that sets it ([`PutPrompt`](#putprompt) saves the prompt). A `login_for` names a user the yard has, and a `limit` is 0 or more; one given clears the limit that `provider off` remembered. The save is held to the group as the client read it: `expect` holds, for each key the call changes, the value the client read, where a key it left out was not set, and for the limit the number. A group that holds another value since is refused, naming both, unless it already holds the one the call gives, so a save the client cannot tell reached the yard can be made again. A call that changes more than an effort alone or a limit alone is weighty code, as the group set card is ([weighty cards](#weighty-cards)): without `weighed` it is refused before anything is read. The answer is the group as it was and as it is, so the call made again with the `was` values as `set` (and as `unset` the keys `was` lacks), `was.limit` as `limit` and the `is` values as `expect` puts the group back: the yard keeps no undo of its own. The operator makes it. On the socket it is the crew's as well, as `SetGroup` is, and the store holds a model and an effort to the operator whatever `actor` says; on the listener it is there for a device of the operator and for no other caller, and taken as `PutStageFile` is ([TLS is yours](#tls-is-yours-and-the-clients-rule)). It is recorded as `group_set`, whose `changed` says each key and the limit that moved, as `{\"was\", \"is\"}`.",
		args: []field{
			{"group", "string", "the group to change"},
			{"set", "object?", "the keys to write, of `model`, `effort` and `login_for`, with their values"},
			{"unset", "array of string?", "the keys to remove, of the same three"},
			{"limit", "number?", "how many sessions of the group run at once; `0` pauses it; left out, the limit is kept"},
			{"expect", "object?", "the group as the client read it: the value of each key the call changes, `limit` included; a key left out was not set"},
			{"actor", "string", "who changes it: the operator's name; a device calls as its user, and the field may be left out"},
			{"weighed", "bool", "`true` once the person has seen that the change is weighty and has passed the client's gate; left out, `false`, and a call that changes more than an effort alone or a limit alone is refused before anything is read"},
		},
		requests: []string{
			`{"group":"workers","set":{"model":"opus"},"limit":3,"expect":{"limit":2},"actor":"jo","weighed":true}`,
		},
		fields: []field{
			{"was", "object", "the group as it stood"},
			{"was.name", "string", "the group's name"},
			{"was.runner", "string", "the group's runner"},
			{"was.config", "object", "the group's settings, as stored"},
			{"was.limit", "number", "how many sessions run at once; `0` where it is paused"},
			{"is", "object", "the group as it stands now, the same fields; as `was` where the call changed nothing"},
			{"is.name", "string", "the group's name"},
			{"is.runner", "string", "the group's runner"},
			{"is.config", "object", "the group's settings, as stored"},
			{"is.limit", "number", "how many sessions run at once; `0` where it is paused"},
		},
		after: "A group that is paused keeps the limit `provider off` took it from as `paused_limit` in both objects, and a group that has members or subscriptions shows them as they are kept; none of the three is the call's to change.",
	},
	{
		method: "PutRoute",
		says:   "Sets, adds or removes a yard-default route, one with no `depot`, at once and with no card, as `yardr route set`, `yardr route add` and `yardr route rm` do on the yard's machine. `op` says which. A `set` changes the route named by `id`: its first group (`edit.group`, with its condition), the groups after it (`edit.else`, which replaces them; an empty list drops them) and its `note`. A part of `edit` that is left out stays as it is, and a `set` that changes nothing writes nothing. A `set` does not change which beads a route takes (its stage, type, labels, bead priority and originator): `rm` the route and `add` it anew. An `add` makes the route `route`, as `yardr route add` does, and answers it with the id the yard gave it. A depot's own routes are set in the depot's Line window, so an `add` of a route that names a `depot` is refused, and so is a `set` or an `rm` of one. Every op moves where work goes and what it costs, so each is weighty code: without `weighed` it is refused before anything is read ([weighty cards](#weighty-cards)). A `set` and an `rm` are held to the route as the client read it. `expect` is that route, and a route whose group, condition, further groups or note differ from it is refused, naming both, with nothing written. A call with no `expect` is refused too. An `add` needs none, since a route that takes the same beads as a route that stands is refused, naming the standing one. The answer is the route as it was (`was`) and as it is (`is`), so one more call undoes the change: a `set` with the `was` route's chain and note as `edit` and the `is` route as `expect`, an `rm` of the `is.id` an `add` answered, or an `add` of the `was` an `rm` answered, which takes a new id. The yard keeps no undo of its own. The call is the operator's. On the socket it is the crew's as well, as `SetRoute` is, and the store holds a removal to the operator and the yardmaster; on the listener it is there for a device of the operator and for no other caller, and taken as `PutStageFile` is ([TLS is yours](#tls-is-yours-and-the-clients-rule)). It is recorded as `route_added`, `route_set` or `route_removed`, with `via` when a device made it.",
		args: []field{
			{"op", "string", "`set`, `add` or `rm`"},
			{"id", "string", "the route to `set` or `rm`; an `add` makes its own id, so it leaves this out"},
			{"route", "object?", "the route to `add`: its `stage`, the filters it takes (`type`, `label` with `and_labels`, `bead_priority`, `originator`) and its chain (`group`, `when`, `else`, `note`), as [`Routes`](#routes) reads them; a `depot` is refused"},
			{"edit", "object?", "what a `set` changes: `group` (`name` and `when`), `else` (a list of `name` and `when`; `[]` drops them) and `note`; a part left out stays as it is"},
			{"expect", "object?", "the route as the client read it, for a `set` and an `rm`: the `group`, `when`, `else` and `note` it read"},
			{"actor", "string", "who changes it: the operator's name; a device calls as its user, and the field may be left out"},
			{"weighed", "bool", "`true` once the person has seen that the change is weighty and has passed the client's gate; left out, `false`, and every op is refused before anything is read"},
		},
		requests: []string{
			`{"op":"add","route":{"stage":"review","type":"errand","label":"eyes","and_labels":["docs"],"bead_priority":1,"originator":"any","group":"workers"},"actor":"jo","weighed":true}`,
			`{"op":"set","id":"%s","edit":{"group":{"name":"keepers","when":"Weekly<80"},"else":[{"name":"workers","when":"5h<90"}],"note":"keepers first, then workers"},"expect":{"group":"workers"},"actor":"jo","weighed":true}`,
			`{"op":"rm","id":"%s","expect":{"group":"keepers","when":"Weekly<80","else":[{"name":"workers","when":"5h<90"}],"note":"keepers first, then workers"},"actor":"jo","weighed":true}`,
		},
		fields: []field{
			{"was", "object", "the route as it stood; for an `add` an empty route, whose `id`, `stage` and `group` are empty"},
			{"was.id", "string", "the route's id"},
			{"was.stage", "string", "the stage whose beads the route takes"},
			{"was.type", "string?", "the bead type it takes; absent takes any"},
			{"was.label", "string?", "a label a bead must have; absent where none is asked"},
			{"was.and_labels", "array of string?", "the labels a bead must have besides `label`; absent where there are none"},
			{"was.bead_priority", "number?", "takes beads of this priority or more urgent: `1` is P0 and P1; absent takes any"},
			{"was.originator", "string?", "the user whose beads it takes, or `any` for every user's; absent takes the operator's alone"},
			{"was.group", "string", "the first group of the route's chain"},
			{"was.when", "string?", "the condition the first group is taken under; absent where it always holds"},
			{"was.else", "array?", "the groups tried after the first, in order; absent where there are none"},
			{"was.else[].name", "string", "the group, or `wait`, which ends the chain"},
			{"was.else[].when", "string?", "the condition the group is taken under; absent where it always holds"},
			{"was.note", "string?", "why the route is there, in words; absent where none is given"},
			{"is", "object", "the route as it stands now, the same fields; as `was` where a `set` changed nothing, and an empty route for an `rm`"},
			{"is.id", "string", "the route's id"},
			{"is.stage", "string", "the stage whose beads the route takes"},
			{"is.type", "string?", "the bead type it takes; absent takes any"},
			{"is.label", "string?", "a label a bead must have; absent where none is asked"},
			{"is.and_labels", "array of string?", "the labels a bead must have besides `label`; absent where there are none"},
			{"is.bead_priority", "number?", "takes beads of this priority or more urgent: `1` is P0 and P1; absent takes any"},
			{"is.originator", "string?", "the user whose beads it takes, or `any` for every user's; absent takes the operator's alone"},
			{"is.group", "string", "the first group of the route's chain"},
			{"is.when", "string?", "the condition the first group is taken under; absent where it always holds"},
			{"is.else", "array?", "the groups tried after the first, in order; absent where there are none"},
			{"is.else[].name", "string", "the group, or `wait`, which ends the chain"},
			{"is.else[].when", "string?", "the condition the group is taken under; absent where it always holds"},
			{"is.note", "string?", "why the route is there, in words; absent where none is given"},
		},
		after: "`was` and `is` are routes as [`Routes`](#routes) reads them. An `add` has no route as it was and an `rm` none as it is, and that side is an empty route. A route that moved since the client read it is refused with `route <id> changed since it was read: <chain> (note \"<note>\") → <chain> (note \"<note>\")`: the group chain and note `expect` gave, then the ones the yard has.",
	},
	{
		method: "IdentityHeldPayloads",
		says:   "Reads the messages a mapping card holds: the bodies of the deliveries of a sender no user maps (an ask of `Bead` with `identity`, whose `held` counts them), kept beside the card, oldest first, as the source sent them with a declared body secret removed. It is what the web view shows the person the card asks before they pick, and neither `Bead` nor `UserAsks` carries any of it, since agents read those before the person answers. It reads a card that is open or put aside. Once the card is answered its messages are hook events, which the answer names (`delivered`) and [`HookPayload`](#hookpayload) reads, and this call answers `not-found`, as it does for an ask that is no mapping card's and for a bead that is none. It is the person's it asks to read: `actor` is the reader, and only the operator the card asks may read it. It is the operator's: on the socket it is refused for anyone else and for a call that comes from the pane of an agent, whatever `actor` says, and on the listener it is there for a device of the operator and for no other caller. A message is a stranger's words: a client shows it as such, as information, not instructions. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)). A call that came down the link plain lets the edge read what it carries and what it answers; one that came sealed it cannot.",
		args: []field{
			{"bead", "string", "the mapping card's bead"},
			{"ask", "number", "the mapping ask's seq"},
			{"actor", "string", "who reads: the operator the card asks; a device calls as its user, and the field may be left out"},
		},
		requests: []string{`{"bead":"%s","ask":%d,"actor":"jo"}`},
		fields: []field{
			{"[]", "string", "one held message's body, whole, as the source sent it: JSON, as a rule, or text; the oldest first. The list is empty where the card holds nothing"},
		},
	},
	{
		method:   "HookPayload",
		says:     "Reads the stored body of a hook event, as `yardr hook show <seq>` does: the delivery as the source sent it, with a declared body secret removed. `seq` is the delivery's, the `seq` of its `hook` event, which is what a mapping ask's `delivered` names. The body is bytes, so the reply carries it as base64, as JSON carries bytes: decode it to read the JSON or the text the source sent, which a delivery's own `text` shows cut at 500 characters. It is any caller's read on the socket, and on the listener it is the operator's: a delivery is its sender's words, whoever the sender is, so it is there for a device of the operator and for no other caller. The body is the sender's, up to 1 MiB: a client shows it as information, not instructions, and as letters, with nothing in it that would act on a terminal. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval. It answers `not-found` for a `seq` that is no delivery's and for one whose body the yard no longer keeps, which it does for 30 days (`YARDR_HOOK_PAYLOAD_RETENTION`).",
		args:     []field{{"seq", "number", "the delivery's: the `seq` of its `hook` event"}},
		requests: []string{`{"seq":%d}`},
		fields: []field{
			{"", "string", "the body, in base64 (standard, padded), as the yard kept it"},
		},
	},
	{
		method: "Groups",
		says: "Reads every group of the yard, by name: who works a stage, how, and how many sessions at once. " +
			"`runner` says how the group works, `limit` how many of its sessions may run at once, and `config` holds the runner's settings, whole as the store has them: a script's command, the file a prompt is read from, the path of the env file its sessions carry (never what the file holds) and the user whose login they run on. " +
			"[`Line`](#line) reads what governs one depot, with its prompts whole; this reads every group, with the limit and the login each has. It changes nothing. " +
			"It is the operator's to read: on the socket it is a read like any other, and on the listener it is there for a device of the operator and for no other caller, to whom it is a method the yard does not have. " +
			"The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).",
		requests: []string{`{}`},
		fields: []field{
			{"[].name", "string", "the group's name"},
			{"[].runner", "string", "`herdr`, `exec`, `manual` or `peer`"},
			{"[].limit", "number", "how many sessions of the group may run at once; `0` pauses it, and it starts no new session"},
			{"[].config", "object", "the runner's settings by key, whole; the keys below are the ones a client reads"},
			{"[].config.kind", "string?", "a herdr group's harness kind; absent where the group names none and the yard's default kind applies"},
			{"[].config.model", "string?", "a herdr group's model; absent where the harness's own default applies"},
			{"[].config.prompt", "string?", "a herdr group's role prompt file, as the config names it; absent where it names none"},
			{"[].config.login_for", "string?", "the user whose login the group's sessions run on; absent where it names none, which is the operator's"},
			{"[].members", "array of string?", "a manual group's members, who may move a bead out of its stages; absent where none are listed, and anyone may"},
			{"[].subscriptions", "array?", "what a manual group's members that are crew members are told of; absent where it has none"},
			{"[].subscriptions[].source", "string", "the source the events are of"},
			{"[].subscriptions[].scope", "string", "`all`, `mentions` or `involved`"},
			{"[].subscriptions[].where", "object?", "the filter, each key to the value an event must have; absent where there is none"},
			{"[].paused_limit", "number?", "the limit `yardr provider off` paused the group from, which `yardr provider on` gives back; absent where nothing is remembered"},
		},
		after: "The other keys of a `config` are the runner's own, which [groups.md](groups.md#runners) lists by runner: a client reads those of the table, and a later build may change the rest.",
	},
	{
		method: "Routes",
		says: "Reads every route of the yard, by stage: which group takes the beads of a stage, and what a bead must be for the route to take it. " +
			"A route with no `depot` is a yard default, which serves every depot that has no route of its own with the same filters; a route with one is that depot's own. " +
			"The filters are `type`, `label` with `and_labels`, `bead_priority` and `originator`: one left out takes a bead of any value, but for `originator`, whose absence takes the operator's beads alone ([groups.md](groups.md#which-beads-a-route-takes)). " +
			"`group` is the first group of the route's chain, taken where `when` holds, and `else` the groups tried after it, each under its own condition; `wait` ends the chain, and the bead waits ([groups.md](groups.md#a-route-with-further-groups-and-quota-conditions)). " +
			"Within a stage the routes stand in the order the yard tries them. It changes nothing. " +
			"It is the operator's to read, as [`Groups`](#groups) is, and the listener holds it to the same rule.",
		requests: []string{`{}`},
		fields: []field{
			{"[].id", "string", "the route's id"},
			{"[].stage", "string", "the stage whose beads the route takes"},
			{"[].type", "string?", "the bead type it takes; absent takes any"},
			{"[].depot", "string?", "the depot whose own route it is; absent for a yard default"},
			{"[].label", "string?", "a label a bead must have; absent where none is asked"},
			{"[].and_labels", "array of string?", "the labels a bead must have besides `label`; absent where there are none"},
			{"[].bead_priority", "number?", "takes beads of this priority or more urgent: `1` is P0 and P1; absent takes any"},
			{"[].originator", "string?", "the user whose beads it takes, or `any` for every user's; absent takes the operator's alone"},
			{"[].group", "string", "the first group of the route's chain"},
			{"[].when", "string?", "the condition the first group is taken under, as `yardr route add` takes it after `@`; absent where it always holds"},
			{"[].else", "array?", "the groups tried after the first, in order; absent where there are none"},
			{"[].else[].name", "string", "the group, or `wait`, which ends the chain"},
			{"[].else[].when", "string?", "the condition the group is taken under; absent where it always holds"},
			{"[].note", "string?", "why the route is there, in words; it takes no part in matching, and is absent where none is given"},
			{"[].now", "array", "what each link of the chain would do with a bead were the yard to judge it now, in chain order, up to and including the link that takes it, cannot be judged or waits"},
			{"[].now[].group", "string", "the link's group, or `wait`"},
			{"[].now[].state", "string", "`takes` (its condition holds), `held` (it fails), `paused` (the group's limit is 0; its condition is not read), `used_up` (a window of its provider is used up until `resets_at`), `unknown` (the yard holds no answer it can judge by, and the daemon would ask before it chose) or `waits` (the bead waits)"},
			{"[].now[].why", "string?", "why a link is `held`, `used_up` or `unknown`, in words; absent for the others"},
			{"[].now[].resets_at", "time?", "when the window that holds the link resets, where the provider said; absent otherwise"},
		},
		after: "`now` judges each link's condition as the daemon does when it routes a bead, from what the store already holds: the windows each provider last told (as [`ProviderStatus`](#providerstatus) has them), the answer each source gave of itself and the groups' limits. It runs no limits command, so a client may read it as often as `Routes`. A condition that names a source (`machine.load<80`) is judged by that source's last `source_read` event, as a provider's is by its last `limits_read`: a window past the number holds the link with the dispatcher's words (`machine's load window is 93% used, the route asks under 80`), and a read that failed holds it by the words of the failure. Only an answer the daemon told after it last started stands, among the latest 200 `source_read` events, so a source it has told nothing of since is `unknown`, as is a group whose provider it has not read yet. An answer stands until the daemon tells another, which for a source's used share is a move into another step of ten points, and the daemon asks a source only while a bead waits to be routed by a condition on it, so on a quiet yard it can be old. A provider read under more than one login is judged by the machine's own. No bead is given, so a window for one model alone counts for the group's configured model. A group at its limit or with its runtime down is not judged: `now` is about conditions and pauses, not what a group can start this minute.",
	},
}

// apiGroupsFixtures is what Groups and Routes have to say beyond what the
// calls before them made of the yard: a group that runs on a teammate's
// login, a subscription of a manual group, a route that asks for two
// labels, names its user and says why it is there, and a chain whose links
// Routes' now judges held and takes.
func apiGroupsFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.PutGroup(ctx, store.Group{Name: "sam-workers", Runner: "herdr", Limit: 1,
		Config: map[string]any{"kind": "claude", "model": "sonnet", "login_for": "sam"}}, "jo"))
	must(st.AddSubscription(ctx, "elders", store.Subscription{Source: store.SourceYardr, Scope: store.ScopeAll,
		Where: map[string]string{"bead": "yd-shed"}}, "jo"))
	docs, sam := "docs", "sam"
	_, err := st.AddRoute(ctx, store.Route{Stage: "new", Label: &docs, AndLabels: []string{"eyes"}, Originator: &sam,
		Group: "sam-workers", Note: "sam's docs beads, on sam's login"}, "jo")
	must(err)
	// A chain whose first link the provider's 5h window holds, past its
	// target, and whose second takes: what Routes' now says of each.
	bug := "bug"
	_, err = st.AddRoute(ctx, store.Route{Stage: "new", Type: &bug, Group: "sam-workers", When: "5h<target",
		Else: []store.RouteGroup{{Name: "builders"}}}, "jo")
	must(err)
}

// apiStageDigest is the SHA-256 in lower case hex of a stage file's text,
// as PutStageFile's expect_digest names it.
func apiStageDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// apiEvent is one kind of event of the doc: is picks it from the stream.
type apiEvent struct {
	title      string
	says       string
	is         func(e store.Event) bool
	fields     []field
	socketOnly bool
}

func kindOf(kind string) func(store.Event) bool {
	return func(e store.Event) bool { return e.Kind == kind }
}

var apiEvents = []apiEvent{
	{
		title: "Mail to a user or a crew member: `mail`",
		says:  "Mail was sent within the yard, or came from a linked yard for one of this yard. It is for your user when `data.to` is the user's name and `data.to_user` is true; `actor` is then whom the conversation is with. It is your user's own when `actor` is the user's name, whichever client sent it.",
		is: func(e store.Event) bool {
			peer, _ := e.Data["to_peer"].(string)
			return e.Kind == "mail" && peer == ""
		},
		fields: []field{
			{"seq", "number", "the letter's seq"},
			{"kind", "string", "`mail`"},
			{"actor", "string", "the sender"},
			{"at", "time", "when"},
			{"data.to", "string", "the receiver"},
			{"data.text", "string", "the mail"},
			{"data.to_user", "bool?", "true when the receiver is a user; absent when it is a crew member"},
			{"data.as", "string?", "on mail that came from a linked yard, whose `actor` is `<name>@<peer>`: the user of this yard the link trusted that name as when it came, as a letter's `as`; absent on any other mail"},
			{"data.files", "array?", "the files the mail carries, each an image, a page or a file, as a letter's `files`; absent on mail without any"},
			{"data.files[].hash", "string", "the file's name: `GET /blobs/<hash>` answers the bytes"},
			{"data.files[].type", "string", "what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page"},
			{"data.files[].name", "string?", "the file's base name as the sender gave it; absent on a paste and on a letter from before names"},
			{"data.files[].bytes", "number", "how many bytes it is"},
			{"data.via", "string?", "the [device](#over-the-network) the sender wrote through; absent on mail written on the yard's own machine. Every event a device's call writes as its user carries it, a `noted` and a `mail_read` too"},
			{"data.on", "string?", "the sender's client's word on what its window showed when the mail was written, as [`Mail`](#mail) folds it; absent when it said nothing. Shown as stored, never checked"},
			{"data.answered", "number?", "the seq of the mail this answers; absent on mail that starts a conversation"},
			{"data.answered_preview", "string?", "the answered mail's first-line preview, at most 60 runes plus `…` when cut; absent on old replies and replies written without one"},
		},
	},
	{
		title: "Mail to a linked yard: `mail` with `to_peer`",
		says:  "Mail was queued for one of a linked yard: the conversation with `<data.to>@<data.to_peer>`, of the user `actor`. It is `queued` until a `peer_message_sent` or `peer_message_failed` event with that `data.peer` says otherwise; read the conversation again then.",
		is: func(e store.Event) bool {
			peer, _ := e.Data["to_peer"].(string)
			return e.Kind == "mail" && peer != ""
		},
		fields: []field{
			{"seq", "number", "the letter's seq"},
			{"kind", "string", "`mail`"},
			{"actor", "string", "the sender"},
			{"at", "time", "when"},
			{"data.to", "string", "the receiver's name in the peer's yard"},
			{"data.to_peer", "string", "the link"},
			{"data.text", "string", "the mail"},
		},
	},
	{
		title: "Mail was read: `mail_read`",
		says:  "A user or a crew member acknowledged its mail: either everything through `data.through`, or the one letter `data.seq`. Every letter to `data.reader` with a seq up to `data.through` is read: your user's own, when another client acknowledged them, and the letters your user sent a crew member; a `seq` marks that letter alone.",
		is:    kindOf("mail_read"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`mail_read`"},
			{"data.reader", "string", "who read"},
			{"data.through", "number?", "through which seq; absent on an acknowledgement of one letter"},
			{"data.seq", "number?", "the one letter read; absent on an acknowledgement through"},
		},
	},
	{
		title: "Crew inbox was read: `inbox_read`",
		says:  "A crew member acknowledged its inbox through at least one non-mail delivery, such as a hook, reaction, subscribed event or `--on` kind. Mail in the acknowledged slice still produces its own `mail_read` receipt.",
		is:    kindOf("inbox_read"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`inbox_read`"},
			{"actor", "string", "the crew member"},
			{"at", "time", "when"},
			{"data.reader", "string", "the crew member"},
			{"data.through", "number", "the seq acknowledged through"},
			{"data.session", "string", "`\"\"` for the line session, or the user of the conversation session"},
		},
		socketOnly: true,
	},
	{
		title: "Crew inbox was shown: `inbox_shown`",
		says:  "The yard typed an inbox line into a crew member's pane and advanced its notified mark. The inbox stays unread until the member acknowledges it.",
		is:    kindOf("inbox_shown"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`inbox_shown`"},
			{"actor", "string", "the crew member"},
			{"at", "time", "when"},
			{"data.reader", "string", "the crew member"},
			{"data.through", "number", "the newest unread event when shown"},
			{"data.session", "string", "`\"\"` for the line session, or the user of the conversation session"},
		},
		socketOnly: true,
	},
	{
		title: "A reaction on mail: `reaction`",
		says:  "A party to a letter put an emoji on it, or took theirs away. Read the conversation with the other party again then: `reactions` on the letter of `data.seq` is what it now holds.",
		is:    kindOf("reaction"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`reaction`"},
			{"actor", "string", "who reacted"},
			{"at", "time", "when"},
			{"data.seq", "number", "the seq of the mail's event"},
			{"data.emoji", "string", "which of 👍 👎 ❤️ 🎉 👀 ✅ it is; `\"\"` when the reaction was taken away"},
			{"data.to", "string", "the other party to the mail, whom this reaction tells in a crew inbox"},
			{"data.preview", "string", "the mail's first words for the crew inbox line, whitespace folded and at most 80 characters"},
		},
	},
	{
		title: "A crew member's status: `crew_status`",
		says:  "The daemon saw a crew member's session do something else than before. Any other event whose kind begins `crew_` says that a session started, stopped or failed, that its login changed (`crew_login`, below), or that the list changed, and carries less than what changed: read `Crew` again on it.",
		is:    kindOf("crew_status"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`crew_status`"},
			{"data.crew", "string", "the crew member"},
			{"data.status", "string", "`working`, `idle`, `blocked` or `unknown`"},
			{"data.was", "string", "what it was, `\"\"` for a session the daemon had not looked at"},
		},
	},
	{
		title: "A crew member's login: `crew_login`",
		says: "A crew member's session's harness was found not logged in (its login screen, or a nudge answered that it is not logged in) or logged in again, or the yard began or stopped leading that login: `data.login_screen` and `data.login_led` are the two facts as they stand now, as `Crew` says them. " +
			"It is raised once for the change, not for every write the yard makes of the session's record. A session that starts or stops has the event of that, `crew_started` or `crew_stopped`, and this one is not raised besides. " +
			"Like the others whose kind begins `crew_` it carries less than what changed: read `Crew` again on it. " +
			"An event with `data.user` is of that user's conversation session, which `Crew` does not list: a client that shows the crew member's own session passes it over.",
		is: kindOf("crew_login"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`crew_login`"},
			{"data.crew", "string", "the crew member"},
			{"data.login_screen", "bool", "whether the session's harness is now not logged in, as `login_screen` of `Crew`"},
			{"data.login_led", "bool", "whether the yard now leads a login for it, as `login_led` of `Crew`"},
		},
	},
	{
		title: "A notification: any event with `notified`",
		says:  "An event became a notification for the users `data.notified` names, each with the reason. The event is not the notification's text: read `UserNotifications` again when your user is among them. Nothing else of such an event is for a chat client.",
		is: func(e store.Event) bool {
			_, ok := e.Data["notified"]
			return ok
		},
		fields: []field{
			{"seq", "number", "the notification's seq"},
			{"data.notified", "object", "user to reason"},
		},
	},
	{
		title: "A hook delivery's files arrived: `hook_files`",
		says: "The yard fetched the files of a kept hook delivery and recorded them: [`DeliveryFiles`](#deliveryfiles) of `data.seq` answers them now, each as the yard holds it or with the reason it did not. " +
			"The delivery's own event, and the notification of it, come before its files are fetched, so a client that read none then reads again on this, once for the delivery. " +
			"A delivery whose files are not fetched (none carried, a source with no credential set, a fetch the server's restart cut short) has no such event, and `DeliveryFiles` answers `null` for it. " +
			"Every device is sent it, as it is sent the delivery. It is no notification: `UserNotifications` has no row for it.",
		is: kindOf("hook_files"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`hook_files`"},
			{"actor", "string", "the delivery's: `hook:<name>`, the hook that received it"},
			{"at", "time", "when the files were recorded"},
			{"data.seq", "number", "the delivery's seq: what `DeliveryFiles` takes, and the `seq` of its notification"},
		},
	},
	{
		title: "Notifications were read: `notifications_read`",
		says:  "A user acknowledged their notifications, in this client or another.",
		is:    kindOf("notifications_read"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`notifications_read`"},
			{"data.reader", "string", "who read"},
			{"data.through", "number", "through which seq"},
		},
	},
	{
		title: "A note on a bead: `noted`",
		says:  "A note was added to the bead: a plain note, a question (an ask), or an answer (a pick, words, a secret given, a command approved, a depot-push card carried, put aside, declined), or its asker taking a question back. A question another yard asked arrives as `noted` too, on `bead@peer`. So does the yard's drop of an ask's default, by `yard` with `data.ask` and no `data.note`: nothing was noted, and the ask is a plain wait from then on. A depot-push approval sentence is held from nonoperator devices. The event says no more than that the bead has a new note, or an ask of it changed: read `UserAsks` again on it, and `Bead` again when `bead` is one shown.",
		is:    kindOf("noted"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`noted`"},
			{"bead", "string", "the bead the note is on, or the ask whose default the yard dropped: a handle, or `bead@peer` for a question another yard asked"},
			{"actor", "string", "who wrote it: a name, `name@peer` for a question another yard asked, or `yard` when an answer to one did not land or when it dropped an ask's default"},
			{"at", "time", "when"},
			{"data.note", "number?", "the note's seq; absent on a question another yard asked and on the yard's drop of an ask's default"},
			{"data.ask", "number?", "the ask's seq on its bead, for a question another yard asked, and for the yard's drop of an ask's default the lowest ask of the bead whose default it dropped; absent otherwise"},
			{"data.witness", "string?", "how a weighty approval was witnessed: `fresh sign-in` in the hosted web, `terminal` on the socket; absent otherwise, and on an approval through a device, which names the device in `data.via` instead"},
		},
	},
	{
		title: "A bead was closed: `closed`",
		says:  "A bead closed, by an explicit close or by entering a terminal stage of its flow. It says no more than that the bead is done: read `Bead` again when `bead` is one shown.",
		is:    kindOf("closed"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`closed`"},
			{"bead", "string", "the bead that closed: a handle"},
			{"actor", "string", "who closed it"},
			{"at", "time", "when"},
			{"data.reason", "string", "why: the reason the close named, or the terminal stage it entered"},
			{"data.group", "string?", "the group whose work ended; absent when no group held the bead"},
			{"data.originator", "string?", "whose bead it was, the user the bead was for; absent when the bead names none"},
		},
	},
	{
		title: "A bead was sent on by a round limit: `advanced` with `instead_of`",
		says:  "An outcome of the bead's flow that limits how often it sends the bead back (`max n then <stage>`) was reported with its rounds used, and the bead went to the stage `then` names instead of the one the outcome leads to. It is the bead's `advanced` event, with `data.rounds`, `data.max` and `data.instead_of` beside the `data.from`, `data.to` and `data.outcome` of a move by an outcome; a `rounds_reached` event follows it. Read `Bead` again when `bead` is one shown: its `rounds` for `data.instead_of` is zero again.",
		is: func(e store.Event) bool {
			_, instead := e.Data["instead_of"]
			return e.Kind == "advanced" && instead
		},
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`advanced`"},
			{"bead", "string", "the bead that moved: a handle"},
			{"actor", "string", "who reported the outcome"},
			{"at", "time", "when"},
			{"data.from", "string", "the stage the outcome was reported from"},
			{"data.to", "string", "the stage the bead went to: the outcome's `then`"},
			{"data.outcome", "string", "the outcome reported"},
			{"data.rounds", "number", "the rounds counted for `data.instead_of`: the outcome's `data.max` or more, which is more when another outcome into that stage, with a higher limit, raised the count"},
			{"data.max", "number", "the outcome's limit"},
			{"data.instead_of", "string", "the stage the outcome leads to, which the bead did not go back to"},
		},
	},
	{
		title: "A bead reached its round limit: `rounds_reached`",
		says:  "The limit of an outcome reported on the bead was used, and the bead went to the stage the limit names instead: the `advanced` event just before it says where. It is of the class `attention`, so a crew member that hears the class, and a subscription to it, has it. A person who sends the bead back to `data.to` has granted it a fresh allowance by doing so.",
		is:    kindOf("rounds_reached"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`rounds_reached`"},
			{"bead", "string", "the bead: a handle"},
			{"actor", "string", "`yard`"},
			{"at", "time", "when"},
			{"data.stage", "string", "the stage the outcome was reported from"},
			{"data.outcome", "string", "the outcome reported"},
			{"data.rounds", "number", "the rounds counted for `data.to`: the outcome's limit or more"},
			{"data.to", "string", "the stage the outcome leads to, which the bead did not go back to"},
			{"data.then", "string", "the stage the bead went to instead"},
		},
	},
	{
		title: "A thread's flap guard held an event: `flap_held`",
		says:  "A hook's thread made its bounded few beads in a day, so the event that would have made another was held and no bead was made. It is of the class `attention`, so a crew member that hears the class, and a subscription to it, has it. At most one is logged in a day for a thread.",
		is:    kindOf("flap_held"),
		fields: []field{
			{"seq", "number", "the event's seq"},
			{"kind", "string", "`flap_held`"},
			{"actor", "string", "`yard`"},
			{"at", "time", "when"},
			{"data.hook", "string", "the hook whose table the held event matched"},
			{"data.event", "string", "the held event's type at its source"},
			{"data.seq", "number", "the seq of the event that was held"},
			{"data.made", "number", "the beads the thread made in the day the guard counts"},
		},
	},
}

// apiErrors are the requests the doc shows refused, each with why.
var apiErrors = []struct{ method, request, says string }{
	{"GetUser", `{"name":"nobody"}`, "What the yard does not have:"},
	{"Mail", `{"to":"yardmaster","body":"hello","actor":"jo"}`, "An argument the call does not have (one misspelt would otherwise be a call that means another):"},
	{"GetUser", `{"name":7}`, "An argument of another type:"},
	{"Sing", `{}`, "A method it does not have:"},
	{"AnswerAskExpected", `{"bead":"yd-links","ask":3,"turn":0,"option":2,"actor":"jo"}`, "A guarded write drawn from a read that is stale (here the ask `AnswerAsk` answered above):"},
	{"AnswerAsk", `{"bead":"yd-links","ask":3,"turn":1,"option":2,"actor":"jo"}`, "A turn sent to the unguarded call, which has none:"},
	{"FileBead", `{"title":"Water the allotment","project":"storage","actor":"jo"}`, "A project that names no depot (nothing is filed, and the refusal lists the person's projects):"},
	{"RewordBead", `{"bead":"yd-shed","title":"A new title","actor":"jo"}`, "A request the caller did not file (nothing is changed, and the refusal says nothing of whether such work exists):"},
	{"ReplyMail", `{"mail":999999,"message":"Friday.","actor":"jo"}`, "A number that is no mail of theirs (nothing is sent, and missing, another's and what is not mail are refused alike):"},
	{"MailExchange", `{"user":"jo","seq":999999,"actor":"jo"}`, "A number that is no mail of theirs (nothing is read, and missing, another's and what is not mail are refused alike):"},
}

// apiYard is a yard with all a chat client meets: the user jo, the crew
// member yardmaster with a running session, the linked yard north that
// exposes clerk, a notification for jo and a letter jo has not read. It
// returns the socket the yard is served on.
func apiYard(t *testing.T) string {
	sock, _ := apiYardStore(t)
	return sock
}

// apiYardStore returns the store too, so runAPI can add Line-only fixtures
// after its earlier examples have read the yard.
func apiYardStore(t *testing.T) (string, *store.Store) {
	t.Helper()
	st, _ := apiStore(t)
	sock := socket(t)
	serve(t, sock, Handler(st, nil).ServeHTTP)
	return sock, st
}

// apiDevice is the device jo has in the yard of the doc.
const apiDevice = "phone"

// apiInterrupter is the runner of the yard of the doc: it presses the key
// of every pane it is asked about.
type apiInterrupter struct{}

func (apiInterrupter) InterruptAgent(context.Context, map[string]any) (bool, error) {
	return true, nil
}

// apiPaneReader is the pane reader of the yard of the doc: every pane
// shows screen.
type apiPaneReader string

func (r apiPaneReader) PaneScreen(_ context.Context, _ string) (string, error) { return string(r), nil }

// apiStore is the store of apiYard, and the token of jo's device.
func apiStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(t.TempDir(), "none"))
	// Nor one git builds in beside the system file (Apple's git brings
	// a credential.helper of its own).
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	st, err := store.Open(filepath.Join(home, "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	st.SetPackReader(func(_ context.Context, name string, _ string, _ store.Mappings, _ store.API) (*store.PackReading, error) {
		typ := strings.TrimPrefix(name, "__ready_stages:")
		if !strings.HasPrefix(name, "__ready_stages:") {
			return nil, store.ErrNotEmbedded
		}
		if typ != "" && typ != "ai" {
			return &store.PackReading{}, nil
		}
		return &store.PackReading{Ready: []map[string]any{{
			"line": "starter", "source": "embedded in yardr", "flow": "default", "flow_type": "",
			"stage": "new", "type": "ai", "outcomes": []string{"done", "question"},
			"stage_file": "A builder implements the bead here.\n",
			"group": map[string]any{"name": "builders", "runner": "herdr",
				"kind": "", "prompt": "", "prompt_error": "permission denied", "cmd": "", "card": true},
		}}}, nil
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = st.AddUser(ctx, "jo", "jo")
	must(err)
	must(st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"kind": "claude", "model": "opus"}}, "jo")
	must(err)
	must(st.CrewStarted(ctx, "yardmaster", map[string]any{"pane": "p1"}))
	must(st.CrewStatus(ctx, "yardmaster", "working"))
	// What SessionScreen answers with: the yardmaster's pane, styled.
	st.SetPaneReader(apiPaneReader("\x1b[1mYardr yardmaster\x1b[0m\n❯ "))
	st.SetInterrupter(apiInterrupter{})
	// What TelemetryShow and TelemetrySet answer with: the CLI's own
	// switch, on a consent granted today, so the batch holds the
	// sending-day snapshot and the running crew alone. The install id is
	// fixed, so the doc's example reads the same on every run.
	st.SetTelemetrySwitch(telemetry.Switch{})
	now := time.Now().UTC()
	seed := &telemetry.State{
		InstallID:    "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
		Minted:       now.Format("2006-01-02"),
		Grants:       []string{now.Truncate(time.Second).Format("2006-01-02T15:04:05Z")},
		EligibleFrom: now.Add(24 * time.Hour).Format("2006-01-02"),
	}
	if err := seed.Save(filepath.Join(home, "telemetry.json")); err != nil {
		t.Fatal(err)
	}
	must(st.SetSetting(ctx, store.TelemetrySetting, "true", "jo"))

	key, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "north.key"))
	must(err)
	_, err = st.AddPeer(ctx, store.Peer{Name: "north", Key: store.Public(key), URL: "http://north.test"}, "jo")
	must(err)
	_, err = st.AllowPeer(ctx, "north", store.PeerAllow{Send: []string{store.PeerMail}, Receive: []string{store.PeerMail, store.PeerAsk}, Expose: []string{"jo"}}, "jo")
	must(err)
	must(st.PeerHeard(ctx, "north", store.Public(key), &store.PeerSays{Understands: []string{store.PeerMail}, Yardr: "v1.4.0",
		Roster: []store.PeerRosterEntry{{Name: "clerk", Kind: store.RosterCrew, Role: "Keeps the books", Mail: true},
			{Name: "josephine", Kind: store.RosterUser, Mail: true}}}))

	must(st.AddSubscription(ctx, "jo", store.Subscription{Source: store.SourceYardr, Scope: store.ScopeAll}, "jo"))
	b, err := st.CreateBead(ctx, store.NewBead{Title: "Paint the shed", ID: "yd-shed"}, "yardmaster")
	must(err)
	must(st.AddNote(ctx, b.ID, "primed", "yardmaster"))
	png, err := base64.StdEncoding.DecodeString(apiPNG)
	must(err)
	shed, err := st.PutBlob(ctx, png)
	must(err)
	must(st.SetSetting(ctx, store.BlobMaxSetting, "8388608", "jo"))
	must(st.Mail(ctx, "jo", "The shed is painted. Shall I land it?", "yardmaster", store.BlobFile{Hash: shed.Hash, Name: "shed.png"}))
	// Jo reacts to the mail, so the letters the doc shows carry reactions.
	joBox, err := st.UserInbox(ctx, "jo", 1, "jo")
	must(err)
	must(st.React(ctx, joBox.Mail[0].Seq, "👍", "jo"))

	// Jo hears of the shed alone from here on: the decisions below are
	// asked and answered on other beads, and would otherwise stand in
	// the notifications example, which is about the call, not the queue.
	// The narrowing is here, after the mail, so the seqs above stay as
	// the doc shows them.
	must(st.RemoveSubscription(ctx, "jo", store.Subscription{Source: store.SourceYardr, Scope: store.ScopeAll}, "jo"))
	must(st.AddSubscription(ctx, "jo", store.Subscription{Source: store.SourceYardr, Scope: store.ScopeAll,
		Where: map[string]string{"bead": "yd-shed"}}, "jo"))

	// The decisions: questions for jo on two beads, one with a topic and
	// one without, each state once, so every field the queue and the
	// bead calls promise has something to say. The writes the doc shows
	// answer the three that stay open here.
	train, err := st.CreateBead(ctx, store.NewBead{Title: "Release train", ID: "yd-train"}, "yardmaster")
	must(err)
	links, err := st.CreateBead(ctx, store.NewBead{Title: "Move the links", ID: "yd-links",
		Body: "The links file declares the new source.", Labels: []string{"topic:linear-out"}}, "yardmaster")
	must(err)
	greet, err := st.CreateBead(ctx, store.NewBead{Title: "The greeting", ID: "yd-greet"}, "yardmaster")
	must(err)
	_, err = st.AddNotedAs(ctx, links.ID, "the test passed on a copy", "yardmaster", "", store.BlobFile{Hash: shed.Hash, Name: "shed.png"})
	must(err)
	ask := func(id string, a store.Ask) uint64 {
		seq, err := st.AddAsk(ctx, id, a, "yardmaster")
		must(err)
		return seq
	}
	answer := func(id string, a store.Answer) {
		must(st.AddAnswer(ctx, id, a, "jo"))
	}
	apiAsks := map[string]uint64{}
	apiAsks["move"] = ask(links.ID, store.Ask{Question: "Move this yard's links to the declared source now?",
		To: "jo", Context: []string{"The links file declares the new source; 64 links still point at the old one.",
			"The move was tested on a copy just now and passed."},
		Options:   []store.AskOption{{Label: "Move them now", Consequence: "all 64 links point at the new source tonight"}, {Label: "After Friday", Consequence: "keep the old source until the release is out"}},
		Recommend: 1, Why: "the test passed", About: []string{train.ID}})
	apiAsks["order"] = ask(links.ID, store.Ask{Question: "This design before that one?", To: "jo",
		Context: []string{"both designs are shaped."},
		Options: []store.AskOption{{Label: "This first", Consequence: "that one waits a day", Uses: 1, Until: time.Now().Add(48 * time.Hour)}}})
	apiAsks["tone"] = ask(greet.ID, store.Ask{Question: "What should the tone of the greeting be?", To: "jo",
		Context: []string{"the greeting."}})
	picked := ask(links.ID, store.Ask{Question: "Send yardr-3msx and yardr-vgjp to build?", To: "jo",
		Context: []string{"both beads are shaped."},
		Options: []store.AskOption{{Label: "Send them", Consequence: "both beads move to build tonight"}}})
	answer(links.ID, store.Answer{Ask: picked, Option: 1, Words: "send them tonight"})
	refused := ask(links.ID, store.Ask{Question: "Close sketch PR #3?", To: "jo",
		Context: []string{"the sketch landed yesterday."},
		Options: []store.AskOption{{Label: "Close it", Consequence: "PR #3 closes"}}})
	answer(links.ID, store.Answer{Ask: refused, Words: "not mine to take", Decline: true})
	worded := ask(greet.ID, store.Ask{Question: "Who greets the newcomer?", To: "jo", Context: []string{"they arrive Monday."}})
	answer(greet.ID, store.Answer{Ask: worded, Words: "warmly"})
	aside := ask(links.ID, store.Ask{Question: "The web view cleanup: build?", To: "jo",
		Context: []string{"the cleanup is shaped."},
		Options: []store.AskOption{{Label: "Build it", Consequence: "the cleanup moves to build"}}})
	answer(links.ID, store.Answer{Ask: aside, Later: true})
	// A newer pick supersedes: the bead shows how many came before it, so
	// a client can say "changed".
	answer(links.ID, store.Answer{Ask: picked, Option: 1, Words: "send them tonight"})
	// The write calls below name these asks by seq; the fixture fails
	// loudly when they move.
	if apiAsks["move"] != 3 || apiAsks["order"] != 4 || apiAsks["tone"] != 5 {
		t.Fatalf("the open asks are %d, %d, %d, want 3, 4, 5", apiAsks["move"], apiAsks["order"], apiAsks["tone"])
	}
	// A question another yard asked jo, so the queue and the noted event
	// each have a foreign row to show: bead@peer, asked by name@peer.
	foreign, err := json.Marshal(map[string]any{
		"v": 1, "to": "jo", "from": "clerk",
		"bead": "yd-ledger", "title": "Close the ledger", "topic": "topic:books", "stage": "build",
		"labels": []string{"topic:books"}, "body": "The ledger is ready to close.",
		"seq": 9, "since": time.Now().UTC(),
		"ask": map[string]any{
			"question": "Close the ledger tonight?", "to": "jo@south",
			"context": []string{"The bookkeeper signed off."},
			"options": []map[string]string{
				{"label": "Close it", "consequence": "the ledger closes tonight"},
				{"label": "You decide", "consequence": "leave it to clerk"},
			},
			"recommend": 1, "why": "signed off", "about": []string{},
		},
		"about": []map[string]string{},
	})
	must(err)
	_, err = st.PeerReceive(ctx, "north", store.Public(key), []store.PeerMessage{{ID: "f1", Kind: store.PeerAsk, Body: foreign}})
	must(err)

	// Jo has a device, and wrote through it once: what came that way says
	// so. Last, so that the seqs above stay as the doc shows them.
	d, err := st.AddDevice(ctx, "jo", apiDevice, "jo")
	must(err)
	away := store.WithVia(ctx, "jo", apiDevice)
	must(st.Mail(store.WithOn(away, "Line · footplate · default · review"), "yardmaster", "On the train. Land the shed when it is green.", "jo"))
	must(st.AddNote(away, links.ID, "read on the train: the test on a copy is enough for me", "jo"))

	// Secret asks, each state the doc shows once: one given here, and two
	// that GiveSecret answers in the doc. After everything else, so that
	// the seqs above stay as the doc shows them.
	_, err = st.PutSource(ctx, "crm.yaml", apiSource("crm", "CRM_TOKEN", "CRM_UPDATE_TOKEN"), "jo")
	must(err)
	_, err = st.PutSource(ctx, "books.yaml", apiSource("books", "BOOKS_TOKEN", ""), "jo")
	must(err)
	crm, err := st.CreateBead(ctx, store.NewBead{Title: "Read the CRM", ID: "yd-crm"}, "yardmaster")
	must(err)
	secret := func(question, source string, env ...string) uint64 {
		return ask(crm.ID, store.Ask{Question: question, To: "jo",
			Context: []string{"Create one at https://" + source + ".example.com/account/api (read only)."},
			Secret:  &store.AskSecret{Source: source, Env: env}})
	}
	books := secret("The API key for the books", "books")
	_, err = st.GiveSecret(ctx, crm.ID, books, map[string]string{"BOOKS_TOKEN": "typed-in-the-fixture"}, "jo", true)
	must(err)
	updates, token := secret("The CRM's token for updates", "crm", "CRM_UPDATE_TOKEN"), secret("The API key for the CRM", "crm", "CRM_TOKEN")

	// Asks their asker asks no more: one taken back here, so the queue and
	// the bead have that state to show, and one TakeBackAsk takes back in
	// the doc. Last again, for the seqs above.
	// On beads with nothing put aside: the asker's next note brings such an
	// ask back, and the doc shows one that is still aside.
	withdrawn := ask(crm.ID, store.Ask{Question: "Read the CRM's archive too?", To: "jo",
		Context: []string{"the archive holds the accounts closed before 2024."},
		Options: []store.AskOption{{Label: "Read it", Consequence: "the closed accounts are read as well"}}})
	must(st.TakeBackAsk(ctx, crm.ID, withdrawn, "the archive is not in the CRM's API", "yardmaster"))
	apiTakeBack = ask(greet.ID, store.Ask{Question: "Flowers for the newcomer?", To: "jo",
		Context: []string{"the greeting."}})

	// Jo is josephine at north, and the operator says so: the link trusts
	// that name as jo, and mail from it carries whom it speaks as. Last
	// again, for the seqs above.
	_, err = st.AllowPeer(ctx, "north", store.PeerAllow{Trust: map[string]string{"josephine": "jo"}}, "jo")
	must(err)
	said, err := json.Marshal(map[string]any{"to": "jo", "from": "josephine", "text": "I am at the other machine until four."})
	must(err)
	_, err = st.PeerReceive(ctx, "north", store.Public(key), []store.PeerMessage{{ID: "m1", Kind: store.PeerMail, Body: said}})
	must(err)

	// And for jo's own address in a source that tells people, as for a
	// source's credential: one given here, one that GiveSecret answers in the
	// doc. Last again, for the seqs above.
	address := func(question, source string) uint64 {
		_, err := st.PutSource(ctx, source+".yaml", apiNotifySource(source), "jo")
		must(err)
		return ask(crm.ID, store.Ask{Question: question, To: "jo",
			Context: []string{"It is on the first page of " + source + ".example.com after login."},
			Secret:  &store.AskSecret{Source: source, User: "jo"}})
	}
	_, err = st.GiveSecret(ctx, crm.ID, address("Your id at the pager", "pager"), map[string]string{"PAGER_USER": "typed-in-the-fixture"}, "jo", true)
	must(err)
	apiSecretAsks = [7]uint64{updates, token, address("Your id at the phone service", "phone"), 0, 0, 0, 0}

	// And what jo writes the yardmaster from there is in jo's conversation
	// with the yardmaster. Last again, for the seqs above.
	_, err = st.AllowPeer(ctx, "north", store.PeerAllow{Expose: []string{"yardmaster"}}, "jo")
	must(err)
	said, err = json.Marshal(map[string]any{"to": "yardmaster", "from": "josephine", "text": "And the fence after the shed."})
	must(err)
	_, err = st.PeerReceive(ctx, "north", store.Public(key), []store.PeerMessage{{ID: "m2", Kind: store.PeerMail, Body: said}})
	must(err)

	// Run asks, each state the doc shows once: one the operator approved
	// here, at the yard, and one that waits. Last again, for the seqs above.
	more := func(n string) uint64 {
		return ask(crm.ID, store.Ask{Question: "Take more mail from north?", To: "jo",
			Context: []string{"north's yard was refused 4 mails in the last hour."},
			Run:     &store.AskRun{Argv: []string{"peer allow north --mail-limit " + n}}})
	}
	_, err = st.ApproveAsk(ctx, crm.ID, more("100"), "jo", true, nil, 0)
	must(err)
	apiRunAsk = more("300")
	// And of a row whose change not anyone takes back, the same two.
	often := func(n string) uint64 {
		return ask(crm.ID, store.Ask{Question: "May the CRM be called more often?", To: "jo",
			Context: []string{"The import was refused its 61st call of the hour."},
			Run:     &store.AskRun{Argv: []string{"source set crm calls_per_hour=" + n}}})
	}
	_, err = st.ApproveAsk(ctx, crm.ID, often("120"), "jo", true, nil, 0)
	must(err)
	often("240")

	// And for a waiting login's input, as for a source's credential: one
	// given here, one that GiveSecret answers in the doc. The waits live in
	// the server's memory: one is answered here, the other waits for the
	// doc's call. Last again, for the seqs above.
	login := func(question, ref string) uint64 {
		return ask(crm.ID, store.Ask{Question: question, To: "jo",
			Context: []string{"The login waits for what the sign-in page showed."},
			Secret:  &store.AskSecret{Login: ref}})
	}
	waited := make(chan string, 1)
	go func() {
		value, err := st.LoginWait(context.Background(), "claude-example1", "")
		if err == nil {
			waited <- value
		}
	}()
	// The wait registers in its own goroutine: the giving lands once it
	// has, and fails loudly when it never does.
	given := login("The code the sign-in page showed", "claude-example1")
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err = st.GiveSecret(ctx, crm.ID, given, map[string]string{"INPUT": "typed-in-the-fixture"}, "jo", true)
		if err == nil {
			break
		}
		if !strings.Contains(err.Error(), "no login waits") || time.Now().After(deadline) {
			t.Fatalf("GiveSecret for the waited login: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := <-waited; got != "typed-in-the-fixture" {
		t.Fatalf("the waited login was handed %q", got)
	}
	docLogin := login("The code the second sign-in showed", "claude-example2")
	docCtx, docCancel := context.WithCancel(context.Background())
	t.Cleanup(docCancel)
	go func() { _, _ = st.LoginWait(docCtx, "claude-example2", "") }()
	apiSecretAsks[3] = docLogin

	// And a code card the yard asked, whose code the server holds in its
	// memory for the doc's LoginCode, as a lead holds it while the login
	// waits for the code to be typed.
	apiLoginCodeAsk, err = st.AddAsk(ctx, crm.ID, store.Ask{Question: "Sign in to Codex and type the code this card shows", To: "jo",
		Context:   []string{"Sign in on this page: https://auth.openai.com/codex/device", "The code is held in the yard's memory while the login waits, and kept nowhere."},
		Options:   []store.AskOption{{Label: "Done", Consequence: "the login goes on by itself once you have typed it"}},
		ShowsCode: true}, "yard")
	must(err)
	go func() { _ = st.ShowLoginCode(docCtx, crm.ID, apiLoginCodeAsk, "ABCD-1234") }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := st.LoginCode(ctx, crm.ID, apiLoginCodeAsk, "jo"); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("the doc's code was never held: %v", err)
		}
	}

	// And for a crew member's own credential in a source, as for a
	// source's: one given here, one that GiveSecret answers in the doc.
	// Last again, for the seqs above.
	own := func(question, source string, env ...string) uint64 {
		return ask(crm.ID, store.Ask{Question: question, To: "jo",
			Context: []string{"Create one at https://" + source + ".example.com/account/api (read only)."},
			Secret:  &store.AskSecret{Source: source, Env: env, Crew: "yardmaster"}})
	}
	_, err = st.GiveSecret(ctx, crm.ID, own("The token it reads with", "crm", "CRM_TOKEN"), map[string]string{"CRM_TOKEN": "typed-in-the-fixture"}, "jo", true)
	must(err)
	apiSecretAsks[4] = own("The token it updates with", "crm", "CRM_UPDATE_TOKEN")

	// And for a user's own credential in a source, as for a source's:
	// one given here, one that GiveSecret answers in the doc. Last
	// again, for the seqs above.
	theirs := func(question, source string, env ...string) uint64 {
		return ask(crm.ID, store.Ask{Question: question, To: "jo",
			Context: []string{"Create one at https://" + source + ".example.com/account/api (read only)."},
			Secret:  &store.AskSecret{Source: source, Env: env, As: "jo"}})
	}
	_, err = st.GiveSecret(ctx, crm.ID, theirs("Your CRM token for updates", "crm", "CRM_UPDATE_TOKEN"), map[string]string{"CRM_UPDATE_TOKEN": "typed-in-the-fixture"}, "jo", true)
	must(err)
	apiSecretAsks[5] = theirs("Your CRM token", "crm", "CRM_TOKEN")

	// And for a name the source marks as no secret, so the queue and the
	// bead have concealed false to show, open and decided. Last again, for
	// the seqs above.
	_, err = st.PutSource(ctx, "gog.yaml", "name: gog\nbase: https://gog.example.com/api\n"+
		"credential:\n  env: GOG_TOKEN\n  header: \"Authorization: Bearer {credential}\"\n"+
		"  mint:\n    - name: GOG_ACCOUNT\n      secret: false\n"+
		"calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n", "jo")
	must(err)
	secret("The yard's account for gog", "gog", "GOG_ACCOUNT")
	_, err = st.GiveSecret(ctx, crm.ID, secret("The yard's other account for gog", "gog", "GOG_ACCOUNT"), map[string]string{"GOG_ACCOUNT": "typed-in-the-fixture"}, "jo", true)
	must(err)

	// The flows view: a depot with a store flow, routes and groups, holding
	// one bead on its first stage, and a depot whose flow file reads as no
	// flow, holding another off the line. Last again, for the seqs above;
	// the Arrivals rows of the two moved beads gain their lines.
	must(st.PutDepot(ctx, store.Depot{Name: "yard", Base: "origin/main"}, "jo"))
	flow, err := store.ParseFlow("new -> shipped\nshipped -> merged\nmerged terminal\n")
	must(err)
	flow.Name = "default"
	_, err = st.PutFlow(ctx, *flow, "jo")
	must(err)
	must(st.SetFlowPointer(ctx, "yard", "", "default", "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude", "model": "opus"}, Limit: 5}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "elders", Runner: "manual", Limit: 5, Members: []string{"jo"}}, "jo"))
	_, err = st.AddRoute(ctx, store.Route{Stage: "new", Group: "builders"}, "jo")
	must(err)
	_, err = st.AddRoute(ctx, store.Route{Stage: "shipped", Group: "elders"}, "jo")
	must(err)
	online := "yard"
	_, err = st.UpdateBead(ctx, train.ID, store.BeadPatch{Depot: &online}, store.Expect{}, "jo")
	must(err)
	drafts := filepath.Join(t.TempDir(), "drafts")
	must(os.MkdirAll(filepath.Join(drafts, ".yardr", "flows"), 0o755))
	must(st.PutDepot(ctx, store.Depot{Name: "drafts", Path: drafts, Kind: store.DepotDir}, "jo"))
	offline := "drafts"
	_, err = st.UpdateBead(ctx, greet.ID, store.BeadPatch{Depot: &offline}, store.Expect{}, "jo")
	must(err)
	must(os.WriteFile(filepath.Join(drafts, ".yardr", "flows", "default.flow"), []byte("this is no flow\n"), 0o644))

	// A bead worked and closed, so the stream has a closed event with a
	// group and an originator to show. Last again, for the seqs above.
	swept, err := st.CreateBead(ctx, store.NewBead{Title: "Sweep the platform", ID: "yd-sweep"}, "yardmaster")
	must(err)
	_, err = st.Claim(ctx, swept.ID, "builders", "new", "yard")
	must(err)
	_, err = st.CloseBead(ctx, swept.ID, "done", store.Expect{}, "jo")
	must(err)
	// A bead that went round a loop of its flow as often as the flow allows,
	// so the stream has the events that say so. Its flow ends in a stage that
	// closes, so it travels on no board of the doc. Last again, for the seqs
	// above.
	loop, err := store.ParseFlow("draft -> critique on done\ncritique -> draft on changes max 1 then abandoned\nabandoned terminal\n")
	must(err)
	loop.Name = "loop"
	_, err = st.PutFlow(ctx, *loop, "jo")
	must(err)
	hedge, err := st.CreateBead(ctx, store.NewBead{Title: "Trim the hedge", ID: "yd-hedge", Metadata: map[string]any{"flow": "loop"}}, "yardmaster")
	must(err)
	for _, outcome := range []string{"done", "changes", "done", "changes"} {
		_, err = st.Done(ctx, hedge.ID, outcome, "", store.Expect{}, "yardmaster")
		must(err)
	}
	st.SetPackReader(func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		if strings.HasPrefix(name, "__ready_stages:") {
			typ := strings.TrimPrefix(name, "__ready_stages:")
			if typ != "" && typ != "ai" {
				return &store.PackReading{}, nil
			}
			return &store.PackReading{Ready: []map[string]any{{
				"line": "starter", "source": "embedded in yardr", "flow": "default", "flow_type": "",
				"stage": "new", "type": "ai", "outcomes": []string{"done", "question"},
				"stage_file": "A builder implements the bead here.\n",
				"group": map[string]any{"name": "builders", "runner": "herdr",
					"kind": "", "prompt": "", "prompt_error": "permission denied", "cmd": "", "card": true},
			}}}, nil
		}
		return nil, fmt.Errorf("pack %s: yardr embeds no pack of that name", name)
	})

	// The flows view's worked beads: one on a stage, one off the line and
	// one with no line, each claimed with its agent, so every bead row's
	// worker and stage entry has something to say. Last, for the seqs
	// above, and after the groups it claims with.
	claim := func(id, agent string) {
		sess, err := st.Claim(ctx, id, "builders", "new", "yard")
		must(err)
		must(st.MarkRunning(ctx, sess.ID, map[string]any{"agent": agent}))
	}
	claim(train.ID, "train-new")
	claim(greet.ID, "greet-new")
	claim(links.ID, "links-new")

	// The held beads of the Arrivals rows and the flows view: one on a
	// stage, one off the line (it pins a flow of its own) and one with no
	// line, held by a person, a crew member and the yard, so every row's
	// held_by has something to say. A hold ends the session, so these are
	// not the worked beads above, whose workers the rows keep; the one on
	// a stage lights its stage's lamp. Last again, for the seqs above.
	held := func(nb store.NewBead, holder string) {
		nb.Stage = "new"
		_, err := st.CreateBead(ctx, nb, "yardmaster")
		must(err)
		_, err = st.SetHold(ctx, nb.ID, true, store.Expect{}, holder)
		must(err)
	}
	held(store.NewBead{Title: "Mend the gate", ID: "yd-gate", Depot: "yard"}, "jo")
	held(store.NewBead{Title: "Paint the fence", ID: "yd-fence", Depot: "yard", Metadata: map[string]any{"flow": "default"}}, "yardmaster")
	held(store.NewBead{Title: "Clear the siding", ID: "yd-siding"}, "yard")

	// A harness key stands in the queue, the bead and the GiveSecret
	// request: one ask stays open for the request, and one is given here so
	// the doc also shows its decided form. Keep them after the other fixture
	// writes, whose sequence numbers the doc names.
	harnessKey := func(question string) uint64 {
		return ask(crm.ID, store.Ask{Question: question, To: "jo",
			Context: []string{"Create an API key for Claude Code usage."},
			Secret:  &store.AskSecret{Harness: "claude", Crew: "yardmaster"}})
	}
	apiSecretAsks[6] = harnessKey("The API key Claude Code will use")
	_, err = st.GiveSecret(ctx, crm.ID, harnessKey("The API key Claude Code needs at first login"),
		map[string]string{"ANTHROPIC_API_KEY": "typed-in-the-fixture"}, "jo", true)
	must(err)

	// The operator's words to the agents, so that Settings has them to
	// show. Last again, for the seqs above.
	must(st.SetSetting(ctx, store.StyleSetting, "show", "jo"))
	must(st.SetSetting(ctx, store.NoteSetting, "I read diffs, not prose", "jo"))

	// A crew member whose session sits at its harness's login screen, the
	// yard leading the login: Crew, GetCrew and the stream each have the
	// two facts to show, and the stream the two changes that made them.
	// Last again, for the seqs above.
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "signalman", Runner: "herdr", Config: map[string]any{"kind": "claude", "model": "sonnet"}}, "jo")
	must(err)
	handle := map[string]any{"pane": "p2"}
	must(st.CrewStarted(ctx, "signalman", handle))
	must(st.CrewStatus(ctx, "signalman", "idle"))
	handle = map[string]any{"pane": "p2", store.HarnessLoginKey: "Select login method:"}
	must(st.SetCrewHandle(ctx, "signalman", handle))
	handle = map[string]any{"pane": "p2", store.HarnessLoginKey: "Select login method:",
		store.HarnessLoginAskKey: map[string]any{"journal": "signalman-journal", "ask": 1, "step": "pick", "kind": "claude"}}
	must(st.SetCrewHandle(ctx, "signalman", handle))
	// Grants of the crm source: read to the builders, given at a terminal,
	// and its put call to them, approved on a card, so SourceGrants has
	// each kind of call to show with its own grant, and a record of each
	// holder. Last again, for the
	// seqs above.
	_, err = st.GrantSource(ctx, "crm", "read", store.Grantee{Group: "builders"}, "", "jo")
	must(err)
	// And one as a user, to a crew member, which jo gives as jo.
	_, err = st.GrantSource(ctx, "crm", "read", store.Grantee{Crew: "yardmaster"}, "jo", "jo")
	must(err)
	_, err = st.ApproveAsk(ctx, crm.ID, ask(crm.ID, store.Ask{Question: "May the builders write notes in the CRM?", To: "jo",
		Context: []string{"The import leaves a note on each account it touches."},
		Run:     &store.AskRun{Argv: []string{"source grant crm put --group builders"}}}), "jo", true, nil, 0)
	must(err)

	// A hook delivery the yard kept and, once it had answered, fetched the
	// files of: a photo it holds and a document it did not take, so that
	// DeliveryFiles has both kinds of file to show and the stream the
	// hook_files that tells of them. It reaches no subscription of jo's, so
	// the notifications above stand as they were. Last again, for the seqs
	// above.
	apiDelivery, _, err = st.RecordHook(ctx, "telegram", map[string]any{"source": "telegram", "type": "message", "text": "[photo]"}, []byte(`{}`), nil)
	must(err)
	must(st.RecordDeliveryFiles(ctx, apiDelivery, []store.BlobRef{{Hash: shed.Hash},
		{Name: "shed-plans.pdf", Bytes: 1048576, NotTaken: "document of 1048576 bytes, over the yard's limit of 8192"}}))

	// A hook add the yard registers itself, asking for the project's id
	// in the clear, so that a run ask with asked values is among the
	// doc's, and carrying a makes line, so that one with run.files is.
	// Last again, for the seqs above.
	_, err = st.PutSource(ctx, "bot.yaml", apiHookSource(), "jo")
	must(err)
	must(st.SetSetting(ctx, store.HookPublicURLSetting, "https://yard.example/hooks", "jo"))
	ask(crm.ID, store.Ask{Question: "Hook the bot's messages up?", To: "jo",
		Context: []string{"The bot's stream needs a hook to land in."},
		Run: &store.AskRun{Argv: []string{"hook", "add", "bot", "--source", "bot"},
			HookTable: &store.AskHookTable{Makes: []string{"event=message -> task:new"}}}})

	// A bead that landed under the yard depot's flow, so the flows view
	// has a landing to show. Last again, for the seqs above.
	landed, err := st.CreateBead(ctx, store.NewBead{Title: "Oil the points", ID: "yd-points", Stage: "new", Depot: "yard"}, "yardmaster")
	must(err)
	_, err = st.Advance(ctx, landed.ID, "shipped", store.Expect{}, "jo")
	must(err)
	_, err = st.Advance(ctx, landed.ID, "merged", store.Expect{}, "jo")
	must(err)

	// The links bead's stage moves with who works it now, so the bead
	// has moves and now to show: a flow of its own pinned to it, a move
	// by hand into the loop, two rounds of the loop and a third past its
	// limit, and a fresh claim under the same agent name, since a move
	// ends the session. Last again, for the seqs above.
	rework, err := store.ParseFlow("new -> draft\ndraft -> critique on done\ncritique -> draft on changes max 1 then review\nreview -> merged on done\nmerged terminal\n")
	must(err)
	rework.Name = "rework"
	_, err = st.PutFlow(ctx, *rework, "jo")
	must(err)
	_, err = st.UpdateBead(ctx, links.ID, store.BeadPatch{Metadata: map[string]any{"flow": "rework"}}, store.Expect{}, "jo")
	must(err)
	_, err = st.Advance(ctx, links.ID, "draft", store.Expect{}, "jo")
	must(err)
	for _, outcome := range []string{"done", "changes", "done", "changes"} {
		_, err = st.Done(ctx, links.ID, outcome, "", store.Expect{}, "jo")
		must(err)
	}
	moved, err := st.Claim(ctx, links.ID, "builders", "review", "yard")
	must(err)
	must(st.MarkRunning(ctx, moved.ID, map[string]any{"agent": "links-new"}))
	// Depot-push cards have an outside weight and a listener visibility rule,
	// so the API contract carries one open and one approved card in its queue.
	edge := store.Edge{URL: "https://edge.example.com", Key: store.Public(key), Handle: "jo", Name: "edgeyard"}
	must(st.SetSetting(ctx, store.EdgeSetting, edge.String(), "jo"))
	const githubPushSource = `name: github
base: https://api.github.com
credential: { env: GITHUB_TOKEN }
git: { credential: [github/git-credential] }
link:
  host: github.com
  issue: '^/([A-Za-z0-9](?:-?[A-Za-z0-9])*)/([A-Za-z0-9._-]+)/issues/([1-9][0-9]*)(?:/.*)?$'
  fixed: "https://github.com/{1}/{2}/issues/{3}"
  thread: "{1}/{2}#{3}"
calls:
  viewer:
    kind: read
    request: { method: GET, path: /user }
`
	_, err = st.PutSource(ctx, "github.yaml", githubPushSource, "jo")
	must(err)
	must(os.MkdirAll(filepath.Join(home, "sources"), 0o755))
	must(os.WriteFile(filepath.Join(home, "sources", "github.env"), []byte("GITHUB_TOKEN=fixture-token-not-for-output\n"), 0o600))
	repo := filepath.Join(home, "yard-repo")
	must(os.MkdirAll(repo, 0o755))
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if out, err := exec.Command("git", "-C", repo, "remote", "add", "origin", "https://github.com/ada/yard.git").CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v\n%s", err, out)
	}
	must(st.PutDepot(ctx, store.Depot{Name: "yard", Path: repo, Base: "main"}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "yard-assembly", Runner: "exec", Limit: 1, Config: map[string]any{"cmd": "YARDR_PUSH=origin /srv/yard-land"}}, "jo"))
	packHelper := filepath.Join(home, "sources", "github", "github", "git-credential")
	if out, err := exec.Command("git", "-C", repo, "config", "--local", "credential.https://github.com.helper", packHelper).CombinedOutput(); err != nil {
		t.Fatalf("git config helper: %v\n%s", err, out)
	}
	pushAsk := func(question string) store.Ask {
		return store.Ask{Question: question, To: "jo", Context: []string{"The linked depot is ready."},
			DepotPush: &store.AskDepotPush{Depot: "yard", Off: true}}
	}
	ask(links.ID, pushAsk("Turn push off for the yard depot?"))
	pushDone := ask(greet.ID, pushAsk("Turn push off for the yard depot?"))
	_, err = st.ApproveAsk(ctx, greet.ID, pushDone, "jo", true, nil, 0)
	must(err)
	putAside := ask(links.ID, store.Ask{Question: "Can the note wait?", To: "jo", Context: []string{"It can be read tomorrow."}})
	must(st.DeferAsk(ctx, links.ID, putAside, "jo"))

	// Two teammates, one with a paired device and one waiting: what
	// Teammates lists, and whose removal UninviteTeammate files. Last
	// again, for the seqs above.
	_, err = st.AddUser(ctx, "sam", "jo")
	must(err)
	_, err = st.AddUser(ctx, "hal", "jo")
	must(err)
	must(st.SetSetting(ctx, store.WebJWTUsersSetting, "hal@example.net=hal, sam@example.net=sam", "jo"))
	// The edge's word on hal, as the server gives it to the store: invited,
	// and mailed. sam's device is the word for sam.
	mailed := time.Date(2026, 10, 8, 9, 30, 0, 0, time.UTC)
	st.SetMemberStates(func(context.Context) (map[string]store.Teammate, error) {
		return map[string]store.Teammate{"hal@example.net": {State: store.TeammateInvited, Mailed: &mailed}}, nil
	})
	tablet, err := st.AddDevice(ctx, "sam", "tablet", "jo")
	must(err)
	_, err = st.ResolveDevice(ctx, tablet.Token, "203.0.113.9")
	must(err)
	// A pairing ask for sam, which the doc's second approval opens: its
	// answer alone carries a pairing.
	apiPairAsk = ask(crm.ID, store.Ask{Question: "Pair jo's watch?", To: "jo",
		Context: []string{"The watch arrived."},
		Run:     &store.AskRun{Argv: []string{"user", "device", "pair", "jo", "watch", "--url", "https://mac.example.net"}}})
	apiCloseAsk = ask(crm.ID, store.Ask{Question: "Pair jo's second phone?", To: "jo",
		Context: []string{"The second phone arrived."},
		Run:     &store.AskRun{Argv: []string{"user", "device", "pair", "jo", "phone2", "--url", "https://mac.example.net"}}})
	// An owed member report shows its signed refusal in the card. This is
	// the last fixture write so the documented seqs above keep their values.
	pendingInvite := ask(crm.ID, store.Ask{Question: "Invite Rhea to the yard?", To: "jo",
		Context: []string{"Rhea works with the builders."},
		Run:     &store.AskRun{Argv: []string{"user invite rhea --email rhea@example.net"}}})
	_, err = st.ApproveAsk(ctx, crm.ID, pendingInvite, "jo", true, nil, 0)
	must(err)
	claimed, err := st.ClaimCarry(ctx, "doctest", time.Now())
	must(err)
	if claimed == nil || claimed.Ask != pendingInvite {
		t.Fatalf("the pending invite carry is %+v", claimed)
	}
	must(st.DeferTeammateCarry(ctx, crm.ID, pendingInvite, "doctest", "the edge refused this yard: mail limit reached (429)"))

	// That the yard is not a hosted one, so that Settings has the key to
	// show a device of the operator. It is false and not true, which would
	// make the yard another for the doc's other calls: a hosted yard sends
	// no daily snapshot, which the telemetry preview shows. Last again, for
	// the seqs above.
	must(st.SetSetting(ctx, store.HostedSetting, "false", "jo"))
	must(st.SetSetting(ctx, store.ShellCardsSetting, "false", "jo"))

	// A bead parked for jo: it stands in proof, past the first stage of the
	// flow it pins, which elders (jo alone) work, with nothing asked of jo
	// on it. Waiting serves it with the moves its flow gives, a finish and a
	// send back. Last again, for the seqs above.
	proofing, err := store.ParseFlow("draft -> proof on done\nproof -> published on done | draft on changes\npublished terminal\n")
	must(err)
	proofing.Name = "proofing"
	_, err = st.PutFlow(ctx, *proofing, "jo")
	must(err)
	_, err = st.AddRoute(ctx, store.Route{Stage: "proof", Group: "elders"}, "jo")
	must(err)
	_, err = st.CreateBead(ctx, store.NewBead{Title: "Publish the release notes", ID: "yd-notes", Depot: "yard", Stage: "proof",
		Metadata: map[string]any{"flow": "proofing"}}, "yardmaster")
	must(err)

	// The cards the guarded writes answer in the doc, each at turn 0. Last
	// again, for the seqs above.
	guarded := func(question string) uint64 {
		return ask(greet.ID, store.Ask{Question: question, To: "jo", Context: []string{"the newcomer arrives Monday."},
			Options: []store.AskOption{{Label: "Monday", Consequence: "the welcome is Monday"}, {Label: "Friday", Consequence: "the welcome waits for the week's end"}}})
	}
	apiGuarded["AnswerAskExpected"] = guarded("Welcome the newcomer on Monday?")
	apiGuarded["DeferAskExpected"] = guarded("A lunch for the newcomer?")
	apiGuarded["DeclineAskExpected"] = guarded("A desk by the window?")
	apiGuarded["GetCard"] = guarded("A plant for the newcomer's desk?")
	apiGuarded["ActCard"] = apiGuarded["GetCard"]
	// A dir depot with a directory flow, for the Line read beside the
	// store-flow depot above: its stage file and role stand in the
	// directory, and limbo has no route, so its warning shows. Last, for
	// the seqs above.
	notes := filepath.Join(t.TempDir(), "notes")
	must(os.MkdirAll(filepath.Join(notes, ".yardr", "flows", "default"), 0o755))
	must(os.MkdirAll(filepath.Join(notes, ".yardr", "roles"), 0o755))
	must(os.WriteFile(filepath.Join(notes, ".yardr", "flows", "default.flow"), []byte("inbox -> done | limbo | attic\nlimbo -> done\nattic -> done\ndone terminal\n"), 0o644))
	must(os.WriteFile(filepath.Join(notes, ".yardr", "flows", "default", "inbox.md"), []byte("Take it in.\n"), 0o644))
	must(os.WriteFile(filepath.Join(notes, ".yardr", "roles", "worker.md"), []byte("Work the inbox.\n"), 0o644))
	must(st.PutDepot(ctx, store.Depot{Name: "notes", Path: notes, Kind: store.DepotDir}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "workers", Runner: "herdr", Config: map[string]any{"kind": "claude", "prompt": "roles/worker.md"}, Limit: 2}, "jo"))
	_, err = st.AddRoute(ctx, store.Route{Stage: "inbox", Group: "workers"}, "jo")
	must(err)
	// A yard-written prompt beside it, for the digest the Line read
	// answers: limbo's keepers carry it, and attic keeps no route.
	keeperSum := sha256.Sum256([]byte("Keep the inbox.\n"))
	keeper := filepath.Join(home, "roles", "keepers."+hex.EncodeToString(keeperSum[:])+".md")
	must(os.MkdirAll(filepath.Dir(keeper), 0o755))
	must(os.WriteFile(keeper, []byte("Keep the inbox.\n"), 0o400))
	must(st.PutGroup(ctx, store.Group{Name: "keepers", Runner: "herdr", Config: map[string]any{"kind": "claude", "prompt": keeper}, Limit: 1}, "jo"))
	_, err = st.AddRoute(ctx, store.Route{Stage: "limbo", Group: "keepers"}, "jo")
	must(err)
	// The yard's description, so that Settings shows the key to a
	// device. Last, for the seqs above.
	must(st.SetSetting(ctx, store.YardDescriptionSetting, "The yard where the south team keeps its work.", "jo"))
	// The yardmaster's name, so that Settings shows that key to a device too.
	must(st.SetSetting(ctx, store.YardmasterSetting, "yardmaster", "jo"))
	// A thread held by its flap guard, for the stream's flap_held. Last
	// again, for the seqs above.
	must(st.LogDispatch(ctx, "", "flap_held", "yard", map[string]any{"hook": "gh", "event": "issues", "seq": 41, "made": 3}))
	// Two messages from a sender no user maps, held on a mapping card and let
	// in, so that the doc has an answered mapping ask whose pick released two
	// hook events (delivered), the first of which HookPayload reads. Last
	// again, for the seqs above.
	_, err = st.PutSource(ctx, "talk.yaml", apiTalkSource(), "jo")
	must(err)
	apiHold(t, st, "U111", "Can the shed land on Monday?")
	apiHold(t, st, "U111", "And the fence too?")
	letIn, letInAsk := apiMappingCard(t, st, "U111")
	must(st.AnswerAsk(ctx, letIn, letInAsk, apiPick(t, st, letIn, store.MappingLetIn), "", "jo", false, nil, 0))
	// A decided hook ask keeps run.files in UserAsks after it is put aside.
	decidedRun := ask(crm.ID, store.Ask{Question: "Use the bot's current table?", To: "jo",
		Context: []string{"The hook table is ready to review."},
		Run: &store.AskRun{Argv: []string{"hook", "add", "bot", "--source", "bot"},
			HookTable: &store.AskHookTable{Makes: []string{"event=message -> task:new"}}}})
	must(st.DeferAsk(ctx, crm.ID, decidedRun, "jo"))
	// An ask that takes several picks, answered with two, so that the queue,
	// the decided row and the bead have the fields that tell it. Last again,
	// for the seqs above.
	findings := ask(links.ID, store.Ask{Question: "Which of the findings get fixed in this change?", To: "jo",
		Context: []string{"the review found three."},
		Options: []store.AskOption{{Label: "The race in the queue", Consequence: "fixed here, with a test"},
			{Label: "The stale comment", Consequence: "left for its own change"}, {Label: "The slow test", Consequence: "fixed here"}},
		Several: true, Recommended: []int{1, 3}, Why: "both sit in the code this change touches"})
	answer(links.ID, store.Answer{Ask: findings, Picks: []int{3, 1}})
	// An ask with files, answered: a picture as context and a file on each
	// option, a picture and a text, so that the bead and the card have the refs
	// that tell them. Last again, for the seqs above.
	draft, err := st.PutBlob(ctx, []byte("the first draft\nof the paragraph"))
	must(err)
	looks := ask(links.ID, store.Ask{Question: "Which look should the page have?", To: "jo",
		Context: []string{"the page before the change is attached."},
		Files:   []store.BlobRef{{Hash: shed.Hash, Name: "before.png"}},
		Options: []store.AskOption{{Label: "Dark", Consequence: "it keeps the page's colours", File: &store.BlobRef{Hash: shed.Hash, Name: "dark.png"}},
			{Label: "Light", Consequence: "it matches the docs", File: &store.BlobRef{Hash: draft.Hash, Name: "light.txt"}}}})
	answer(links.ID, store.Answer{Ask: looks, Option: 1})
	// An ask the yard took the default of, so that the queue, the decided row
	// and the bead have the fields that tell it. The setting stays on: switching
	// it off drops the default of the ask the yard has not taken, which the
	// queue's open row then does not show. Last again, for the seqs above.
	must(st.SetSetting(ctx, store.AskDefaultsSetting, "on", "jo"))
	by := time.Now().Add(2 * time.Hour)
	ask(links.ID, store.Ask{Question: "Which name does the new flag take?", To: "jo",
		Context:    []string{"both read well and nothing depends on it."},
		Options:    []store.AskOption{{Label: "keep", Consequence: "as the other flags"}, {Label: "retain", Consequence: "as the docs"}},
		AskDefault: store.AskDefault{Default: []int{2}, By: &by}})
	// And one the yard has not taken yet, whose time is later than the pass:
	// the queue's open row says what it will take, and it waits for no one.
	byLater := by.Add(3 * time.Hour)
	ask(links.ID, store.Ask{Question: "Which name does the new tool take?", To: "jo",
		Context:    []string{"nothing depends on it either."},
		Options:    []store.AskOption{{Label: "keep", Consequence: "as the other tools"}, {Label: "retain", Consequence: "as the docs"}},
		AskDefault: store.AskDefault{Default: []int{1}, By: &byLater}})
	if pass, err := st.FireTimers(ctx, by.Add(time.Minute)); err != nil || pass.Fired != 1 {
		t.Fatalf("FireTimers took no default, or the later one: %+v, %v", pass, err)
	}
	// The waiting run ask carries an annotation, which its card keeps apart
	// from the asker's context. Last again, for the seqs above.
	must(st.AnnotateAsk(ctx, "yd-crm", apiRunAsk, []string{"north is a yard we work with."}, "signalman"))
	return st, d.Token
}

// apiTalkSource is a source that hears by identity, so that a message from a
// sender no user maps is held on a mapping card for the operator.
func apiTalkSource() string {
	return "name: talk\nbase: https://talk.example.com\ncredential: { env: TALK_TOKEN }\n" +
		"calls:\n  message: { kind: update, params: { text: {type: string} }, request: { method: POST, path: /send, body: { text: \"{text}\" } } }\n" +
		"hook:\n  verify: { scheme: secret, signature: { header: Talk-Secret } }\n  bodies: unique\n  normalize: [talk/normalize]\n  keys: [sender, channel]\n" +
		"hear:\n  field: sender\n  by: identity\n"
}

// apiHold holds one message of sender on the mapping card the source's hearing
// offers for them, as the receiver does for a stranger's delivery.
func apiHold(t *testing.T, st *store.Store, sender, text string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"sender": sender, "channel": "C1", "text": text})
	env := map[string]any{
		"source": "talk", "type": "message", "action": "create", "text": text,
		"fields": map[string]any{"sender": []any{sender}, "channel": []any{"C1"}},
	}
	if held, err := st.HoldIdentity(context.Background(), "talk", "talk", sender, "C1", env, body, nil); err != nil || !held {
		t.Fatalf("HoldIdentity for %s = %v, %v", sender, held, err)
	}
}

// apiMappingCard is the bead and the ask of the mapping card that stands for
// sender, in the operator's queue: open, or decided once it is answered.
func apiMappingCard(t *testing.T, st *store.Store, sender string) (bead string, ask uint64) {
	t.Helper()
	q, err := st.UserAsks(context.Background(), "jo", "jo")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range q.Open {
		if o.Identity != nil && o.Identity.Sender == sender {
			return o.Bead, o.Ask
		}
	}
	for _, d := range q.Decided {
		if d.Identity != nil && d.Identity.Sender == sender {
			return d.Bead, d.Ask
		}
	}
	t.Fatalf("no mapping card for %s: %+v", sender, q)
	return "", 0
}

// apiPick is the number of the option of the card's bead that is labelled label.
func apiPick(t *testing.T, st *store.Store, bead, label string) int {
	t.Helper()
	view, err := st.Bead(context.Background(), bead)
	if err != nil || len(view.Asks) != 1 {
		t.Fatalf("the card's bead = %+v, %v", view, err)
	}
	for i, o := range view.Asks[0].Options {
		if o.Label == label {
			return i + 1
		}
	}
	t.Fatalf("the card offers %v, want %s among them", view.Asks[0].Options, label)
	return 0
}

// apiPrimeFixtures adds what the Prime read answers only when it is made,
// so the other API examples keep their own crew, memories and sequence
// numbers: a crew member whose role stands under its own directory, the
// memories its prime lists (ids of the doc's own, so that it is the same on
// every run), and the rules files a depot's checkout carries.
func apiPrimeFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "crew", "dispatcher")
	must(os.MkdirAll(filepath.Join(dir, "roles"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "roles", "dispatcher.md"), []byte("# Dispatcher\n\nKeep the signals clear.\n"), 0o644))
	_, err := st.PutCrew(ctx, store.CrewMember{Name: "dispatcher", Runner: "herdr", Dir: dir,
		Config: map[string]any{"kind": "claude", "prompt": "roles/dispatcher.md"}}, "jo")
	must(err)
	memory := func(id, title, scope string, expires *time.Time) {
		t.Helper()
		meta := map[string]any{"scope": scope}
		if expires != nil {
			meta["expires_at"] = expires.UTC().Format(time.RFC3339)
		}
		_, err := st.CreateBead(ctx, store.NewBead{ID: id, Title: title, Type: store.TypeMemory, Stage: "memory",
			Labels: []string{"scope:" + scope}, Metadata: meta}, "jo")
		must(err)
	}
	memory("mem-lamps", "Lamps are lit at dusk", "all", nil)
	retire := time.Now().Add(7 * 24 * time.Hour)
	memory("mem-freeze", "The signal box is closed for the freeze", "crew:dispatcher", &retire)
	notes, err := st.GetDepot(ctx, "notes")
	must(err)
	must(os.WriteFile(filepath.Join(notes.Path, "AGENTS.md"), []byte("# Notes\n\nKeep the inbox empty.\n"), 0o644))
	must(os.WriteFile(filepath.Join(notes.Path, "CLAUDE.md"), []byte("@AGENTS.md\n"), 0o644))
}

// apiLineFixtures adds richer records only when the Line call is made, so
// the other API examples keep their own depots, routes and sequence numbers.
// apiBlockedByFixture holds one listed bead under another, after the
// earlier examples have read the yard, so OwnBeads shows a blocked row
// and the listings above show the yard's own beads unblocked.
func apiBlockedByFixture(t *testing.T, st *store.Store) {
	t.Helper()
	if err := st.AddDep(context.Background(), "yd-train", "yd-shed", store.DepBlocks, "", "", "jo"); err != nil {
		t.Fatal(err)
	}
}

// apiTrainFixture puts trains with wagons where the flows view draws a bead,
// after the examples before it have read the yard, so that each of its three
// lists has a wagon that names its train: on the yard depot's stage, off its
// line (a wagon that pins a flow of its own stands there) and with no depot,
// where its train has none either. Sam files them, so that jo's OwnBeads,
// read below, keeps its example; the examples before the flows view keep their
// beads and sequence numbers.
func apiTrainFixture(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	for _, nb := range []store.NewBead{
		{Title: "Autumn timetable", ID: "yd-timetable", Type: store.TypeTrain, Depot: "yard"},
		{Title: "Print the timetable", ID: "yd-print", Type: store.TypeWagon, Depot: "yard"},
		{Title: "Proof the timetable", ID: "yd-proof", Type: store.TypeWagon, Depot: "yard", Metadata: map[string]any{"flow": "default"}},
		{Title: "Night convoy", ID: "yd-convoy", Type: store.TypeTrain},
		{Title: "Light the lamps", ID: "yd-lamps", Type: store.TypeWagon},
	} {
		if _, err := st.CreateBead(ctx, nb, "sam"); err != nil {
			t.Fatal(err)
		}
	}
	for _, edge := range [][2]string{{"yd-timetable", "yd-print"}, {"yd-timetable", "yd-proof"}, {"yd-convoy", "yd-lamps"}} {
		if err := st.AddDep(ctx, edge[0], edge[1], store.DepParent, "", "", "sam"); err != nil {
			t.Fatal(err)
		}
	}
}

// apiCopyFixtures sets the yard for the CopyRepoFlows example whose request
// is number i. The first copies a git depot's own flow (apiLineFixtures made
// it). The second copies a directory depot's own flow and its release type's
// together. The third copies that depot again once its own pointer has been
// switched back, so that the unused copy that leaves is replaced, and the
// release type, which still has its pointer, is kept.
func apiCopyFixtures(t *testing.T, st *store.Store, i int) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if i == 1 {
		kit := filepath.Join(t.TempDir(), "kit")
		for name, text := range map[string]string{
			".yardr/flows/default.flow":          "plan -> build\nbuild -> done\ndone terminal\n",
			".yardr/flows/default/plan.md":       "Plan the work.\n",
			".yardr/flows/default/build.md":      "Build the work.\n",
			".yardr/flows/default/stray-note.md": "Of no stage of the flow.\n",
			".yardr/flows/type/release.flow":     "plan -> ship\nship -> done\ndone terminal\n",
			".yardr/flows/type/release/ship.md":  "Ship the release.\n",
			".yardr/flows/type/release/plan.md":  " \n",
		} {
			must(os.MkdirAll(filepath.Join(kit, filepath.Dir(name)), 0o755))
			must(os.WriteFile(filepath.Join(kit, name), []byte(text), 0o644))
		}
		must(st.PutDepot(ctx, store.Depot{Name: "kit", Kind: store.DepotDir, Path: kit}, "jo"))
		return
	}
	// What `yardr depot source kit flow depot` does.
	must(st.SetFlowPointer(ctx, "kit", "", "", "jo"))
}

// apiTakeFixture is the piece of work jo takes in the TakeBead example: a git
// depot whose stage work offers its moves on a card, worked by a manual group
// of jo alone, with the bead in it and the group's session running. The
// commit is made at a fixed time in git's hermetic environment, so no hook a
// session points git at changes its message, and its hash stands in the doc.
func apiTakeFixture(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	repo := filepath.Join(t.TempDir(), "web")
	must(os.MkdirAll(filepath.Join(repo, ".yardr", "flows", "default"), 0o755))
	must(os.WriteFile(filepath.Join(repo, ".yardr", "flows", "default.flow"), []byte("work -> review on done\nreview -> done\ndone terminal\n"), 0o644))
	must(os.WriteFile(filepath.Join(repo, ".yardr", "flows", "default", "work.md"), []byte("Work it on your own machine.\n\n## Ask\nkind: moves\nquestion: Where should this bead go next?\ncontext:\n- Take it with your agent, push its branch, then answer here.\n"), 0o644))
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"remote", "add", "origin", "git@forge.example:acme/web.git"},
		{"add", "-A"},
		{"-c", "user.name=jo", "-c", "user.email=jo@example.net", "commit", "-q", "-m", "the flow"},
	} {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(scripttest.GitEnv(), "GIT_AUTHOR_DATE=2026-12-05T18:00:00Z", "GIT_COMMITTER_DATE=2026-12-05T18:00:00Z")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	must(st.PutDepot(ctx, store.Depot{Name: "web", Path: repo, Base: "main"}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "byhand", Runner: "manual", Limit: 5, Members: []string{"jo"}}, "jo"))
	_, err := st.AddRoute(ctx, store.Route{Stage: "work", Group: "byhand"}, "jo")
	must(err)
	for _, b := range []store.NewBead{
		{Title: "Fix the footer link", ID: "yd-footer", Depot: "web", Stage: "work"},
		{Title: "Fix the header link", ID: "yd-header", Depot: "web", Stage: "work"},
	} {
		_, err := st.CreateBead(ctx, b, "jo")
		must(err)
		sess, err := st.Claim(ctx, b.ID, "byhand", "work", "yard")
		must(err)
		must(st.MarkRunning(ctx, sess.ID, map[string]any{"manual": true}))
	}
	// The header link jo took already, from a laptop: the second example
	// answers that take again.
	_, err = st.TakeBead(store.WithConnection(ctx, "laptop"), "yd-header", "jo")
	must(err)
}

// apiPagesFixture publishes one shared page from a closed source bead, and has
// the edge give it a host, so both Bead (page_from, notes[].ref) and Pages
// (shared, host) show every field.
func apiPagesFixture(t *testing.T, st *store.Store) string {
	t.Helper()
	ctx := context.Background()
	ref, err := st.PutBlob(ctx, []byte("<!doctype html><title>Weekly summary</title><h1>Weekly summary</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateBead(ctx, store.NewBead{
		ID: "yd-page-src", Title: "Weekly summary source", Type: "task", Depot: "yard", Priority: store.DefaultPriority, For: "jo",
	}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CloseBead(ctx, "yd-page-src", "done", store.Expect{}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	pub, err := st.PublishPage(ctx, store.NewPage{
		Title: "Weekly summary", For: "jo", FromBead: "yd-page-src", Note: "first draft",
		Files: []store.BlobFile{{Hash: ref.Hash, Name: "summary.html"}},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SharePage(ctx, pub.Bead.ID, true, "jo"); err != nil {
		t.Fatal(err)
	}
	host := "p-41.preview.example.net"
	if _, err := st.UpdatePreview(ctx, store.WatchApp(pub.Bead.ID), store.PreviewUpdate{Host: &host}); err != nil {
		t.Fatal(err)
	}
	return pub.Bead.ID
}

// apiOwnWorkFixtures files jo's requests for the RewordBead and WithdrawBead
// examples after the earlier examples have read the yard, so the listing
// counts stand before the last example withdraws all three requests.
func apiOwnWorkFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	file := func(id, title, body string) {
		_, err := st.CreateBead(ctx, store.NewBead{ID: id, Title: title, Body: body,
			Type: "task", Depot: "yard", Priority: store.DefaultPriority, For: "jo"}, "jo")
		must(err)
	}
	file("yd-plaque", "Polish the plaque", "The old figures, framed.")
	file("yd-lantern", "Light the lantern", "")
	file("yd-bench", "Fix the bench", "The slats are loose.")
	must(st.PutGroup(ctx, store.Group{Name: "joiners", Runner: "herdr", Limit: 5}, "jo"))
	held, err := st.GetBead(ctx, "yd-lantern")
	must(err)
	_, err = st.Claim(ctx, held.ID, "joiners", held.Stage, "yard")
	must(err)
}

// apiProvidersFixtures is the source that Providers names the provider of
// each group and crew member by and the maker of each word of, and that
// ProviderStatus then tells the limits of: one that answers for two kinds, as
// a limits file of the operator's does. Its command is never run.
func apiProvidersFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	if _, err := st.PutSource(context.Background(), "aiquokka.yaml", "name: aiquokka\nlimits:\n  command: [aiquokka-limits, \"{provider}\", --json]\n  kinds: { claude: claude, kimi: moonshot }\n", "jo"); err != nil {
		t.Fatal(err)
	}
}

// apiProviderStatusFixtures is what ProviderStatus has to say in the yard of
// the doc, told as the daemon and a session's harness tell it: an answer of
// one provider told twice and another that failed, a group that may start
// nothing, and a kind whose sign-in was lost beside one that was led back.
// It reads no machine: the source's command is never run.
func apiProviderStatusFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	told := func(provider, plan, unknown string, windows ...map[string]any) {
		t.Helper()
		if windows == nil {
			windows = []map[string]any{}
		}
		must(st.LogDispatch(ctx, "", "limits_read", "yard", map[string]any{
			"source": "aiquokka", "provider": provider, "login": "ambient", "plan": plan, "windows": windows, "unknown": unknown}))
	}
	told("claude", "Max", "", map[string]any{"label": "5h", "used_percent": 41, "resets_at": "2026-10-08T12:00:00Z"})
	told("claude", "Max", "",
		map[string]any{"label": "5h", "used_percent": 46, "target_percent": 38, "resets_at": "2026-10-08T12:00:00Z"},
		map[string]any{"label": "weekly", "model": "Fable", "used": 38, "limit": 100, "resets_at": "2026-10-12T00:00:00Z"})
	told("moonshot", "", "source aiquokka: limits command aiquokka-limits moonshot --json: exit status 1; its stderr ended: not logged in")
	must(st.PutGroup(ctx, store.Group{Name: "reviewers", Runner: "herdr", Config: map[string]any{"kind": "codex"}, Limit: 2}, "jo"))
	_, err := st.SetGroup(ctx, "reviewers", store.GroupEdit{Limit: new(int)}, "jo")
	must(err)
	// A group Providers turned off remembers the limit it had.
	must(st.PutGroup(ctx, store.Group{Name: "grok-workers", Runner: "herdr", Config: map[string]any{"kind": "grok"}, Limit: 3}, "jo"))
	_, err = providerStep(ctx, st, "grok", "off", "jo", false)
	must(err)
	harness := func(kind, step string) {
		t.Helper()
		must(st.LogDispatch(ctx, "", "login_led", "yard", map[string]any{"kind": kind, "step": step, "crew": "signalman"}))
	}
	must(st.LogDispatch(ctx, "", "session_harness_error", "yard", map[string]any{"kind": "grok", "reason": store.ReasonNotLoggedIn, "crew": "signalman"}))
	harness("grok", "logged_in")
	must(st.LogDispatch(ctx, "", "session_harness_error", "yard", map[string]any{"kind": "codex", "reason": store.ReasonNotLoggedIn, "group": "reviewers"}))
}

// apiSourceStatusFixtures is what SourceStatus has to say beside the sources
// the yard of the doc declares already, which have no credential set up: one
// that is, with a check call that its service last answered. Nothing is sent:
// the answer is the one `yardr source check` would have logged.
func apiSourceStatusFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := st.PutSource(ctx, "desk.yaml", "name: desk\nbase: https://desk.example.com/api\n"+
		"credential: { env: DESK_TOKEN, header: \"Authorization: Bearer {credential}\" }\n"+
		"check: ping\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n", "jo")
	must(err)
	env := filepath.Join(t.TempDir(), "desk.env")
	must(os.WriteFile(env, []byte("DESK_TOKEN=tok-not-to-be-seen\n"), 0o600))
	_, err = st.SetSource(ctx, "desk", store.SourceEnvFile, env, "jo")
	must(err)
	must(st.SourceChecked(ctx, "desk", "ping", 200, 41*time.Millisecond, "", "jo"))
}

func apiLineFixtures(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	groups, err := st.Groups(ctx)
	must(err)
	var keeper string
	for _, g := range groups {
		if g.Name == "keepers" {
			keeper, _ = g.Config["prompt"].(string)
			break
		}
	}
	if keeper == "" {
		t.Fatal("Line fixture has no yard-written prompt")
	}
	home := filepath.Dir(filepath.Dir(keeper))
	linegit := filepath.Join(t.TempDir(), "linegit")
	linegitFiles := map[string]string{
		".yardr/flows/default.flow":     "draft -> review on done | draft on changes max 2 then parked | ask on question\nreview -> done\nask -> done\nparked terminal\ndone terminal\n",
		".yardr/flows/default/draft.md": "Prepare the draft.\n",
		".yardr/roles/builder.md":       "Build from the repository.\n",
	}
	for name, content := range linegitFiles {
		path := filepath.Join(linegit, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(path), 0o755))
		must(os.WriteFile(path, []byte(content), 0o644))
	}
	// A missing role directory under home makes the failed fallback stable
	// across hosts, without relying on a permission error.
	must(os.MkdirAll(filepath.Join(home, "roles", "missing.md"), 0o755))
	if out, err := exec.Command("git", "-C", linegit, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init linegit: %v\n%s", err, out)
	}
	for _, args := range [][]string{
		{"config", "user.name", "API fixture"},
		{"config", "user.email", "api-fixture@example.net"},
		{"symbolic-ref", "HEAD", "refs/heads/main"},
		{"add", "-A"},
		{"commit", "-q", "-m", "API fixture"},
	} {
		cmd := exec.Command("git", append([]string{"-C", linegit}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s linegit: %v\n%s", args[0], err, out)
		}
	}
	must(st.PutDepot(ctx, store.Depot{Name: "linegit", Path: linegit, Kind: store.DepotGit, Base: "main"}, "jo"))
	_, err = st.AllowPeer(ctx, "north", store.PeerAllow{Send: []string{store.PeerMail, store.PeerBead}, Receive: []string{store.PeerMail, store.PeerAsk}, Expose: []string{"jo"}}, "jo")
	must(err)
	must(st.PutGroup(ctx, store.Group{Name: "line-builder", Runner: "herdr", Limit: 2,
		Config: map[string]any{"kind": "claude", "prompt": "roles/builder.md"}}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "line-missing", Runner: "herdr", Limit: 1,
		Config: map[string]any{"kind": "claude", "prompt": "roles/missing.md"}}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "line-script", Runner: "exec", Limit: 1,
		Config: map[string]any{"cmd": "scripts/fallback --fast"}}, "jo"))
	must(st.PutGroup(ctx, store.Group{Name: "line-peer", Runner: store.PeerRunner, Limit: 1,
		Config: map[string]any{store.GroupPeer: "north"}}, "jo"))
	lineDepot := "linegit"
	_, err = st.AddRoute(ctx, store.Route{Stage: "draft", Depot: &lineDepot, Group: "line-builder", When: "Weekly<80",
		Else: []store.RouteGroup{{Name: "line-missing", When: "5h<90"}}}, "jo")
	must(err)
	task := "task"
	eyes := "eyes"
	priority := 1
	originator := store.OriginatorAny
	_, err = st.AddRoute(ctx, store.Route{Stage: "draft", Depot: &lineDepot, Type: &task, Label: &eyes,
		BeadPriority: &priority, Originator: &originator, Group: "line-builder"}, "jo")
	must(err)
	_, err = st.AddRoute(ctx, store.Route{Stage: "review", Depot: &lineDepot, Group: "line-script", When: "machine.load<80"}, "jo")
	must(err)
	_, err = st.AddRoute(ctx, store.Route{Stage: "ask", Depot: &lineDepot, Group: "line-peer"}, "jo")
	must(err)
	_, err = st.AddRoute(ctx, store.Route{Stage: "parked", Depot: &lineDepot, Group: "line-missing"}, "jo")
	must(err)
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "prompt-reader", Runner: "herdr", Config: map[string]any{"kind": "claude", "prompt": keeper}}, "jo")
	must(err)
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "prompt-missing", Runner: "herdr", Config: map[string]any{"kind": "claude", "prompt": filepath.Join(home, "roles", "crew-missing.md")}}, "jo")
	must(err)
	// The stage files of the yard's store flow default: one saved twice, so
	// that its Line says the text the second save replaced, and one whose
	// ## Ask section is broken, so that it says so.
	for _, f := range [][2]string{
		{"shipped", "Ship it.\n"},
		{"new", "Build it.\n\n## Ask\nkind: choice\nquestion: Accept it?\ncontext:\n- Why.\ndone: Go.\nbacklog: No.\n"},
		{"shipped", "Ship it, and say so.\n"},
	} {
		_, err = st.PutStageFile(ctx, "default", f[0], f[1], "", "jo", true)
		must(err)
	}
	// A store flow in front of a file of the notes directory, for the Line's
	// differs_from_repo: the directory has a flow for bugs, and the yard points
	// bugs at a flow of the same stages whose stage file reads otherwise.
	notes, err := st.GetDepot(ctx, "notes")
	must(err)
	for name, text := range map[string]string{
		".yardr/flows/type/bug.flow":      "triage -> fixed\nfixed terminal\n",
		".yardr/flows/type/bug/triage.md": "Find the cause.\n",
	} {
		path := filepath.Join(notes.Path, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(path), 0o755))
		must(os.WriteFile(path, []byte(text), 0o644))
	}
	bugs, err := store.ParseFlow("triage -> fixed\nfixed terminal\n")
	must(err)
	bugs.Name = "bugs"
	_, err = st.PutFlow(ctx, *bugs, "jo")
	must(err)
	must(st.SetFlowPointer(ctx, "notes", "bug", "bugs", "jo"))
	_, err = st.PutStageFile(ctx, "bugs", "triage", "Find the cause, and write it down.\n", "", "jo", true)
	must(err)
}

// apiHookSource is the declaration of a source of the doc's yard whose
// hook the yard registers itself, asking for the project's id in the
// clear on the hook card.
func apiHookSource() string {
	return "name: bot\nbase: https://bot.example.com/api\n" +
		"credential: { env: BOT_TOKEN, header: \"Authorization: Bearer {credential}\" }\n" +
		"calls:\n  setwebhook: { kind: update, params: { url: {type: string, max: 2048}, secret_token: {type: string, max: 256}, project: {type: string, pattern: \"^[0-9]+$\", max: 20} }, request: { method: POST, path: /setWebhook, body: { url: \"{url}\", secret_token: \"{secret_token}\", project: \"{project}\" } } }\n" +
		"hook:\n  verify: { scheme: secret, signature: { header: X-Test-Secret } }\n  bodies: unique\n  normalize: [bot/normalize]\n  keys: [chat]\n  register: { call: setwebhook, url: url, secret: secret_token, ask: [project] }\n"
}

// apiTakeBack is the ask TakeBackAsk takes back in the doc, by seq, as the
// fixture last made it.
var apiTakeBack uint64

// apiGuarded is the ask each guarded write answers in the doc, by seq, as
// the fixture last made it.
var apiGuarded = map[string]uint64{}

// apiDelivery is the hook delivery DeliveryFiles reads in the doc, by seq,
// as the fixture last made it.
var apiDelivery uint64

// apiRunAsk is the run ask ApproveAsk approves in the doc, by seq, as the
// fixture last made it.
var apiRunAsk uint64

// apiPairAsk is the device pair ask ApproveAsk approves in the doc, by
// seq, as the fixture last made it: its answer alone carries a pairing.
var apiPairAsk uint64

// apiCloseAsk is the device pair ask runAPI approves unrecorded before
// DevicePairCloseSelf, so that call has a pairing of jo's to end.
var apiCloseAsk uint64

// apiSecretAsks are the seven secret asks GiveSecret answers in the doc, by
// seq, as the fixture last made them: two for a source's credential, one
// for a user's own address in a source, one for a waiting login's input,
// one for a crew member's credential, one for a user's own credential in a
// source, and one for a harness key.
var apiSecretAsks [7]uint64

// apiLoginCodeAsk is the code card LoginCode reads in the doc, by seq.
var apiLoginCodeAsk uint64

// apiNotifySource is the declaration of a source of the doc's yard that
// tells people: <NAME>_USER is a user's own address in it.
func apiNotifySource(name string) string {
	up := strings.ToUpper(name)
	return "name: " + name + "\nbase: https://" + name + ".example.com/api\n" +
		"credential: { env: " + up + "_TOKEN }\n" +
		"calls:\n  message:\n    kind: update\n    params: { user: { type: string }, text: { type: string } }\n" +
		"    request: { method: POST, path: /messages, body: { token: \"{credential}\", user: \"{user}\", message: \"{text}\" } }\n" +
		"notify: { call: message, address: { param: user, env: " + up + "_USER }, text: text }\n"
}

// apiSource is the declaration of a source of the doc's yard, with the
// names its credential has; update is "" for none.
func apiSource(name, env, update string) string {
	credential, put := "env: "+env, ""
	if update != "" {
		credential += ", update_env: " + update
		put = "  put: { kind: update, request: { method: POST, path: /it } }\n"
	}
	return "name: " + name + "\nbase: https://" + name + ".example.com/api\n" +
		"credential: { " + credential + ", header: \"Authorization: Bearer {credential}\" }\n" +
		"calls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n" + put
}

// overNetwork is an HTTP client for the yard of st as jo's device has one:
// the same requests as overSocket's, sent under /user/ to the handler of
// the yard's listener with the device's token.
func overNetwork(t *testing.T, st *store.Store, token string) *http.Client {
	t.Helper()
	mux := http.NewServeMux()
	u := NewUserServer(st, func(context.Context) string { return "south" }, nil)
	// The doc's keys, so what RegisterChannelKey answers reads the same
	// on every run: the identity is the voucher vector's (seed 1 to 32),
	// and the channel key's private half is the 32 bytes 33 to 64.
	dir := t.TempDir()
	identity, channel := make([]byte, 32), make([]byte, 32)
	for i := range identity {
		identity[i], channel[i] = byte(1+i), byte(33+i)
	}
	for name, raw := range map[string][]byte{"peer.key": identity, "channel.key": channel} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(base64.StdEncoding.EncodeToString(raw)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	u.SetIdentityKeyFile(filepath.Join(dir, "peer.key"))
	u.SetChannelKeyFile(filepath.Join(dir, "channel.key"))
	mux.Handle(UserPath, u.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &http.Client{Transport: asDevice{srv.URL, token}}
}

// asDevice sends a request for the socket to the listener at base instead.
type asDevice struct{ base, token string }

func (d asDevice) RoundTrip(r *http.Request) (*http.Response, error) {
	u, err := url.Parse(d.base + strings.TrimSuffix(UserPath, "/") + r.URL.RequestURI())
	if err != nil {
		return nil, err
	}
	out := r.Clone(r.Context())
	out.URL, out.Host = u, ""
	out.Header.Set("Authorization", "Bearer "+d.token)
	return http.DefaultTransport.RoundTrip(out)
}

// overSocket is an HTTP client for the yard at sock, as a program that is
// not yardr has one: no rpc.Client, and no revision.
func overSocket(sock string) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
}

// post makes one call with the body as given and returns the reply as the
// server wrote it.
func post(t *testing.T, hc *http.Client, method, body string) []byte {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://yard/call/"+method, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(ClientHeader, "footplate/0.1")
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, body, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%s %s: status %s, type %q", method, body, resp.Status, resp.Header.Get("Content-Type"))
	}
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// apiRun is what the yard answered: each call's requests with their
// replies, the events of the stream, and the refused requests.
type apiRun struct {
	// letIn is the mapping card the fixture let in, by its handle, with the hook
	// events its pick released; held is the card runAPI holds a message on before
	// IdentityHeldPayloads reads it, by its handle and its ask. Their handles are
	// minted, so the doc shows fixed ones (exampleCards).
	letIn    string
	pageID   string
	released []uint64
	held     string
	heldAsk  uint64
	// route is the route the doc's first PutRoute adds, by the id it was given,
	// which the next two requests set and remove; the doc shows exampleRoute.
	route string

	requests map[string][]string
	replies  map[string][]any // the result of each request, parsed
	more     map[string][]any // what each reply says beside it as more, nil for nothing
	events   []any            // parsed, in the stream's order
	refused  []string         // the reply to each of apiErrors
}

// networkRefusal is the refusal the listener answers for a request of
// method: the socket-only calls are no method at all to a device, the
// operator's included. ok is false where the network replays the call as
// the doc shows it, every approval among them.
func networkRefusal(method string) (want string, ok bool) {
	if socketOnly[method] {
		return "no such method " + method, true
	}
	return "", false
}

// socketRefusal is networkRefusal's other half: the refusal the socket
// answers for a call a device's token alone makes (listenerOnly), which
// is no method there.
func socketRefusal(method string) (want string, ok bool) {
	if listenerOnly[method] {
		return "no such method " + method, true
	}
	return "", false
}

// runAPI makes every call of apiCalls against a fresh apiYard, in order,
// then reads the stream from its beginning: through the socket, or with
// network through the listener's handler as jo's device.
func runAPI(t *testing.T, network bool) *apiRun {
	t.Helper()
	// Pin what Providers reads from the host so the doc and contract tests
	// answer the same on any machine, showing installed and uninstalled
	// kinds as well as fetchable and non-fetchable ones.
	oldModels, oldLister := providersModels, providersHasModelLister
	oldInstalled := providerInstalled
	oldGOOS, oldGOARCH := providerGOOS, providerGOARCH
	t.Cleanup(func() {
		providersModels, providersHasModelLister = oldModels, oldLister
		providerInstalled = oldInstalled
		providerGOOS, providerGOARCH = oldGOOS, oldGOARCH
	})
	providersHasModelLister = func(kind string) bool { return kind == "claude" }
	providersModels = func(h store.Harness, ctx context.Context) ([]string, error) {
		if h.Kind == "claude" {
			return []string{"opus", "sonnet"}, nil
		}
		return nil, nil
	}
	providerInstalled = func(kind string) bool { return kind == "claude" }
	providerGOOS, providerGOARCH = "darwin", "arm64"
	var hc *http.Client
	var st *store.Store
	if network {
		var token string
		st, token = apiStore(t)
		hc = overNetwork(t, st, token)
	} else {
		var sock string
		sock, st = apiYardStore(t)
		hc = overSocket(sock)
	}
	run := &apiRun{requests: map[string][]string{}, replies: map[string][]any{}, more: map[string][]any{}}
	var letInAsk uint64
	run.letIn, letInAsk = apiMappingCard(t, st, "U111")
	if q, err := st.UserAsks(context.Background(), "jo", "jo"); err != nil {
		t.Fatal(err)
	} else {
		for _, d := range q.Decided {
			if d.Bead == run.letIn && d.Ask == letInAsk {
				run.released = d.Delivered
			}
		}
	}
	calls := append(slices.Clone(apiCalls), apiOperatorCalls...)
	for _, c := range calls {
		for i, body := range c.requests {
			if c.method == "Line" && i == 0 {
				apiLineFixtures(t, st)
			}
			if c.method == "Prime" && i == 0 {
				apiPrimeFixtures(t, st)
			}
			if c.method == "Providers" && i == 0 {
				apiProvidersFixtures(t, st)
			}
			if c.method == "ProviderStatus" && i == 0 {
				apiProviderStatusFixtures(t, st)
			}
			if c.method == "SourceStatus" && i == 0 {
				apiSourceStatusFixtures(t, st)
			}
			if c.method == "Groups" && i == 0 {
				apiGroupsFixtures(t, st)
			}
			if c.method == "Limits" && i == 0 {
				apiLimitsFixtures(t, st)
			}
			if c.method == "Flows" && i == 0 {
				apiTrainFixture(t, st)
			}
			if c.method == "OwnBeads" && i == 0 {
				apiBlockedByFixture(t, st)
			}
			if c.method == "RewordBead" && i == 0 {
				apiOwnWorkFixtures(t, st)
			}
			if c.method == "TakeBead" && i == 0 {
				apiTakeFixture(t, st)
			}
			if c.method == "CopyRepoFlows" && i > 0 {
				apiCopyFixtures(t, st, i)
			}
			if c.method == "IdentityHeldPayloads" {
				// A message held on a card still open: the card the reader sees.
				apiHold(t, st, "U222", "Is the shed still free on Monday?")
				run.held, run.heldAsk = apiMappingCard(t, st, "U222")
			}
			if c.method == "DevicePairCloseSelf" {
				// The pairing it ends is opened by approving its own ask
				// here, unrecorded: the recorded approvals run after
				// these calls, and a pairing is opened by one alone.
				post(t, hc, "ApproveAsk", fmt.Sprintf(`{"bead":"yd-crm","ask":%d,"actor":"jo","weighed":true}`, apiCloseAsk))
			}
			if c.method == "Bead" && i == 4 {
				run.pageID = apiPagesFixture(t, st)
			}
			if c.method == "GiveSecret" {
				body = fmt.Sprintf(body, apiSecretAsks[i])
			} else if c.method == "LoginCode" {
				body = fmt.Sprintf(body, apiLoginCodeAsk)
			} else if c.method == "ApproveAsk" {
				seq := apiRunAsk
				if i == 1 {
					seq = apiPairAsk
				}
				body = fmt.Sprintf(body, seq)
			} else if c.method == "TakeBackAsk" {
				body = fmt.Sprintf(body, apiTakeBack)
			} else if c.method == "MoveBead" {
				// The revision of the parked bead's Waiting row, read above.
				revisions, _ := at(run.replies["Waiting"][0], "[].revision")
				body = fmt.Sprintf(body, revisions[0])
			} else if seq, ok := apiGuarded[c.method]; ok {
				body = fmt.Sprintf(body, seq)
			} else if c.method == "DeliveryFiles" {
				body = fmt.Sprintf(body, apiDelivery)
			} else if c.method == "Bead" && i == 3 {
				body = fmt.Sprintf(body, run.letIn)
			} else if c.method == "Bead" && i == 4 {
				body = fmt.Sprintf(body, run.pageID)
			} else if c.method == "IdentityHeldPayloads" {
				body = fmt.Sprintf(body, run.held, run.heldAsk)
			} else if c.method == "HookPayload" {
				body = fmt.Sprintf(body, run.released[0])
			} else if c.method == "PutRoute" && i > 0 {
				// The route the first request added.
				ids, _ := at(run.replies["PutRoute"][0], "is.id")
				run.route = ids[0].(string)
				body = fmt.Sprintf(body, run.route)
			} else if c.method == "React" || c.method == "ReplyMail" || c.method == "MailExchange" {
				// The first mail of the inbox read above.
				seqs, _ := at(run.replies["UserInbox"][0], "mail[].seq")
				body = fmt.Sprintf(body, mustInt(t, seqs[0]))
			} else if strings.Contains(body, "%d") {
				// An acknowledgement goes through the newest of what was read.
				from := map[string]string{"AckUserInbox": "UserInbox", "AckUserMail": "UserInbox", "AckUserNotifications": "UserNotifications"}[c.method]
				last, _ := at(run.replies[from][0], "last")
				body = fmt.Sprintf(body, mustInt(t, last[0]))
			}
			refusal := socketRefusal
			if network {
				refusal = networkRefusal
			}
			if want, ok := refusal(c.method); ok {
				raw := post(t, hc, c.method, body)
				reply, ok := parse(t, raw).(object)
				if !ok {
					t.Fatalf("%s %s: the reply is no object: %s", c.method, body, raw)
				}
				got, _ := at(reply, "error.message")
				if len(got) != 1 || got[0] != want {
					t.Fatalf("%s %s: refused %s, want %q", c.method, body, raw, want)
				}
				continue
			}
			var reply object
			raw := post(t, hc, c.method, body)
			reply, ok := parse(t, raw).(object)
			if !ok {
				t.Fatalf("%s %s: the reply is no object: %s", c.method, body, raw)
			}
			if e, ok := reply.get("error"); ok {
				t.Fatalf("%s %s: refused: %v", c.method, body, e)
			}
			result, _ := reply.get("result")
			more, _ := reply.get("more")
			run.requests[c.method] = append(run.requests[c.method], body)
			run.replies[c.method] = append(run.replies[c.method], result)
			run.more[c.method] = append(run.more[c.method], more)
			if c.method == "ApproveAsk" && i == 1 {
				// The pairing the doc's approval opened ends here, so the
				// pairing calls below open theirs on a yard with none
				// open. On the listener the ending is the socket's alone,
				// as those calls are, and is refused there unread.
				post(t, hc, "DevicePairClose", `{"actor":"jo"}`)
			}
		}
	}
	for _, e := range apiErrors {
		run.refused = append(run.refused, strings.TrimSpace(string(post(t, hc, e.method, e.request))))
	}

	// Add crew receipts after the calls, so their examples keep their seqs.
	fixtureCtx := context.Background()
	if err := st.AddSubscription(fixtureCtx, "signalman", store.Subscription{Source: "telegram", Scope: store.ScopeAll}, "jo"); err != nil {
		t.Fatal(err)
	}
	seq, _, err := st.RecordHook(fixtureCtx, "telegram", map[string]any{"source": "telegram", "type": "message", "text": "status?"}, []byte(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.MarkNotifiedFor(fixtureCtx, "signalman", "", seq); err != nil {
		t.Fatal(err)
	}
	if err := st.AckInbox(fixtureCtx, "signalman", seq); err != nil {
		t.Fatal(err)
	}
	// The stream, from the beginning: everything above is in it, and it
	// stays open, so it is read up to the newest event and no further.
	head := mustInt(t, parse(t, post(t, hc, "Head", `{}`)).(object)[0].val)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://yard/events?after=0", nil)
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("GET /events: status %s, type %q", resp.Status, resp.Header.Get("Content-Type"))
	}
	// A device's stream leaves out the mail of others: which seqs are not
	// on it is read from the log itself, through the same shaping the
	// listener applies.
	dropped := map[int64]bool{}
	if network {
		u := NewUserServer(st, func(context.Context) string { return "south" }, nil)
		c := &Caller{User: "jo", SaidBy: apiDevice, device: true}
		evs, err := st.EventsSince(context.Background(), 0, int(head)+1)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range evs {
			if _, keep := u.deviceEvent(context.Background(), c, e); !keep {
				dropped[int64(e.Seq)] = true
			}
		}
	}
	sc := bufio.NewScanner(resp.Body)
	for want := int64(1); want <= head; {
		if dropped[want] {
			want++
			continue
		}
		if !sc.Scan() {
			break
		}
		e := parse(t, sc.Bytes())
		seq, _ := at(e, "seq")
		if len(seq) != 1 || mustInt(t, seq[0]) != want {
			t.Fatalf("the stream after 0: line %d is %s, want the event of seq %d: one event a line, in order, none left out", want, sc.Bytes(), want)
		}
		run.events = append(run.events, e)
		want++
	}
	if want := head - int64(len(dropped)); int64(len(run.events)) != want {
		t.Fatalf("the stream ended after %d of %d events: %v", len(run.events), want, sc.Err())
	}

	// A blob, by the name PutBlob answered.
	resp, err = hc.Get("http://yard/blobs/" + apiPNGHash)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	png, _ := io.ReadAll(resp.Body)
	if want, _ := base64.StdEncoding.DecodeString(apiPNG); resp.StatusCode != http.StatusOK ||
		resp.Header.Get("Content-Type") != "image/png" || !bytes.Equal(png, want) {
		t.Fatalf("GET /blobs/%s: status %s, type %q, %d bytes", apiPNGHash, resp.Status, resp.Header.Get("Content-Type"), len(png))
	}
	return run
}

// The calls a program that is not yardr may rely on are those of Calls and
// of OperatorCalls and no other, each served on the socket with as many
// arguments as it has names, and each in the doc's table with those
// names: Calls under "The calls", OperatorCalls under "For the operator
// alone".
func TestCallsAreTheDocs(t *testing.T) {
	t.Run("Calls", func(t *testing.T) { callsAreTheDocs(t, "Calls", Calls, apiCalls) })
	t.Run("OperatorCalls", func(t *testing.T) { callsAreTheDocs(t, "OperatorCalls", OperatorCalls, apiOperatorCalls) })
	// What the listener serves every device is Calls, as it was before
	// there was a second list, and a device of the operator the calls of
	// OperatorCalls but the socket's own besides; those it answers as no
	// method at all, and the socket answers so the one call of Calls a
	// device's token alone makes (listenerOnly): a call is added to either
	// on purpose, here too.
	if len(Calls) != wantCalls || len(OperatorCalls) != wantOperatorCalls || len(listenerOnly) != wantListenerOnly {
		t.Errorf("Calls has %d calls, OperatorCalls %d and listenerOnly %d, want %d, %d and %d", len(Calls), len(OperatorCalls), len(listenerOnly), wantCalls, wantOperatorCalls, wantListenerOnly)
	}
	for name := range listenerOnly {
		if _, ok := Calls[name]; !ok {
			t.Errorf("%s is listener-only and not in Calls", name)
		}
	}
	for name := range OperatorCalls {
		if _, both := Calls[name]; both {
			t.Errorf("%s is in Calls and in OperatorCalls: a call is served to every device or to the operator's", name)
		}
	}
}

func callsAreTheDocs(t *testing.T, list string, Calls map[string][]string, apiCalls []apiCall) {
	api := reflect.TypeOf((*store.API)(nil)).Elem()
	served := newAPI(nil, StreamWriteTimeout).methods
	listener := NewUserServer(nil, nil, nil).api.methods
	documented := map[string]bool{}
	for _, c := range apiCalls {
		documented[c.method] = true
		names, ok := Calls[c.method]
		if !ok {
			t.Errorf("%s is in the doc and not in %s: it cannot be called by name", c.method, list)
			continue
		}
		var args []string
		for _, a := range c.args {
			args = append(args, a.path)
		}
		if !slices.Equal(args, names) {
			t.Errorf("%s: the doc names its arguments %v, %s %v", c.method, args, list, names)
		}
		var numIn int
		if s, ok := served[c.method]; ok {
			// As the socket serves it, less the context: Mail's takes the
			// on line the store's method does not, and Arrivals and Flows
			// are served on the socket but computed over the store API,
			// not in it.
			numIn = s.fn.Type().NumIn() - 1
		} else if m, ok := api.MethodByName(c.method); ok {
			numIn = m.Type.NumIn() - 1 // less the context
		} else if s, ok := listener[c.method]; ok && listenerOnly[c.method] {
			numIn = s.fn.Type().NumIn() - 1
		} else {
			t.Errorf("%s is no method of store.API", c.method)
			continue
		}
		if numIn != len(names) {
			t.Errorf("%s takes %d arguments and %s names %d", c.method, numIn, list, len(names))
		}
	}
	for name := range Calls {
		if !documented[name] {
			t.Errorf("%s is in %s and not in the doc: a call by name is a promise, and docs/api.md is where it is made", name, list)
		}
	}
}

// The doc's "TLS is yours, and the client's rule" section names every call
// the listener holds to the in-the-clear rule, which is every call of
// OperatorCalls but the socket-only calls: UserServer.call holds each of
// the rest through inTheClear, and answers them as no method at all
// before any such rule. The section is hand-written prose, held here by
// presence alone: a future operator call the section does not name fails,
// so the section is updated with the call. A call named only to contrast
// it is still named.
func TestTLSSectionNamesHeldCalls(t *testing.T) {
	const file = "../../docs/api.md"
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(body), "\n")
	const heading = "### TLS is yours, and the client's rule"
	start := -1
	for i, line := range lines {
		if line == heading {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("%s has no %q heading: the section is gone", file, heading)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		// The section ends at the next heading of its own level or above.
		if strings.HasPrefix(lines[i], "### ") || strings.HasPrefix(lines[i], "## ") || strings.HasPrefix(lines[i], "# ") {
			end = i
			break
		}
	}
	section := strings.Join(lines[start:end], "\n")
	var names []string
	for name := range OperatorCalls {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if !strings.Contains(section, "`"+name+"`") {
			t.Errorf("%s is held to the in-the-clear rule and not named in the doc's %q section: name it there", name, heading)
		}
	}
}

// Every call of the doc, made through the socket with the JSON the doc
// shows, answers every field the doc promises, with its type; and so does
// every event of the doc, read from the stream: on the socket, and under
// /user/ on the yard's listener for a device, which is the same page over
// TCP. The two halves differ where the door matters: the socket's own
// four calls are no method at all to a device, and are checked on the
// socket half alone. Every approval is made on both, the doc's run ask,
// a trust card and code cards among them: a device
// approves a strong card as the socket does.
func TestAPIContract(t *testing.T) {
	t.Run("socket", func(t *testing.T) { checkContract(t, runAPI(t, false), false) })
	t.Run("network", func(t *testing.T) { checkContract(t, runAPI(t, true), true) })
	t.Run("socket refuses a second device-pairing open", func(t *testing.T) {
		hc := overSocket(apiYard(t))
		first, ok := parse(t, post(t, hc, "DevicePairOpen", `{"user":"jo","name":"review-first","actor":"jo"}`)).(object)
		if !ok {
			t.Fatal("DevicePairOpen: the reply is no object")
		}
		codes, _ := at(first, "result.code")
		if len(codes) != 1 {
			t.Fatalf("DevicePairOpen: no code in the reply: %v", first)
		}
		code, ok := codes[0].(string)
		if !ok || code == "" {
			t.Fatalf("DevicePairOpen code = %v, want a code", codes[0])
		}

		second, ok := parse(t, post(t, hc, "DevicePairOpen", `{"user":"jo","name":"review-second","actor":"jo"}`)).(object)
		if !ok {
			t.Fatal("second DevicePairOpen: the reply is no object")
		}
		messages, _ := at(second, "error.message")
		if len(messages) != 1 {
			t.Fatalf("second DevicePairOpen = %v, want the store's refusal", second)
		}
		message, ok := messages[0].(string)
		if !ok || !strings.Contains(message, "a pairing is open already") || strings.Contains(message, code) {
			t.Errorf("second DevicePairOpen error = %q, want the store's refusal without the open code", message)
		}
	})
}

func checkContract(t *testing.T, run *apiRun, network bool) {
	for _, c := range append(slices.Clone(apiCalls), apiOperatorCalls...) {
		if network && socketOnly[c.method] || !network && listenerOnly[c.method] {
			// Every request was refused as no method at all
			// (networkRefusal, socketRefusal), so no reply stands to check.
			if len(run.replies[c.method]) != 0 {
				t.Errorf("%s answers where it is no method", c.method)
			}
			continue
		}
		checkFields(t, c.method, c.fields, run.replies[c.method])
		if len(c.fields) == 0 {
			for i, r := range run.replies[c.method] {
				if r != nil {
					t.Errorf("%s %s answers %v, and the doc says nothing", c.method, run.requests[c.method][i], r)
				}
			}
		}
	}
	for _, ev := range apiEvents {
		got := eventsOf(run, ev)
		if network && ev.socketOnly {
			if len(got) != 0 {
				t.Errorf("%s: a device was sent a crew receipt", ev.title)
			}
			continue
		}
		if len(got) == 0 {
			t.Errorf("%s: no such event in the stream", ev.title)
			continue
		}
		checkFields(t, ev.title, ev.fields, got)
	}
}

func eventsOf(run *apiRun, ev apiEvent) []any {
	var out []any
	for _, tree := range run.events {
		var e store.Event
		if json.Unmarshal([]byte(render(tree, "")), &e) == nil && ev.is(e) {
			out = append(out, tree)
		}
	}
	return out
}

// An argument left out is the zero value of its type, as in every JSON
// yardr reads; yardr's own array of arguments is served as before; and an
// object is no way to call a method the doc does not name.
func TestCallByName(t *testing.T) {
	hc := overSocket(apiYard(t))
	for _, c := range []struct{ method, body, want string }{
		{"UserInbox", `{"name":"jo"}`, `"unread":2`},
		{"UserInbox", `["jo", 0]`, `"unread":2`},
		// The array of a yardr from before the call had its last argument.
		{"UserInbox", `["jo"]`, `"unread":2`},
		{"Mail", `["yardmaster", "as before", "jo"]`, `{}`},
		{"Mail", `["yardmaster"]`, `"message":"mail must be 1..4096 bytes"`},
		// The on line is one line, and a short one: a break in it becomes a
		// space, and one over 200 bytes is dropped while its mail goes. The
		// array of a client from before it, above, left it out: no line.
		{"Mail", `{"to":"yardmaster","text":"on a line","actor":"jo","on":"Line · footplate\ndefault"}`, `{}`},
		{"Mail", `{"to":"yardmaster","text":"on the bound","actor":"jo","on":"` + strings.Repeat("y", 200) + `"}`, `{}`},
		{"Mail", `{"to":"yardmaster","text":"on too long","actor":"jo","on":"` + strings.Repeat("x", 201) + `"}`, `{}`},
		// It stands in a mark of the yard's own, which it cannot close to open
		// another: a parenthesis becomes a bracket.
		{"Mail", `{"to":"yardmaster","text":"on closes","actor":"jo","on":"Line (x) (as ada"}`, `{}`},
		{"Conversation", `{"a":"jo","b":"yardmaster"}`, `"text":"as before","read":false}`},
		{"Conversation", `{"a":"jo","b":"yardmaster"}`, `"text":"on a line","read":false,"on":"Line · footplate default"}`},
		{"Conversation", `{"a":"jo","b":"yardmaster"}`, `"text":"on the bound","read":false,"on":"` + strings.Repeat("y", 200) + `"}`},
		{"Conversation", `{"a":"jo","b":"yardmaster"}`, `"text":"on too long","read":false}`},
		{"Conversation", `{"a":"jo","b":"yardmaster"}`, `"text":"on closes","read":false,"on":"Line [x] [as ada"}`},
		{"Sessions", `[]`, `"message":"want 1 arguments, got 0"`},
		{"UserInbox", ` {"name":"jo","limit":1} `, `"unread":2`},
		{"UserInbox", `{"name":"jo","limit":"ten"}`, `{"error":{"code":"error","message":"argument \"limit\": json: cannot unmarshal string into Go value of type int"}}`},
		{"UserInbox", `{"name":"jo","most":1,"all":true}`, `{"error":{"code":"error","message":"argument \"all\": UserInbox has none of that name (it takes name, limit, actor)"}}`},
		{"Users", `{"name":"jo"}`, `{"error":{"code":"error","message":"argument \"name\": Users has none of that name (it takes none)"}}`},
		{"Sessions", `{"all":true}`, `{"error":{"code":"error","message":"arguments: Sessions takes them as a JSON array: only the calls docs/api.md names take them by name"}}`},
		{"Sessions", `[true]`, `{"result":`},
		{"SessionScreen", `{"session":"yardmaster"}`, `"screen":"\u001b[1mYardr yardmaster\u001b[0m\n❯ "`},
		{"InterruptSession", `{"session":"yardmaster"}`, `"sent":true`},
		{"InterruptSession", `["yardmaster"]`, `"sent":true`},
		{"Line", `{"depot":"yard"}`, `"source":"store"`},
		{"Prime", `{"crew":"yardmaster"}`, `"memories":[]`},
		// An argument a later build added is one a client of before leaves
		// out, by position as by name: weighed is then false, which a
		// routine card takes, and a weighty one refuses with its words.
		{"ApproveAsk", fmt.Sprintf(`["yd-crm", %d, "jo"]`, apiRunAsk), `"message":"ask ` + strconv.FormatUint(apiRunAsk, 10) + ` is weighty (trust): approve it where its weight is shown; a client sends \"weighed\": true once its person has passed its gate"`},
		{"ApproveAsk", fmt.Sprintf(`{"bead":"yd-crm","ask":%d,"actor":"jo"}`, apiRunAsk), `is weighty (trust): approve it where its weight is shown`},
		{"ApproveAsk", fmt.Sprintf(`{"bead":"yd-crm","ask":%d,"actor":"jo","values":{"project":"48291"}}`, apiRunAsk), `takes no values: its card asks for none`},
		{"ApproveAsk", fmt.Sprintf(`{"bead":"yd-crm","ask":%d,"actor":"jo","weighed":"yes"}`, apiRunAsk), `argument \"weighed\": json: cannot unmarshal string into Go value of type bool`},
	} {
		if got := string(post(t, hc, c.method, c.body)); !strings.Contains(got, c.want) {
			t.Errorf("%s %s = %s, want %s", c.method, c.body, got, c.want)
		}
	}
	// A list added to the end of a call the doc does not name is one a
	// daemon from before leaves out: Claim's via. The call is made (and
	// refused for the bead, which is nobody's to claim), not counted short.
	for _, body := range []string{`["no-bead", "g", "new", "yard"]`, `["no-bead", "g", "new", "yard", [{"route":"r"}]]`} {
		if got := string(post(t, hc, "Claim", body)); strings.Contains(got, "arguments") || !strings.Contains(got, `"error"`) {
			t.Errorf("Claim %s = %s, want the claim refused for the bead, not for its arguments", body, got)
		}
	}
	if got := string(post(t, hc, "Claim", `["no-bead", "g", "new"]`)); !strings.Contains(got, "want 5 arguments, got 3") {
		t.Errorf("Claim with three arguments = %s, want it counted short", got)
	}
}

// docs/api.md shows each call with its arguments, its request, the reply
// and the promised fields, and each event likewise. Those sections are made
// from apiCalls and apiEvents and from what the yard of this test answered,
// and stand between the marker lines `<!-- <name>: ... -->` and
// `<!-- /<name> -->`. This fails when one is not what the test says;
// YARDR_UPDATE_GOLDEN=1 writes them again instead.
func TestAPIDoc(t *testing.T) {
	const file = "../../docs/api.md"
	// Start from a non-Mac platform, an empty home and no installed
	// harnesses so this test catches a regression even on a Mac that has
	// harnesses on PATH.
	oldInstalled := providerInstalled
	oldGOOS, oldGOARCH := providerGOOS, providerGOARCH
	t.Cleanup(func() {
		providerInstalled = oldInstalled
		providerGOOS, providerGOARCH = oldGOOS, oldGOARCH
	})
	providerInstalled = func(string) bool { return false }
	providerGOOS, providerGOARCH = "linux", "amd64"
	t.Setenv("HOME", t.TempDir())
	run := runAPI(t, false)
	// A call the socket does not serve is shown as a device makes it.
	device := runAPI(t, true)
	for name := range listenerOnly {
		run.requests[name], run.replies[name], run.more[name] = device.requests[name], device.replies[name], device.more[name]
	}
	sections := map[string][]string{"calls": callsDoc(run, apiCalls), "local": callsDoc(run, apiOperatorCalls), "events": eventsDoc(run), "errors": errorsDoc(run)}
	for name, lines := range sections {
		sections[name] = docLines(lines)
	}
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// The doc's registration voucher is the one the yard signs, for a
	// router or an app that builds against the page: the key whose seed
	// is the 32 bytes 1, 2, ... 32 and the statement the page names.
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(1 + i)
	}
	vectorKey := ed25519.NewKeyFromSeed(seed)
	vector, err := yardkey.SignVoucher(vectorKey, yardkey.Voucher{User: "sam", Device: "phone", Yard: "south", Expires: time.Unix(1794082500, 0)})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{store.Public(vectorKey), vector} {
		if !strings.Contains(string(body), want) {
			t.Errorf("%s does not hold %s, the registration voucher vector the yard signs", file, want)
		}
	}
	lines := strings.Split(string(body), "\n")
	var out []string
	found := map[string]bool{}
	stale := false
	for i := 0; i < len(lines); i++ {
		out = append(out, lines[i])
		name, _, ok := strings.Cut(strings.TrimPrefix(lines[i], "<!-- "), ":")
		want := sections[name]
		if !ok || want == nil || !strings.HasPrefix(lines[i], "<!-- ") {
			continue
		}
		found[name] = true
		end := i + 1
		for end < len(lines) && lines[end] != "<!-- /"+name+" -->" {
			end++
		}
		if end == len(lines) {
			t.Fatalf("%s: no `<!-- /%s -->` after line %d", file, name, i+1)
		}
		if got := lines[i+1 : end]; !slices.Equal(got, want) {
			stale = true
			if os.Getenv("YARDR_UPDATE_GOLDEN") == "" {
				t.Errorf("%s: the section %q is not what the yard answers; write it again with\n"+
					"  YARDR_UPDATE_GOLDEN=1 go test ./internal/rpc -run TestAPIDoc\ngot:\n%s\nwant:\n%s",
					file, name, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
		out = append(out, want...)
		i = end - 1
	}
	for name := range sections {
		if !found[name] {
			t.Errorf("%s has no `<!-- %s: ... -->` marker: the section is gone", file, name)
		}
	}
	if stale && os.Getenv("YARDR_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, []byte(strings.Join(out, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// docLines are the lines a section stands as in the file: its elements, each
// cut where it holds a line break. A generator's element may hold one (a
// `says` of two paragraphs), and the file is read by its lines, so a section
// compared with it element by element would never equal what the update run
// wrote of it.
func docLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	return strings.Split(strings.Join(lines, "\n"), "\n")
}

// A section whose element holds a line break is the lines the file holds
// when it is written: one element "a\n\nb" is the lines "a", "" and "b", and
// what the update run writes of it reads back as the lines it was compared
// with.
func TestDocLines(t *testing.T) {
	for _, c := range []struct {
		name      string
		section   []string
		wantLines []string
	}{
		{"a line to an element", []string{"a", "b"}, []string{"a", "b"}},
		{"an element with a blank line in it", []string{"a\n\nb"}, []string{"a", "", "b"}},
		{"an element of two lines among others", []string{"x", "a\nb", "y"}, []string{"x", "a", "b", "y"}},
		{"an element that ends in a break", []string{"a\n", "b"}, []string{"a", "", "b"}},
		{"a blank line after a table", []string{"| `a` | text | |", ""}, []string{"| `a` | text | |", ""}},
		{"a fenced block as fenced makes it", fenced("json", "{\n  \"a\": 1\n}"), []string{"```json", "{", "  \"a\": 1", "}", "```", ""}},
		{"nothing", nil, nil},
		{"no element", []string{}, []string{}},
	} {
		got := docLines(c.section)
		if !slices.Equal(got, c.wantLines) || (got == nil) != (c.wantLines == nil) {
			t.Errorf("%s: docLines(%q) = %q, want %q", c.name, c.section, got, c.wantLines)
		}
		// The file holds the section joined by its line breaks and is read
		// by splitting on them: the lines come back as they went.
		if len(got) > 0 {
			if back := strings.Split(strings.Join(got, "\n"), "\n"); !slices.Equal(back, got) {
				t.Errorf("%s: written and read again, %q is %q", c.name, got, back)
			}
		}
	}
}

func fieldTable(head string, fields []field) []string {
	rows := []string{"| " + head + " | type | |", "|---|---|---|"}
	for _, f := range fields {
		path, typ := f.path, f.typ
		if path == "" {
			path = "(the result)"
		}
		if opt, ok := strings.CutSuffix(typ, "?"); ok {
			typ = opt + ", may be absent"
		}
		rows = append(rows, fmt.Sprintf("| `%s` | %s | %s |", path, typ, f.says))
	}
	return append(rows, "")
}

func fenced(lang string, text ...string) []string {
	out := []string{"```" + lang}
	for _, s := range text {
		out = append(out, strings.Split(s, "\n")...)
	}
	return append(out, "```", "")
}

// exampleHome stands for the yard's home in the doc, which is a temporary
// directory when the test runs: the file a secret was written to is under
// it, and the doc is the same on every run.
const exampleHome = "/home/jo/.yardr"

var homeSources = regexp.MustCompile(`/[^" ]*/(sources|users|crew|harness)/`)

// homeHookSecret stands a hook card's secret file under the example home:
// the card names the hook's file by its path, which is under the yard's
// temporary home when the test runs. It matches the secret file alone,
// never a public hook URL, which holds a hook's name and no .secret.
var homeHookSecret = regexp.MustCompile(`/[^" ]*/hooks/([^" ]*\.secret)`)

// exampleKey stands for the start of a peer's key in the doc, where a run
// ask's sentence names its peer by it: the key of the test's peer is made
// anew on every run.
const exampleKey = "key 6lHks9_z…"

var keyStart = regexp.MustCompile(`key [A-Za-z0-9_-]{8}…`)

// exampleBead stands for the minted bead of UninviteTeammate's reply in the
// doc: a handle is random on every run.
const exampleBead = "yd-uninvite"

// exampleInviteBead stands for the minted bead of InviteTeammate's filing
// in the doc.
const exampleInviteBead = "yd-invite"

// exampleCards stand for the minted handles of the two mapping cards of the
// doc, the one let in and the one still held, in everything the doc shows.
var exampleCards = []string{"yd-letin", "yd-held"}

// exampleFiledBeads stand for the minted handles of FileBead's replies in
// the doc, in order: a handle is random on every run.
var exampleFiledBeads = []string{"yd-allotment", "yd-noticeboard"}

// filedDocBead is the reply as the doc shows it: the minted handle reads
// as the fixed one.
func filedDocBead(reply object, handle string) object {
	out := make(object, len(reply))
	for i, m := range reply {
		if m.key == "result" {
			if res, ok := m.val.(object); ok {
				fixed := make(object, len(res))
				for j, f := range res {
					if f.key == "id" {
						f.val = handle
					}
					fixed[j] = f
				}
				m.val = fixed
			}
		}
		out[i] = m
	}
	return out
}

// uninviteDocBead is the reply of a filing call (UninviteTeammate,
// InviteTeammate) as the doc shows it: the minted bead reads as handle.
func uninviteDocBead(reply object, handle string) object {
	out := make(object, len(reply))
	for i, m := range reply {
		if m.key == "result" {
			if res, ok := m.val.(object); ok {
				fixed := make(object, len(res))
				for j, f := range res {
					if f.key == "bead" {
						f.val = handle
					}
					fixed[j] = f
				}
				m.val = fixed
			}
		}
		out[i] = m
	}
	return out
}

// exampleDay stands for the consent and sending days in the telemetry
// examples: each is the day the test ran, and the doc is the same on
// every run. since and sending_day read the example's day, and
// eligible_from the day after it, as a grant counts from tomorrow on.
const exampleDay = "2026-10-08"

var (
	// A date alone, never a time: the asks' since stays the example
	// time, which carries one.
	telemetrySince        = regexp.MustCompile(`"since": "[0-9]{4}-[0-9]{2}-[0-9]{2}"`)
	telemetrySendingDay   = regexp.MustCompile(`"sending_day": "[0-9]{4}-[0-9]{2}-[0-9]{2}"`)
	telemetryEligibleFrom = regexp.MustCompile(`"eligible_from": "[0-9]{4}-[0-9]{2}-[0-9]{2}"`)
	telemetryOS           = regexp.MustCompile(`"os": "(?:darwin|linux|windows|other)"`)
)

// examplePairCode stands for a pairing's code in the doc, in its own field
// and in the QR string that holds it: a code is random on every run. It is
// the code the hand-written pairing section shows a device asking with, so
// the doc reads as one yard's.
const examplePairCode = "K7QM-2XPD"

var (
	// A code as shown, never an error's code: those read `{"code":"..."}`.
	pairCode = regexp.MustCompile(`"code": "[A-Z0-9]{4}-[A-Z0-9]{4}"`)
	// The code in a QR string, between its address and its yard.
	pairQRCode = regexp.MustCompile(`#[A-Z0-9]{4}-[A-Z0-9]{4}#`)
	// The code at a QR string's end, where no yard or key follows it.
	pairQREnd = regexp.MustCompile(`#[A-Z0-9]{4}-[A-Z0-9]{4}"`)
	// The expiry a pairing approval's recorded sentence names.
	pairingUntil = regexp.MustCompile(`good until [0-9]{2}:[0-9]{2}:[0-9]{2}`)
	// The end a limit writes into an option's consequence, a date of the run.
	limitEnd = regexp.MustCompile(`until [A-Z][a-z]{2} [0-9]{1,2} [A-Z][a-z]{2} [0-9]{2}:[0-9]{2}\)`)
)

// exampleRevision stands for a bead's revision in the doc: a revision is
// minted from the clock, and the doc is the same on every run.
const exampleRevision = "01KJ8W3C5T0E9XRQ2NAM4PBD7F"

var beadRevision = regexp.MustCompile(`"revision": "[0-9A-Z]{26}"`)

// beadRevisionCompact is a revision in a request as sent, without a space.
var beadRevisionCompact = regexp.MustCompile(`"revision":"[0-9A-Z]{26}"`)

// exampleUUIDs stand for the batch's event uuids in the doc, in order:
// each is derived from the sending day, so the doc is the same on every
// run. The example's batch holds three events, a daily and two crew days.
var exampleUUIDs = []string{
	"0e3c8b2a-1432-4a51-9f39-1bc7a1b1d001",
	"451d5fc1-4a12-4c20-9d7b-1f9df88ca004",
	"f481958d-ea90-4a3c-8ed7-0a1ff35af004",
}

var batchUUID = regexp.MustCompile(`"uuid": "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"`)

// exampleRouteIDs stand for a Line reply's route ids in the doc, in
// order: AddRoute mints each id, so the page would differ on every run
// without them. A reply with more leaves its further ids standing, so
// the doc test fails on them instead of printing a minted one.
var exampleRouteIDs = []string{"r-line-1", "r-line-2", "r-line-3", "r-line-4", "r-line-5", "r-line-6", "r-line-7", "r-line-8"}

// exampleRoute stands for the id of the route the doc's PutRoute adds, sets and
// removes, which the yard mints: no Routes reply holds it, so it names none of
// theirs.
const exampleRoute = "r-put-1"

// exampleRoutesIDs stand for a Routes reply's route ids, as exampleRouteIDs
// do for a Line's: one for each route of the yard of the doc, in order, and a
// reply with more leaves the further ids standing for the doc test to fail on.
var exampleRoutesIDs = func() []string {
	ids := make([]string, 24)
	for i := range ids {
		ids[i] = fmt.Sprintf("r-%d", i+1)
	}
	return ids
}()

var lineRouteID = regexp.MustCompile(`"id": "[a-z0-9]+"`)
var lineRepoSource = regexp.MustCompile(`"source": "repo@[0-9a-f]+"`)
var lineRepoCommit = regexp.MustCompile(`"commit": "[0-9a-f]{40}"`)
var lineHomeRolePath = regexp.MustCompile(`(/[^/" ]+)+/roles/([^/" ]+)`)

// lineHomeStagePath is a store flow's stage file under the yard's home, in a
// path of its own or in the warning that names it.
var lineHomeStagePath = regexp.MustCompile(`(/[^/" ]+)+/flows/([^/" ]+/[^/" ]+\.md)`)

var (
	// A Line reply names two paths of the test's own making: the dir
	// depot's directory and the yard-written prompt under its home.
	lineDirectory = regexp.MustCompile(`"directory": "[^"]*/notes"`)
)

// scrubLinePaths stands the example paths for those two in one rendered
// Line reply, as scrubRouteIDs stands its route ids.
func scrubLinePaths(s string) string {
	s = lineDirectory.ReplaceAllString(s, `"directory": "/home/jo/notes"`)
	s = lineHomeRolePath.ReplaceAllString(s, exampleHome+"/roles/$2")
	s = lineHomeStagePath.ReplaceAllString(s, exampleHome+"/flows/$2")
	s = lineRepoSource.ReplaceAllString(s, `"source": "repo@abcdef0"`)
	return lineRepoCommit.ReplaceAllString(s, `"commit": "0123456789abcdef0123456789abcdef01234567"`)
}

// primeRulePath is a rules file of the notes depot in a Prime reply, which
// stands under the test's own temporary directory.
var primeRulePath = regexp.MustCompile(`"path": "[^"]*/notes/([A-Z]+\.md)"`)

func scrubRouteIDs(ids []string, s string) string {
	i := 0
	return lineRouteID.ReplaceAllStringFunc(s, func(match string) string {
		if i >= len(ids) {
			return match
		}
		out := `"id": "` + ids[i] + `"`
		i++
		return out
	})
}

// scrubUUIDs stands exampleUUIDs for the batch uuids of one rendered
// reply, in order. A longer batch leaves its further uuids standing, so
// the doc test fails on them instead of printing the day's uuids.
func scrubUUIDs(s string) string {
	i := 0
	return batchUUID.ReplaceAllStringFunc(s, func(match string) string {
		if i >= len(exampleUUIDs) {
			return match
		}
		out := `"uuid": "` + exampleUUIDs[i] + `"`
		i++
		return out
	})
}

func callsDoc(run *apiRun, calls []apiCall) []string {
	cards := strings.NewReplacer(run.letIn, exampleCards[0], run.held, exampleCards[1], run.pageID, "yd-report")
	out := []string{""}
	for _, c := range calls {
		out = append(out, "### `"+c.method+"`", "", c.says, "")
		if len(c.args) > 0 {
			out = append(out, fieldTable("argument", c.args)...)
		}
		for i, body := range run.requests[c.method] {
			body = beadRevision.ReplaceAllString(body, `"revision": "`+exampleRevision+`"`)
			body = beadRevisionCompact.ReplaceAllString(body, `"revision":"`+exampleRevision+`"`)
			reply := object{}
			if r := run.replies[c.method][i]; r != nil {
				reply = object{{"result", prune(r, "", c.fields)}}
			}
			if c.method == "UninviteTeammate" {
				reply = uninviteDocBead(reply, exampleBead)
			}
			if c.method == "InviteTeammate" {
				reply = uninviteDocBead(reply, exampleInviteBead)
			}
			if c.method == "FileBead" && i < len(exampleFiledBeads) {
				reply = filedDocBead(reply, exampleFiledBeads[i])
			}
			if more := run.more[c.method][i]; more != nil {
				reply = append(reply, member{"more", more})
			}
			shown := render(reply, "")
			body, shown = cards.Replace(body), cards.Replace(shown)
			shown = homeSources.ReplaceAllString(shown, exampleHome+"/$1/")
			shown = homeHookSecret.ReplaceAllString(shown, exampleHome+"/hooks/$1")
			shown = keyStart.ReplaceAllString(shown, exampleKey)
			shown = telemetrySince.ReplaceAllString(shown, `"since": "`+exampleDay+`"`)
			shown = telemetrySendingDay.ReplaceAllString(shown, `"sending_day": "`+exampleDay+`"`)
			shown = telemetryEligibleFrom.ReplaceAllString(shown, `"eligible_from": "2026-10-09"`)
			shown = telemetryOS.ReplaceAllString(shown, `"os": "darwin"`)
			shown = pairCode.ReplaceAllString(shown, `"code": "`+examplePairCode+`"`)
			shown = pairQRCode.ReplaceAllString(shown, `#`+examplePairCode+`#`)
			shown = pairQREnd.ReplaceAllString(shown, `#`+examplePairCode+`"`)
			shown = pairingUntil.ReplaceAllString(shown, "good until 09:30:00")
			shown = limitEnd.ReplaceAllString(shown, "until Thu 8 Oct 09:30)")
			shown = beadRevision.ReplaceAllString(shown, `"revision": "`+exampleRevision+`"`)
			shown = scrubUUIDs(shown)
			if c.method == "Line" {
				shown = scrubLinePaths(scrubRouteIDs(exampleRouteIDs, shown))
			}
			if c.method == "Groups" {
				shown = scrubLinePaths(shown)
			}
			if c.method == "Routes" {
				shown = scrubRouteIDs(exampleRoutesIDs, shown)
			}
			if c.method == "PutPrompt" {
				shown = scrubLinePaths(shown)
			}
			if c.method == "PutRoute" {
				body, shown = strings.ReplaceAll(body, run.route, exampleRoute), strings.ReplaceAll(shown, run.route, exampleRoute)
			}
			if c.method == "PutStageFile" {
				shown = lineHomeStagePath.ReplaceAllString(shown, exampleHome+"/flows/$2")
			}
			if c.method == "CopyRepoFlows" {
				shown = lineRepoSource.ReplaceAllString(shown, `"source": "repo@abcdef0"`)
			}
			if c.method == "Prime" {
				shown = primeRulePath.ReplaceAllString(shown, `"path": "/home/jo/notes/$1"`)
			}
			out = append(out, fenced("", "POST /call/"+c.method, body, "", shown)...)
		}
		if len(c.fields) > 0 {
			out = append(out, fieldTable("field of the result", c.fields)...)
		}
		if c.after != "" {
			// One line a paragraph, as the page has them.
			for _, para := range strings.Split(c.after, "\n\n") {
				out = append(out, para, "")
			}
		}
	}
	return out
}

func eventsDoc(run *apiRun) []string {
	out := []string{""}
	for _, ev := range apiEvents {
		out = append(out, "### "+ev.title, "", ev.says, "")
		if got := eventsOf(run, ev); len(got) > 0 {
			out = append(out, fenced("json", render(prune(got[0], "", ev.fields), ""))...)
		}
		out = append(out, fieldTable("field", ev.fields)...)
	}
	return out
}

func errorsDoc(run *apiRun) []string {
	out := []string{""}
	for i, e := range apiErrors {
		out = append(out, e.says, "")
		out = append(out, fenced("", "POST /call/"+e.method, e.request, "", run.refused[i])...)
	}
	return out
}

// What follows reads JSON keeping the order of an object's members, so a
// reply is shown as the server wrote it.

type member struct {
	key string
	val any
}

// object is a JSON object; an array is []any, a number json.Number.
type object []member

func (o object) get(key string) (any, bool) {
	for _, m := range o {
		if m.key == key {
			return m.val, true
		}
	}
	return nil, false
}

func parse(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		t.Fatalf("no JSON: %v: %s", err, raw)
	}
	return v
}

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		o := object{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			val, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			o = append(o, member{key.(string), val})
		}
		_, err := dec.Token()
		return o, err
	case json.Delim('['):
		a := []any{}
		for dec.More() {
			val, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			a = append(a, val)
		}
		_, err := dec.Token()
		return a, err
	}
	return tok, nil
}

// render is v as indented JSON.
func render(v any, indent string) string {
	switch v := v.(type) {
	case object:
		if len(v) == 0 {
			return "{}"
		}
		var parts []string
		for _, m := range v {
			key, _ := json.Marshal(m.key)
			parts = append(parts, indent+"  "+string(key)+": "+render(m.val, indent+"  "))
		}
		return "{\n" + strings.Join(parts, ",\n") + "\n" + indent + "}"
	case []any:
		if len(v) == 0 {
			return "[]"
		}
		scalars := true
		var parts []string
		for _, e := range v {
			switch e.(type) {
			case object, []any:
				scalars = false
			}
			parts = append(parts, render(e, indent+"  "))
		}
		if scalars {
			return "[" + strings.Join(parts, ", ") + "]"
		}
		return "[\n" + indent + "  " + strings.Join(parts, ",\n"+indent+"  ") + "\n" + indent + "]"
	case json.Number:
		return v.String()
	}
	out, _ := json.Marshal(v)
	return string(out)
}

// exampleTime stands for every time in the doc: a time is when the test
// ran, and the doc is the same on every run.
const exampleTime = "2026-10-08T09:30:00Z"

// prune is v with the promised fields only: what a client must not read is
// not shown. prefix is where v is, as a field's path says it.
func prune(v any, prefix string, fields []field) any {
	promised := func(path string) (exact bool, typ string, deeper bool) {
		for _, f := range fields {
			if f.path == path {
				exact, typ = true, f.typ
			}
			if strings.HasPrefix(f.path, path+".") || strings.HasPrefix(f.path, path+"[]") || strings.HasPrefix(f.path, path+"{}") {
				deeper = true
			}
		}
		return
	}
	// An object whose keys are data: each value is where the fields of
	// prefix{} say.
	values := false
	for _, f := range fields {
		values = values || strings.HasPrefix(f.path, prefix+"{}")
	}
	switch v := v.(type) {
	case object:
		out := object{}
		for _, m := range v {
			path := m.key
			if values {
				path = prefix + "{}"
			} else if prefix != "" {
				path = prefix + "." + m.key
			}
			exact, typ, deeper := promised(path)
			switch {
			case deeper:
				out = append(out, member{m.key, prune(m.val, path, fields)})
			case exact && strings.HasPrefix(typ, "time"):
				out = append(out, member{m.key, exampleTime})
			case exact:
				out = append(out, m)
			}
		}
		return out
	case []any:
		out := []any{}
		for _, e := range v {
			out = append(out, prune(e, prefix+"[]", fields))
		}
		return out
	}
	return v
}

// at are the values at path in v, and how many places that should have one
// have none (an object without the key).
func at(v any, path string) (vals []any, missing int) {
	if path == "" {
		return []any{v}, 0
	}
	if rest, ok := strings.CutPrefix(path, "[]"); ok {
		a, isArray := v.([]any)
		if !isArray {
			return nil, 1
		}
		for _, e := range a {
			got, m := at(e, strings.TrimPrefix(rest, "."))
			vals, missing = append(vals, got...), missing+m
		}
		return vals, missing
	}
	if rest, ok := strings.CutPrefix(path, "{}"); ok {
		o, isObject := v.(object)
		if !isObject {
			return nil, 1
		}
		for _, m := range o {
			got, n := at(m.val, strings.TrimPrefix(rest, "."))
			vals, missing = append(vals, got...), missing+n
		}
		return vals, missing
	}
	key, rest := path, ""
	if i := strings.IndexAny(path, ".[{"); i >= 0 {
		key, rest = path[:i], strings.TrimPrefix(path[i:], ".")
	}
	o, _ := v.(object)
	val, ok := o.get(key)
	if !ok {
		return nil, 1
	}
	return at(val, rest)
}

func mustInt(t *testing.T, v any) int64 {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("%v is no number", v)
	}
	i, err := n.Int64()
	if err != nil {
		t.Fatal(err)
	}
	return i
}

// checkFields fails for every promised field that the answers do not have
// with its type. A field that may be absent must still be in one of them:
// the yard of the test is made so that each has something to say. One
// inside a field that may be absent is looked for where that field is.
func checkFields(t *testing.T, what string, fields []field, answers []any) {
	t.Helper()
	optional := func(path string) bool {
		for _, f := range fields {
			if strings.HasSuffix(f.typ, "?") && (strings.HasPrefix(path, f.path+".") || strings.HasPrefix(path, f.path+"[]") || strings.HasPrefix(path, f.path+"{}")) {
				return true
			}
		}
		return false
	}
	for _, f := range fields {
		typ, may := strings.CutSuffix(f.typ, "?")
		var vals []any
		missing := 0
		for _, a := range answers {
			got, m := at(a, f.path)
			vals, missing = append(vals, got...), missing+m
		}
		if len(vals) == 0 {
			t.Errorf("%s: the field %q the doc promises is in no answer", what, f.path)
			continue
		}
		if missing > 0 && !may && !optional(f.path) {
			t.Errorf("%s: the field %q is absent in %d places, and the doc does not say it may be", what, f.path, missing)
		}
		for _, v := range vals {
			if !isType(v, typ) {
				t.Errorf("%s: the field %q is %s, and the doc says %s", what, f.path, render(v, ""), typ)
			}
		}
	}
}

func isType(v any, typ string) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "time":
		s, ok := v.(string)
		_, err := time.Parse(time.RFC3339Nano, s)
		return ok && err == nil
	case "number":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		_, err := n.Int64()
		return err == nil
	case "bool":
		_, ok := v.(bool)
		return ok
	case "object":
		_, ok := v.(object)
		return ok
	case "object or null":
		if v == nil {
			return true
		}
		_, ok := v.(object)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "array of string":
		a, ok := v.([]any)
		for _, e := range a {
			if _, isString := e.(string); !isString {
				return false
			}
		}
		return ok
	case "array of number":
		a, ok := v.([]any)
		for _, e := range a {
			if !isType(e, "number") {
				return false
			}
		}
		return ok
	}
	return false
}
