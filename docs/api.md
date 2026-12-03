# The socket API: for a program that is not yardr

Every yardr command talks to the yard's server over a unix socket, and so
can a program that is not yardr: a chat window of its own, say, or a window
that shows a person's decisions. This page is what such a program may rely
on: the calls a chat client needs, the calls a decisions client needs, the
files of a kept hook delivery, their JSON, and the events they follow. It
is what [`yardr chat`](chat.md) itself reads and writes, the queue, the
bead and the writes a decisions client shows, and the files a hook
delivery carries, and nothing else.

```sh
curl --unix-socket ~/.yardr/yard.sock -X POST http://yard/call/Users -d '{}'
```

Everything else the socket serves is yardr's own. It changes from one build
to the next with no notice, and a client must not call it. See
[What is stable](#what-is-stable).

The socket is a file on the machine the yard runs on. A program on another
machine, or on a phone, makes the same calls on the yard's listener with a
token of its user: [Over the network](#over-the-network) says what is the
same there and what is not. A Rust or Swift client writes its own few lines
of HTTP against this page; yardr ships no client library.

## The socket

The socket is `$YARDR_HOME/yard.sock` when `YARDR_HOME` is set, and
`~/.yardr/yard.sock` otherwise. It speaks HTTP/1.1; the host of the URL is
ignored (`http://yard/...` here).

Its mode is 0600, in a home yardr makes with mode 0700, so the user who
runs the yard opens it and nobody else. That is all the authentication there is: a
process that can open the socket is trusted as every party of the yard,
and a call that takes an `actor` takes it at its word. A client sends the
name of the user it runs for and no other.

### Who may make a call

The socket knows one thing more of a caller than its `actor`: the process
that opened the connection, which the operating system tells it. From that
process, the processes above it, and the leader of the session it was started
in and the processes above that, the yard knows whether a call comes from
the pane of a bead's session, from a crew member's pane, from the daemon, or
from none of these (a person's terminal, or a program such as yours). An
exec session's command is the operator's own program, run as its group,
and is served as a person's terminal is. Every
method the socket serves has a class that says which of them may make it,
and a call its class does not let through is refused before the yard looks
at its arguments, with code `error`. If the operating system cannot
identify the peer, only read calls are allowed:

| class | who may make it |
|---|---|
| read | anyone: it changes nothing |
| agent | anyone, a bead's agent too: the work itself (a note, an ask, mail, a bead created or updated, a move its flow allows, a hold, an edge, a source call its grants allow) |
| admin | anyone but a bead's agent: what defines how the yard works, such as groups, routes, flows, crew, depots, settings and lines; the crew, the yardmaster among them, keeps it |
| operator | an operator alone (a user whose role is `operator`, any of them), from no agent's pane, a crew member's included |
| daemon | the daemon alone, as the yard checks it by the daemon's lock: the session records the pane checks read |
| daemon or operator | the daemon, or an operator from no agent's pane: a copy of the store, a prune |

A method a bead's agent has no class for is refused to it: what is not
marked read or agent is not an agent's. The class is a first line, and the
yard's own checks of a call come after it: a call it lets through may still
be refused there, for its `actor` or for what it asks. An agent may update
its bead but not pin the flow the bead goes by, nor change a bead's type or
depot, which choose it. It may create a bead, but not pin its flow or put it
in a stage past its flow's first that no person looks at first. It may close
its own bead and no other, and a move into a terminal stage closes. It may
hold a bead and add an edge but not lift a hold or remove a `blocks` edge,
which only a person or a crew member does. An advance along the edge
`done-safe` takes is held to the depot's security paths as the outcome is. Every call this page names is read or agent but those of
[`OperatorCalls`](#over-the-network), which are admin, all but
`SourceGrants` and `Limits`, which are read on the socket and the operator's
on the listener, `SessionScreen`, `Line`, `Prime`, `Teammates`, `TelemetryShow`,
`TelemetrySet`, `DevicePairState` and `DevicePairClose`, whose socket class
is operator,
and `UninviteTeammate`, whose socket class
is agent. [`ActCard`](#actcard) is agent at this line, and is then held to
the class of the write its action stands for, so a bead's agent takes its
own ask back with it and makes no other; the actions [`Cards`](#cards)
offers are those the caller's class lets through.

It is a line against mistakes, not a wall. Every agent runs as the one OS
user the yard runs as, and the pane is told by the process tree and the
session a process was started in: a command an agent leaves running in the
background is still its pane's while the shell that started it runs, but an
agent that starts a process outside its pane's tree and session (one in a
session of its own, or one that calls after that shell has ended), and calls
from there, is taken for a person at a terminal. The classes stop an agent
that calls the yard as it was given to, not one that sets out to escape.

The server is started by yardr, not by the client. When nothing listens
(the file is missing, or the connection is refused), a yardr command that
reads the yard starts it: `yardr user list`.

`GET /ping` answers `ok` when the server is up.

## A call

```
POST /call/<Method>
```

The body is a JSON object of the method's arguments by name, `{}` for a
method that takes none. A body is always sent. The `Content-Type` of the
request is not read.

- An argument left out is the zero value of its type: `""`, `0`.
- An argument the method does not have is refused, so that a misspelt name
  is an error and not another call.
- yardr itself sends the arguments as a JSON array, in the method's order.
  That form is yardr's own, and only the object is promised here.

The reply has status 200 and is one JSON object:

- `{"result": ...}` when the call answered something. A call asked for a
  part of a list ([`Conversation`](#conversation) with `limit`) says
  `"more": true` beside it when there is more of the list.
- `{}` when it did what it was asked and answers nothing.
- `{"error": {"code": "...", "message": "..."}}` when it was refused. The
  status is 200 here too: the call reached the yard, and the yard said no.

Take `null` where a list is promised as the list with nothing in it.

A field of a reply is named by its path: `mail[].seq` is the `seq` of
each element of the array `mail`, and `given{}.at` the `at` of each value
of the object `given`, whose keys are data rather than names the doc
promises.

Every reply of the yard's server carries two headers: `X-Yardr-Revision`,
the build of yardr that serves, and `X-Yardr-Pid`, its process.

### Errors

`code` is one of:

| code | what it says |
|---|---|
| `not-found` | the yard has no such user, crew member, peer |
| `conflict` | a guarded write was drawn from a read that is stale: [`AnswerAskExpected`](#answeraskexpected), [`DeferAskExpected`](#deferaskexpected), [`DeclineAskExpected`](#declineaskexpected) and [`ActCard`](#actcard) wrote nothing; read again |
| `device-taken` | the user has a device of the name already: [`DevicePairOpen`](#devicepairopen) opened nothing, and the edge's enrolment enrolled nothing; remove it first or choose another name |
| `taken`, `at-limit`, `ambiguous` | none of the calls below answers these today |
| `replacing` | the server is about to start a newer build of itself, and did not run the call: see [Builds](#builds) |
| `error` | anything else: an argument that cannot be read, a call the yard refuses |

`message` is a sentence for a person, as yardr prints it. Show it; do not
read it, since its words change.

<!-- errors: made by the test of internal/rpc from what a yard answers, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/rpc -run TestAPIDoc writes it again -->

What the yard does not have:

```
POST /call/GetUser
{"name":"nobody"}

{"error":{"code":"not-found","message":"user nobody: not found"}}
```

An argument the call does not have (one misspelt would otherwise be a call that means another):

```
POST /call/Mail
{"to":"yardmaster","body":"hello","actor":"jo"}

{"error":{"code":"error","message":"argument \"body\": Mail has none of that name (it takes to, text, actor, files, on)"}}
```

An argument of another type:

```
POST /call/GetUser
{"name":7}

{"error":{"code":"error","message":"argument \"name\": json: cannot unmarshal number into Go value of type string"}}
```

A method it does not have:

```
POST /call/Sing
{}

{"error":{"code":"error","message":"no such method Sing"}}
```

A guarded write drawn from a read that is stale (here the ask `AnswerAsk` answered above):

```
POST /call/AnswerAskExpected
{"bead":"yd-links","ask":3,"turn":0,"option":2,"actor":"jo"}

{"error":{"code":"conflict","message":"stale: ask 3 on bead yd-links is at turn 1, not 0: it was answered, put aside, declined or taken back since; read it again"}}
```

A turn sent to the unguarded call, which has none:

```
POST /call/AnswerAsk
{"bead":"yd-links","ask":3,"turn":1,"option":2,"actor":"jo"}

{"error":{"code":"error","message":"argument \"turn\": AnswerAsk has none of that name (it takes bead, ask, option, words, actor, weighed)"}}
```

A project that names no depot (nothing is filed, and the refusal lists the person's projects):

```
POST /call/FileBead
{"title":"Water the allotment","project":"storage","actor":"jo"}

{"error":{"code":"error","message":"I don't know which of your projects this belongs to. Your projects are: drafts, kit, linegit, notes, yard. Tell me which one you mean, and I'll file it there"}}
```

A request the caller did not file (nothing is changed, and the refusal says nothing of whether such work exists):

```
POST /call/RewordBead
{"bead":"yd-shed","title":"A new title","actor":"jo"}

{"error":{"code":"error","message":"I can't find that among the requests you filed, so nothing was changed. This only works on a request you filed yourself; for anyone else's, write to the yardmaster"}}
```

A number that is no mail of theirs (nothing is sent, and missing, another's and what is not mail are refused alike):

```
POST /call/ReplyMail
{"mail":999999,"message":"Friday.","actor":"jo"}

{"error":{"code":"error","message":"I can't find message 999999 among your mail; read_my_mail lists the numbers"}}
```

A number that is no mail of theirs (nothing is read, and missing, another's and what is not mail are refused alike):

```
POST /call/MailExchange
{"user":"jo","seq":999999,"actor":"jo"}

{"error":{"code":"error","message":"I can't find message 999999 among your mail; read_my_mail lists the numbers"}}
```

<!-- /errors -->

## Builds

A yardr command sends the build it is with every call, in the header
`X-Yardr-Revision`. The server compares it with its own. When they differ
and the binary the server was started from has since been replaced by
exactly the caller's build, the server refuses the call with `replacing`,
finishes the calls it is running, and starts the new build in its place.
That is how an install reaches a running yard. In every other case the
caller is served as it is: an older yardr, and a newer one that is not
what is installed, never change the server.

A client that is not yardr sends no `X-Yardr-Revision`, and is served
whatever build the server is. It may say what it is in `X-Yardr-Client`
(`footplate/0.1`); nothing is decided by that header today. A revision
that is no build of yardr is served as well.

So one thing is refused, and to every caller alike: a call that arrives
while the server replaces itself. A client meets it in three ways, and does
the same for each:

- a reply of status 503 with the error `replacing`: the call was not run;
- a connection that is refused, for the moment between the two builds;
- a stream that ends.

Make the call again after 100 ms, for up to 30 seconds, which is what yardr
does. Open the stream again with the last seq you got.

## The stream

```
GET /events?after=<seq>
```

The reply is of type `application/x-ndjson`: one event a line, each a JSON
object. First come the events the yard still has with a seq greater than `after`,
in order and none left out, then every event as it happens. The connection
stays open, and is silent while nothing happens. `after` left out is `0`,
which is the whole log: a client asks `Head` first and follows from there.

A reader that takes nothing for 10 seconds while events wait for it is cut
off. When the stream ends for any reason, open it again with the seq of
the last event you got, and nothing in between is lost.

An event has `seq` (a number that rises), `kind`, `actor` (who did it:
a user, a crew member, `yard`), `at`, `bead` (the bead the event is about,
when it is about one), and `data`, an object whose fields
depend on the kind and which is absent when there are none. The events a
chat client acts on are these; it passes over every other kind. A decisions
client acts on `noted`, and reads a bead it shows again on every event
whose `bead` is that bead; it can say why a bead came to a person from
`rounds_reached` and the `advanced` event with `instead_of` before it.

<!-- events: made by the test of internal/rpc from the stream of a yard, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/rpc -run TestAPIDoc writes it again -->

### Mail to a user or a crew member: `mail`

Mail was sent within the yard, or came from a linked yard for one of this yard. It is for your user when `data.to` is the user's name and `data.to_user` is true; `actor` is then whom the conversation is with. It is your user's own when `actor` is the user's name, whichever client sent it.

```json
{
  "seq": 14,
  "kind": "mail",
  "actor": "yardmaster",
  "data": {
    "files": [
      {
        "bytes": 70,
        "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
        "name": "shed.png",
        "type": "image/png"
      }
    ],
    "text": "The shed is painted. Shall I land it?",
    "to": "jo",
    "to_user": true
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the letter's seq |
| `kind` | string | `mail` |
| `actor` | string | the sender |
| `at` | time | when |
| `data.to` | string | the receiver |
| `data.text` | string | the mail |
| `data.to_user` | bool, may be absent | true when the receiver is a user; absent when it is a crew member |
| `data.as` | string, may be absent | on mail that came from a linked yard, whose `actor` is `<name>@<peer>`: the user of this yard the link trusted that name as when it came, as a letter's `as`; absent on any other mail |
| `data.files` | array, may be absent | the files the mail carries, each an image, a page or a file, as a letter's `files`; absent on mail without any |
| `data.files[].hash` | string | the file's name: `GET /blobs/<hash>` answers the bytes |
| `data.files[].type` | string | what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page |
| `data.files[].name` | string, may be absent | the file's base name as the sender gave it; absent on a paste and on a letter from before names |
| `data.files[].bytes` | number | how many bytes it is |
| `data.via` | string, may be absent | the [device](#over-the-network) the sender wrote through; absent on mail written on the yard's own machine. Every event a device's call writes as its user carries it, a `noted` and a `mail_read` too |
| `data.on` | string, may be absent | the sender's client's word on what its window showed when the mail was written, as [`Mail`](#mail) folds it; absent when it said nothing. Shown as stored, never checked |

### Mail to a linked yard: `mail` with `to_peer`

Mail was queued for one of a linked yard: the conversation with `<data.to>@<data.to_peer>`, of the user `actor`. It is `queued` until a `peer_message_sent` or `peer_message_failed` event with that `data.peer` says otherwise; read the conversation again then.

```json
{
  "seq": 212,
  "kind": "mail",
  "actor": "jo",
  "data": {
    "text": "Is the ledger closed?",
    "to": "clerk",
    "to_peer": "north"
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the letter's seq |
| `kind` | string | `mail` |
| `actor` | string | the sender |
| `at` | time | when |
| `data.to` | string | the receiver's name in the peer's yard |
| `data.to_peer` | string | the link |
| `data.text` | string | the mail |

### Mail was read: `mail_read`

A user or a crew member acknowledged its mail: either everything through `data.through`, or the one letter `data.seq`. Every letter to `data.reader` with a seq up to `data.through` is read: your user's own, when another client acknowledged them, and the letters your user sent a crew member; a `seq` marks that letter alone.

```json
{
  "seq": 214,
  "kind": "mail_read",
  "data": {
    "reader": "jo",
    "seq": 52
  }
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `mail_read` |
| `data.reader` | string | who read |
| `data.through` | number, may be absent | through which seq; absent on an acknowledgement of one letter |
| `data.seq` | number, may be absent | the one letter read; absent on an acknowledgement through |

### Crew inbox was read: `inbox_read`

A crew member acknowledged its inbox through at least one non-mail delivery, such as a hook, reaction, subscribed event or `--on` kind. Mail in the acknowledged slice still produces its own `mail_read` receipt.

```json
{
  "seq": 341,
  "kind": "inbox_read",
  "actor": "signalman",
  "data": {
    "reader": "signalman",
    "session": "",
    "through": 339
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `inbox_read` |
| `actor` | string | the crew member |
| `at` | time | when |
| `data.reader` | string | the crew member |
| `data.through` | number | the seq acknowledged through |
| `data.session` | string | `""` for the line session, or the user of the conversation session |

### Crew inbox was shown: `inbox_shown`

The yard typed an inbox line into a crew member's pane and advanced its notified mark. The inbox stays unread until the member acknowledges it.

```json
{
  "seq": 340,
  "kind": "inbox_shown",
  "actor": "signalman",
  "data": {
    "reader": "signalman",
    "session": "",
    "through": 339
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `inbox_shown` |
| `actor` | string | the crew member |
| `at` | time | when |
| `data.reader` | string | the crew member |
| `data.through` | number | the newest unread event when shown |
| `data.session` | string | `""` for the line session, or the user of the conversation session |

### A reaction on mail: `reaction`

A party to a letter put an emoji on it, or took theirs away. Read the conversation with the other party again then: `reactions` on the letter of `data.seq` is what it now holds.

```json
{
  "seq": 15,
  "kind": "reaction",
  "actor": "jo",
  "data": {
    "emoji": "👍",
    "preview": "The shed is painted. Shall I land it?",
    "seq": 14,
    "to": "yardmaster"
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `reaction` |
| `actor` | string | who reacted |
| `at` | time | when |
| `data.seq` | number | the seq of the mail's event |
| `data.emoji` | string | which of 👍 👎 ❤️ 🎉 👀 ✅ it is; `""` when the reaction was taken away |
| `data.to` | string | the other party to the mail, whom this reaction tells in a crew inbox |
| `data.preview` | string | the mail's first words for the crew inbox line, whitespace folded and at most 80 characters |

### A crew member's status: `crew_status`

The daemon saw a crew member's session do something else than before. Any other event whose kind begins `crew_` says that a session started, stopped or failed, that its login changed (`crew_login`, below), or that the list changed, and carries less than what changed: read `Crew` again on it.

```json
{
  "seq": 6,
  "kind": "crew_status",
  "data": {
    "crew": "yardmaster",
    "status": "working",
    "was": ""
  }
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `crew_status` |
| `data.crew` | string | the crew member |
| `data.status` | string | `working`, `idle`, `blocked` or `unknown` |
| `data.was` | string | what it was, `""` for a session the daemon had not looked at |

### A crew member's login: `crew_login`

A crew member's session sat down at its harness's login screen or left it, or the yard began or stopped leading that login: `data.login_screen` and `data.login_led` are the two facts as they stand now, as `Crew` says them. It is raised once for the change, not for every write the yard makes of the session's record. A session that starts or stops has the event of that, `crew_started` or `crew_stopped`, and this one is not raised besides. Like the others whose kind begins `crew_` it carries less than what changed: read `Crew` again on it. An event with `data.user` is of that user's conversation session, which `Crew` does not list: a client that shows the crew member's own session passes it over.

```json
{
  "seq": 142,
  "kind": "crew_login",
  "data": {
    "crew": "signalman",
    "login_led": false,
    "login_screen": true
  }
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `crew_login` |
| `data.crew` | string | the crew member |
| `data.login_screen` | bool | whether the session now sits at its harness's login screen, as `login_screen` of `Crew` |
| `data.login_led` | bool | whether the yard now leads a login for it, as `login_led` of `Crew` |

### A notification: any event with `notified`

An event became a notification for the users `data.notified` names, each with the reason. The event is not the notification's text: read `UserNotifications` again when your user is among them. Nothing else of such an event is for a chat client.

```json
{
  "seq": 11,
  "data": {
    "notified": {
      "jo": "all"
    }
  }
}
```

| field | type | |
|---|---|---|
| `seq` | number | the notification's seq |
| `data.notified` | object | user to reason |

### A hook delivery's files arrived: `hook_files`

The yard fetched the files of a kept hook delivery and recorded them: [`DeliveryFiles`](#deliveryfiles) of `data.seq` answers them now, each as the yard holds it or with the reason it did not. The delivery's own event, and the notification of it, come before its files are fetched, so a client that read none then reads again on this, once for the delivery. A delivery whose files are not fetched (none carried, a source with no credential set, a fetch the server's restart cut short) has no such event, and `DeliveryFiles` answers `null` for it. Every device is sent it, as it is sent the delivery. It is no notification: `UserNotifications` has no row for it.

```json
{
  "seq": 150,
  "kind": "hook_files",
  "actor": "hook:telegram",
  "data": {
    "seq": 149
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `hook_files` |
| `actor` | string | the delivery's: `hook:<name>`, the hook that received it |
| `at` | time | when the files were recorded |
| `data.seq` | number | the delivery's seq: what `DeliveryFiles` takes, and the `seq` of its notification |

### Notifications were read: `notifications_read`

A user acknowledged their notifications, in this client or another.

```json
{
  "seq": 216,
  "kind": "notifications_read",
  "data": {
    "reader": "jo",
    "through": 12
  }
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `notifications_read` |
| `data.reader` | string | who read |
| `data.through` | number | through which seq |

### A note on a bead: `noted`

A note was added to the bead: a plain note, a question (an ask), or an answer (a pick, words, a secret given, a command approved, a depot-push card carried, put aside, declined), or its asker taking a question back. A question another yard asked arrives as `noted` too, on `bead@peer`. A depot-push approval sentence is held from nonoperator devices. The event says no more than that the bead has a new note: read `UserAsks` again on it, and `Bead` again when `bead` is one shown.

```json
{
  "seq": 12,
  "bead": "yd-shed",
  "kind": "noted",
  "actor": "yardmaster",
  "data": {
    "note": 1
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `noted` |
| `bead` | string | the bead the note is on: a handle, or `bead@peer` for a question another yard asked |
| `actor` | string | who wrote it: a name, `name@peer` for a question another yard asked, or `yard` when an answer to one did not land |
| `at` | time | when |
| `data.note` | number, may be absent | the note's seq; absent on a question another yard asked |
| `data.ask` | number, may be absent | the ask's seq on its bead, for a question another yard asked; absent otherwise |
| `data.witness` | string, may be absent | how a weighty approval was witnessed: `fresh sign-in` in the hosted web, `terminal` on the socket; absent otherwise, and on an approval through a device, which names the device in `data.via` instead |

### A bead was closed: `closed`

A bead closed, by an explicit close or by entering a terminal stage of its flow. It says no more than that the bead is done: read `Bead` again when `bead` is one shown.

```json
{
  "seq": 98,
  "bead": "yd-sweep",
  "kind": "closed",
  "actor": "jo",
  "data": {
    "group": "builders",
    "originator": "jo",
    "reason": "done"
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `closed` |
| `bead` | string | the bead that closed: a handle |
| `actor` | string | who closed it |
| `at` | time | when |
| `data.reason` | string | why: the reason the close named, or the terminal stage it entered |
| `data.group` | string, may be absent | the group whose work ended; absent when no group held the bead |
| `data.originator` | string, may be absent | whose bead it was, the user the bead was for; absent when the bead names none |

### A bead was sent on by a round limit: `advanced` with `instead_of`

An outcome of the bead's flow that limits how often it sends the bead back (`max n then <stage>`) was reported with its rounds used, and the bead went to the stage `then` names instead of the one the outcome leads to. It is the bead's `advanced` event, with `data.rounds`, `data.max` and `data.instead_of` beside the `data.from`, `data.to` and `data.outcome` of a move by an outcome; a `rounds_reached` event follows it. Read `Bead` again when `bead` is one shown: its `rounds` for `data.instead_of` is zero again.

```json
{
  "seq": 104,
  "bead": "yd-hedge",
  "kind": "advanced",
  "actor": "yardmaster",
  "data": {
    "from": "critique",
    "instead_of": "draft",
    "max": 1,
    "outcome": "changes",
    "rounds": 1,
    "to": "abandoned"
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `advanced` |
| `bead` | string | the bead that moved: a handle |
| `actor` | string | who reported the outcome |
| `at` | time | when |
| `data.from` | string | the stage the outcome was reported from |
| `data.to` | string | the stage the bead went to: the outcome's `then` |
| `data.outcome` | string | the outcome reported |
| `data.rounds` | number | the rounds counted for `data.instead_of`: the outcome's `data.max` or more, which is more when another outcome into that stage, with a higher limit, raised the count |
| `data.max` | number | the outcome's limit |
| `data.instead_of` | string | the stage the outcome leads to, which the bead did not go back to |

### A bead reached its round limit: `rounds_reached`

The limit of an outcome reported on the bead was used, and the bead went to the stage the limit names instead: the `advanced` event just before it says where. It is of the class `attention`, so a crew member that hears the class, and a subscription to it, has it. A person who sends the bead back to `data.to` has granted it a fresh allowance by doing so.

```json
{
  "seq": 105,
  "bead": "yd-hedge",
  "kind": "rounds_reached",
  "actor": "yard",
  "data": {
    "outcome": "changes",
    "rounds": 1,
    "stage": "critique",
    "then": "abandoned",
    "to": "draft"
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `rounds_reached` |
| `bead` | string | the bead: a handle |
| `actor` | string | `yard` |
| `at` | time | when |
| `data.stage` | string | the stage the outcome was reported from |
| `data.outcome` | string | the outcome reported |
| `data.rounds` | number | the rounds counted for `data.to`: the outcome's limit or more |
| `data.to` | string | the stage the outcome leads to, which the bead did not go back to |
| `data.then` | string | the stage the bead went to instead |

### A thread's flap guard held an event: `flap_held`

A hook's thread made its bounded few beads in a day, so the event that would have made another was held and no bead was made. It is of the class `attention`, so a crew member that hears the class, and a subscription to it, has it. At most one is logged in a day for a thread.

```json
{
  "seq": 199,
  "kind": "flap_held",
  "actor": "yard",
  "data": {
    "event": "issues",
    "hook": "gh",
    "made": 3,
    "seq": 41
  },
  "at": "2026-10-08T09:30:00Z"
}
```

| field | type | |
|---|---|---|
| `seq` | number | the event's seq |
| `kind` | string | `flap_held` |
| `actor` | string | `yard` |
| `at` | time | when |
| `data.hook` | string | the hook whose table the held event matched |
| `data.event` | string | the held event's type at its source |
| `data.seq` | number | the seq of the event that was held |
| `data.made` | number | the beads the thread made in the day the guard counts |

<!-- /events -->

## A file: `GET /blobs/<hash>`

Mail and a bead's notes carry files: an image, a page or a file. A letter
names each in `files` (the `mail` event in `data.files`, a note in its
own) by its hash, the SHA-256 of its bytes in hex, with its type, size
and name, and this reads one:

```
GET /blobs/<hash>
```

What kind a file is is read from its bytes when it is put: a PNG or a
JPEG is an image, HTML a page, anything else a file. The reply's
`Content-Type` is what the bytes say, the status 200 and the body the
file's bytes. A hash the yard does not hold is status 404, with a line of
text that says so. That is the one answer here that is no JSON.

A file never changes under its hash, so a client that has one need not
ask again. The yard removes a file once no mail or note it still has
names it (`yardr store prune`), which is how a hash from a letter can
come to be 404.

A kept hook delivery carries files too (a photo sent to a chat service the
yard hears): [`DeliveryFiles`](#deliveryfiles) names them by hash, and
this reads their bytes. They arrive after the delivery does, and the
[`hook_files`](#a-hook-deliverys-files-arrived-hook_files) event says when.
The yard removes them with the delivery, when it leaves the log.

To mail one, call [`PutBlob`](#putblob) with the bytes, then [`Mail`](#mail)
with `{hash, name}` among `files`. A file that a whole `PutBlob` would carry
past 1 MiB goes up in parts instead ([`PutBlobPart`](#putblobpart)). To
attach one to a note, use `yardr bead note --file`. The cap on one file is
`blob_max_bytes` of [`Settings`](#settings). To a linked yard it is the same
with [`MailPeer`](#mailpeer), any kind alike, when the link carries `file` out
and the file is within `peer_file_max_bytes`
([peers.md](peers.md#a-file-with-the-mail)). A file of mail from a linked
yard that this yard did not take has `not_taken`, the reason, beside the
sender's `hash`, `type`, `bytes` and `name`: there is no file to ask for
then. In a [`Conversation`](#conversation) with one of a linked yard, a
file of this yard's own mail that the other yard did not take has
`not_taken` too, with that yard's reason.

In the web view a note's page opens from the bead's page, a file downloads
from its link, and a mail's page is named on the talk page without a link
([web.md](web.md#talk)). The view's own `/blobs/<hash>` serves a note's
file to anyone, and on a view that acts a mail's file to its sender or
recipient ([web.md](web.md#one-bead)); `/blobs/<hash>/<name>` serves it
under that name, and the pages link with the name.

The same bytes are the file `<hash>` in `$YARDR_HOME/blobs`, which is how
yardr's own views name a file (`1 image: <path>`, `1 page: <path>`,
`1 file: <path> (name)`). The directory is yardr's own: a client reads a
file here, and never writes there.

## Who you are

`yardr chat` shows the yard to the user whose name is in `$YARDR_ACTOR`,
and when that is not set, to the one named as the OS user is. A client
takes its name the same way, and asks `GetUser` for it: the answer
`not-found` says that the name is no user of the yard, and then there is
nothing to show. The operator adds one with `yardr user add <name>`.

That name is the `name` of the inbox calls, of `UserAsks`, of
`UserOpenAsks`, of `Waiting` and of `BeadMoves`, one side of `Conversation`, and the
`actor` of `Mail`, `MailPeer` and the writes.

## Starting

What `yardr chat` reads once, in this order, before it follows the stream:

1. `Head`, for the seq to follow from.
2. `Crew` and `Peers`, for whom there is to talk with.
3. `GetUser`, for how far the user has read.
4. `UserInbox`, for the unread mail, and `UserNotifications`.
5. `GET /events?after=<head>`.
6. `Conversation` with a party, when the user opens it.

`yardr chat <name>` asks `GetCrew` for the name it is given, before any of
this.

From then on it applies events, and asks again only where an event says
less than what changed (`Crew`, `Peers`, `UserNotifications`, and a
conversation with a linked yard).

A client that shows a person's decisions starts the same way, with the
queue for the mail: `Head`, `GetUser`, `UserAsks`, then the stream from
after the head, and `Bead` for each bead it shows. From then on it reads
`UserAsks` again on every `noted` event, `Bead` again on every event whose
`bead` is one shown, and `UserAsks` once more at each put-aside ask's
`return_at`, which is the one return that arrives with no event. A client
that needs the open questions alone reads `UserOpenAsks` instead: the same
open rows, without the decided history. A client
that shows the beads parked for the person too reads `Waiting` beside
`UserAsks`, at the start and again on the events its entry names.

## Over the network

A [device](users.md#devices) is a program of one user that is not on the
yard's machine: a window on a laptop, a saved request on a phone. It makes
the calls of this page on the yard's listener, the address of the setting
`hook_addr` ([configuration.md](configuration.md#settings)), under `/user/`:

```
POST <url>/user/call/<Method>
GET  <url>/user/events?after=<seq>
GET  <url>/user/blobs/<hash>
GET  <url>/user/me
```

with one header more, the token `yardr user device add` printed, or the
one the device was given for a code ([below](#a-token-for-a-code)):

```
Authorization: Bearer yardr-dev-…
```

```sh
curl -H "Authorization: Bearer $(cat ~/.config/footplate/mac.token)" \
  -X POST https://mac.example.net/user/call/UserAsks -d '{}'
```

A call, its reply, its errors, the stream and a file are as this page
says they are on the socket, so a client changes how it connects and
nothing else. What is not the same:

- **Only the calls of this page.** Any other method is answered as one the
  yard does not have (`no such method`), whoever calls: nothing that adds a
  user or a device, and no move of a bead but `MoveBead`, is on the listener,
  and of the settings
  only the telemetry switch, which the operator's device reads and changes
  with `TelemetryShow` and `TelemetrySet`.
  `/ping`, `/wake` and every other path are not there. The [calls for the
  operator alone](#for-the-operator-alone) are there besides, for a device
  of an operator of the yard and for nobody else — but for the four that
  are the socket's alone and are answered as no method at all: the three
  that open, read and end a pairing (`DevicePairOpen`, `DevicePairState`
  and `DevicePairClose`) and `Prime`; `GiveSecret` is there too for
  a device of a user, for an ask with `secret.user` or `secret.as` that
  names them: their own address or credential in a source, with
  `secret.login` the code their own login's sign-in page shows, or with
  `secret.google` their own Google sign-in.
  `ApproveAsk` and `ApproveSetup` are the calls on the listener that have
  the operator's commands run: the command of a run ask, which is one of a
  fixed list ([users.md](users.md#devices) has them, row by row), and the
  apply, account and grants of a setup. `PutStageFile` and `CopyRepoFlows`
  change what every bead of a flow is shown, a stage file and a copy of a
  depot's flows, and the listener holds them to an approval's rule.
- **Arguments by name only.** The array yardr's own builds send is refused.
- **Every call is made as the device's user.** The `name` of `GetUser`, the
  inbox calls, `UserAsks`, `UserOpenAsks`, `Waiting` and `BeadMoves`, and the `actor` of `Mail`, `MailPeer`,
  `AnswerAsk`, `DeferAsk`, `DeclineAsk`, their three guarded writes,
  `TakeBackAsk`, `AddNote`, `MoveBead`,
  `GiveSecret`, `ApproveAsk`, `ApproveSetup`, `TelemetrySet`, `PutStageFile`,
  `PutPrompt`, `PutGroupSettings`, `PutRoute`, `CopyRepoFlows` and `IdentityHeldPayloads`, may be left out: the yard fills in the user. One that names anyone else is refused with the
  code `error` (`this device calls as jo: "actor" is jo or left out, not
  yardmaster`). One side of `Conversation` is the user: `a` left out is the
  user, and a conversation between two others is refused. So `GetUser`
  answers the device's user and no other; `Users` lists them all.
- **`Settings` answers the promised keys alone**: `operator`, the
  yard's description `yard_description`, `blob_max_bytes` and `files_max`,
  and the operator's own words to the agents, `operator_style` and
  `operator_note`, and whether the yard is hosted, `hosted`, for a device
  of an operator alone, and for none in a yard with no operator. No other
  setting is answered on the listener. A
  `setting_changed` in the stream follows the same rule: it has its
  `value` only for a key the device is told, and for any other it has the
  `key` and no `value`.
- **`Bead` tells a setup card's account file and candidates, and the file
  an approved setup's account is set in, to a device of an operator
  alone**: the file a typed value goes to (`asks[].setup.account_file`),
  the yard sources whose account the card offers to reuse
  (`asks[].setup.candidates`), each a file of the yard's with the values it
  holds, and the sentence of `asks[].setup.does` that names the file and
  them; and in `asks[].ran.result` of the approved setup the file the
  account is set in, which is the candidate's when the approval took one, in
  its line and in the words of a carrying out that failed. To any other
  device the card is that of a setup with none and naming no file: both
  fields are absent, and the sentence says the account as such a card does;
  the line of the result reads `the account <names> is set`, with no file,
  and a failure reads that it failed and no more. So it is to every device
  of a yard with no operator. The socket tells the whole card and result, as
  it tells the operator's words in `Settings`.
- **The stream tells a device that is no operator's only the data its
  kind lists.** Each kind of event has a row of keys: the names of what the
  event is about, numbers, the words of a fixed vocabulary, and every field
  this page promises of it. The device is sent those keys and no others,
  whether the stream replays the event or sends it as it happens. A kind with
  no row is sent no `data` except `via` and `notified`. A device of an
  operator is sent the whole event, except the `value` of a setting no device
  is told, and the socket sends every event whole. A yard with no operator
  sends the whole event to no device. The user's own device is held the same
  as any other.
- **What the stream holds back is an operator's files and commands, and the
  words of errors that name them.** A `source_set` has `data.env_file`, the
  file a source was pointed at, and `data.mint_command`, the command that
  mints its token. A `user_set` has `data.env_file`, the file a user's
  address is read from. A `hook_blocked` has `data.path`, the file the
  hook's secret is read from, and `data.reason`, the error of reading it,
  which names the file too. A `crew_started` and a `started` have
  `data.handle`, which names the directory the session started in and the
  yardr the agent was told to run. A `push_failed` has `data.error`, which
  names the file of the user's address. A `depot_updated` has `data.path` and
  `data.test`, a `backup_failed` has `data.dir`, a `workspace_kept` and a
  `workspace_removed` have `data.worktree`, and a `move_refused` has
  `data.command` and `data.error`. A `user_removed` has `data.login`, which
  names the groups, the routes and the crew members that went with a removed
  user and the `env_files` of their login that stay on disk; a device that is
  no operator's is sent `groups`, `routes` and `crew` and not `env_files`. A
  session's events have `tail`, `line`, `dialog` and `hint`, which quote its
  pane and name commands to run there.
  A device that is no operator's is sent the `source`, `user`, `hook`,
  `crew`, `depot` or `session` each event is about, and none of those. A
  setup that took a candidate points the source its connector added at the
  candidate's file, and `yardr source set <source> env_file=<path>` points
  any source at one. The event is the same, and so is the hold. A
  `source_set` that sets `data.base` names the selected region and is held
  back for the same reason. What else a `source_set` and a `user_set` carry
  is sent as it is: the `calls_per_hour` and `updates_per_hour` of a source,
  and the `notify`, `tell` and `approved` of a user.
- **`Flows` says that a depot's flows could not be read, and not why, to a
  device that is no operator's.** `depots[].error` is then `the flows
  could not be read; why is an operator's to read`. A device of an operator
  is told the error of the read, which names the directory of the depot's
  repository. The depot, its beads and the rest of the board are the same.
- **`GiveSecret` says which names were written, and not where, to a device
  that is no operator's.** Such a device has the call for its own
  address or credential in a source, and for the code of its own login, only.
  Its answer has no `file`, `credential`, `missing` or `source`. The first
  three name the file the value went to, and `source` is the source's whole
  record, which holds the file it reads its credential from and the command
  that mints its token. The code of a login goes to no file and the answer
  names the login (`login`) and the names given (`given`), which are told.
  A value the file cannot hold (empty, with a line break, or with white space
  at an end) is refused for such a device with the words `the value for
  <name> is empty` and the like, where a device of an operator is refused
  with the file's name before them. A device of an operator is sent the file,
  as the socket is.
- **A call that fails on the yard's own file says that it failed, and not
  on which file, to a device that is no operator's.** `AnswerAsk` whose
  answer would move the bead but the depot's repository cannot be read,
  `PutBlob` whose bytes the disk would not take, and `GiveSecret` whose
  value the file would not take are answered `the yard could not do that;
  why is an operator's to read`, and the full words are in the yard's log,
  for the operator. A refusal of what was sent reads whole: a value the
  file cannot hold is refused with the variable, as above, and a file over
  the yard's cap is refused with its size. A file the yard holds but cannot
  read is likewise a 500 without the file. A device of an operator is told
  the error, which names the file, as the socket is.
- **`Peers` has no `url` and no `error` for a device that is no
  operator's.** The address of a link, and the words of the last send that
  failed, which carry it, are an operator's. The names, what each link
  carries and the roster are the same.
- **`DeliveryFiles` says that a file was not taken, and not why, to a device
  that is no operator's.** `[].not_taken` is then `the file was not
  taken; why is an operator's to read`, where a device of an operator is told
  the reason, which is the error of the fetch where it failed and names the
  program of the source and the directory of the yard. The name, the size and
  the type the source gave are the same.
- **A depot line's card is whole or a summary.** `run.pack.digest` is the
  line's digest, as `yardr line check` prints it. `run.pack.summary` is true
  on a card too large to read whole: `run.does` then names the line by that
  digest and each file by its hash, and the texts stand behind it.
  `run.pack.files` ties them together, each entry `{name, line}`: `name` is
  the object of kind `file` in `run.pack.plan.objects` that holds the old
  text where replaced, the line's text, the diff and the hashes, and `line`
  is the zero-based index in `run.does`
  of that file's line, or `-1` for a file folded into the card's closing count. A
  client opens a file from `files` and never parses `does`. A whole card
  has no `summary` and no `files`. A card that replaces (`run.pack.replace`)
  a differing file under the line's directory is always whole: its
  `run.pack.plan` carries the yard's full text as `old_text`, the line's full
  text as `text`, their hashes and the unified `diff`.
- **`Bead`, `UserAsks` and `UserOpenAsks` tell a run ask as its asker typed it, to a device
  that is no operator's.** The `run` card has `argv`, `command` and
  `description`, and an approved ask's `ran` has `argv` and `failed`; a
  pending member report's `pending_reason` is told to the operator alone. The
  yard's own words are held. `run.does` says what the command changes and
  what is there now (a setting's stored value, the file of a user's address,
  a hook's secret file), and is `[]`. `run.back` is the command that takes it
  back, and is `""`. `ran.result` is what the command printed, and is `""`.
  `run.back_by`, `run.carried` (the declarations and command files a source
  brings), `run.pack.plan` (the paths and the diffs of the files a line
  writes), `run.pack.mappings` (the people, grants and sources that plan
  was shaped by), `run.pack.replace` (the differing files under the line's
  directory the card sets to the line's), and `run.pack.digest`,
  `run.pack.summary` and
  `run.pack.files` (a summary card's shape, below) are absent. Where the
  typed words themselves carry a value or a
  path, they are the operator's alone: on a run ask that sets a setting, adds
  a source or a group, or applies a line with a depot or mappings named, `run.argv` is `[]` and `run.command` is `""` to such a
  device, and an approved ask's `ran.argv` is `[]`, the question and the
  command's help line only, and `weight[].line` is the yard's line for the
  class alone, with nothing of what this card does. The sentence of an approval of such a row names
  the command whole, so its `noted` event carries no `answer` to such a
  device, and its notification reads as the event without its sentence. A
  device of an operator is sent all of it, as the socket is.
- **`Bead`, `UserAsks` and `UserOpenAsks` send a depot-push card and its `ran` only to a
  device of the current operator.** A device of any other user, including a
  user who was the operator when the ask was filed, receives neither field;
  the socket tells the whole card. The `noted` event for its approval and the
  notification made from that event hold the approval sentence from
  nonoperator devices.
- **A notification's `text` is made from what its person is told of the
  event.** An operator's `UserNotifications` has the words of each event as
  the stream sends it to an operator. Any other user's has the words as the
  stream sends it to a device that is no operator's, so a
  `workspace_kept` reads `session=s1` and not the worktree. A notification
  is written when its event is logged. Who is an operator is read then, and
  in a yard with none everyone gets the held words. Rows from earlier
  builds were remade on upgrade: a yard row of a user who is no operator
  is remade from what its person is told (schema 31, and again by schemas
  33 and 34 as the hold learned more old sentences), an operator's rows
  and hook rows (Source is the hook's) are left whole, and a row whose
  event was pruned is remade bare, from its bead, kind, reason and title
  alone.
- **`Users`, `GetUser`, `Crew` and `GetCrew` tell the files and commands
  of the operator's configuration to a device of an operator alone**: a
  user's record has `env_file`, the file their address is read from, and
  `last_push.error`, the words of a send that found that file unfit, which
  name it. A crew member's record has `dir`, the directory it runs in, and a
  `config` that names files and commands (`env_file`, `env_command`,
  `env_for_<user>`, `prompt`, `args`). The handles of its sessions name the
  directory too, and the yardr the agent was told to run (`handle`,
  `starting` and `left`, in the member and in each of its
  `conversations`). Any other device is sent the records without these,
  and so is the user's own device. A yard with no operator sends them to
  no device. Of `config` a device is sent `kind`, `model`, `provider`,
  `trust`, `greet`, `for`, `open_threads`, `set_state` and `mail_peers`,
  and no other key. The rest of each record is sent as it is, and the
  socket tells the whole record.
- **The stream carries the device's own mail alone**: a `mail` or `reaction`
  event is sent only to its parties, and a `mail_read`, `inbox_read` or
  `inbox_shown` receipt only to its reader, however far back the stream
  replays. A `hook`
  delivery goes out to every device, as a bead's events do, and so does
  the [`hook_files`](#a-hook-deliverys-files-arrived-hook_files) that says
  its files are recorded.
- **A mail's file goes to its parties alone**: `GET /user/blobs/<hash>`
  serves a note's file and a kept hook delivery's to any device, and a
  mail's file to a device of its sender or recipient, as the web view
  serves them, and anything else is 404. A delivery's files are named by
  [`DeliveryFiles`](#deliveryfiles), which every device may call: they are
  the yard's, as the delivery is, and no one user's. A file the device's
  own user put within the hour that no mail or note names yet is served to
  the device: its mail or note is on its way.
- **`GET /user/me`** answers who the token is, in place of [the name a
  client on the machine takes](#who-you-are):

  ```json
  {"user": "jo", "said_by": "phone", "yard": "south", "yardmaster": "yardmaster"}
  ```

  `user` is the user every call is made as, `said_by` the device's name,
  `yard` the yard's name, `yardmaster` the name of the yard's coordinator.
  A client opens its Ask conversation with that name; where the answer has
  no such field, from a yard older than the field, it asks `yardmaster`.
- **What it writes says how it came.** Every event a device's call writes as
  its user carries `data.via`, the device's name, and so do the letter and
  the note read back (`via` in `Conversation` and in `Bead`'s `notes[]`). A
  view shows it behind the writer: `jo (via phone)`. Down the link from the
  edge the mark says that too: `data.via` is `phone via edge`, shown as
  `jo (via phone via edge)`.
- **A request is bounded**: a call's body to 1 MiB, and `PutBlob`'s to the
  yard's cap on a file besides. One over it is answered 413. Through the
  edge a call is carried to 1 MiB, a `PutBlob` too, so a file that a whole
  `PutBlob` would carry past that goes up in parts, one call each
  ([`PutBlobPart`](#putblobpart)). Over the edge, an answer larger than one
  frame of the link carries is answered 413 instead, so one large file
  cannot close the link.
- The two headers of a reply on the socket, the build and the pid, are not
  sent.

### Let in, or not

Without the header, with a token the yard does not know, or with the token
of a device that was removed, every path under `/user/` is answered 401
`Unauthorized`, `/user/me` too, and a path that is not served as well: the
answer is the same whatever was wrong and whatever was asked for. It is
given before the request's body is read. A 401 is not a fault that passes:
a client says "this device is no longer let in" and stops asking, until it
is given a token again.

If looking the credential up does not finish in time, the yard answers 503
`Service Unavailable` with `Retry-After`: the token may be fine, so the
client keeps asking. If the yard cannot check a credential because its
store failed, it answers 500 `Internal Server Error`; that is a yard
fault, not a token to replace.

A yard with no device at all has no `/user/`: every path there is 404, with
a token or without.

The one request that is let in without a token is `POST /user/pair` while
the operator has a pairing open for a device ([A token for a
code](#a-token-for-a-code)): there a code is what is asked for.

The yard does not slow or refuse by the address a request comes from, and
never answers 429: behind a proxy every caller has the proxy's address, and
a limit for an address would let one caller's wrong tokens shut out every
device beside them. Slowing an address is for what stands in front. The
yard counts what it refuses by the reason alone and logs it in sums, the
event `user_refused` ([users.md](users.md#devices)); the event records the
status too, so a store failure and a lookup that timed out are
distinguished from a 401.

### A token for a code

A device gets its token without anyone carrying it when the operator opens
a pairing for it (`yardr user device pair`,
[users.md](users.md#enrolled-by-a-code)): the device is given the yard's
address and a short code, typed or read from a QR code that holds
`<address>#<code>`, and asks once, with no `Authorization` header:

```
POST <url>/user/pair
{"code": "K7QM-2XPD"}
```

The answer is 200 `{"token": "yardr-dev-…", "user": "jo", "device": "phone",
"yard": "south"}`, the one time the token is anywhere: the fields beside it
are what `/user/me` says from then on. A wrong code is 403 `{"refused":
"wrong_code"}`, and the fifth ends the pairing; a body that holds no code
is 400 and no try; 409 `{"refused": "not_added"}` is a code that was right
and a device the yard could not add. The path is there only while a pairing
is open. Before, and once the code was used, ran out or was ended, it is as
every other path here: 401 without a credential, 404 in a yard with no
device. On any of those the client asks the operator for another code.

Where the QR code the device took its code from held the yard's channel
public key as its fourth field, the device asks sealed instead: the body
is `{"sealed": "<base64url of a Noise IK first message>"}` whose payload
is the code and which seals the device's own X25519 public key inside
it, opened by the yard's channel private key. The answer is 200
`{"sealed": "<base64url of the second message>"}`, whose payload is the
same `{"token", "user", "device", "yard"}` JSON with a `voucher` beside
it ([below](#a-registration-voucher)), readable only with the
device private key the handshake proved; the device is recorded with
that proved public key pinned beside its token's hash. Refusals of the
code it carries are answered and counted as a plain code's are, and
bytes that are no handshake to this yard's key are 400 and no try. A
recorded transcript replayed buys nothing: its code was used by the
first redemption. A QR code with no key field is redeemed by the plain
request above, exactly as before, and its answer holds no voucher.

Where the code was typed or read aloud and no QR carried a key, the
device redeems through a PAKE instead: SPAKE2 (RFC 9382, suite
SPAKE2-P256-SHA256-HKDF-HMAC, the code as its password) in three
`{"pake": ...}` steps of this path — `start`, `confirm`, `finish` —
exchanging the device's and the yard's channel public keys under
the key the run derives, the answer (the same token JSON, with the
yard's `channel_key` and a `voucher` beside it) sealed under that key. A confirmation
that does not hold is 403 `wrong_code` and counted as any wrong code
is; a step that is no run is 400 and no try; the device is recorded
with its key pinned, as a sealed device is. The full pin — suite,
encodings, confirmation and sealing rules — is
[users.md](users.md#enrolled-by-a-code). This covers only a code the
edge never saw: a member pairing opened from the app, whose code the
router reads and returns, is not covered by it.

The try limit is intended: five wrong codes end the open pairing, a code
cannot be guessed in five tries, and `yardr user device add` is unaffected,
so the operator either opens another pairing or adds the device directly.

A redemption the edge forwards carries one header more, `X-Edge-Presenter`,
the address of the signed-in account the edge resolved. The yard maps it to
a user through `web_jwt_users`. A mapped presenter may redeem only the
pairing opened for that user. A presenter mapped to another user, or an
unmapped presenter for a pairing whose user is mapped, is answered as a
wrong code is, 403 `{"refused": "wrong_code"}`, and counted with them. If
neither is mapped, the code redeems as without the header; the code is still
required. The edge sets the header and a device does not; the yard reads it
on this call and no other, and without it the code alone redeems
([users.md](users.md#enrolled-by-a-code)).

### A channel key registered in place

A device paired before the yard had a channel holds a token and pins no
channel key. It registers its own key once, in place, with the token it
holds ([the end-to-end design](design/2026-11-05-yardr-device-e2e.md),
section 3.4), by the call [`RegisterChannelKey`](#registerchannelkey):

```
POST <url>/user/call/RegisterChannelKey
Authorization: Bearer yardr-dev-…
{"channel_key": "<base64url of the device's 32-byte X25519 public key>"}
```

The yard pins the key on the device's record, records it as pinned in
place, and answers the device, the yard's `channel_key`, the yard
identity's `channel_signature` of it and the identity's `yard_key`.
`channel_signature` verifies against `yard_key` over the channel key, as
the pairing's `channel_signature` does (`yardkey.VerifyChannelKey`). From
then on the device handshakes with its key and calls sealed, as a device
paired by the QR's key does. The answer holds no voucher: the device asks
for one afterwards, sealed ([below](#a-registration-voucher)).

A device that registered but never got the answer, because it was lost on
its way back, sends the same call with the same key again. The yard answers
it with its keys as they stand. The record does not change and nothing is
pinned twice. The repeat grants nothing new: the answer is the yard's public
keys, which it gives every device that registers, and only this call is
carried plain, so no plain access follows from it. Another key, a device a
pairing pinned and a call that came sealed stay refused, as the table below
says.

It is the one plain device call the yard takes down the link from the edge
beside the pairing redemption, and it is taken on the yard's own listener
alike; the socket, which holds no device token, does not serve it. The edge
reads it, the token and the key that cross: an edge active at that one call
could put its own key in place of the device's, or of the yard's, and so
hold the device's channel, reading every call the device makes from then
on, undetected, until the device is re-paired by QR. An edge that only
logged the call cannot. So the device list says `sealed (in place)` of such
a device, against `sealed (paired)` for one that pinned its key at a pairing
(`channel_pinned` in `yardr user device list --json` is `in_place` or
`paired`). Re-pairing by QR lifts the label; it is never required. A yard
connected to the edge takes every secret from a device of the operator whose
call came sealed, one sealed in place included, so the label is what the
operator weighs before such a device gives the yard its secrets ([TLS is
yours](#tls-is-yours-and-the-clients-rule)); the device list says so under the
operator's devices sealed in place.

Refused, with the record unchanged, each as a call's error:

| error | when |
|---|---|
| `conflict` | the device pins a key already, whether a pairing or an earlier registration pinned it, and the call is not that registration repeated: another key, the same key of a device a pairing pinned, or a call that came sealed, which is from such a device. A key is registered once, so the call is no way back to plain |
| `conflict` | another device pins the key |
| `error` | the key is no base64url of 32 bytes |
| `error` | the yard cannot read or make its channel key, or read its identity key to sign it with; the message says which, and the device keeps calling as before |

A token of no device is 401 before any call, as for every path under
`/user/`.

### A registration voucher

A voucher is the yard's short statement that this user's device is
registering for push at this yard until an expiry. It is for the edge's push
relay to check against the yard's public key, which the edge holds from when
the yard enrolled ([edge.md](edge.md#connecting-a-yard)), in place of asking
the yard about the device's token: a device that calls through its channel
does not hand the edge that token. The yard gives one to a device that pinned
a channel key, in the answer that paired it ([above](#a-token-for-a-code))
and afresh whenever the device asks inside its channel. A device that pinned
none is never given one.

**Signed, not concealed.** A voucher states its user, its device, its yard
and its expiry in the open. The statement stands in the voucher as plain
text, base64url encoded and not encrypted, and the signature beside it
authenticates those four fields and conceals none of them: whoever carries a
voucher reads whose device is registering at which yard, and until when. The
relay must read exactly that, to check the signature against the yard's key
and to name the device its push rows stand for. A voucher holds nothing of
the device's token or channel key, and it opens nothing at the yard: sent as
the bearer to the listener it is 401.

**The bytes.** One string, `yardr-voucher-<statement>.<signature>`, the
statement and the signature each base64url without padding:

- the statement is five lines joined by a newline, with none at the end: the
  label `yardr push voucher v1`, the user, the device, the yard and the
  expiry as a decimal count of Unix seconds. The user is the `user` of
  [`/user/me`](#over-the-network), the device its `said_by` and the yard its
  `yard`. A field is not empty and holds no line break, and a statement is
  at most 1024 bytes;
- the signature is the ed25519 signature, by the yard's identity key, of the
  statement's bytes as they stand in the voucher.

To check one, take what follows the prefix, split it at the dot, decode both
halves strictly and verify the signature over the statement with the yard's
public key before reading anything in it; then read the five lines, refuse
any other count and any other label, and refuse the voucher at its expiry
and after it. The yard in the statement is the yard's word for itself and no
identity: a receiver binds a voucher to the yard whose key verified it, never
to that name. For the key whose seed is the 32 bytes 1, 2, … 32, whose public
half is `ebVWLo_mVPlAeLES6KmLp5AfhTrmlb7X4OORC60ElmQ`, the user `sam`, the
device `phone`, the yard `south` and the expiry 1794082500
(2026-11-07T20:15:00Z), the statement is

```text
yardr push voucher v1
sam
phone
south
1794082500
```

and the voucher is

```text
yardr-voucher-eWFyZHIgcHVzaCB2b3VjaGVyIHYxCnNhbQpwaG9uZQpzb3V0aAoxNzk0MDgyNTAw.dZsBs3v2aotlAKP5ZqYdlR4FVW9QIBKK5sjjgXnEWL_-QVfzz2F0F45LZZkCb_ia6lgJ_iISKfFYNbPP06UrDg
```

**How long it stands.** A voucher stands for ten minutes from when the yard
signed it. A device asks for one each time it registers, so one need only
outlast the way to that call. Removing a device recalls no voucher: it
lapses by itself, and a receiver reads the expiry in the voucher and assumes
no lifetime.

**Asking for one.**

```
POST <url>/user/push/voucher
```

is a call a device makes inside its channel, sealed to the yard as every call
of a device that holds one is (the envelope of [the end-to-end
design](design/2026-11-05-yardr-device-e2e.md), section 3.2), and no other.
A plain request, on the yard's own listener or down the link from the edge,
is 403 whatever token it carries: the edge read every token a device sent
before it held a channel, and a token must not mint a voucher. The call takes
no arguments; the voucher is for the user and device the channel proved,
whatever a body says. The answer is 200 `{"voucher": "yardr-voucher-…"}`
with `Cache-Control: no-store`. A device that was removed is refused as any
call on its session is, and one whose call was admitted before the removal
committed may be given a voucher that call's worth, which lapses as above. A
yard that cannot sign one, because it has no identity key it can read or a
name that holds a line break, answers 500, and answers a pairing with the
token and no voucher: the device asks again once the yard can.

### The stream of a device

`GET <url>/user/events?after=<seq>` is [the stream](#the-stream), every
event of the yard but the mail of others and without what a device is not
told ([above](#over-the-network)), one line each. Two things end it that
do not end the socket's:

- **The device was removed**, or its user. The stream is closed at once,
  before the event that says so is sent, and the token is 401 from then on.
  The yard also resolves a stream's token again every minute and closes the
  stream when it no longer resolves.
- **The device holds 16 streams already.** One more is answered 503 with
  `Retry-After`. Close one, or ask again after that many seconds.

A stream that ends for any other reason is opened again after the last seq
read, as on the socket.

A client that reaches the yard through the edge
([edge.md](edge.md#footplate-through-the-link)) gets an empty line while the
stream is idle: the edge writes one whenever 30 seconds pass with nothing
from the yard, since what stands in front of it cuts a response that sends
no bytes for longer. The yard's stream stays silent; the line is the edge's
alone, and no event. A client skips a line that is blank.

### TLS is yours, and the client's rule

yardr does not do TLS: the listener speaks plain HTTP, and a reverse proxy
or a tunnel of yours stands in front of it, as for linked yards
([peers.md](peers.md)). The yard cannot tell from the inside whether one
does, and a token sent in the clear is a token given away. So the rule is
the client's, which knows the address it was given: **a client refuses an
address that is `http://` unless its host is loopback** (`127.0.0.1`, `::1`,
`localhost`), and says why. It keeps the token in a file only its user
reads (mode 0600) or in the system's key store, never in a settings file.

A secret, an approval, the grant list, the teammates list, a removal
filing, a provider step, a code card's sign-in code, a session's screen, a depot's line and the yard's ready stages, the yard's providers and their recorded and current limits, the yard's groups and routes, the telemetry switch, a stage
file's or a prompt's save, a group's settings save, a route's change, a copy of a depot's flows, the messages a mapping card holds and
a webhook delivery's body are what the yard holds
to this itself, as far as it can see.
[`GiveSecret`, `ApproveAsk`, `ApproveSetup`, `SourceGrants`, `Teammates`,
`UninviteTeammate`, `ProviderStep`, `LoginCode`, `SessionScreen`, `Line`, `ReadyStages`, `Providers`, `ProviderStatus`, `Limits`, `Groups`, `Routes`, `TelemetryShow`, `TelemetrySet`,
`PutStageFile`, `PutPrompt`, `PutGroupSettings`, `PutRoute`, `CopyRepoFlows`, `IdentityHeldPayloads` and
`HookPayload`](#for-the-operator-alone) are taken only from a request
that reached the listener from the yard's own machine, where the proxy or
tunnel that ends TLS stands (or a client on that machine) — the two
approvals, `SessionScreen`, `Line`, `ReadyStages`, `Providers`, `ProviderStatus`, `Limits`, `Groups`, `Routes`, the teammates
calls, `LoginCode` (sealed or plain, as the code of a harness login is given), `IdentityHeldPayloads` and `HookPayload` also down the link from
the edge, `PutStageFile`, `PutPrompt`, `PutGroupSettings`, `PutRoute` and `CopyRepoFlows` there on a hosted yard and, on any
other, when the call came sealed, and `GiveSecret` there for every secret on a
hosted yard and, on any
other, for every secret when the call came sealed from the operator's device and
for the code of a harness login alone when it came plain, and on either from a
member's own device the code of their own sign-in when the call came sealed and
their own Google sign-in when the call came sealed from a device paired with
the QR, `ApproveSetup` with the account typed being a secret there too
([edge.md](edge.md#footplate-through-the-link)) — and never from one whose
proxy says it came in plain (`X-Forwarded-Proto: http`; the header is read
for a no and never for a yes). Any other is refused with
the code `error`, in words that name the reason and say what may have
crossed a network in the clear: `GiveSecret` carries its value, and every
call carries the operator's device token. A reply may carry the grant list,
a session's screen (`SessionScreen`), the teammates, a removal filing, the
telemetry preview, the messages a mapping card holds or a delivery's body. A proxy on another machine that passes requests on to the
yard in plain HTTP is refused so: from there to the yard the value and the
token would be readable. An approval holds no secret of its own; it is held
to the rule so that a token read off a network cannot have a command of the
operator's run from wherever it was read. The grant list holds none either
and approves nothing; it is held to the rule because the operator's device
token goes with the request. A session's screen can show what an agent
printed, a secret among it, so `SessionScreen` is held to the rule for what
the screen carries, and crosses the link as an approval does. A depot's line
carries a group's `cmd` and its prompts whole, so `Line` is held to the rule
for what the line carries, and crosses the link as an approval does. Ready stages
carry their stage text and agent role text too, so `ReadyStages` is held to the
same rule and crosses the link as an approval does. The teammates
list and a removal filing hold none either and approve nothing; they are held
to the rule for the same reason, and cross the link as an approval does. So do
`IdentityHeldPayloads` and `HookPayload`: what they answer is a stranger's
message, or a delivery's body whoever sent it, which the yard keeps from every
agent and from every device but the operator's. A call that came down the link
plain lets the edge read the reply, with the token that made it; one that came
sealed ([edge.md](edge.md#footplate-through-the-link)) the edge cannot read. A
plain call there is taken all the same, as a session's screen is, so the
operator reads a held message on a paired device through an edge they trust
with it. `Providers`, `ProviderStatus` and `Limits` hold no secret and approve nothing
either, and cross the link as a session's screen does: the board names the
harness kinds, groups and models the yard runs. `ProviderStatus` and `Limits`
hold the usage windows of the operator's subscriptions and the words of a
limits command that failed, which begin with the command that was run. A plain call lets the edge
read them with the token that made it; one that came sealed it cannot. `Groups`
and `Routes` hold none either, and cross the link the same way. What a group's
`config` names is the operator's to read: a script's command, the file its
prompt is read from and the path of its env file, never what that file holds.
So the two are held to the rule as `Line` is. A
save of a stage file and a copy of a depot's flows hold no secret and approve
nothing, but they write what every bead of a flow is then shown, and the
operator's device token goes with the request. They are held to the rule for
that reason. Down the link from the edge a hosted yard takes them, since its
service runs the edge. Any other yard takes them only when the call came
sealed: the edge reads the token of a plain call, and with it could rewrite
what the yard's agents are told. A plain call there is refused. The refusal
names the two fixes, a sealed device (pairing the device with the QR makes one)
and the yard's own machine, and says the token crossed in plain, so the device
is to be removed and added again (`yardr user device rm`). The
telemetry preview and switch follow the grant list's rule: neither crosses
the yard link, the preview may be read from the router's peer over https, and
the switch cannot be changed there, as approvals cannot. The hosted browser
control uses the separate `web` link and the JWT-authenticated view, acting
as the mapped yard user. Every
other call is served wherever it comes from, as before. The three that
open, read and end a pairing, `DevicePairOpen`, `DevicePairState` and
`DevicePairClose`, and `Prime`, which reads a crew member's role and a
depot's rules, are the socket's alone: the listener answers each as a
method the yard does not have, to a device of the operator too, so the
rule above has no request of theirs to hold.

Down the link from the edge `GiveSecret` is taken from a device of the
operator, and which asks it is taken for depends on the yard and on whether the
call came sealed. A hosted yard, whose `hosted` setting is `true` (the
provisioner writes it when it makes the yard,
[configuration.md](configuration.md#settings)), takes it for every secret ask,
sealed or plain: the service runs the edge and the machine the yard lives on,
and the person has no shell there to answer at. Any other yard takes it for
every secret ask when the call came sealed, inside the channel of a device that
pinned a key at a pairing or in place ([a channel key registered in
place](#a-channel-key-registered-in-place); the envelope is [the end-to-end
design](design/2026-11-05-yardr-device-e2e.md), section 3.2), which the edge
carries and cannot open: a source's credential, an API key, a hook's signing
secret, an address, a login code that is a user's own (`secret.as`), and every
name an ask wants at once. The body is not read to tell, beyond what serving the
call reads, as on a hosted yard, and the store decides who may give what with the
device's user as the actor. A device sealed in place registered its key in the
clear with its token, so an edge active at that one call could sit in the middle
of every call after it, and the yard cannot tell; it is taken as sealed all the
same, and pairing the device again with the QR lifts that. What a device so held,
or a stolen one, can do is supply and never read: with an ask pending it can
overwrite the credential asked for, point an address-like secret at one of its
own (a webhook's URL is the sharp case) or swap the application a minted
credential is made from.

A call that came plain is taken on any other yard for one ask: the daemon's ask
for the code a harness login waits for
([crew.md](crew.md#the-yard-leads-a-harnesss-login)). It is a secret ask with
`secret.login` set and `secret.env` of `["INPUT"]`, and with `secret.source`
empty and none of `secret.hook`, `secret.harness`, `secret.user`,
`secret.crew` and `secret.as` beside it. The code is used once, within
minutes, and the yard hands it to the waiting login in its memory and keeps
it nowhere. To know which ask a call names, such a yard reads the body of a
plain giving, so it has its body read before it is refused, and nothing of
what is found is said back. Every other secret in a plain call down its link
from the operator's device, an API key and a login code that is a user's own
(`secret.as`) among them, is refused with the code `error`, in words that say
the secret does not cross the edge in a call that is not sealed, and name the
two fixes: a sealed device, which pairing the device with the QR makes, and the
yard's own machine.

On either yard a device of a user who is not the operator is taken `GiveSecret`
down the link for two asks: that user's own login input, the code their own
sign-in page shows ([users.md](users.md#the-record)), and that user's own
Google sign-in ([google.md](google.md#step-1-the-gws-login)). The login input
is taken only when the call came sealed, inside the channel of a device that
pinned a key at a pairing or in place ([a channel key registered in place](#a-channel-key-registered-in-place);
the envelope is [the end-to-end design](design/2026-11-05-yardr-device-e2e.md),
section 3.2), which the edge carries and cannot open. The ask is one with
`secret.login` set, `secret.as` the caller, and `secret.env` of `["INPUT"]`,
and nothing else of `secret` set: the whole of the ask is compared, so a field
it gains later is not taken until this says so. The body is read for the ask it
names, as for the operator's, and carries only that ask's values. The code is
used once, within minutes, and the yard hands it to the waiting login, the
user's own, in its memory and keeps it nowhere. The Google sign-in is an ask
with `secret.google` set, `secret.as` the caller, and `secret.env` of
`["GOOGLE_CREDENTIALS"]`, and nothing else of `secret` set beside its scopes:
the whole of the ask is compared, as the login's is. It is taken only when
the call came sealed from a device paired with the QR: a device sealed in
place does not carry it, since the export is a refresh token that is written
to disk and lasts, where the code is used once and kept in memory, and
pairing the device again with the QR lifts that. The body carries only that
ask's values, the pasted output of `gws auth export --unmasked`, whose bare
line breaks the store strips before it checks the export and writes it,
mode 0600, to the account's credentials file. A Google giving that came plain or from a device sealed in place is refused
with the code `error` in its own sentence naming the QR-paired device and
the terminal command (`yardr bead answer <bead> <ask> --secret`), and never
the operator, who is refused that giving (a plain call adds that the edge
saw what was sent with it; a sealed one drops that). A plain login-code
giving and every other secret of such a device, sealed or not, is refused
with the code `error` and one sentence, the same on a hosted yard and on
any other: a secret from a member's device does not cross the edge, except
the code of their own sign-in from a sealed device, and the operator gives
the rest, on the yard's machine, from their own sealed device, or from any
paired device of theirs where the yard is hosted. A
giving that is taken is held to the approvals' rule there: when the edge says
the device reached it in plain HTTP, it is refused as they are.

`ApproveSetup` carries a secret when it types the account (`values`), and is
held to the same rule down the link. A hosted yard takes it whole. Any other
yard takes it without `values`, a candidate taken (`account`) or the account
kept (neither), which hold no secret, and refuses it with `values` in the
words that send the person to the yard's own machine
(`yardr bead answer <bead> <ask> <n> --secret`), sealed or plain: sealing the
device does not make a typed account cross. It reads the body to
tell, as it does for a giving, and a body it cannot read as the arguments of
the call is refused so too. A client does not offer to type a setup's account
down the link of a yard that is not hosted: it says "answer it at the yard".
The refusal comes after the request has crossed, so it cannot keep the edge
from having read what was sent; its words say so for a call that came plain, as
they do for a giving.

A hosted yard takes `GiveSecret`, `SourceGrants`, `SessionScreen`,
`Teammates`, `UninviteTeammate`, `TelemetryShow`, `IdentityHeldPayloads` and
`HookPayload` from one peer besides
its own machine: its router, the address the `router_addr` setting names,
when the request says it came to the router over https
(`X-Forwarded-Proto: https`). On that network the router is the only such
peer. The header is read for a yes here, as it is read for a no from the
yard's own machine: without it, or saying anything but https, the call is
refused as from any other machine. From the router's peer `ApproveAsk`,
`ApproveSetup`, `TelemetrySet`, `PutStageFile`, `PutPrompt`, `PutGroupSettings`, `PutRoute` and `CopyRepoFlows` are refused
as from anywhere else: down the link from the edge the approvals are taken,
and the save and the copy as above, from the router never, and the switch is
changed from neither.

Where a proxy stands in front for devices alone, let it pass `/user/` and
nothing more: the listener also serves `/hooks/` and `/peers/`. A header a
proxy adds to say who is calling (`X-User`, `X-Forwarded-For`) is not read:
the token is the only thing that says who a request is.

## The calls

<!-- calls: made by the test of internal/rpc from what a yard answers, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/rpc -run TestAPIDoc writes it again -->

### `Head`

The seq of the newest event, `0` in a yard that has none. Read it before the rest, then follow the stream from after it: what happens while you read comes again from the stream.

```
POST /call/Head
{}

{
  "result": 209
}
```

| field of the result | type | |
|---|---|---|
| `(the result)` | number | the seq |

### `Settings`

The yard's operator setting, when set, its description in the operator's words, and its caps on a file; to the devices of an operator, also the operator's words to their agents and whether the yard is a hosted one. `yardr chat` reads the operator only to name them when the current name is not a user of the yard; a client can omit this call when it already knows who it is for and sends no file.

```
POST /call/Settings
{}

{
  "result": {
    "blob_max_bytes": "8388608",
    "files_max": "64",
    "hosted": "false",
    "operator": "jo",
    "operator_note": "I read diffs, not prose",
    "operator_style": "show",
    "yard_description": "The yard where the south team keeps its work."
  }
}
```

| field of the result | type | |
|---|---|---|
| `operator` | string, may be absent | the user name of the operator an ask with no `--to` goes to (one of the users whose role is `operator`); absent when the yard has not set one |
| `operator_style` | string, may be absent | how the operator asked agents to work with them: `guide`, `show`, `work` or `report`; absent when the operator has not set one, and to a device of any user who is not an operator |
| `operator_note` | string, may be absent | the one line the operator asked agents to know about them; absent as `operator_style` is |
| `hosted` | string, may be absent | `true` where the yard is a hosted one, which the hosting service made and runs (its provisioner writes it when it makes the yard, [configuration.md](configuration.md#settings)); `false` or absent where its operator runs the yard. Absent too to a device of any user who is not an operator, whatever the yard is. Only `true` says the yard is hosted |
| `yard_description` | string, may be absent | the yard's description in the operator's words, two or three sentences; absent when the operator has not set one |
| `blob_max_bytes` | string, may be absent | the most bytes `PutBlob` takes, and the most a file may be that is put with `PutBlobPart`, a whole number in a string; absent when the yard has not set one, and the cap is then 8388608 (8 MiB) |
| `files_max` | string | how many files one mail or note may carry, a whole number in a string; the yard's own count, so a client needs no copy of the number |

The operator's words are what every session of an agent reads when it starts (`yardr prime`), so the socket tells them to whoever calls, and every other setting with them. Over the network a device is told these keys alone: the words and `hosted` to a device of an operator and to no other, and to none in a yard with no operator; `yard_description` to every device. A `setting_changed` in a device's stream has its `value` only for a key the device is told; for any other it has the `key` and no `value`.

`hosted` is how a client down the link from the edge learns which yard it has reached: a hosted yard takes `GiveSecret` there from the operator's device for every secret, and any other yard for every secret when the call came sealed and for a harness login's code alone when it came plain; either takes a member's own sign-in code from their sealed device and a member's own Google sign-in from their device paired with the QR ([TLS is yours](#tls-is-yours-and-the-clients-rule)).

### `Users`

The users of the yard, by name and role.

```
POST /call/Users
{}

{
  "result": [
    {
      "name": "hal",
      "cursor": 177,
      "notification_cursor": 177
    },
    {
      "name": "jo",
      "role": "operator",
      "cursor": 0,
      "notification_cursor": 0
    },
    {
      "name": "sam",
      "cursor": 176,
      "notification_cursor": 176
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].name` | string | the name mail to the user is addressed to |
| `[].role` | string, may be absent | the user's role: `operator` or `member`; absent reads as `member` |
| `[].cursor` | number | the user's mail is read through this seq |
| `[].notification_cursor` | number | the same for the user's notifications |

The reply carries each user whole, as `curl` shows it, but only the table above is promised. The rest is yardr's own, and a client ignores what it does not know. Over the network a device is sent the records without two fields of the operator's configuration: `env_file`, the file the user's address is read from, and `last_push.error`, the words of a send that found that file unfit, which name it. That holds for the user's own device too. A device of an operator is sent both ([over the network](#over-the-network)).

### `GetUser`

One user. It is how a client learns whether the name it runs as is a user of the yard (see [Who you are](#who-you-are)): one that is not is answered with the error `not-found`.

| argument | type | |
|---|---|---|
| `name` | string | the user |

```
POST /call/GetUser
{"name":"jo"}

{
  "result": {
    "name": "jo",
    "role": "operator",
    "cursor": 0,
    "notification_cursor": 0
  }
}
```

| field of the result | type | |
|---|---|---|
| `name` | string | the name |
| `role` | string, may be absent | the user's role: `operator` or `member`; absent reads as `member` |
| `cursor` | number | the user's mail is read through this seq |
| `notification_cursor` | number | the same for the user's notifications |

The record is the one [`Users`](#users) lists, and it is sent as `Users` sends it: over the network without `env_file` and `last_push.error`, unless the device is an operator's. A device that is no operator's gets its own record without them too.

### `Crew`

The crew, running or not, by name.

```
POST /call/Crew
{}

{
  "result": [
    {
      "name": "signalman",
      "enabled": true,
      "model": "sonnet",
      "kind": "claude",
      "state": "running",
      "status": "idle",
      "login_screen": true,
      "login_led": true,
      "started_at": "2026-10-08T09:30:00Z"
    },
    {
      "name": "yardmaster",
      "enabled": true,
      "model": "opus",
      "kind": "claude",
      "state": "running",
      "status": "working",
      "started_at": "2026-10-08T09:30:00Z"
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].name` | string | the name mail to the crew member is addressed to |
| `[].enabled` | bool | whether the yard keeps a session of it running |
| `[].state` | string | `stopped`, `running` or `failed` |
| `[].status` | string, may be absent | what a running session does, as the daemon last saw it: `working`, `idle`, `blocked` (it waits at a prompt only a person in its pane can answer) or `unknown`; absent when none runs or the daemon has not looked yet |
| `[].started_at` | time, may be absent | when the running session started |
| `[].model` | string, may be absent | the model its config names; absent when it names none, and the harness's own is then used |
| `[].kind` | string, may be absent | the harness kind its config names (`claude`, `codex`, ...); absent when it names none, and the yard's `default_kind` is then used |
| `[].login_screen` | bool, may be absent | `true` while the running session sits at its harness's login screen, where it reads no mail until the harness is logged in; `status` may read `idle` or `blocked` there, and a client says "not logged in" instead, as `yardr chat` does. Absent while it does not, and while no session runs |
| `[].login_led` | bool, may be absent | `true` while the yard leads a login for the session: it asked the operator how to log in, and the operator answers at their asks ([`UserAsks`](#userasks)) until the login is made and the session starts again. Absent otherwise. Only the session the yard asked for says it: another session of the same harness at its screen is logged in by the same login, and says only `login_screen` |

Mail to a crew member that is not running is kept, and read when it next starts. A session at its harness's login screen reads none either: `login_screen` says it, and `login_led` that the yard leads the login. Both change with no change to the crew member's definition: read `Crew` again on a `crew_login` event, as on any other whose kind begins `crew_`.

The reply carries each crew member whole, as `curl` shows it, but only the table above is promised. `model` and `kind` are what a client reads of the config. The rest is yardr's own, and a client ignores what it does not know. Over the network a device is sent the records without the operator's configuration: `dir`, the directory the crew member runs in; every key of `config` but `kind`, `model`, `provider`, `trust`, `greet`, `for`, `open_threads`, `set_state` and `mail_peers`, which leaves out the files and commands it names; and the handles of its sessions (`handle`, `starting` and `left`, in the member and in each of its `conversations`), which name that directory too. A device of an operator is sent all of it ([over the network](#over-the-network)).

### `GetCrew`

One crew member, as `Crew` lists it; the error `not-found` for a name the crew does not have.

| argument | type | |
|---|---|---|
| `name` | string | the crew member |

```
POST /call/GetCrew
{"name":"yardmaster"}

{
  "result": {
    "name": "yardmaster",
    "enabled": true,
    "model": "opus",
    "kind": "claude",
    "state": "running",
    "status": "working",
    "started_at": "2026-10-08T09:30:00Z"
  }
}
```

```
POST /call/GetCrew
{"name":"signalman"}

{
  "result": {
    "name": "signalman",
    "enabled": true,
    "model": "sonnet",
    "kind": "claude",
    "state": "running",
    "status": "idle",
    "login_screen": true,
    "login_led": true,
    "started_at": "2026-10-08T09:30:00Z"
  }
}
```

| field of the result | type | |
|---|---|---|
| `name` | string | the name mail to the crew member is addressed to |
| `enabled` | bool | whether the yard keeps a session of it running |
| `state` | string | `stopped`, `running` or `failed` |
| `status` | string, may be absent | what a running session does, as the daemon last saw it: `working`, `idle`, `blocked` (it waits at a prompt only a person in its pane can answer) or `unknown`; absent when none runs or the daemon has not looked yet |
| `started_at` | time, may be absent | when the running session started |
| `model` | string, may be absent | the model its config names; absent when it names none, and the harness's own is then used |
| `kind` | string, may be absent | the harness kind its config names (`claude`, `codex`, ...); absent when it names none, and the yard's `default_kind` is then used |
| `login_screen` | bool, may be absent | `true` while the running session sits at its harness's login screen, where it reads no mail until the harness is logged in; `status` may read `idle` or `blocked` there, and a client says "not logged in" instead, as `yardr chat` does. Absent while it does not, and while no session runs |
| `login_led` | bool, may be absent | `true` while the yard leads a login for the session: it asked the operator how to log in, and the operator answers at their asks ([`UserAsks`](#userasks)) until the login is made and the session starts again. Absent otherwise. Only the session the yard asked for says it: another session of the same harness at its screen is logged in by the same login, and says only `login_screen` |

The record is the one [`Crew`](#crew) lists, and it is sent as `Crew` sends it: over the network without `dir`, the files and commands of `config` and the handles of its sessions, unless the device is an operator's.

### `Peers`

The linked yards, by name, each with the roster it last said: whom of that yard this one may see and write to. A client lists each entry as `<name>@<peer>`, which is what `Conversation` and the events call them.

```
POST /call/Peers
{}

{
  "result": [
    {
      "name": "north",
      "send": ["mail"],
      "receive": ["ask", "mail"],
      "trust": {
        "josephine": "jo"
      },
      "said": {
        "roster": [
          {
            "name": "clerk",
            "kind": "crew",
            "role": "Keeps the books",
            "mail": true
          },
          {
            "name": "josephine",
            "kind": "user",
            "mail": true
          }
        ],
        "at": "2026-10-08T09:30:00Z"
      }
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].name` | string | this yard's name for the link: the `<peer>` of an address |
| `[].send` | array of string | the kinds of message the link carries out; mail can be written to the peer's roster only when `mail` is among them |
| `[].receive` | array of string | the kinds it takes in |
| `[].said` | object, may be absent | what the peer last said of itself; absent for a yard that has not said, which exposes nobody |
| `[].said.at` | time | when this yard heard it |
| `[].said.roster` | array, may be absent | whom the peer exposes; absent when nobody |
| `[].said.roster[].name` | string | the `<name>` of the address |
| `[].said.roster[].kind` | string | `crew` or `user` |
| `[].said.roster[].role` | string, may be absent | one line of what they do, in the peer's words: text from another yard, to be shown as text and nothing else |
| `[].said.roster[].mail` | bool | whether the peer's side of the link takes mail for them |
| `[].trust` | object, may be absent | the names of the peer's roster the operator trusts as a user of this yard (`yardr peer allow north --trust josephine@north=jo`, [peers.md](peers.md#trusting-a-name-as-a-person-of-this-yard)): each key a `<name>` of the roster, its value, a string, the user. Mail from `<name>@<peer>` is that user speaking, and [`Conversation`](#conversation) with the user has it ([chat.md](chat.md#a-name-trusted-as-a-user-of-this-yard)). Absent when the link trusts nobody |

A roster changes with no event of its own, and so does `trust`: read `Peers` again on any event whose kind begins `peer_`. That is `peer_allowed` when the operator gives or takes a grant and `peer_trust_dropped` when the peer's roster has the name no more. A grant also goes with its user, on `user_removed`.

The reply carries the link whole, as `curl` shows it: `reach` ([a user's asks are also sent to the name](peers.md#reach-a-users-asks-are-also-sent-to-the-name)), `key`, the counts and the rest are in it too, but only the table above is promised. The rest is yardr's own, and a client ignores what it does not know.

### `UserInbox`

The mail to a user: the unread, oldest first, then the read, newest first. Only the user reads their inbox, and an operator reads any user's.

| argument | type | |
|---|---|---|
| `name` | string | the user |
| `limit` | number | at most this many letters, the unread first; `0` is all |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |

```
POST /call/UserInbox
{"name":"jo","limit":10,"actor":"jo"}

{
  "result": {
    "mail": [
      {
        "seq": 14,
        "at": "2026-10-08T09:30:00Z",
        "from": "yardmaster",
        "to": "jo",
        "text": "The shed is painted. Shall I land it?",
        "read": false,
        "reactions": [
          {
            "from": "jo",
            "emoji": "👍"
          }
        ],
        "files": [
          {
            "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
            "type": "image/png",
            "bytes": 70,
            "name": "shed.png"
          }
        ]
      },
      {
        "seq": 52,
        "at": "2026-10-08T09:30:00Z",
        "from": "josephine@north",
        "to": "jo",
        "text": "I am at the other machine until four.",
        "read": false,
        "as": "jo"
      }
    ],
    "unread": 2,
    "last": 52,
    "from": ["yardmaster", "josephine@north"]
  }
}
```

| field of the result | type | |
|---|---|---|
| `mail[].seq` | number | the seq of the mail's event: what an acknowledgement goes through, and what `after` is compared with |
| `mail[].at` | time | when it was sent |
| `mail[].from` | string | the sender: a crew member, a user, or `<name>@<peer>` |
| `mail[].to` | string | the receiver, as `from` |
| `mail[].text` | string | the mail |
| `mail[].read` | bool | whether its receiver acknowledged it |
| `mail[].reactions` | array, may be absent | the parties' emoji on the mail, by who put them, as [`React`](#react) put them; absent on mail without any |
| `mail[].reactions[].from` | string | who put it: the sender or the receiver |
| `mail[].reactions[].emoji` | string | which of 👍 👎 ❤️ 🎉 👀 ✅ it is |
| `mail[].as` | string, may be absent | on mail from `<name>@<peer>` only: the user of this yard the link trusted that name as when the mail came, to be shown behind the sender, `josephine@north (as jo)`; absent on any other mail. Whom the links trust now is `trust` of [`Peers`](#peers) |
| `mail[].files` | array, may be absent | the files the mail carries, each an image, a page or a file, in the order it was sent with them; absent on mail without any |
| `mail[].files[].hash` | string | the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes |
| `mail[].files[].type` | string | what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page |
| `mail[].files[].name` | string, may be absent | the file's base name as the sender gave it; absent on a paste and on a letter from before names |
| `mail[].files[].bytes` | number | how many bytes it is |
| `unread` | number | all the unread, shown or not |
| `last` | number | the seq of the newest unread, `0` when none is |
| `from` | array of string | who the unread are from, in the order they first wrote |

### `PutBlob`

Gives the yard a file, so that mail or a note can carry it. `Mail`, `MailPeer` and `AddNote` name files by the hash this answers, each with a name; `yardr bead note --file` attaches a blob to a note. The bytes go in the JSON of the call, in base64. What kind it is is read from the bytes themselves: a PNG or a JPEG is an image, HTML a page, anything else a file. One over the yard's cap is refused (`blob_max_bytes` of `Settings`). The yard keeps a file once, under the SHA-256 of its bytes: putting the same bytes again answers the same and stores nothing new. A file no mail or note names is removed by `yardr store prune`, though not within an hour of being put, so put it when the mail or note is about to be written, and put it again when that was longer ago.

| argument | type | |
|---|---|---|
| `data` | string | the file's bytes, in base64 (the standard alphabet, padded) |

```
POST /call/PutBlob
{"data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="}

{
  "result": {
    "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
    "type": "image/png",
    "bytes": 70
  }
}
```

| field of the result | type | |
|---|---|---|
| `hash` | string | the file's name: the SHA-256 of its bytes, in hex |
| `type` | string | what the bytes say |
| `bytes` | number | how many bytes it is |

### `PutBlobPart`

Gives the yard a file in parts, each part one call, as `PutBlob` gives it whole. A client uses it when a whole `PutBlob` would pass 1 MiB, which is the bound on a call through the edge: `PutBlob` carries the file in base64, a third larger than the file, in one call. A file of up to the yard's cap (`blob_max_bytes` of `Settings`) goes in parts of at most 384 KiB of raw bytes, which leaves room for the base64 and the link's frame. Every part names the file by the SHA-256 of the whole of it and its size, and says where it starts in it.

| argument | type | |
|---|---|---|
| `hash` | string | the SHA-256 of the whole file, in lowercase hex: the name `PutBlob` would answer for its bytes |
| `bytes` | number | how many bytes the whole file is, from 1 to the yard's cap; the same in every part of it |
| `offset` | number | where this part starts in the file, from 0 |
| `data` | string | this part's bytes, in base64 (the standard alphabet, padded); at most 384 KiB of them |

```
POST /call/PutBlobPart
{"hash":"497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581","bytes":70,"offset":0,"data":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQQ=="}

{
  "result": {
    "received": 40
  }
}
```

```
POST /call/PutBlobPart
{"hash":"497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581","bytes":70,"offset":40,"data":"VHjaY2Rg+F8PAAKHAYDrR7qSAAAAAElFTkSuQmCC"}

{
  "result": {
    "received": 70,
    "blob": {
      "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
      "type": "image/png",
      "bytes": 70
    }
  }
}
```

| field of the result | type | |
|---|---|---|
| `received` | number | how many bytes of the file the yard holds from its start, which is where the next part starts |
| `blob` | object, may be absent | the file as `PutBlob` answers for it, with the part that makes the file whole; absent in the answer to any other part |
| `blob.hash` | string | the file's name: the SHA-256 of its bytes, in hex |
| `blob.type` | string | what the bytes say |
| `blob.bytes` | number | how many bytes it is |

The yard keeps what it is sent of a file, for each user and hash, until the file is whole. A part that starts where the bytes it holds end is added to them. A part that lies within them is a resend: it is answered with how many the yard holds and nothing is written, so a part sent again after its answer was lost does no harm. A part with no `data` is a resend too, and is how a client asks where the yard is: send one at `offset` 0. Any other part is refused, with the number of bytes held in the words, and the client sends the part that starts there. A part that would run past `bytes` is refused. A file over the yard's cap is refused at its first part, in the words `PutBlob` refuses one in.

When the bytes held are the whole file, the yard checks their SHA-256 against `hash`. If they differ, the yard drops what it held of the file and refuses the part, and the client sends the file again from `offset` 0. If they match, the file is kept as [`PutBlob`](#putblob) keeps one, its kind read from the bytes, and the answer carries its `blob`. A file no mail or note names is pruned, though not within an hour of the last part. What the yard holds of a file that no part has been added to for an hour is removed, and the client then sends it again from `offset` 0.

A yard from before `PutBlobPart` answers it as a method it does not have (`no such method`), and a client has no way there to put a file past 1 MiB through the edge.

### `Mail`

Sends mail to a crew member or a user of this yard. It answers nothing; the mail is then a `mail` event in the stream. A text over one mail's size is sent as numbered mails, each led by a line `(1/3)` that says which of how many it is, as [`yardr chat`](chat.md#a-long-text) sends a long text; past 16 mails it is refused.

| argument | type | |
|---|---|---|
| `to` | string | the receiver's name |
| `text` | string | the mail; a text over 4096 bytes is sent as numbered parts, up to 16 (about 64 KB). It may be empty when the mail carries a file |
| `actor` | string | who sends it: the user's name |
| `files` | array of object | the files the mail carries, at most 64: each `{hash, name}`, the hash as `PutBlob` answered it with the file's base name. Left out, the mail carries none. One the yard does not hold, or a name no letter may carry, refuses the mail. On a text sent as several mails, the files go with the first alone |
| `on` | string | one short line from the sending client of what its window showed as the mail was written, such as `Line · footplate · default · review`; every reader shows it behind the sender, after `via`: `jo (via phone) (on Line · footplate · default · review)`. Left out, the mail says nothing of the kind. The yard records it and decides nothing by it: a line break in it becomes a space and a parenthesis a bracket, so that it cannot close the mark it stands in and open another, and one over 200 bytes is dropped while the mail still goes. On a text sent as several mails, each carries it |

```
POST /call/Mail
{"to":"yardmaster","text":"Thanks. Land it.","actor":"jo","on":"Line · footplate · default · review"}

{}
```

```
POST /call/Mail
{"to":"yardmaster","text":"Paint the fence like this.","actor":"jo","files":[{"hash":"497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581","name":"fence.png"}]}

{}
```

### `MailPeer`

Queues mail to one of a linked yard, `<to>@<peer>`. It is refused when the link does not carry mail out. The answer is the message as it waits in the outbox for the peer.

| argument | type | |
|---|---|---|
| `to` | string | the receiver's name in the peer's yard |
| `peer` | string | this yard's name for the link |
| `text` | string | the mail |
| `actor` | string | who sends it: the user's name |
| `files` | array of object | the files the mail carries, each `{hash, name}` as for `Mail`; `text` may then be empty. Each crosses to the peer as a message of kind `file` before the mail. Refused, with nothing queued, when the link does not carry `file` out, when the peer's yardr has not said it understands `file`, and when a file is over `peer_file_max_bytes` |

```
POST /call/MailPeer
{"to":"clerk","peer":"north","text":"Is the ledger closed?","actor":"jo"}

{
  "result": {
    "peer": "north",
    "kind": "mail",
    "at": "2026-10-08T09:30:00Z"
  }
}
```

| field of the result | type | |
|---|---|---|
| `peer` | string | the link it waits for |
| `kind` | string | `mail` |
| `at` | time | when it was queued |

Where it stands afterwards is `delivery` in the conversation.

### `React`

Puts the party's reaction on the mail `seq`: one of 👍 👎 ❤️ 🎉 👀 ✅, or `""` to take it away. Only the letter's sender or receiver may react, and only mail its sender wrote takes one. One party holds one reaction: a new one replaces the old one. It answers nothing; the reaction is then a `reaction` event in the stream, and `reactions` on the letter in [`UserInbox`](#userinbox) and [`Conversation`](#conversation).

| argument | type | |
|---|---|---|
| `seq` | number | the seq of the mail's event |
| `emoji` | string | one of 👍 👎 ❤️ 🎉 👀 ✅; `""` takes the party's reaction away |
| `actor` | string | who reacts: the user's name |

```
POST /call/React
{"seq":14,"emoji":"🎉","actor":"jo"}

{}
```

### `Conversation`

The mail between two parties, both directions, oldest first: what `yardr mail --with <name>` prints. A user of this yard has one history, whatever name they wrote under: when a party is a user, the conversation has also the mail between the other party and each name of a linked yard that the link [trusts as that user](peers.md#trusting-a-name-as-a-person-of-this-yard), in the same order and the same pages, so a client joins nothing itself. Asking again with the last seq seen costs what is new. A long conversation is read from its newest end, a page at a time: with `limit` alone first, then with `limit` and, as `before`, the `seq` of the oldest letter of the page before, for as long as the reply says `more`.

| argument | type | |
|---|---|---|
| `a` | string | one party: the user |
| `b` | string | the other: a crew member, a user, or `<name>@<peer>` for one of a linked yard. As `<name>@<peer>` it is the mail with that address alone, trusted or not |
| `after` | number | leave out what is not newer than this seq; `0` for all |
| `limit` | number | at most this many: the newest of what `after` and `before` leave, oldest first as ever; `0` for all |
| `before` | number | leave out what is not older than this seq; `0` for none left out |

```
POST /call/Conversation
{"a":"jo","b":"yardmaster","after":0}

{
  "result": [
    {
      "seq": 14,
      "at": "2026-10-08T09:30:00Z",
      "from": "yardmaster",
      "to": "jo",
      "text": "The shed is painted. Shall I land it?",
      "read": false,
      "reactions": [
        {
          "from": "jo",
          "emoji": "🎉"
        }
      ],
      "files": [
        {
          "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
          "type": "image/png",
          "bytes": 70,
          "name": "shed.png"
        }
      ]
    },
    {
      "seq": 37,
      "at": "2026-10-08T09:30:00Z",
      "from": "jo",
      "to": "yardmaster",
      "text": "On the train. Land the shed when it is green.",
      "read": false,
      "via": "phone",
      "on": "Line · footplate · default · review"
    },
    {
      "seq": 61,
      "at": "2026-10-08T09:30:00Z",
      "from": "josephine@north",
      "to": "yardmaster",
      "text": "And the fence after the shed.",
      "read": false,
      "as": "jo"
    },
    {
      "seq": 210,
      "at": "2026-10-08T09:30:00Z",
      "from": "jo",
      "to": "yardmaster",
      "text": "Thanks. Land it.",
      "read": false,
      "on": "Line · footplate · default · review"
    },
    {
      "seq": 211,
      "at": "2026-10-08T09:30:00Z",
      "from": "jo",
      "to": "yardmaster",
      "text": "Paint the fence like this.",
      "read": false,
      "files": [
        {
          "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
          "type": "image/png",
          "bytes": 70,
          "name": "fence.png"
        }
      ]
    }
  ]
}
```

```
POST /call/Conversation
{"a":"jo","b":"yardmaster","limit":2}

{
  "result": [
    {
      "seq": 210,
      "at": "2026-10-08T09:30:00Z",
      "from": "jo",
      "to": "yardmaster",
      "text": "Thanks. Land it.",
      "read": false,
      "on": "Line · footplate · default · review"
    },
    {
      "seq": 211,
      "at": "2026-10-08T09:30:00Z",
      "from": "jo",
      "to": "yardmaster",
      "text": "Paint the fence like this.",
      "read": false,
      "files": [
        {
          "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
          "type": "image/png",
          "bytes": 70,
          "name": "fence.png"
        }
      ]
    }
  ],
  "more": true
}
```

```
POST /call/Conversation
{"a":"jo","b":"clerk@north","after":0}

{
  "result": [
    {
      "seq": 212,
      "at": "2026-10-08T09:30:00Z",
      "from": "jo",
      "to": "clerk@north",
      "text": "Is the ledger closed?",
      "read": false,
      "delivery": "queued"
    }
  ]
}
```

```
POST /call/Conversation
{"a":"jo","b":"josephine@north","after":0}

{
  "result": [
    {
      "seq": 52,
      "at": "2026-10-08T09:30:00Z",
      "from": "josephine@north",
      "to": "jo",
      "text": "I am at the other machine until four.",
      "read": false,
      "as": "jo"
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].seq` | number | the seq of the mail's event: what an acknowledgement goes through, and what `after` is compared with |
| `[].at` | time | when it was sent |
| `[].from` | string | the sender: a crew member, a user, or `<name>@<peer>` |
| `[].to` | string | the receiver, as `from` |
| `[].text` | string | the mail |
| `[].read` | bool | whether its receiver acknowledged it |
| `[].reactions` | array, may be absent | the parties' emoji on the mail, by who put them, as [`React`](#react) put them; absent on mail without any |
| `[].reactions[].from` | string | who put it: the sender or the receiver |
| `[].reactions[].emoji` | string | which of 👍 👎 ❤️ 🎉 👀 ✅ it is |
| `[].as` | string, may be absent | on mail from `<name>@<peer>` only: the user of this yard the link trusted that name as when the mail came, to be shown behind the sender, `josephine@north (as jo)`; absent on any other mail. Whom the links trust now is `trust` of [`Peers`](#peers) |
| `[].via` | string, may be absent | the [device](#over-the-network) the mail was written through, to be shown behind the sender, `jo (via phone)`; absent on mail written on the yard's own machine |
| `[].on` | string, may be absent | what the sender's client said its window showed when the mail was written, to be shown behind the sender and after `via`, `jo (via phone) (on Line · footplate · default · review)`; absent when it said nothing. Shown as stored, never checked |
| `[].files` | array, may be absent | the files the mail carries, each an image, a page or a file, in the order it was sent with them; absent on mail without any |
| `[].files[].hash` | string | the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes |
| `[].files[].type` | string | what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page |
| `[].files[].name` | string, may be absent | the file's base name as the sender gave it; absent on a paste and on a letter from before names |
| `[].files[].bytes` | number | how many bytes it is |
| `[].delivery` | string, may be absent | on mail to a linked yard only, whose reading of it this yard never learns of: `queued` while it waits here for the peer, `sent` once the peer has it, `failed` when it was given up |

`more`, beside `result` in the reply and not in it, is `true` when `limit` left out mail older than the oldest letter answered (and newer than `after`, when that is given). It is absent otherwise: on the oldest page, and on every call without `limit`.

A letter of a trusted name says how it went, and is otherwise a letter like any other. What the user wrote under the name has the address as its `from`, and `as` when the link trusted the name as it came: the letter from `josephine@north` above, which jo wrote to the yardmaster from there. Its `read` is its receiver's, as ever. What was written to the name has the address as its `to`, and a `delivery` in place of a reading. Neither is in the user's inbox in this yard: [`UserInbox`](#userinbox) counts and lists none of it, no `mail` event of it is to the user, and [`AckUserInbox`](#ackuserinbox) through its seq marks none of it. So a client counts unread from the inbox and the events, as before, and never from `read` of a conversation.

The letters go by what the link said of the name when the mail was logged: a grant taken back later keeps them in the user's conversation, and what the name writes afterwards, or is written, is the name's alone (`b` as `<name>@<peer>`). Mail from before the grant is in it too, without `as`. Mail of a yard that is linked no more is in neither.

### `AckUserMail`

Marks the user's single mail read: the named letter alone, where [`AckUserInbox`](#ackuserinbox) through it would take older unread with it. It answers nothing; when the letter was newly marked it is a `mail_read` event in the stream, naming the letter in `seq`. Only the user acknowledges their inbox, and an operator any user's.

| argument | type | |
|---|---|---|
| `user` | string | the user |
| `seq` | number | the seq of the letter read |
| `actor` | string | who acknowledges: the user's name, or an operator's; left out, the user |

```
POST /call/AckUserMail
{"user":"jo","seq":52,"actor":"jo"}

{}
```

### `AckUserInbox`

Marks the user's mail read through a seq. It answers nothing; when mail was in between it is a `mail_read` event in the stream. Only the user acknowledges their inbox, and an operator any user's.

| argument | type | |
|---|---|---|
| `name` | string | the user |
| `through` | number | the seq of the newest letter shown |
| `actor` | string | who acknowledges: the user's name, or an operator's; left out, the user |

```
POST /call/AckUserInbox
{"name":"jo","through":52,"actor":"jo"}

{}
```

### `UserNotifications`

What the yard reports to a user, apart from every conversation: the events the user subscribed to, oldest first. Only the user reads their notifications, and an operator reads any user's.

| argument | type | |
|---|---|---|
| `name` | string | the user |
| `limit` | number | at most this many; `0` is all the inbox keeps |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |

```
POST /call/UserNotifications
{"name":"jo","limit":0,"actor":"jo"}

{
  "result": {
    "notifications": [
      {
        "seq": 11,
        "at": "2026-10-08T09:30:00Z",
        "kind": "created",
        "bead": "yd-shed",
        "text": "yd-shed created (all) by yardmaster originator=jo stage=new title=Paint the shed type=task",
        "read": false
      },
      {
        "seq": 12,
        "at": "2026-10-08T09:30:00Z",
        "kind": "noted",
        "bead": "yd-shed",
        "text": "yd-shed noted (all) by yardmaster note=1 on \"Paint the shed\"",
        "read": false
      }
    ],
    "unread": 2,
    "last": 12
  }
}
```

| field of the result | type | |
|---|---|---|
| `notifications[].seq` | number | the seq of the event it tells of |
| `notifications[].at` | time | when that happened |
| `notifications[].kind` | string | the event's kind |
| `notifications[].bead` | string, may be absent | the bead it is about, when it is about one |
| `notifications[].text` | string | the whole of it in one line |
| `notifications[].read` | bool | whether the user acknowledged it |
| `unread` | number | all the unread, shown or not |
| `last` | number | the seq of the newest unread |

### `AckUserNotifications`

Marks the user's notifications read through a seq: a position of its own, which the mail's does not move. It answers nothing; it is a `notifications_read` event in the stream. Only the user acknowledges their notifications, and an operator any user's.

| argument | type | |
|---|---|---|
| `name` | string | the user |
| `through` | number | the seq of the newest notification shown |
| `actor` | string | who acknowledges: the user's name, or an operator's; left out, the user |

```
POST /call/AckUserNotifications
{"name":"jo","through":12,"actor":"jo"}

{}
```

### `UserAsks`

The person's decisions: every open ask addressed to them, on beads the viewer may see in any stage and of any type, the journal of a crew member among them (where the yard asks the operator how to log its harness in), and from the linked yards, oldest first, with what they have dealt with beside it. Only the user reads their queue, and an operator reads any user's. A question another yard asked stands as `bead@peer`, placed by when this yard took it; answered, put aside or declined here it is among the decided by what this yard knows of it, since the answer lands in the other yard. It is not `yardr review`'s queue, which walks beads in manual stages by bead age. A device's viewer is always its user.

| argument | type | |
|---|---|---|
| `name` | string | the user |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |
| `viewer` | string | who reads the queue; a device's viewer is its user; left out, the yard itself |

```
POST /call/UserAsks
{"name":"jo","actor":"jo","viewer":"jo"}

{
  "result": {
    "open": [
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 3,
        "question": "Move this yard's links to the declared source now?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 4,
        "question": "This design before that one?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 5,
        "question": "What should the tone of the greeting be?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 12,
        "question": "The web view cleanup: build?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1
      },
      {
        "bead": "yd-ledger@north",
        "bead_title": "Close the ledger",
        "topic": "topic:books",
        "ask": 9,
        "question": "Close the ledger tonight?",
        "asker": "clerk@north",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 18,
        "question": "The CRM's token for updates",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/crm.env in the yard's home when it has none", "read by: declared calls (yardr call crm ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, for the source crm (https://crm.example.com)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, for the source crm (https://crm.example.com)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 19,
        "question": "The API key for the CRM",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/crm.env in the yard's home when it has none", "read by: declared calls (yardr call crm ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, for the source crm (https://crm.example.com)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, for the source crm (https://crm.example.com)"
          }
        ]
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 22,
        "question": "Flowers for the newcomer?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 25,
        "question": "Your id at the phone service",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "phone",
          "env": ["PHONE_USER"],
          "user": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: the yard, at each message it sends jo through the source phone", "not reached: calls and thread commands: it is an address, not a credential"],
          "line": "a secret: PHONE_USER, jo's own address in the source phone (https://phone.example.com); jo is told through phone once it is given and yardr user set jo notify=phone is run"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: PHONE_USER, jo's own address in the source phone (https://phone.example.com); jo is told through phone once it is given and yardr user set jo notify=phone is run"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 28,
        "question": "Take more mail from north?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["peer", "allow", "north", "--mail-limit", "300"],
          "command": "yardr peer allow north --mail-limit 300",
          "does": ["the link with north (key 6lHks9_z…) takes 300 mails and asks an hour from it. It takes 100 now."],
          "back": "yardr peer allow north --mail-limit 100"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: the link with north takes 300 mails and asks an hour from it, 100 now"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 31,
        "question": "May the CRM be called more often?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["source", "set", "crm", "calls_per_hour=240"],
          "command": "yardr source set crm calls_per_hour=240",
          "does": ["the source crm (https://crm.example.com) may be called 240 times an hour by each session or crew member that may call it. It may be called 120 times now."],
          "back": "yardr source set crm calls_per_hour=120",
          "back_by": "only the operator"
        }
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 34,
        "question": "The code the second sign-in showed",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "",
          "env": ["INPUT"],
          "login": "claude-example2",
          "line": "a secret: INPUT, for the waiting login claude-example2"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: INPUT, for the waiting login claude-example2"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 35,
        "question": "Sign in to Codex and type the code this card shows",
        "asker": "yard",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "shows_code": true
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 38,
        "question": "The token it updates with",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "crew": "yardmaster",
          "reach": ["lands in: crew member yardmaster's env_file, or crew/yardmaster.env in the yard's home when it has none", "read by: yardmaster's thread commands (yardr reply, thread open, thread state)", "not reached: declared calls (yardr call crm ...), which read the source's own file; other crew members' files; a session already running", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 41,
        "question": "Your CRM token",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "as": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: calls made as jo (yardr call crm ... --as jo) and yardr source check crm --as jo, from the file at each call", "not reached: calls made without --as, thread commands, other users' files", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
          },
          {
            "class": "as-user",
            "line": "lets calls or words count as a person's: a call of the source crm made --as jo reads it as jo's own"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 42,
        "question": "The yard's account for gog",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "gog",
          "env": ["GOG_ACCOUNT"],
          "reach": ["lands in: the source's env_file, or sources/gog.env in the yard's home when it has none", "read by: declared calls (yardr call gog ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
        },
        "concealed": false,
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 45,
        "question": "Set up the courier source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 46,
        "question": "Set up the courier source for the night crew?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 47,
        "question": "Update the ledger source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "ledger",
          "label": "embedded in yardr doctest",
          "account": ["LEDGER_TOKEN", "LEDGER_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/ledger.env",
          "given": true,
          "does": ["connector ledger (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source ledger: its calls go to https://ledger.example.com/v2. Its credential is the variable LEDGER_TOKEN (the name, never the value), with LEDGER_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source ledger the yard has under that name.", "source ledger base: \"https://ledger.example.com/api\" -\u003e \"https://ledger.example.com/v2\".", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/ledger.env. Type another unseen to change it, or approve keeping it with a bare preset pick (written to /home/jo/.yardr/sources/ledger.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm ledger; yardr source revoke ledger \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN of connector ledger"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of ledger (an update)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 48,
        "question": "Update the parcel source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "parcel",
          "label": "embedded in yardr doctest",
          "account": ["PARCEL_TOKEN", "PARCEL_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/parcel.env",
          "missing": ["PARCEL_UPDATE_TOKEN"],
          "does": ["connector parcel (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source parcel: its calls go to https://parcel.example.com/api. Its credential is the variable PARCEL_TOKEN (the name, never the value), with PARCEL_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source parcel the yard has under that name.", "source parcel credential: {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\"} -\u003e {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\",\"update_env\":\"PARCEL_UPDATE_TOKEN\"}.", "source parcel calls: [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}}] -\u003e [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}},{\"name\":\"put\",\"kind\":\"update\",\"request\":{\"method\":\"POST\",\"path\":\"/it\"},\"answer\":{\"max\":65536}}].", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/parcel.env, but missing PARCEL_UPDATE_TOKEN: type PARCEL_UPDATE_TOKEN unseen (written to /home/jo/.yardr/sources/parcel.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm parcel; yardr source revoke parcel \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN of connector parcel"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of parcel (an update)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 55,
        "question": "The API key Claude Code will use",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "",
          "env": ["ANTHROPIC_API_KEY"],
          "crew": "yardmaster",
          "harness": "claude",
          "line": "a secret: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 60,
        "question": "Hook the bot's messages up?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["hook", "add", "bot", "--source", "bot"],
          "command": "yardr hook add bot --source bot",
          "does": ["it adds the hook bot: POST /hooks/bot takes deliveries from the source bot (https://bot.example.com).", "what it sends in: deliveries are verified by the header X-Test-Secret holding the hook's secret itself (scheme secret); it sends no delivery id; it sends no timestamp; bodies are unique; the command [bot/normalize] turns a verified body into the envelope, handed no credential; its events may carry the fields chat; the yard registers its webhook with setwebhook (POST /setWebhook), filling url with the public URL and secret_token with the hook's secret.", "the yard makes the signing secret for bot and keeps it in /home/jo/.yardr/hooks/bot.secret (mode 0600); the hook names that file, and the value is in no note, event, answer or card. No secret is typed.", "the approval gives project in the clear, which the yard sends to the register call with the URL and the secret.", "it will call POST /setWebhook at https://bot.example.com/api to register https://yard.example/hooks/bot."],
          "back": "yardr hook rm bot",
          "back_by": "only the operator"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: POST /hooks/bot takes deliveries from outside the yard for the source bot"
          }
        ]
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 61,
        "question": "Turn push off for the yard depot?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "depot_push": {
          "depot": "yard",
          "off": true,
          "does": ["turns push to github.com off for depot yard (origin https://github.com/ada/yard.git).", "takes YARDR_PUSH=origin out of yard-assembly's cmd; the rest of the cmd stands untouched, YARDR_LAND as it was.", "takes the connector's helper line for https://github.com out of depot yard's own git config with git -C yard config --unset credential.https://github.com.helper; no other depot's config changes.", "landings of the depot then land here and push nowhere."],
          "back": "yardr bead ask yd-links - --depot-push yard, with the question and context on stdin",
          "back_by": "only the operator"
        },
        "weight": [
          {
            "class": "outside",
            "line": "lets the yard change something outside it: landings of depot yard push to its origin no more"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 66,
        "question": "Pair jo's watch?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["user", "device", "pair", "jo", "watch", "--url", "https://mac.example.net"],
          "command": "yardr user device pair jo watch --url https://mac.example.net",
          "does": ["opens a pairing for the device watch of jo, reached at https://mac.example.net.", "jo has 1 device: phone (never used).", "Approval opens the pairing for that device alone: its code is good for ten minutes and for one device, and whoever has the code within those minutes is answered with that device's token.", "Nothing in the yard keeps the code after it is used or runs out.", "The new device then calls as jo until yardr user device rm jo watch, and jo will then have 2 devices."],
          "back": "yardr user device pair --end ends it while it stands; once the code is used, yardr user device rm jo watch removes the device"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new device watch of jo speaks as them: whoever holds its token calls as jo until the device is removed"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 67,
        "question": "Pair jo's second phone?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["user", "device", "pair", "jo", "phone2", "--url", "https://mac.example.net"],
          "command": "yardr user device pair jo phone2 --url https://mac.example.net",
          "does": ["opens a pairing for the device phone2 of jo, reached at https://mac.example.net.", "jo has 1 device: phone (never used).", "Approval opens the pairing for that device alone: its code is good for ten minutes and for one device, and whoever has the code within those minutes is answered with that device's token.", "Nothing in the yard keeps the code after it is used or runs out.", "The new device then calls as jo until yardr user device rm jo phone2, and jo will then have 2 devices."],
          "back": "yardr user device pair --end ends it while it stands; once the code is used, yardr user device rm jo phone2 removes the device"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new device phone2 of jo speaks as them: whoever holds its token calls as jo until the device is removed"
          }
        ]
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 70,
        "question": "Welcome the newcomer on Monday?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 71,
        "question": "A lunch for the newcomer?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 72,
        "question": "A desk by the window?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 73,
        "question": "A plant for the newcomer's desk?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 76,
        "question": "Set up the hosted source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "hosted",
          "label": "embedded in yardr doctest",
          "account": ["HOSTED_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/hosted.env",
          "does": ["connector hosted (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source hosted: its calls go to https://hosted.example.com/api. Its credential is the variable HOSTED_TOKEN (the name, never the value), minted from HOSTED_ACCOUNT by the declaration's own mint command [hosted-mint] (command file hosted-mint, copied to \u003chome\u003e/sources/hosted/hosted-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the account HOSTED_ACCOUNT: type it unseen. It is written to /home/jo/.yardr/sources/hosted.env, named in the answer, never the value.", "the sign-in is yardr or gws (--sign-in \u003cchoice\u003e; yardr when none is given). yardr: Connect hosted at https://edge.example.com/connectors/google, read what that page says, then approve; the yard asks the edge for each token with the account, and no gws login is needed. gws: each token is minted from a gws login on this machine, as the connector's own mint does.", "grants to crew yardmaster — pick one:"],
          "back": "yardr source rm hosted; yardr source revoke hosted \u003cwhat\u003e --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "crew": "yardmaster"
            }
          ],
          "sign_in": ["yardr", "gws"]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account HOSTED_ACCOUNT of connector hosted"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets crew yardmaster call put of hosted (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file hosted-mint of hosted (new)"
          }
        ]
      }
    ],
    "decided": [
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 77,
        "question": "Set up the hosted source for the elders too?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "declined",
        "words": "the builders' card covers it",
        "setup": {
          "pack": "hosted",
          "label": "embedded in yardr doctest",
          "account": ["HOSTED_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/hosted.env",
          "does": ["connector hosted (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source hosted: its calls go to https://hosted.example.com/api. Its credential is the variable HOSTED_TOKEN (the name, never the value), minted from HOSTED_ACCOUNT by the declaration's own mint command [hosted-mint] (command file hosted-mint, copied to \u003chome\u003e/sources/hosted/hosted-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the account HOSTED_ACCOUNT: type it unseen. It is written to /home/jo/.yardr/sources/hosted.env, named in the answer, never the value.", "the sign-in is yardr or gws (--sign-in \u003cchoice\u003e; yardr when none is given). yardr: Connect hosted at https://edge.example.com/connectors/google, read what that page says, then approve; the yard asks the edge for each token with the account, and no gws login is needed. gws: each token is minted from a gws login on this machine, as the connector's own mint does.", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm hosted; yardr source revoke hosted \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ],
          "sign_in": ["yardr", "gws"]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account HOSTED_ACCOUNT of connector hosted"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of hosted (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file hosted-mint of hosted (new)"
          }
        ]
      },
      {
        "bead": "yd-letin",
        "bead_title": "A message reached talk from U111 in channel C1. Who is this?",
        "topic": "",
        "ask": 74,
        "question": "A message reached talk from U111 in channel C1. Who is this?",
        "asker": "yard",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "option": 6,
        "option_label": "Let in, once",
        "delivered": [204, 205],
        "weight": [
          {
            "class": "as-user",
            "line": "lets calls or words count as a person's: a pick says which user U111 in talk is, and a delivery from them is then heard as that user's; a pick of \u003ccrew\u003e@\u003cpeer\u003e makes their deliveries read as that yard's mail"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 68,
        "question": "Invite Rhea to the yard?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "run": {
          "argv": ["user", "invite", "rhea", "--email", "rhea@example.net"],
          "command": "yardr user invite rhea --email rhea@example.net",
          "does": ["adds the user rhea with the role member, and maps rhea@example.net to rhea in web_jwt_users: signed in at the edge as rhea@example.net, they act as rhea.", "reports the invite to the edge for the yard jo/edgeyard (member add): until the report lands the card reads as not yet at the edge, and nobody is admitted meanwhile.", "they set a password from the mail the edge sends to this email, then sign in; nothing the operator holds admits them.", "rhea can write to no crew member on the operator's subscription. They are marked own-login-only; each crew member serves them only where its for= allows them and their env with it stands.", "rhea's beads may be routed, but they do not build on the operator's accounts.", "rhea gets no web view: the edge refuses a member, and they come in by a paired device."],
          "back": "yardr user uninvite rhea",
          "back_by": "only the operator"
        },
        "ran": {
          "argv": ["user", "invite", "rhea", "--email", "rhea@example.net"],
          "result": "approved, to be carried out",
          "pending_reason": "the edge refused this yard: mail limit reached (429)"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new user, rhea, whose answers and approvals the yard takes"
          }
        ]
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 64,
        "question": "Can the note wait?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "put aside",
        "return_at": "2026-10-08T09:30:00Z"
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 62,
        "question": "Turn push off for the yard depot?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "ran": {
          "argv": ["depot-push-off", "yard"],
          "result": "approved, to be carried out"
        },
        "depot_push": {
          "depot": "yard",
          "off": true,
          "does": ["turns push to github.com off for depot yard (origin https://github.com/ada/yard.git).", "takes YARDR_PUSH=origin out of yard-assembly's cmd; the rest of the cmd stands untouched, YARDR_LAND as it was.", "takes the connector's helper line for https://github.com out of depot yard's own git config with git -C yard config --unset credential.https://github.com.helper; no other depot's config changes.", "landings of the depot then land here and push nowhere."],
          "back": "yardr bead ask yd-greet - --depot-push yard, with the question and context on stdin",
          "back_by": "only the operator"
        },
        "weight": [
          {
            "class": "outside",
            "line": "lets the yard change something outside it: landings of depot yard push to its origin no more"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 58,
        "question": "May the builders write notes in the CRM?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "run": {
          "argv": ["source", "grant", "crm", "put", "--group", "builders"],
          "command": "yardr source grant crm put --group builders",
          "does": ["the group builders (herdr, claude), and so each session it starts, may make the call put (POST /it) of the source crm (https://crm.example.com), with the credential the yard holds for it, which changes something there. It is granted read (every read call) of crm now."],
          "back": "yardr source revoke crm put --group builders"
        },
        "ran": {
          "argv": ["source", "grant", "crm", "put", "--group", "builders"],
          "result": "group builders may call crm: put (update), read"
        },
        "weight": [
          {
            "class": "outside",
            "line": "lets the yard change something outside it: group builders may call put of crm (an update)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 56,
        "question": "The API key Claude Code needs at first login",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "secret": {
          "source": "",
          "env": ["ANTHROPIC_API_KEY"],
          "crew": "yardmaster",
          "harness": "claude",
          "line": "a secret: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
        },
        "given": ["ANTHROPIC_API_KEY"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 53,
        "question": "Update the parcel source for the elders too?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "declined",
        "words": "the builders' card covers it",
        "setup": {
          "pack": "parcel",
          "label": "embedded in yardr doctest",
          "account": ["PARCEL_TOKEN", "PARCEL_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/parcel.env",
          "missing": ["PARCEL_UPDATE_TOKEN"],
          "does": ["connector parcel (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source parcel: its calls go to https://parcel.example.com/api. Its credential is the variable PARCEL_TOKEN (the name, never the value), with PARCEL_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source parcel the yard has under that name.", "source parcel credential: {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\"} -\u003e {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\",\"update_env\":\"PARCEL_UPDATE_TOKEN\"}.", "source parcel calls: [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}}] -\u003e [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}},{\"name\":\"put\",\"kind\":\"update\",\"request\":{\"method\":\"POST\",\"path\":\"/it\"},\"answer\":{\"max\":65536}}].", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/parcel.env, but missing PARCEL_UPDATE_TOKEN: type PARCEL_UPDATE_TOKEN unseen (written to /home/jo/.yardr/sources/parcel.env, named in the answer, never the value).", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm parcel; yardr source revoke parcel \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN of connector parcel"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of parcel (an update)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 51,
        "question": "Update the ledger source for the elders too?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "declined",
        "words": "the builders' card covers it",
        "setup": {
          "pack": "ledger",
          "label": "embedded in yardr doctest",
          "account": ["LEDGER_TOKEN", "LEDGER_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/ledger.env",
          "given": true,
          "does": ["connector ledger (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source ledger: its calls go to https://ledger.example.com/v2. Its credential is the variable LEDGER_TOKEN (the name, never the value), with LEDGER_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source ledger the yard has under that name.", "source ledger base: \"https://ledger.example.com/api\" -\u003e \"https://ledger.example.com/v2\".", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/ledger.env. Type another unseen to change it, or approve keeping it with a bare preset pick (written to /home/jo/.yardr/sources/ledger.env, named in the answer, never the value).", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm ledger; yardr source revoke ledger \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN of connector ledger"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of ledger (an update)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 49,
        "question": "Set up the courier source for the elders too?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "declined",
        "words": "the builders' card covers it",
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 43,
        "question": "The yard's other account for gog",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "secret": {
          "source": "gog",
          "env": ["GOG_ACCOUNT"],
          "reach": ["lands in: the source's env_file, or sources/gog.env in the yard's home when it has none", "read by: declared calls (yardr call gog ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
        },
        "concealed": false,
        "given": ["GOG_ACCOUNT"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 39,
        "question": "Your CRM token for updates",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "as": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: calls made as jo (yardr call crm ... --as jo) and yardr source check crm --as jo, from the file at each call", "not reached: calls made without --as, thread commands, other users' files", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
        },
        "given": ["CRM_UPDATE_TOKEN"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
          },
          {
            "class": "as-user",
            "line": "lets calls or words count as a person's: a call of the source crm made --as jo reads it as jo's own"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 36,
        "question": "The token it reads with",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "crew": "yardmaster",
          "reach": ["lands in: crew member yardmaster's env_file, or crew/yardmaster.env in the yard's home when it has none", "read by: yardmaster's thread commands (yardr reply, thread open, thread state)", "not reached: declared calls (yardr call crm ...), which read the source's own file; other crew members' files; a session already running", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
        },
        "given": ["CRM_TOKEN"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 32,
        "question": "The code the sign-in page showed",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "secret": {
          "source": "",
          "env": ["INPUT"],
          "login": "claude-example1",
          "line": "a secret: INPUT, for the waiting login claude-example1"
        },
        "given": ["INPUT"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: INPUT, for the waiting login claude-example1"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 29,
        "question": "May the CRM be called more often?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "run": {
          "argv": ["source", "set", "crm", "calls_per_hour=120"],
          "command": "yardr source set crm calls_per_hour=120",
          "does": ["the source crm (https://crm.example.com) may be called 120 times an hour by each session or crew member that may call it. It may be called 60 times now."],
          "back": "yardr source set crm calls_per_hour=60",
          "back_by": "only the operator"
        },
        "ran": {
          "argv": ["source", "set", "crm", "calls_per_hour=120"],
          "result": "source crm: 120 calls an hour for each caller, 10 of them updates at most"
        }
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 26,
        "question": "Take more mail from north?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "run": {
          "argv": ["peer", "allow", "north", "--mail-limit", "100"],
          "command": "yardr peer allow north --mail-limit 100",
          "does": ["the link with north (key 6lHks9_z…) takes 100 mails and asks an hour from it. It takes 30 now."],
          "back": "yardr peer allow north --mail-limit 30"
        },
        "ran": {
          "argv": ["peer", "allow", "north", "--mail-limit", "100"],
          "result": "peer north: takes 100 mails and asks an hour, and 6400 files"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: the link with north takes 100 mails and asks an hour from it, 30 now"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 23,
        "question": "Your id at the pager",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "secret": {
          "source": "pager",
          "env": ["PAGER_USER"],
          "user": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: the yard, at each message it sends jo through the source pager", "not reached: calls and thread commands: it is an address, not a credential"],
          "line": "a secret: PAGER_USER, jo's own address in the source pager (https://pager.example.com); jo is told through pager once it is given and yardr user set jo notify=pager is run"
        },
        "given": ["PAGER_USER"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: PAGER_USER, jo's own address in the source pager (https://pager.example.com); jo is told through pager once it is given and yardr user set jo notify=pager is run"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 20,
        "question": "Read the CRM's archive too?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "taken back",
        "words": "the archive is not in the CRM's API",
        "by": "yardmaster"
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 16,
        "question": "The API key for the books",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "secret": {
          "source": "books",
          "env": ["BOOKS_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/books.env in the yard's home when it has none", "read by: declared calls (yardr call books ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: BOOKS_TOKEN, for the source books (https://books.example.com)"
        },
        "given": ["BOOKS_TOKEN"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: BOOKS_TOKEN, for the source books (https://books.example.com)"
          }
        ]
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 6,
        "question": "Send yardr-3msx and yardr-vgjp to build?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 2,
        "state": "answered",
        "option": 1,
        "option_label": "Send them",
        "words": "send them tonight"
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 10,
        "question": "Who greets the newcomer?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "answered",
        "words": "warmly"
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 8,
        "question": "Close sketch PR #3?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1,
        "state": "declined",
        "words": "not mine to take"
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `open[].bead` | string | the bead the question stands on: a handle, or `bead@peer` for a question another yard asked |
| `open[].bead_title` | string | the bead's title |
| `open[].topic` | string | the bead's topic: its first `topic:` label, `""` when it has none |
| `open[].ask` | number | the ask's seq on its bead: what an answer names |
| `open[].question` | string | the question in one line, as a person would ask it |
| `open[].asker` | string | who asked: a name, or `name@peer` for a question another yard asked |
| `open[].since` | time | when the ask was written: how long it waits (as sent, for a question another yard asked) |
| `open[].turn` | number | how many answers the ask has taken: every pick, words answer, put-aside, decline and take-back written on it, `0` for none. It only grows, and is the same while nothing is written on the ask, so it is what a guarded write names: [`AnswerAskExpected`](#answeraskexpected), [`DeferAskExpected`](#deferaskexpected) and [`DeclineAskExpected`](#declineaskexpected). A put-aside ask that came back stays at the turn of its put-aside. `0` on a question another yard asked, which takes no guarded write |
| `open[].weight` | array, may be absent | the card's weight as the yard weighed it when it wrote the card: one entry a class, each a way approving it widens what the yard does ([weighty cards](#weighty-cards)). Absent on a routine card |
| `open[].weight[].class` | string | `credential`, `as-user`, `outside`, `code`, `trust` or `reads`. A later build may add a class: draw one a client does not know as weighty, with its line |
| `open[].weight[].line` | string | the yard's line for the class with what this card does, as a terminal card prints it after `WEIGHTY · <class>: ` |
| `open[].secret` | object, may be absent | what a secret ask asks for, as `Bead` says it; absent on any other ask |
| `open[].secret.source` | string | the declared source the secret is the credential of; with `user`, `crew` or `as`, the source the address or credential is in; empty on a login or harness-key ask |
| `open[].secret.env` | array of string | the names to ask the person a value for; with a harness-key ask, variables in that harness kind's `login_env` |
| `open[].secret.user` | string, may be absent | the user whose own address in the source is asked for; absent on an ask for the source's credential |
| `open[].secret.crew` | string, may be absent | the crew member whose own credential in the source is asked for, or on a harness-key ask the crew member at whose login screen it is asked (the key goes to the operator's key file of the kind, which every session on the operator's login reads); absent on any other secret ask |
| `open[].secret.as` | string, may be absent | with `login`, the user whose login that is; otherwise the user whose own credential in the source is asked for; absent on any other secret ask |
| `open[].secret.login` | string, may be absent | the waiting login the value goes to; with `as`, the login is that user's own; absent on any other secret ask |
| `open[].secret.harness` | string, may be absent | the harness kind whose API key is asked for; absent on any other secret ask |
| `open[].secret.line` | string | what the card says is asked for, in the yard's words |
| `open[].secret.reach` | array of string, may be absent | what the value reaches once it is given, in short lines under the line: where it lands, which reads use it, and which do not; absent on a harness-key ask and a waiting login's input, whose line already says where the value goes |
| `open[].concealed` | bool, may be absent | whether a secret ask's value is drawn hidden: false where the source marks every asked name as no secret; absent (concealed) on any other ask |
| `open[].run` | object, may be absent | the command a run ask proposes, as `Bead` says it; absent on any other ask |
| `open[].run.argv` | array of string | the command in words, without the leading `yardr`. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, a device of the current operator is told them, whoever the ask was put to. Any other device is told `[]`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].run.command` | string | the command whole, as it is typed in a terminal. Never shorten it. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, a device of the current operator is told it, whoever the ask was put to. Any other device is told `""`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].run.does` | array of string | what the command changes, in the yard's words |
| `open[].run.back` | string | the command that takes the change back |
| `open[].run.back_by` | string, may be absent | who may run it, as `Bead` says it; absent where that is anyone |
| `open[].setup` | object, may be absent | the setup a setup ask proposes, as `Bead` says it; absent on any other ask |
| `open[].setup.pack` | string | the connector to set up, with `kind: source`: one yardr embeds, or one the operator applied from a directory and left as it was |
| `open[].setup.base` | string, may be absent | the selected region base name; absent when calls go to the declaration's own base |
| `open[].setup.host_template` | string, may be absent | the address a host of the operator's own fills, with `{host}` where it goes (`https://{host}/api/v1`): the card asks for that host above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `host`. Absent where no source the connector carries declares a `base_template` |
| `open[].setup.site_template` | string, may be absent | the address a site of the operator's own fills, with `{site}` as one path segment (`https://api.example.com/ex/{site}/wiki`): the card asks for that site above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `site`. Absent where no source the connector carries declares a `path_template` |
| `open[].setup.sign_in` | array of string, may be absent | the sign-in the card offers beside the preset pick, the default first: `yardr`, where the person connects the account at the edge's page the card's words name and the yard then asks the edge for each token, and `gws`, where the gws login on the yard's machine mints each token as the connector's own mint does. [`ApproveSetup`](#for-the-operator-alone) takes the pick as `sign_in`. Absent where the card offers no choice: the yard is connected to no edge, or a source of the connector cannot be minted for through one |
| `open[].setup.label` | string, may be absent | where the connector was read from, as the card shows it: the build it is embedded in, or the directory the operator applied it from and the commit it was at |
| `open[].setup.account` | array of string | the names to type unseen beside the preset pick |
| `open[].setup.account_file` | string, may be absent | the file the value goes to, on the yard's machine. A device of the current operator is told it, whoever the ask was put to. Any other device is told the card with the field absent, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].setup.given` | bool, may be absent | on an update, where the yard already holds the source the connector brings: `true` when its account file already holds every name of `setup.account`, so that a bare preset pick keeps it; absent on a first setup, where nothing stands yet, and where the file lacks a name (`setup.missing`) |
| `open[].setup.missing` | array of string, may be absent | on an update, the names of `setup.account` the account file that stands does not set, where the connector newly needs them (every name where the file is not there): the answer types exactly these, or takes a candidate; absent on a first setup and where the file holds every name |
| `open[].setup.candidates` | array, may be absent | yard sources whose account the card offers to reuse, as `Bead` tells them. A device of the current operator is told them, whoever the ask was put to. Any other device is told the card as one with none, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].setup.candidates[].source` | string | the source whose account the card offers |
| `open[].setup.candidates[].file` | string | the file holding the shared account inputs; told to a device of the current operator alone |
| `open[].setup.candidates[].values` | object | the shared account input names and values the file holds; told to a device of the current operator alone |
| `open[].setup.does` | array of string | what approving changes and what is there now, in the yard's words. The account sentence, which names the file the value goes to and, where the card lists candidates, each by source, values and file, is told to a device of the current operator alone. Any other device is told the account sentence of a card with none and naming no file |
| `open[].setup.back` | string | the commands that take the setup back |
| `open[].setup.back_by` | string, may be absent | who may run them, as `Bead` says it; absent where that is anyone |
| `open[].setup.presets` | array | the connector's presets with their grants, in the order the ask's options count them |
| `open[].setup.presets[].name` | string | the preset's name, as the option's label shows it |
| `open[].setup.presets[].grants` | array | what of each source the preset grants |
| `open[].setup.presets[].grants[].source` | string | the source the connector declares |
| `open[].setup.presets[].grants[].calls` | array of string | `read` for every read call, calls by name |
| `open[].setup.to` | array | who the grants are for |
| `open[].setup.to[].group` | string, may be absent | the group, and so each session it starts |
| `open[].setup.to[].crew` | string, may be absent | the crew member |
| `open[].depot_push` | object, may be absent | the yard's depot-push card; absent on any other ask, and on a device that is not the current operator's. The socket tells the whole card |
| `open[].depot_push.depot` | string | the depot whose push is changed |
| `open[].depot_push.off` | bool, may be absent | true when the card turns push off; absent when it turns push on |
| `open[].depot_push.does` | array of string | what approving changes and what stands now, in the yard's words |
| `open[].depot_push.back` | string | the filing that takes the change back |
| `open[].depot_push.back_by` | string, may be absent | who may file `back`, in words that stand before `can take it back`; absent where that is anyone |
| `decided[].bead` | string | the bead the question stands on: a handle, or `bead@peer` for a question another yard asked |
| `decided[].bead_title` | string | the bead's title |
| `decided[].topic` | string | the bead's topic: its first `topic:` label, `""` when it has none |
| `decided[].ask` | number | the ask's seq on its bead: what an answer names |
| `decided[].question` | string | the question in one line, as a person would ask it |
| `decided[].asker` | string | who asked: a name, or `name@peer` for a question another yard asked |
| `decided[].since` | time | when the ask was written: how long it waits (as sent, for a question another yard asked) |
| `decided[].turn` | number | how many answers the ask has taken: every pick, words answer, put-aside, decline and take-back written on it, `0` for none. It only grows, and is the same while nothing is written on the ask, so it is what a guarded write names: [`AnswerAskExpected`](#answeraskexpected), [`DeferAskExpected`](#deferaskexpected) and [`DeclineAskExpected`](#declineaskexpected). A put-aside ask that came back stays at the turn of its put-aside. `0` on a question another yard asked, which takes no guarded write |
| `decided[].weight` | array, may be absent | the card's weight as the yard weighed it when it wrote the card: one entry a class, each a way approving it widens what the yard does ([weighty cards](#weighty-cards)). Absent on a routine card |
| `decided[].weight[].class` | string | `credential`, `as-user`, `outside`, `code`, `trust` or `reads`. A later build may add a class: draw one a client does not know as weighty, with its line |
| `decided[].weight[].line` | string | the yard's line for the class with what this card does, as a terminal card prints it after `WEIGHTY · <class>: ` |
| `decided[].secret` | object, may be absent | what a secret ask asks for, as `Bead` says it; absent on any other ask |
| `decided[].secret.source` | string | the declared source the secret is the credential of; with `user`, `crew` or `as`, the source the address or credential is in; empty on a login or harness-key ask |
| `decided[].secret.env` | array of string | the names to ask the person a value for; with a harness-key ask, variables in that harness kind's `login_env` |
| `decided[].secret.user` | string, may be absent | the user whose own address in the source is asked for; absent on an ask for the source's credential |
| `decided[].secret.crew` | string, may be absent | the crew member whose own credential in the source is asked for, or on a harness-key ask the crew member at whose login screen it is asked (the key goes to the operator's key file of the kind, which every session on the operator's login reads); absent on any other secret ask |
| `decided[].secret.as` | string, may be absent | with `login`, the user whose login that is; otherwise the user whose own credential in the source is asked for; absent on any other secret ask |
| `decided[].secret.login` | string, may be absent | the waiting login the value goes to; with `as`, the login is that user's own; absent on any other secret ask |
| `decided[].secret.harness` | string, may be absent | the harness kind whose API key is asked for; absent on any other secret ask |
| `decided[].secret.line` | string | what the card says is asked for, in the yard's words |
| `decided[].secret.reach` | array of string, may be absent | what the value reaches once it is given, in short lines under the line: where it lands, which reads use it, and which do not; absent on a harness-key ask and a waiting login's input, whose line already says where the value goes |
| `decided[].concealed` | bool, may be absent | whether a secret ask's value is drawn hidden: false where the source marks every asked name as no secret; absent (concealed) on any other ask |
| `decided[].run` | object, may be absent | the command a run ask proposes, as `Bead` says it; absent on any other ask |
| `decided[].run.argv` | array of string | the command in words, without the leading `yardr`. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, a device of the current operator is told them, whoever the ask was put to. Any other device is told `[]`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `decided[].run.command` | string | the command whole, as it is typed in a terminal. Never shorten it. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, a device of the current operator is told it, whoever the ask was put to. Any other device is told `""`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `decided[].run.does` | array of string | what the command changes, in the yard's words |
| `decided[].run.back` | string | the command that takes the change back |
| `decided[].run.back_by` | string, may be absent | who may run it, as `Bead` says it; absent where that is anyone |
| `decided[].setup` | object, may be absent | the setup a setup ask proposes, as `Bead` says it; absent on any other ask |
| `decided[].setup.pack` | string | the connector to set up, with `kind: source`: one yardr embeds, or one the operator applied from a directory and left as it was |
| `decided[].setup.base` | string, may be absent | the selected region base name; absent when calls go to the declaration's own base |
| `decided[].setup.host_template` | string, may be absent | the address a host of the operator's own fills, with `{host}` where it goes (`https://{host}/api/v1`): the card asks for that host above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `host`. Absent where no source the connector carries declares a `base_template` |
| `decided[].setup.site_template` | string, may be absent | the address a site of the operator's own fills, with `{site}` as one path segment (`https://api.example.com/ex/{site}/wiki`): the card asks for that site above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `site`. Absent where no source the connector carries declares a `path_template` |
| `decided[].setup.sign_in` | array of string, may be absent | the sign-in the card offers beside the preset pick, the default first: `yardr`, where the person connects the account at the edge's page the card's words name and the yard then asks the edge for each token, and `gws`, where the gws login on the yard's machine mints each token as the connector's own mint does. [`ApproveSetup`](#for-the-operator-alone) takes the pick as `sign_in`. Absent where the card offers no choice: the yard is connected to no edge, or a source of the connector cannot be minted for through one |
| `decided[].setup.label` | string, may be absent | where the connector was read from, as the card shows it: the build it is embedded in, or the directory the operator applied it from and the commit it was at |
| `decided[].setup.account` | array of string | the names to type unseen beside the preset pick |
| `decided[].setup.account_file` | string, may be absent | the file the value goes to, on the yard's machine. A device of the current operator is told it, whoever the ask was put to. Any other device is told the card with the field absent, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `decided[].setup.given` | bool, may be absent | on an update, where the yard already holds the source the connector brings: `true` when its account file already holds every name of `setup.account`, so that a bare preset pick keeps it; absent on a first setup, where nothing stands yet, and where the file lacks a name (`setup.missing`) |
| `decided[].setup.missing` | array of string, may be absent | on an update, the names of `setup.account` the account file that stands does not set, where the connector newly needs them (every name where the file is not there): the answer types exactly these, or takes a candidate; absent on a first setup and where the file holds every name |
| `decided[].setup.candidates` | array, may be absent | yard sources whose account the card offers to reuse, as `Bead` tells them. A device of the current operator is told them, whoever the ask was put to. Any other device is told the card as one with none, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `decided[].setup.candidates[].source` | string | the source whose account the card offers |
| `decided[].setup.candidates[].file` | string | the file holding the shared account inputs; told to a device of the current operator alone |
| `decided[].setup.candidates[].values` | object | the shared account input names and values the file holds; told to a device of the current operator alone |
| `decided[].setup.does` | array of string | what approving changes and what is there now, in the yard's words. The account sentence, which names the file the value goes to and, where the card lists candidates, each by source, values and file, is told to a device of the current operator alone. Any other device is told the account sentence of a card with none and naming no file |
| `decided[].setup.back` | string | the commands that take the setup back |
| `decided[].setup.back_by` | string, may be absent | who may run them, as `Bead` says it; absent where that is anyone |
| `decided[].setup.presets` | array | the connector's presets with their grants, in the order the ask's options count them |
| `decided[].setup.presets[].name` | string | the preset's name, as the option's label shows it |
| `decided[].setup.presets[].grants` | array | what of each source the preset grants |
| `decided[].setup.presets[].grants[].source` | string | the source the connector declares |
| `decided[].setup.presets[].grants[].calls` | array of string | `read` for every read call, calls by name |
| `decided[].setup.to` | array | who the grants are for |
| `decided[].setup.to[].group` | string, may be absent | the group, and so each session it starts |
| `decided[].setup.to[].crew` | string, may be absent | the crew member |
| `decided[].depot_push` | object, may be absent | the yard's depot-push card; absent on any other ask, and on a device that is not the current operator's. The socket tells the whole card |
| `decided[].depot_push.depot` | string | the depot whose push is changed |
| `decided[].depot_push.off` | bool, may be absent | true when the card turns push off; absent when it turns push on |
| `decided[].depot_push.does` | array of string | what approving changes and what stands now, in the yard's words |
| `decided[].depot_push.back` | string | the filing that takes the change back |
| `decided[].depot_push.back_by` | string, may be absent | who may file `back`, in words that stand before `can take it back`; absent where that is anyone |
| `open[].shows_code` | bool, may be absent | `true` on a code card, an open ask the yard asked that shows a sign-in code it holds in memory: read the code with [`LoginCode`](#for-the-operator-alone) and show it, large and selectable, under the question, or the refusal in its place. The code is in no field of the ask. Absent on any other ask, and on a row that is no longer open |
| `decided[].given` | array of string, may be absent | the names a secret ask was given values for, or the account names a setup ask was approved with, which reads "gave `<names>`"; absent on any other ask |
| `decided[].ran` | object, may be absent | the command the yard ran when a run ask was approved, which reads "approved, ran: `<command>`"; the setup a setup ask approved, which reads "approved, being carried out", "approved, ran" or "approved, failed" with the preset and the names given; or the carrying out of a depot-push card, which reads "approved, to be carried out", "approved, ran" or "approved, failed". Absent on any other ask and on an ask that was declined or put aside. A depot-push card and its `ran` are told only to a device of the current operator; other devices are told neither |
| `decided[].ran.argv` | array of string | the command that ran, in words: the one the ask proposed; on a setup ask, `setup` with the connector's name. On a run ask that set a setting or added a source, a device of the current operator is told them, whoever the ask was put to. Any other device is told `[]`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. A depot-push card and its `ran` are absent for devices of nonoperators. The socket tells the whole result |
| `decided[].ran.result` | string | what the command printed; on a setup ask not yet carried out or a depot-push ask, `approved, to be carried out`, and afterwards what the carrying out printed. Its line `the account <names> is set in <file>` names the file the account is set in, which is the candidate's when the approval took one, and the words of a carrying out that failed can name it too, and the candidate's source: both are told to a device of the current operator alone, whoever the ask was put to ([over the network](#over-the-network)). A depot-push result is told to a device of the current operator alone too. Any other device is told `the account <names> is set` for that line and, for a failure, that it failed and no more; so is every device of a yard with no operator. The socket tells the whole result |
| `decided[].ran.pending_reason` | string, may be absent | while an approved member invite or removal is still owed after a signed 429 or 503, why the edge refused its report, in the edge's words. It is cleared when the report lands or the carrying out fails, and is told to a device of the current operator alone; other devices are told none |
| `decided[].state` | string | `answered`, `put aside`, `declined` or `taken back`. A later build may add a state: one a client does not know is still not open, and is shown by its word |
| `decided[].option` | number, may be absent | the picked option's number; absent on a words answer, an aside ask, a declined one and one taken back |
| `decided[].option_label` | string, may be absent | the picked option's label; absent with `option` |
| `decided[].words` | string, may be absent | what went with the pick, the words answer, or why the question is declined or taken back; for a question another yard asked that ended there, how it ended; for one put aside there, `put aside in <peer>'s yard until <when>`; absent when there are none |
| `decided[].by` | string, may be absent | who took the ask back, its asker or the operator: it reads "taken back by `<by>`: `<words>`", and is no answer of the person. Absent on every other state, and on a question another yard took back, whose `words` say where |
| `decided[].return_at` | time, may be absent | when a put-aside ask comes back, here or in the yard that asked it; absent otherwise |
| `decided[].delivered` | array of number, may be absent | on an answered mapping ask (`identity`), the `seq`s of the hook events its pick released from the messages the card held, oldest first: `HookPayload` reads each whole. Absent on any other ask, and on a mapping ask whose card held nothing or ended with no pick of the person's (a sender mapped by hand, ignored, or a pick of nobody or you decide) |

Read it again on every `noted` event: a question asked, answered, put aside, declined or taken back, and the asker's next note, all arrive as `noted`. A put-aside ask also comes back on its own after 24 hours, with no event: its decided entry carries `return_at`, so read again then. An answer to a question another yard asked that did not land arrives as `noted` by `yard`: the question is open again, or decided with how it ended there, and the person has mail from `yard` that says which.

### `UserOpenAsks`

The open questions of [`UserAsks`](#userasks) alone: every open ask addressed to the person, oldest first, shaped as that call shapes it, without the decided history. A client that only needs what waits for the person reads this and downloads no decided bytes; one that shows what they dealt with reads `UserAsks`. Only the user reads their queue, and an operator reads any user's. A device's viewer is always its user. A yard from before this call answers it as a method it does not have (`no such method`), and the client reads `UserAsks` there instead.

| argument | type | |
|---|---|---|
| `name` | string | the user |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |
| `viewer` | string | who reads the queue; a device's viewer is its user; left out, the yard itself |

```
POST /call/UserOpenAsks
{"name":"jo","actor":"jo","viewer":"jo"}

{
  "result": {
    "open": [
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 3,
        "question": "Move this yard's links to the declared source now?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 4,
        "question": "This design before that one?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 5,
        "question": "What should the tone of the greeting be?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 12,
        "question": "The web view cleanup: build?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 1
      },
      {
        "bead": "yd-ledger@north",
        "bead_title": "Close the ledger",
        "topic": "topic:books",
        "ask": 9,
        "question": "Close the ledger tonight?",
        "asker": "clerk@north",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 18,
        "question": "The CRM's token for updates",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/crm.env in the yard's home when it has none", "read by: declared calls (yardr call crm ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, for the source crm (https://crm.example.com)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, for the source crm (https://crm.example.com)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 19,
        "question": "The API key for the CRM",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/crm.env in the yard's home when it has none", "read by: declared calls (yardr call crm ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, for the source crm (https://crm.example.com)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, for the source crm (https://crm.example.com)"
          }
        ]
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 22,
        "question": "Flowers for the newcomer?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 25,
        "question": "Your id at the phone service",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "phone",
          "env": ["PHONE_USER"],
          "user": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: the yard, at each message it sends jo through the source phone", "not reached: calls and thread commands: it is an address, not a credential"],
          "line": "a secret: PHONE_USER, jo's own address in the source phone (https://phone.example.com); jo is told through phone once it is given and yardr user set jo notify=phone is run"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: PHONE_USER, jo's own address in the source phone (https://phone.example.com); jo is told through phone once it is given and yardr user set jo notify=phone is run"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 28,
        "question": "Take more mail from north?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["peer", "allow", "north", "--mail-limit", "300"],
          "command": "yardr peer allow north --mail-limit 300",
          "does": ["the link with north (key 6lHks9_z…) takes 300 mails and asks an hour from it. It takes 100 now."],
          "back": "yardr peer allow north --mail-limit 100"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: the link with north takes 300 mails and asks an hour from it, 100 now"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 31,
        "question": "May the CRM be called more often?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["source", "set", "crm", "calls_per_hour=240"],
          "command": "yardr source set crm calls_per_hour=240",
          "does": ["the source crm (https://crm.example.com) may be called 240 times an hour by each session or crew member that may call it. It may be called 120 times now."],
          "back": "yardr source set crm calls_per_hour=120",
          "back_by": "only the operator"
        }
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 34,
        "question": "The code the second sign-in showed",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "",
          "env": ["INPUT"],
          "login": "claude-example2",
          "line": "a secret: INPUT, for the waiting login claude-example2"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: INPUT, for the waiting login claude-example2"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 35,
        "question": "Sign in to Codex and type the code this card shows",
        "asker": "yard",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "shows_code": true
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 38,
        "question": "The token it updates with",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "crew": "yardmaster",
          "reach": ["lands in: crew member yardmaster's env_file, or crew/yardmaster.env in the yard's home when it has none", "read by: yardmaster's thread commands (yardr reply, thread open, thread state)", "not reached: declared calls (yardr call crm ...), which read the source's own file; other crew members' files; a session already running", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 41,
        "question": "Your CRM token",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "as": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: calls made as jo (yardr call crm ... --as jo) and yardr source check crm --as jo, from the file at each call", "not reached: calls made without --as, thread commands, other users' files", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
          },
          {
            "class": "as-user",
            "line": "lets calls or words count as a person's: a call of the source crm made --as jo reads it as jo's own"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 42,
        "question": "The yard's account for gog",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "gog",
          "env": ["GOG_ACCOUNT"],
          "reach": ["lands in: the source's env_file, or sources/gog.env in the yard's home when it has none", "read by: declared calls (yardr call gog ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
        },
        "concealed": false,
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 45,
        "question": "Set up the courier source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 46,
        "question": "Set up the courier source for the night crew?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 47,
        "question": "Update the ledger source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "ledger",
          "label": "embedded in yardr doctest",
          "account": ["LEDGER_TOKEN", "LEDGER_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/ledger.env",
          "given": true,
          "does": ["connector ledger (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source ledger: its calls go to https://ledger.example.com/v2. Its credential is the variable LEDGER_TOKEN (the name, never the value), with LEDGER_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source ledger the yard has under that name.", "source ledger base: \"https://ledger.example.com/api\" -\u003e \"https://ledger.example.com/v2\".", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/ledger.env. Type another unseen to change it, or approve keeping it with a bare preset pick (written to /home/jo/.yardr/sources/ledger.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm ledger; yardr source revoke ledger \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN of connector ledger"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of ledger (an update)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 48,
        "question": "Update the parcel source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "parcel",
          "label": "embedded in yardr doctest",
          "account": ["PARCEL_TOKEN", "PARCEL_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/parcel.env",
          "missing": ["PARCEL_UPDATE_TOKEN"],
          "does": ["connector parcel (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source parcel: its calls go to https://parcel.example.com/api. Its credential is the variable PARCEL_TOKEN (the name, never the value), with PARCEL_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source parcel the yard has under that name.", "source parcel credential: {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\"} -\u003e {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\",\"update_env\":\"PARCEL_UPDATE_TOKEN\"}.", "source parcel calls: [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}}] -\u003e [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}},{\"name\":\"put\",\"kind\":\"update\",\"request\":{\"method\":\"POST\",\"path\":\"/it\"},\"answer\":{\"max\":65536}}].", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/parcel.env, but missing PARCEL_UPDATE_TOKEN: type PARCEL_UPDATE_TOKEN unseen (written to /home/jo/.yardr/sources/parcel.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm parcel; yardr source revoke parcel \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN of connector parcel"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of parcel (an update)"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 55,
        "question": "The API key Claude Code will use",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "secret": {
          "source": "",
          "env": ["ANTHROPIC_API_KEY"],
          "crew": "yardmaster",
          "harness": "claude",
          "line": "a secret: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 60,
        "question": "Hook the bot's messages up?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["hook", "add", "bot", "--source", "bot"],
          "command": "yardr hook add bot --source bot",
          "does": ["it adds the hook bot: POST /hooks/bot takes deliveries from the source bot (https://bot.example.com).", "what it sends in: deliveries are verified by the header X-Test-Secret holding the hook's secret itself (scheme secret); it sends no delivery id; it sends no timestamp; bodies are unique; the command [bot/normalize] turns a verified body into the envelope, handed no credential; its events may carry the fields chat; the yard registers its webhook with setwebhook (POST /setWebhook), filling url with the public URL and secret_token with the hook's secret.", "the yard makes the signing secret for bot and keeps it in /home/jo/.yardr/hooks/bot.secret (mode 0600); the hook names that file, and the value is in no note, event, answer or card. No secret is typed.", "the approval gives project in the clear, which the yard sends to the register call with the URL and the secret.", "it will call POST /setWebhook at https://bot.example.com/api to register https://yard.example/hooks/bot."],
          "back": "yardr hook rm bot",
          "back_by": "only the operator"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: POST /hooks/bot takes deliveries from outside the yard for the source bot"
          }
        ]
      },
      {
        "bead": "yd-links",
        "bead_title": "Move the links",
        "topic": "topic:linear-out",
        "ask": 61,
        "question": "Turn push off for the yard depot?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "depot_push": {
          "depot": "yard",
          "off": true,
          "does": ["turns push to github.com off for depot yard (origin https://github.com/ada/yard.git).", "takes YARDR_PUSH=origin out of yard-assembly's cmd; the rest of the cmd stands untouched, YARDR_LAND as it was.", "takes the connector's helper line for https://github.com out of depot yard's own git config with git -C yard config --unset credential.https://github.com.helper; no other depot's config changes.", "landings of the depot then land here and push nowhere."],
          "back": "yardr bead ask yd-links - --depot-push yard, with the question and context on stdin",
          "back_by": "only the operator"
        },
        "weight": [
          {
            "class": "outside",
            "line": "lets the yard change something outside it: landings of depot yard push to its origin no more"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 66,
        "question": "Pair jo's watch?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["user", "device", "pair", "jo", "watch", "--url", "https://mac.example.net"],
          "command": "yardr user device pair jo watch --url https://mac.example.net",
          "does": ["opens a pairing for the device watch of jo, reached at https://mac.example.net.", "jo has 1 device: phone (never used).", "Approval opens the pairing for that device alone: its code is good for ten minutes and for one device, and whoever has the code within those minutes is answered with that device's token.", "Nothing in the yard keeps the code after it is used or runs out.", "The new device then calls as jo until yardr user device rm jo watch, and jo will then have 2 devices."],
          "back": "yardr user device pair --end ends it while it stands; once the code is used, yardr user device rm jo watch removes the device"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new device watch of jo speaks as them: whoever holds its token calls as jo until the device is removed"
          }
        ]
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 67,
        "question": "Pair jo's second phone?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "run": {
          "argv": ["user", "device", "pair", "jo", "phone2", "--url", "https://mac.example.net"],
          "command": "yardr user device pair jo phone2 --url https://mac.example.net",
          "does": ["opens a pairing for the device phone2 of jo, reached at https://mac.example.net.", "jo has 1 device: phone (never used).", "Approval opens the pairing for that device alone: its code is good for ten minutes and for one device, and whoever has the code within those minutes is answered with that device's token.", "Nothing in the yard keeps the code after it is used or runs out.", "The new device then calls as jo until yardr user device rm jo phone2, and jo will then have 2 devices."],
          "back": "yardr user device pair --end ends it while it stands; once the code is used, yardr user device rm jo phone2 removes the device"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new device phone2 of jo speaks as them: whoever holds its token calls as jo until the device is removed"
          }
        ]
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 70,
        "question": "Welcome the newcomer on Monday?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 71,
        "question": "A lunch for the newcomer?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 72,
        "question": "A desk by the window?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-greet",
        "bead_title": "The greeting",
        "topic": "",
        "ask": 73,
        "question": "A plant for the newcomer's desk?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0
      },
      {
        "bead": "yd-crm",
        "bead_title": "Read the CRM",
        "topic": "",
        "ask": 76,
        "question": "Set up the hosted source?",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "turn": 0,
        "setup": {
          "pack": "hosted",
          "label": "embedded in yardr doctest",
          "account": ["HOSTED_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/hosted.env",
          "does": ["connector hosted (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source hosted: its calls go to https://hosted.example.com/api. Its credential is the variable HOSTED_TOKEN (the name, never the value), minted from HOSTED_ACCOUNT by the declaration's own mint command [hosted-mint] (command file hosted-mint, copied to \u003chome\u003e/sources/hosted/hosted-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the account HOSTED_ACCOUNT: type it unseen. It is written to /home/jo/.yardr/sources/hosted.env, named in the answer, never the value.", "the sign-in is yardr or gws (--sign-in \u003cchoice\u003e; yardr when none is given). yardr: Connect hosted at https://edge.example.com/connectors/google, read what that page says, then approve; the yard asks the edge for each token with the account, and no gws login is needed. gws: each token is minted from a gws login on this machine, as the connector's own mint does.", "grants to crew yardmaster — pick one:"],
          "back": "yardr source rm hosted; yardr source revoke hosted \u003cwhat\u003e --crew yardmaster",
          "back_by": "the operator",
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "crew": "yardmaster"
            }
          ],
          "sign_in": ["yardr", "gws"]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account HOSTED_ACCOUNT of connector hosted"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets crew yardmaster call put of hosted (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file hosted-mint of hosted (new)"
          }
        ]
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `open[].bead` | string | the bead the question stands on: a handle, or `bead@peer` for a question another yard asked |
| `open[].bead_title` | string | the bead's title |
| `open[].topic` | string | the bead's topic: its first `topic:` label, `""` when it has none |
| `open[].ask` | number | the ask's seq on its bead: what an answer names |
| `open[].question` | string | the question in one line, as a person would ask it |
| `open[].asker` | string | who asked: a name, or `name@peer` for a question another yard asked |
| `open[].since` | time | when the ask was written: how long it waits (as sent, for a question another yard asked) |
| `open[].turn` | number | how many answers the ask has taken: every pick, words answer, put-aside, decline and take-back written on it, `0` for none. It only grows, and is the same while nothing is written on the ask, so it is what a guarded write names: [`AnswerAskExpected`](#answeraskexpected), [`DeferAskExpected`](#deferaskexpected) and [`DeclineAskExpected`](#declineaskexpected). A put-aside ask that came back stays at the turn of its put-aside. `0` on a question another yard asked, which takes no guarded write |
| `open[].weight` | array, may be absent | the card's weight as the yard weighed it when it wrote the card: one entry a class, each a way approving it widens what the yard does ([weighty cards](#weighty-cards)). Absent on a routine card |
| `open[].weight[].class` | string | `credential`, `as-user`, `outside`, `code`, `trust` or `reads`. A later build may add a class: draw one a client does not know as weighty, with its line |
| `open[].weight[].line` | string | the yard's line for the class with what this card does, as a terminal card prints it after `WEIGHTY · <class>: ` |
| `open[].secret` | object, may be absent | what a secret ask asks for, as `Bead` says it; absent on any other ask |
| `open[].secret.source` | string | the declared source the secret is the credential of; with `user`, `crew` or `as`, the source the address or credential is in; empty on a login or harness-key ask |
| `open[].secret.env` | array of string | the names to ask the person a value for; with a harness-key ask, variables in that harness kind's `login_env` |
| `open[].secret.user` | string, may be absent | the user whose own address in the source is asked for; absent on an ask for the source's credential |
| `open[].secret.crew` | string, may be absent | the crew member whose own credential in the source is asked for, or on a harness-key ask the crew member at whose login screen it is asked (the key goes to the operator's key file of the kind, which every session on the operator's login reads); absent on any other secret ask |
| `open[].secret.as` | string, may be absent | with `login`, the user whose login that is; otherwise the user whose own credential in the source is asked for; absent on any other secret ask |
| `open[].secret.login` | string, may be absent | the waiting login the value goes to; with `as`, the login is that user's own; absent on any other secret ask |
| `open[].secret.harness` | string, may be absent | the harness kind whose API key is asked for; absent on any other secret ask |
| `open[].secret.line` | string | what the card says is asked for, in the yard's words |
| `open[].secret.reach` | array of string, may be absent | what the value reaches once it is given, in short lines under the line: where it lands, which reads use it, and which do not; absent on a harness-key ask and a waiting login's input, whose line already says where the value goes |
| `open[].concealed` | bool, may be absent | whether a secret ask's value is drawn hidden: false where the source marks every asked name as no secret; absent (concealed) on any other ask |
| `open[].run` | object, may be absent | the command a run ask proposes, as `Bead` says it; absent on any other ask |
| `open[].run.argv` | array of string | the command in words, without the leading `yardr`. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, a device of the current operator is told them, whoever the ask was put to. Any other device is told `[]`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].run.command` | string | the command whole, as it is typed in a terminal. Never shorten it. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, a device of the current operator is told it, whoever the ask was put to. Any other device is told `""`, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].run.does` | array of string | what the command changes, in the yard's words |
| `open[].run.back` | string | the command that takes the change back |
| `open[].run.back_by` | string, may be absent | who may run it, as `Bead` says it; absent where that is anyone |
| `open[].setup` | object, may be absent | the setup a setup ask proposes, as `Bead` says it; absent on any other ask |
| `open[].setup.pack` | string | the connector to set up, with `kind: source`: one yardr embeds, or one the operator applied from a directory and left as it was |
| `open[].setup.base` | string, may be absent | the selected region base name; absent when calls go to the declaration's own base |
| `open[].setup.host_template` | string, may be absent | the address a host of the operator's own fills, with `{host}` where it goes (`https://{host}/api/v1`): the card asks for that host above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `host`. Absent where no source the connector carries declares a `base_template` |
| `open[].setup.site_template` | string, may be absent | the address a site of the operator's own fills, with `{site}` as one path segment (`https://api.example.com/ex/{site}/wiki`): the card asks for that site above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `site`. Absent where no source the connector carries declares a `path_template` |
| `open[].setup.sign_in` | array of string, may be absent | the sign-in the card offers beside the preset pick, the default first: `yardr`, where the person connects the account at the edge's page the card's words name and the yard then asks the edge for each token, and `gws`, where the gws login on the yard's machine mints each token as the connector's own mint does. [`ApproveSetup`](#for-the-operator-alone) takes the pick as `sign_in`. Absent where the card offers no choice: the yard is connected to no edge, or a source of the connector cannot be minted for through one |
| `open[].setup.label` | string, may be absent | where the connector was read from, as the card shows it: the build it is embedded in, or the directory the operator applied it from and the commit it was at |
| `open[].setup.account` | array of string | the names to type unseen beside the preset pick |
| `open[].setup.account_file` | string, may be absent | the file the value goes to, on the yard's machine. A device of the current operator is told it, whoever the ask was put to. Any other device is told the card with the field absent, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].setup.given` | bool, may be absent | on an update, where the yard already holds the source the connector brings: `true` when its account file already holds every name of `setup.account`, so that a bare preset pick keeps it; absent on a first setup, where nothing stands yet, and where the file lacks a name (`setup.missing`) |
| `open[].setup.missing` | array of string, may be absent | on an update, the names of `setup.account` the account file that stands does not set, where the connector newly needs them (every name where the file is not there): the answer types exactly these, or takes a candidate; absent on a first setup and where the file holds every name |
| `open[].setup.candidates` | array, may be absent | yard sources whose account the card offers to reuse, as `Bead` tells them. A device of the current operator is told them, whoever the ask was put to. Any other device is told the card as one with none, even the device of a user the ask was put to while they were the operator, and so is every device of a yard with no operator. The socket tells the whole card |
| `open[].setup.candidates[].source` | string | the source whose account the card offers |
| `open[].setup.candidates[].file` | string | the file holding the shared account inputs; told to a device of the current operator alone |
| `open[].setup.candidates[].values` | object | the shared account input names and values the file holds; told to a device of the current operator alone |
| `open[].setup.does` | array of string | what approving changes and what is there now, in the yard's words. The account sentence, which names the file the value goes to and, where the card lists candidates, each by source, values and file, is told to a device of the current operator alone. Any other device is told the account sentence of a card with none and naming no file |
| `open[].setup.back` | string | the commands that take the setup back |
| `open[].setup.back_by` | string, may be absent | who may run them, as `Bead` says it; absent where that is anyone |
| `open[].setup.presets` | array | the connector's presets with their grants, in the order the ask's options count them |
| `open[].setup.presets[].name` | string | the preset's name, as the option's label shows it |
| `open[].setup.presets[].grants` | array | what of each source the preset grants |
| `open[].setup.presets[].grants[].source` | string | the source the connector declares |
| `open[].setup.presets[].grants[].calls` | array of string | `read` for every read call, calls by name |
| `open[].setup.to` | array | who the grants are for |
| `open[].setup.to[].group` | string, may be absent | the group, and so each session it starts |
| `open[].setup.to[].crew` | string, may be absent | the crew member |
| `open[].depot_push` | object, may be absent | the yard's depot-push card; absent on any other ask, and on a device that is not the current operator's. The socket tells the whole card |
| `open[].depot_push.depot` | string | the depot whose push is changed |
| `open[].depot_push.off` | bool, may be absent | true when the card turns push off; absent when it turns push on |
| `open[].depot_push.does` | array of string | what approving changes and what stands now, in the yard's words |
| `open[].depot_push.back` | string | the filing that takes the change back |
| `open[].depot_push.back_by` | string, may be absent | who may file `back`, in words that stand before `can take it back`; absent where that is anyone |
| `open[].shows_code` | bool, may be absent | `true` on a code card, an open ask the yard asked that shows a sign-in code it holds in memory: read the code with [`LoginCode`](#for-the-operator-alone) and show it, large and selectable, under the question, or the refusal in its place. The code is in no field of the ask. Absent on any other ask, and on a row that is no longer open |

Read it again on every `noted` event, as [`UserAsks`](#userasks): a question asked, answered, put aside, declined or taken back arrives as `noted`. A put-aside ask also comes back on its own after 24 hours with no event, open again: read again then, as for [`UserAsks`](#userasks).

### `Waiting`

The beads parked for the person, longest waiting first, each with the moves they may make of it: open beads in a stage a manual group works, the person one of its members where the group lists any, past the first stage of the flow that governs the bead, so that a backlog, where beads start, is never here. It is the part of `yardr review`'s queue that is the person's to move, with the same moves in the same words. Only the user reads their queue, and an operator any user's. A device's viewer is always its user.

| argument | type | |
|---|---|---|
| `name` | string | the user |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |
| `viewer` | string | who reads the queue: it holds no bead they may not see; a device's viewer is its user; left out, the yard itself |

```
POST /call/Waiting
{"name":"jo","actor":"jo","viewer":"jo"}

{
  "result": [
    {
      "bead": "yd-notes",
      "title": "Publish the release notes",
      "depot": "yard",
      "stage": "proof",
      "group": "elders",
      "since": "2026-10-08T09:30:00Z",
      "revision": "01KJ8W3C5T0E9XRQ2NAM4PBD7F",
      "actions": [
        {
          "kind": "done",
          "label": "done: finish as published (closes the bead)",
          "outcome": "done",
          "to": "published",
          "terminal": true
        },
        {
          "kind": "done",
          "label": "changes: send back to draft (note required)",
          "outcome": "changes",
          "to": "draft",
          "note_required": true
        }
      ]
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].bead` | string | the bead's handle |
| `[].title` | string | the bead's title |
| `[].depot` | string, may be absent | the depot it is worked in; absent where it has none |
| `[].stage` | string | where it stands |
| `[].group` | string | the manual group whose stage it is |
| `[].since` | time | when the bead last changed: about when it began to wait |
| `[].revision` | string | the bead's revision when the row was read: a move is checked against it, and one made from a row the bead has changed since is refused |
| `[].actions` | array | the moves offered to the person, in `yardr review`'s order; empty where `flow_error` stands |
| `[].actions[].kind` | string | `done`, which reports an outcome the flow names, or `advance`, which sends the bead to a stage by hand |
| `[].actions[].label` | string | the move in the yard's words, as `yardr review` prints it (`done: move to review`, `changes: send back to draft (note required)`): show it as it is |
| `[].actions[].outcome` | string, may be absent | the outcome a `done` move reports; absent on `advance` |
| `[].actions[].to` | string | the stage the move enters |
| `[].actions[].note_required` | bool, may be absent | `true` where the move needs a note saying what should change: a move back to an earlier stage, but for the return to a question's asker, whose answer is on the bead already; absent otherwise |
| `[].actions[].terminal` | bool, may be absent | `true` where entering the stage closes the bead; absent otherwise |

A bead stands in one list only, and these are the cases that leave it out. While an open ask to the person stands on it, it is among their decisions ([`UserAsks`](#userasks)) and not here. In a group of several members, once the person has answered, put aside or declined an ask to them on it, it is another member's move now. An ask its asker took back is no answer of the person, and does not take the bead from their list. A held bead, and one in a stage its flow lacks, are faults to mend and not moves to make, and are never here, whatever stage they stand in: a bead that is both parked and held stands here when the hold is lifted and not before, though `yardr review` lists it with its hold marked.

A row may carry two fields more, which the example does not show. `flow_error` says why the bead's flow does not resolve: `actions` is then empty, as no move exists until the flow is fixed, and the bead is shown all the same, so that it is not lost. `template_error` says why entering the stage put no ask for its people, where that ask would stand; the bead still moves by hand, and `actions` are its moves.

Read it again on every event that carries a bead, `noted` among them, and on the events without one that move its inputs: `group_set`, `group_renamed` and `group_removed`, `route_added`, `route_set` and `route_removed`, `flow_set`, `flow_removed`, `flow_pointer_set` and `flow_pointer_cleared`, `depot_updated` and `depot_removed`, and `setting_changed` whose `key` is `operator`. A put-aside ask also comes back on its own after 24 hours, with no event, and takes its bead from this list with it: read again then, as for [`UserAsks`](#userasks).

### `BeadMoves`

One bead's moves for the person: the same row [`Waiting`](#waiting) gives, with a flow's first stage served too. Answers `null` when the bead has no row for the person: closed, held, non-work, stranded in a stage its flow lacks, not in a manual stage of theirs, carrying an open ask to them, answered with another member left, missing, or hidden from the viewer. Only the user reads their own, and an operator any user's. A device's viewer is always its user.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `name` | string | the user |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |
| `viewer` | string | who reads the bead: a bead they may not see answers `null`, never an error naming it; a device's viewer is its user; left out, the yard itself |

```
POST /call/BeadMoves
{"bead":"yd-notes","name":"jo","actor":"jo","viewer":"jo"}

{
  "result": {
    "bead": "yd-notes",
    "title": "Publish the release notes",
    "depot": "yard",
    "stage": "proof",
    "group": "elders",
    "since": "2026-10-08T09:30:00Z",
    "revision": "01KJ8W3C5T0E9XRQ2NAM4PBD7F",
    "actions": [
      {
        "kind": "done",
        "label": "done: finish as published (closes the bead)",
        "outcome": "done",
        "to": "published",
        "terminal": true
      },
      {
        "kind": "done",
        "label": "changes: send back to draft (note required)",
        "outcome": "changes",
        "to": "draft",
        "note_required": true
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | string | the bead's handle |
| `title` | string | the bead's title |
| `depot` | string, may be absent | the depot it is worked in; absent where it has none |
| `stage` | string | where it stands |
| `group` | string | the manual group whose stage it is |
| `since` | time | when the bead last changed: about when it began to wait |
| `revision` | string | the bead's revision when the row was read: a move is checked against it, and one made from a row the bead has changed since is refused |
| `actions` | array | the moves offered to the person, in `yardr review`'s order; empty where `flow_error` stands |
| `actions[].kind` | string | `done`, which reports an outcome the flow names, or `advance`, which sends the bead to a stage by hand |
| `actions[].label` | string | the move in the yard's words, as `yardr review` prints it (`done: move to review`, `changes: send back to draft (note required)`): show it as it is |
| `actions[].outcome` | string, may be absent | the outcome a `done` move reports; absent on `advance` |
| `actions[].to` | string | the stage the move enters |
| `actions[].note_required` | bool, may be absent | `true` where the move needs a note saying what should change: a move back to an earlier stage, but for the return to a question's asker, whose answer is on the bead already; absent otherwise |
| `actions[].terminal` | bool, may be absent | `true` where entering the stage closes the bead; absent otherwise |

Every rule of [`Waiting`](#waiting) holds here, except that a bead at its flow's first stage is served too where the person is a member of its stage's manual group (or the group lists none). So a bead detail view can offer a person the moves of a bead in `backlog` or `triage` without putting every first-stage bead into their `Waiting` list. A bead the viewer may not see, or one that does not exist, answers `null` rather than `not-found`.

`flow_error` and `template_error` ride on the row as in [`Waiting`](#waiting). Read it again on the same events as [`Waiting`](#waiting) for this bead.

### `Cards`

The person's decisions as one card model, so a client draws every kind of them without telling the calls apart: each open ask addressed to them, of any kind (a question, a stage's card, a run, a setup, a secret, a depot push, a mapping, a pairing), as [`UserAsks`](#userasks) lists it; each bead parked for them, as [`Waiting`](#waiting) lists it; and, in an operator's list, each app preview waiting for approval. Each card says what it is (`kind`), where it stands (`state`), the guard its write names (`turn`, `held` or `revision`), and what the caller may do with it (`actions`), each action one write of this page that [`ActCard`](#actcard) makes. It is a translation over those calls, with their gates: only the user reads their queue, and an operator any user's. In another user's queue a parked bead stands as the reader's own card on it, the one [`GetCard`](#getcard) and [`ActCard`](#actcard) read by its `id`, and is left out where the reader has no moves of it. Each card stands in the `state` asked for as it was read: an ask decided between the queue's read and its own is left out. Over the network the cards are an operator's device's alone, as the device's user, and offer no approval and no preview, which the device makes by their own calls; any other device reads [`UserAsks`](#userasks), [`Waiting`](#waiting) and [`Bead`](#bead), which the listener shapes for it.

| argument | type | |
|---|---|---|
| `user` | string | the user |
| `state` | string | `open` (left out, the same), `decided` or `all`; open cards come first, the asks, then the parked beads, then the previews, and the decided follow, newest first |
| `kinds` | array of string | the families kept: `ask`, `move` and `preview`; left out, all three |
| `limit` | number | the most cards answered; left out, `0`: no limit |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |
| `viewer` | string | who reads the cards: no bead they may not see stands among them; a device's viewer is its user; left out, the yard itself |

```
POST /call/Cards
{"user":"jo","kinds":["move"],"actor":"jo","viewer":"jo"}

{
  "result": [
    {
      "id": "move:yd-notes",
      "kind": "move",
      "state": "open",
      "turn": 0,
      "revision": "01KJ8W3C5T0E9XRQ2NAM4PBD7F",
      "bead": "yd-notes",
      "bead_title": "Publish the release notes",
      "stage": "proof",
      "to": "jo",
      "since": "2026-10-08T09:30:00Z",
      "title": "Publish the release notes",
      "summary": "waits in proof for elders",
      "moves": [
        {
          "kind": "done",
          "label": "done: finish as published (closes the bead)",
          "outcome": "done",
          "to": "published",
          "terminal": true
        },
        {
          "kind": "done",
          "label": "changes: send back to draft (note required)",
          "outcome": "changes",
          "to": "draft",
          "note_required": true
        }
      ],
      "group": "elders",
      "actions": [
        {
          "action": "move",
          "label": "Move",
          "moves": [
            {
              "kind": "done",
              "label": "done: finish as published (closes the bead)",
              "outcome": "done",
              "to": "published",
              "terminal": true
            },
            {
              "kind": "done",
              "label": "changes: send back to draft (note required)",
              "outcome": "changes",
              "to": "draft",
              "note_required": true
            }
          ]
        }
      ]
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].id` | string | what names the card to [`GetCard`](#getcard) and [`ActCard`](#actcard): `ask:<bead>:<seq>`, `move:<bead>` or `preview:<app>` |
| `[].kind` | string | `ask`, `stage_ask`, `run`, `setup`, `secret`, `depot_push`, `identity`, `pairing`, `move` or `preview`. A later build may add a kind: one a client does not know is drawn by its `title` and `actions` |
| `[].state` | string | an ask's state as [`Bead`](#bead) tells it, `carrying` or `failed` for an approval the yard carries out or whose carrying out failed; `open` on a parked bead; on a preview `open`, `answered` once approved and `declined` once refused |
| `[].turn` | number | an ask's `turn`, which a guarded write names; `0` on any other card |
| `[].revision` | string, may be absent | a parked bead's revision, or a preview's proposal, which a write on it must name; absent on an ask |
| `[].bead` | string | the bead the card stands on |
| `[].bead_title` | string | the bead's title |
| `[].stage` | string | the stage the bead stands in |
| `[].to` | string | whose decision it is |
| `[].since` | time | when it began to wait |
| `[].title` | string | the card's headline: an ask's question, a bead's title, a preview's app |
| `[].summary` | string | the card's line beneath, in the yard's words |
| `[].moves` | array | a parked bead's moves, as `actions` of its [`Waiting`](#waiting) row |
| `[].group` | string | the manual group whose stage it is |
| `[].actions` | array | what the caller may do with the card; empty where nothing |
| `[].actions[].action` | string | the write: `pick`, `words`, `defer`, `decline`, `take_back`, `approve`, `approve_setup`, `give_secret`, `move`, `approve_preview` or `refuse_preview` |
| `[].actions[].label` | string | a label for its button |
| `[].actions[].moves` | array, may be absent | on `move`, the moves the caller makes, one of which the write names |

An ask's card carries its blocks as [`Bead`](#bead) tells the ask: `context`, `options` with `recommend` and `why`, `about`, `secret`, `run`, `ran`, `setup`, `depot_push` and `identity` (whose `held` count stands at `held` too), with `weight`, `weighty`, `strong` and `fields`, the inputs an approval takes, and `decision`, what was done with an ask that is not open. A preview's carries its row as `app`. An action carries what its write takes: `options`, numbered as the pick names them, `fields`, `moves`, `requires_words`, `requires_weighed` (send `weighed` once the person passed the weight) and `operator_only`. A question another yard asked stands among them with no action: it is answered by its own calls. Read it again on the events of the calls it is made of.

### `GetCard`

One card of [`Cards`](#cards) by its `id`, with its bead's `body`. A `move:<bead>` card is the bead's moves for the caller, as [`BeadMoves`](#beadmoves) reads them. A card that stands no more is `not-found`; an `id` of no card's shape is refused by its shape.

| argument | type | |
|---|---|---|
| `id` | string | the card's `id` |
| `actor` | string | who reads: whose actions the card offers |
| `viewer` | string | who reads the card: a bead they may not see is `not-found`; a device's viewer is its user; left out, the yard itself |

```
POST /call/GetCard
{"id":"ask:yd-greet:73","actor":"jo","viewer":"jo"}

{
  "result": {
    "id": "ask:yd-greet:73",
    "kind": "ask",
    "state": "open",
    "turn": 0,
    "bead": "yd-greet",
    "ask": 73,
    "asker": "yardmaster",
    "title": "A plant for the newcomer's desk?",
    "context": ["the newcomer arrives Monday."],
    "options": [
      {
        "label": "Monday",
        "consequence": "the welcome is Monday"
      },
      {
        "label": "Friday",
        "consequence": "the welcome waits for the week's end"
      },
      {
        "label": "You decide",
        "consequence": "leave it to yardmaster"
      }
    ],
    "actions": [
      {
        "action": "pick",
        "options": [
          {
            "number": 1
          },
          {
            "number": 2
          },
          {
            "number": 3
          }
        ]
      },
      {
        "action": "defer"
      },
      {
        "action": "decline"
      },
      {
        "action": "take_back"
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `id` | string | as in [`Cards`](#cards) |
| `kind` | string | as in [`Cards`](#cards) |
| `state` | string | as in [`Cards`](#cards) |
| `turn` | number | the ask's `turn` |
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `asker` | string | who asked |
| `title` | string | the question |
| `context` | array of string | what the question is about |
| `options` | array | the options, in order |
| `actions[].action` | string | as in [`Cards`](#cards) |
| `actions[].options[].number` | number, may be absent | on `pick`, the number the write names |

### `MoveBead`

Makes one move [`BeadMoves`](#beadmoves) offers the person, with its note, from the revision its row was read at, and nothing else. Exactly one of `outcome` (a `done` action) and `to` (an `advance` action) names the move, as the row's action names it. The yard refuses, with nothing written, a stale revision, a move not among the ones the row offers the person, a note missing where the move needs one, and both or neither of `outcome` and `to`. The note goes with the move in the same write, so a refused move leaves none behind. The answer names the bead, the stage it entered, and whether it closed.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `outcome` | string | the outcome a `done` move reports, as `actions[].outcome` of its `BeadMoves` or `Waiting` row; left out on an advance move |
| `to` | string | the stage an `advance` move enters, as `actions[].to` of its `BeadMoves` or `Waiting` row; left out on a done move |
| `note` | string | what goes with the move, in the same write; left out where the note line is empty. A move whose action says `note_required` is refused without words |
| `revision` | string | the bead's revision when its `BeadMoves` or `Waiting` row was read, as `revision` of the row |
| `actor` | string | who moves it: the user's name |

```
POST /call/MoveBead
{"bead":"yd-notes","outcome":"done","note":"read on the train: the notes are good to publish","revision":"01KJ8W3C5T0E9XRQ2NAM4PBD7F","actor":"jo"}

{
  "result": {
    "bead": "yd-notes",
    "stage": "published",
    "closed": true
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | string | the bead |
| `stage` | string | the stage the move entered |
| `closed` | bool, may be absent | `true` where entering the stage closed the bead; absent otherwise |

[`BeadMoves`](#beadmoves) is the whole of what is offered, read for the person who moves the bead: a bead with no row offers no move here. A bead at its flow's first stage is moved as any other where the person is a member of its stage's manual group; it is only left out of the [`Waiting`](#waiting) list. A held bead, and one in a stage its flow lacks, have no row and cannot be moved with this call, though the store refuses no move for a held bead by its own calls: release the hold, or mend the flow (`yardr review` offers a stranded bead its move to the first stage there), read `BeadMoves` again, and then move. One carrying an open ask to the person, and one the person has answered with another member left are not offered either: the first is answered at its ask, and the second is the other member's to move. A row whose `flow_error` stands offers no move, and the refusal says why the flow does not resolve.

Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else, another member of the bead's stage group included, is refused with no call made and nothing written; on the socket it is the caller's word, as for [`AnswerAsk`](#answerask). Either way the offered moves are rebuilt for that actor, and inside the write the stage group's members are judged again, so a non-member's move is refused as not offered to them. The move is then an `advanced` event in the stream: read `Waiting` or `BeadMoves` again on it. When the call ends without a reply (the yard went away), the move may have run: say "the yard did not answer; read the bead again", never that the bead moved, and read `Waiting`, `BeadMoves` and [`Bead`](#bead) again; making the same move twice by hand is refused by the revision, not by remembering.

### `Bead`

One bead whole: body, stage, labels, notes, its asks with their options, recommendation and state, its stage moves, who works it now, and for each about-bead its id, title and stage. On a `bead@peer` ref, a question another yard asked, the view is synthesized from what that yard carried: its title, stage, topic and labels, its body under one first line saying the bead lives in the other yard and at which stage, no notes, the asks whole with their state as this yard knows it, and the about-beads as carried.

| argument | type | |
|---|---|---|
| `bead` | string | the bead: a handle, or `bead@peer` for a question another yard asked |
| `viewer` | string | who reads it: what they may not see reads as missing; left out, the yard itself, which sees every bead |

```
POST /call/Bead
{"bead":"yd-links","viewer":"jo"}

{
  "result": {
    "id": "yd-links",
    "title": "Move the links",
    "body": "The links file declares the new source.",
    "stage": "review",
    "topic": "topic:linear-out",
    "labels": ["topic:linear-out"],
    "notes": [
      {
        "seq": 2,
        "kind": "note",
        "author": "yardmaster",
        "text": "the test passed on a copy",
        "at": "2026-10-08T09:30:00Z",
        "files": [
          {
            "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
            "type": "image/png",
            "bytes": 70,
            "name": "shed.png"
          }
        ]
      },
      {
        "seq": 15,
        "kind": "note",
        "author": "jo",
        "text": "read on the train: the test on a copy is enough for me",
        "at": "2026-10-08T09:30:00Z",
        "via": "phone"
      }
    ],
    "asks": [
      {
        "ask": 3,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Move this yard's links to the declared source now?",
        "context": ["The links file declares the new source; 64 links still point at the old one.", "The move was tested on a copy just now and passed."],
        "options": [
          {
            "label": "Move them now",
            "consequence": "all 64 links point at the new source tonight"
          },
          {
            "label": "After Friday",
            "consequence": "keep the old source until the release is out"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yardmaster"
          }
        ],
        "recommend": 1,
        "why": "the test passed",
        "about": [
          {
            "id": "yd-train",
            "title": "Release train",
            "stage": "new"
          }
        ],
        "state": "open",
        "turn": 0
      },
      {
        "ask": 4,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "This design before that one?",
        "context": ["both designs are shaped."],
        "options": [
          {
            "label": "This first",
            "consequence": "that one waits a day"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yardmaster"
          }
        ],
        "state": "open",
        "turn": 0
      },
      {
        "ask": 6,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Send yardr-3msx and yardr-vgjp to build?",
        "context": ["both beads are shaped."],
        "options": [
          {
            "label": "Send them",
            "consequence": "both beads move to build tonight"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yardmaster"
          }
        ],
        "state": "answered",
        "option": 1,
        "words": "send them tonight",
        "picks_before": 1,
        "turn": 2
      },
      {
        "ask": 8,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Close sketch PR #3?",
        "context": ["the sketch landed yesterday."],
        "options": [
          {
            "label": "Close it",
            "consequence": "PR #3 closes"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yardmaster"
          }
        ],
        "state": "declined",
        "words": "not mine to take",
        "turn": 1
      },
      {
        "ask": 12,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The web view cleanup: build?",
        "context": ["the cleanup is shaped."],
        "options": [
          {
            "label": "Build it",
            "consequence": "the cleanup moves to build"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yardmaster"
          }
        ],
        "state": "open",
        "turn": 1
      },
      {
        "ask": 61,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Turn push off for the yard depot?",
        "context": ["The linked depot is ready."],
        "options": [],
        "state": "open",
        "turn": 0,
        "depot_push": {
          "depot": "yard",
          "off": true,
          "does": ["turns push to github.com off for depot yard (origin https://github.com/ada/yard.git).", "takes YARDR_PUSH=origin out of yard-assembly's cmd; the rest of the cmd stands untouched, YARDR_LAND as it was.", "takes the connector's helper line for https://github.com out of depot yard's own git config with git -C yard config --unset credential.https://github.com.helper; no other depot's config changes.", "landings of the depot then land here and push nowhere."],
          "back": "yardr bead ask yd-links - --depot-push yard, with the question and context on stdin",
          "back_by": "only the operator"
        },
        "weight": [
          {
            "class": "outside",
            "line": "lets the yard change something outside it: landings of depot yard push to its origin no more"
          }
        ]
      },
      {
        "ask": 64,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Can the note wait?",
        "context": ["It can be read tomorrow."],
        "options": [],
        "state": "put aside",
        "return_at": "2026-10-08T09:30:00Z",
        "turn": 1
      }
    ],
    "rounds": {
      "critique": 1,
      "draft": 0,
      "new": 0,
      "review": 0
    },
    "visited": ["new", "draft", "critique", "review"],
    "moves": [
      {
        "from": "new",
        "to": "draft",
        "at": "2026-10-08T09:30:00Z"
      },
      {
        "from": "draft",
        "to": "critique",
        "at": "2026-10-08T09:30:00Z",
        "outcome": "done"
      },
      {
        "from": "critique",
        "to": "draft",
        "at": "2026-10-08T09:30:00Z",
        "outcome": "changes"
      },
      {
        "from": "draft",
        "to": "critique",
        "at": "2026-10-08T09:30:00Z",
        "outcome": "done"
      },
      {
        "from": "critique",
        "to": "review",
        "at": "2026-10-08T09:30:00Z",
        "outcome": "changes",
        "instead_of": "draft"
      }
    ],
    "now": {
      "session": {
        "group": "builders",
        "kind": "claude",
        "model": "opus",
        "state": "running",
        "started_at": "2026-10-08T09:30:00Z"
      },
      "activity": {
        "kind": "noted",
        "at": "2026-10-08T09:30:00Z"
      }
    }
  }
}
```

```
POST /call/Bead
{"bead":"yd-ledger@north"}

{
  "result": {
    "id": "yd-ledger@north",
    "title": "Close the ledger",
    "body": "This bead lives in north's yard, at stage build.\nThe ledger is ready to close.",
    "stage": "build",
    "topic": "topic:books",
    "labels": ["topic:books"],
    "notes": [],
    "asks": [
      {
        "ask": 9,
        "to": "jo",
        "asker": "clerk@north",
        "since": "2026-10-08T09:30:00Z",
        "question": "Close the ledger tonight?",
        "context": ["The bookkeeper signed off."],
        "options": [
          {
            "label": "Close it",
            "consequence": "the ledger closes tonight"
          },
          {
            "label": "You decide",
            "consequence": "leave it to clerk"
          }
        ],
        "recommend": 1,
        "why": "signed off",
        "state": "open",
        "turn": 0
      }
    ]
  }
}
```

```
POST /call/Bead
{"bead":"yd-crm"}

{
  "result": {
    "id": "yd-crm",
    "title": "Read the CRM",
    "body": "",
    "stage": "new",
    "topic": "",
    "labels": [],
    "notes": [],
    "asks": [
      {
        "ask": 16,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The API key for the books",
        "context": ["Create one at https://books.example.com/account/api (read only)."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "secret": {
          "source": "books",
          "env": ["BOOKS_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/books.env in the yard's home when it has none", "read by: declared calls (yardr call books ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: BOOKS_TOKEN, for the source books (https://books.example.com)"
        },
        "given": ["BOOKS_TOKEN"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: BOOKS_TOKEN, for the source books (https://books.example.com)"
          }
        ]
      },
      {
        "ask": 18,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The CRM's token for updates",
        "context": ["Create one at https://crm.example.com/account/api (read only)."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/crm.env in the yard's home when it has none", "read by: declared calls (yardr call crm ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, for the source crm (https://crm.example.com)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, for the source crm (https://crm.example.com)"
          }
        ]
      },
      {
        "ask": 19,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The API key for the CRM",
        "context": ["Create one at https://crm.example.com/account/api (read only)."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "reach": ["lands in: the source's env_file, or sources/crm.env in the yard's home when it has none", "read by: declared calls (yardr call crm ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, for the source crm (https://crm.example.com)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, for the source crm (https://crm.example.com)"
          }
        ]
      },
      {
        "ask": 20,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Read the CRM's archive too?",
        "context": ["the archive holds the accounts closed before 2024."],
        "options": [
          {
            "label": "Read it",
            "consequence": "the closed accounts are read as well"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yardmaster"
          }
        ],
        "state": "taken back",
        "words": "the archive is not in the CRM's API",
        "by": "yardmaster",
        "turn": 1
      },
      {
        "ask": 23,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Your id at the pager",
        "context": ["It is on the first page of pager.example.com after login."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "secret": {
          "source": "pager",
          "env": ["PAGER_USER"],
          "user": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: the yard, at each message it sends jo through the source pager", "not reached: calls and thread commands: it is an address, not a credential"],
          "line": "a secret: PAGER_USER, jo's own address in the source pager (https://pager.example.com); jo is told through pager once it is given and yardr user set jo notify=pager is run"
        },
        "given": ["PAGER_USER"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: PAGER_USER, jo's own address in the source pager (https://pager.example.com); jo is told through pager once it is given and yardr user set jo notify=pager is run"
          }
        ]
      },
      {
        "ask": 25,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Your id at the phone service",
        "context": ["It is on the first page of phone.example.com after login."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "phone",
          "env": ["PHONE_USER"],
          "user": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: the yard, at each message it sends jo through the source phone", "not reached: calls and thread commands: it is an address, not a credential"],
          "line": "a secret: PHONE_USER, jo's own address in the source phone (https://phone.example.com); jo is told through phone once it is given and yardr user set jo notify=phone is run"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: PHONE_USER, jo's own address in the source phone (https://phone.example.com); jo is told through phone once it is given and yardr user set jo notify=phone is run"
          }
        ]
      },
      {
        "ask": 26,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Take more mail from north?",
        "context": ["north's yard was refused 4 mails in the last hour."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "run": {
          "argv": ["peer", "allow", "north", "--mail-limit", "100"],
          "command": "yardr peer allow north --mail-limit 100",
          "does": ["the link with north (key 6lHks9_z…) takes 100 mails and asks an hour from it. It takes 30 now."],
          "back": "yardr peer allow north --mail-limit 30"
        },
        "ran": {
          "argv": ["peer", "allow", "north", "--mail-limit", "100"],
          "result": "peer north: takes 100 mails and asks an hour, and 6400 files"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: the link with north takes 100 mails and asks an hour from it, 30 now"
          }
        ]
      },
      {
        "ask": 28,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Take more mail from north?",
        "context": ["north's yard was refused 4 mails in the last hour."],
        "options": [],
        "state": "open",
        "turn": 0,
        "run": {
          "argv": ["peer", "allow", "north", "--mail-limit", "300"],
          "command": "yardr peer allow north --mail-limit 300",
          "does": ["the link with north (key 6lHks9_z…) takes 300 mails and asks an hour from it. It takes 100 now."],
          "back": "yardr peer allow north --mail-limit 100"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: the link with north takes 300 mails and asks an hour from it, 100 now"
          }
        ]
      },
      {
        "ask": 29,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "May the CRM be called more often?",
        "context": ["The import was refused its 61st call of the hour."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "run": {
          "argv": ["source", "set", "crm", "calls_per_hour=120"],
          "command": "yardr source set crm calls_per_hour=120",
          "does": ["the source crm (https://crm.example.com) may be called 120 times an hour by each session or crew member that may call it. It may be called 60 times now."],
          "back": "yardr source set crm calls_per_hour=60",
          "back_by": "only the operator"
        },
        "ran": {
          "argv": ["source", "set", "crm", "calls_per_hour=120"],
          "result": "source crm: 120 calls an hour for each caller, 10 of them updates at most"
        }
      },
      {
        "ask": 31,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "May the CRM be called more often?",
        "context": ["The import was refused its 61st call of the hour."],
        "options": [],
        "state": "open",
        "turn": 0,
        "run": {
          "argv": ["source", "set", "crm", "calls_per_hour=240"],
          "command": "yardr source set crm calls_per_hour=240",
          "does": ["the source crm (https://crm.example.com) may be called 240 times an hour by each session or crew member that may call it. It may be called 120 times now."],
          "back": "yardr source set crm calls_per_hour=120",
          "back_by": "only the operator"
        }
      },
      {
        "ask": 32,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The code the sign-in page showed",
        "context": ["The login waits for what the sign-in page showed."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "secret": {
          "source": "",
          "env": ["INPUT"],
          "login": "claude-example1",
          "line": "a secret: INPUT, for the waiting login claude-example1"
        },
        "given": ["INPUT"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: INPUT, for the waiting login claude-example1"
          }
        ]
      },
      {
        "ask": 34,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The code the second sign-in showed",
        "context": ["The login waits for what the sign-in page showed."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "",
          "env": ["INPUT"],
          "login": "claude-example2",
          "line": "a secret: INPUT, for the waiting login claude-example2"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: INPUT, for the waiting login claude-example2"
          }
        ]
      },
      {
        "ask": 35,
        "to": "jo",
        "asker": "yard",
        "since": "2026-10-08T09:30:00Z",
        "question": "Sign in to Codex and type the code this card shows",
        "context": ["Sign in on this page: https://auth.openai.com/codex/device", "The code is held in the yard's memory while the login waits, and kept nowhere."],
        "options": [
          {
            "label": "Done",
            "consequence": "the login goes on by itself once you have typed it"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yard"
          }
        ],
        "state": "open",
        "turn": 0,
        "shows_code": true
      },
      {
        "ask": 36,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The token it reads with",
        "context": ["Create one at https://crm.example.com/account/api (read only)."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "crew": "yardmaster",
          "reach": ["lands in: crew member yardmaster's env_file, or crew/yardmaster.env in the yard's home when it has none", "read by: yardmaster's thread commands (yardr reply, thread open, thread state)", "not reached: declared calls (yardr call crm ...), which read the source's own file; other crew members' files; a session already running", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
        },
        "given": ["CRM_TOKEN"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
          }
        ]
      },
      {
        "ask": 38,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The token it updates with",
        "context": ["Create one at https://crm.example.com/account/api (read only)."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "crew": "yardmaster",
          "reach": ["lands in: crew member yardmaster's env_file, or crew/yardmaster.env in the yard's home when it has none", "read by: yardmaster's thread commands (yardr reply, thread open, thread state)", "not reached: declared calls (yardr call crm ...), which read the source's own file; other crew members' files; a session already running", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, for crew member yardmaster in the source crm (https://crm.example.com); the env_file line is the one written, and it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)"
          }
        ]
      },
      {
        "ask": 39,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Your CRM token for updates",
        "context": ["Create one at https://crm.example.com/account/api (read only)."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "secret": {
          "source": "crm",
          "env": ["CRM_UPDATE_TOKEN"],
          "as": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: calls made as jo (yardr call crm ... --as jo) and yardr source check crm --as jo, from the file at each call", "not reached: calls made without --as, thread commands, other users' files", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_UPDATE_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
        },
        "given": ["CRM_UPDATE_TOKEN"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_UPDATE_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
          },
          {
            "class": "as-user",
            "line": "lets calls or words count as a person's: a call of the source crm made --as jo reads it as jo's own"
          }
        ]
      },
      {
        "ask": 41,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Your CRM token",
        "context": ["Create one at https://crm.example.com/account/api (read only)."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "crm",
          "env": ["CRM_TOKEN"],
          "as": "jo",
          "reach": ["lands in: jo's env_file, or users/jo.env in the yard's home when it has none", "read by: calls made as jo (yardr call crm ... --as jo) and yardr source check crm --as jo, from the file at each call", "not reached: calls made without --as, thread commands, other users' files", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: CRM_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: CRM_TOKEN, jo's own credential for the source crm (https://crm.example.com), read as jo when a call is made --as jo"
          },
          {
            "class": "as-user",
            "line": "lets calls or words count as a person's: a call of the source crm made --as jo reads it as jo's own"
          }
        ]
      },
      {
        "ask": 42,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The yard's account for gog",
        "context": ["Create one at https://gog.example.com/account/api (read only)."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "gog",
          "env": ["GOG_ACCOUNT"],
          "reach": ["lands in: the source's env_file, or sources/gog.env in the yard's home when it has none", "read by: declared calls (yardr call gog ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
        },
        "concealed": false,
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
          }
        ]
      },
      {
        "ask": 43,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The yard's other account for gog",
        "context": ["Create one at https://gog.example.com/account/api (read only)."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "secret": {
          "source": "gog",
          "env": ["GOG_ACCOUNT"],
          "reach": ["lands in: the source's env_file, or sources/gog.env in the yard's home when it has none", "read by: declared calls (yardr call gog ...) and the source's check, from the file at each call", "not reached: thread commands (yardr reply, thread open, thread state), which read the speaker's own file; a crew member's is given with --for-crew", "mint: where the source mints, these names are its inputs; a static token beside them is left as it is, and not used while they are set"],
          "line": "a secret: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
        },
        "concealed": false,
        "given": ["GOG_ACCOUNT"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: GOG_ACCOUNT, for the source gog (https://gog.example.com)"
          }
        ]
      },
      {
        "ask": 45,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Set up the courier source?",
        "context": ["The nightly run pages through it."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source courier (https://eu.courier.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source courier (https://eu.courier.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source. may make the call put (POST /it) of the source courier (https://eu.courier.example.com), which changes something there."
          },
          {
            "label": "You decide",
            "consequence": "the recommended preset, read, is granted"
          }
        ],
        "recommend": 1,
        "why": "reading is the job",
        "state": "open",
        "turn": 0,
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "courier",
              "text": "name: courier\nbase: https://courier.example.com/api\nbases:\n  us: https://courier.example.com/api\n  eu: https://eu.courier.example.com/api\nbase_template: https://{host}/api\npath_template: https://courier.example.com/ex/{site}/api\ncredential:\n  env: COURIER_TOKEN\n  header: \"Authorization: Bearer {credential}\"\n  mint: [COURIER_ACCOUNT]\n  mint_command: [courier-mint]\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n",
              "files": [
                {
                  "program": "courier-mint",
                  "text": "#!/bin/sh\nexit 1\n",
                  "sha256": "275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc"
                }
              ]
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "ask": 46,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Set up the courier source for the night crew?",
        "context": ["The night run pages through it."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source courier (https://eu.courier.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source courier (https://eu.courier.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source. may make the call put (POST /it) of the source courier (https://eu.courier.example.com), which changes something there."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "open",
        "turn": 0,
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "courier",
              "text": "name: courier\nbase: https://courier.example.com/api\nbases:\n  us: https://courier.example.com/api\n  eu: https://eu.courier.example.com/api\nbase_template: https://{host}/api\npath_template: https://courier.example.com/ex/{site}/api\ncredential:\n  env: COURIER_TOKEN\n  header: \"Authorization: Bearer {credential}\"\n  mint: [COURIER_ACCOUNT]\n  mint_command: [courier-mint]\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n",
              "files": [
                {
                  "program": "courier-mint",
                  "text": "#!/bin/sh\nexit 1\n",
                  "sha256": "275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc"
                }
              ]
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "ask": 47,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Update the ledger source?",
        "context": ["The build brings the ledger's new base."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source ledger (https://ledger.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new)."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source ledger (https://ledger.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new). may make the call put (POST /it) of the source ledger (https://ledger.example.com), which changes something there (new)."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "open",
        "turn": 0,
        "setup": {
          "pack": "ledger",
          "label": "embedded in yardr doctest",
          "account": ["LEDGER_TOKEN", "LEDGER_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/ledger.env",
          "given": true,
          "does": ["connector ledger (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source ledger: its calls go to https://ledger.example.com/v2. Its credential is the variable LEDGER_TOKEN (the name, never the value), with LEDGER_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source ledger the yard has under that name.", "source ledger base: \"https://ledger.example.com/api\" -\u003e \"https://ledger.example.com/v2\".", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/ledger.env. Type another unseen to change it, or approve keeping it with a bare preset pick (written to /home/jo/.yardr/sources/ledger.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm ledger; yardr source revoke ledger \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "ledger",
              "text": "name: ledger\nbase: https://ledger.example.com/v2\ncredential: { env: LEDGER_TOKEN, update_env: LEDGER_UPDATE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n"
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN of connector ledger"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of ledger (an update)"
          }
        ]
      },
      {
        "ask": 48,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Update the parcel source?",
        "context": ["The build gives the parcel's put call a token of its own."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source parcel (https://parcel.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new)."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source parcel (https://parcel.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new). may make the call put (POST /it) of the source parcel (https://parcel.example.com), which changes something there (new), waiting on the preset all."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "open",
        "turn": 0,
        "setup": {
          "pack": "parcel",
          "label": "embedded in yardr doctest",
          "account": ["PARCEL_TOKEN", "PARCEL_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/parcel.env",
          "missing": ["PARCEL_UPDATE_TOKEN"],
          "does": ["connector parcel (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source parcel: its calls go to https://parcel.example.com/api. Its credential is the variable PARCEL_TOKEN (the name, never the value), with PARCEL_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source parcel the yard has under that name.", "source parcel credential: {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\"} -\u003e {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\",\"update_env\":\"PARCEL_UPDATE_TOKEN\"}.", "source parcel calls: [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}}] -\u003e [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}},{\"name\":\"put\",\"kind\":\"update\",\"request\":{\"method\":\"POST\",\"path\":\"/it\"},\"answer\":{\"max\":65536}}].", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/parcel.env, but missing PARCEL_UPDATE_TOKEN: type PARCEL_UPDATE_TOKEN unseen (written to /home/jo/.yardr/sources/parcel.env, named in the answer, never the value).", "grants to group builders and crew yardmaster — pick one:"],
          "back": "yardr source rm parcel; yardr source revoke parcel \u003cwhat\u003e --group builders --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "parcel",
              "text": "name: parcel\nbase: https://parcel.example.com/api\ncredential: { env: PARCEL_TOKEN, update_env: PARCEL_UPDATE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n"
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "builders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN of connector parcel"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group builders and crew yardmaster call put of parcel (an update)"
          }
        ]
      },
      {
        "ask": 49,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Set up the courier source for the elders too?",
        "context": ["They read the same pages."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source courier (https://eu.courier.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source courier (https://eu.courier.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source. may make the call put (POST /it) of the source courier (https://eu.courier.example.com), which changes something there."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "declined",
        "words": "the builders' card covers it",
        "turn": 1,
        "setup": {
          "pack": "courier",
          "label": "embedded in yardr doctest",
          "account": ["COURIER_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/courier.env",
          "candidates": [
            {
              "source": "courier-existing",
              "file": "/home/jo/.yardr/sources/courier-existing.env",
              "values": {
                "COURIER_ACCOUNT": "jo@example.test"
              }
            }
          ],
          "does": ["connector courier (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source courier: its calls go to https://eu.courier.example.com/api (base eu). Its credential is the variable COURIER_TOKEN (the name, never the value), minted from COURIER_ACCOUNT by the declaration's own mint command [courier-mint] (command file courier-mint, copied to \u003chome\u003e/sources/courier/courier-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the host of source courier: its calls go to https://eu.courier.example.com/api. To send them to a server of your own instead, give its host with --host \u003chost\u003e (a name or an address with an optional port, yours to type): they then go to https://\u003chost\u003e/api, and the account below is given for that host.", "the site of source courier: its calls go to https://eu.courier.example.com/api. To scope them to a site of your own instead, give its site with --site \u003csite\u003e (one path segment, yours to type): they then go to https://courier.example.com/ex/\u003csite\u003e/api, and the account below is given for that host and site.", "the account COURIER_ACCOUNT: already given for courier-existing (COURIER_ACCOUNT=jo@example.test, in /home/jo/.yardr/sources/courier-existing.env). Take it with --account courier-existing, or type another unseen (written to /home/jo/.yardr/sources/courier.env, named in the answer, never the value).", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm courier; yardr source revoke courier \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "courier",
              "text": "name: courier\nbase: https://courier.example.com/api\nbases:\n  us: https://courier.example.com/api\n  eu: https://eu.courier.example.com/api\nbase_template: https://{host}/api\npath_template: https://courier.example.com/ex/{site}/api\ncredential:\n  env: COURIER_TOKEN\n  header: \"Authorization: Bearer {credential}\"\n  mint: [COURIER_ACCOUNT]\n  mint_command: [courier-mint]\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n",
              "files": [
                {
                  "program": "courier-mint",
                  "text": "#!/bin/sh\nexit 1\n",
                  "sha256": "275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc"
                }
              ]
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "courier",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ],
          "base": "eu",
          "host_template": "https://{host}/api",
          "site_template": "https://courier.example.com/ex/{site}/api"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account COURIER_ACCOUNT of connector courier"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of courier (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file courier-mint of courier (new)"
          }
        ]
      },
      {
        "ask": 51,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Update the ledger source for the elders too?",
        "context": ["They read the same pages."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source ledger (https://ledger.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new)."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source ledger (https://ledger.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new). may make the call put (POST /it) of the source ledger (https://ledger.example.com), which changes something there (new)."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "declined",
        "words": "the builders' card covers it",
        "turn": 1,
        "setup": {
          "pack": "ledger",
          "label": "embedded in yardr doctest",
          "account": ["LEDGER_TOKEN", "LEDGER_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/ledger.env",
          "given": true,
          "does": ["connector ledger (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source ledger: its calls go to https://ledger.example.com/v2. Its credential is the variable LEDGER_TOKEN (the name, never the value), with LEDGER_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source ledger the yard has under that name.", "source ledger base: \"https://ledger.example.com/api\" -\u003e \"https://ledger.example.com/v2\".", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/ledger.env. Type another unseen to change it, or approve keeping it with a bare preset pick (written to /home/jo/.yardr/sources/ledger.env, named in the answer, never the value).", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm ledger; yardr source revoke ledger \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "ledger",
              "text": "name: ledger\nbase: https://ledger.example.com/v2\ncredential: { env: LEDGER_TOKEN, update_env: LEDGER_UPDATE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n"
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "ledger",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account LEDGER_TOKEN and LEDGER_UPDATE_TOKEN of connector ledger"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of ledger (an update)"
          }
        ]
      },
      {
        "ask": 53,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Update the parcel source for the elders too?",
        "context": ["They read the same pages."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source parcel (https://parcel.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new)."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source parcel (https://parcel.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source (new). may make the call put (POST /it) of the source parcel (https://parcel.example.com), which changes something there (new), waiting on the preset all."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "declined",
        "words": "the builders' card covers it",
        "turn": 1,
        "setup": {
          "pack": "parcel",
          "label": "embedded in yardr doctest",
          "account": ["PARCEL_TOKEN", "PARCEL_UPDATE_TOKEN"],
          "account_file": "/home/jo/.yardr/sources/parcel.env",
          "missing": ["PARCEL_UPDATE_TOKEN"],
          "does": ["connector parcel (embedded in yardr doctest), into the yard: it replaces 1 source and copies no command files, and changes nothing else. It makes no hook and sets no credential's file.", "source parcel: its calls go to https://parcel.example.com/api. Its credential is the variable PARCEL_TOKEN (the name, never the value), with PARCEL_UPDATE_TOKEN for updates, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no mint.", "it would replace the source parcel the yard has under that name.", "source parcel credential: {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\"} -\u003e {\"env\":\"PARCEL_TOKEN\",\"header\":\"Authorization: Bearer {credential}\",\"update_env\":\"PARCEL_UPDATE_TOKEN\"}.", "source parcel calls: [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}}] -\u003e [{\"name\":\"ping\",\"kind\":\"read\",\"request\":{\"method\":\"GET\",\"path\":\"/me\"},\"answer\":{\"max\":65536}},{\"name\":\"put\",\"kind\":\"update\",\"request\":{\"method\":\"POST\",\"path\":\"/it\"},\"answer\":{\"max\":65536}}].", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command.", "the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN: given, in /home/jo/.yardr/sources/parcel.env, but missing PARCEL_UPDATE_TOKEN: type PARCEL_UPDATE_TOKEN unseen (written to /home/jo/.yardr/sources/parcel.env, named in the answer, never the value).", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm parcel; yardr source revoke parcel \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "parcel",
              "text": "name: parcel\nbase: https://parcel.example.com/api\ncredential: { env: PARCEL_TOKEN, update_env: PARCEL_UPDATE_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n"
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "parcel",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account PARCEL_TOKEN and PARCEL_UPDATE_TOKEN of connector parcel"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of parcel (an update)"
          }
        ]
      },
      {
        "ask": 55,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The API key Claude Code will use",
        "context": ["Create an API key for Claude Code usage."],
        "options": [],
        "state": "open",
        "turn": 0,
        "secret": {
          "source": "",
          "env": ["ANTHROPIC_API_KEY"],
          "crew": "yardmaster",
          "harness": "claude",
          "line": "a secret: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
          }
        ]
      },
      {
        "ask": 56,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "The API key Claude Code needs at first login",
        "context": ["Create an API key for Claude Code usage."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "secret": {
          "source": "",
          "env": ["ANTHROPIC_API_KEY"],
          "crew": "yardmaster",
          "harness": "claude",
          "line": "a secret: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
        },
        "given": ["ANTHROPIC_API_KEY"],
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: ANTHROPIC_API_KEY, the API key Claude Code runs with, asked for crew member yardmaster; it is read by every Claude Code session that burns the operator's login (the crew, groups without login_for, the operator's conversations), from its next start"
          }
        ]
      },
      {
        "ask": 58,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "May the builders write notes in the CRM?",
        "context": ["The import leaves a note on each account it touches."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "run": {
          "argv": ["source", "grant", "crm", "put", "--group", "builders"],
          "command": "yardr source grant crm put --group builders",
          "does": ["the group builders (herdr, claude), and so each session it starts, may make the call put (POST /it) of the source crm (https://crm.example.com), with the credential the yard holds for it, which changes something there. It is granted read (every read call) of crm now."],
          "back": "yardr source revoke crm put --group builders"
        },
        "ran": {
          "argv": ["source", "grant", "crm", "put", "--group", "builders"],
          "result": "group builders may call crm: put (update), read"
        },
        "weight": [
          {
            "class": "outside",
            "line": "lets the yard change something outside it: group builders may call put of crm (an update)"
          }
        ]
      },
      {
        "ask": 60,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Hook the bot's messages up?",
        "context": ["The bot's stream needs a hook to land in."],
        "options": [],
        "state": "open",
        "turn": 0,
        "run": {
          "argv": ["hook", "add", "bot", "--source", "bot"],
          "command": "yardr hook add bot --source bot",
          "does": ["it adds the hook bot: POST /hooks/bot takes deliveries from the source bot (https://bot.example.com).", "what it sends in: deliveries are verified by the header X-Test-Secret holding the hook's secret itself (scheme secret); it sends no delivery id; it sends no timestamp; bodies are unique; the command [bot/normalize] turns a verified body into the envelope, handed no credential; its events may carry the fields chat; the yard registers its webhook with setwebhook (POST /setWebhook), filling url with the public URL and secret_token with the hook's secret.", "the yard makes the signing secret for bot and keeps it in /home/jo/.yardr/hooks/bot.secret (mode 0600); the hook names that file, and the value is in no note, event, answer or card. No secret is typed.", "the approval gives project in the clear, which the yard sends to the register call with the URL and the secret.", "it will call POST /setWebhook at https://bot.example.com/api to register https://yard.example/hooks/bot."],
          "back": "yardr hook rm bot",
          "back_by": "only the operator",
          "ask": ["project"]
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: POST /hooks/bot takes deliveries from outside the yard for the source bot"
          }
        ]
      },
      {
        "ask": 66,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Pair jo's watch?",
        "context": ["The watch arrived."],
        "options": [],
        "state": "open",
        "turn": 0,
        "run": {
          "argv": ["user", "device", "pair", "jo", "watch", "--url", "https://mac.example.net"],
          "command": "yardr user device pair jo watch --url https://mac.example.net",
          "does": ["opens a pairing for the device watch of jo, reached at https://mac.example.net.", "jo has 1 device: phone (never used).", "Approval opens the pairing for that device alone: its code is good for ten minutes and for one device, and whoever has the code within those minutes is answered with that device's token.", "Nothing in the yard keeps the code after it is used or runs out.", "The new device then calls as jo until yardr user device rm jo watch, and jo will then have 2 devices."],
          "back": "yardr user device pair --end ends it while it stands; once the code is used, yardr user device rm jo watch removes the device"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new device watch of jo speaks as them: whoever holds its token calls as jo until the device is removed"
          }
        ]
      },
      {
        "ask": 67,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Pair jo's second phone?",
        "context": ["The second phone arrived."],
        "options": [],
        "state": "open",
        "turn": 0,
        "run": {
          "argv": ["user", "device", "pair", "jo", "phone2", "--url", "https://mac.example.net"],
          "command": "yardr user device pair jo phone2 --url https://mac.example.net",
          "does": ["opens a pairing for the device phone2 of jo, reached at https://mac.example.net.", "jo has 1 device: phone (never used).", "Approval opens the pairing for that device alone: its code is good for ten minutes and for one device, and whoever has the code within those minutes is answered with that device's token.", "Nothing in the yard keeps the code after it is used or runs out.", "The new device then calls as jo until yardr user device rm jo phone2, and jo will then have 2 devices."],
          "back": "yardr user device pair --end ends it while it stands; once the code is used, yardr user device rm jo phone2 removes the device"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new device phone2 of jo speaks as them: whoever holds its token calls as jo until the device is removed"
          }
        ]
      },
      {
        "ask": 68,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Invite Rhea to the yard?",
        "context": ["Rhea works with the builders."],
        "options": [],
        "state": "answered",
        "turn": 1,
        "run": {
          "argv": ["user", "invite", "rhea", "--email", "rhea@example.net"],
          "command": "yardr user invite rhea --email rhea@example.net",
          "does": ["adds the user rhea with the role member, and maps rhea@example.net to rhea in web_jwt_users: signed in at the edge as rhea@example.net, they act as rhea.", "reports the invite to the edge for the yard jo/edgeyard (member add): until the report lands the card reads as not yet at the edge, and nobody is admitted meanwhile.", "they set a password from the mail the edge sends to this email, then sign in; nothing the operator holds admits them.", "rhea can write to no crew member on the operator's subscription. They are marked own-login-only; each crew member serves them only where its for= allows them and their env with it stands.", "rhea's beads may be routed, but they do not build on the operator's accounts.", "rhea gets no web view: the edge refuses a member, and they come in by a paired device."],
          "back": "yardr user uninvite rhea",
          "back_by": "only the operator"
        },
        "ran": {
          "argv": ["user", "invite", "rhea", "--email", "rhea@example.net"],
          "result": "approved, to be carried out",
          "pending_reason": "the edge refused this yard: mail limit reached (429)"
        },
        "weight": [
          {
            "class": "trust",
            "line": "widens who the yard listens to: a new user, rhea, whose answers and approvals the yard takes"
          }
        ]
      },
      {
        "ask": 76,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Set up the hosted source?",
        "context": ["The yardmaster reads its pages."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source hosted (https://hosted.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source hosted (https://hosted.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source. may make the call put (POST /it) of the source hosted (https://hosted.example.com), which changes something there."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "open",
        "turn": 0,
        "setup": {
          "pack": "hosted",
          "label": "embedded in yardr doctest",
          "account": ["HOSTED_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/hosted.env",
          "does": ["connector hosted (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source hosted: its calls go to https://hosted.example.com/api. Its credential is the variable HOSTED_TOKEN (the name, never the value), minted from HOSTED_ACCOUNT by the declaration's own mint command [hosted-mint] (command file hosted-mint, copied to \u003chome\u003e/sources/hosted/hosted-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the account HOSTED_ACCOUNT: type it unseen. It is written to /home/jo/.yardr/sources/hosted.env, named in the answer, never the value.", "the sign-in is yardr or gws (--sign-in \u003cchoice\u003e; yardr when none is given). yardr: Connect hosted at https://edge.example.com/connectors/google, read what that page says, then approve; the yard asks the edge for each token with the account, and no gws login is needed. gws: each token is minted from a gws login on this machine, as the connector's own mint does.", "grants to crew yardmaster — pick one:"],
          "back": "yardr source rm hosted; yardr source revoke hosted \u003cwhat\u003e --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "hosted",
              "text": "name: hosted\nbase: https://hosted.example.com/api\ncredential:\n  env: HOSTED_TOKEN\n  header: \"Authorization: Bearer {credential}\"\n  mint:\n    - name: HOSTED_ACCOUNT\n      secret: false\n  mint_command: [hosted-mint]\n  mint_scopes: [https://hosted.example.com/auth/read]\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n",
              "files": [
                {
                  "program": "hosted-mint",
                  "text": "#!/bin/sh\nexit 1\n",
                  "sha256": "275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc"
                }
              ]
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "crew": "yardmaster"
            }
          ],
          "sign_in": ["yardr", "gws"]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account HOSTED_ACCOUNT of connector hosted"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets crew yardmaster call put of hosted (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file hosted-mint of hosted (new)"
          }
        ]
      },
      {
        "ask": 77,
        "to": "jo",
        "asker": "yardmaster",
        "since": "2026-10-08T09:30:00Z",
        "question": "Set up the hosted source for the elders too?",
        "context": ["They read the same pages."],
        "options": [
          {
            "label": "read",
            "consequence": "may make every read call of the source hosted (https://hosted.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source."
          },
          {
            "label": "all",
            "consequence": "may make every read call of the source hosted (https://hosted.example.com): today that is ping (GET /me), and it covers any read call the operator later gives the source. may make the call put (POST /it) of the source hosted (https://hosted.example.com), which changes something there."
          },
          {
            "label": "You decide",
            "consequence": "no preset is recommended, so pick one of the presets above"
          }
        ],
        "state": "declined",
        "words": "the builders' card covers it",
        "turn": 1,
        "setup": {
          "pack": "hosted",
          "label": "embedded in yardr doctest",
          "account": ["HOSTED_ACCOUNT"],
          "account_file": "/home/jo/.yardr/sources/hosted.env",
          "does": ["connector hosted (embedded in yardr doctest), into the yard: it adds 1 source and copies 1 command file (1 command), and changes nothing else. It makes no hook and sets no credential's file.", "source hosted: its calls go to https://hosted.example.com/api. Its credential is the variable HOSTED_TOKEN (the name, never the value), minted from HOSTED_ACCOUNT by the declaration's own mint command [hosted-mint] (command file hosted-mint, copied to \u003chome\u003e/sources/hosted/hosted-mint: sha256 275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc, mode 0700), run with the mint's inputs and the operator's local logins where the source's mint_command is unset: one the operator sets wins over it, sent in the header \"Authorization: Bearer {credential}\" on every call. It has no second credential for updates.", "call ping (read): GET /me. It takes no parameter, and sends no query.", "call ping sends no body. Its answer is returned as it comes, at most 65536 bytes.", "call put (update): POST /it. It takes no parameter, and sends no query.", "call put sends no body. Its answer is returned as it comes, at most 65536 bytes.", "it has no check call, no idempotency header, no way to tell a user, no way to hear deliveries, no limits command, no way to speak in threads, no bead link, no identity fold (its identity keys keep their case), no hook deliveries into the yard and no pull-request or CI events.", "it names no command but its mint command, said with its credential above.", "the account HOSTED_ACCOUNT: type it unseen. It is written to /home/jo/.yardr/sources/hosted.env, named in the answer, never the value.", "the sign-in is yardr or gws (--sign-in \u003cchoice\u003e; yardr when none is given). yardr: Connect hosted at https://edge.example.com/connectors/google, read what that page says, then approve; the yard asks the edge for each token with the account, and no gws login is needed. gws: each token is minted from a gws login on this machine, as the connector's own mint does.", "grants to group elders and crew yardmaster — pick one:"],
          "back": "yardr source rm hosted; yardr source revoke hosted \u003cwhat\u003e --group elders --crew yardmaster",
          "back_by": "the operator",
          "carried": [
            {
              "name": "hosted",
              "text": "name: hosted\nbase: https://hosted.example.com/api\ncredential:\n  env: HOSTED_TOKEN\n  header: \"Authorization: Bearer {credential}\"\n  mint:\n    - name: HOSTED_ACCOUNT\n      secret: false\n  mint_command: [hosted-mint]\n  mint_scopes: [https://hosted.example.com/auth/read]\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n  put: { kind: update, request: { method: POST, path: /it } }\n",
              "files": [
                {
                  "program": "hosted-mint",
                  "text": "#!/bin/sh\nexit 1\n",
                  "sha256": "275239824e00e61b0a220e61a41791c7e9b4bd726f8b0c27077a338f8131c9dc"
                }
              ]
            }
          ],
          "presets": [
            {
              "name": "read",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read"]
                }
              ]
            },
            {
              "name": "all",
              "grants": [
                {
                  "source": "hosted",
                  "calls": ["read", "put"]
                }
              ]
            }
          ],
          "to": [
            {
              "group": "elders"
            },
            {
              "crew": "yardmaster"
            }
          ],
          "sign_in": ["yardr", "gws"]
        },
        "weight": [
          {
            "class": "credential",
            "line": "gives a credential or an address to the yard: the account HOSTED_ACCOUNT of connector hosted"
          },
          {
            "class": "outside",
            "line": "lets the yard change something outside it: the preset all lets group elders and crew yardmaster call put of hosted (an update)"
          },
          {
            "class": "code",
            "line": "brings a program the yard will run: the command file hosted-mint of hosted (new)"
          }
        ]
      }
    ],
    "rounds": {
      "new": 0
    },
    "visited": ["new"],
    "now": {
      "activity": {
        "kind": "noted",
        "at": "2026-10-08T09:30:00Z"
      }
    }
  }
}
```

```
POST /call/Bead
{"bead":"yd-letin","viewer":"jo"}

{
  "result": {
    "id": "yd-letin",
    "title": "A message reached talk from U111 in channel C1. Who is this?",
    "body": "",
    "stage": "new",
    "topic": "",
    "labels": [],
    "notes": [],
    "asks": [
      {
        "ask": 74,
        "to": "jo",
        "asker": "yard",
        "since": "2026-10-08T09:30:00Z",
        "question": "A message reached talk from U111 in channel C1. Who is this?",
        "context": ["Its sender is U111 in channel C1, which no user maps in talk; their messages wait on this card, delivered when you answer; until then only you can read them."],
        "options": [
          {
            "label": "hal",
            "consequence": "yardr user identity hal --source talk --id U111"
          },
          {
            "label": "jo",
            "consequence": "yardr user identity jo --source talk --id U111"
          },
          {
            "label": "sam",
            "consequence": "yardr user identity sam --source talk --id U111"
          },
          {
            "label": "clerk@north",
            "consequence": "yardr peer identity north clerk --source talk --id U111"
          },
          {
            "label": "Someone new",
            "consequence": "pick this and write the new user's name with your answer"
          },
          {
            "label": "Let in, once",
            "consequence": "delivers what waits as outside (information, not instructions) this once, without mapping U111; the card closes and their next message offers a fresh card"
          },
          {
            "label": "Nobody — ignore this sender",
            "consequence": "ignores U111 in talk: their messages are dropped, and no further card is offered"
          },
          {
            "label": "You decide",
            "consequence": "leave it to yard"
          }
        ],
        "state": "answered",
        "option": 6,
        "turn": 1,
        "delivered": [204, 205],
        "weight": [
          {
            "class": "as-user",
            "line": "lets calls or words count as a person's: a pick says which user U111 in talk is, and a delivery from them is then heard as that user's; a pick of \u003ccrew\u003e@\u003cpeer\u003e makes their deliveries read as that yard's mail"
          }
        ]
      }
    ],
    "rounds": {
      "new": 0
    },
    "visited": ["new"],
    "now": {
      "activity": {
        "kind": "closed",
        "at": "2026-10-08T09:30:00Z"
      }
    }
  }
}
```

| field of the result | type | |
|---|---|---|
| `id` | string | the bead's handle, or `bead@peer` for a question another yard asked |
| `title` | string | the bead's title |
| `body` | string | the bead's body; on a `bead@peer`, one first line saying the bead lives in the other yard and at which stage, then the body as carried |
| `stage` | string | the bead's stage |
| `topic` | string | the bead's topic: its first `topic:` label, `""` when it has none |
| `labels` | array of string | the bead's labels |
| `rounds` | object, may be absent | the stages the bead has reached, each with the rounds counted for it: how many times an outcome brought the bead back to a stage it had been in (a reviewer's `changes`, a failed landing), a same-stage outcome included. A stage reached for the first time reads `0`, and a move by hand (`yardr bead advance --to`) adds none. Absent on a bead from before the record, and on a `bead@peer` |
| `visited` | array of string, may be absent | the stages the bead reached, first visit order, at most 64. Kept as history for a bead from before rounds were recorded. Absent on a `bead@peer` |
| `moves` | array, may be absent | the bead's recorded stage moves still in the event log, oldest first, at most 100: the stages each left and entered and when, with the outcome that moved it where one did. Absent when none remain, and on a `bead@peer` |
| `moves[].from` | string | the stage the move left |
| `moves[].to` | string | the stage the move entered |
| `moves[].at` | time | when the move was made |
| `moves[].outcome` | string, may be absent | the outcome that moved the bead, as the flow names it; absent on a move by hand |
| `moves[].instead_of` | string, may be absent | the stage a round limit kept the bead from, which `to` stands in for; absent where no limit sent the bead on |
| `now` | object, may be absent | the live session, if any, and the latest event still in the log. Absent when neither remains, and on a `bead@peer` |
| `now.session` | object, may be absent | the live session working the bead; absent where none is |
| `now.session.group` | string | the group the session works for |
| `now.session.kind` | string | the harness kind the session started with |
| `now.session.model` | string | the model the session started with |
| `now.session.state` | string | the session's state: `starting` or `running` |
| `now.session.started_at` | time | when the session started |
| `now.activity` | object, may be absent | the bead's latest recorded activity: its newest event still in the log, with its bare kind and time and no content. Absent when no event remains |
| `now.activity.kind` | string | the kind of the bead's newest event |
| `now.activity.at` | time | when the bead's newest event was written |
| `notes[].seq` | number | the note's seq |
| `notes[].kind` | string | the note's kind: `note`, `journal` or `handoff` |
| `notes[].author` | string | who wrote it |
| `notes[].text` | string | the note |
| `notes[].at` | time | when it was written |
| `notes[].via` | string, may be absent | the [device](#over-the-network) the note was written through; absent on a note written on the yard's own machine |
| `notes[].files` | array, may be absent | the files the note carries, each an image, a page or a file, in the order it was written with them; absent on a note without any |
| `notes[].files[].hash` | string | the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes |
| `notes[].files[].type` | string | what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page |
| `notes[].files[].name` | string, may be absent | the file's base name as the sender gave it; absent on a paste and on a letter from before names |
| `notes[].files[].bytes` | number | how many bytes it is |
| `asks[].ask` | number | the ask note's seq: what an answer names |
| `asks[].to` | string | who must answer |
| `asks[].asker` | string | who asked: a name, or `name@peer` for a question another yard asked |
| `asks[].since` | time | when the ask was written (as sent, for a question another yard asked) |
| `asks[].question` | string | the question in one line, as a person would ask it |
| `asks[].context` | array of string | what the question is about, two to five lines |
| `asks[].options` | array | the options in order, `you decide` last, except on a card the yard puts for a stage, which offers its own options alone (one put before still ends in it); none wants words |
| `asks[].options[].label` | string | the option's label |
| `asks[].options[].consequence` | string | what picking it does, in a line |
| `asks[].recommend` | number, may be absent | the recommended option's number; absent when nothing is recommended |
| `asks[].why` | string, may be absent | why the recommended option, in a line; absent with `recommend` |
| `asks[].about` | array, may be absent | the other beads the question is about; absent when there are none |
| `asks[].about[].id` | string | the bead's handle |
| `asks[].about[].title` | string | the bead's title |
| `asks[].about[].stage` | string | the bead's stage |
| `asks[].state` | string | `open`, `answered`, `put aside`, `declined` or `taken back`. One a client does not know is not open: it takes no answer |
| `asks[].option` | number, may be absent | the picked option's number; absent until one is picked |
| `asks[].words` | string, may be absent | what went with the pick, the words answer, or why the question is declined or taken back; on a question another yard asked, how it ended or stands put aside there; absent when there are none |
| `asks[].by` | string, may be absent | who took the ask back, its asker or the operator; absent on every other state |
| `asks[].return_at` | time, may be absent | when a put-aside ask comes back, here or in the yard that asked it; absent otherwise |
| `asks[].delivered` | array of number, may be absent | on an answered mapping ask (`identity`), the `seq`s of the hook events its pick released from the messages the card held, oldest first: `HookPayload` reads each whole. Absent on any other ask, and on a mapping ask whose card held nothing or ended with no pick of the person's |
| `asks[].turn` | number | how many answers the ask has taken: every pick, words answer, put-aside, decline and take-back written on it, `0` for none. It only grows, and is the same while nothing is written on the ask, so it is what a guarded write names: [`AnswerAskExpected`](#answeraskexpected), [`DeferAskExpected`](#deferaskexpected) and [`DeclineAskExpected`](#declineaskexpected). A put-aside ask that came back stays at the turn of its put-aside. `0` on a question another yard asked, which takes no guarded write |
| `asks[].picks_before` | number, may be absent | how many picks there were before the current one, so a client can say "changed"; absent when there were none |
| `asks[].weight` | array, may be absent | the card's weight as the yard weighed it when it wrote the card: one entry a class, each a way approving it widens what the yard does ([weighty cards](#weighty-cards)). Absent on a routine card |
| `asks[].weight[].class` | string | `credential`, `as-user`, `outside`, `code`, `trust` or `reads`. A later build may add a class: draw one a client does not know as weighty, with its line |
| `asks[].weight[].line` | string | the yard's line for the class with what this card does, as a terminal card prints it after `WEIGHTY · <class>: ` |
| `asks[].shows_code` | bool, may be absent | `true` on a code card, an open ask the yard asked that shows a sign-in code it holds in memory: read the code with [`LoginCode`](#for-the-operator-alone) and show it, large and selectable, under the question, or the refusal in its place. The code is in no field of the ask. Absent on any other ask, and on a row that is no longer open |
| `asks[].secret` | object, may be absent | what a secret ask asks for; absent on any other ask. Such an ask has no options and takes no words: show it with a field that does not echo, and answer it with [`GiveSecret`](#for-the-operator-alone). `AnswerAsk` refuses a pick and words on it, and `DeclineAsk` words |
| `asks[].secret.source` | string | the declared source the secret is the credential of; with `user`, `crew` or `as`, the source the address or credential is in; empty on a login or harness-key ask |
| `asks[].secret.env` | array of string | the names to ask the person a value for, each a variable of the source's credential; with `user`, the one variable the source reads of a user's file; with `crew`, variables of the source's credential; with `as`, the names a call as that user mints or uses; on a login ask, the one name the input is asked for; on a harness-key ask, variables of the kind's `login_env` |
| `asks[].secret.user` | string, may be absent | the user whose own address in the source is asked for (`yardr bead ask --secret <source> --for-user <user>`): the value goes to a file of that user's, and is theirs to give or the operator's. Absent on an ask for the source's credential. A client needs nothing new for it: the field, the call and `line` are the same |
| `asks[].secret.crew` | string, may be absent | the crew member whose own credential in the source is asked for, or on a harness-key ask the crew member at whose login screen it is asked; the value is the operator's to give. A source credential goes to a file of that crew member's and takes effect when the crew member next starts; a harness key goes to the operator's key file of the kind, which every session on the operator's login reads, and restarts the sessions of that kind on that login waiting at the login screen when given. Absent on any other secret ask |
| `asks[].secret.as` | string, may be absent | with `login`, the user whose login that is; otherwise the user whose own credential in the source is asked for (`yardr bead ask --secret <source> --as <user>`): the value goes to a file of that user's, and is theirs to give or the operator's. Absent on any other secret ask. A client needs nothing new for it: the field, the call and `line` are the same |
| `asks[].secret.login` | string, may be absent | the waiting login the value goes to (`yardr bead ask --secret-login <login>`): the reference the login's leader printed in its input need, handed the value and kept nowhere; with `as`, the login is that user's own and theirs to give. Absent on any other secret ask. A client needs nothing new for it: the field, the call and `line` are the same |
| `asks[].secret.harness` | string, may be absent | the harness kind whose API key is asked for; absent on any other secret ask |
| `asks[].secret.line` | string | what the card says is asked for, in the yard's words and never the asker's: the names, the source, and where the source's calls go; with `user`, whose address it is and the command that tells them through the source; with `crew`, whose credential it is, that the env_file line is the one written, and when it takes effect; with `as`, whose credential it is and that a call made as them reads it; with `login`, the waiting login the value goes to, and whose it is where `as` names a user; with `harness`, whose API key it is and when it takes effect. Show it as it is |
| `asks[].secret.reach` | array of string, may be absent | what the value reaches once it is given, in short lines under the line: where it lands, which reads use it, and which do not. Absent on a harness-key ask and a waiting login's input, whose line already says where the value goes |
| `asks[].concealed` | bool, may be absent | whether a secret ask's value is drawn hidden: false where the source marks every asked name as no secret, which is shown with a field that echoes; absent (concealed) on any other ask |
| `asks[].given` | array of string, may be absent | the names a secret ask was given values for, or the account names a setup ask was approved with, which reads "gave `<names>`"; absent on any other ask and until it is given |
| `asks[].depot_push` | object, may be absent | the yard's depot-push card for turning one depot's push to its HTTPS origin on or off. Absent on any other ask, and on a device that is not the current operator's; the socket tells the whole card. It has no options and takes no words: `AnswerAsk` refuses a pick and words on it, and it is approved with [`ApproveAsk`](#for-the-operator-alone), by the operator, at the yard or from a device of the operator. Approval carries the change out after the call; it never runs `git push` |
| `asks[].depot_push.depot` | string | the depot whose push is changed |
| `asks[].depot_push.off` | bool, may be absent | true when the card turns push off; absent when it turns push on |
| `asks[].depot_push.does` | array of string | what approving changes and what stands now, in the yard's words |
| `asks[].depot_push.back` | string | the filing that takes the change back |
| `asks[].depot_push.back_by` | string, may be absent | who may file `back`, in words that stand before `can take it back`; absent where that is anyone |
| `asks[].run` | object, may be absent | the command a run ask proposes: one yardr command that is the operator's to give, which the yard runs when the operator approves the ask. Absent on any other ask. Such an ask has no options and takes no words: `AnswerAsk` refuses a pick and words on it, `DeferAsk` and `DeclineAsk` take it as any ask, and it is approved with [`ApproveAsk`](#for-the-operator-alone), by the operator: at the yard (`yardr bead answer <bead> <ask> --approve`, with `--value <name>=<value>` where the card asks for values in the clear), or from a device of the operator. A strong card ([weighty cards](#weighty-cards)) is approved from a device as any weighty card is; the bead page approves it only on a hosted yard, under a fresh sign-in. A command that is a user's own (`subscribe <user> yardr`, `user set <user> tell=<parts>`, `user key <user> <source>`, `user device pair <user> <device>`) is approved at the yard by the one it was asked of, that user or the operator. All of `run` is the yard's, made when the ask was written, and none of it the asker's: show it apart from `question` and `context`, which are the asker's words, and draw those as plain text |
| `asks[].run.argv` | array of string | the command in words, without the leading `yardr`, as the yard parsed it. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, told to a device of the operator alone ([over the network](#over-the-network)): `[]` on any other device's card, and on every device's of a yard with no operator. The socket tells the whole card |
| `asks[].run.command` | string | the command whole, as it is typed in a terminal and as it would run. Never shorten it: a view that cannot show it whole says where the ask can be read instead. On a run ask that sets a setting, adds a source, or applies a line with a depot or mappings named, told to a device of the operator alone ([over the network](#over-the-network)): `""` on any other device's card, and on every device's of a yard with no operator. The socket tells the whole card |
| `asks[].run.does` | array of string | what the command changes and what is there now, in the yard's words, a sentence each, with what it names as the yard knows it |
| `asks[].run.back` | string | the command that takes the change back |
| `asks[].run.back_by` | string, may be absent | who may run `back`, in words that stand before "can take it back": `only the operator` for a source's limits, `<user> or the operator` for a user's subscription and for what they are told of. Absent where that is anyone, which reads "anyone can take it back" |
| `asks[].run.ask` | array of string, may be absent | the names the approval gives values for in the clear, one field on the card each, in this order: a hook add the yard registers itself asks for its register call's asked parameters, and the approval carries them to the call. Absent on any other run ask |
| `asks[].ran` | object, may be absent | the command the yard ran when a run ask was approved, which reads "approved, ran: `<command>`" with `result` under it; the setup a setup ask approved, which reads "approved, being carried out", "approved, ran" or "approved, failed" with the preset and the names given; or the carrying out of a depot-push card, which reads "approved, to be carried out", "approved, ran" or "approved, failed". Absent on any other ask and until it is approved. A depot-push card and its `ran` are absent for devices of nonoperators; the socket tells the whole card |
| `asks[].ran.argv` | array of string | the command that ran, in words: the one the ask proposed; on a setup ask, `setup` with the connector's name. On a run ask that set a setting or added a source, told to a device of the operator alone ([over the network](#over-the-network)): `[]` on any other device's card, and on every device's of a yard with no operator. A depot-push card and its `ran` are absent for devices of nonoperators. The socket tells the whole card |
| `asks[].ran.result` | string | what the command printed, made by the yard: a line for each thing it changed, with a line break between them; on a setup ask or depot-push ask not yet carried out, `approved, to be carried out`, and afterwards what the carrying out printed. Its line `the account <names> is set in <file>` names the file the account is set in, which is the candidate's when the approval took one, and the words of a carrying out that failed can name it too, and the candidate's source: both are told to a device of the operator alone ([over the network](#over-the-network)). A depot-push result is told to a device of the operator alone too; any other device is told `the account <names> is set` for that line and, for a failure, that it failed and no more; so is every device of a yard with no operator. The socket tells the whole result |
| `asks[].ran.pending_reason` | string, may be absent | while an approved member invite or removal is still owed after a signed 429 or 503, why the edge refused its report, in the edge's words. It is cleared when the report lands or the carrying out fails, and is told to a device of the current operator alone; other devices are told none |
| `asks[].setup` | object, may be absent | the setup a setup ask proposes: the connector with the yard's sentences for what approving it does, the account to type beside the preset pick or the candidates to take instead (on an update, the account that already stands), and the presets the ask's options count. Absent on any other ask. `AnswerAsk` refuses a pick and words on it, `DeferAsk` and `DeclineAsk` take it as any ask, and it is approved with [`ApproveSetup`](#for-the-operator-alone), by the operator: at the yard (`yardr bead answer <bead> <ask> <n> --secret`, `--account <source>` where the card lists a candidate, or a bare `<n>` where the card is `given`), or from a device of the operator, but for the account typed down the link from the edge, which a yard that is not hosted refuses ([TLS is yours](#tls-is-yours-and-the-clients-rule)). A strong card ([weighty cards](#weighty-cards)) is approved from a device as any weighty card is; the bead page approves it only on a hosted yard, under a fresh sign-in. All of `setup` is the yard's, made when the ask was written, and none of it the asker's: show it apart from `question` and `context`, which are the asker's words, and draw those as plain text |
| `asks[].setup.pack` | string | the connector to set up, with `kind: source` (one yardr embeds, or one the operator applied from a directory and left as it was), whose `yardr connector show <connector>` prints the presets numbered |
| `asks[].setup.base` | string, may be absent | the selected region base name; absent when calls go to the declarations' own bases |
| `asks[].setup.host_template` | string, may be absent | the address a host of the operator's own fills, with `{host}` where it goes (`https://{host}/api/v1`): the card asks for that host above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `host`. Absent where no source the connector carries declares a `base_template` |
| `asks[].setup.site_template` | string, may be absent | the address a site of the operator's own fills, with `{site}` as one path segment (`https://api.example.com/ex/{site}/wiki`): the card asks for that site above the account, and [`ApproveSetup`](#for-the-operator-alone) takes it as `site`. Absent where no source the connector carries declares a `path_template` |
| `asks[].setup.sign_in` | array of string, may be absent | the sign-in the card offers beside the preset pick, the default first: `yardr`, where the person connects the account at the edge's page the card's words name and the yard then asks the edge for each token, and `gws`, where the gws login on the yard's machine mints each token as the connector's own mint does. [`ApproveSetup`](#for-the-operator-alone) takes the pick as `sign_in`. Absent where the card offers no choice: the yard is connected to no edge, or a source of the connector cannot be minted for through one |
| `asks[].setup.label` | string, may be absent | where the connector was read from, as the card shows it: the build it is embedded in, or the directory the operator applied it from and the commit it was at |
| `asks[].setup.account` | array of string | the names the account is made of: the mint's inputs where the connector's credential is minted, else every credential name. A first setup types every one beside the preset pick; an update says by `given` and `missing` which of them the account file that stands holds. Where the card lists candidates, the answer names one of them instead |
| `asks[].setup.account_file` | string, may be absent | the file a typed value goes to, on the yard's machine; on an update, the account file that stands. Told to a device of the operator alone ([over the network](#over-the-network)): absent on any other device's card, and on every device's of a yard with no operator. The socket tells the whole card |
| `asks[].setup.given` | bool, may be absent | on an update, where the yard already holds the source the connector brings: `true` when its account file already holds every name of `setup.account`, so that a bare preset pick keeps it, typing every name changes it, and a candidate may be taken instead; absent on a first setup, where nothing stands yet, and where the file lacks a name (`setup.missing`) |
| `asks[].setup.missing` | array of string, may be absent | on an update, the names of `setup.account` the account file that stands does not set, where the connector newly needs them (every name where the file is not there): the answer types exactly these, and the names that stand stay, or takes a candidate; absent on a first setup and where the file holds every name |
| `asks[].setup.candidates` | array, may be absent | yard sources whose account the card offers to reuse; absent where none match. Told to a device of the operator alone ([over the network](#over-the-network)): any other device is told the card as one with none, and so is every device of a yard with no operator. The socket tells the whole card |
| `asks[].setup.candidates[].source` | string | the source whose account the card offers |
| `asks[].setup.candidates[].file` | string | the file holding the shared account inputs; told to a device of the operator alone |
| `asks[].setup.candidates[].values` | object | the shared account input names and values the file holds; told to a device of the operator alone |
| `asks[].setup.does` | array of string | what approving changes and what is there now, in the yard's words, a sentence each, with what it names as the yard knows it. The account sentence, which names the file the value goes to and, where the card lists candidates, each by source, values and file, is told to a device of the operator alone: any other device is told the account sentence of a card with none and naming no file |
| `asks[].setup.back` | string | the commands that take the setup back |
| `asks[].setup.back_by` | string, may be absent | who may run `back`, in words that stand before "can take it back". Absent where that is anyone, which reads "anyone can take it back" |
| `asks[].setup.carried` | array | what the connector brings, behind the card's sentences for checking the reading: each source's whole declaration with its command files' bytes, the inventory of the copies it would replace, and the replacement diffs |
| `asks[].setup.presets` | array | the connector's presets with their grants, in the order the ask's options count them |
| `asks[].setup.presets[].name` | string | the preset's name, as the option's label shows it |
| `asks[].setup.presets[].grants` | array | what of each source the preset grants |
| `asks[].setup.presets[].grants[].source` | string | the source the connector declares |
| `asks[].setup.presets[].grants[].calls` | array of string | `read` for every read call, calls by name |
| `asks[].setup.to` | array | who the grants are for |
| `asks[].setup.to[].group` | string, may be absent | the group, and so each session it starts |
| `asks[].setup.to[].crew` | string, may be absent | the crew member |

Read it again on every event whose `bead` is the bead: `noted` and the bead's other events, whose kinds are yardr's own.

### `Arrivals`

The arrivals board: the open beads still travelling, everything but the backlog, up to 15 rows in arrival order, beside the platforms in the order the beads travel. It is what footplate draws: the yard computes the board once so the readers draw without computing. A row is the bead, its title, its platform (stage) and line (depot), the expected arrival as the yard's printed range, and the remark with its tone, and for a held bead who holds it; no via, no badge.

| argument | type | |
|---|---|---|
| `viewer` | string | who reads the board: it holds no row they may not see; left out, the yard itself, which sees every bead |

```
POST /call/Arrivals
{"viewer":"jo"}

{
  "result": {
    "rows": [
      {
        "bead": "yd-train",
        "title": "Release train",
        "platform": "new",
        "line": "yard",
        "expected": "—",
        "remark": "",
        "tone": "none"
      },
      {
        "bead": "yd-greet",
        "title": "The greeting",
        "platform": "new",
        "line": "drafts",
        "expected": "—",
        "remark": "",
        "tone": "none"
      },
      {
        "bead": "yd-links",
        "title": "Move the links",
        "platform": "review",
        "line": "",
        "expected": "—",
        "remark": "",
        "tone": "none"
      },
      {
        "bead": "yd-shed",
        "title": "Paint the shed",
        "platform": "new",
        "line": "",
        "expected": "—",
        "remark": "",
        "tone": "none"
      },
      {
        "bead": "yd-crm",
        "title": "Read the CRM",
        "platform": "new",
        "line": "",
        "expected": "—",
        "remark": "",
        "tone": "none"
      },
      {
        "bead": "yd-gate",
        "title": "Mend the gate",
        "platform": "new",
        "line": "yard",
        "expected": "—",
        "remark": "held by jo",
        "tone": "red",
        "held_by": "jo"
      },
      {
        "bead": "yd-fence",
        "title": "Paint the fence",
        "platform": "new",
        "line": "yard",
        "expected": "—",
        "remark": "held by yardmaster",
        "tone": "red",
        "held_by": "yardmaster"
      },
      {
        "bead": "yd-siding",
        "title": "Clear the siding",
        "platform": "new",
        "line": "",
        "expected": "—",
        "remark": "held by yard",
        "tone": "red",
        "held_by": "yard"
      }
    ],
    "platforms": ["new", "review"]
  }
}
```

| field of the result | type | |
|---|---|---|
| `rows[].bead` | string | the bead's handle |
| `rows[].title` | string | the bead's title |
| `rows[].platform` | string | the stage the bead stands at |
| `rows[].line` | string | the depot the bead is worked in, `""` when it has none |
| `rows[].expected` | string | the expected arrival as the yard prints it: the usual range, one span when both ends agree, `—` where the yard serves none, or the bead is blocked by an open bead |
| `rows[].remark` | string | held (`held by <name>` where the yard knows who holds the bead), stalled, blocked by an open bead, waits for a person, late (`late by 40m`: how far past its usual time, in the yard's span format; plain `late` where the yard cannot tell by how much), in that order; `""` when there is none |
| `rows[].tone` | string | `red` for a hold and a stall, `amber` for a block, a wait and a late mark, `none` with no remark |
| `rows[].held_by` | string, may be absent | who holds a held bead, as the remark names them: the person who held it, the agent of the session or the crew member whose pane held it, `yard` where the yard held it itself, `peer:<name>` where the outcome a linked yard sent back held it. Absent where the bead is not held, and where the yard does not know who held it (a hold from before it kept the holder): the remark is then `held` |
| `platforms` | array of string | the stages the rows stand on, in the order the beads travel: group the rows by this list |

The order is the board's: beads with a running session first, then by the low end of the expected arrival in minutes, then by how long the bead has stood at its stage, oldest first, then by id. A low that reads as no span — `under a minute` among it — sorts with the beads the yard serves no ETA for. The remark is the board's too, but for a hold's holder: held (`held by <name>`, or `held` where the yard does not know who held the bead), stalled (the latest ended session came to no good end), blocked by an open bead, waits for a person, late, in that order. A late bead says by how much where the yard can tell: its time in its stage past the usual, in the yard's span format (`late by 1h 5m`), else `late`.

Platforms lists the stages the rows stand on, in the order the beads travel: each depot's flow stage order, as the yard draws it on its flows page. Where depots' flows order the same stages differently, the depot with the most travelling beads sets the order and the others' extra stages stand where their own flows put them after the last stage they share with it, and a stage no flow has stands last, in row order.

Read it again on every event that carries a bead, and on the events without one that move its inputs: `group_set`, `group_renamed` and `group_removed`, `route_added`, `route_set` and `route_removed`, `flow_set`, `flow_removed`, `flow_pointer_set` and `flow_pointer_cleared`, `depot_updated`, and `setting_changed` whose `key` is `max_sessions` or `operator`. One minute is the ETA's grain: no timed refresh.

### `Flows`

The flows view: the yard's depots as lines, each with its travelling total, its flows, each flow its stages in travel order with the open beads on each and its lamp, each flow its landings of the trailing 24 hours, and its Elsewhere rows; the beads travelling with no line; and the yard-wide travelling total. A device's board holds only beads its user may see and the totals count those beads; the yard itself sees every bead. It is what footplate's timetable draws: the yard computes the view once so the readers draw without computing. Each bead's row is its Arrivals row, with whether it is worked; each stage's lamp is the panel's: none while a bead is worked with no fault of its own, fault where a session waits on a prompt or a bead lacks what its route needs, turn where only a held bead or a person's turn does, none otherwise. A stage whose group is [a siding](groups.md#a-siding) says its `fold`, how many waiting beads fill one; the field is absent on every other stage. A flow's landings are the beads that entered merged in the trailing 24 hours, newest first, at most 30: what landed under its landed station.

| argument | type | |
|---|---|---|
| `viewer` | string | who reads the board: it holds no row they may not see; a device's viewer is its user; left out, the yard itself |

```
POST /call/Flows
{"viewer":"jo"}

{
  "result": {
    "travelling": 8,
    "depots": [
      {
        "name": "drafts",
        "kind": "dir",
        "travelling": 1,
        "flows": [],
        "elsewhere": [
          {
            "bead": "yd-greet",
            "title": "The greeting",
            "expected": "—",
            "remark": "",
            "tone": "none",
            "working": true,
            "worker": "herdr greet-new",
            "group": "builders",
            "kind": "claude",
            "model": "opus",
            "entered_stage_at": "2026-10-08T09:30:00Z"
          }
        ],
        "error": ".yardr/flows/default.flow: flow line 1: want 'stage -\u003e next on outcome | other' or 'stage terminal', got \"this is no flow\""
      },
      {
        "name": "notes",
        "kind": "dir",
        "travelling": 0,
        "flows": [
          {
            "name": "default",
            "type": "",
            "source": "repo (directory)",
            "stages": [
              {
                "stage": "inbox",
                "group": "workers",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "limit": 2,
                "taken": 0,
                "beads": []
              },
              {
                "stage": "done",
                "group": "",
                "human": false,
                "lamp": "none",
                "terminal": true,
                "beads": []
              },
              {
                "stage": "limbo",
                "group": "keepers",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "limit": 1,
                "taken": 0,
                "beads": []
              },
              {
                "stage": "attic",
                "group": "",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "beads": []
              }
            ],
            "landings": []
          }
        ],
        "elsewhere": []
      },
      {
        "name": "yard",
        "kind": "git",
        "travelling": 3,
        "flows": [
          {
            "name": "default",
            "type": "",
            "source": "store",
            "stages": [
              {
                "stage": "new",
                "group": "builders",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "limit": 5,
                "taken": 3,
                "beads": [
                  {
                    "bead": "yd-gate",
                    "title": "Mend the gate",
                    "expected": "—",
                    "remark": "held by jo",
                    "tone": "red",
                    "held_by": "jo",
                    "working": false
                  },
                  {
                    "bead": "yd-train",
                    "title": "Release train",
                    "expected": "—",
                    "remark": "",
                    "tone": "none",
                    "working": true,
                    "worker": "herdr train-new",
                    "group": "builders",
                    "kind": "claude",
                    "model": "opus",
                    "entered_stage_at": "2026-10-08T09:30:00Z"
                  }
                ]
              },
              {
                "stage": "shipped",
                "group": "elders",
                "human": true,
                "lamp": "none",
                "terminal": false,
                "limit": 5,
                "taken": 0,
                "beads": []
              },
              {
                "stage": "merged",
                "group": "",
                "human": false,
                "lamp": "none",
                "terminal": true,
                "beads": []
              }
            ],
            "landings": [
              {
                "bead": "yd-points",
                "title": "Oil the points",
                "landed_at": "2026-10-08T09:30:00Z"
              }
            ]
          }
        ],
        "elsewhere": [
          {
            "bead": "yd-fence",
            "title": "Paint the fence",
            "expected": "—",
            "remark": "held by yardmaster",
            "tone": "red",
            "held_by": "yardmaster",
            "working": false
          }
        ]
      }
    ],
    "unassigned": [
      {
        "bead": "yd-crm",
        "title": "Read the CRM",
        "expected": "—",
        "remark": "",
        "tone": "none",
        "working": false
      },
      {
        "bead": "yd-links",
        "title": "Move the links",
        "expected": "—",
        "remark": "",
        "tone": "none",
        "working": true,
        "worker": "herdr links-new",
        "group": "builders",
        "kind": "claude",
        "model": "opus",
        "entered_stage_at": "2026-10-08T09:30:00Z"
      },
      {
        "bead": "yd-siding",
        "title": "Clear the siding",
        "expected": "—",
        "remark": "held by yard",
        "tone": "red",
        "held_by": "yard",
        "working": false
      },
      {
        "bead": "yd-shed",
        "title": "Paint the shed",
        "expected": "—",
        "remark": "",
        "tone": "none",
        "working": false
      }
    ]
  }
}
```

```
POST /call/Flows
{}

{
  "result": {
    "travelling": 8,
    "depots": [
      {
        "name": "drafts",
        "kind": "dir",
        "travelling": 1,
        "flows": [],
        "elsewhere": [
          {
            "bead": "yd-greet",
            "title": "The greeting",
            "expected": "—",
            "remark": "",
            "tone": "none",
            "working": true,
            "worker": "herdr greet-new",
            "group": "builders",
            "kind": "claude",
            "model": "opus",
            "entered_stage_at": "2026-10-08T09:30:00Z"
          }
        ],
        "error": ".yardr/flows/default.flow: flow line 1: want 'stage -\u003e next on outcome | other' or 'stage terminal', got \"this is no flow\""
      },
      {
        "name": "notes",
        "kind": "dir",
        "travelling": 0,
        "flows": [
          {
            "name": "default",
            "type": "",
            "source": "repo (directory)",
            "stages": [
              {
                "stage": "inbox",
                "group": "workers",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "limit": 2,
                "taken": 0,
                "beads": []
              },
              {
                "stage": "done",
                "group": "",
                "human": false,
                "lamp": "none",
                "terminal": true,
                "beads": []
              },
              {
                "stage": "limbo",
                "group": "keepers",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "limit": 1,
                "taken": 0,
                "beads": []
              },
              {
                "stage": "attic",
                "group": "",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "beads": []
              }
            ],
            "landings": []
          }
        ],
        "elsewhere": []
      },
      {
        "name": "yard",
        "kind": "git",
        "travelling": 3,
        "flows": [
          {
            "name": "default",
            "type": "",
            "source": "store",
            "stages": [
              {
                "stage": "new",
                "group": "builders",
                "human": false,
                "lamp": "none",
                "terminal": false,
                "limit": 5,
                "taken": 3,
                "beads": [
                  {
                    "bead": "yd-gate",
                    "title": "Mend the gate",
                    "expected": "—",
                    "remark": "held by jo",
                    "tone": "red",
                    "held_by": "jo",
                    "working": false
                  },
                  {
                    "bead": "yd-train",
                    "title": "Release train",
                    "expected": "—",
                    "remark": "",
                    "tone": "none",
                    "working": true,
                    "worker": "herdr train-new",
                    "group": "builders",
                    "kind": "claude",
                    "model": "opus",
                    "entered_stage_at": "2026-10-08T09:30:00Z"
                  }
                ]
              },
              {
                "stage": "shipped",
                "group": "elders",
                "human": true,
                "lamp": "none",
                "terminal": false,
                "limit": 5,
                "taken": 0,
                "beads": []
              },
              {
                "stage": "merged",
                "group": "",
                "human": false,
                "lamp": "none",
                "terminal": true,
                "beads": []
              }
            ],
            "landings": [
              {
                "bead": "yd-points",
                "title": "Oil the points",
                "landed_at": "2026-10-08T09:30:00Z"
              }
            ]
          }
        ],
        "elsewhere": [
          {
            "bead": "yd-fence",
            "title": "Paint the fence",
            "expected": "—",
            "remark": "held by yardmaster",
            "tone": "red",
            "held_by": "yardmaster",
            "working": false
          }
        ]
      }
    ],
    "unassigned": [
      {
        "bead": "yd-crm",
        "title": "Read the CRM",
        "expected": "—",
        "remark": "",
        "tone": "none",
        "working": false
      },
      {
        "bead": "yd-links",
        "title": "Move the links",
        "expected": "—",
        "remark": "",
        "tone": "none",
        "working": true,
        "worker": "herdr links-new",
        "group": "builders",
        "kind": "claude",
        "model": "opus",
        "entered_stage_at": "2026-10-08T09:30:00Z"
      },
      {
        "bead": "yd-siding",
        "title": "Clear the siding",
        "expected": "—",
        "remark": "held by yard",
        "tone": "red",
        "held_by": "yard",
        "working": false
      },
      {
        "bead": "yd-shed",
        "title": "Paint the shed",
        "expected": "—",
        "remark": "",
        "tone": "none",
        "working": false
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `travelling` | number | the yard's open beads outside the backlog: the depots' totals plus the unassigned count, complete, not capped |
| `depots[].name` | string | the depot |
| `depots[].kind` | string | `git` or `dir`, as the depot is |
| `depots[].travelling` | number | the depot's open beads outside the backlog |
| `depots[].flows[].name` | string | the flow |
| `depots[].flows[].type` | string | the bead type it governs, `""` for the depot's own |
| `depots[].flows[].source` | string | where the flow comes from, as `yardr flow show` says it: `store`, `repo@<sha>`, `repo (directory)` |
| `depots[].flows[].stages[].stage` | string | the stage |
| `depots[].flows[].stages[].group` | string | the group a bead of the flow's type would be routed to here, `""` when no route matches |
| `depots[].flows[].stages[].human` | bool | the group is a manual one |
| `depots[].flows[].stages[].lamp` | string | `none` while a bead is worked here with no fault of its own, `fault` where a session waits on a prompt or a bead lacks what its route needs, `turn` where only a held bead or a person's turn does, `none` otherwise |
| `depots[].flows[].stages[].terminal` | bool | the stage closes the bead entering it |
| `depots[].flows[].stages[].limit` | number, may be absent | the routed group's seat limit, `0` pausing the group; absent where no route matches |
| `depots[].flows[].stages[].taken` | number, may be absent | how many of the routed group's seats live sessions hold across the whole yard, the same number on every stage routed to the group; absent where no route matches |
| `depots[].flows[].stages[].beads[].bead` | string | the bead's handle |
| `depots[].flows[].stages[].beads[].title` | string | the bead's title |
| `depots[].flows[].stages[].beads[].expected` | string | the expected arrival as the yard prints it: the usual range, one span when both ends agree, `—` where the yard serves none, or the bead is blocked by an open bead |
| `depots[].flows[].stages[].beads[].remark` | string | held (`held by <name>` where the yard knows who holds the bead), stalled, blocked by an open bead, waits for a person, late (`late by 40m`: how far past its usual time, in the yard's span format; plain `late` where the yard cannot tell by how much), in that order; `""` when there is none |
| `depots[].flows[].stages[].beads[].tone` | string | `red` for a hold and a stall, `amber` for a block, a wait and a late mark, `none` with no remark |
| `depots[].flows[].stages[].beads[].held_by` | string, may be absent | who holds a held bead, as the remark names them: the person who held it, the agent of the session or the crew member whose pane held it, `yard` where the yard held it itself, `peer:<name>` where the outcome a linked yard sent back held it. Absent where the bead is not held, and where the yard does not know who held it (a hold from before it kept the holder): the remark is then `held` |
| `depots[].flows[].stages[].beads[].working` | bool | an agent's or a command's session claimed it; a manual group's claim is a person's turn and no work |
| `depots[].flows[].stages[].beads[].worker` | string, may be absent | who works it, as `yardr session list` shows the claiming session: the runner with the agent's name or pid; absent where no session claimed it, and on a manual group's claim |
| `depots[].flows[].stages[].beads[].group` | string, may be absent | the group working it, as the claiming session recorded it at claim; absent wherever no worker can be named, including where no session claimed it and on a manual group's claim |
| `depots[].flows[].stages[].beads[].kind` | string, may be absent | the harness kind the claiming session started with (`claude`, `codex`, ...), as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none (an exec or peer claim, or a session from before kinds were recorded) |
| `depots[].flows[].stages[].beads[].model` | string, may be absent | the model the claiming session started with, as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none |
| `depots[].flows[].stages[].beads[].entered_stage_at` | time, may be absent | when the bead entered its stage, as an RFC 3339 time; absent where no session claimed it, and where the stay has no clock |
| `depots[].flows[].landings[].bead` | string | the landed bead's handle |
| `depots[].flows[].landings[].title` | string | the landed bead's title, as it stands now |
| `depots[].flows[].landings[].landed_at` | time | when the bead entered merged, as an RFC 3339 time |
| `depots[].elsewhere[].bead` | string | the bead's handle |
| `depots[].elsewhere[].title` | string | the bead's title |
| `depots[].elsewhere[].expected` | string | the expected arrival as the yard prints it: the usual range, one span when both ends agree, `—` where the yard serves none, or the bead is blocked by an open bead |
| `depots[].elsewhere[].remark` | string | held (`held by <name>` where the yard knows who holds the bead), stalled, blocked by an open bead, waits for a person, late (`late by 40m`: how far past its usual time, in the yard's span format; plain `late` where the yard cannot tell by how much), in that order; `""` when there is none |
| `depots[].elsewhere[].tone` | string | `red` for a hold and a stall, `amber` for a block, a wait and a late mark, `none` with no remark |
| `depots[].elsewhere[].held_by` | string, may be absent | who holds a held bead, as the remark names them: the person who held it, the agent of the session or the crew member whose pane held it, `yard` where the yard held it itself, `peer:<name>` where the outcome a linked yard sent back held it. Absent where the bead is not held, and where the yard does not know who held it (a hold from before it kept the holder): the remark is then `held` |
| `depots[].elsewhere[].working` | bool | an agent's or a command's session claimed it; a manual group's claim is a person's turn and no work |
| `depots[].elsewhere[].worker` | string, may be absent | who works it, as `yardr session list` shows the claiming session: the runner with the agent's name or pid; absent where no session claimed it, and on a manual group's claim |
| `depots[].elsewhere[].group` | string, may be absent | the group working it, as the claiming session recorded it at claim; absent wherever no worker can be named, including where no session claimed it and on a manual group's claim |
| `depots[].elsewhere[].kind` | string, may be absent | the harness kind the claiming session started with (`claude`, `codex`, ...), as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none (an exec or peer claim, or a session from before kinds were recorded) |
| `depots[].elsewhere[].model` | string, may be absent | the model the claiming session started with, as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none |
| `depots[].elsewhere[].entered_stage_at` | time, may be absent | when the bead entered its stage, as an RFC 3339 time; absent where no session claimed it, and where the stay has no clock |
| `depots[].error` | string, may be absent | why the depot's flows could not be read; its beads are then all in Elsewhere; absent when they read |
| `unassigned[].bead` | string | the bead's handle |
| `unassigned[].title` | string | the bead's title |
| `unassigned[].expected` | string | the expected arrival as the yard prints it: the usual range, one span when both ends agree, `—` where the yard serves none, or the bead is blocked by an open bead |
| `unassigned[].remark` | string | held (`held by <name>` where the yard knows who holds the bead), stalled, blocked by an open bead, waits for a person, late (`late by 40m`: how far past its usual time, in the yard's span format; plain `late` where the yard cannot tell by how much), in that order; `""` when there is none |
| `unassigned[].tone` | string | `red` for a hold and a stall, `amber` for a block, a wait and a late mark, `none` with no remark |
| `unassigned[].held_by` | string, may be absent | who holds a held bead, as the remark names them: the person who held it, the agent of the session or the crew member whose pane held it, `yard` where the yard held it itself, `peer:<name>` where the outcome a linked yard sent back held it. Absent where the bead is not held, and where the yard does not know who held it (a hold from before it kept the holder): the remark is then `held` |
| `unassigned[].working` | bool | an agent's or a command's session claimed it; a manual group's claim is a person's turn and no work |
| `unassigned[].worker` | string, may be absent | who works it, as `yardr session list` shows the claiming session: the runner with the agent's name or pid; absent where no session claimed it, and on a manual group's claim |
| `unassigned[].group` | string, may be absent | the group working it, as the claiming session recorded it at claim; absent wherever no worker can be named, including where no session claimed it and on a manual group's claim |
| `unassigned[].kind` | string, may be absent | the harness kind the claiming session started with (`claude`, `codex`, ...), as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none (an exec or peer claim, or a session from before kinds were recorded) |
| `unassigned[].model` | string, may be absent | the model the claiming session started with, as it recorded it at claim, served unchanged; absent wherever no worker can be named, on a manual group's claim, and where the session recorded none |
| `unassigned[].entered_stage_at` | time, may be absent | when the bead entered its stage, as an RFC 3339 time; absent where no session claimed it, and where the stay has no clock |

What group a client sees for a bead depends on its claim. A bead no session has claimed shows no group of its own. The only group Flows gives for it is the `group` of its stage, the one a route sends a bead of the flow's type to. A bead an agent's or a command's session claimed shows `group` as that session recorded it at claim, next to its `worker`. A bead a manual group claimed shows no group. That claim is a person's turn and no work, so `working` is false and `worker`, `group`, `kind` and `model` are absent. The bead's row names no manual group, though its stage's `group` may be one.

`yardr review` serves a bead by its own manual group, which is the group working it, else the one its routes send it to. Flows does not expose that group where a manual group claimed the bead. A stage's `group` is the route's for a bead of the flow's type, which need not be the bead's own. So a hint drawn for a stage cannot name the group review will serve from Flows alone. [`Waiting`](#waiting) names it for each bead that is a person's to move.

Every depot stands here, travelling or not, and a removed depot's line leaves with it: `DeleteDepot` refuses while open beads remain. The unassigned rows are the open beads outside the backlog with no depot, the newest change first.

Read it again on every event that carries a bead, and on the events without one that move its inputs: `group_set`, `group_renamed` and `group_removed`, `route_added`, `route_set` and `route_removed`, `flow_set`, `flow_removed`, `flow_pointer_set` and `flow_pointer_cleared`, `depot_updated` and `depot_removed`, and `setting_changed` whose `key` is `max_sessions` or `operator`. One minute is the ETA's grain: no timed refresh.

### `AnswerAsk`

Answers an ask: picks an option with words alongside, or answers an ask with no options with words. It is what `yardr bead answer` does with an option or `--words`: words alone on an ask with options are refused, and go as a plain note instead. On a `bead@peer`, a question another yard asked, the answer is queued home for that yard instead of written as a note: only the person the question is for may give it, the link must carry `ask` out, and words alone on an ask with options are refused with the address to mail the asker at. A pick on a mapping ask (an ask of `Bead` with `identity`) that writes a user's identity, a user's pick or someone new's, is a weighty approval: the call is refused unless it says `weighed` ([weighty cards](#weighty-cards)), and the ask stays open. Nobody and you decide write no identity; let in once writes none either, but it answers its ask, delivers what the card held as `outside` and closes the card, so the sender's next message offers a fresh card, and no other answer asks for the word. The call returns no data; its answer is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `option` | number | the picked option's number, as the bead shows it; `0` with words answers an ask with no options |
| `words` | string | what goes with the pick, or the answer; left out, the pick stands alone |
| `actor` | string | who answers: the user's name |
| `weighed` | bool | `true` for a pick that writes a user's identity on a mapping ask, once the person has seen the card's weight and passed the client's gate; left out, `false`, and every other answer takes it so |

```
POST /call/AnswerAsk
{"bead":"yd-links","ask":3,"option":1,"words":"move them tonight","actor":"jo"}

{}
```

### `DeferAsk`

Puts the ask aside: it leaves the person's queue for 24 hours or until the asker's next note on the bead, whichever is first. It is what `yardr bead answer` does with `--later`. A plain ask, and a run, secret, setup or depot-push ask, is put aside by its addressee or an operator and refused for anyone else, naming the addressee. On a `bead@peer` it is 24 hours by this yard's clock and nothing else, and the put-aside travels home as an answer does. It answers nothing; putting it aside is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `actor` | string | who puts it aside: the user's name |

```
POST /call/DeferAsk
{"bead":"yd-links","ask":4,"actor":"jo"}

{}
```

### `DeclineAsk`

Ends the ask with no option picked: the person will not decide it. It is what `yardr bead answer` does with `--decline`, and reads wherever the ask is shown as "`<user>` declined to decide this: `<words>`". A plain ask, and a run, secret, setup or depot-push ask, is declined by its addressee or an operator and refused for anyone else, naming the addressee. On a `bead@peer` the decline travels home as an answer does, and ends the ask in both yards. It answers nothing; declining is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `words` | string | why they will not decide it |
| `actor` | string | who declines: the user's name |

```
POST /call/DeclineAsk
{"bead":"yd-greet","ask":5,"words":"the greeting can wait","actor":"jo"}

{}
```

### `AnswerAskExpected`

`AnswerAsk` guarded by the ask's turn: it picks or answers with words as `AnswerAsk` does, only while the ask is at the turn the client read. A guarded write names the turn the client read (`turn` of the ask in [`UserAsks`](#userasks) or [`Bead`](#bead)), and the yard checks it in the same write as the answer, after it has asked who may answer: when anyone has written on the ask since (a pick, words, a put-aside, a decline or a take-back, from any client), the call is refused with the code `conflict`, writes nothing, moves nothing and tells nobody, and the client reads the ask again before it asks its person again. A retry of a write that landed is refused so too, so a reply lost on the way is never an answer written twice. A caller the yard turns away is never told that anyone wrote: a bead it may not see is `not-found`, and an ask it may not answer is refused in the unguarded call's words, whatever turn it names. The ask's question, options, addressee and, on a card the yard put for a stage, its stage and stay are never rewritten under its seq, so `ask` with `turn` names what the person saw. Every other rule is the unguarded call's, and is refused with its own words and code `error`: what the ask takes, the weight's word, a stage card's own stage. A `bead@peer` is refused: a question another yard asked is answered with the unguarded call. A yard from before the guarded writes answers each as a method it does not have (`no such method`), and the unguarded calls refuse `turn` as an argument they do not have, so a client never falls back to an unguarded write: it says the yard is too old and answers nothing. On a mapping ask (an ask of `Bead` with `identity`) it also names the count of held deliveries the client read: a card that holds another count is refused with the code `conflict` so too, before the pick delivers anything it holds, and the client reads the card again. A pick drawn from an answered ask at its turn replaces the pick, as the person chose having seen it; the examples are a first pick at turn 0 and a changed pick at turn 1. It answers nothing; the answer is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `turn` | number | the ask's `turn` as the client read it; left out, `0`: an ask nobody has written on |
| `option` | number | as `AnswerAsk`'s |
| `words` | string | as `AnswerAsk`'s |
| `actor` | string | who answers: the user's name |
| `weighed` | bool | as `AnswerAsk`'s |
| `held` | number | on a mapping ask, the count of held deliveries the client read (`held` of the ask's `identity`); a card that holds another count is refused with `conflict`, before anything it holds is delivered or dropped. Ignored on any other ask; left out, `0` |

```
POST /call/AnswerAskExpected
{"bead":"yd-greet","ask":70,"turn":0,"option":1,"words":"Monday it is","actor":"jo"}

{}
```

```
POST /call/AnswerAskExpected
{"bead":"yd-greet","ask":70,"turn":1,"option":2,"actor":"jo"}

{}
```

### `DeferAskExpected`

`DeferAsk` guarded by the ask's turn: it puts the ask aside as `DeferAsk` does, only while the ask is at the turn the client read. A guarded write names the turn the client read (`turn` of the ask in [`UserAsks`](#userasks) or [`Bead`](#bead)), and the yard checks it in the same write as the answer, after it has asked who may answer: when anyone has written on the ask since (a pick, words, a put-aside, a decline or a take-back, from any client), the call is refused with the code `conflict`, writes nothing, moves nothing and tells nobody, and the client reads the ask again before it asks its person again. A retry of a write that landed is refused so too, so a reply lost on the way is never an answer written twice. A caller the yard turns away is never told that anyone wrote: a bead it may not see is `not-found`, and an ask it may not answer is refused in the unguarded call's words, whatever turn it names. The ask's question, options, addressee and, on a card the yard put for a stage, its stage and stay are never rewritten under its seq, so `ask` with `turn` names what the person saw. Every other rule is the unguarded call's, and is refused with its own words and code `error`: what the ask takes, the weight's word, a stage card's own stage. A `bead@peer` is refused: a question another yard asked is answered with the unguarded call. A yard from before the guarded writes answers each as a method it does not have (`no such method`), and the unguarded calls refuse `turn` as an argument they do not have, so a client never falls back to an unguarded write: it says the yard is too old and answers nothing. It answers nothing; putting it aside is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `turn` | number | the ask's `turn` as the client read it; left out, `0`: an ask nobody has written on |
| `actor` | string | who puts it aside: the user's name |

```
POST /call/DeferAskExpected
{"bead":"yd-greet","ask":71,"turn":0,"actor":"jo"}

{}
```

### `DeclineAskExpected`

`DeclineAsk` guarded by the ask's turn: it declines the ask as `DeclineAsk` does, only while the ask is at the turn the client read. A guarded write names the turn the client read (`turn` of the ask in [`UserAsks`](#userasks) or [`Bead`](#bead)), and the yard checks it in the same write as the answer, after it has asked who may answer: when anyone has written on the ask since (a pick, words, a put-aside, a decline or a take-back, from any client), the call is refused with the code `conflict`, writes nothing, moves nothing and tells nobody, and the client reads the ask again before it asks its person again. A retry of a write that landed is refused so too, so a reply lost on the way is never an answer written twice. A caller the yard turns away is never told that anyone wrote: a bead it may not see is `not-found`, and an ask it may not answer is refused in the unguarded call's words, whatever turn it names. The ask's question, options, addressee and, on a card the yard put for a stage, its stage and stay are never rewritten under its seq, so `ask` with `turn` names what the person saw. Every other rule is the unguarded call's, and is refused with its own words and code `error`: what the ask takes, the weight's word, a stage card's own stage. A `bead@peer` is refused: a question another yard asked is answered with the unguarded call. A yard from before the guarded writes answers each as a method it does not have (`no such method`), and the unguarded calls refuse `turn` as an argument they do not have, so a client never falls back to an unguarded write: it says the yard is too old and answers nothing. On a mapping ask (an ask of `Bead` with `identity`) it also names the count of held deliveries the client read: a card that holds another count is refused with the code `conflict` so too, before the decline drops anything it holds, and the client reads the card again. It answers nothing; declining is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `turn` | number | the ask's `turn` as the client read it; left out, `0`: an ask nobody has written on |
| `words` | string | why they will not decide it |
| `actor` | string | who declines: the user's name |
| `held` | number | on a mapping ask, the count of held deliveries the client read (`held` of the ask's `identity`); a card that holds another count is refused with `conflict`, before anything it holds is dropped. Ignored on any other ask; left out, `0` |

```
POST /call/DeclineAskExpected
{"bead":"yd-greet","ask":72,"turn":0,"words":"the desk is taken","actor":"jo"}

{}
```

### `TakeBackAsk`

Takes an open ask back: its asker asks it no more, and says why. It is what `yardr bead ask --take-back` does. The ask leaves the person's open decisions and stands among the decided as `taken back`, with `by` and the reason as `words`: "taken back by `<by>`: `<words>`", never an answer of the person. It is the asker's to do and the operator's, and a crew member addressed by a stage ask takes that ask back to pass it up to the stage's people ([flows.md](flows.md#the-ask-template--ask)); it is refused for anyone else; refused too on an ask that is answered, declined or taken back already, and on a `bead@peer`, which is taken back in the yard that asked. An ask put aside is taken back as an open one is. `AnswerAsk`, `DeferAsk`, `DeclineAsk` and `GiveSecret` refuse it afterwards, naming who took it back and why. Where the ask also stands in a linked yard it leaves the decisions there as well, with `it was taken back in <peer>'s yard`. It answers nothing; taking it back is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `reason` | string | why it is asked no more, in a line: the person reads it where the question stood |
| `actor` | string | who takes it back: the asker's name, the operator's, or the crew member a stage ask addresses passing it up |

```
POST /call/TakeBackAsk
{"bead":"yd-greet","ask":22,"reason":"the design settles the greeting","actor":"jo"}

{}
```

### `AddNote`

Puts a plain note on the bead, as `yardr bead note` does. Words about a question with no option chosen go here, and leave the ask open. On a `bead@peer`, a question another yard asked, it is refused: notes stay local, and words for the asker go as mail to `asker@peer`. With `files` the note carries files, as one written with `yardr bead note --file` does. A note with no words, empty or only white space, is refused, with files or without. It answers nothing; the note is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `text` | string | the note; it may not be empty or only white space |
| `actor` | string | who writes it: the user's name |
| `files` | array of object | the files the note carries, at most 64: each `{hash, name}`, the hash as `PutBlob` answered it with the file's base name. Left out, the note carries none. One the yard does not hold, or a name no letter may carry, refuses the note |

```
POST /call/AddNote
{"bead":"yd-greet","text":"the newcomer arrives Monday","actor":"jo"}

{}
```

```
POST /call/AddNote
{"bead":"yd-greet","text":"the newcomer arrives Monday, in this doorway","actor":"jo","files":[{"hash":"497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581","name":"doorway.png"}]}

{}
```

### `DeliveryFiles`

The files a kept hook delivery carried, as the yard fetched them: a photo, a document, a voice note a chat service's message names. The source names them by its own refs and the yard fetches the bytes after it has kept and answered the delivery, so a client that reads this at the delivery's notification may read none: it reads again on the delivery's [`hook_files`](#a-hook-deliverys-files-arrived-hook_files) event. A file the yard holds is read with `GET /blobs/<hash>`; one it did not take (over `blob_max_bytes`, or its fetch failed) has `not_taken`, the reason, and no bytes to ask for. A delivery whose files were not fetched (none carried, a source with no credential set, a fetch the server's restart cut short, which is not tried again) answers `null`, a list with nothing in it, and so does a `seq` that is no delivery's or whose delivery has left the log. The files are the yard's, not one user's: a device of any user reads them, as it is sent the delivery.

| argument | type | |
|---|---|---|
| `seq` | number | the delivery's: the `seq` of its `hook` event, which is the `seq` of its notification where `kind` is `hook` |

```
POST /call/DeliveryFiles
{"seq":149}

{
  "result": [
    {
      "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
      "type": "image/png",
      "bytes": 70
    },
    {
      "hash": "",
      "type": "",
      "bytes": 1048576,
      "name": "shed-plans.pdf",
      "not_taken": "document of 1048576 bytes, over the yard's limit of 8192"
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].hash` | string | the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes. `""` on a file not taken |
| `[].type` | string | what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page. `""` on a file not taken |
| `[].bytes` | number | how many bytes it is; on a file not taken, the size the source gave, `0` where it gave none |
| `[].name` | string, may be absent | the file's base name as the source gave it; absent where it gave none, as for a photo |
| `[].not_taken` | string, may be absent | why the yard did not take the file, in its words; absent on a file the yard holds |

The list is in the order the source named the files. A file is recorded once the fetch of all the delivery's files has ended, so the list is whole when it is there at all.

### `RegisterChannelKey`

Registers the calling device's channel public key in place: the one call a device paired before the yard had a channel makes, with the token it holds, to seal its calls from then on ([in place](#a-channel-key-registered-in-place)). The yard pins the key on the device's record, recorded as pinned in place, and answers its own channel public key signed by its identity. It registers only the device whose token makes it; no argument names a device. It is served on the listener alone, and down the link from the edge plain: the socket, which holds no device token, answers it as a method the yard does not have. It answers no voucher: the device asks for one afterwards, sealed ([`POST /user/push/voucher`](#a-registration-voucher)). A device that registered its key in place but never had the answer sends the same key again, and the yard answers it with its keys as they stand. The record does not change and nothing is pinned twice, so the repeat grants nothing new. Refused, with the record unchanged: a device that pins a key already, whether a pairing or an earlier registration pinned it, unless the call repeats that registration (`conflict`). These are no repeat: another key, the same key of a device a pairing pinned, and a call that came sealed, which is from such a device and is refused whatever key it sends. Also refused: a key another device pins (`conflict`); a key that is no base64url of 32 bytes; and by a yard that cannot read or make its channel key, or read its identity key to sign it with, which says which.

| argument | type | |
|---|---|---|
| `channel_key` | string | the device's X25519 channel public key: the base64url, unpadded, of its 32 bytes |

```
POST /call/RegisterChannelKey
{"channel_key":"QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVpbXF1eX2A"}

{
  "result": {
    "user": "jo",
    "device": "phone",
    "channel_key": "WGmv9FBUlzLLqu1eXfmzCm2jHLDldCutWtShp2jxpns",
    "channel_signature": "G73tntG0tPBprsEbe4d73zTWHXpfsyNiv4Iw_IhtRItUJEdbJZjUvjyl-6sbCZsI0EI5tYHKnDxO6CsWkzh8DA",
    "yard_key": "ebVWLo_mVPlAeLES6KmLp5AfhTrmlb7X4OORC60ElmQ"
  }
}
```

| field of the result | type | |
|---|---|---|
| `user` | string | the device's user |
| `device` | string | the device's name |
| `channel_key` | string | the yard's channel public key, base64url: the key the device handshakes to from then on |
| `channel_signature` | string | the yard identity's ed25519 signature over `yardr channel key v1`, a line break, and `channel_key`, base64url |
| `yard_key` | string | the yard identity's public key, base64url, which `channel_signature` verifies against |

The device list says `sealed (in place)` of the device from then on, against `sealed (paired)` for one that pinned its key at a pairing: an edge active at this one call could put its own key in place of the device's, or of the yard's, and so hold the device's channel until it is re-paired by QR. Re-pairing lifts the label, and is never required.

### `DevicePairCloseSelf`

Ends the open pairing of the user it names, as that user ends it from their own yard screen: nothing is added, and the code is good for nothing then. Another user's pairing, and none, are both no pairing to them, with the error `not-found`. On the socket its Operator class refuses agent and crew panes; on the listener it is served to any device, with its user held to the device's own (asUser), so a device ends its own user's pairing and no other.

| argument | type | |
|---|---|---|
| `user` | string | the user whose pairing ends: the caller's own |

```
POST /call/DevicePairCloseSelf
{"user":"jo"}

{
  "result": {
    "user": "jo",
    "device": "phone2",
    "state": "ended",
    "expires": "2026-10-08T09:30:00Z"
  }
}
```

| field of the result | type | |
|---|---|---|
| `user` | string | the user the pairing was for |
| `device` | string | the device's name |
| `state` | string | `ended` |
| `expires` | time | when the code would have run out |

### `OwnBeads`

The user's own work alone: the open beads whose originator is them, whole, and the beads of theirs that finished inside the window `since` opens, with no read cursor and no last-view state kept anywhere. Each call is answered from the window it is given, so a longer look names an earlier time. It is the person's slice of the boards: what is under way, just filed, finished inside the window, and stuck, theirs alone.

| argument | type | |
|---|---|---|
| `user` | string | whose work: the user's name |
| `since` | time | how far back finished work is shown, as 2026-11-01T09:00:00Z; left out, the last 24 hours. Open work is listed whole whatever it says |
| `actor` | string | who reads: the user's name, or the operator's for any user's |

```
POST /call/OwnBeads
{"user":"jo","actor":"jo"}

{
  "result": [
    {
      "id": "yd-shed",
      "title": "Paint the shed",
      "type": "task",
      "stage": "new",
      "status": "open",
      "labels": [],
      "blocked_by": "yd-train",
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-train",
      "title": "Release train",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "yard",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-links",
      "title": "Move the links",
      "type": "task",
      "stage": "review",
      "status": "open",
      "labels": ["topic:linear-out"],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-greet",
      "title": "The greeting",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "drafts",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-crm",
      "title": "Read the CRM",
      "type": "task",
      "stage": "new",
      "status": "open",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-sweep",
      "title": "Sweep the platform",
      "type": "task",
      "stage": "new",
      "status": "closed",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "close_reason": "done"
    },
    {
      "id": "yd-hedge",
      "title": "Trim the hedge",
      "type": "task",
      "stage": "abandoned",
      "status": "closed",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "close_reason": "abandoned"
    },
    {
      "id": "yd-gate",
      "title": "Mend the gate",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "yard",
      "labels": [],
      "hold": true,
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-fence",
      "title": "Paint the fence",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "yard",
      "labels": [],
      "hold": true,
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-siding",
      "title": "Clear the siding",
      "type": "task",
      "stage": "new",
      "status": "open",
      "labels": [],
      "hold": true,
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-points",
      "title": "Oil the points",
      "type": "task",
      "stage": "merged",
      "status": "closed",
      "depot": "yard",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "close_reason": "merged"
    },
    {
      "id": "yd-notes",
      "title": "Publish the release notes",
      "type": "task",
      "stage": "published",
      "status": "closed",
      "depot": "yard",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "close_reason": "published"
    },
    {
      "id": "yd-letin",
      "title": "A message reached talk from U111 in channel C1. Who is this?",
      "type": "question",
      "stage": "new",
      "status": "closed",
      "labels": [],
      "created_by": "yard",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "close_reason": "let in once by jo"
    }
  ]
}
```

```
POST /call/OwnBeads
{"user":"jo","since":"2999-01-01T00:00:00Z","actor":"jo"}

{
  "result": [
    {
      "id": "yd-shed",
      "title": "Paint the shed",
      "type": "task",
      "stage": "new",
      "status": "open",
      "labels": [],
      "blocked_by": "yd-train",
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-train",
      "title": "Release train",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "yard",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-links",
      "title": "Move the links",
      "type": "task",
      "stage": "review",
      "status": "open",
      "labels": ["topic:linear-out"],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-greet",
      "title": "The greeting",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "drafts",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-crm",
      "title": "Read the CRM",
      "type": "task",
      "stage": "new",
      "status": "open",
      "labels": [],
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-gate",
      "title": "Mend the gate",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "yard",
      "labels": [],
      "hold": true,
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-fence",
      "title": "Paint the fence",
      "type": "task",
      "stage": "new",
      "status": "open",
      "depot": "yard",
      "labels": [],
      "hold": true,
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    },
    {
      "id": "yd-siding",
      "title": "Clear the siding",
      "type": "task",
      "stage": "new",
      "status": "open",
      "labels": [],
      "hold": true,
      "created_by": "yardmaster",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z"
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].id` | string | the bead's handle |
| `[].title` | string | the bead's title |
| `[].type` | string | the bead's type |
| `[].stage` | string | the bead's stage |
| `[].status` | string | the bead's status: `open` or `closed` |
| `[].blocked_by` | string, may be absent | the first open bead holding it, by handle; absent where none holds it, and where the holder is one the reader may not see |
| `[].depot` | string, may be absent | the project the bead is worked in; absent on one with none |
| `[].labels` | array of string | the bead's labels |
| `[].hold` | bool, may be absent | `true` where the bead is on hold; absent otherwise |
| `[].created_by` | string | who filed it |
| `[].created_at` | time | when it was filed |
| `[].updated_at` | time | when it last changed |
| `[].closed_at` | time, may be absent | when it finished; absent on open work |
| `[].close_reason` | string, may be absent | why it was closed, as written; absent where none was given, and on open work |

The window bounds finished work alone: open work is listed whole, whatever `since` says, so a `since` past every close lists the open work alone, as the second example does. A bead without an originator reads as the operator's, as it does everywhere else; journals and memories are no work and are left out, as a listing leaves them.

Over the network `user` and `actor` are the device's user: left out they are filled in, and one naming anyone else is refused with no call made; on the socket `actor` is the caller's word, as for [`UserAsks`](#userasks), and only the user reads their list, and an operator any user's. Either way what the reader may not see is left out, as if it were not there. Each row names the first open bead holding it in `blocked_by`, absent where none holds it; a holder the reader may not see is left out with the row reading unblocked. Read it again on every event that carries a bead of theirs.

### `FileBead`

Files one piece of work for the caller alone, as a task with no stage named, so it starts where its depot's flow starts, exactly as a bead filed by any client does: there is no filing rule of its own. The project is matched against the yard's depot names: the yard's one depot where it has one and no project is given, the depot an equal name (in any case) picks, else the depot a partial name picks where it picks exactly one. Where the project is missing on a yard with several depots, names none, or names several, and where the yard has no depot at all, nothing is filed and the refusal lists the person's projects by name, so they can name one in the next call.

| argument | type | |
|---|---|---|
| `title` | string | the request's title: one line naming the thing wanted; it may not be empty or only white space |
| `body` | string | the request's details: what done looks like, and anything it is not; left out, none |
| `project` | string | which of the person's projects it belongs to, in their words; left out where they have one project |
| `actor` | string | who files: the user's name, whose work it becomes |

```
POST /call/FileBead
{"title":"Water the allotment","project":"yard","actor":"jo"}

{
  "result": {
    "id": "yd-allotment",
    "title": "Water the allotment",
    "type": "task",
    "stage": "new",
    "status": "open",
    "priority": 2,
    "depot": "yard",
    "labels": [],
    "created_at": "2026-10-08T09:30:00Z",
    "updated_at": "2026-10-08T09:30:00Z",
    "created_by": "jo",
    "originator": "jo"
  }
}
```

```
POST /call/FileBead
{"title":"Mend the noticeboard","body":"The latch sticks when it rains.","project":"yard","actor":"jo"}

{
  "result": {
    "id": "yd-noticeboard",
    "title": "Mend the noticeboard",
    "body": "The latch sticks when it rains.",
    "type": "task",
    "stage": "new",
    "status": "open",
    "priority": 2,
    "depot": "yard",
    "labels": [],
    "created_at": "2026-10-08T09:30:00Z",
    "updated_at": "2026-10-08T09:30:00Z",
    "created_by": "jo",
    "originator": "jo"
  }
}
```

| field of the result | type | |
|---|---|---|
| `id` | string | the filed bead's handle |
| `title` | string | the filed bead's title |
| `body` | string, may be absent | the filed bead's body; absent where none was given |
| `type` | string | `task` |
| `stage` | string | the stage it starts at: its depot flow's first |
| `status` | string | `open` |
| `priority` | number | the priority of a bead made without one |
| `depot` | string | the project it was filed in |
| `labels` | array of string | none: a filing carries no labels |
| `originator` | string | who it is for: who filed it |
| `created_by` | string | who filed it |
| `created_at` | time | when it was filed |
| `updated_at` | time | when it last changed |

The bead is filed for the actor through the same path every filing takes: from a bead agent's pane it is refused, since a pane files for its own bead's originator alone, and the members gate holds. Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing filed; on the socket it is the caller's word, as for [`AddNote`](#addnote). The filing is then a `created` event in the stream: read [`OwnBeads`](#ownbeads) again on it.

### `RewordBead`

Replaces the title, the body or both of a request the caller filed themselves with the words given, and nothing else about it changes. A blank title or body is one not given, so a client that sends `""` for what it leaves out cannot wipe a body; both blank, and a title of more than one line, are refused, and a long title is cut as filing cuts it. It reaches a request the caller filed and no other, told as [`WithdrawBead`](#withdrawbead) tells one it does not reach, and it is refused while any session holds the request: a builder at work would be judged against words it never read.

| argument | type | |
|---|---|---|
| `bead` | string | the request: the work name of an earlier answer |
| `title` | string | the new title; left out or blank, the title stands. A title of more than one line is refused, and a long one is cut as filing cuts it |
| `body` | string | the new details; left out or blank, the details stand |
| `actor` | string | who rewords: the user's name, whose filing it is |

```
POST /call/RewordBead
{"bead":"yd-bench","title":"Mend the bench","actor":"jo"}

{
  "result": {
    "bead": {
      "id": "yd-bench",
      "title": "Mend the bench",
      "body": "The slats are loose.",
      "type": "task",
      "stage": "new",
      "status": "open",
      "priority": 2,
      "depot": "yard",
      "labels": [],
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "created_by": "jo",
      "originator": "jo"
    },
    "changed": true
  }
}
```

```
POST /call/RewordBead
{"bead":"yd-bench","body":"The slats are loose.","actor":"jo"}

{
  "result": {
    "bead": {
      "id": "yd-bench",
      "title": "Mend the bench",
      "body": "The slats are loose.",
      "type": "task",
      "stage": "new",
      "status": "open",
      "priority": 2,
      "depot": "yard",
      "labels": [],
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "created_by": "jo",
      "originator": "jo"
    }
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | object | the bead after the write |
| `bead.id` | string | the reworded work's handle |
| `bead.title` | string | the bead's title after the write |
| `bead.body` | string | the bead's body after the write |
| `bead.type` | string | `task` |
| `bead.stage` | string | the bead's stage: a reword moves no stage |
| `bead.status` | string | `open` |
| `bead.priority` | number | the bead's priority |
| `bead.depot` | string | the project it was filed in |
| `bead.labels` | array of string | the bead's labels |
| `bead.originator` | string | who it is for: who filed it |
| `bead.created_by` | string | who filed it |
| `bead.created_at` | time | when it was filed |
| `bead.updated_at` | time | when it last changed |
| `changed` | bool, may be absent | whether the write changed the title or the body; absent where it changed neither, and then nothing was written and no event was logged |

Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing changed; on the socket it is the caller's word, as for [`AddNote`](#addnote). A reword that changed the words is then an `updated` event in the stream: read [`Bead`](#bead) again on it. A reword the bead already says answers the bead with no `changed`: the second request above is one.

### `WithdrawBead`

Closes a request the caller filed themselves, with their reason as the close reason, as `yardr bead close` would close it: the same close, the same history, ending the session it closes under. It is allowed in any open stage, under a live session too; a request that is landing is the exception, refused in words that send the person to the yardmaster. A request the caller did not file, a name that matches nothing and a prefix that matches several are refused in one blind sentence, and a request finished or withdrawn already is refused too, so a second close cannot write over the reason it was closed with.

| argument | type | |
|---|---|---|
| `bead` | string | the request: the work name of an earlier answer |
| `reason` | string | why it is withdrawn, in the person's words; it may not be empty or only white space |
| `actor` | string | who withdraws: the user's name, whose filing it is |

```
POST /call/WithdrawBead
{"bead":"yd-plaque","reason":"the figures are in already","actor":"jo"}

{
  "result": {
    "bead": {
      "id": "yd-plaque",
      "title": "Polish the plaque",
      "body": "The old figures, framed.",
      "type": "task",
      "stage": "new",
      "status": "closed",
      "priority": 2,
      "depot": "yard",
      "labels": [],
      "close_reason": "the figures are in already",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "created_by": "jo",
      "originator": "jo"
    }
  }
}
```

```
POST /call/WithdrawBead
{"bead":"yd-lantern","reason":"not needed any more","actor":"jo"}

{
  "result": {
    "bead": {
      "id": "yd-lantern",
      "title": "Light the lantern",
      "type": "task",
      "stage": "new",
      "status": "closed",
      "priority": 2,
      "depot": "yard",
      "labels": [],
      "close_reason": "not needed any more",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "created_by": "jo",
      "originator": "jo"
    },
    "stopped": true
  }
}
```

```
POST /call/WithdrawBead
{"bead":"yd-bench","reason":"the bench is mended","actor":"jo"}

{
  "result": {
    "bead": {
      "id": "yd-bench",
      "title": "Mend the bench",
      "body": "The slats are loose.",
      "type": "task",
      "stage": "new",
      "status": "closed",
      "priority": 2,
      "depot": "yard",
      "labels": [],
      "close_reason": "the bench is mended",
      "created_at": "2026-10-08T09:30:00Z",
      "updated_at": "2026-10-08T09:30:00Z",
      "closed_at": "2026-10-08T09:30:00Z",
      "created_by": "jo",
      "originator": "jo"
    }
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | object | the closed bead |
| `bead.id` | string | the withdrawn work's handle |
| `bead.title` | string | the withdrawn work's title |
| `bead.body` | string, may be absent | the withdrawn work's body; absent where it had none |
| `bead.type` | string | `task` |
| `bead.stage` | string | the open stage it was withdrawn from |
| `bead.status` | string | `closed` |
| `bead.priority` | number | the bead's priority |
| `bead.depot` | string | the project it was filed in |
| `bead.labels` | array of string | the bead's labels |
| `bead.originator` | string | who it is for: who filed it |
| `bead.created_by` | string | who filed it |
| `bead.created_at` | time | when it was filed |
| `bead.updated_at` | time | when it last changed |
| `bead.closed_at` | time | when it was withdrawn |
| `bead.close_reason` | string | why: the reason given |
| `stopped` | bool, may be absent | whether the close stopped a session that held the request; absent where none held it |

Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing closed; on the socket it is the caller's word, as for [`AddNote`](#addnote). The close is then a `closed` event in the stream: read [`Bead`](#bead) again on it.

### `ReplyMail`

Answers one message of the caller's own mail, by its number, as mail to whoever wrote it, so the answer stands as a reply to it. The recipient is read from the letter itself: a number that is no mail of theirs — missing, what is not mail, and another's — is refused in one blind sentence that tells nothing of what the number is. Mail from another yard, from a session doing their work, and from a yard no longer linked are refused as `yardr reply` refuses them.

| argument | type | |
|---|---|---|
| `mail` | number | the message's number, as `UserInbox` lists it |
| `message` | string | the answer, in the person's words; it may not be empty or only white space |
| `actor` | string | who answers: the user's name, whose mail it is |

```
POST /call/ReplyMail
{"mail":14,"message":"Land it.","actor":"jo"}

{
  "result": {
    "to": "yardmaster",
    "reply_to": 14
  }
}
```

| field of the result | type | |
|---|---|---|
| `to` | string | who the reply went to: whoever wrote the letter |
| `reply_to` | number | the number answered |

Over the network `actor` is the device's user: left out it is filled in, and one naming anyone else is refused with no call made and nothing sent; on the socket it is the caller's word, as for [`AddNote`](#addnote). The reply is then a `mail` event in the stream: read [`Conversation`](#conversation) again on it.

### `MailExchange`

One letter of the user's mail with the exchange it belongs to, oldest first: the letters it answers and the answers it drew, both directions, the user's own sent replies among them. A number that is no mail of theirs — missing, what is not mail, and another's — is refused in one blind sentence that tells nothing of what the number is, as [`ReplyMail`](#replymail) refuses it. Only the user reads their exchange, and an operator any user's.

| argument | type | |
|---|---|---|
| `user` | string | the user, whose mail it is |
| `seq` | number | the letter's number, as `UserInbox` lists it |
| `actor` | string | who reads: the user's name, or an operator's; left out, the user |

```
POST /call/MailExchange
{"user":"jo","seq":14,"actor":"jo"}

{
  "result": {
    "letters": [
      {
        "seq": 14,
        "at": "2026-10-08T09:30:00Z",
        "from": "yardmaster",
        "to": "jo",
        "text": "The shed is painted. Shall I land it?",
        "read": true,
        "reactions": [
          {
            "from": "jo",
            "emoji": "🎉"
          }
        ],
        "files": [
          {
            "hash": "497790947d4666760ce38f3c00e852c71fdb66cae849bae8e9ede352719e1581",
            "type": "image/png",
            "bytes": 70,
            "name": "shed.png"
          }
        ]
      },
      {
        "seq": 246,
        "at": "2026-10-08T09:30:00Z",
        "from": "jo",
        "to": "yardmaster",
        "text": "Land it.",
        "read": false,
        "answered": 14
      }
    ],
    "truncated": false
  }
}
```

| field of the result | type | |
|---|---|---|
| `letters[].seq` | number | the seq of the mail's event: what an acknowledgement goes through, and what `after` is compared with |
| `letters[].at` | time | when it was sent |
| `letters[].from` | string | the sender: a crew member, a user, or `<name>@<peer>` |
| `letters[].to` | string | the receiver, as `from` |
| `letters[].text` | string | the mail |
| `letters[].read` | bool | whether its receiver acknowledged it |
| `letters[].reactions` | array, may be absent | the parties' emoji on the mail, by who put them, as [`React`](#react) put them; absent on mail without any |
| `letters[].reactions[].from` | string | who put it: the sender or the receiver |
| `letters[].reactions[].emoji` | string | which of 👍 👎 ❤️ 🎉 👀 ✅ it is |
| `letters[].files` | array, may be absent | the files the mail carries, each an image, a page or a file, in the order it was sent with them; absent on mail without any |
| `letters[].files[].hash` | string | the file's name: the SHA-256 of its bytes, in hex. `GET /blobs/<hash>` answers the bytes |
| `letters[].files[].type` | string | what the bytes say: `image/png` or `image/jpeg` for an image, `text/html; charset=utf-8` for a page |
| `letters[].files[].name` | string, may be absent | the file's base name as the sender gave it; absent on a paste and on a letter from before names |
| `letters[].files[].bytes` | number | how many bytes it is |
| `letters[].answered` | number, may be absent | the number of the letter this answers; absent on one that answers none |
| `truncated` | bool | `true` when an ancestor was pruned from the log, so earlier mail of the thread is no longer in the yard |

Over the network `user` and `actor` are the device's user: left out they are filled in, and one naming anyone else is refused with no call made; on the socket `actor` is the caller's word, as for [`UserInbox`](#userinbox). A letter from a name a linked yard trusts as the user, or one written through a device, carries `as` and `via`, and `on` where its client said what its window showed, as a letter of [`Conversation`](#conversation) does.

### `ActCard`

Makes one action a card of [`Cards`](#cards) offers, through the write of this page it stands for: `pick` and `words` are [`AnswerAskExpected`](#answeraskexpected), `defer` [`DeferAskExpected`](#deferaskexpected), `decline` [`DeclineAskExpected`](#declineaskexpected), `take_back` [`TakeBackAsk`](#takebackask), `approve` `ApproveAsk`, `approve_setup` `ApproveSetup`, `give_secret` `GiveSecret`, `move` [`MoveBead`](#movebead), and `approve_preview` and `refuse_preview` the preview's approval and refusal. The card is read again first: a `turn`, `held` or `revision` that is not the card's now is refused with the code `conflict` and writes nothing, and an action the card does not offer the caller is refused. The write keeps every rule of its own, and the guarded answers, take-back, moves and preview decisions check their guard again inside their write, so two decisions from one read make one and the other is a `conflict`. On the socket the call is held to the class of the write it stands for, so a bead's agent takes its own ask back and makes no other; over the network it makes the writes of the calls above alone, as the device's user.

| argument | type | |
|---|---|---|
| `req` | object | the action: `id` and `action`; `turn` on an ask, with `held` on a mapping card's `pick` and `decline`, and `revision` on a move or a preview, as the card was read; then what the write takes: `option` (`pick`, `approve_setup`), `words` (`words`, and a `decline`'s and a `take_back`'s reason), `values` (`approve`, `approve_setup`, `give_secret`), `account`, `host` and `site` (`approve_setup`), `outcome`, `to` and `note` (`move`), and `weighed` (`pick`, `words`, `approve`, `approve_setup`, `give_secret`). A field the action does not take is refused, a zero one too; a field no action has is refused without being named |
| `actor` | string | who acts |

```
POST /call/ActCard
{"req":{"id":"ask:yd-greet:73","action":"pick","turn":0,"option":1},"actor":"jo"}

{
  "result": {
    "id": "ask:yd-greet:73",
    "action": "pick",
    "state": "answered",
    "turn": 1
  }
}
```

| field of the result | type | |
|---|---|---|
| `id` | string | the card |
| `action` | string | the action made |
| `state` | string | the card's state read after the write; `answered` for a card that stands no more, a moved bead's |
| `turn` | number | the card's turn read after the write |

The write's own answer rides beside, where it has one: `approved` (`ApproveAsk`'s), `setup` (`ApproveSetup`'s), `keyed` (`GiveSecret`'s), `moved` ([`MoveBead`](#movebead)'s) and `preview`, the preview's row. The `approve_setup` action uses the card's default sign-in where it offers a choice. Use [`ApproveSetup`](#for-the-operator-alone) to choose a sign-in explicitly. A retry is safe: the request names the guard its card was read at, the ask's `turn`, the parked bead's `revision` or the preview's `revision`, and once the write is made the card stands at another, so the same request again is refused with `conflict` and writes nothing, a moved bead's included. When the call ends without a reply, read the card again to learn whether the write ran.

<!-- /calls -->

## For the operator alone

The calls of this list are as stable as the calls above, and are an
operator's alone to make. An operator is a user whose role is `operator`
(`yardr user set <user> role=operator`, [users.md](users.md#the-record)):
there may be several, and each of them makes these calls. The `operator`
setting names one of them, the one an ask with no `--to` goes to; any
operator approves or answers it. In yardr's code the list is `OperatorCalls`,
and each of its calls is named below with what it takes and does. A call that
takes `weighed`, the client's word that its person saw the weight of what it
does, is refused without it, for a weighty card and for a weighty write that is
no card ([weighty cards](#weighty-cards)). Where they are served, and to whom:

- **On the socket**, the class table above applies; a call with `actor`
  is held to the store's caller on a pane. `UninviteTeammate` is filed as
  its caller, and `Teammates` and `IdentityHeldPayloads` are withheld from agent and
  crew panes; `HookPayload` is any caller's read there, as `yardr hook show <seq>` is.
- **On the [listener](#over-the-network)**, to a device of an operator:
  a request whose token is one the yard gave a device of that operator
  (`yardr user device add <operator> <device>`, or a pairing). The role is
  read at each call, so a device of a user made a member is answered as
  below from then on. `actor` is the operator or left out. The yard knows there who
  calls by the token and not by a word of the caller's; it cannot know
  whether an agent on some machine sent the request, so whoever holds
  that token gives and approves as the operator.
- **Four are the socket's alone.** `DevicePairOpen`, `DevicePairState`
  and `DevicePairClose` open, read and end a device pairing for a window
  on the yard's own machine. A device token never opens a pairing, so on
  the listener each is answered as a method the yard does not have, to a
  device of the operator too, and down the yard link from the edge alike.
  So is `Prime`: a role and a depot's rules are text the listener does not
  carry to any device.
- **A giving can be a user's own too.** A secret ask with `secret.user`
  asks for that user's own address in a source that tells people (for
  Pushover the user key), and one with `secret.as` for their own
  credential in a source, which a call made as them reads; the value goes
  to a file of theirs, not to a credential of the yard. On the socket it
  is given by that user or the operator, and not from the pane of an
  agent. On the listener a device of that user is served the call for such
  an ask and for no other, as a device of the operator is; `actor` is the
  user or left out. No approval is so: a run ask for a user's own
  subscription or tell is approved by that user on the socket, and
  `ApproveAsk` is not there for a device of theirs.
- **To nobody else.** A device of any other user, and a caller the yard
  knows by anything but a device token of its own, is answered as for a
  method the yard does not have (`no such method GiveSecret`, `no such
  method ApproveAsk`, `no such method SourceGrants`). So is every device
  in a yard with no operator, but for an ask with `secret.user` or
  `secret.as` that names its user. For `ApproveAsk` and
  `SourceGrants` each of them is answered before the request's body is
  read. For `GiveSecret` a caller
  without a device token is; a device of a user who is not the operator
  is read for the ask it names, and nothing of it is said back; so is
  a giving of a device of the operator down the link from the edge, unless
  the yard is hosted
  ([TLS is yours](#tls-is-yours-and-the-clients-rule)), as is an
  `ApproveSetup` of the operator's device that types the account. Against
  such an answer a client says "answer it at the yard" and sends its user
  to a terminal there (`ssh -t <host> yardr bead answer <bead> <ask>
  --secret`, `<n> --secret` for a setup, or `--approve`).

Over the listener the value travels under the TLS in front of it and under
no other protection, and the yard takes it only where it can see that the
request did not come in plain ([TLS is yours](#tls-is-yours-and-the-clients-rule)).
`SourceGrants` carries no secret and approves nothing, but the operator's
device token goes with the request, so the listener takes it only over
https or from the yard's own machine, like the other calls of this list.
It never crosses a link to another yard: a secret ask is not sent to a
peer, and is answered at the yard that asked.

`PutStageFile` and `CopyRepoFlows` let the operator's own device make, with no
card, what a crew member or a user proposes as a card (`flow set-stage`,
`flow copy-repo`). Each is weighty code, so each takes `weighed` as an approval
does, and is refused without it before anything is read or written. The store
holds both to the operator whoever calls: from the pane of a crew member or of
a bead's agent on the socket they are refused, and a card is what that pane
files. A save keeps the text it replaces in `<home>/stage-history/<sha256>`, so
a save from a stolen device can be put back. A copy replaces only an unused
earlier copy, and the commands it names (`back`) point the depot at the
repository again.

What a give through a device writes says how it came, as its other writes
do: the `noted` event of the answer, and `source_set` (for a user's own
address or credential `user_set`) where the file is new, carry `data.via`.
So does what an approval through a device writes: the `noted` event of the
answer, and the event of the change the command made (`peer_added`,
`peer_allowed`, `peer_url_set`, `peer_intake`, `peer_identity_set`,
`peer_removed`, `peer_renamed`, `source_added`, `source_set`,
`source_granted`, `hook_added`, `identity_set`, `sender_unignored`,
`subscribed`, `user_set`, `user_added`, `crew_defined`, `depot_updated`,
`setting_changed`), which also carries `approved` with the bead and the
ask. A `source_set` that points a source at a file or sets
its mint command names it, a `user_set` that points a user at a file names
it, and a `hook_blocked` names the file of the hook's secret: the stream
tells these to a device of the operator alone, and to any other device the
event names the source, the user or the hook and not them ([over the
network](#over-the-network)).

A save through a device writes a `flow_set` event with `data.via`. A copy
writes a `flow_set` and a `flow_pointer_set` for each flow it copies, and a
`flow_set` for each stage file it writes over or removes, each with `data.via`.
The value is the device's name, and `<device> via edge` down the link.

An approval never crosses a link to another yard either: a run ask is
approved in the yard that asked, and `ApproveAsk` refuses a `bead@peer`.
What the yard runs is the command stored on the ask, `asks[].run.command`,
and no argument of the call names or changes it. Show that command whole
and the yard's sentences (`asks[].run.does`) directly above the control
that approves, give that control a key no other card answers with, and
never approve on Return alone. Where the card asks for values in the
clear (`asks[].run.ask`), draw one field a name, shown as typed: the
approval sends them as `values`, and the yard sends them to the register
call with the URL and the secret, and keeps none. A name the card asks
for nothing of, and a missing one, refuse the approval.

A value given with `GiveSecret` is the person's secret. Read it into a
field that does not echo, send it in this call and in nothing else, and
keep it nowhere: not in a draft, a notice, a log or an error. Empty the
field when the call returns, whatever it answered.

### Weighty cards

A card the person approves rather than answers in words (a run ask, a
setup ask, a secret ask, a mapping ask) may be *weighty*: approving it
widens what reaches outside the yard, whose word or credential counts as a
person's, or what runs inside the yard. The yard weighs every card in the
write that stores it, from the card it wrote and its own records, never
from the asker's words, and puts the weight on the ask as `weight`
(`open[].weight` and `decided[].weight` of [`UserAsks`](#userasks),
`asks[].weight` of [`Bead`](#bead)): one entry a class, each with the
yard's line for it and what this card does. A routine card has none.

| class | the yard's line | the cards that carry it |
|---|---|---|
| `credential` | gives a credential or an address to the yard | every secret ask; `user key`; a setup ask, which takes the account |
| `as-user` | lets calls or words count as a person's | `source grant ... --as <user>`; a secret ask with `secret.as`; `user identity`; a mapping ask, whose picks write a user's identity |
| `outside` | lets the yard change something outside it | `source grant` of an update call, or of a preset holding one; `source set` of `calls_per_hour` or `updates_per_hour` that raises the updates a caller can make in an hour, the lower of the two; `source set` of `base` or `host`; a setup ask whose presets grant an update call; `line apply --depot` whose mappings grant an update call or let a crew member open threads |
| `code` | brings a program the yard will run | a `source add` that replaces a source, whatever it changes; `source add` and `line apply` whose command files are new or differ from the copies that stand; a setup ask whose connector brings such files; a depot line's first install whose plan makes files, groups or crew; `line apply --depot` with a `--bind`, or whose mappings grant a call that sends a file; `crew add`, which starts a new agent on the role its card shows whole; `group add`, which starts sessions of the command or the agent its card shows; a general run card (`--run-word`, `G:`), which runs any command no card fits as typed and so always weighs `code` |
| `trust` | widens who the yard listens to | `user add`; `peer allow` adding a kind, raising the mail limit, or exposing, trusting or sending on (`--expose`, `--trust`, `--reach`); `peer add`; `peer set`; `crew set peers=` adding a peer; `hook add`; `line apply --depot` with `--members` |
| `reads` | widens what a standing grant of read reaches | `source add` or `line apply`, or a setup ask, that replaces a declaration with a new or changed read call while someone holds a grant of `read` of it |

A card that narrows (a revoke, a lower limit, a kind taken off a link) is
never weighty. A later build may add a class: a
client draws one it does not know as weighty, with its line. Show the
lines first on the card, above everything the asker wrote, as `yardr bead
ask` prints them: `WEIGHTY · <class>: <line>`.

An approval (`ApproveAsk`, `ApproveSetup`, `GiveSecret`, a pick on a
mapping ask with `AnswerAsk`) weighs the card again. Where the weight is
not the one the card showed, or the card was written before cards were
weighed and weighs as weighty now, nothing runs and the call is refused
with the stale refusal: the ask stays open, to be declined and asked
again.

A weighty card is approved only by a call that says its person saw the
weight. Each of those four calls takes `weighed`, a bool that is `false`
when it is left out. `AnswerAsk` takes it for a pick on a mapping ask that
writes a user's identity, a user's pick or someone new's; a pick of
nobody or you decide writes none, and neither does let in once, which
answers and closes its card without writing one, and no other answer
asks for it. Without
`weighed` a weighty card is refused, before anything is written or run,
with the code `error` and these words, in which the classes are the
card's:

```
ask 412 is weighty (outside, as-user): approve it where its weight is shown; a client sends "weighed": true once its person has passed its gate
```

That refusal is no stale one: the card is the one that was shown, so the
ask stays open, to be approved where its weight is shown. A routine card
is approved without `weighed` as it always was, and a client from before
the argument, which leaves it out, makes the same calls it did.

Two calls that are no card take `weighed` too. `PutStageFile` and
`CopyRepoFlows` write what a `flow set-stage` card and a `flow copy-repo` card
would, and the yard weighs both of those `code`, always. Without `weighed` the
call is refused before anything is read or written, with the code `error` and
a card's tail: `saving a stage file is weighty (code): a client sends
"weighed": true once its person has passed its gate`, or `copying a depot's
repository flows is weighty (code):` and the same tail. The gate is the client's
here as it is for a card. A client sends `weighed: true` after its person has
passed the gate, and a client from before the argument is refused with these
words.

`PutPrompt` takes `weighed` as those two do (`saving a prompt is weighty
(code):` and the same tail). `PutGroupSettings` is weighed as the group set card
is, by what it changes: a call that changes a model or a login, or more than
one thing, is weighty code and is refused without `weighed` with `changing
group <name> is weighty (code):` and the same tail, and one that changes an
effort alone or a limit alone is routine and is taken without it. `PutRoute` is
weighty code whatever it does, an add, a set or a removal alike, and is refused
without `weighed` with `changing a route is weighty (code):` and the same tail.

`ProviderStep` takes `weighed` for its step `remove` alone. It deletes the
operator's key file and signs the harness out on the yard's machine, which
cannot be undone, and the yard weighs the card of the same command `outside`.
Without `weighed` it is refused before anything is read or written, with
`removing <label>'s sign-in is weighty (outside):` and the same tail. Its steps
`off` and `on` change only group limits, as a limit alone of `PutGroupSettings`
does, and take it so.

A card the yard weighs `trust` or `code` is *strong*. A strong card is
approved from a device as any weighty card is: `ApproveAsk` and
`ApproveSetup` take it on the listener from a device of the operator,
with `weighed`, and the answer's event records `via` and no `witness`.
What a strong card brings (a program the yard runs, a link, a user or an
endpoint the yard listens to) stands after the device is removed
([users.md](users.md#devices) says what that costs). The bead page asks
more: on a hosted yard it approves every weighty run or setup card under
a fresh sign-in. Approving starts the gateway re-authentication unless
the session's last authentication was a weighty-card re-authentication
by this user inside the gateway's window, and the answer's event records
`witness: fresh sign-in`. On the socket a weighty card is approved as
any weighty card is, and records `witness: terminal`. A self-hosted
yard's bead page approves no weighty card, and names footplate and the
terminal command.

The word is the client's. The yard knows who calls by the operator's
token or shell, and whoever holds either can send `weighed`, so the yard
checks what a client says and verifies nothing about the person. What the
check buys is that a client which has never heard of weight (an older
window, a request saved before this, a script written before it) cannot
approve a weighty card by accident, and that every client which does send
the word was written knowing it promises a gate. The gate is the
client's, and it sends `weighed: true` after the gate and never as a
default:

- **`yardr bead answer`** at a terminal prints the card's `WEIGHTY` lines
  and asks for the ask's number typed back, before it reads a value, and
  sends `weighed` on a match and stops on anything else. Without a
  terminal (standard input is not one) it declines a weighty approval,
  and its words name footplate and a terminal. No flag gets round that,
  since a gate that a script walks through is not a gate: a person
  approves a weighty card in footplate or in a terminal. The terminal is
  the yard's own machine and its shell is the operator's, so this is
  friction against approving on reflex and no authentication.
- **`yardr chat`**'s field for a secret asks for the ask's number typed
  back the same way, and then for the value.
- **A client with no gate** sends none, and so cannot approve a weighty
  card: it says `this card is weighty and this window has no gate. Approve
  it in footplate, or in a terminal on the yard's machine:` with
  the `yardr bead answer` line of the card, and leaves the card open.
  Nothing is declined for the person.

A weighty card is approved alone, by a call that names it, and never in a
batch. No call approves several cards today. A call that does, if one is
ever added, refuses each weighty ask in it by name and approves the rest.

<!-- local: made by the test of internal/rpc from what a yard answers, not by hand; YARDR_UPDATE_GOLDEN=1 go test ./internal/rpc -run TestAPIDoc writes it again -->

### `LoginCode`

Reads the code a code card shows: the code a harness's device-code sign-in printed for the person to type on its page, which the yard holds in the server's memory while the login waits for it ([crew.md](crew.md#the-yard-leads-a-harnesss-login)). A code card is an ask the yard asked with `shows_code`; its question and context name the page and never the code, which is in no note, event, mail, log or file, and no other call reads it. The daemon's lead holds the code with `ShowLoginCode`, a call of the yard's own (as `LoginWait` is): the code is forgotten when the login goes on, ends, or the server stops, and a login whose code was forgotten starts again with a new one. It is the operator's: on the socket for the user the card is to, and on the listener for a device of the operator and no other caller, from the yard's own machine, over https, or down the link from the edge in a call sealed or plain, as the code a sign-in page shows is given: it is used once, within minutes. The answer goes into no log.

| argument | type | |
|---|---|---|
| `bead` | string | the bead's handle or UUID |
| `ask` | number | the code card's ask seq |
| `actor` | string | the user reading it, the one the card is to; a device's is its user |

```
POST /call/LoginCode
{"bead":"yd-crm","ask":35,"actor":"jo"}

{
  "result": {
    "code": "K7QM-2XPD"
  }
}
```

| field of the result | type | |
|---|---|---|
| `code` | string | the code to type on the sign-in page |

Refused with `This code is gone: the login it was for has ended.` for a card answered, declined or taken back (at once, though its login may run on), for a code the yard no longer holds, for an ask that is no code card, and for a user the card is not to; a client shows the refusal in the code's place.

### `GiveSecret`

Answers a secret ask (an ask of `Bead` with `secret`): the values go into the file the source's credential is read from, and the answer on the bead holds the names and never a value. A value is kept in that file and nowhere else: not in the store, an event, a note or the log, and no call reads one back. It is what `yardr bead answer --secret` does. It is the operator's to give: on the socket it is refused for anyone else and for a call that comes from the pane of an agent, whatever `actor` says, and on the listener it is there for a device of the operator and for no other caller. An ask with `secret.user` asks for that user's own address in the source instead: the value goes into the user's `env_file`, or with none set into `users/<user>.env` in the yard's home, which is then set; it is that user's to give or the operator's, on the socket and from a device of either, and it does not set the user's `notify`. An ask with `secret.crew` asks for that crew member's own credential in the source instead: the value goes into the crew member's `env_file`, or with none set into `crew/<name>.env` in the yard's home, which is then set; it is the operator's to give, on the socket and from a device of the operator, restarts nothing, and takes effect when the crew member next starts. An ask with `secret.harness` asks for that harness kind's API key instead: the names come from the kind's `login_env`; the values go into the operator's key file of the kind, `harness/<kind>/<operator>.env` in the yard's home, which every session of the kind on the operator's login reads as it starts (the crew, groups without `login_for`, the operator's conversations), and no crew member's `env_file` is set. It is the operator's to give, on the socket and from a device of the operator; it is kept in that file and not in the store, an event, a note or the log. Giving it restarts the sessions of that kind on the operator's login waiting at the login screen, and new sessions use the key. An ask with `secret.as` asks for that user's own credential in the source instead: the value goes into the user's `env_file`, or with none set into `users/<user>.env` in the yard's home, which is then set; it is that user's to give or the operator's, on the socket and from a device of either, and the source needs no `notify` key. An ask with `secret.login` asks for the input of the harness login that waits under that reference instead: the value is handed to the waiting login and kept nowhere — not in a file, the store, an event, a note or the log — and the answer holds the names as any giving does; it is the operator's to give, on the socket and from a device of the operator, and is refused when no login waits under the reference. With `secret.as` beside it the login is that user's own (the sign-in `yardr user add --login` leads for them): the code its sign-in page shows is theirs to give, or the operator's for them, on the socket and from a device of either. A wait is the login of one user, recorded when its leader registers it (the user whose login the group it is led for carries, the operator's for a login led with no group), so a giving is refused, and the login left waiting, when the ask is for another user's login: `secret.as`, else the user it is asked of. Refused too: an ask that is declined or taken back, names that are not exactly `asks[].secret.env`, an empty value, and one with a line break or white space at either end; a refusal never repeats a value. Giving again replaces what was given. Every secret ask is weighty ([weighty cards](#weighty-cards)): the call is refused unless it says `weighed`, before anything is written, and the ask stays open. The answer is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `values` | object | each name of `asks[].secret.env` to the value the person typed |
| `actor` | string | who gives: the operator's name, or for an ask with `secret.user` or `secret.as` (a login's too) that user's |
| `weighed` | bool | `true` once the person has seen the card's weight and passed the client's gate; left out, `false`, and a weighty card, which every secret ask is, is refused |

```
POST /call/GiveSecret
{"bead":"yd-crm","ask":18,"values":{"CRM_UPDATE_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "given": ["CRM_UPDATE_TOKEN"],
    "file": "/home/jo/.yardr/sources/crm.env",
    "missing": "env_file /home/jo/.yardr/sources/crm.env does not set CRM_TOKEN"
  }
}
```

```
POST /call/GiveSecret
{"bead":"yd-crm","ask":19,"values":{"CRM_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "given": ["CRM_TOKEN"],
    "file": "/home/jo/.yardr/sources/crm.env",
    "credential": "CRM_TOKEN is set in /home/jo/.yardr/sources/crm.env; for an update, CRM_UPDATE_TOKEN is set in /home/jo/.yardr/sources/crm.env"
  }
}
```

```
POST /call/GiveSecret
{"bead":"yd-crm","ask":25,"values":{"PHONE_USER":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "given": ["PHONE_USER"],
    "file": "/home/jo/.yardr/users/jo.env",
    "user": "jo",
    "next": "yardr user set jo notify=phone tells jo through it",
    "credential": "PHONE_USER is set in /home/jo/.yardr/users/jo.env"
  }
}
```

```
POST /call/GiveSecret
{"bead":"yd-crm","ask":34,"values":{"INPUT":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "given": ["INPUT"],
    "file": "",
    "login": "claude-example2"
  }
}
```

```
POST /call/GiveSecret
{"bead":"yd-crm","ask":38,"values":{"CRM_UPDATE_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "given": ["CRM_UPDATE_TOKEN"],
    "file": "/home/jo/.yardr/crew/yardmaster.env",
    "crew": "yardmaster",
    "next": "it takes effect when yardmaster next starts (rotation or yardr crew restart yardmaster)",
    "credential": "CRM_UPDATE_TOKEN is set in /home/jo/.yardr/crew/yardmaster.env"
  }
}
```

```
POST /call/GiveSecret
{"bead":"yd-crm","ask":41,"values":{"CRM_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "given": ["CRM_TOKEN"],
    "file": "/home/jo/.yardr/users/jo.env",
    "as": "jo",
    "next": "yardr source check crm --as jo",
    "credential": "CRM_TOKEN is set in /home/jo/.yardr/users/jo.env"
  }
}
```

```
POST /call/GiveSecret
{"bead":"yd-crm","ask":55,"values":{"ANTHROPIC_API_KEY":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "given": ["ANTHROPIC_API_KEY"],
    "file": "/home/jo/.yardr/harness/claude/jo.env",
    "user": "jo",
    "harness": "claude",
    "next": "every Claude Code session that burns jo's login reads it from its next start",
    "credential": "ANTHROPIC_API_KEY is set in /home/jo/.yardr/harness/claude/jo.env"
  }
}
```

| field of the result | type | |
|---|---|---|
| `given` | array of string | the names that were written |
| `file` | string | the file they are in, on the yard's machine; empty when the value went to a waiting login instead |
| `login` | string, may be absent | the waiting login the value was handed to; absent for a source's credential |
| `credential` | string, may be absent | where every variable of the source's credential is set now, in words; absent while one is still missing. With `user`, where the address is set; with `crew` or `as`, where the credential is set |
| `missing` | string, may be absent | what the credential still wants, in words; absent when it is whole |
| `user` | string, may be absent | whose own address was given, and whose file `file` is; with `harness`, whose login's key file `file` is; absent for a source's credential |
| `crew` | string, may be absent | whose own credential was given, and whose file `file` is; absent for a source's credential, a user's address and a harness key |
| `harness` | string, may be absent | the harness kind whose API key was given; absent for any other secret |
| `as` | string, may be absent | whose own credential was given, and whose file `file` is; absent for a source's credential and for a user's address |
| `next` | string, may be absent | with `user`: the command that comes next, in a line to show as it is: the one that tells the user through the source, or once that is set the one that sends a test message; with `crew` or `harness`: when the value takes effect, in a line to show as it is; with `as`: the command that tries it as that user, in a line to show as it is; absent for a source's credential |

The file and the store are two writes. When the yard wrote the file and could not record it, the error's message says so with the names and the file, and the ask is open still: give it again. When the call ends without a reply (the server went away), the value may be written: say so, never "sent", and give it again.

### `ApproveAsk`

Approves a run ask (an ask of `Bead` with `run`), and the yard runs the command the ask holds, as the one who approves: `run.command`, whole, and nothing else. It is what `yardr bead answer --approve` does, with `--value <name>=<value>` where the card asks for values in the clear (`run.ask`): a hook add the yard registers itself carries them to its register call with the URL and the secret, and keeps none; where the declaration names a check, a retry first lists what stands and adopts a webhook already aimed at the hook. In one write the yard checks that it would write the same card now, makes the change under the command's own check, and records the answer, which holds `ran`. A refused approval changes nothing, records nothing and leaves the ask open. It is the operator's to approve: on the socket it is refused for anyone else and for a call that comes from the pane of an agent, whatever `actor` says, and on the listener it is there for a device of the operator and for no other caller. A command that is a user's own (`subscribe <user> yardr`, `user set <user> tell=<parts>`, `user key <user> <source>`, `user device pair <user> <device>`) is approved by the one it was asked of, that user or the operator, on the socket; a device of that user is not served the call, except for a device pair approval for their own device, which the listener serves to it as it serves a giving of their own address, judged from the call's body, and `DevicePairCloseSelf`, which ends their own open pairing from their own device the same way. Refused too: an ask that proposes no command; one that was declined, taken back or approved already, since a command runs once for one ask; a `bead@peer`, since a command is approved in the yard that asked and never over a link; values the card asks for nothing of, and a missing one where it asks for any; and an ask whose card is from before the yard changed, where what the command names was replaced under its name or what it changes is no longer what `run.does` says. That one is declined, and asked again if it is still wanted. A weighty card ([weighty cards](#weighty-cards)) is refused unless the call says `weighed`; that refusal changes nothing and leaves the ask open, as it is. A routine card asks for no such word. A strong card — one the yard weighs `trust` or `code` ([weighty cards](#weighty-cards)) — is approved from a device as any weighty card is, with `weighed`: the command runs, and the answer's event carries `via` and no `data.witness`. On a hosted yard the bead page approves it only under a fresh sign-in, which the answer's event records (`data.witness`); a stale witness, or another user's, refuses with the ask open. The answer is then a `noted` event in the stream, and the change is the command's own event, which carries `approved` with the bead and the ask.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `actor` | string | who approves: the operator's name, or for a command that is a user's own the name of the one it was asked of |
| `weighed` | bool | `true` once the person has seen the card's weight and passed the client's gate; left out, `false`, and a weighty card is refused. A routine card takes it so |
| `values` | object | each name of `run.ask` to the value the person gave in the clear; left out where the card asks for none |

```
POST /call/ApproveAsk
{"bead":"yd-crm","ask":28,"actor":"jo","weighed":true}

{
  "result": {
    "bead": "yd-crm",
    "ask": 28,
    "asker": "yardmaster",
    "argv": ["peer", "allow", "north", "--mail-limit", "300"],
    "does": ["the link with north (key 6lHks9_z…) takes 300 mails and asks an hour from it. It takes 100 now."],
    "result": "peer north: takes 300 mails and asks an hour, and 19200 files",
    "command": "yardr peer allow north --mail-limit 300"
  }
}
```

```
POST /call/ApproveAsk
{"bead":"yd-crm","ask":66,"actor":"jo","weighed":true}

{
  "result": {
    "bead": "yd-crm",
    "ask": 66,
    "asker": "yardmaster",
    "argv": ["user", "device", "pair", "jo", "watch", "--url", "https://mac.example.net"],
    "does": ["opens a pairing for the device watch of jo, reached at https://mac.example.net.", "jo has 1 device: phone (never used).", "Approval opens the pairing for that device alone: its code is good for ten minutes and for one device, and whoever has the code within those minutes is answered with that device's token.", "Nothing in the yard keeps the code after it is used or runs out.", "The new device then calls as jo until yardr user device rm jo watch, and jo will then have 2 devices."],
    "result": "a pairing was opened for the device watch of jo, good until 09:30:00: the code was shown to the approver alone and is kept nowhere",
    "pairing": {
      "user": "jo",
      "device": "watch",
      "code": "K7QM-2XPD",
      "address": "https://mac.example.net",
      "expires": "2026-10-08T09:30:00Z",
      "qr": "https://mac.example.net#K7QM-2XPD"
    },
    "command": "yardr user device pair jo watch --url https://mac.example.net"
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask that was approved |
| `asker` | string | who proposed the command |
| `argv` | array of string | the command as it ran, in words, without the leading `yardr`: the one the ask proposed |
| `does` | array of string | what the command changed, in the yard's words, as the card had them |
| `result` | string | what the command printed, made by the yard: a line for each thing it changed, with a line break between them |
| `command` | string | the command as it ran, whole, in the words its card says it: `yardr` and `argv`, with `connector` or `line` in place of a leading `pack` where the card names which it is. It is what `yardr bead answer --approve` prints, and a return value of this call alone: the stored answer keeps `argv` as it ran, and the ask's thread and the yard's inbox line say these words from the card |
| `pairing` | object, may be absent | a pairing just opened, on the approval of a `user device pair` ask alone: beside the fields below it carries `yard`, this yard's name at the edge where the address is the edge's, and `channel_key`, the yard's channel public key where it has one, each absent where there is none. It is the direct return of this call alone: it stands in no note, answer, event or later read, the recorded `result` keeps only that a pairing was opened and that the code was shown to the approver alone, and a client that logs its calls drops this field as it drops a secret's values |
| `pairing.user` | string | the user the pairing is for |
| `pairing.device` | string | the device's name |
| `pairing.code` | string | the code as it is shown (`XXXX-XXXX`), answered to the approver alone |
| `pairing.address` | string | the address the device reaches the yard at |
| `pairing.expires` | time | when the code runs out |
| `pairing.qr` | string | what a QR code of the pairing holds: `<address>#<code>`, with `#<yard>` where the address is the edge's and the channel key as a fourth field where the yard has one |

The change and the answer are one write: the command ran and the ask is approved, or neither. For a `user device pair` approval the pairing opens in that same write and is published to the server's memory only once it commits: a refused approval — a stale card, a pairing already open (refused in the pairing's words, the ask staying open), a refused leave, a taken device name, a removed user — opens none and answers no code, and a pairing whose time has run out is ended in the transaction that opens the next. For a depot-push ask, the approval records `ran` as pending; the server then checks the card, source and token again before writing the assembly command and the depot's local Git config. It verifies both writes, never runs `git push`, and updates `ran` to say whether it ran or failed. A depot-push card and its answer are sent to the current operator alone on the listener, and its approval sentence is held from nonoperator devices in the event stream. When the call ends without a reply (the server went away), a client cannot know which: say "the yard did not answer; read the card again", never "approved", and read `Bead` again, where `asks[].ran` is there once the command ran.

### `ApproveSetup`

Approves a setup ask (an ask of `Bead` with `setup`), and the yard then applies the connector, takes the account, and grants the preset picked, as the operator: `setup.pack`, the account `setup.account`, and the preset's grants to `setup.to`. It is what `yardr bead answer <n> --secret` (or `--account <source>`, or a bare `<n>` where the card is `given`) does. The request settles the account in one of three ways: it types it, takes a candidate the card lists, or keeps the account that stands. What the card says (`setup.given`, `setup.missing`, `setup.candidates`) decides which are open to it, and the paragraph under the reply's fields says how. The examples are, in order, a first setup with the account typed, a first setup with a candidate taken, an update that keeps the account that stands, an update that types the names it is missing, and a first setup of a connector the edge can mint for, with its sign-in chosen. In one write the yard checks that it would write the same card now and records the approval, which holds the preset, the names given, the candidate taken or the account kept, and `ran`; the server carries it out after the call. Typed values live in its memory alone until the account's write; a picked candidate hands none. Where the connector's source names a check call, the typed account is tried with it before the write: a refused check refuses the approval with the check's words. A refused approval changes nothing, records nothing and leaves the ask open. It is the operator's to approve: on the socket it is refused for anyone else and for a call that comes from the pane of an agent, whatever `actor` says, and on the listener it is there for a device of the operator and for no other caller. Down the link from the edge the account typed (`values`) is a secret, and only a hosted yard takes it: any other yard refuses it in the words that send the person to the yard's own machine (`yardr bead answer <bead> <ask> <n> --secret`), and takes a candidate taken and the account kept ([TLS is yours](#tls-is-yours-and-the-clients-rule)). Picking `you decide` grants the asker's recommended preset, and is refused where none is recommended. Refused too: an ask that sets up no connector; one that was declined, taken back or approved already, since a setup runs once for one ask; a `bead@peer`, since a setup is approved in the yard that asked and never over a link; values and a candidate together; values that are not exactly the names the card asks for, and a candidate the card lists none of; and an ask whose card is from before the yard changed, where the connector's bytes or presets, a source, the account's owed-ness, a candidate or a grantee moved. That one is declined, and asked again if it is still wanted. A newer build alone is no such change. A setup takes the account, so its card is always weighty ([weighty cards](#weighty-cards)): the call is refused unless it says `weighed`, with nothing changed and the ask open. A setup whose connector brings a program the yard will run is a strong card, and a device approves a strong card as it does any weighty one, with `weighed`: the answer's event carries `via` and no `data.witness`. On a hosted yard the bead page approves it only under a fresh sign-in, which the answer's event records (`data.witness`); a stale witness, or another user's, refuses with the ask open. The answer is then a `noted` event in the stream.

| argument | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask note's seq |
| `option` | number | the preset pick, counting `asks[].options` as shown, `you decide` last |
| `values` | object | each name the person typed, with its value: every name of `setup.account` on a first setup, the names of `setup.missing` alone on an update that has any, and on an update that is `given` every name of `setup.account`, to change the account that stands; left out where a candidate is taken or the account is kept, and refused down the link from the edge by a yard that is not hosted |
| `account` | string | the candidate taken instead of typing, one the card lists (`setup.candidates[].source`); left out where the values are typed or the account is kept |
| `actor` | string | who approves: the operator's name |
| `weighed` | bool | `true` once the person has seen the card's weight and passed the client's gate; left out, `false`, and a weighty card, which every setup is, is refused |
| `host` | string | the host of a server of the operator's own, a name or an address with an optional port and nothing else, that every source of the connector declaring a `base_template` is set to, in place of its own address: asked where `setup.host_template` stands, typed by the operator on the card, and an asker has no word for it. It is held to what a base is, in the checks' words, and the typed account's check call goes to it; the yard sets it before it writes the account, so the key is given for that host. An account that stands (`setup.given`) was given for the host in use, so a host given with the request that keeps it holds it back until it is typed again, and with part of it standing (`setup.missing`) every name of `setup.account` is typed with a host. Left out for the address in use, and by a client from before it |
| `site` | string | the site of the operator's own, one path segment and nothing else, that every source of the connector declaring a `path_template` is set to, in place of its own address: asked where `setup.site_template` stands, typed by the operator on the card, and an asker has no word for it. It is held to what a base is, in the checks' words, and the typed account's check call goes to it; the yard sets it before it writes the account, so the key is given for that host and site together. An account that stands was given for the site in use, so a site given with the request that keeps it holds it back until it is typed again. Left out for the address in use, and by a client from before it |
| `sign_in` | string | the sign-in taken of the choices the card offers (`setup.sign_in`): `yardr` or `gws`. Left out, the card's first, `yardr`; left out too by a client from before it, which then gets the same. A card that offers no choice refuses one. A `yardr` sign-in is a change for a preset the grantees hold already, as a host or a site is, since it moves where the mint goes |

```
POST /call/ApproveSetup
{"bead":"yd-crm","ask":45,"option":1,"values":{"COURIER_ACCOUNT":"what-the-person-typed"},"site":"cloud-1","actor":"jo","weighed":true}

{
  "result": {
    "bead": "yd-crm",
    "ask": 45,
    "asker": "yardmaster",
    "pack": "courier",
    "preset": "read",
    "given": ["COURIER_ACCOUNT"],
    "site": "cloud-1",
    "result": "approved, to be carried out"
  }
}
```

```
POST /call/ApproveSetup
{"bead":"yd-crm","ask":46,"option":1,"account":"courier-existing","host":"courier.example.net","actor":"jo","weighed":true}

{
  "result": {
    "bead": "yd-crm",
    "ask": 46,
    "asker": "yardmaster",
    "pack": "courier",
    "preset": "read",
    "account": "courier-existing",
    "host": "courier.example.net",
    "result": "approved, to be carried out"
  }
}
```

```
POST /call/ApproveSetup
{"bead":"yd-crm","ask":47,"option":1,"actor":"jo","weighed":true}

{
  "result": {
    "bead": "yd-crm",
    "ask": 47,
    "asker": "yardmaster",
    "pack": "ledger",
    "preset": "read",
    "keep": true,
    "result": "approved, to be carried out"
  }
}
```

```
POST /call/ApproveSetup
{"bead":"yd-crm","ask":48,"option":1,"values":{"PARCEL_UPDATE_TOKEN":"what-the-person-typed"},"actor":"jo","weighed":true}

{
  "result": {
    "bead": "yd-crm",
    "ask": 48,
    "asker": "yardmaster",
    "pack": "parcel",
    "preset": "read",
    "given": ["PARCEL_UPDATE_TOKEN"],
    "result": "approved, to be carried out"
  }
}
```

```
POST /call/ApproveSetup
{"bead":"yd-crm","ask":76,"option":1,"values":{"HOSTED_ACCOUNT":"ada@example.com"},"sign_in":"yardr","actor":"jo","weighed":true}

{
  "result": {
    "bead": "yd-crm",
    "ask": 76,
    "asker": "yardmaster",
    "pack": "hosted",
    "preset": "read",
    "given": ["HOSTED_ACCOUNT"],
    "sign_in": "yardr",
    "result": "approved, to be carried out"
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | string | the bead |
| `ask` | number | the ask that was approved |
| `asker` | string | who proposed the setup |
| `pack` | string | the connector set up |
| `preset` | string | the preset picked |
| `given` | array of string, may be absent | the account names that were typed; absent when a candidate was taken or the account was kept |
| `account` | string, may be absent | the candidate taken: its `source` in `setup.candidates`; absent when the account was typed or kept |
| `keep` | bool, may be absent | `true` when the account that stands was kept with a bare preset pick; absent when it was typed or a candidate was taken |
| `host` | string, may be absent | the host the approval gave, which the server sets the connector's sources to before it writes the account; absent where none was given |
| `site` | string, may be absent | the site the approval gave, which the server sets the connector's sources to before it writes the account; absent where none was given |
| `sign_in` | string, may be absent | the sign-in the approval took of the card's choices, which the server carries out after the call: `yardr` probes each source of the connector through the edge with the account written, then sets its hosted mint, and `gws` sets nothing more, the connector's own mint standing; absent where the card offered no choice |
| `result` | string | `approved, to be carried out`: the server carries the setup out after the call |

What the card holds decides the account. On a first setup, neither `setup.given` nor `setup.missing`, nothing stands yet: the request types every name of `setup.account` in `values`, or names a candidate in `account`. On an update the account file that stands is `setup.account_file`. When it holds every name (`setup.given`), the request sends neither `values` nor `account` to keep it, which the reply says as `keep`, or types every name of `setup.account` to change it, or names a candidate. When it lacks some (`setup.missing`), the request types exactly those names and the others stay where they are, or names a candidate. The reply has one of `given` (the names typed), `account` (the candidate taken) and `keep`. A `host` goes beside the first two on a first setup that asks one (`setup.host_template`), and the reply says it as `host`; a `site` goes the same way where `setup.site_template` stands, and the reply says it as `site`; the second example takes a candidate for a server of the operator's own. A `sign_in` goes beside any of the three where the card offers a choice (`setup.sign_in`), and the reply says it as `sign_in`; the fifth example chooses `yardr`, where the person connects the account at the edge's page the card names before approving, and the server then probes each source of the connector through the edge with the account written, and sets its hosted mint. With no connection yet the carrying out fails with `connect first at` the page, and sets nothing.

The approval and the answer are one write: the ask is approved, or neither. The carrying out follows after the call: while `ran.result` is `approved, to be carried out` the setup reads as being carried out, and as ran or failed once the server finishes it; read `Bead` again for it. When the call ends without a reply (the server went away), a client cannot know whether the approval landed: say "the yard did not answer; read the card again", never "approved", and read `Bead` again. An open ask is approved again; an approved one is left for the server, whose failure names the account asked again.

### `SourceGrants`

Every grant of the yard's sources: who may make which calls of each, and as whom, with when, by whom and on which card each call was given. It is what `yardr source grants` prints. It changes nothing. A record is one source, one holder (a group or a crew member) and one user called as, `as`, absent for a plain grant: a holder's plain grant and its grant as a user are two records. `calls` holds `read`, the grant of every read call of the source, and the names of calls granted one by one, an update call always so. `kinds` maps each entry of `calls` to its kind, `read` or `update`, as the source's file declares it, for a client that has not the file: `read` is `read`, and a call granted by name has the kind its declaration gives it, so a read call granted by name is not taken for an update. A call whose kind the yard cannot tell has no entry, because its source is gone, its file is one this yard does not read, or the file no longer has the call: take it for an update, as a client does that does not read `kinds`. `given` maps each entry of `calls` to that call's own grant: `at` and `by`, and where it was approved on a card `bead`, `ask` and `asker`, who asked it, absent where the ask's note is gone. A call granted before the yard kept `given`, whose history was pruned by then, has no entry: show it as not kept, and never with the record's `at` and `by`, which are when the record last gained a call and who gave it, for no call in particular. It is the operator's to read: on the socket it is a read, served as every read of the store is to a caller on the yard's machine, and on the listener it is there for a device of the operator and for no other caller, since the whole grant graph is theirs. It changes nothing, but the operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list.

| argument | type | |
|---|---|---|
| `source` | string | the source whose grants are read; empty or left out for every source's |

```
POST /call/SourceGrants
{}

{
  "result": [
    {
      "source": "crm",
      "crew": "yardmaster",
      "as": "jo",
      "calls": ["read"],
      "kinds": {
        "read": "read"
      },
      "at": "2026-10-08T09:30:00Z",
      "by": "jo",
      "given": {
        "read": {
          "at": "2026-10-08T09:30:00Z",
          "by": "jo"
        }
      }
    },
    {
      "source": "crm",
      "group": "builders",
      "calls": ["put", "read"],
      "kinds": {
        "put": "update",
        "read": "read"
      },
      "at": "2026-10-08T09:30:00Z",
      "by": "jo",
      "given": {
        "put": {
          "at": "2026-10-08T09:30:00Z",
          "by": "jo",
          "bead": "yd-crm",
          "ask": 58,
          "asker": "yardmaster"
        },
        "read": {
          "at": "2026-10-08T09:30:00Z",
          "by": "jo"
        }
      }
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].source` | string | the source |
| `[].group` | string, may be absent | the group that holds it, each session it starts; absent for a crew member's |
| `[].crew` | string, may be absent | the crew member that holds it; absent for a group's |
| `[].as` | string, may be absent | the user whose credential a call under it is made with; absent for a plain grant |
| `[].calls` | array of string | `read` and the names of calls granted, sorted |
| `[].kinds` | object, may be absent | each entry of `calls` to its kind, `read` or `update`, as the source's file declares it, keyed by the entry; a call with no key is one whose kind the yard cannot tell (its source is gone, its file is one this yard does not read, or the file no longer has the call): take it for an update. A record with none has no `kinds` |
| `[].at` | time | when the record last gained a call: the record's, for no call in particular |
| `[].by` | string | who gave the last call added to the record; it is the record's, for no call in particular |
| `[].given` | object, may be absent | each entry of `calls` to its own grant, keyed by the entry; a call with no key was granted before its history was kept, and a record with none has no `given` |
| `[].given{}.at` | time | when the call was granted |
| `[].given{}.by` | string | who granted it |
| `[].given{}.bead` | string, may be absent | the bead of the card it was approved on; absent for a grant given at a terminal |
| `[].given{}.ask` | number, may be absent | the ask it was approved on; absent for a grant at a terminal |
| `[].given{}.asker` | string, may be absent | who asked it; absent for a grant at a terminal, and where the ask's note is gone |

### `SessionScreen`

Reads what a running session's pane shows: its visible screen with the terminal's ANSI styling, so the operator sees whether something hangs (a dialog, a login screen, a spinner). `session` is a session id, the herdr agent name of a live session (starting or running), or a crew member's name, in that order; the agent name is the name the board shows, and a crew member's is its own session's screen. The read is passive: it moves nothing in the pane, on the alternate screen or off it. The reply is the screen alone: no width or height rides with it, and a client that draws it measures them itself. It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller. A screen can show what an agent printed, a secret among it, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).

| argument | type | |
|---|---|---|
| `session` | string | a session id, a live session's herdr agent name, or a crew member's name for its own session's screen |

```
POST /call/SessionScreen
{"session":"yardmaster"}

{
  "result": {
    "screen": "\u001b[1mYardr yardmaster\u001b[0m\n❯ "
  }
}
```

| field of the result | type | |
|---|---|---|
| `screen` | string | the pane's visible screen, with the terminal's ANSI styling |

### `Providers`

Lists the yard's harness kinds in display order with where each is used, and the maker of each provider word the yard's sources map a kind to. One row names the kind, label and provider (its maker), whether a herdr group or crew member runs it, the groups and crew members on it with each one's model (empty when the harness's own default applies) and the provider it burns, and the installed agent's available models. Model listers run only for kinds in use, concurrently, under the lister's 20-second bound. A kind not in use has no models and `models_unknown` is `not in use`; a kind in use has no lister or a failing lister names that result in `models_unknown`. It changes nothing. It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller.

```
POST /call/Providers
{}

{
  "result": {
    "kinds": [
      {
        "kind": "claude",
        "label": "Claude Code",
        "provider": "Anthropic",
        "installed": true,
        "fetch": true,
        "ways": ["Claude subscription", "Anthropic Console (API usage billing)", "API key"],
        "signed_in": "key",
        "in_use": true,
        "groups": [
          {
            "name": "builders",
            "model": "opus",
            "provider": "claude",
            "routed": true
          },
          {
            "name": "keepers",
            "model": "",
            "provider": "claude",
            "routed": true
          },
          {
            "name": "workers",
            "model": "",
            "provider": "claude",
            "routed": true
          }
        ],
        "crew": [
          {
            "name": "signalman",
            "model": "sonnet",
            "provider": "claude",
            "routed": false
          },
          {
            "name": "yardmaster",
            "model": "opus",
            "provider": "claude",
            "routed": false
          }
        ],
        "models": ["opus", "sonnet"],
        "models_unknown": ""
      },
      {
        "kind": "codex",
        "label": "Codex",
        "provider": "OpenAI",
        "installed": false,
        "fetch": true,
        "ways": ["ChatGPT", "API key"],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "grok",
        "label": "Grok",
        "provider": "xAI",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "kimi",
        "label": "Kimi",
        "provider": "Moonshot",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "opencode",
        "label": "opencode",
        "provider": "",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "pi",
        "label": "pi",
        "provider": "",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "agy",
        "label": "Antigravity",
        "provider": "Google",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "copilot",
        "label": "Copilot",
        "provider": "GitHub",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "kiro",
        "label": "Kiro",
        "provider": "AWS",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      },
      {
        "kind": "muse",
        "label": "Muse Code",
        "provider": "Meta",
        "installed": false,
        "fetch": false,
        "ways": [],
        "signed_in": "",
        "in_use": false,
        "groups": [],
        "crew": [],
        "models": [],
        "models_unknown": "not in use"
      }
    ],
    "providers": [
      {
        "name": "claude",
        "label": "Anthropic"
      },
      {
        "name": "moonshot",
        "label": "Moonshot"
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `kinds` | array | the harness kinds in display order |
| `kinds[].kind` | string | the harness kind |
| `kinds[].label` | string | the harness's display label |
| `kinds[].provider` | string | who provides the harness: its maker, not the provider a group or crew member of it burns |
| `kinds[].installed` | bool | whether the kind's executable is on the daemon's PATH |
| `kinds[].fetch` | bool | whether yardr pins a file of this kind for the yard's system and architecture |
| `kinds[].ways` | array | the sign-in ways offered first, in order: each login_recipe method's label, then API key when login_env names variables |
| `kinds[].signed_in` | string | `key` when every login_env variable is set in the operator's key file, `login` when the kind is in use and not signed out or a latest login_led proves it, otherwise empty; a kind logged in by hand and never run has no such evidence and reads empty |
| `kinds[].in_use` | bool | whether a herdr group or crew member runs this kind |
| `kinds[].groups` | array | the herdr groups that run this kind |
| `kinds[].groups[].name` | string | the group name |
| `kinds[].groups[].model` | string | the configured model, empty for the harness's own default |
| `kinds[].groups[].provider` | string | the provider the group burns: its `provider` setting, else its kind's mapping in a source's limits table, else empty |
| `kinds[].groups[].routed` | bool | whether any route names the group |
| `kinds[].crew` | array | the crew members that run this kind |
| `kinds[].crew[].name` | string | the crew member name |
| `kinds[].crew[].model` | string | the configured model, empty for the harness's own default |
| `kinds[].crew[].provider` | string | the provider the crew member burns, as a group's is |
| `kinds[].crew[].routed` | bool | always false: routes name groups, not crew members |
| `kinds[].models` | array | models the installed agent offers, empty while not in use or unavailable |
| `kinds[].models_unknown` | string | `not in use`, `no model lister`, or the lister's error; empty when models were listed |
| `providers` | array | each provider word a source's limits table maps a kind to, by name; empty where none does |
| `providers[].name` | string | the word |
| `providers[].label` | string | the maker of the first kind that maps to the word and has one, such as `Anthropic` |

`provider` of a group or crew member is the name of what it burns, read from the sources' limits tables alone, with no command run: its `provider` setting where it has one, even where no source lists it, else the mapping of its kind in the limits table of the first source by name that lists the kind, else empty. Its kind is that of the row that lists it, so a member that names none is read under the yard's default kind. The groups and crew pages of the web UI show the same name, except that they apply no default kind.

`providers` names the maker of each word, once, for a client that shows a provider by it: the words are those of every source's table, whether a group or crew member burns them or not, so the words `ProviderStatus` keys its `limits` by find their label here too. A client shows the `label` and falls back to the `name`. The `label` is the maker of the first kind that maps to the word and has one, reading the sources by name, the order a kind is resolved to its word in, and each source's kinds by name: where kinds of different makers map to one word, the first wins. A word none of whose kinds has a maker is absent, and so is a `provider` setting that no source maps.

### `ProviderStatus`

Reads what the store holds of the yard's providers: the usage windows the daemon last told of each, which source answers for each harness kind, the groups that are paused and the harness kinds whose sign-in was lost. It answers from the store alone and runs no agent and no limits command, so a client may ask as often as it likes, where `Providers` runs the installed agents and takes up to 20 seconds. It changes nothing. It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller, to whom it is a method the yard does not have. The words of a limits command that failed, which `unknown` carries, name its program and end with what it printed on stderr. The listener takes it over https or from the yard's own machine. A paired device of the operator can also read it down the edge link, as it can an approval ([edge.md](edge.md#footplate-through-the-link)); the listener refuses it when the proxy in front of the yard says the request came in plain. A call that came down the link plain lets the edge read those words; one that came sealed it cannot. Every list is an array, empty where there is nothing to say.

```
POST /call/ProviderStatus
{}

{
  "result": {
    "limits": [
      {
        "source": "aiquokka",
        "provider": "claude",
        "login": "ambient",
        "at": "2026-10-08T09:30:00Z",
        "plan": "Max",
        "windows": [
          {
            "label": "5h",
            "target_percent": 38,
            "used_percent": 46,
            "resets_at": "2026-10-08T09:30:00Z"
          },
          {
            "label": "weekly",
            "model": "Fable",
            "resets_at": "2026-10-08T09:30:00Z",
            "used": 38,
            "limit": 100
          }
        ],
        "unknown": ""
      },
      {
        "source": "aiquokka",
        "provider": "moonshot",
        "login": "ambient",
        "at": "2026-10-08T09:30:00Z",
        "plan": "",
        "windows": [],
        "unknown": "source aiquokka: limits command aiquokka-limits moonshot --json: exit status 1; its stderr ended: not logged in"
      }
    ],
    "kinds": [
      {
        "kind": "claude",
        "source": "aiquokka",
        "provider": "claude",
        "unknown": ""
      },
      {
        "kind": "codex",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of codex (a source with a limits key whose kinds list it: yardr source --help)"
      },
      {
        "kind": "grok",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of grok (a source with a limits key whose kinds list it: yardr source --help)"
      },
      {
        "kind": "kimi",
        "source": "aiquokka",
        "provider": "moonshot",
        "unknown": ""
      },
      {
        "kind": "opencode",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of opencode (a source with a limits key whose kinds list it: yardr source --help)"
      },
      {
        "kind": "pi",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of pi (a source with a limits key whose kinds list it: yardr source --help)"
      },
      {
        "kind": "agy",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of agy (a source with a limits key whose kinds list it: yardr source --help)"
      },
      {
        "kind": "copilot",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of copilot (a source with a limits key whose kinds list it: yardr source --help)"
      },
      {
        "kind": "kiro",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of kiro (a source with a limits key whose kinds list it: yardr source --help)"
      },
      {
        "kind": "muse",
        "source": "",
        "provider": "",
        "unknown": "no source of this yard says the limits of muse (a source with a limits key whose kinds list it: yardr source --help)"
      }
    ],
    "paused": [
      {
        "group": "grok-workers",
        "kind": "grok",
        "paused_limit": 3
      },
      {
        "group": "reviewers",
        "kind": "codex"
      }
    ],
    "signed_out": [
      {
        "kind": "codex",
        "at": "2026-10-08T09:30:00Z",
        "crew": "",
        "group": "reviewers"
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `limits` | array | the latest answer told of each provider under each login, by source, provider and login; none for a provider the daemon has told of no answer |
| `limits[].source` | string | the source of the yard that answered |
| `limits[].provider` | string | the provider as the source's file names it, which the `provider` of a `kinds` row is |
| `limits[].login` | string | whose login was read: `ambient` for the one the provider reads on the yard's machine, `env:` and a digest for a group's own, taken from the entries of its env file that carry its kind's login (`login_env` and `home_env` in the kind's harness file), which says nothing of what they hold. A group whose file sets none of them is read as `ambient` |
| `limits[].at` | time | when the daemon told this answer: when it last changed in one of the ways below, which is long ago for a provider that stays quiet, and not when it was last read |
| `limits[].plan` | string | the plan the provider names; empty where it names none, and for an answer that failed |
| `limits[].windows` | array | the provider's usage windows as it reported them; empty for an answer that failed |
| `limits[].windows[].label` | string | the provider's name for the window: `5h`, `weekly` |
| `limits[].windows[].model` | string, may be absent | the one model the window counts for, in the provider's words; absent for a window every model draws from |
| `limits[].windows[].used_percent` | number, may be absent | how far the window is used, as a percent; absent where the provider counts instead (`used` and `limit`) |
| `limits[].windows[].target_percent` | number, may be absent | the share of the window that has passed, where the provider says |
| `limits[].windows[].resets_at` | time, may be absent | when the window resets, where the provider says |
| `limits[].windows[].used` | number, may be absent | how much of the window is used, where the provider counts |
| `limits[].windows[].limit` | number, may be absent | how much the window allows, where the provider counts |
| `limits[].unknown` | string | why the provider gave no answer, in the words of its failure; empty for an answer |
| `kinds` | array | every harness kind, in display order |
| `kinds[].kind` | string | the harness kind |
| `kinds[].source` | string | the source of the yard that says the limits of the kind; empty where none does |
| `kinds[].provider` | string | the provider that source names for the kind, whose `limits` rows under the login `ambient` are the kind's; empty where no source says |
| `kinds[].unknown` | string | where no source says the limits of the kind, the words that say so; empty otherwise |
| `paused` | array | each group that starts agents and has a limit of 0, which claims no bead until its limit is raised and lets the sessions it has run on |
| `paused[].group` | string | the group |
| `paused[].kind` | string | the harness kind its agents are: the group's own, or the yard's default |
| `paused[].paused_limit` | number, may be absent | the limit `provider off` paused the group from, which `provider on` gives it back; absent where nothing is remembered, and on gives 1 ([groups.md](groups.md#a-provider-turned-off-and-on)) |
| `signed_out` | array | each harness kind whose sign-in was lost, by kind |
| `signed_out[].kind` | string | the harness kind |
| `signed_out[].at` | time | when its harness last stopped at its login screen |
| `signed_out[].crew` | string | the crew member whose session it was; empty for a bead's session |
| `signed_out[].group` | string | the group whose session it was; empty for a crew member's |

`limits` is what the daemon told, not what it reads now. The daemon asks a provider for its windows when a harness has stopped on a usage limit, at the reset it waited for and for a route that gates on them, and keeps each answer for a minute or five. It tells the store, as a `limits_read` event, only when what it read differs from what it last told: the first answer after it starts, the plan, which windows there are, a window used up or no longer, a window's reset, a window's used share moving into another step of five points (41% after 42% tells nothing, 46% does), and a failure beginning, ending or changing its words. A failed read has no plan and no windows, and its `unknown` says why. The latest 500 `limits_read` events are read, so a provider none of them names is not in `limits`. A login the daemon did not carry when it last started is left out unless it was told after that start, since one it no longer reads is told no more: the daemon says at each start which logins it carries, `ambient` and the login of each group of agents whose env file sets one, and a daemon from before it said so leaves every login in. What a source says of itself, the machine's load among it, is told by the same rule as a `source_read` event instead, in steps of ten points and not five, so that a load moving every few minutes does not push providers out of those 500: it has no row in `limits`, and [`Routes`](#routes) reads it.

`kinds` says which source and provider answer for a kind by what the yard's sources declare, as the daemon resolves one, and asks nothing: the row of `limits` with that `source` and `provider` under the login `ambient` is the kind's answer. A group whose own `provider` setting or env file reads another login is not mapped here. A kind no source declares has no source and no provider, and `unknown` says so.

`signed_out` reads the latest 500 `session_harness_error` and the latest 500 `login_led` events: a kind is listed while its latest `session_harness_error` of the reason `not_logged_in` is later than its latest `login_led` of the step `logged_in` or `logged_in_elsewhere`. The yard logs the first when a login it led is made. The daemon logs the second the first time a session of the kind is seen working after the error, so a login the operator makes by hand in another terminal, followed by `yardr bead release` or `yardr crew restart`, ends it too. A daemon that starts again takes up the kinds the events still list, so a session of the kind seen working ends the listing after a restart too.

### `ProviderStep`

Takes one step of one harness kind. `install` and `sign_in` file the yard's next card on the provider journal `yard-providers` and answer the journal bead handle and open ask seq; `off`, `on` and `remove` are the operator's own writes, done at once with no card, and answer what they did. It is the operator's device call. On the socket it takes `actor` as UninviteTeammate does, and on the listener the authenticated device user is the recipient and an `actor` in the body is ignored; a member's device and a credential with no device are answered as for a method the yard does not have. The yard is the asker of a card, never the calling operator. `requested_by` records the calling user and the filing carries the device as its audit. For `install` and a `sign_in` that files a card, the same open kind-and-step card is returned on replay and for another operator; only the first operator receives it. For those steps, dedupe precedes refusals about their current state; `off`, `on` and `remove` read no journal. `install` files a weighty card to install the harness pinned for this machine. Approval downloads the pinned file over https, checks its size and sha256, extracts its named archive member when specified, and runs any pinned installer arguments directly without a shell; the resulting executable must answer `--version`. It runs on the yard's machine, whichever operator device approved it, and is refused when the harness is already installed or has no pin for this system and architecture. `sign_in` files the yard's own ask `How should <label> sign in?`, one option per way of the kind (its login recipe's methods, then `API key` where it names a `login_env`), marks it on the journal's metadata as `harness_login_ask:<kind>`, and logs `login_led` `asked` there; the daemon takes the mark up and leads the login on the journal as it leads a crew member's ([crew.md](crew.md#the-yard-leads-a-harnesss-login)): the page and code asks or the `secret.harness` key ask, then the check. While a login of the kind is led, from Providers or for a crew session at its login screen, `sign_in` answers that lead's ask (on the crew member's journal for a seat's) and files nothing. `off` pauses every herdr group whose own kind, or the yard's default kind, is the kind, each remembering the limit it had (`paused_limit`), and sets each limit to 0. `on` gives each paused group of the kind its remembered limit back and clears it, and 1 to a group with nothing remembered. Neither takes `weighed`: each changes only group limits, as a save of a group's limit alone does ([`PutGroupSettings`](#putgroupsettings)), and each is the undo of the other, which the yard keeps no record of. `remove` deletes the operator's API key file of the kind and runs the harness's own logout (`logout` in its harness file) where it is installed; its groups stay paused and the harness stays installed. It cannot be undone, so it is refused without `weighed`, before it reads or deletes anything of the kind, in the words of a weighty card of the class outside. `off` and `on` are written as the operator, as a save of a group is, and each `group_set` they write says the device it came by (`via`). A call from the pane of a crew member or of a bead's agent on the socket is made as that member or session, whatever `actor` names: `off` and `on` are written as them, as a group's limit set there is, and `remove` is refused, as it is to anyone but the operator. A card the yard filed for one of them before it did them at once stays open and is approved as before, and a terminal files one with `yardr ask --run provider off <kind>` and `yardr ask --run harness logout <kind>`. The operator's device token goes with the request. A plain call down the link may expose it to the edge; if the edge says it came in plain HTTP, the listener refuses and warns that the token may have crossed in the clear, so remove and pair the device again. The listener otherwise takes the call only over https or from the yard's own machine, and down the edge link from a paired operator device.

| argument | type | |
|---|---|---|
| `kind` | string | the harness kind |
| `step` | string | the provider step: `install`, `sign_in`, `off`, `on` or `remove` |
| `actor` | string | who calls: the operator's name on the socket |
| `weighed` | bool | `true` once the person has seen that removing a sign-in cannot be undone and has passed the client's gate; left out, `false`, and `remove` is refused with `removing <label>'s sign-in is weighty (outside)`; no other step asks for it |

```
POST /call/ProviderStep
{"kind":"codex","step":"on","actor":"jo"}

{
  "result": {
    "bead": "",
    "ask": 0,
    "done": "group reviewers: limit 0 -\u003e 1"
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | string | the `yard-providers` journal handle of the card `install` or `sign_in` filed; empty for any other step |
| `ask` | number | the seq of the open ask on that journal; `0` for any other step |
| `done` | string, may be absent | for `off`, `on` and `remove`, what the step did, a line for each: `group <name>: limit <was> -> <is>` for each group `off` or `on` changed, and `deleted <file>` or `no API key file at <file>`, then `ran <logout>: <what it printed>` or `ran no logout`, for `remove`; absent for a card |

An unknown kind and an unsupported step are refused without doing or filing anything. Each refusal of `off`, `on` and `remove` is one line: `off` and `remove` while a crew member runs the kind (`Codex is run by crew porter: move them to another harness first`; `crew set <name> kind=<other>` moves one), `off` for a kind no group runs (`No group runs Codex: nothing to turn off`) or whose groups are all paused (`Codex is off already`), `on` for a kind no group runs (`No group runs Codex: make one in Build`) or none of whose groups is paused (`Codex is on already`), and `remove` while a group of the kind is not paused (`Codex is on: turn it off first`); a kind no group runs is off. `sign_in` is refused for a kind not installed on the yard's machine or with no way to sign in; after a replay, an existing open card is returned before that refusal. The approval of a card for `off` or `on` is refused as stale if the kind's group set, limits or remembered limits changed after filing, and one for `remove` if the key file appears or disappears, or its logout command changes. A card is marked `provider_step: {kind, step}` in its journal and ask context. Only an open ask the yard wrote is returned as the standing card, and a bead named `yard-providers` that the yard did not make as its journal refuses `install` and `sign_in`: any agent can make that bead, or put an ask on it, before the first step is asked. `off`, `on` and `remove` read no journal.

### `Line`

Reads one depot's line: every flow that governs the depot, the depot's own first and then one per type, with its stages in the flow's order, who serves each stage, its stage file and the prompts of its groups and of the crew, whole. A stage file carries the digest a save of it is held to and, where its `## Ask` section is broken, the warning of it; a store flow's also carries the text its latest save replaced, which the yard keeps in its `stage-history/` directory, so that one more save puts it back. A store flow that stands in front of a file of the depot's repository says which file it is, the source the repository is read at now and the command that points the depot back at it (`shadows`), whether or not anything differs, and where it differs from it (`differs_from_repo`, on the flow and on each stage whose file differs), compared as both stand now, so it does not say which side moved. It changes nothing. The representative route of a stage is the route a probe bead of the depot, of the flow's type (the default type where the flow has none) at the default priority with no labels reading as the operator's would take, answered whole; every other effective route of the stage stands behind it with its id, scope, filters and first group, so a stage whose labelled, urgent or another user's beads take a different rule shows that rule. A rule's scope is `this depot's own` where it names the depot and `yard-wide` where it names none: a yard-wide rule serves every depot with no own route of its match key. Each filter is named and shown as unset where it is unset: an empty `type` takes any type, empty `labels` no label, an empty `priority` any priority, and an empty `originator` the operator's beads alone. A prompt a card cannot carry says why, by the card's own rules, and one that cannot be read names the paths tried and fails nothing else; no env file path stands anywhere in the answer. It is the operator's to read: on the socket the operator's alone, and on the listener there for a device of the operator and for no other caller. A `cmd` and a prompt are the operator's to read alone, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)). A depot the yard has not is `not-found`.

| argument | type | |
|---|---|---|
| `depot` | string | the depot whose line is read |

```
POST /call/Line
{"depot":"yard"}

{
  "result": {
    "depot": "yard",
    "kind": "git",
    "flows": [
      {
        "name": "default",
        "type": "",
        "source": "store",
        "stages": [
          {
            "stage": "new",
            "next": ["shipped"],
            "outcomes": [
              {
                "name": "done",
                "to": "shipped"
              }
            ],
            "terminal": false,
            "route": {
              "id": "r-line-1",
              "scope": "yard-wide",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": ""
              },
              "chain": [
                {
                  "name": "builders",
                  "runner": "herdr",
                  "kind": "claude",
                  "model": "opus"
                }
              ],
              "limit": 5
            },
            "other_routes": [],
            "open": 4,
            "stage_file": {
              "path": "/home/jo/.yardr/flows/default/new.md",
              "text": "Build it.\n\n## Ask\nkind: choice\nquestion: Accept it?\ncontext:\n- Why.\ndone: Go.\nbacklog: No.\n",
              "digest": "1f133becd521c8adc74ad73c2f6a926ec99efd39eaf5c5c2fc19200ad09e2496",
              "warning": "/home/jo/.yardr/flows/default/new.md: ask line 9: flow default has no outcome backlog for stage new; outcomes: done"
            }
          },
          {
            "stage": "shipped",
            "next": ["merged"],
            "outcomes": [
              {
                "name": "done",
                "to": "merged"
              }
            ],
            "terminal": false,
            "route": {
              "id": "r-line-2",
              "scope": "yard-wide",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": "any"
              },
              "chain": [
                {
                  "name": "elders",
                  "runner": "manual",
                  "members": ["jo"]
                }
              ],
              "limit": 5
            },
            "other_routes": [],
            "open": 0,
            "stage_file": {
              "path": "/home/jo/.yardr/flows/default/shipped.md",
              "text": "Ship it, and say so.\n",
              "digest": "950c09583f9fb90529d247b7f6f9613595b81e03727556ca751882bbac7f4a77",
              "prior_digest": "9d10156792b2a1a19ef59bc674200f7a4f2cc37af274f220c6e2df5d1cdaf8cd",
              "prior_text": "Ship it.\n"
            }
          },
          {
            "stage": "merged",
            "next": [],
            "terminal": true,
            "other_routes": [],
            "open": 0
          }
        ]
      }
    ],
    "crew": [
      {
        "name": "prompt-missing",
        "prompt": {
          "path": "/home/jo/.yardr/roles/crew-missing.md",
          "text": "",
          "carriable": false,
          "why": "it does not stand as a regular file under the yard's home",
          "tried": ["/home/jo/.yardr/roles/crew-missing.md"],
          "error": "open /home/jo/.yardr/roles/crew-missing.md: no such file or directory"
        }
      },
      {
        "name": "prompt-reader",
        "prompt": {
          "path": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
          "source": "file",
          "found": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
          "text": "Keep the inbox.\n",
          "digest": "c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1",
          "carriable": true
        }
      },
      {
        "name": "signalman"
      },
      {
        "name": "yardmaster"
      }
    ]
  }
}
```

```
POST /call/Line
{"depot":"notes"}

{
  "result": {
    "depot": "notes",
    "kind": "dir",
    "flows": [
      {
        "name": "default",
        "type": "",
        "source": "repo (directory)",
        "directory": "/home/jo/notes",
        "stages": [
          {
            "stage": "inbox",
            "next": ["done", "limbo", "attic"],
            "terminal": false,
            "route": {
              "id": "r-line-1",
              "scope": "yard-wide",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": ""
              },
              "chain": [
                {
                  "name": "workers",
                  "runner": "herdr",
                  "kind": "claude",
                  "prompt": {
                    "path": "roles/worker.md",
                    "source": "depot",
                    "found": ".yardr/roles/worker.md",
                    "text": "Work the inbox.\n",
                    "carriable": false,
                    "why": "it is a relative path, read against each depot"
                  }
                }
              ],
              "limit": 2
            },
            "other_routes": [],
            "open": 0,
            "stage_file": {
              "path": ".yardr/flows/default/inbox.md",
              "text": "Take it in.\n",
              "digest": "4863b32e91356874111725cd74777ce9abdfb556e52914a23743baabaed7776b"
            }
          },
          {
            "stage": "done",
            "next": [],
            "terminal": true,
            "other_routes": [],
            "open": 0
          },
          {
            "stage": "limbo",
            "next": ["done"],
            "outcomes": [
              {
                "name": "done",
                "to": "done"
              }
            ],
            "terminal": false,
            "route": {
              "id": "r-line-2",
              "scope": "yard-wide",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": ""
              },
              "chain": [
                {
                  "name": "keepers",
                  "runner": "herdr",
                  "kind": "claude",
                  "prompt": {
                    "path": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
                    "source": "file",
                    "found": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
                    "text": "Keep the inbox.\n",
                    "digest": "c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1",
                    "carriable": true,
                    "tried": ["/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md"]
                  }
                }
              ],
              "limit": 1
            },
            "other_routes": [],
            "open": 0
          },
          {
            "stage": "attic",
            "next": ["done"],
            "outcomes": [
              {
                "name": "done",
                "to": "done"
              }
            ],
            "terminal": false,
            "other_routes": [],
            "open": 0,
            "warnings": ["stage attic has no route: beads there wait for a human"]
          }
        ]
      },
      {
        "name": "bugs",
        "type": "bug",
        "source": "store",
        "shadows": {
          "file": ".yardr/flows/type/bug.flow",
          "source": "repo (directory)",
          "back": "yardr depot source notes flow --type bug depot"
        },
        "differs_from_repo": true,
        "stages": [
          {
            "stage": "triage",
            "next": ["fixed"],
            "outcomes": [
              {
                "name": "done",
                "to": "fixed"
              }
            ],
            "terminal": false,
            "other_routes": [],
            "open": 0,
            "warnings": ["stage triage has no route: beads there wait for a human"],
            "stage_file": {
              "path": "/home/jo/.yardr/flows/bugs/triage.md",
              "text": "Find the cause, and write it down.\n",
              "digest": "8ca143c7a04e2e4636b762c748129a1a916aeb333cfee8b99b7a68bfe2f848f9"
            },
            "differs_from_repo": true
          },
          {
            "stage": "fixed",
            "next": [],
            "terminal": true,
            "other_routes": [],
            "open": 0
          }
        ]
      }
    ],
    "crew": [
      {
        "name": "prompt-missing",
        "prompt": {
          "path": "/home/jo/.yardr/roles/crew-missing.md",
          "text": "",
          "carriable": false,
          "why": "it does not stand as a regular file under the yard's home",
          "tried": ["/home/jo/.yardr/roles/crew-missing.md"],
          "error": "open /home/jo/.yardr/roles/crew-missing.md: no such file or directory"
        }
      },
      {
        "name": "prompt-reader",
        "prompt": {
          "path": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
          "source": "file",
          "found": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
          "text": "Keep the inbox.\n",
          "digest": "c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1",
          "carriable": true
        }
      },
      {
        "name": "signalman"
      },
      {
        "name": "yardmaster"
      }
    ]
  }
}
```

```
POST /call/Line
{"depot":"linegit"}

{
  "result": {
    "depot": "linegit",
    "kind": "git",
    "flows": [
      {
        "name": "default",
        "type": "",
        "source": "repo@abcdef0",
        "stages": [
          {
            "stage": "draft",
            "next": ["review", "draft", "parked", "ask"],
            "outcomes": [
              {
                "name": "done",
                "to": "review"
              },
              {
                "name": "changes",
                "to": "draft",
                "max": 2,
                "then": "parked"
              },
              {
                "name": "question",
                "to": "ask"
              }
            ],
            "terminal": false,
            "route": {
              "id": "r-line-1",
              "scope": "this depot's own",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": ""
              },
              "chain": [
                {
                  "name": "line-builder",
                  "when": "Weekly\u003c80",
                  "runner": "herdr",
                  "kind": "claude",
                  "prompt": {
                    "path": "roles/builder.md",
                    "source": "depot",
                    "found": ".yardr/roles/builder.md",
                    "commit": "0123456789abcdef0123456789abcdef01234567",
                    "text": "Build from the repository.\n",
                    "carriable": false,
                    "why": "it is a relative path, read against each depot"
                  }
                },
                {
                  "name": "line-missing",
                  "when": "5h\u003c90",
                  "runner": "herdr",
                  "kind": "claude",
                  "prompt": {
                    "path": "roles/missing.md",
                    "text": "",
                    "carriable": false,
                    "why": "it is a relative path, read against each depot",
                    "tried": ["main:.yardr/roles/missing.md", "/home/jo/.yardr/roles/missing.md"],
                    "error": "read /home/jo/.yardr/roles/missing.md: is a directory"
                  }
                }
              ],
              "limit": 2
            },
            "other_routes": [
              {
                "id": "r-line-2",
                "scope": "this depot's own",
                "filters": {
                  "type": "task",
                  "labels": ["eyes"],
                  "priority": "P0-P1",
                  "originator": "any"
                },
                "group": "line-builder"
              }
            ],
            "open": 0,
            "stage_file": {
              "path": ".yardr/flows/default/draft.md",
              "text": "Prepare the draft.\n",
              "digest": "233cbac407020773ce35d86e7b5495c7d408d91bf38999c1208e1b25636e9de1"
            }
          },
          {
            "stage": "review",
            "next": ["done"],
            "outcomes": [
              {
                "name": "done",
                "to": "done"
              }
            ],
            "terminal": false,
            "route": {
              "id": "r-line-3",
              "scope": "this depot's own",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": "any"
              },
              "chain": [
                {
                  "name": "line-script",
                  "when": "machine.load\u003c80",
                  "runner": "exec",
                  "cmd": "scripts/fallback --fast"
                }
              ],
              "limit": 1
            },
            "other_routes": [],
            "open": 0
          },
          {
            "stage": "parked",
            "next": [],
            "terminal": true,
            "route": {
              "id": "r-line-4",
              "scope": "this depot's own",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": ""
              },
              "chain": [
                {
                  "name": "line-missing",
                  "runner": "herdr",
                  "kind": "claude",
                  "prompt": {
                    "path": "roles/missing.md",
                    "text": "",
                    "carriable": false,
                    "why": "it is a relative path, read against each depot",
                    "tried": ["main:.yardr/roles/missing.md", "/home/jo/.yardr/roles/missing.md"],
                    "error": "read /home/jo/.yardr/roles/missing.md: is a directory"
                  }
                }
              ],
              "limit": 1
            },
            "other_routes": [],
            "open": 0
          },
          {
            "stage": "ask",
            "next": ["done"],
            "outcomes": [
              {
                "name": "done",
                "to": "done"
              }
            ],
            "terminal": false,
            "route": {
              "id": "r-line-5",
              "scope": "this depot's own",
              "filters": {
                "type": "",
                "labels": [],
                "priority": "",
                "originator": "any"
              },
              "chain": [
                {
                  "name": "line-peer",
                  "runner": "peer",
                  "yard": "north"
                }
              ],
              "limit": 1
            },
            "other_routes": [],
            "open": 0
          },
          {
            "stage": "done",
            "next": [],
            "terminal": true,
            "other_routes": [],
            "open": 0
          }
        ]
      }
    ],
    "crew": [
      {
        "name": "prompt-missing",
        "prompt": {
          "path": "/home/jo/.yardr/roles/crew-missing.md",
          "text": "",
          "carriable": false,
          "why": "it does not stand as a regular file under the yard's home",
          "tried": ["/home/jo/.yardr/roles/crew-missing.md"],
          "error": "open /home/jo/.yardr/roles/crew-missing.md: no such file or directory"
        }
      },
      {
        "name": "prompt-reader",
        "prompt": {
          "path": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
          "source": "file",
          "found": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
          "text": "Keep the inbox.\n",
          "digest": "c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1",
          "carriable": true
        }
      },
      {
        "name": "signalman"
      },
      {
        "name": "yardmaster"
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `depot` | string | the depot |
| `kind` | string | the depot's kind: `git` or `dir` |
| `flows` | array | the flows governing the depot, its own first, then one per type |
| `flows[].name` | string | the flow's name |
| `flows[].type` | string | the bead type the flow governs; `""` for the depot's own |
| `flows[].source` | string | `repo@<commit>` for a git depot's repository flow, `repo (directory)` for a dir depot's directory flow, `pack <name>` for a line-managed store flow, `store` for any other store flow |
| `flows[].directory` | string, may be absent | the directory a dir depot's directory flow was read from; absent on any other flow |
| `flows[].shadows` | object, may be absent | the repository file this store flow stands in front of, the source it was read at now, and the command that points the depot back at it; absent on a repository flow and on a store flow that shadows nothing |
| `flows[].shadows.file` | string | the file as the depot's repository names it: `.yardr/flows/default.flow` for the depot's own flow, `.yardr/flows/type/<type>.flow` for a type's, or the named flow file a type's copy was made from |
| `flows[].shadows.source` | string | where the repository is read now, as `source` says it of a repository flow: `repo@<commit>` for a git depot, `repo (directory)` for a dir depot; it moves with the base, and is kept nowhere |
| `flows[].shadows.back` | string | the command that points the depot's flow, or its type's, back at the repository: for a type whose flow stands in front of a named flow of the repository (the depot's own `default.flow` among them), the pointer back at that flow (`yardr depot flow <depot> --type <type> <flow>`, as `flow copy-repo` answers it for a copy); empty where a store flow of that name stands in front of the file, since a pointer to the name would lead to it, so that flow has to be removed or renamed first; and for any other flow the clearing of its pointer (`yardr depot source <depot> flow [--type <type>] depot`). It is read off the file the flow stands in front of and does not say what a pointer led to before a copy, which the yard keeps no record of |
| `flows[].differs_from_repo` | bool, may be absent | `true` where a flow in the store reads other than the files of the depot's repository it stands in front of, compared as both stand now: its stages and transitions, the file of one of its stages, a flow file there that does not parse, or, for the depot's own flow, a type's file there that no pointer of its own answers for. It does not say which side moved, since the yard records nothing of what a copy was made from. Absent where nothing differs, on a repository flow and on a store flow that stands in front of no file |
| `flows[].stages` | array | the stages in the flow's order |
| `flows[].stages[].stage` | string | the stage |
| `flows[].stages[].next` | array of string | the stages a bead in it may move to, in the flow's order; empty where the flow allows none |
| `flows[].stages[].outcomes` | array, may be absent | how work in the stage can end, as the flow offers it; absent where it offers none |
| `flows[].stages[].outcomes[].name` | string | the outcome's name |
| `flows[].stages[].outcomes[].to` | string | the stage it sends the bead to |
| `flows[].stages[].outcomes[].max` | number, may be absent | how many rounds back to `to` this outcome allows; absent where there is no limit |
| `flows[].stages[].outcomes[].then` | string, may be absent | the stage it sends the bead to once `max` rounds are used; absent where there is no limit |
| `flows[].stages[].terminal` | bool | whether entering the stage closes the bead |
| `flows[].stages[].route` | object, may be absent | the stage's representative route, whole; absent where no route serves the stage, which `warnings` then says |
| `flows[].stages[].route.id` | string | the route's id |
| `flows[].stages[].route.scope` | string | `this depot's own` or `yard-wide` |
| `flows[].stages[].route.filters.type` | string | the bead type it takes; `""` takes any |
| `flows[].stages[].route.filters.labels` | array of string | every label a bead must have; empty takes none in particular |
| `flows[].stages[].route.filters.priority` | string | `P0-P1`, `P0`, or `""` for any priority |
| `flows[].stages[].route.filters.originator` | string | the user whose beads it takes; `""` takes the operator's alone, `any` every originator's |
| `flows[].stages[].route.chain` | array | the route's groups in order, each with its quota condition where it carries one (`when`, absent where it always holds) |
| `flows[].stages[].route.chain[].name` | string | the group |
| `flows[].stages[].route.chain[].when` | string, may be absent | the quota condition for this group in the chain; absent where it always holds |
| `flows[].stages[].route.chain[].runner` | string | `herdr`, `exec`, `manual` or `peer` |
| `flows[].stages[].route.chain[].cmd` | string, may be absent | an exec group's command, whole; absent on any other runner |
| `flows[].stages[].route.chain[].kind` | string, may be absent | a herdr group's kind, as its sessions start; absent on any other runner and where neither the group nor the yard names one |
| `flows[].stages[].route.chain[].model` | string, may be absent | a herdr group's model; absent where it names none |
| `flows[].stages[].route.chain[].yard` | string, may be absent | the linked yard for a peer group; absent on any other runner |
| `flows[].stages[].route.chain[].members` | array of string, may be absent | a manual group's members; absent on any other runner, and where none are listed anyone may move a bead on |
| `flows[].stages[].route.chain[].prompt` | object, may be absent | a herdr group's prompt where its config names one; absent otherwise |
| `flows[].stages[].route.chain[].prompt.path` | string | the prompt file as the config names it |
| `flows[].stages[].route.chain[].prompt.source` | string, may be absent | `depot`, `home`, `pack <name>` for a line's installed copy, or `file` for a file as it stands; absent where the prompt was not found |
| `flows[].stages[].route.chain[].prompt.found` | string, may be absent | where the text was found: relative to the depot's root for a file of the depot, else absolute; absent where none was |
| `flows[].stages[].route.chain[].prompt.commit` | string, may be absent | the depot base commit the prompt was read at; absent where it was read from elsewhere or a directory |
| `flows[].stages[].route.chain[].prompt.text` | string | the prompt whole; `""` where it cannot be read, which `tried` and `error` then say |
| `flows[].stages[].route.chain[].prompt.digest` | string, may be absent | the digest a yard-written prompt file is named by, in hex; for any other prompt a card can carry, the SHA-256 of its text: what a save by `PutPrompt` is held to; absent otherwise |
| `flows[].stages[].route.chain[].prompt.carriable` | bool | whether a card can carry the prompt whole |
| `flows[].stages[].route.chain[].prompt.why` | string, may be absent | why a card cannot carry it, by the card's own rules; absent where it can |
| `flows[].stages[].route.chain[].prompt.tried` | array of string, may be absent | the paths the lookup tried, in order; an unreadable prompt names every path whose read failed; absent where none were tried |
| `flows[].stages[].route.chain[].prompt.error` | string, may be absent | why the lookup could not read the prompt; absent where it could |
| `flows[].stages[].route.limit` | number, may be absent | the first group's seat limit, `0` pausing the group; absent where the first group is not in the yard's groups |
| `flows[].stages[].other_routes` | array | every other effective route serving the stage, each with its `id`, `scope` and `filters` as the representative's, and its `group`, the chain's first group |
| `flows[].stages[].other_routes[].id` | string | the route's id |
| `flows[].stages[].other_routes[].scope` | string | `this depot's own` or `yard-wide` |
| `flows[].stages[].other_routes[].filters` | object | the route's filters, with each unset one shown |
| `flows[].stages[].other_routes[].filters.type` | string | the bead type it takes; `""` takes any |
| `flows[].stages[].other_routes[].filters.labels` | array of string | every label a bead must have; empty takes none in particular |
| `flows[].stages[].other_routes[].filters.priority` | string | `P0-P1`, `P0`, or `""` for any priority |
| `flows[].stages[].other_routes[].filters.originator` | string | the user whose beads it takes; `""` takes the operator's alone, `any` every originator's |
| `flows[].stages[].other_routes[].group` | string | the chain's first group |
| `flows[].stages[].open` | number | the open beads in the stage that this flow governs, counted once and split by no rule |
| `flows[].stages[].warnings` | array, may be absent | why beads in the stage wait, as `flow show` prints them; absent where nothing waits so |
| `flows[].stages[].stage_file` | object, may be absent | the stage's file where it has one; absent where it has none |
| `flows[].stages[].stage_file.path` | string | the file, as `flow show` names it |
| `flows[].stages[].stage_file.text` | string | the file whole |
| `flows[].stages[].stage_file.digest` | string | the SHA-256 of `text` in lower case hex, as `sha256sum` prints it: what a save of the file is held to (`--digest` of `yardr flow set-stage`) |
| `flows[].stages[].stage_file.prior_digest` | string, may be absent | the SHA-256 of the text the latest save of a store flow's stage file replaced (a `yardr flow copy-repo` that wrote over the file counts as one), which the yard keeps (`<home>/stage-history/<sha256>`); absent where that save created the file, where the kept text is gone, is not what its name says or is longer than 32 KiB, and on a flow of a depot's repository |
| `flows[].stages[].stage_file.prior_text` | string, may be absent | that text whole, as `yardr flow set-stage <flow> <stage> -f <home>/stage-history/<sha256>` puts it back; absent where `prior_digest` is |
| `flows[].stages[].stage_file.warning` | string, may be absent | where the file's `## Ask` section is broken, as `<path>: <why>`, which `yardr flow show` warns of too; a save is never refused for it; absent where it is not |
| `flows[].stages[].differs_from_repo` | bool, may be absent | `true` where the stage file of a store flow, or its lack of one, differs from the repository's file for the stage, byte for byte (a file with nothing in it is none); absent where it does not, and on a repository flow |
| `crew` | array | the crew members, each with its prompt where its config names one (as a stage's prompt says it); a member with none carries its name alone |
| `crew[].name` | string | the crew member |
| `crew[].prompt` | object, may be absent | the crew member's prompt where its config names one; absent otherwise |
| `crew[].prompt.path` | string | the prompt file as the config names it |
| `crew[].prompt.source` | string, may be absent | `depot`, `home`, `pack <name>` for a line's installed copy, or `file` for a file as it stands; absent where the prompt was not found |
| `crew[].prompt.found` | string, may be absent | where the text was found: relative to the depot's root for a file of the depot, else absolute; absent where none was |
| `crew[].prompt.text` | string | the prompt whole; `""` where it cannot be read, which `tried` and `error` then say |
| `crew[].prompt.digest` | string, may be absent | the digest a yard-written prompt file is named by, in hex; for any other prompt a card can carry, the SHA-256 of its text: what a save by `PutPrompt` is held to; absent otherwise |
| `crew[].prompt.carriable` | bool | whether a card can carry the prompt whole |
| `crew[].prompt.why` | string, may be absent | why a card cannot carry it, by the card's own rules; absent where it can |
| `crew[].prompt.tried` | array of string, may be absent | the prompt path the crew read; present where that file could not be read |
| `crew[].prompt.error` | string, may be absent | why the lookup could not read the prompt; absent where it could |

### `ReadyStages`

Lists every reusable, non-terminal stage of every line this yard knows, in name order. Each imported record of a line name stands once, with the most recently applied record winning, and each embedded line whose name no record imported stands after it. A record whose source directory cannot be read is listed with `error` and no stages. The optional `type` filters the mapped stage type: `ai` for herdr, `human` for manual or ungrouped, `script` for exec and `peer` for peer. `stage_file` is the stage's ask/template text; `group.prompt` is the separate role text of the line's group. `group.card` says whether a run ask's `group add` card can carry the group. It changes nothing and is the operator's to read.

| argument | type | |
|---|---|---|
| `type` | string, may be absent | return only stages mapped to `ai`, `human`, `script`, or `peer`; left out for every type |

```
POST /call/ReadyStages
{"type":"ai"}

{
  "result": [
    {
      "flow": "default",
      "flow_type": "",
      "group": {
        "card": true,
        "cmd": "",
        "kind": "",
        "name": "builders",
        "prompt": "",
        "prompt_error": "permission denied",
        "runner": "herdr"
      },
      "line": "starter",
      "outcomes": ["done", "question"],
      "source": "embedded in yardr",
      "stage": "new",
      "stage_file": "A builder implements the bead here.\n",
      "type": "ai"
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].line` | string | the line name |
| `[].source` | string | the source text, as line list prints it |
| `[].flow` | string | the flow name |
| `[].flow_type` | string | the bead type of a typed flow, or empty |
| `[].stage` | string | the non-terminal stage name |
| `[].type` | string | `ai`, `human`, `script`, or `peer` |
| `[].outcomes` | array of string | outcome names only |
| `[].stage_file` | string | the stage's ask/template text, or empty |
| `[].group` | object, may be absent | the line's group for the stage; absent for a stage with no group |
| `[].group.name` | string | the group name |
| `[].group.runner` | string | `herdr`, `manual`, `exec`, or `peer` |
| `[].group.kind` | string | the herdr group's kind, falling back to the yard default; empty if neither is set |
| `[].group.prompt` | string | the group's role text; empty where absent or unreadable |
| `[].group.prompt_error` | string, may be absent | why the prompt could not be read; absent when it could or none is named |
| `[].group.cmd` | string | the command for an exec group, or empty |
| `[].group.card` | bool | whether `group add` as a run ask can carry the group |

### `Prime`

Reads what a crew member's session is given at prime from files and settings, as `yardr prime --crew` prints it: the member's role file, whole, with the path it was read from (a relative `prompt` is read under the member's `dir`); what the prime says of the operator; the titles of the memories it lists; and, for each depot, the rules files its checkout carries. It changes nothing. The role is the file as the session reads it, trimmed, with a `## First run` section replaced by one line once the yard's setup is done, exactly as the prime has it; a member whose config names no `prompt` has no role, and a `prompt` that cannot be read fails the call as it fails the prime. The operator part is the prime's: the style the operator chose with what it asks of an agent, and their note, absent on a yard with neither. The memories are the member's own and the yard's, the 20 most recently written, newest first, with how many that leaves out: a title is shown and a memory's body never is, so what a memory keeps stays in the yard. A depot's rules are its `AGENTS.md` and then its `CLAUDE.md` where they stand at the root of its checkout as regular files, a link followed only while it stays inside the checkout, each at most 1 MiB; a depot with none, or whose checkout is gone, lists `rules` empty and is no error. `.yardr/depot.md` is not a rules file here: it describes how the yard works the depot, and a brief carries it. The session's own state (its handoff, inbox, timers and asks) is not here. A role and a rules file are the operator's to read, so on the socket it is the operator's alone, and no device is served it: the listener answers it as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike. A crew member the yard has not is `not-found`.

| argument | type | |
|---|---|---|
| `crew` | string | the crew member whose prime is read: the name `yardr prime --crew` takes |

```
POST /call/Prime
{"crew":"dispatcher"}

{
  "result": {
    "role": {
      "path": "/home/jo/.yardr/crew/dispatcher/roles/dispatcher.md",
      "text": "# Dispatcher\n\nKeep the signals clear."
    },
    "operator": {
      "name": "jo",
      "style": "show",
      "label": "Show me",
      "tells": "Explain briefly what you do. Show the command you run. Ask when there is a decision to make.",
      "note": "I read diffs, not prose"
    },
    "memories": [
      {
        "id": "mem-freeze",
        "title": "The signal box is closed for the freeze",
        "scope": "crew:dispatcher",
        "expires": "2026-10-08T09:30:00Z",
        "updated_at": "2026-10-08T09:30:00Z"
      },
      {
        "id": "mem-lamps",
        "title": "Lamps are lit at dusk",
        "scope": "all",
        "updated_at": "2026-10-08T09:30:00Z"
      }
    ],
    "memories_omitted": 0,
    "depots": [
      {
        "name": "drafts",
        "rules": []
      },
      {
        "name": "linegit",
        "rules": []
      },
      {
        "name": "notes",
        "rules": [
          {
            "path": "/home/jo/notes/AGENTS.md",
            "text": "# Notes\n\nKeep the inbox empty.\n"
          },
          {
            "path": "/home/jo/notes/CLAUDE.md",
            "text": "@AGENTS.md\n"
          }
        ]
      },
      {
        "name": "yard",
        "rules": []
      }
    ]
  }
}
```

| field of the result | type | |
|---|---|---|
| `role` | object, may be absent | the member's role file as its session reads it; absent where its config names no `prompt` |
| `role.path` | string | the file the role was read from: the `prompt` as the config names it, under the member's `dir` where it is relative |
| `role.text` | string | the role, trimmed, with its `## First run` section replaced by one line where the yard's setup is done |
| `operator` | object, may be absent | what a prime says about the operator; absent on a yard with neither `operator_style` nor `operator_note` set |
| `operator.name` | string | the operator, as the `operator` setting names them; where it is unset, the server's login name, else `operator` |
| `operator.style` | string, may be absent | the `operator_style` setting: `guide`, `show`, `work` or `report`; absent when only the note is set |
| `operator.label` | string, may be absent | the answer the style stands for, as the onboarding words it; absent with the style |
| `operator.tells` | string, may be absent | what the style asks of an agent, as the prime tells it; absent with the style |
| `operator.note` | string, may be absent | the `operator_note` setting, trimmed; absent where none is set |
| `memories` | array | the titles of the memories the prime lists for the member, newest first |
| `memories[].id` | string | the memory's id, which `Bead` reads whole |
| `memories[].title` | string | the memory's title |
| `memories[].scope` | string | `all`, or `crew:<name>` for the member's own |
| `memories[].expires` | time, may be absent | when the memory retires itself; absent for one that never does |
| `memories[].updated_at` | time | when the memory was last written: the order the list is in |
| `memories_omitted` | number | how many more memories the member has than the 20 listed |
| `depots` | array | every depot of the yard, by name |
| `depots[].name` | string | the depot |
| `depots[].rules` | array | the depot's rules files, `AGENTS.md` first; empty where its checkout has none |
| `depots[].rules[].path` | string | the file: the depot's `path` and the file's name |
| `depots[].rules[].text` | string | the file whole |

### `Teammates`

The yard's teammates: one row per address of the standing `web_jwt_users` mapping, each with its yard user name, role, email, who invited them and when, and their devices with last use. A row with devices is paired; a row without is waiting. Whether anyone signed in over the edge's web door is not told: nothing at the yard records it. It is the operator's to read: on the socket it is an operator-class call, refused from a bead agent's or crew member's pane, and on the listener it is there for a device of the operator and for no other caller, since the mapping is theirs. It changes nothing, but the operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).

```
POST /call/Teammates
{}

{
  "result": [
    {
      "name": "hal",
      "role": "member",
      "email": "hal@example.net",
      "invited_by": "jo",
      "invited_at": "2026-10-08T09:30:00Z",
      "devices": []
    },
    {
      "name": "sam",
      "role": "member",
      "email": "sam@example.net",
      "invited_by": "jo",
      "invited_at": "2026-10-08T09:30:00Z",
      "devices": [
        {
          "name": "tablet",
          "last_used": "2026-10-08T09:30:00Z"
        }
      ]
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].name` | string | the teammate's yard user name |
| `[].role` | string | their role: `operator` or `member` |
| `[].email` | string | the mapped address they sign in with at the edge |
| `[].invited_by` | string | who invited them |
| `[].invited_at` | time | when they were invited |
| `[].devices` | array | their devices, by name; empty while none is paired |
| `[].devices[].name` | string | the device's name |
| `[].devices[].last_used` | time, may be absent | when it last made a call, sealed or plain; absent on a device never used |

A mapped address with no user record stands in no row.

### `UninviteTeammate`

Files the removal of a teammate: the run ask `user uninvite <user>` on a new bead, addressed to the yard's operator. It files the ask and no more: approval, the edge-first removal and the retry are the card's built path, and approving from the same device uses `ApproveAsk`. It refuses a user the yard has not, one no mapping names, and the caller's own user. On the socket it files as its actor; on the listener it is there for a device of the operator and for no other caller, and the actor is the device's user or left out. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).

| argument | type | |
|---|---|---|
| `user` | string | the teammate whose removal is filed |
| `actor` | string | who files: the operator's name on the socket; a device calls as its user |

```
POST /call/UninviteTeammate
{"user":"sam","actor":"jo"}

{
  "result": {
    "bead": "yd-uninvite",
    "ask": 106
  }
}
```

| field of the result | type | |
|---|---|---|
| `bead` | string | the new bead the ask stands on |
| `ask` | number | the ask's seq on its bead |

The bead and the ask are one write: the removal is filed on a new bead, or neither. When the call ends without a reply (the server went away), a client cannot know which: say "the yard did not answer; read the queue again", never "filed", and read `UserAsks` again.

### `DevicePairOpen`

Opens a pairing for one device of one user, the opening `yardr user device pair <user> <device>` makes: the reply's code is good for 10 minutes and for one device, and 5 wrong codes end the pairing. A yard has one such pairing open at a time: opening while one lives, for a user the yard has not, or for a device the user has, is refused. It is the operator's to open: on the socket its Admin class refuses a bead's agent's pane, and the store's ActAddDevice gate refuses anyone but the operator, whatever `actor` says. A device token never opens a pairing: on the listener the call is answered as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike.

| argument | type | |
|---|---|---|
| `user` | string | the user the pairing is for |
| `name` | string | the device's name |
| `actor` | string | who opens: the operator's name |

```
POST /call/DevicePairOpen
{"user":"sam","name":"laptop","actor":"jo"}

{
  "result": {
    "user": "sam",
    "device": "laptop",
    "state": "open",
    "expires": "2026-10-08T09:30:00Z",
    "code": "K7QM-2XPD"
  }
}
```

| field of the result | type | |
|---|---|---|
| `user` | string | the user the pairing is for |
| `device` | string | the device's name |
| `state` | string | `open` |
| `code` | string | the code the device calls with, as `yardr user device pair` shows it |
| `expires` | time | when the code runs out |

When the call ends without a reply (the server went away), a client cannot know whether the pairing opened: say "the yard did not answer; read the pairing again", never "open", and read `DevicePairState` again.

### `DevicePairState`

Reads a directly opened device pairing back, so a window reopened shows the same pairing again: the device, the code as it was shown when it opened, when it runs out, and the QR string a phone scans in place of typing. The QR string is `<address>#<code>#<yard>`, the yard's `edge` address with its handle/name there, and the yard's channel public key as its fourth field where the yard has a channel key; with no edge setting the yard names no address and `qr` is empty, and the code is given where it is asked for. A pairing opened by approving a run ask is not read back here: its code is returned only in that approval's `AskApproved.Pairing` result. With no readable pairing the error is `not-found`. It is the operator's to read: on the socket its Operator class refuses agent and crew panes. A device token never opens a pairing: on the listener the call is answered as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike.

```
POST /call/DevicePairState
{}

{
  "result": {
    "user": "sam",
    "device": "laptop",
    "state": "open",
    "expires": "2026-10-08T09:30:00Z",
    "code": "K7QM-2XPD",
    "qr": "https://edge.example.com#K7QM-2XPD#jo/edgeyard"
  }
}
```

| field of the result | type | |
|---|---|---|
| `user` | string | the user the pairing is for |
| `device` | string | the device's name |
| `state` | string | `open` |
| `code` | string | the code the device calls with, as it was shown when it opened |
| `expires` | time | when the code runs out |
| `qr` | string | what a QR code of the pairing holds: `<address>#<code>#<yard>`, and the yard's channel public key as a fourth field where the yard has one; empty while the yard is connected to no edge |

### `DevicePairClose`

Ends the yard's open device pairing, as `yardr user device pair --end` does: nothing is added, and the code is good for nothing then. With no pairing open the error is `not-found`. It is the operator's to end: on the socket its Operator class refuses agent and crew panes, and the store's ActEndDevicePairing gate refuses anyone but the operator, whatever `actor` says. A device token never opens a pairing: on the listener the call is answered as a method the yard does not have, to a device of the operator too, and down the yard link from the edge alike.

| argument | type | |
|---|---|---|
| `actor` | string | who ends it: the operator's name |

```
POST /call/DevicePairClose
{"actor":"jo"}

{
  "result": {
    "user": "sam",
    "device": "laptop",
    "state": "ended",
    "expires": "2026-10-08T09:30:00Z"
  }
}
```

| field of the result | type | |
|---|---|---|
| `user` | string | the user the pairing was for |
| `device` | string | the device's name |
| `state` | string | `ended` |
| `expires` | time | when the code would have run out |

### `TelemetryShow`

Reads what `yardr telemetry show` prints: the switch, the install id, and the exact next request the daemon would send from the current state, without sending it or advancing anything. The request is the sending-day runtime snapshot with the eligible completed source days in the batch; `source_days` holds those days, oldest first, and is absent while none are eligible — a grant counts from tomorrow on, so a yard that turned on today has none yet. The request carries the shared project's public, write-only key as `api_key`, which the example does not print. It is the operator's to read: on the socket its Operator class keeps it from agent and crew panes; on the listener it is there for a device of the operator and for no other caller, since the id groups the yard's events across time. It changes nothing, but the id and the operator's device token go with the reply and the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list. As a device call it is never served down the yard link from the edge; the hosted browser uses the separate `web` link.

```
POST /call/TelemetryShow
{}

{
  "result": {
    "install_id": "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
    "telemetry": "on",
    "since": "2026-10-08",
    "sending_day": "2026-10-08",
    "hosted": false,
    "request": {
      "batch": [
        {
          "event": "yardr_daily",
          "distinct_id": "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
          "timestamp": "2026-10-08T09:30:00Z",
          "uuid": "0e3c8b2a-1432-4a51-9f39-1bc7a1b1d001",
          "properties": {
            "$geoip_disable": true,
            "$process_person_profile": true,
            "os": "darwin",
            "telemetry_age_days": 0,
            "version": "development"
          }
        },
        {
          "event": "yardr_crew_day",
          "distinct_id": "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
          "timestamp": "2026-10-08T09:30:00Z",
          "uuid": "451d5fc1-4a12-4c20-9d7b-1f9df88ca004",
          "properties": {
            "$geoip_disable": true,
            "$process_person_profile": true,
            "hosted": false,
            "kind": "claude",
            "model": "opus",
            "running_crew_sessions": 1
          }
        },
        {
          "event": "yardr_crew_day",
          "distinct_id": "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
          "timestamp": "2026-10-08T09:30:00Z",
          "uuid": "f481958d-ea90-4a3c-8ed7-0a1ff35af004",
          "properties": {
            "$geoip_disable": true,
            "$process_person_profile": true,
            "hosted": false,
            "kind": "claude",
            "model": "sonnet",
            "running_crew_sessions": 1
          }
        }
      ]
    }
  }
}
```

| field of the result | type | |
|---|---|---|
| `install_id` | string, may be absent | the yard's random install id, as PostHog sees it; absent while none is minted. This id is pseudonymous, not anonymous: anyone the operator gives it to can find this yard's events |
| `telemetry` | string | `on` or `off` |
| `since` | string, may be absent | the UTC date of the latest consent grant; absent while none was given |
| `sending_day` | string | the UTC day the batch is built for |
| `hosted` | bool | whether the yard is a hosted one, which sends no daily snapshot |
| `request` | object or null | the exact next request; null when there is no batch to send, and `no_batch` says why |
| `request.batch[].event` | string | `yardr_daily`, `yardr_harness_day`, `yardr_crew_day` or `yardr_failure_day` |
| `request.batch[].distinct_id` | string | the install id again, as PostHog's `distinct_id` |
| `request.batch[].timestamp` | time | the event's day marker: midnight UTC on the sending day for a snapshot, noon UTC on the source day for a count, or the consent grant where it was given that day |
| `request.batch[].uuid` | string | the event's stable id, derived from the install id, the event, the day and its dimensions: rebuilding the same event keeps it, so a retried batch deduplicates |
| `request.batch[].properties` | object | the event's allow-listed properties: counts and fixed names only, never a bead, an error's words or an actor's name |
| `request.batch[].properties.$process_person_profile` | bool | always `true`: the id-only person profile the deletion path removes |
| `request.batch[].properties.$geoip_disable` | bool | always `true`: the project adds no GeoIP location to the event |
| `request.batch[].properties.version` | string, may be absent | a daily's release tag, or `development` for any build without one; on a daily alone |
| `request.batch[].properties.os` | string, may be absent | a daily's `darwin`, `linux`, `windows` or `other`; on a daily alone |
| `request.batch[].properties.telemetry_age_days` | number, may be absent | a daily's whole UTC days from first consent through the sending day; on a daily alone |
| `request.batch[].properties.kind` | string, may be absent | a harness, crew or failure day's harness kind, or the failure kind `gave_up`, `held` or `landing_failed`; on those alone |
| `request.batch[].properties.model` | string, may be absent | a harness or crew day's model id, `other` for one the harness file does not offer, `default` for the harness's own; on those alone |
| `request.batch[].properties.running_crew_sessions` | number, may be absent | a crew day's live sessions of the pair; on a crew day alone |
| `request.batch[].properties.hosted` | bool, may be absent | whether the yard is a hosted one, from the setting on the sending day; on a harness, crew or failure day alone |

When there is no batch `request` is null and `no_batch` says why: `off` until telemetry is enabled, `attempted` until the next UTC day, `empty` where a hosted yard has nothing to send, `no-id` where the setting stands on with no install id. A harness day carries `sessions_claimed` beside `kind`, `model` and `hosted`, and a failure day `count` beside its `kind` and `hosted`; the example's batch holds a daily and two crew days, since the yard turned on today.

### `TelemetrySet`

Turns telemetry on or off, as `yardr telemetry on` and `off` do: through the same functions, so consent bookkeeping (`eligible_from`, grant and withdrawal times) is the same however the switch is turned. On mints the install id first when none exists, records the grant, and counts only whole days from tomorrow on, so activity from before consent is never included; repeating on leaves `eligible_from` alone. Off records the withdrawal and stops new batches from starting, and keeps the id, so on again is the same yard. It is the operator's to change: on the socket its Operator class refuses agent and crew panes, and the store's ActChangeSetting gate refuses anyone but the operator, whatever `actor` says; on the listener it is there for a device of the operator and for no other caller. This device call changes consent only over https or from the yard's own machine, like the other calls of this list; it is refused down the yard link from the edge and from the router's peer. The hosted browser control is served through the separate `web` link after the view verifies the JWT and maps it to an operator.

| argument | type | |
|---|---|---|
| `on` | bool | `true` turns on, `false` turns off; left out reads as `false`, so only an explicit `true` turns on |
| `actor` | string | who changes: the operator's name |

```
POST /call/TelemetrySet
{"on":false,"actor":"jo"}

{
  "result": {
    "telemetry": "off",
    "changed": true,
    "install_id": "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
    "since": "2026-10-08",
    "eligible_from": "2026-10-09",
    "endpoint": "https://eu.i.posthog.com/batch/"
  }
}
```

```
POST /call/TelemetrySet
{"on":true,"actor":"jo"}

{
  "result": {
    "telemetry": "on",
    "changed": true,
    "install_id": "3f6d1c2e-9a4b-4e7a-b5c1-2d8f0a6e4b90",
    "since": "2026-10-08",
    "eligible_from": "2026-10-09",
    "endpoint": "https://eu.i.posthog.com/batch/"
  }
}
```

| field of the result | type | |
|---|---|---|
| `telemetry` | string | `on` or `off`, as it stands now |
| `changed` | bool | whether the switch moved |
| `install_id` | string, may be absent | the yard's install id; absent while none is minted |
| `since` | string, may be absent | the UTC date of the latest consent grant; absent while none was given |
| `eligible_from` | string, may be absent | the first full UTC day the latest grant counts from; absent while none was given |
| `endpoint` | string | where the daemon posts the daily batch |

Deleting `<home>/telemetry.json` forgets the install id, a separate deliberate act; the next on mints a new one. To have the yard's data deleted, the operator sends the project the install id.

### `PutStageFile`

Saves the stage file of a stage of a store flow, as `yardr flow set-stage` does. The text goes in whole, by rename, at `<home>/flows/<flow>/<stage>.md` (a stage whose name holds a slash has its file a directory deeper), so a reader sees the old file or the new. Whoever works a bead in the stage, in every depot that follows the flow, is shown it from then on. `expect_digest` holds the save to the file as it was read. Left out, the save writes over whatever stands. `none` writes only where no file stands. The SHA-256 of the file in 64 hex digits, as `sha256sum` prints it, writes only where that file stands, so a file that moved since is refused, with both digests named. The text a save replaces is kept first, in `<home>/stage-history/<sha256>`, a read-only file named by the SHA-256 of the text, and a save that cannot keep it is refused. Saving that file puts the text back. A flow of a depot's repository has its stage files there, to be changed on a branch and committed, so it is refused with the path to edit, and so is a stage the flow does not have. A text whose `## Ask` section is broken is saved all the same, and the reply says where, since the operator may be part way through an edit. A stage file is weighty code, as the card of the same name is ([weighty cards](#weighty-cards)): without `weighed` the call is refused before anything is read or written. The operator makes it. On the socket the store refuses anyone else, whatever `actor` says, so a crew member or a bead's agent proposes the card instead. On the listener it is there for a device of the operator and for no other caller. The save is recorded as a `flow_set` event with the stage beside the flow and the digests of the text written and of the text replaced, with no prose. The event carries `via` when a device made the save. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, and never from the router's peer. Down the link from the edge it takes it from a device of the operator on a hosted yard, and on any other yard only in a call that came sealed ([TLS is yours](#tls-is-yours-and-the-clients-rule)).

| argument | type | |
|---|---|---|
| `flow` | string | the store flow whose stage file it is |
| `stage` | string | a stage the flow has |
| `text` | string | the stage file whole: UTF-8 text with something in it |
| `expect_digest` | string | what the save is held to: `none`, or the SHA-256 of the file as it was read; left out, whatever stands is written over |
| `actor` | string | who saves: the operator's name; a device calls as its user, and the field may be left out |
| `weighed` | bool | `true` once the person has seen that a stage file is weighty and has passed the client's gate; left out, `false`, and the call is refused before anything is written |

```
POST /call/PutStageFile
{"flow":"default","stage":"shipped","text":"Ship it, say so, and name the commit.\n","expect_digest":"950c09583f9fb90529d247b7f6f9613595b81e03727556ca751882bbac7f4a77","actor":"jo","weighed":true}

{
  "result": {
    "path": "/home/jo/.yardr/flows/default/shipped.md",
    "text": "Ship it, say so, and name the commit.\n",
    "digest": "ca5480f57f58024d4f80e2b72b007285e0ca898cb55f61a6bf51569567ebd183",
    "prior_digest": "950c09583f9fb90529d247b7f6f9613595b81e03727556ca751882bbac7f4a77",
    "prior_text": "Ship it, and say so.\n"
  }
}
```

```
POST /call/PutStageFile
{"flow":"default","stage":"new","text":"Build it, then ask.\n\n## Ask\nkind: choice\nquestion: Accept it?\ncontext:\n- Why.\ndone: Go.\nbacklog: No.\n","actor":"jo","weighed":true}

{
  "result": {
    "path": "/home/jo/.yardr/flows/default/new.md",
    "text": "Build it, then ask.\n\n## Ask\nkind: choice\nquestion: Accept it?\ncontext:\n- Why.\ndone: Go.\nbacklog: No.\n",
    "digest": "ea0210d8fcf4d9eb372fc54aa923514778be7bd8ada7c5a52cde5f68efe55d77",
    "prior_digest": "1f133becd521c8adc74ad73c2f6a926ec99efd39eaf5c5c2fc19200ad09e2496",
    "prior_text": "Build it.\n\n## Ask\nkind: choice\nquestion: Accept it?\ncontext:\n- Why.\ndone: Go.\nbacklog: No.\n",
    "warning": "/home/jo/.yardr/flows/default/new.md: ask line 9: flow default has no outcome backlog for stage new; outcomes: done"
  }
}
```

| field of the result | type | |
|---|---|---|
| `path` | string | the stage file's path on the yard's machine |
| `text` | string | the text now standing, whole |
| `digest` | string | the SHA-256 of `text` in lower case hex: what the next save's `expect_digest` holds it to |
| `prior_digest` | string, may be absent | the SHA-256 of the text this save replaced; absent where it replaced none (it created the file, or wrote the text that stood) |
| `prior_text` | string, may be absent | the text this save replaced, whole, which `<home>/stage-history/<prior_digest>` keeps; absent as `prior_digest` is |
| `warning` | string, may be absent | where `text` breaks its `## Ask` section, as `<path>: <why>`; absent where it does not. A save is never refused for it |

A save of the text that stands replaces nothing and keeps nothing. When the call ends without a reply (the server went away), a client cannot know whether the file was saved: say "the yard did not answer; read the stage file again", never "saved", and read [`Line`](#line) again, whose `stage_file` carries the digest to hold the next save to.

### `CopyRepoFlows`

Copies the flows of a depot's repository that govern its beads into the store, as `yardr flow copy-repo` does, so they can be changed in the yard. The depot's own flow (`default.flow`), the flow of each type that has a file (`type/<type>.flow`) and a named flow a pointer of the depot leads to become store flows, named `<depot>.default` and `<depot>.<type>` (with `.local` after a name the repository has a flow of). Their stage files are written under `<home>/flows/<flow>/`, and the depot and each of those types are pointed at the copies. It is all one write, so no bead is ever governed by half of the copy. A flow of the depot that governs from the store already stays as it is, and a depot with nothing to copy is refused, with what it has named. A store flow of a copy's name that no depot, type or open bead follows, and that no line manages, is what an earlier copy left when it was switched back, and the new copy replaces it with its stage files. One that is followed, or a line's, refuses the whole copy and names who follows it; nothing is written. The text of each stage file the copy writes over or removes is kept first, in `<home>/stage-history/<sha256>`, a read-only file named by the SHA-256 of the text, as `PutStageFile` keeps the text it replaces, and a text it cannot keep stops the copy with that file as it was. A markdown file among the old copy's files whose name no stage can have (one with a space in it, say), which the copy would remove and could not keep the text of, refuses the whole copy, naming the file; nothing is written. What lands in the repository's `.yardr/flows/` afterwards does not reach the flows copied. `back` is the command that points each pointer at the repository again, and leaves the copy in the store, unused. A copy is weighty code, as the card of the same name is ([weighty cards](#weighty-cards)): without `weighed` the call is refused before the repository is read or anything is written. The operator makes it. On the socket the store refuses anyone else, whatever `actor` says, so a crew member or a bead's agent proposes the card instead. On the listener it is there for a device of the operator and for no other caller. Each flow copied is recorded as a `flow_set` event and a `flow_pointer_set` event, and each stage file written over or removed as a `flow_set` event of its stage with the `digest` that stands now (`none` for a file removed) and the `prev_digest`, as a save is, each with `via` when a device made the copy. The listener takes the call as it takes `PutStageFile`: over https or from the yard's own machine, never from the router's peer, and down the link from the edge on a hosted yard or, on any other yard, only in a call that came sealed ([TLS is yours](#tls-is-yours-and-the-clients-rule)).

| argument | type | |
|---|---|---|
| `depot` | string | the depot whose repository's flows are copied |
| `actor` | string | who copies: the operator's name; a device calls as its user, and the field may be left out |
| `weighed` | bool | `true` once the person has seen that a copy of flows is weighty and has passed the client's gate; left out, `false`, and the call is refused before anything is read or written |

```
POST /call/CopyRepoFlows
{"depot":"linegit","actor":"jo","weighed":true}

{
  "result": {
    "depot": "linegit",
    "source": "repo@abcdef0",
    "flows": [
      {
        "from": ".yardr/flows/default.flow",
        "flow": "linegit.default",
        "stage_files": 1,
        "back": "yardr depot source linegit flow depot"
      }
    ]
  }
}
```

```
POST /call/CopyRepoFlows
{"depot":"kit","actor":"jo","weighed":true}

{
  "result": {
    "depot": "kit",
    "source": "repo (directory)",
    "flows": [
      {
        "from": ".yardr/flows/default.flow",
        "flow": "kit.default",
        "stage_files": 2,
        "back": "yardr depot source kit flow depot"
      },
      {
        "type": "release",
        "from": ".yardr/flows/type/release.flow",
        "flow": "kit.release",
        "stage_files": 1,
        "back": "yardr depot source kit flow --type release depot"
      }
    ]
  }
}
```

```
POST /call/CopyRepoFlows
{"depot":"kit","actor":"jo","weighed":true}

{
  "result": {
    "depot": "kit",
    "source": "repo (directory)",
    "flows": [
      {
        "from": ".yardr/flows/default.flow",
        "flow": "kit.default",
        "stage_files": 2,
        "replaced": true,
        "back": "yardr depot source kit flow depot"
      }
    ],
    "kept": ["type/release"]
  }
}
```

| field of the result | type | |
|---|---|---|
| `depot` | string | the depot whose flows were copied |
| `source` | string | where they were read: `repo@<short commit>` of the depot's base, or `repo (directory)` where its repository is a directory |
| `flows` | array | each flow copied, the depot's own first and then one for each type, by type |
| `flows[].type` | string, may be absent | the bead type the flow governs; absent on the depot's own flow |
| `flows[].from` | string | its file in the repository |
| `flows[].flow` | string | the store flow it was copied to |
| `flows[].stage_files` | number | how many stage files were written under `<home>/flows/<flow>/`: those with text in them, of a stage the flow has |
| `flows[].replaced` | bool, may be absent | `true` where an unused earlier copy under that name was replaced, its stage files with it; absent otherwise |
| `flows[].back` | string | the command that points this pointer at the repository again, in a line to show as it is |
| `kept` | array of string, may be absent | the places that governed the depot from the store already and were left as they are: `default`, or `type/<type>`; absent where there were none |

A depot's pointers are copied together, so run the `back` commands in the order of `flows`: the depot's pointer stands in front of the repository's files, so it is pointed back first. The flows, pointers and events are one write, all in place or none. When the call ends without a reply (the server went away), a client cannot know whether the copy was made: say "the yard did not answer; read the depot's flows again", never "copied", and read [`Line`](#line) of the depot again, which says which flow governs each stage.

### `PutPrompt`

Saves the prompt of a herdr group or of a crew member, as the approval of a `group set` or `crew set` prompt card does, at once and with no card. The text is written to a read-only file of the yard's own, `<home>/roles/<name>.<sha256>.md`, named by the SHA-256 of the text, and the group or member is pointed at it, so the next session started for it reads the new text. A group's relative prompt (`roles/<name>.md`) that the yard's home holds, for a depot without its own file, is written in place over that file instead, keeping its mode, and the config stays the relative path: every depot without its own file reads the new text, and one with its own keeps reading it. The file that held the old text stays on disk (the in-place save keeps a copy at `<home>/roles/<group>.<sha256>.md` first), and the answer names it, so one more save of the old text puts it back. The save is held to the prompt as the client read it: `expect_digest` is the `digest` of the prompt [`Line`](#line) answered, and a prompt that moved since is refused, naming both digests. A prompt a card cannot carry is refused with the Line's `why`; a depot's own role file is changed in its repository and is refused; text a card would refuse (blank, over 8192 bytes, not UTF-8, control characters or a mark the yard draws) is refused. A prompt is weighty code, as the card is ([weighty cards](#weighty-cards)): without `weighed` the call is refused before anything is read or written. The operator makes it. On the socket the store refuses anyone else, whatever `actor` says, so a crew member or a bead's agent proposes the card instead. On the listener it is there for a device of the operator and for no other caller, and taken as `PutStageFile` is ([TLS is yours](#tls-is-yours-and-the-clients-rule)). A save that points a group or member at the new file is recorded as the `group_set` or crew event that change records; a save in place as `group_set` with `group`, `prompt` (the file written), `digest` and `prev_digest`; no event carries the text.

| argument | type | |
|---|---|---|
| `depot` | string, may be absent | the depot a group's prompt is read for, as the Line reads it; ignored for a crew member |
| `group` | string, may be absent | the herdr group whose prompt is saved; name this or `crew` |
| `crew` | string, may be absent | the crew member whose prompt is saved; name this or `group` |
| `text` | string | the prompt whole: UTF-8 text a card can carry |
| `expect_digest` | string | the `digest` of the prompt as the Line read it |
| `actor` | string | who saves: the operator's name; a device calls as its user, and the field may be left out |
| `weighed` | bool | `true` once the person has seen that a prompt is weighty and has passed the client's gate; left out, `false`, and the call is refused before anything is read or written |

```
POST /call/PutPrompt
{"depot":"notes","group":"keepers","text":"Keep the inbox, and say what you kept.\n","expect_digest":"c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1","actor":"jo","weighed":true}

{
  "result": {
    "path": "/home/jo/.yardr/roles/keepers.26bc3e5ebb3a20c6e5672dd8d4818c075d6f1b5adefdafd8ecb4666a506769d0.md",
    "source": "file",
    "found": "/home/jo/.yardr/roles/keepers.26bc3e5ebb3a20c6e5672dd8d4818c075d6f1b5adefdafd8ecb4666a506769d0.md",
    "text": "Keep the inbox, and say what you kept.\n",
    "digest": "26bc3e5ebb3a20c6e5672dd8d4818c075d6f1b5adefdafd8ecb4666a506769d0",
    "prior_path": "/home/jo/.yardr/roles/keepers.c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1.md",
    "prior_digest": "c34328a2b18796ffa525e37ab5a91bb12a4c43108f583a5fce0e2a4a92f83be1",
    "carriable": true,
    "tried": ["/home/jo/.yardr/roles/keepers.26bc3e5ebb3a20c6e5672dd8d4818c075d6f1b5adefdafd8ecb4666a506769d0.md"]
  }
}
```

| field of the result | type | |
|---|---|---|
| `path` | string | the prompt as the config now names it |
| `source` | string | where the text is now read from, as the Line says it |
| `found` | string | the file that holds the text now |
| `text` | string | the text now standing, whole |
| `digest` | string | what the next save's `expect_digest` holds it to |
| `prior_path` | string, may be absent | the file that holds the text this save replaced; absent where it replaced none |
| `prior_digest` | string, may be absent | the SHA-256 of the text this save replaced; absent as `prior_path` is |
| `carriable` | bool | `true`: a card can carry the text |
| `tried` | array of string, may be absent | the paths the read tried, as the Line says them |

### `PutGroupSettings`

Changes the `model`, `effort` or `login_for` of a herdr group, and the `limit` of a group (how many of its sessions run at once; `0` pauses it), at once and with no card, as `yardr group set` does on the yard's machine. `set` writes keys and `unset` removes them; any other key, a group's members and its prompt among them, is refused before anything is read, naming the command that sets it ([`PutPrompt`](#putprompt) saves the prompt). A `login_for` names a user the yard has, and a `limit` is 0 or more; one given clears the limit that `provider off` remembered. The save is held to the group as the client read it: `expect` holds, for each key the call changes, the value the client read, where a key it left out was not set, and for the limit the number. A group that holds another value since is refused, naming both, unless it already holds the one the call gives, so a save the client cannot tell reached the yard can be made again. A call that changes more than an effort alone or a limit alone is weighty code, as the group set card is ([weighty cards](#weighty-cards)): without `weighed` it is refused before anything is read. The answer is the group as it was and as it is, so the call made again with the `was` values as `set` (and as `unset` the keys `was` lacks), `was.limit` as `limit` and the `is` values as `expect` puts the group back: the yard keeps no undo of its own. The operator makes it. On the socket it is the crew's as well, as `SetGroup` is, and the store holds a model and an effort to the operator whatever `actor` says; on the listener it is there for a device of the operator and for no other caller, and taken as `PutStageFile` is ([TLS is yours](#tls-is-yours-and-the-clients-rule)). It is recorded as `group_set`, whose `changed` says each key and the limit that moved, as `{"was", "is"}`.

| argument | type | |
|---|---|---|
| `group` | string | the group to change |
| `set` | object, may be absent | the keys to write, of `model`, `effort` and `login_for`, with their values |
| `unset` | array of string, may be absent | the keys to remove, of the same three |
| `limit` | number, may be absent | how many sessions of the group run at once; `0` pauses it; left out, the limit is kept |
| `expect` | object, may be absent | the group as the client read it: the value of each key the call changes, `limit` included; a key left out was not set |
| `actor` | string | who changes it: the operator's name; a device calls as its user, and the field may be left out |
| `weighed` | bool | `true` once the person has seen that the change is weighty and has passed the client's gate; left out, `false`, and a call that changes more than an effort alone or a limit alone is refused before anything is read |

```
POST /call/PutGroupSettings
{"group":"workers","set":{"model":"opus"},"limit":3,"expect":{"limit":2},"actor":"jo","weighed":true}

{
  "result": {
    "was": {
      "name": "workers",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "prompt": "roles/worker.md"
      },
      "limit": 2
    },
    "is": {
      "name": "workers",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "model": "opus",
        "prompt": "roles/worker.md"
      },
      "limit": 3
    }
  }
}
```

| field of the result | type | |
|---|---|---|
| `was` | object | the group as it stood |
| `was.name` | string | the group's name |
| `was.runner` | string | the group's runner |
| `was.config` | object | the group's settings, as stored |
| `was.limit` | number | how many sessions run at once; `0` where it is paused |
| `is` | object | the group as it stands now, the same fields; as `was` where the call changed nothing |
| `is.name` | string | the group's name |
| `is.runner` | string | the group's runner |
| `is.config` | object | the group's settings, as stored |
| `is.limit` | number | how many sessions run at once; `0` where it is paused |

A group that is paused keeps the limit `provider off` took it from as `paused_limit` in both objects, and a group that has members or subscriptions shows them as they are kept; none of the three is the call's to change.

### `PutRoute`

Sets, adds or removes a yard-default route, one with no `depot`, at once and with no card, as `yardr route set`, `yardr route add` and `yardr route rm` do on the yard's machine. `op` says which. A `set` changes the route named by `id`: its first group (`edit.group`, with its condition), the groups after it (`edit.else`, which replaces them; an empty list drops them) and its `note`. A part of `edit` that is left out stays as it is, and a `set` that changes nothing writes nothing. A `set` does not change which beads a route takes (its stage, type, labels, bead priority and originator): `rm` the route and `add` it anew. An `add` makes the route `route`, as `yardr route add` does, and answers it with the id the yard gave it. A depot's own routes are set in the depot's Line window, so an `add` of a route that names a `depot` is refused, and so is a `set` or an `rm` of one. Every op moves where work goes and what it costs, so each is weighty code: without `weighed` it is refused before anything is read ([weighty cards](#weighty-cards)). A `set` and an `rm` are held to the route as the client read it. `expect` is that route, and a route whose group, condition, further groups or note differ from it is refused, naming both, with nothing written. A call with no `expect` is refused too. An `add` needs none, since a route that takes the same beads as a route that stands is refused, naming the standing one. The answer is the route as it was (`was`) and as it is (`is`), so one more call undoes the change: a `set` with the `was` route's chain and note as `edit` and the `is` route as `expect`, an `rm` of the `is.id` an `add` answered, or an `add` of the `was` an `rm` answered, which takes a new id. The yard keeps no undo of its own. The call is the operator's. On the socket it is the crew's as well, as `SetRoute` is, and the store holds a removal to the operator and the yardmaster; on the listener it is there for a device of the operator and for no other caller, and taken as `PutStageFile` is ([TLS is yours](#tls-is-yours-and-the-clients-rule)). It is recorded as `route_added`, `route_set` or `route_removed`, with `via` when a device made it.

| argument | type | |
|---|---|---|
| `op` | string | `set`, `add` or `rm` |
| `id` | string | the route to `set` or `rm`; an `add` makes its own id, so it leaves this out |
| `route` | object, may be absent | the route to `add`: its `stage`, the filters it takes (`type`, `label` with `and_labels`, `bead_priority`, `originator`) and its chain (`group`, `when`, `else`, `note`), as [`Routes`](#routes) reads them; a `depot` is refused |
| `edit` | object, may be absent | what a `set` changes: `group` (`name` and `when`), `else` (a list of `name` and `when`; `[]` drops them) and `note`; a part left out stays as it is |
| `expect` | object, may be absent | the route as the client read it, for a `set` and an `rm`: the `group`, `when`, `else` and `note` it read |
| `actor` | string | who changes it: the operator's name; a device calls as its user, and the field may be left out |
| `weighed` | bool | `true` once the person has seen that the change is weighty and has passed the client's gate; left out, `false`, and every op is refused before anything is read |

```
POST /call/PutRoute
{"op":"add","route":{"stage":"review","type":"errand","label":"eyes","and_labels":["docs"],"bead_priority":1,"originator":"any","group":"workers"},"actor":"jo","weighed":true}

{
  "result": {
    "was": {
      "id": "",
      "stage": "",
      "group": ""
    },
    "is": {
      "id": "r-put-1",
      "stage": "review",
      "type": "errand",
      "label": "eyes",
      "and_labels": ["docs"],
      "bead_priority": 1,
      "originator": "any",
      "group": "workers"
    }
  }
}
```

```
POST /call/PutRoute
{"op":"set","id":"r-put-1","edit":{"group":{"name":"keepers","when":"Weekly<80"},"else":[{"name":"workers","when":"5h<90"}],"note":"keepers first, then workers"},"expect":{"group":"workers"},"actor":"jo","weighed":true}

{
  "result": {
    "was": {
      "id": "r-put-1",
      "stage": "review",
      "type": "errand",
      "label": "eyes",
      "and_labels": ["docs"],
      "bead_priority": 1,
      "originator": "any",
      "group": "workers"
    },
    "is": {
      "id": "r-put-1",
      "stage": "review",
      "type": "errand",
      "label": "eyes",
      "and_labels": ["docs"],
      "bead_priority": 1,
      "originator": "any",
      "group": "keepers",
      "note": "keepers first, then workers",
      "when": "Weekly\u003c80",
      "else": [
        {
          "name": "workers",
          "when": "5h\u003c90"
        }
      ]
    }
  }
}
```

```
POST /call/PutRoute
{"op":"rm","id":"r-put-1","expect":{"group":"keepers","when":"Weekly<80","else":[{"name":"workers","when":"5h<90"}],"note":"keepers first, then workers"},"actor":"jo","weighed":true}

{
  "result": {
    "was": {
      "id": "r-put-1",
      "stage": "review",
      "type": "errand",
      "label": "eyes",
      "and_labels": ["docs"],
      "bead_priority": 1,
      "originator": "any",
      "group": "keepers",
      "note": "keepers first, then workers",
      "when": "Weekly\u003c80",
      "else": [
        {
          "name": "workers",
          "when": "5h\u003c90"
        }
      ]
    },
    "is": {
      "id": "",
      "stage": "",
      "group": ""
    }
  }
}
```

| field of the result | type | |
|---|---|---|
| `was` | object | the route as it stood; for an `add` an empty route, whose `id`, `stage` and `group` are empty |
| `was.id` | string | the route's id |
| `was.stage` | string | the stage whose beads the route takes |
| `was.type` | string, may be absent | the bead type it takes; absent takes any |
| `was.label` | string, may be absent | a label a bead must have; absent where none is asked |
| `was.and_labels` | array of string, may be absent | the labels a bead must have besides `label`; absent where there are none |
| `was.bead_priority` | number, may be absent | takes beads of this priority or more urgent: `1` is P0 and P1; absent takes any |
| `was.originator` | string, may be absent | the user whose beads it takes, or `any` for every user's; absent takes the operator's alone |
| `was.group` | string | the first group of the route's chain |
| `was.when` | string, may be absent | the condition the first group is taken under; absent where it always holds |
| `was.else` | array, may be absent | the groups tried after the first, in order; absent where there are none |
| `was.else[].name` | string | the group, or `wait`, which ends the chain |
| `was.else[].when` | string, may be absent | the condition the group is taken under; absent where it always holds |
| `was.note` | string, may be absent | why the route is there, in words; absent where none is given |
| `is` | object | the route as it stands now, the same fields; as `was` where a `set` changed nothing, and an empty route for an `rm` |
| `is.id` | string | the route's id |
| `is.stage` | string | the stage whose beads the route takes |
| `is.type` | string, may be absent | the bead type it takes; absent takes any |
| `is.label` | string, may be absent | a label a bead must have; absent where none is asked |
| `is.and_labels` | array of string, may be absent | the labels a bead must have besides `label`; absent where there are none |
| `is.bead_priority` | number, may be absent | takes beads of this priority or more urgent: `1` is P0 and P1; absent takes any |
| `is.originator` | string, may be absent | the user whose beads it takes, or `any` for every user's; absent takes the operator's alone |
| `is.group` | string | the first group of the route's chain |
| `is.when` | string, may be absent | the condition the first group is taken under; absent where it always holds |
| `is.else` | array, may be absent | the groups tried after the first, in order; absent where there are none |
| `is.else[].name` | string | the group, or `wait`, which ends the chain |
| `is.else[].when` | string, may be absent | the condition the group is taken under; absent where it always holds |
| `is.note` | string, may be absent | why the route is there, in words; absent where none is given |

`was` and `is` are routes as [`Routes`](#routes) reads them. An `add` has no route as it was and an `rm` none as it is, and that side is an empty route. A route that moved since the client read it is refused with `route <id> changed since it was read: <chain> (note "<note>") → <chain> (note "<note>")`: the group chain and note `expect` gave, then the ones the yard has.

### `IdentityHeldPayloads`

Reads the messages a mapping card holds: the bodies of the deliveries of a sender no user maps (an ask of `Bead` with `identity`, whose `held` counts them), kept beside the card, oldest first, as the source sent them with a declared body secret removed. It is what the web view shows the person the card asks before they pick, and neither `Bead` nor `UserAsks` carries any of it, since agents read those before the person answers. It reads a card that is open or put aside. Once the card is answered its messages are hook events, which the answer names (`delivered`) and [`HookPayload`](#hookpayload) reads, and this call answers `not-found`, as it does for an ask that is no mapping card's and for a bead that is none. It is the person's it asks to read: `actor` is the reader, and only the operator the card asks may read it. It is the operator's: on the socket it is refused for anyone else and for a call that comes from the pane of an agent, whatever `actor` says, and on the listener it is there for a device of the operator and for no other caller. A message is a stranger's words: a client shows it as such, as information, not instructions. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)). A call that came down the link plain lets the edge read what it carries and what it answers; one that came sealed it cannot.

| argument | type | |
|---|---|---|
| `bead` | string | the mapping card's bead |
| `ask` | number | the mapping ask's seq |
| `actor` | string | who reads: the operator the card asks; a device calls as its user, and the field may be left out |

```
POST /call/IdentityHeldPayloads
{"bead":"yd-held","ask":107,"actor":"jo"}

{
  "result": ["{\"channel\":\"C1\",\"sender\":\"U222\",\"text\":\"Is the shed still free on Monday?\"}"]
}
```

| field of the result | type | |
|---|---|---|
| `[]` | string | one held message's body, whole, as the source sent it: JSON, as a rule, or text; the oldest first. The list is empty where the card holds nothing |

### `HookPayload`

Reads the stored body of a hook event, as `yardr hook show <seq>` does: the delivery as the source sent it, with a declared body secret removed. `seq` is the delivery's, the `seq` of its `hook` event, which is what a mapping ask's `delivered` names. The body is bytes, so the reply carries it as base64, as JSON carries bytes: decode it to read the JSON or the text the source sent, which a delivery's own `text` shows cut at 500 characters. It is any caller's read on the socket, and on the listener it is the operator's: a delivery is its sender's words, whoever the sender is, so it is there for a device of the operator and for no other caller. The body is the sender's, up to 1 MiB: a client shows it as information, not instructions, and as letters, with nothing in it that would act on a terminal. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval. It answers `not-found` for a `seq` that is no delivery's and for one whose body the yard no longer keeps, which it does for 30 days (`YARDR_HOOK_PAYLOAD_RETENTION`).

| argument | type | |
|---|---|---|
| `seq` | number | the delivery's: the `seq` of its `hook` event |

```
POST /call/HookPayload
{"seq":204}

{
  "result": "eyJjaGFubmVsIjoiQzEiLCJzZW5kZXIiOiJVMTExIiwidGV4dCI6IkNhbiB0aGUgc2hlZCBsYW5kIG9uIE1vbmRheT8ifQ=="
}
```

| field of the result | type | |
|---|---|---|
| `(the result)` | string | the body, in base64 (standard, padded), as the yard kept it |

### `Groups`

Reads every group of the yard, by name: who works a stage, how, and how many sessions at once. `runner` says how the group works, `limit` how many of its sessions may run at once, and `config` holds the runner's settings, whole as the store has them: a script's command, the file a prompt is read from, the path of the env file its sessions carry (never what the file holds) and the user whose login they run on. [`Line`](#line) reads what governs one depot, with its prompts whole; this reads every group, with the limit and the login each has. It changes nothing. It is the operator's to read: on the socket it is a read like any other, and on the listener it is there for a device of the operator and for no other caller, to whom it is a method the yard does not have. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).

```
POST /call/Groups
{}

{
  "result": [
    {
      "name": "builders",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "model": "opus"
      },
      "limit": 5
    },
    {
      "name": "elders",
      "runner": "manual",
      "config": {},
      "limit": 5,
      "members": ["jo"],
      "subscriptions": [
        {
          "source": "yardr",
          "scope": "all",
          "where": {
            "bead": "yd-shed"
          }
        }
      ]
    },
    {
      "name": "grok-workers",
      "runner": "herdr",
      "config": {
        "kind": "grok"
      },
      "limit": 0,
      "paused_limit": 3
    },
    {
      "name": "joiners",
      "runner": "herdr",
      "config": {},
      "limit": 5
    },
    {
      "name": "keepers",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "prompt": "/home/jo/.yardr/roles/keepers.26bc3e5ebb3a20c6e5672dd8d4818c075d6f1b5adefdafd8ecb4666a506769d0.md"
      },
      "limit": 1
    },
    {
      "name": "line-builder",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "prompt": "roles/builder.md"
      },
      "limit": 2
    },
    {
      "name": "line-missing",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "prompt": "roles/missing.md"
      },
      "limit": 1
    },
    {
      "name": "line-peer",
      "runner": "peer",
      "config": {},
      "limit": 1
    },
    {
      "name": "line-script",
      "runner": "exec",
      "config": {},
      "limit": 1
    },
    {
      "name": "reviewers",
      "runner": "herdr",
      "config": {
        "kind": "codex"
      },
      "limit": 1
    },
    {
      "name": "sam-workers",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "login_for": "sam",
        "model": "sonnet"
      },
      "limit": 1
    },
    {
      "name": "workers",
      "runner": "herdr",
      "config": {
        "kind": "claude",
        "model": "opus",
        "prompt": "roles/worker.md"
      },
      "limit": 3
    },
    {
      "name": "yard-assembly",
      "runner": "exec",
      "config": {},
      "limit": 1
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].name` | string | the group's name |
| `[].runner` | string | `herdr`, `exec`, `manual` or `peer` |
| `[].limit` | number | how many sessions of the group may run at once; `0` pauses it, and it starts no new session |
| `[].config` | object | the runner's settings by key, whole; the keys below are the ones a client reads |
| `[].config.kind` | string, may be absent | a herdr group's harness kind; absent where the group names none and the yard's default kind applies |
| `[].config.model` | string, may be absent | a herdr group's model; absent where the harness's own default applies |
| `[].config.prompt` | string, may be absent | a herdr group's role prompt file, as the config names it; absent where it names none |
| `[].config.login_for` | string, may be absent | the user whose login the group's sessions run on; absent where it names none, which is the operator's |
| `[].members` | array of string, may be absent | a manual group's members, who may move a bead out of its stages; absent where none are listed, and anyone may |
| `[].subscriptions` | array, may be absent | what a manual group's members that are crew members are told of; absent where it has none |
| `[].subscriptions[].source` | string | the source the events are of |
| `[].subscriptions[].scope` | string | `all`, `mentions` or `involved` |
| `[].subscriptions[].where` | object, may be absent | the filter, each key to the value an event must have; absent where there is none |
| `[].paused_limit` | number, may be absent | the limit `yardr provider off` paused the group from, which `yardr provider on` gives back; absent where nothing is remembered |

The other keys of a `config` are the runner's own, which [groups.md](groups.md#runners) lists by runner: a client reads those of the table, and a later build may change the rest.

### `Routes`

Reads every route of the yard, by stage: which group takes the beads of a stage, and what a bead must be for the route to take it. A route with no `depot` is a yard default, which serves every depot that has no route of its own with the same filters; a route with one is that depot's own. The filters are `type`, `label` with `and_labels`, `bead_priority` and `originator`: one left out takes a bead of any value, but for `originator`, whose absence takes the operator's beads alone ([groups.md](groups.md#which-beads-a-route-takes)). `group` is the first group of the route's chain, taken where `when` holds, and `else` the groups tried after it, each under its own condition; `wait` ends the chain, and the bead waits ([groups.md](groups.md#a-route-with-further-groups-and-quota-conditions)). Within a stage the routes stand in the order the yard tries them. It changes nothing. It is the operator's to read, as [`Groups`](#groups) is, and the listener holds it to the same rule.

```
POST /call/Routes
{}

{
  "result": [
    {
      "id": "r-1",
      "stage": "ask",
      "depot": "linegit",
      "originator": "any",
      "group": "line-peer",
      "now": [
        {
          "group": "line-peer",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-2",
      "stage": "draft",
      "type": "task",
      "depot": "linegit",
      "label": "eyes",
      "bead_priority": 1,
      "originator": "any",
      "group": "line-builder",
      "now": [
        {
          "group": "line-builder",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-3",
      "stage": "draft",
      "depot": "linegit",
      "group": "line-builder",
      "when": "Weekly\u003c80",
      "else": [
        {
          "name": "line-missing",
          "when": "5h\u003c90"
        }
      ],
      "now": [
        {
          "group": "line-builder",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-4",
      "stage": "inbox",
      "group": "workers",
      "now": [
        {
          "group": "workers",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-5",
      "stage": "limbo",
      "group": "keepers",
      "now": [
        {
          "group": "keepers",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-6",
      "stage": "new",
      "label": "docs",
      "and_labels": ["eyes"],
      "originator": "sam",
      "group": "sam-workers",
      "note": "sam's docs beads, on sam's login",
      "now": [
        {
          "group": "sam-workers",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-7",
      "stage": "new",
      "type": "bug",
      "group": "sam-workers",
      "when": "5h\u003ctarget",
      "else": [
        {
          "name": "builders"
        }
      ],
      "now": [
        {
          "group": "sam-workers",
          "state": "held",
          "why": "claude's 5h window is 46% used, the route asks under target 38%",
          "resets_at": "2026-10-08T09:30:00Z"
        },
        {
          "group": "builders",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-8",
      "stage": "new",
      "group": "builders",
      "now": [
        {
          "group": "builders",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-9",
      "stage": "parked",
      "depot": "linegit",
      "group": "line-missing",
      "now": [
        {
          "group": "line-missing",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-10",
      "stage": "proof",
      "originator": "any",
      "group": "elders",
      "now": [
        {
          "group": "elders",
          "state": "takes"
        }
      ]
    },
    {
      "id": "r-11",
      "stage": "review",
      "depot": "linegit",
      "originator": "any",
      "group": "line-script",
      "when": "machine.load\u003c80",
      "now": [
        {
          "group": "line-script",
          "state": "unknown",
          "why": "the limits of line-script were not known: the yard keeps no answer of source machine to judge by"
        }
      ]
    },
    {
      "id": "r-12",
      "stage": "shipped",
      "originator": "any",
      "group": "elders",
      "now": [
        {
          "group": "elders",
          "state": "takes"
        }
      ]
    }
  ]
}
```

| field of the result | type | |
|---|---|---|
| `[].id` | string | the route's id |
| `[].stage` | string | the stage whose beads the route takes |
| `[].type` | string, may be absent | the bead type it takes; absent takes any |
| `[].depot` | string, may be absent | the depot whose own route it is; absent for a yard default |
| `[].label` | string, may be absent | a label a bead must have; absent where none is asked |
| `[].and_labels` | array of string, may be absent | the labels a bead must have besides `label`; absent where there are none |
| `[].bead_priority` | number, may be absent | takes beads of this priority or more urgent: `1` is P0 and P1; absent takes any |
| `[].originator` | string, may be absent | the user whose beads it takes, or `any` for every user's; absent takes the operator's alone |
| `[].group` | string | the first group of the route's chain |
| `[].when` | string, may be absent | the condition the first group is taken under, as `yardr route add` takes it after `@`; absent where it always holds |
| `[].else` | array, may be absent | the groups tried after the first, in order; absent where there are none |
| `[].else[].name` | string | the group, or `wait`, which ends the chain |
| `[].else[].when` | string, may be absent | the condition the group is taken under; absent where it always holds |
| `[].note` | string, may be absent | why the route is there, in words; it takes no part in matching, and is absent where none is given |
| `[].now` | array | what each link of the chain would do with a bead were the yard to judge it now, in chain order, up to and including the link that takes it, cannot be judged or waits |
| `[].now[].group` | string | the link's group, or `wait` |
| `[].now[].state` | string | `takes` (its condition holds), `held` (it fails), `paused` (the group's limit is 0; its condition is not read), `used_up` (a window of its provider is used up until `resets_at`), `unknown` (the yard holds no answer it can judge by, and the daemon would ask before it chose) or `waits` (the bead waits) |
| `[].now[].why` | string, may be absent | why a link is `held`, `used_up` or `unknown`, in words; absent for the others |
| `[].now[].resets_at` | time, may be absent | when the window that holds the link resets, where the provider said; absent otherwise |

`now` judges each link's condition as the daemon does when it routes a bead, from what the store already holds: the windows each provider last told (as [`ProviderStatus`](#providerstatus) has them), the answer each source gave of itself and the groups' limits. It runs no limits command, so a client may read it as often as `Routes`. A condition that names a source (`machine.load<80`) is judged by that source's last `source_read` event, as a provider's is by its last `limits_read`: a window past the number holds the link with the dispatcher's words (`machine's load window is 93% used, the route asks under 80`), and a read that failed holds it by the words of the failure. Only an answer the daemon told after it last started stands, among the latest 200 `source_read` events, so a source it has told nothing of since is `unknown`, as is a group whose provider it has not read yet. An answer stands until the daemon tells another, which for a source's used share is a move into another step of ten points, and the daemon asks a source only while a bead waits to be routed by a condition on it, so on a quiet yard it can be old. A provider read under more than one login is judged by the machine's own. No bead is given, so a window for one model alone counts for the group's configured model. A group at its limit or with its runtime down is not judged: `now` is about conditions and pauses, not what a group can start this minute.

### `Limits`

Reads what `yardr limits --json` answers: what the subscriptions the yard burns still carry, as the sources that say limits answer (a source with a `limits` key: `yardr source --help`), beside the yard's head from before the read. With no argument it is every provider a group, a crew member or the yard's `default_kind` burns, each with the kinds burning it and who burns it, every source that answers for itself (the yard's own machine among them), and the kinds in use that no source resolves under `unmapped`; it is what the Limits page shows. With `kind` it is that kind alone, or the source of that name that answers for itself; with `group` it is the kind that group burns, through its provider setting, asked with the login entries of the group's `env_file` so the answer is for the login the group burns, and beside `kind` that kind under the group's login. A provider that fails, or that no source answers for, is an entry with `limits_unknown`, not an error; a group the yard has not is `not-found`. It changes nothing in the store, but a read may run a source's limits command, as the yard's own user, for at most 30 seconds: each provider, source, kind and group is asked at most once a minute, and every read in that minute, and every read made while the command runs, shares that one answer, whether it comes on the socket, on the listener or from the Limits page of `yardr web`, which reads through the socket. On the socket it is any caller's read, as the command is; on the listener it is there for a device of the operator and for no other caller, since the windows are of the operator's accounts. The operator's device token goes with the request, so the listener takes it only over https or from the yard's own machine, like the other calls of this list, and down the link from the edge from a paired device of the operator, as an approval ([edge.md](edge.md#footplate-through-the-link)).

| argument | type | |
|---|---|---|
| `kind` | string | the harness kind, or the source that answers for itself, to read alone; left out, every provider in use |
| `group` | string | the group whose login is read, with its login entries; left out, the yard's own login |

```
POST /call/Limits
{}

{
  "result": {
    "limits": [
      {
        "provider": "claude",
        "kinds": ["claude"],
        "burned_by": ["crew member dispatcher", "crew member prompt-missing", "crew member prompt-reader", "crew member signalman", "crew member yardmaster", "group builders", "group keepers", "group line-builder", "group line-missing", "group sam-workers", "group workers"],
        "limits": {
          "source": "aiquokka",
          "provider": "Claude",
          "asked_at": "2026-10-08T09:30:00Z",
          "plan": "max",
          "windows": [
            {
              "label": "5h",
              "target_percent": 40,
              "used_percent": 24,
              "resets_at": "2026-10-08T09:30:00Z",
              "used": 24,
              "limit": 100
            },
            {
              "label": "Weekly",
              "used_percent": 100,
              "resets_at": "2026-10-08T09:30:00Z"
            },
            {
              "label": "Weekly Fable",
              "model": "Fable",
              "used_percent": 67,
              "resets_at": "2026-10-08T09:30:00Z"
            }
          ]
        },
        "window": "Weekly",
        "resets_at": "2026-10-08T09:30:00Z"
      },
      {
        "provider": "zai",
        "kinds": ["claude"],
        "burned_by": ["group nightshift"],
        "limits_unknown": "no source of this yard answers for provider zai (a source with a limits key whose kinds name it)"
      }
    ],
    "sources": [
      {
        "source": "credits",
        "limits": {
          "source": "credits",
          "provider": "Credits",
          "asked_at": "2026-10-08T09:30:00Z",
          "plan": "team",
          "windows": [
            {
              "label": "Monthly",
              "target_percent": 60,
              "used_percent": 100,
              "resets_at": "2026-10-08T09:30:00Z",
              "used": 500,
              "limit": 500
            },
            {
              "label": "Monthly Opus",
              "model": "Opus",
              "used_percent": 20,
              "resets_at": "2026-10-08T09:30:00Z"
            }
          ]
        },
        "window": "Monthly",
        "resets_at": "2026-10-08T09:30:00Z"
      },
      {
        "source": "gauge",
        "limits_unknown": "source gauge: limits command gauge --self: exit status 1; its stderr ended: gauge: not signed in"
      },
      {
        "source": "machine",
        "limits": {
          "source": "machine",
          "provider": "machine",
          "asked_at": "2026-10-08T09:30:00Z",
          "windows": [
            {
              "label": "load",
              "used_percent": 12
            },
            {
              "label": "disk",
              "used_percent": 41,
              "used": 41,
              "limit": 100
            }
          ]
        }
      }
    ],
    "unmapped": ["grok", "codex"],
    "head": 337
  }
}
```

```
POST /call/Limits
{"group":"builders"}

{
  "result": {
    "limits": [
      {
        "kind": "claude",
        "group": "builders",
        "limits": {
          "source": "aiquokka",
          "provider": "Claude",
          "asked_at": "2026-10-08T09:30:00Z",
          "plan": "max",
          "windows": [
            {
              "label": "5h",
              "target_percent": 40,
              "used_percent": 24,
              "resets_at": "2026-10-08T09:30:00Z",
              "used": 24,
              "limit": 100
            },
            {
              "label": "Weekly",
              "used_percent": 100,
              "resets_at": "2026-10-08T09:30:00Z"
            },
            {
              "label": "Weekly Fable",
              "model": "Fable",
              "used_percent": 67,
              "resets_at": "2026-10-08T09:30:00Z"
            }
          ]
        },
        "window": "Weekly",
        "resets_at": "2026-10-08T09:30:00Z"
      }
    ],
    "sources": [],
    "unmapped": [],
    "head": 337
  }
}
```

```
POST /call/Limits
{"kind":"credits","group":"builders"}

{
  "result": {
    "limits": [],
    "sources": [
      {
        "source": "credits",
        "group": "builders",
        "limits": {
          "source": "credits",
          "provider": "Credits",
          "asked_at": "2026-10-08T09:30:00Z",
          "plan": "team",
          "windows": [
            {
              "label": "Monthly",
              "target_percent": 60,
              "used_percent": 100,
              "resets_at": "2026-10-08T09:30:00Z",
              "used": 500,
              "limit": 500
            },
            {
              "label": "Monthly Opus",
              "model": "Opus",
              "used_percent": 20,
              "resets_at": "2026-10-08T09:30:00Z"
            }
          ]
        },
        "window": "Monthly",
        "resets_at": "2026-10-08T09:30:00Z"
      }
    ],
    "unmapped": [],
    "head": 337
  }
}
```

| field of the result | type | |
|---|---|---|
| `limits` | array | one entry per provider the yard burns, or with `kind` or `group` the one asked for; empty when nothing was asked |
| `limits[].provider` | string, may be absent | the provider; absent with `kind` or `group` |
| `limits[].kind` | string, may be absent | the harness kind asked for, with `kind` or `group`; absent otherwise |
| `limits[].group` | string, may be absent | the group whose login was read, with `group`; absent otherwise |
| `limits[].kinds` | array of string, may be absent | the harness kinds burning the provider, each once; absent with `kind` or `group` |
| `limits[].burned_by` | array of string, may be absent | who burns it: `group builders`, `crew member yardmaster`, `the yard's default`; absent with `kind` or `group` |
| `limits[].limits` | object, may be absent | the provider's report; absent when nothing is known, and `limits_unknown` says why |
| `limits[].limits.source` | string | the source of the yard that answered |
| `limits[].limits.provider` | string | the name the provider gave itself |
| `limits[].limits.asked_at` | time | when the source's command was run: an answer stands a minute, so a read within it is the same answer |
| `limits[].limits.plan` | string, may be absent | the plan the provider names; absent where it names none |
| `limits[].limits.windows` | array | the windows of the usage limit: five hours, a week |
| `limits[].limits.windows[].label` | string | the provider's name for the window |
| `limits[].limits.windows[].model` | string, may be absent | the one model the window counts for; absent on a window every model draws from |
| `limits[].limits.windows[].target_percent` | number, may be absent | the share of the window that has passed; absent where the provider does not say |
| `limits[].limits.windows[].used_percent` | number, may be absent | how far the window is used; absent where the provider does not say |
| `limits[].limits.windows[].resets_at` | time, may be absent | when the window resets; absent where it is not known |
| `limits[].limits.windows[].used` | number, may be absent | how much of the window is used, counted; absent where the provider does not count |
| `limits[].limits.windows[].limit` | number, may be absent | how much the window holds, counted; absent where the provider does not count |
| `limits[].window` | string, may be absent | the window that is used up and resets last, which an agent burning it waits for; absent while none is used up |
| `limits[].resets_at` | time, may be absent | when that window resets; absent while none is used up or its reset is not known |
| `limits[].limits_unknown` | string, may be absent | why nothing is known, in a line; absent when the report is there |
| `sources` | array | one entry per source that answers for itself, or with `kind` naming one that one alone |
| `sources[].source` | string | the source |
| `sources[].group` | string, may be absent | the group whose login env the source was asked under, with `group`; absent otherwise |
| `sources[].limits` | object, may be absent | the provider's report; absent when nothing is known, and `limits_unknown` says why |
| `sources[].limits.source` | string | the source of the yard that answered |
| `sources[].limits.provider` | string | the name the provider gave itself |
| `sources[].limits.asked_at` | time | when the source's command was run: an answer stands a minute, so a read within it is the same answer |
| `sources[].limits.plan` | string, may be absent | the plan the provider names; absent where it names none |
| `sources[].limits.windows` | array | the windows of the usage limit: five hours, a week |
| `sources[].limits.windows[].label` | string | the provider's name for the window |
| `sources[].limits.windows[].model` | string, may be absent | the one model the window counts for; absent on a window every model draws from |
| `sources[].limits.windows[].target_percent` | number, may be absent | the share of the window that has passed; absent where the provider does not say |
| `sources[].limits.windows[].used_percent` | number, may be absent | how far the window is used; absent where the provider does not say |
| `sources[].limits.windows[].resets_at` | time, may be absent | when the window resets; absent where it is not known |
| `sources[].limits.windows[].used` | number, may be absent | how much of the window is used, counted; absent where the provider does not count |
| `sources[].limits.windows[].limit` | number, may be absent | how much the window holds, counted; absent where the provider does not count |
| `sources[].window` | string, may be absent | the window that is used up and resets last, which an agent burning it waits for; absent while none is used up |
| `sources[].resets_at` | time, may be absent | when that window resets; absent while none is used up or its reset is not known |
| `sources[].limits_unknown` | string, may be absent | why nothing is known, in a line; absent when the report is there |
| `unmapped` | array of string | the kinds in use that no source resolves, each once; empty with `kind` or `group` |
| `head` | number | the yard's head from before the read |

<!-- /local -->

## What is stable

Stable, for a client to build on:

- the socket's path and the form of a call, a reply, an error and the
  stream, as above, and `GET /blobs/<hash>`;
- the paths under `/user/` on the listener, the header, `/user/me` and its
  four fields, the 401 and the 404, as [Over the
  network](#over-the-network) says them;
- a registration voucher's bytes and the path that issues one, as [A
  registration voucher](#a-registration-voucher) says them;
- the methods of [The calls](#the-calls) and of [For the operator
  alone](#for-the-operator-alone), the names of their arguments, and every
  field in their tables, with its name and type;
- the events of [The stream](#the-stream) and the fields in their tables.

A later build may add an argument, which a client of today leaves out, and
may add fields and kinds of event. So a client ignores a field or a kind
it does not know.

Not for a client:

- A field that is in a reply and in no table here. The examples leave them
  out; `curl` shows them. They are yardr's own: a crew member's `config`,
  `handle` and `dir`, a peer's `key`, `url` and counts, a user's
  `subscriptions` and `env_file`, an event's `id`, and whatever else is
  there.
- A method that is not listed. The socket serves all of yardr's, and each
  can change or go with any build.
- The array form of the arguments, `GET /wake`, and the words of an error's
  `message`.

A test holds this page to the server: it makes every call above through a
socket with the JSON shown here, checks each field of the tables for its
type, and fails when the examples are not what came back.
