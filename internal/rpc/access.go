package rpc

import (
	"context"
	"fmt"

	"yardr.dev/yardr/internal/store"
)

// Class is who may make a call on the socket, as Access gives it. It is a
// line the socket draws before a call reaches the store, from the store's
// own records of who the caller is (store.CallerOf), so a method whose own
// check was forgotten is still not open to a bead's agent. The store's
// checks stay where they are: a call let through here is checked there as
// before, so nothing is let in that was refused.
type Class int

const (
	// Unclassed is no class: a method with none is refused to every
	// caller but the yard's own process, as an agent is refused what is
	// not marked for it. The test of this file holds every served method
	// to a class.
	Unclassed Class = iota
	// Read is anyone's: it changes nothing.
	Read
	// Agent is what a bead's agent may do from its session's pane, the
	// work itself: note, ask, mail, create and update beads, move its own
	// with an outcome, hold or close it, add an edge, call a source its
	// grants allow. What it adds it may not take away. The store refuses it
	// lifting a hold or removing a blocks edge, closing a bead not its own,
	// changing a bead's type or depot, and choosing a new bead's flow or a
	// stage past its first.
	Agent
	// Admin is what defines how the yard works (groups, routes, flows,
	// crew, depots, packs): the operator's and the crew's, the yardmaster
	// among them, and no bead's agent's.
	Admin
	// Operator is the operator's alone (the store's operatorOnly): no
	// agent, of a bead or of the crew.
	Operator
	// Daemon is the daemon's alone (the store's daemonOnly): the writes
	// the pane checks read back, and the session lifecycle.
	Daemon
	// DaemonOrOperator is the daemon's or the operator's: no agent's.
	DaemonOrOperator
)

// allows reports whether a caller of kind may make a call of class c.
// The yard's own process and a person outside every pane (or an exec
// session's command, the operator's own) are let through to the store's
// checks, but for the daemon's calls; a bead's agent's pane only to what
// is read or marked for agents, and a crew member's to all but the
// operator's and the daemon's.
func (c Class) allows(kind store.CallerKind) bool {
	switch kind {
	case store.CallerUnknown:
		return c == Read
	case store.CallerOwner:
		return true
	case store.CallerDaemon:
		return c != Unclassed
	case store.CallerScript:
		// The operator's command, as the group: served as a person's
		// terminal is (store.CallerScript).
		kind = store.CallerPerson
	}
	switch c {
	case Read, Agent:
		return true
	case Admin:
		return kind != store.CallerBead
	case Operator, DaemonOrOperator:
		return kind == store.CallerPerson
	}
	return false
}

// allowed refuses the call name when the caller ctx carries may not make
// it (Access). The listener's devices have their own list (UserServer) and
// carry no caller, so this is the socket's line.
func allowed(ctx context.Context, st *store.Store, name string) error {
	c := Access[name]
	kind, err := st.CallerOf(ctx)
	if err != nil {
		return err
	}
	if c.allows(kind) {
		return nil
	}
	if kind == store.CallerUnknown {
		return fmt.Errorf("%s is refused because the socket peer could not be identified", name)
	}
	// In the store's words where it has its own check of the kind.
	switch c {
	case Daemon:
		return fmt.Errorf("%s is the daemon's alone", name)
	case Admin:
		return fmt.Errorf("%s is the operator's or the crew's, not for a bead's agent; this is %s", name, kind)
	case Operator, DaemonOrOperator:
		return fmt.Errorf("%s is the operator's alone; this is %s", name, kind)
	}
	return fmt.Errorf("%s has no class on the socket (rpc.Access), so no agent may make it; this is %s", name, kind)
}

// Access is the class of every method the socket serves (newAPI): who may
// make it. A method added to store.API is refused to every pane until it
// is given one here, and the test of this file fails until then.
var Access = map[string]Class{
	// Beads.
	"CreateBead":     Agent, // but a pin of its flow or a stage past its first (store.CreateBead)
	"FileBead":       Agent, // but from a bead's agent's pane, which files for its own bead's originator alone (store.FileBead)
	"WithdrawBead":   Agent, // but its filer's own filing alone (store.WithdrawBead)
	"RewordBead":     Agent, // but its filer's own filing alone (store.RewordBead)
	"GetBead":        Read,
	"ListBeads":      Read,
	"OwnBeads":       Read,
	"Ready":          Read,
	"AllHoldingDeps": Read,
	"Dispatchable":   Read,
	"SidingBeads":    Read,
	"UpdateBead":     Agent, // but a pin of its flow, its type or depot (store.UpdateBead)
	// A move is held by the store to the edges its flow allows, and to the
	// members of the stage's group: it is no wider than an outcome.
	"Advance":     Agent,
	"AdvanceNote": Agent, // but along done-safe's edge on a security path (store.AdvanceNote)
	"Done":        Agent,
	"CloseBead":   Agent,    // its own bead alone (store.CloseBead)
	"RemoveBead":  Operator, // a memory removed for good is the operator's alone (store.RemoveBead)
	"Reopen":      Admin,
	"SetHold":     Agent, // but not to lift a hold (store.SetHold)
	"Release":     Agent,
	"FoldBeads":   Admin, // the shaper's, the yardmaster's and a person's; no bead's agent folds (store.FoldBeads also asks checkCloseOwn of every member)
	"Unfold":      Agent, // the members of its own carrier alone (store.Unfold)

	"AddDep":               Agent,
	"RemoveDep":            Agent, // but not a blocks edge (store.RemoveDep)
	"Deps":                 Read,
	"AllDeps":              Read,
	"OpenBlockers":         Read,
	"HoldingDeps":          Read,
	"BlockerCycles":        Read,
	"CheckBlockers":        Read,
	"CheckFor":             Read,
	"Family":               Read,
	"Discovery":            Read,
	"AddLink":              Agent, // but not a change to the tracks link of a pr bead past triage (store.AddLink)
	"RemoveLink":           Agent, // but not the tracks link of a pr bead past triage (store.RemoveLink)
	"MoveLink":             Admin,
	"MoveLinkSource":       Admin, // a crew member's call only under a delegated pack record, for the declared-source fold; checked in the store (ActMoveLinks)
	"MoveSourceRecords":    Admin, // as MoveLinkSource, checked in the store (ActMoveSource)
	"Links":                Read,
	"IssueLinks":           Read,
	"AddNote":              Agent,
	"AddNoted":             Agent,
	"AddNotedAs":           Agent,
	"AckNote":              Agent,
	"MarkNoteTold":         Admin,
	"MarkNoteUntold":       Admin,
	"Notes":                Read,
	"NoteBlob":             Read,
	"NoteFileBlob":         Read,
	"SandboxBlob":          Read,
	"SandboxNoteFileBlob":  Read,
	"KeptPageBlob":         Read,
	"KeptPageNoteFileBlob": Read,
	"KeptPageCanSee":       Read,
	"KeptPageEventsOK":     Read,
	"Pages":                Read,
	"ReplaceNotePage":      Agent,
	"PublishPage":          Agent,
	"SharePage":            Agent,
	"ErasePage":            Operator, // checked in the store to originator or operator (store.ErasePage)
	"MailBlob":             Read,
	"Delegation":           Read,
	"DelegationBlob":       Read,
	"Delegations":          Read,
	"DeliveryBlob":         Read,
	// A delegated pack apply's record, started and finished by the
	// yardmaster's run: a crew member's call, checked in the store.
	"StartDelegatedPack":  Admin,
	"FinishDelegatedPack": Admin,

	// Asks. An agent asks and takes its ask back; answering is a person's.
	"AddAsk":               Agent,
	"AskNew":               Agent,
	"AddAnswer":            Admin,
	"AddAnswerExpected":    Admin,
	"UserAsks":             Read,
	"UserOpenAsks":         Read,
	"OpenAskBeads":         Read,
	"Waiting":              Read,
	"BeadMoves":            Read,
	"MoveBead":             Admin,    // as AnswerAsk: a person or the crew, no bead's agent
	"IdentityHeldPayloads": Operator, // the raw body is only for the person the card asks
	"WriterAsks":           Read,
	"Bead":                 Read,
	"Cards":                Read,
	"GetCard":              Read,
	"ActCard":              Agent, // then the class of the write its action stands for (cards.Writes): take_back alone for an agent
	"Arrivals":             Read,
	"Flows":                Read,
	"Limits":               Read, // a read of the sources' limits commands; writes nothing
	"ETACell":              Read,
	"BeadStays":            Read,
	"TakeBead":             Admin, // as AnswerAsk: a person or the crew, no bead's agent
	"AnswerAsk":            Admin,
	"DeferAsk":             Admin,
	"DeclineAsk":           Admin,
	"AnswerAskExpected":    Admin,
	"DeferAskExpected":     Admin,
	"DeclineAskExpected":   Admin,
	"TakeBackAsk":          Agent,
	"UseAsk":               Agent,
	"FallThroughStageAsk":  Admin, // the daemon's waits scan alone, as LogDispatch
	"GiveSecret":           Admin,
	"LoginWait":            Admin,
	"LoginWaitReady":       Read,
	"LoginCode":            Operator,
	"ShowLoginCode":        Admin,
	"ApproveAsk":           Admin,
	// A dry run of a crew set card shows what the card would: the prompt
	// a member runs now, whole, which Line keeps to the operator. It is
	// the command's own class, no reader's.
	"PlanRun": Admin,
	// What a connector setup would carry out names the file an account is
	// taken from; yardr connector setup reads it as the operator, who
	// alone may carry it out.
	"ConnectorSetupOf": Admin,

	// Depots, groups, routes, flows: how the yard routes its work.
	"PutDepot":       Admin,
	"Depots":         Read,
	"GetDepot":       Read,
	"DeleteDepot":    Operator,
	"PutGroup":       Admin,
	"SetGroup":       Admin,
	"Groups":         Read,
	"GetGroup":       Read,
	"DeleteGroup":    Admin,
	"RenameGroup":    Operator,
	"AddRoute":       Admin,
	"SetRoute":       Admin,
	"Routes":         Read,
	"DeleteRoute":    Admin,
	"PutFlow":        Admin,
	"PutStageFile":   Admin, // the store holds it to the operator; the operator's paired device makes it on the listener
	"CopyRepoFlows":  Admin, // as PutStageFile
	"PutPrompt":      Admin, // as PutStageFile
	"ListFlows":      Read,
	"GetFlow":        Read,
	"DeleteFlow":     Admin,
	"SetFlowPointer": Admin,
	"FlowPointers":   Read,
	"RepoFlows":      Read,
	"DepotFlows":     Read,
	"NextStages":     Read,
	"FlowMap":        Read,
	"Stranded":       Read,
	// As PutPrompt, for a group's model, effort, login_for and limit: the store
	// holds model and effort to the operator (checkGroupDefine).
	"PutGroupSettings": Admin,
	// As SetRoute, AddRoute and DeleteRoute, for the yard-default routes: the
	// store holds a removal to the operator or the yardmaster (ActRemoveRoute).
	"PutRoute": Admin,

	// Sessions: the daemon records them, and the pane checks read them.
	"Claim":               Daemon,
	"MarkRunning":         Daemon,
	"EndSession":          Daemon,
	"MarkStopped":         Daemon,
	"MarkCountDue":        Daemon,
	"SetHandle":           Daemon,
	"RecordUsage":         Daemon,
	"MarkCleaned":         Daemon,
	"SnoozeSession":       Agent, // its own pane's session alone, and the two snooze keys alone (store.SnoozeSession)
	"GetSession":          Read,
	"Sessions":            Read,
	"ListSessions":        Read,
	"Unstopped":           Read,
	"ClosedWithWorkspace": Read,
	"Uncounted":           Read,
	"FailureCount":        Read,
	"SessionScreen":       Operator, // a screen can show what an agent printed, a secret among it
	"InterruptSession":    Operator, // it presses Escape in an agent's pane, stopping its turn
	"ClearNudgeHold":      Operator, // a person lifts the hold on yardr's typing into a pane after looking at it
	"Line":                Operator, // a cmd and a prompt are the operator's to read
	"ReadyStages":         Operator, // ready stages carry a line's commands and prompts
	"Providers":           Operator, // model listers run the installed agents on the yard's machine
	"ProviderStatus":      Operator, // the plan and usage of the operator's subscriptions, and the words of a limits command that failed
	"SourceStatus":        Operator, // which sources are connected, and how each service last answered
	"ProviderStep":        Operator, // files a provider step on the operator's provider journal
	"Prime":               Operator, // a role and a depot's rules are the operator's to read, and on the socket alone

	// The log and the store.
	"Events":         Read,
	"EventsOfKind":   Read,
	"SignedOutKinds": Read,
	"EventsSince":    Read,
	"Head":           Read,
	"LogDispatch":    Admin,
	"Snapshot":       Read,
	"Prune":          DaemonOrOperator,
	"Backup":         DaemonOrOperator,
	"Settings":       Read,
	"SetSetting":     Admin,
	"TelemetryShow":  Operator, // the install id and next request are the operator's alone
	"TelemetrySet":   Operator, // the store's ActChangeSetting gate refuses anyone but the operator
	"SetSwitch":      Operator, // as TelemetrySet

	"RecordGOCACHEOld": Admin,
	"GOCACHEOldDirs":   Read,
	"RemoveGOCACHEOld": Admin,

	// Crew. What the daemon records of a crew member's session is its own,
	// as a bead session's is; a stop by yardr down or yardr crew stop is
	// a person's too.
	"PutCrew":              Admin,
	"Crew":                 Read,
	"GetCrew":              Read,
	"DeleteCrew":           Admin,
	"SetCrewEnabled":       Admin,
	"CrewStarting":         DaemonOrOperator, // a handle the daemon's alone (store), a clear the operator's (yardr down)
	"CrewStarted":          Daemon,
	"CrewSettled":          Daemon,
	"CrewStopped":          Admin,
	"CrewGone":             Daemon,
	"CrewLeft":             Daemon,
	"CrewStatus":           Daemon,
	"SetCrewHandle":        Daemon,
	"CrewStartFailed":      Daemon,
	"RequestRestart":       Admin,
	"MarkRotationAsked":    Daemon,
	"MarkContextAsked":     Daemon,
	"SetContext":           Daemon,
	"MarkNotified":         Daemon,
	"CrewStartingFor":      DaemonOrOperator, // as CrewStarting
	"CrewStartedFor":       Daemon,
	"CrewSettledFor":       Daemon,
	"CrewStoppedFor":       Admin,
	"CrewGoneFor":          Daemon,
	"CrewLeftFor":          Daemon,
	"CrewStatusFor":        Daemon,
	"SetCrewHandleFor":     Daemon,
	"CrewStartFailedFor":   Daemon,
	"RequestRestartFor":    Admin,
	"MarkRotationAskedFor": Daemon,
	"MarkContextAskedFor":  Daemon,
	"SetContextFor":        Daemon,
	"MarkNotifiedFor":      Daemon,
	"RecordCrewUsage":      Daemon,
	"Journal":              Admin,
	"CrewPrime":            Read,
	"CrewPrimeFor":         Read,
	"Remember":             Admin,
	"Recall":               Read,
	"RecallJournal":        Read,
	"ExpireMemories":       Admin,
	"ExpireGeneralCards":   Admin,

	// Mail, users and their devices.
	"Mail":             Agent,
	"MailReply":        Agent,
	"ReplyMail":        Agent, // but its receiver's own mail alone (store.ReplyMail)
	"React":            Agent,
	"PutBlob":          Agent,
	"PutBlobPart":      Agent,
	"Inbox":            Read,
	"AckInbox":         Admin,
	"InboxFor":         Read,
	"AckInboxFor":      Admin,
	"AddUser":          Operator,
	"Users":            Read,
	"GetUser":          Read,
	"SetUser":          Admin,
	"DeleteUser":       Operator,
	"Teammates":        Operator, // the mapped addresses are the operator's, not for an agent or crew pane
	"UninviteTeammate": Agent,    // files an ask, as AskNew; the store refuses a bead's agent a run ask
	"InviteTeammate":   Agent,    // files an ask, as UninviteTeammate
	"AddDevice":        Admin,
	"Devices":          Read,
	"RemoveDevice":     Admin,
	"DevicePairOpen":   Admin,
	"DevicePairState":  Operator, // the open pairing's code is the operator's, not for an agent or crew pane
	"DevicePairClose":  Operator,
	// One's own pairing from the web view: the socket lets a person's own
	// process (the view among them) call it, and no agent's pane; the user
	// it names is the web session's, which the view alone supplies.
	// OpenSelf and CodeSelf are in neither Calls nor OperatorCalls, so no
	// device is served them; CloseSelf is in Calls with its user as its
	// self argument, so the listener serves it to any device for its own
	// user's pairing alone (asUser holds the user to the caller's).
	"DevicePairOpenSelf":   Operator,
	"DevicePairCloseSelf":  Operator,
	"DevicePairCodeSelf":   Operator,
	"DevicePairAskOwn":     Operator,
	"UserInbox":            Read,
	"AckUserInbox":         Admin,
	"MailExchange":         Read,
	"AckUserMail":          Admin,
	"UserNotifications":    Read,
	"AckUserNotifications": Admin,
	"Conversation":         Read,
	"AddTimer":             Admin,
	"Timers":               Read,
	"RemoveTimer":          Admin,
	"FireTimers":           Admin,
	"FoldSidings":          Admin,

	// Previews: a crew member proposes and may stop its own; approval,
	// refusal, restart and forgetting are the yard's person's alone. A
	// watch of a bead's files is started by an agent working the bead,
	// its originator or an operator, which the store decides.
	"ProposePreview": Agent,
	"WatchPreview":   Agent,
	"Previews":       Read,
	"GetPreview":     Read,
	"ApprovePreview": Operator,
	"RefusePreview":  Operator,
	"RestartPreview": Operator,
	"PreviewHead":    Read,
	"PreviewStop":    Agent,
	"ForgetPreview":  Operator,

	// Who someone is in a source, what they follow, and speaking there as
	// a crew member.
	"SetIdentity":             Admin,
	"AddSubscription":         Admin,
	"AddSubscriptionKind":     Admin,
	"RemoveSubscriptions":     Admin,
	"RemoveSubscriptionsKind": Admin,
	"RemoveSubscription":      Admin,
	"RemoveSubscriptionKind":  Admin,
	"Unwatch":                 Admin,
	"FollowThread":            Admin,
	"UnfollowThread":          Admin,
	"Threads":                 Read,
	"Replying":                Admin,
	"ReplyingWithFormat":      Admin,
	"Replied":                 Admin,
	"Opening":                 Admin,
	"Opened":                  Admin,
	"AllowOpening":            Admin,
	"SettingState":            Admin,
	"StateSet":                Admin,

	// Hooks and sources. A source call is checked against its grants.
	"PutHook":           Admin,
	"Hooks":             Read,
	"GetHook":           Read,
	"DeleteHook":        Operator,
	"HookPayload":       Read,
	"DeliveryFiles":     Read,
	"EventsOfHook":      Read,
	"PutSource":         Admin,
	"Sources":           Read,
	"GetSource":         Read,
	"SetSource":         Admin,
	"KeySource":         Admin,
	"KeyUser":           Admin,
	"KeyUserCredential": Admin,
	"DeleteSource":      Admin,
	"UnignoreSource":    Admin,
	"GrantSource":       Admin,
	"RevokeSource":      Admin,
	"SourceGrants":      Read,
	"SourceCalls":       Read,
	"SessionCalls":      Read,
	"CallSource":        Agent,
	"LastSourceAnswers": Read,
	"SourceChecked":     Operator, // yardr source check is the operator's: it logs what the service answered
	"Pushes":            Read,
	"DropPushes":        Admin,
	"PushTried":         Admin,
	"WebhookTried":      Admin,
	"IssueMoves":        Read,
	"IssueMoveAllowed":  Read,
	"IssueMoveFailed":   Admin,
	"IssueMoved":        Admin,
	"IssueMoveSkipped":  Admin,

	// What a bead asks its person is put on the issue it tracks.
	"IssueComments":       Read,
	"IssueCommentAllowed": Read,
	"IssueCommentFailed":  Admin,
	"IssueCommented":      Admin,
	"IssueCommentSkipped": Admin,

	// Linked yards. A bead at a peer is read and noted by its agent.
	"AddPeer":            Operator,
	"Peers":              Read,
	"GetPeer":            Read,
	"DeletePeer":         Operator,
	"AllowPeer":          Admin,
	"RenamePeer":         Operator,
	"SetPeerURL":         Operator,
	"SetPeerIntake":      Admin,
	"RemovePeerIntake":   Admin,
	"SetPeerIdentity":    Operator,
	"RemovePeerIdentity": Operator,
	"PeerSend":           Admin,
	"MailPeer":           Agent,
	"PeerOutbox":         Read,
	"PeerDelivered":      Admin,
	"PeerSendFailed":     Admin,
	"PeerRefused":        Admin,
	"PeerRefusedRate":    Admin,
	"PeerSendDisallowed": Read,
	"PeerBeadSend":       Admin,
	"PeerRead":           Agent,
	"PeerReadKept":       Agent,
	"PeerNote":           Agent,
	"SettlePeerBeads":    Admin,
	"PeerFetches":        Read,
	"PeerFetched":        Admin,
	"PeerFetchFailed":    Admin,
	"PeerBases":          Read,
	"PeerPulled":         Admin,
	"PeerPostAnswered":   Admin,
	"CheckPeer":          Read,
	"PairPeer":           Operator,
	"PairRefused":        Admin,
	"PairOpen":           Admin, // but a terminal's pairing is the operator's alone, and a card's the yardmaster's on a user's fresh word (store.ActPairCard)
	"GetPairing":         Read,
	"PairAnswer":         Operator,
	"PairName":           Operator,
	"PairClose":          Operator,
	"PairCallRegister":   Admin, // but a call's card is the operator's, and the yardmaster's on a user's fresh word (store.ActPairCard)
	"PairCallClose":      Operator,

	// Packs.
	"RecordPack": Admin,
	"Packs":      Read,

	// Policy. A read: it changes nothing, and whoever asks is told only
	// what the policy tells the actor it names.
	"May": Read,
	// Who the socket takes its caller to be: what it decides on every call
	// already, so anyone may ask, the unidentified too.
	"CallerKind": Read,
}
