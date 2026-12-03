package rpc

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ClientHeader is where a program that is not yardr says what it is
// ("footplate/0.1"). Nothing is decided by it: the revision header is for
// builds of yardr, and a caller without one is served as it is.
const ClientHeader = "X-Yardr-Client"

// Calls are the methods a program that is not yardr may rely on, each with
// the names its arguments have in a request that gives them by name:
// docs/api.md is the contract, and the test of this file holds the two
// together. They are what a chat client needs, yardr chat among them: its
// view (chat.Store) and the command that opens it; what a client that
// shows a person's decisions needs (UserAsks, UserOpenAsks for the open
// rows alone, Waiting for the beads parked in their stages, BeadMoves for one
// bead's moves (including a flow's first stage), Bead and the
// writes, MoveBead among them); what a
// person's own client needs to file their work, to list it, to answer
// their mail and to read one letter with its exchange, and to withdraw
// or reword what they filed (FileBead, OwnBeads, ReplyMail,
// MailExchange, AckUserMail, WithdrawBead, RewordBead); and
// what a client that shows a kept hook delivery's files needs (DeliveryFiles,
// with the hook_files event to read it again on; the bytes are the blob
// route's); and what a device paired before the channel needs to seal its
// calls (RegisterChannelKey, served on the listener alone: listenerOnly).
// Every other method is yardr's own, changes with its builds,
// and takes its arguments as yardr sends them, in an array.
//
// A name here is on the wire for good. An argument a later build adds is
// one a client of today leaves out, so it must mean what the call did
// before when it is the zero value.
//
// AnswerAskExpected, DeferAskExpected and DeclineAskExpected are the three
// writes of a decision guarded by the ask's turn, which a client read in
// UserAsks or Bead. A new name, not a new argument of the old three: a yard
// from before them answers a call of one as a method it does not have, and
// the old three refuse a turn by name or a further argument in an array, so
// no yard takes a guarded answer as an unguarded one. On a mapping card the
// pick and the decline are guarded by the held count read too.
//
// PutBlobPart puts a file in parts, for one that PutBlob cannot carry in a
// call of a device's size. It is a new name, not an argument of PutBlob,
// for the same reason: a yard from before it answers it as a method it does
// not have, so a client of a file that big can tell that yard apart.
//
// Mail took `on`, the line its client wrote of what its window showed, as a
// fifth argument and not a new call: a yard from before it refuses the name
// (named), so a client that sends it there is told, and one that leaves it
// out makes the call it always made.
var Calls = map[string][]string{
	"Head":                 {},
	"Settings":             {},
	"Users":                {},
	"GetUser":              {"name"},
	"UserInbox":            {"name", "limit", "actor"},
	"AckUserInbox":         {"name", "through", "actor"},
	"MailExchange":         {"user", "seq", "actor"},
	"AckUserMail":          {"user", "seq", "actor"},
	"UserNotifications":    {"name", "limit", "actor"},
	"AckUserNotifications": {"name", "through", "actor"},
	"Conversation":         {"a", "b", "after", "limit", "before"},
	"PutBlob":              {"data"},
	"PutBlobPart":          {"hash", "bytes", "offset", "data"},
	"Mail":                 {"to", "text", "actor", "files", "on"},
	"MailPeer":             {"to", "peer", "text", "actor", "files"},
	"React":                {"seq", "emoji", "actor"},
	"ReplyMail":            {"mail", "message", "actor"},
	"Peers":                {},
	"Crew":                 {},
	"GetCrew":              {"name"},
	"UserAsks":             {"name", "actor", "viewer"},
	"UserOpenAsks":         {"name", "actor", "viewer"},
	"Waiting":              {"name", "actor", "viewer"},
	"BeadMoves":            {"bead", "name", "actor", "viewer"},
	"FileBead":             {"title", "body", "project", "actor"},
	"OwnBeads":             {"user", "since", "actor"},
	"WithdrawBead":         {"bead", "reason", "actor"},
	"RewordBead":           {"bead", "title", "body", "actor"},
	"MoveBead":             {"bead", "outcome", "to", "note", "revision", "actor"},
	"Bead":                 {"bead", "viewer"},
	"Cards":                {"user", "state", "kinds", "limit", "actor", "viewer"},
	"GetCard":              {"id", "include_preview", "tz", "actor", "viewer"},
	"ActCard":              {"req", "actor"},
	"Arrivals":             {"viewer"},
	"Flows":                {"viewer"},
	"AnswerAsk":            {"bead", "ask", "option", "words", "actor", "weighed"},
	"DeferAsk":             {"bead", "ask", "actor"},
	"DeclineAsk":           {"bead", "ask", "words", "actor"},
	"AnswerAskExpected":    {"bead", "ask", "turn", "option", "words", "actor", "weighed", "held"},
	"DeferAskExpected":     {"bead", "ask", "turn", "actor"},
	"DeclineAskExpected":   {"bead", "ask", "turn", "words", "actor", "held"},
	"TakeBackAsk":          {"bead", "ask", "reason", "actor"},
	"AddNote":              {"bead", "text", "actor", "files"},
	"DeliveryFiles":        {"seq"},
	"RegisterChannelKey":   {"channel_key"},
	// DevicePairCloseSelf ends the caller's own open pairing, as they
	// end it from their own yard screen: its user is the caller's (the
	// self argument asUser holds it to), so a device ends its own
	// user's pairing and no other, and another user's pairing is no
	// pairing to it in the store's words.
	"DevicePairCloseSelf": {"user"},
}

// listenerOnly are the calls of Calls the socket does not serve: a
// device's own, made with the token the listener resolved, which no
// caller on the socket has. RegisterChannelKey pins the calling
// device's channel key in place (userchannel.go); on the socket it is
// no method at all.
var listenerOnly = map[string]bool{
	"RegisterChannelKey": true,
}

// OperatorCalls are documented as Calls are, and are an operator's alone
// to make. The socket serves them to whoever the store lets make them; the
// listener serves them to a device of an operator (a user whose role is
// store.RoleOperator) and answers every
// other caller as it answers a method the yard does not have
// (UserServer.operatorCall). GiveSecret carries a secret a person typed, on
// its way to the file a source's credential is read from: it crosses a
// network only from the operator's own device, under the TLS in front of
// the listener and no other protection, and never a link to another yard.
// One giving is not the operator's alone: a secret ask for a user's own
// address or credential in a source is that user's to answer too, and the
// listener serves it to a device of theirs (UserServer.ownSecret).
//
// ApproveAsk approves a run ask, and the yard then runs the one command the
// ask holds, as the operator (design yardr-x3g8, section 3.6). It is the
// first call here that causes an operator's command, and what it can cause
// is the store's fixed list (store.ApproveAsk) and nothing else. It is the
// operator's device's and no other's: a run ask for a user's own
// subscription, which that user approves on the socket, is not served to a
// device of theirs.
//
// ApproveSetup approves a setup ask with the preset pick and the account
// together, and the yard then applies the pack, takes the account, and
// grants the preset picked, as the operator (design yardr-7d4e, section
// 3.6). Like GiveSecret it carries a secret a person typed, on its way to
// the file a source's credential is read from, or the candidate taken
// instead, or on an update nothing: the account that stands is kept. Like
// ApproveAsk it is the operator's device's and no other's. Down the link from
// the edge the account typed is a secret as GiveSecret's is: a hosted yard
// takes it, and any other refuses it, but takes the other two
// (UserServer.call). The argument host is the host of a server of the
// operator's own that the card asked for (the card's host_template names the
// address it fills), and site is the site the card asked for beside it (its
// site_template): each typed by them on the card, never an asker's, held to
// what a base is, and carried out before the account is written so that the
// key is given for the host (and site) the calls go to. A client from before
// either leaves it out, and the calls go to the pack's own address. sign_in
// is the choice of sign-in the card offered (its sign_in), yardr where none
// is named and left out on a card that offered none.
//
// Each of the three, and AnswerAsk for a pick on a mapping ask, takes the
// argument weighed: the client's word that its person saw the weight of a
// weighty card before approving it (design yardr-ekmx 3.3). The yard
// refuses a weighty card without it and checks nothing more, so it is the
// client's gate that stands behind the word. A client from before it leaves
// it out, and a routine card asks for none.
//
// SourceGrants reads every grant of the yard's sources: who may call what
// (each call with its kind, so that a client without the sources' files tells
// a read from an update), as whom, and each call's own when, by whom and on
// which card (design yardr-ekmx 3.4). It changes nothing and carries no
// secret, but the whole grant graph is the operator's to read, so it is here
// and not in Calls.
//
// SessionScreen reads what a running session's pane shows: its visible
// screen with the ANSI styling, so the operator sees whether something
// hangs. It changes nothing, but a screen can show what an agent printed,
// a secret among it, so it is the operator's to read and no one else's.
//
// Line reads one depot's line: its governing flows with their stages,
// who serves each stage, the stage files and the prompts, whole (design
// yardr-y1cn 3.1). It changes nothing, but a cmd and a prompt are told to
// a device of the operator alone, as a screen is, so it stands here
// beside SessionScreen under the same transport rule.
//
// Groups and Routes read every group and every route of the yard, whole and
// as the store has them, where Line reads what governs one depot: a device
// draws from them how the yard routes its work. A group's config holds a
// cmd, a prompt and the path of an env file, so both are the operator's to
// read here, under Line's transport rule; on the socket they stay reads as
// any other.
//
// Prime reads what a crew member's session is given at prime from files and
// settings: its role file as the session reads it (the First run section
// folded once the setup is done, as `yardr prime --crew` folds it), what
// the prime says of the operator, the titles of the memories it lists, and
// the rules files each depot's checkout carries. It changes nothing, and
// it answers no part of the session's own state (handoff, inbox, timers,
// asks), nor a memory's body, nor a depot's `.yardr/depot.md`. A role and a
// rules file are the operator's to read, as a cmd and a prompt are for
// Line, and unlike Line it is no device's at all: it is the socket's
// alone, as the device pairing's calls are (socketOnly), so the listener
// answers it as a method the yard does not have, to a device of the
// operator too, and down the link from the edge alike.
//
// Teammates reads the yard's teammates: one row per address of the
// standing web_jwt_users mapping, each with its yard user name, role,
// email, who invited them and when, and their devices with last use. A
// row with devices is paired; a row without is waiting. Whether anyone
// signed in over the edge's web door is not told: nothing at the yard
// records it. It is the operator's to read: on the socket it is a read,
// served as every read of the store is to a caller on the yard's
// machine, and on the listener it is there for a device of the operator
// and for no other caller, since the mapping is theirs. It changes
// nothing, but the operator's device token goes with the request, so the
// listener takes it only over https or from the yard's own machine, like
// the other calls of this list, and down the link from the edge from a
// paired device of the operator, as an approval.
//
// UninviteTeammate files the removal of a teammate: the run ask
// `user uninvite <user>` on a new bead, addressed to the yard's
// operator, as AskNew files it. It files the ask and no more: approval,
// the edge-first removal and the retry are the card's built path, and
// approving from the same device uses ApproveAsk. It refuses a user the
// yard has not, one no mapping names, and the caller's own user. On the
// socket it files as its actor, as AskNew does; on the listener it is
// there for a device of the operator and for no other caller. The
// operator's device token goes with the request, so the listener takes
// it only over https or from the yard's own machine, like the other
// calls of this list, and down the link from the edge from a paired
// device of the operator, as an approval.
//
// TelemetryShow reads what yardr telemetry show prints: the switch, the
// install id with its pseudonymous sentence, and the next request or why
// there is none. It changes nothing, but the id groups the yard's events
// across time, so it is the operator's to read and no one else's: its
// socket class is Operator, and the listener serves it to an operator's
// device alone.
// TelemetrySet turns the switch on or off through the CLI's own
// functions, so consent bookkeeping is the same however it is turned. It
// is the operator's to change, and this device call is never served down
// the yard link from the edge. A hosted customer without a terminal uses
// the web view's control through its separate web link, where the view
// verifies the gateway's JWT and maps it to a yard user.
//
// PutStageFile saves the stage file of a stage of a store flow, as `yardr flow
// set-stage` does, and CopyRepoFlows copies the flows of a depot's repository
// into the store, as `yardr flow copy-repo` does: what a crew member or a user
// proposes as a card, the operator makes from a paired device at once. Both
// write what whoever works a bead is shown and told, so both are weighty code
// and take the argument weighed, as the approval of such a card does: the
// store refuses a call without it before anything is written. Both are the
// operator's in the store (ActChangeFlow) as well as here, so the pane of a
// crew member or of a bead's agent on the socket still files a card. The
// operator's device token goes with the request, so the listener takes them
// only over https or from the yard's own machine, never from the router's
// peer, and down the link from the edge from a device of the operator on a
// hosted yard and, on any other, in a call that came sealed alone
// (stageWriteInTheClear). What they write says it came by the device (via).
// PutPrompt saves a group's or a crew member's prompt, as an approved group
// set or crew set prompt card does, under the same rules (ActChangeGroup,
// ActChangeCrew in the store). PutGroupSettings changes a group's model,
// effort, login_for or limit as `yardr group set` does, held to the group as
// the device read it, and is held in the clear as they are. PutRoute sets,
// adds or removes a yard-default route as `yardr route set`, `add` and `rm`
// do, held to the route as the device read it, and a depot's own routes are
// not its to change.
//
// IdentityHeldPayloads reads the bodies a mapping card holds: the deliveries
// of a sender no user maps, kept beside the card until its answer, open or put
// aside. It is the person's it asks to read, and no one else's; Bead and
// UserAsks leave the bodies out, because agents and the whole queue read those
// before the person picks. Once the card is answered a body is a hook event,
// which its answer names (`delivered` on the ask of Bead and UserAsks) and
// HookPayload reads. HookPayload reads the stored body of one hook event, as
// `yardr hook show <seq>` does, with a declared body secret removed; on the
// socket it is any caller's read, and here it is the operator's, since a
// delivery is the sender's words. The operator's device token goes with the
// request, so the listener takes both only over https or from the yard's own
// machine, and down the link from the edge from a paired device of the
// operator, as an approval. A call that came down the link plain lets the edge
// read the reply with the token; one that came sealed it cannot read.
//
// DevicePairOpen opens a pairing for one device of one user, as `yardr
// user device pair` does, and answers its code and expiry;
// DevicePairState reads a directly opened pairing back with its code and
// QR string, so a reopened window shows the same pairing again. It does
// not read an approval-opened pairing, whose code is returned only in
// that approval's AskApproved.Pairing response; and
// DevicePairClose ends it, as `yardr user device pair --end` does. The
// three are the socket's alone: a device token never opens a pairing, so
// the listener serves them to no device, not even the operator's, and
// answers each as a method the yard does not have, down the yard link
// from the edge alike (UserServer.operatorCall).
var OperatorCalls = map[string][]string{
	"GiveSecret":           {"bead", "ask", "values", "actor", "weighed"},
	"LoginCode":            {"bead", "ask", "actor"},
	"ApproveAsk":           {"bead", "ask", "actor", "weighed", "values"},
	"ApproveSetup":         {"bead", "ask", "option", "values", "account", "actor", "weighed", "host", "site", "sign_in"},
	"SourceGrants":         {"source"},
	"SessionScreen":        {"session"},
	"Line":                 {"depot"},
	"Groups":               {},
	"Routes":               {},
	"ReadyStages":          {"type"},
	"Providers":            {},
	"ProviderStatus":       {},
	"ProviderStep":         {"kind", "step", "actor", "weighed"},
	"Prime":                {"crew"},
	"Teammates":            {},
	"UninviteTeammate":     {"user", "actor"},
	"TelemetryShow":        {},
	"TelemetrySet":         {"on", "actor"},
	"PutStageFile":         {"flow", "stage", "text", "expect_digest", "actor", "weighed"},
	"CopyRepoFlows":        {"depot", "actor", "weighed"},
	"PutPrompt":            {"depot", "group", "crew", "text", "expect_digest", "actor", "weighed"},
	"PutGroupSettings":     {"group", "set", "unset", "limit", "expect", "actor", "weighed"},
	"PutRoute":             {"op", "id", "route", "edit", "expect", "actor", "weighed"},
	"IdentityHeldPayloads": {"bead", "ask", "actor"},
	"HookPayload":          {"seq"},
	"DevicePairOpen":       {"user", "name", "actor"},
	"DevicePairState":      {},
	"DevicePairClose":      {"actor"},
	"Limits":               {"kind", "group"},
}

// socketOnly are the calls of OperatorCalls the listener serves to no
// device, not even the operator's: opening, reading and ending a device
// pairing are the socket's alone, since a device token never opens a
// pairing, and so is Prime, whose role and rules text stays off the
// listener. The link from the edge is served with the listener's mux, so
// down it they are answered as not there too.
var socketOnly = map[string]bool{
	"DevicePairOpen":  true,
	"DevicePairState": true,
	"DevicePairClose": true,
	"Prime":           true,
}

func isOperatorCall(method string) bool {
	_, ok := OperatorCalls[method]
	return ok
}

// argNames are the names of the arguments of a call docs/api.md names, of
// either list.
func argNames(method string) ([]string, bool) {
	if names, ok := Calls[method]; ok {
		return names, true
	}
	names, ok := OperatorCalls[method]
	return names, ok
}

// named are the arguments of the call method as its body gives them by
// name, in the method's order. One left out is the zero value of its type
// (null decodes to it); one the call does not have is refused, since a
// misspelt name would otherwise be a call that silently means another.
func named(method string, body json.RawMessage) ([]json.RawMessage, error) {
	names, ok := argNames(method)
	if !ok {
		return nil, fmt.Errorf("arguments: %s takes them as a JSON array: only the calls docs/api.md names take them by name", method)
	}
	var given map[string]json.RawMessage
	if err := json.Unmarshal(body, &given); err != nil {
		return nil, fmt.Errorf("arguments: %w", err)
	}
	raw := make([]json.RawMessage, len(names))
	for i, name := range names {
		raw[i] = json.RawMessage("null")
		if v, ok := given[name]; ok {
			raw[i] = v
			delete(given, name)
		}
	}
	if len(given) > 0 {
		// One stray name refuses the call, and the first by order is the one
		// said, so the refusal reads the same on every call whatever order
		// the map gives.
		name := slices.Min(slices.Collect(maps.Keys(given)))
		takes := "none"
		if len(names) > 0 {
			takes = strings.Join(names, ", ")
		}
		if _, secret := OperatorCalls[method]; secret || method == "ActCard" { // ActCard may carry GiveSecret's values
			// Not said back: a client that put a secret's value where a name
			// goes would read it in the refusal.
			return nil, fmt.Errorf("an argument: %s has none of that name (it takes %s)", method, takes)
		}
		return nil, fmt.Errorf("argument %q: %s has none of that name (it takes %s)", name, method, takes)
	}
	return raw, nil
}
