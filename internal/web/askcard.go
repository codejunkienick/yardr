package web

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
)

// AskCard is one open ask as the ask partial renders it: the bead page's
// ask and a wait's ask reason read as one card in both places. The bead
// page builds it from its stored ask, the overview from the wait's reason;
// the partial never sees which.
type AskCard struct {
	Bead string
	Ask  uint64
	// OnBead is whether the card stands on its bead's page: the page is
	// then the card's about line, and the card answers with the page's full
	// form, giving and approving where the gate allows. Away from it the
	// card names its bead and answers with the overview's form, which offers
	// no giving and approves a weighty card alone (Approve).
	OnBead bool
	// Yard is the yard's name, for the sentences that say where an approval
	// or a giving lands.
	Yard string
	// Title, Stage and Topic are the bead's own, for the about line a card
	// away from its bead's page names it by: Topic is the bead's topic
	// without its prefix, "" where it has none, which the line then leaves
	// out.
	Title, Stage string
	Topic        string
	// Weight is the card's weight, each class with the yard's line as
	// letters (lettered), absent on a routine card.
	Weight []store.AskWeight
	// Question is the question; Age how long it waits, which the head says
	// beside the ask's number.
	Question string
	Age      string
	// Asker is who asked; Talk is the conversation with them
	// (/talk?with=<asker>), "" where the viewing user may not write to
	// them.
	Asker string
	Talk  string
	// Context are the ask's context lines; Says names their speaker above
	// them on a run card (<asker> says:).
	Context []string
	Says    bool
	// Signed are a run card's annotations, each headed by its own author,
	// so they stand after the asker's lines (store.BeadAsk.Says).
	Signed []string
	// Options are the ask's options in order; Recommend the recommended
	// one's number with why in a line, both absent when nothing is
	// recommended. Several makes the options boxes to tick, one or more,
	// and Recommended holds every recommended option when there are two or
	// more (Recommend is the first of them), why for all, which the card says
	// once, under Recommend's row.
	Options     []store.AskOption
	Recommend   int
	Why         string
	Several     bool
	Recommended []int
	// Default are the options the yard takes where nobody answers by DefaultBy
	// (store.DefaultAsked), in card order, and DefaultBy that time as a person
	// reads it: the card says both above its answer row (DefaultLine) and marks
	// the rows. Both absent on an ask that names none.
	Default   []int
	DefaultBy string
	// Taken is set on a card whose ask the yard took by default: the card then
	// says so (TakenLine) and offers Change, the options as they were, instead
	// of the answer row.
	Taken *cardTaken
	// Aside says when a card the person put aside comes back, "Put aside until
	// 15:04", under the question: the card keeps its options and its buttons, so
	// that it is answered before it does (askaside.go). "" on any other card.
	Aside string
	// Files are the ask's context files, a before and an after, above the
	// options; an option's own file is on the option (OptionRows). Home is the
	// yard's, where the first of a text is read from.
	Files []askFile
	home  string
	// Secret and Run are the yard's blocks, each nil on any other ask;
	// Mapping is whether the ask maps an identity.
	Secret  *cardSecret
	Run     *cardRun
	Mapping bool
	// Follows are the commands that run after the card's own once it is
	// approved or their option is picked, in order (store.FollowAsked).
	Follows []cardFollow
	// About are the other beads the ask is about; Held the held messages
	// the addressed person may read. Both stand on the bead's page alone.
	About []store.AboutBead
	Held  []string
	// User is who the run sentences name: the ask's To, who an
	// approval would be called as.
	User string
	// Form is whether the answer form stands: the view acts. Rev is the
	// bead's revision the form carries; Action where it posts. Picks is
	// whether an option can be chosen, and the card's answer button stands:
	// on a weighty mapping card that is only where the window holds the
	// gate, for an operator, whose pick then rides the fresh sign-in
	// (beadAnswer); everywhere else the card keeps its footplate line and
	// its options are rows to read. Words the words field, Answer the
	// words-alone button. The words field stands on every card but a
	// secret's, a run card's included: the yard refuses a decline
	// without its reason, so the reason needs a field wherever Decline
	// stands, though those cards take no words as an answer and offer no
	// Answer.
	Form   bool
	Rev    string
	Action string
	Picks  bool
	Words  bool
	Answer bool
	// ReadOnly is whether the card says how to answer it elsewhere: away
	// from its bead's page, in a view that acts as no one, which draws no form.
	ReadOnly bool
	// Approve is whether a run card's approval controls stand: its
	// button, with the fields the card asks for (approvable).
	Approve bool
	// ShowsCode is a code card's (store.Ask.ShowsCode): LoginCode is the
	// code the yard holds for the viewer, "" once it holds none, when the
	// card shows LoginGone, the refusal, in its place.
	ShowsCode bool
	LoginCode string
	// Give is whether a secret card's giving controls stand: its concealed
	// fields and Give button, on its bead's page alone where the operator's
	// window holds the gate, under a fresh sign-in. A member gives their
	// own login input from a paired device, so the hosted page offers no
	// giving to a member.
	Give bool
}

// ID is the ask card's id, made safe for selectors that find preserved fields.
func (c AskCard) ID() string {
	return elementID("ask", c.Bead, strconv.FormatUint(c.Ask, 10))
}

// WordsID is the id of the card's preserved words field.
func (c AskCard) WordsID() string {
	return elementID("words", c.Bead, strconv.FormatUint(c.Ask, 10))
}

// OptionsID is the id of the card's options list. A page that reads itself
// again at every event keeps the list (hx-preserve) by it, so that the option
// a person chose is still chosen after the swap, and not the recommended one
// again under their hand.
func (c AskCard) OptionsID() string {
	return elementID("options", c.Bead, strconv.FormatUint(c.Ask, 10))
}

// OptionID is the id of one option's radio, or its box on a several card,
// which its row's label names.
func (c AskCard) OptionID(n int) string {
	return elementID("option", c.Bead, strconv.FormatUint(c.Ask, 10), strconv.Itoa(n))
}

// optionRow is one option as the card draws its row: its number, its label and
// what choosing it does, whether it is a recommended one, with the ask's why
// where it is the first of them, and whether the card draws it chosen. Answer
// is what the card's button reads while the option is chosen.
type optionRow struct {
	N                  int
	Label, Consequence string
	Rec, Chosen        bool
	// Default is whether the yard takes the option where nobody answers.
	Default     bool
	Why, Answer string
	// File is the option's picture or text, nil where it has none.
	File *askFile
	// Several is whether the row is a box to tick beside others, which only
	// a card that can be answered has, and Alone whether it is You decide,
	// which the yard refuses beside any other pick.
	Several, Alone bool
}

// OptionRows are the card's options as its rows, numbered from 1 as the
// answer names them.
func (c AskCard) OptionRows() []optionRow {
	chosen := c.ChosenSet()
	boxes := c.Several && c.Form && c.Picks
	out := make([]optionRow, len(c.Options))
	for i, o := range c.Options {
		n := i + 1
		out[i] = optionRow{N: n, Label: o.Label, Consequence: o.Consequence, Rec: c.recommends(n), Chosen: slices.Contains(chosen, n),
			Default: slices.Contains(c.Default, n), Answer: answerLabel(n, o.Label), Several: boxes, Alone: boxes && o.Label == store.YouDecide, File: newOptionFile(c.home, o)}
		// An ask has one why for its recommendation, whether that is one option
		// or several, so the card says it once: under the first recommended
		// option, which is Recommend. The others keep their frame and their mark.
		if n == c.Recommend {
			out[i].Why = c.Why
		}
	}
	return out
}

// Layout is how the card lays its options out, by what their files are:
// "tiles" where every option the asker wrote has a picture (the You decide
// the yard adds has none), "texts" where any has a text, which then stand side
// by side, and "" for rows, where an option's file stands under its label.
func (c AskCard) Layout() string {
	var writers, images, texts int
	for i, o := range c.Options {
		if i == len(c.Options)-1 && o.Label == store.YouDecide {
			continue
		}
		writers++
		switch {
		case o.File == nil:
		case o.File.Kind() == "image":
			images++
		case o.File.IsText():
			texts++
		}
	}
	switch {
	case writers > 0 && images == writers:
		return "tiles"
	case texts > 0:
		return "texts"
	}
	return ""
}

// askTextMax is how much of a text a card shows: the first 64 KiB, with a link
// to the whole where there is more.
const askTextMax = 64 << 10

// askFile is one file of an ask as its card draws it, by what its bytes say: a
// picture is shown, a plain text is shown in the card, and any other file, a
// page included, is a link. Every one is opened whole at its blob's address.
type askFile struct {
	// URL is the blob's path, as the bead page links a note's file.
	URL string
	// Name is the file's name, the first 8 of its hash where it has none.
	Name string
	// Kind is "image", "text" or "link".
	Kind string
	// Text is the first askTextMax bytes of a text, as letters, and Cut says
	// the file has more.
	Text string
	Cut  bool
}

// newAskFile is f as the card draws it, its text read from the yard at home.
// A text the yard cannot read is a link.
func newAskFile(home string, f store.BlobRef) askFile {
	out := askFile{URL: blobURL(f.Hash, f.Name), Name: f.Name, Kind: "link"}
	if out.Name == "" {
		out.Name = f.Hash[:min(8, len(f.Hash))]
	}
	switch {
	case f.Kind() == "image":
		out.Kind = "image"
	case f.IsText():
		if text, cut, err := readAskText(home, f); err == nil {
			out.Kind, out.Text, out.Cut = "text", text, cut
		}
	}
	return out
}

// newOptionFile is the file of the option o, nil where it has none.
func newOptionFile(home string, o store.AskOption) *askFile {
	if o.File == nil {
		return nil
	}
	f := newAskFile(home, *o.File)
	return &f
}

// askFiles are refs as the card draws its context files.
func askFiles(home string, refs []store.BlobRef) []askFile {
	var out []askFile
	for _, f := range refs {
		out = append(out, newAskFile(home, f))
	}
	return out
}

// readAskText is the first askTextMax bytes of the text f, as letters only
// (store.NoteLetters), as a note's words are drawn, and whether it has more.
// A cut that lands inside a character drops the part of it.
func readAskText(home string, f store.BlobRef) (text string, cut bool, err error) {
	// The hash is from the ask the yard stored, which held it to a blob's name
	// when it was written, but the file is opened by it here, and as the route
	// that serves a blob checks the name before the file does, so does this.
	if len(f.Hash) != 64 || strings.Trim(f.Hash, "0123456789abcdef") != "" {
		return "", false, fmt.Errorf("%q is no blob's name", f.Hash)
	}
	file, err := os.Open(store.BlobPath(home, f.Hash))
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, askTextMax+1))
	if err != nil {
		return "", false, err
	}
	if cut = len(data) > askTextMax; cut {
		data = data[:askTextMax]
	}
	return store.NoteLetters(string(data)), cut, nil
}

// recommends is whether the ask recommends option n.
func (c AskCard) recommends(n int) bool {
	return n == c.Recommend || slices.Contains(c.Recommended, n)
}

// ChosenSet are the numbers of the options the card draws chosen: the
// recommended ones, as footplate's card does, and none where the ask
// recommends none (or one its options do not hold), when the answer button
// has nothing to answer until a person chooses. A card of one choice has at
// most one. A card taken by default draws its standing pick chosen in its
// Change, and not the recommended one: a person changes from what stands.
func (c AskCard) ChosenSet() []int {
	if c.Taken != nil {
		return c.Taken.Picks
	}
	var out []int
	for n := 1; n <= len(c.Options); n++ {
		if c.recommends(n) {
			out = append(out, n)
		}
	}
	return out
}

// Chosen is the number of the option a card of one choice draws chosen, 0
// for none: the recommended one.
func (c AskCard) Chosen() int {
	if set := c.ChosenSet(); len(set) > 0 {
		return set[0]
	}
	return 0
}

// numberList is nums as the answer button names them: "1, 3".
func numberList(nums []int) string {
	s := make([]string, len(nums))
	for i, n := range nums {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}

// answerIdle is what the answer button reads while no option is chosen.
const answerIdle = "Answer"

// answerLabel is what the answer button reads for the option it answers, as
// footplate's reads: "Answer: 1 · Move them now".
func answerLabel(n int, label string) string {
	return fmt.Sprintf("%s: %d · %s", answerIdle, n, label)
}

// AnswerIdle is answerIdle for the template, which hands it to the script
// that keeps the button's words in step with the choice.
func (AskCard) AnswerIdle() string { return answerIdle }

// AnswerLabel is what the answer button reads as the card is drawn: the
// chosen option's label, or the bare word where none is chosen. A card of
// several names the numbers ticked, "Answer: 1, 3", as the script does.
func (c AskCard) AnswerLabel() string {
	set := c.ChosenSet()
	switch {
	case len(set) == 0:
		return answerIdle
	case c.Several:
		return answerIdle + ": " + numberList(set)
	}
	return answerLabel(set[0], c.Options[set[0]-1].Label)
}

// Enter is the action of the answer form's default button. A browser presses
// that button when a person hits Enter in one of the card's text fields, and
// it takes the form's first submit button in tree order. Without a button of
// the card's own that would be a run card's Approve or, on a card with
// neither, Put aside. A person typing words chose none of them, and an answer
// is not taken back. So Enter does what the card's words button does, which
// the template draws under the same conditions: Send as a note where there
// are options, Answer where there are none. On a secret card it gives. The
// chosen option is never what Enter answers: the card's answer button names
// it, and words alone are the note. "" means Enter has nothing to do on the
// card, and its default button is disabled so that Enter submits nothing.
func (c AskCard) Enter() string {
	switch {
	case c.Taken != nil:
		// Its Change has the answer button alone, and words alone are no note.
	case c.Words && len(c.Options) > 0:
		return "send"
	case c.Words && len(c.Options) == 0 && c.Answer:
		return "answer"
	case c.Give && c.Secret != nil:
		return "give"
	}
	return ""
}

// cardSecret is what a secret ask asks for, in the yard's words, with the
// names its giving takes values for.
type cardSecret struct {
	Line string
	Env  []string
	// Login are the pack's sign-in steps for the credential, in the
	// yard's lines (store.AskSecret.LoginLines): the card says them
	// above its field, before anyone gives it.
	Login []string
	// Reach is what the value reaches, in the yard's short lines
	// (store.AskSecret.Reach): the card says it before anyone gives it.
	Reach []string
}

// cardRun is the command a run ask proposes: whole, with the yard's
// sentences for what it does, the command that takes it back with who may
// run it, and the names its approval gives values for.
type cardRun struct {
	Command     string
	Description string
	Does        []string
	// Door is the approving surface's own sentence for a card whose
	// approval answers a secret once (a device pairing): what this
	// door's carrier can read, said with the card before approval.
	// Absent on every other card.
	Door string
	// Pages maps the index of a sentence of Does to the page of the file it
	// names, and FullText is the page of the first file of the full text:
	// the links of a summary card (packFileLinks), on the bead's page for
	// a view that may open them. Both are absent on any other card.
	Pages    map[int]string
	FullText string
	Back     string
	BackBy   string
	Ask      []string
}

// pairingDoorLine is the hosted web's sentence on a device pairing card:
// its gateway carries the approval's answer, code and all, so the card says
// so before approval, as each door says its own.
const pairingDoorLine = "Approving here answers with the pairing's code in this response alone: show it to the device and to nobody else, since whoever has it within its minutes, the carrier of this approval included, could spend it first. To approve where no carrier can read it, approve at a terminal on the yard's machine or from a device paired by QR code."

// cardFollow is one follow-on of a card: its number on the card, the option
// whose pick runs it (0 under a command), and the command whole with the
// yard's sentences for it.
type cardFollow struct {
	N       int
	Option  int
	Command string
	Does    []string
}

// cardFollows are a card's follow-ons as the card draws them, cut as a device
// is told them (rpc.WithoutRunWords) when the viewer is no operator.
func cardFollows(follows []store.FollowAsked, operator bool) []cardFollow {
	var out []cardFollow
	for i, f := range follows {
		cmd, does := f.Command, f.Does
		if !operator {
			bare, _ := rpc.WithoutRunWords(&store.RunAsked{Argv: f.Argv, General: f.General, Command: f.Command, Does: f.Does}, nil)
			cmd, does = bare.Command, bare.Does
		}
		out = append(out, cardFollow{N: i + 1, Option: f.Option, Command: cmd, Does: does})
	}
	return out
}

// cardSite is where a card stands: the yard for its sentences,
// whether the window holds the gate a weighty card is approved under, whether
// the view acts as an operator, who alone may open the files behind a
// summary card, and the crew and users the viewing user may write to one of.
type cardSite struct {
	Home     string
	Yard     string
	Gate     bool
	Operator bool
	Crew     []store.CrewMember
	Users    []store.User
}

// holdsGate reports whether this window can carry a weighty card's approval:
// a view with a gateway to sign in at, on a hosted yard. approveStrong asks
// the same two things before it starts a sign-in, so the page offers the
// control exactly where a click can go on; the click asks again. A yard
// whose settings cannot be read holds none: the card then reads as it does
// where there is no gate.
func (s *Server) holdsGate(ctx context.Context) bool {
	if s.jwt == nil {
		return false
	}
	settings, err := s.st.Settings(ctx)
	return err == nil && settings[store.HostedSetting] == "true"
}

// approvable is whether a run card's approval controls stand
// (design yardr-b7kz 3.2 point 7). A routine card approves on its bead's
// page, as ever. A weighty card — any class in its weight — approves
// wherever it stands once the window holds the gate, for an operator, and
// for a member only on their own pairing or user key card (own): the click
// goes to the bead page's own handler, which starts the fresh sign-in. A
// weighty card has no gate where the window holds none, and a member's
// other weighty card has none here either: both keep the line naming where
// they are approved.
func approvable(weight []store.AskWeight, onBead, gate, operator, own bool) bool {
	if len(weight) == 0 {
		return onBead
	}
	return gate && store.Weighty(weight) && (operator || own)
}

// lettered is a card's weight as the page draws it: each line as letters on
// one line (store.OneLine), as a terminal is shown it (AskWeight.Marked). A
// line quotes what the card's own writer chose, a pack's file name among it,
// and html/template escapes such a line but leaves a mark of direction as it
// is, so the name would still reorder the text drawn around it. The class is
// the yard's own and stays: the weighty check and the approval read it and
// nothing else. The stored lines are untouched, since the approval weighs the
// card again and compares them (weightStale); the page's JSON form carries
// them as stored too, and so do the event stream and bead show --json.
func lettered(weight []store.AskWeight) []store.AskWeight {
	if weight == nil {
		return nil
	}
	out := make([]store.AskWeight, len(weight))
	for i, w := range weight {
		out[i] = store.AskWeight{Class: w.Class, Line: store.OneLine(w.Line)}
	}
	return out
}

// cardSite reads where the request's cards stand: the yard's name, whether
// the window holds the gate, and the crew and users for the Ask about this
// link. The link stands only where the view acts, so a view
// that acts as no user reads no crew and no users.
func (s *Server) cardSite(ctx context.Context) (cardSite, error) {
	yard := s.yardName(ctx)
	site := cardSite{Home: s.home, Yard: yard, Gate: s.holdsGate(ctx), Operator: s.isOperator(ctx)}
	if s.acting(ctx) == "" {
		return site, nil
	}
	var err error
	if site.Crew, err = s.st.Crew(ctx); err != nil {
		return cardSite{}, err
	}
	if site.Users, err = s.st.Users(ctx); err != nil {
		return cardSite{}, err
	}
	return site, nil
}

// talkTo is the conversation with the asker, "" where the viewing user may
// not write to them: the talk page's own check, which holds a conversation
// with a crew member or another user of the yard.
func (c cardSite) talkTo(as, asker string) string {
	if as == "" || !isTalkPeer(c.Crew, c.Users, as, asker) {
		return ""
	}
	return "/talk?with=" + url.QueryEscape(asker)
}

// Card is the bead page's ask as the ask partial renders it: under the
// page's own head, so with the ask line, and with the page's full form.
func (p BeadPage) Card(a store.BeadAsk) AskCard {
	if !p.site.Operator {
		rpc.MemberAsk(&a)
	}
	out := AskCard{
		Bead: p.Bead.ID, Ask: a.Ask, OnBead: true,
		Yard:   p.site.Yard,
		Weight: lettered(a.Weight), Question: a.Question, Age: age(time.Since(a.Since)),
		Asker: a.Asker, Talk: p.site.talkTo(p.As, a.Asker),
		Context: a.Context, Options: a.Options, Recommend: a.Recommend, Why: a.Why, Several: a.Several, Recommended: a.Recommended,
		Files: askFiles(p.site.Home, a.Files), home: p.site.Home,
		Mapping: a.Identity != nil, About: a.About, Held: p.HeldPayloads[a.Ask], User: a.To,
		Form: true, Rev: p.Bead.Revision, Action: p.Self(),
		Picks: len(a.Weight) == 0 || a.Identity == nil && len(a.Follows) == 0 || (p.site.Gate && p.site.Operator),
		Words: a.Secret == nil, Follows: cardFollows(a.Follows, p.site.Operator),
	}
	out.Answer = out.Words && len(a.Options) == 0 && a.Run == nil
	out.Says, out.Signed = a.Run != nil, a.Says
	out.Default = a.Default
	if a.DefaultAt != nil {
		out.DefaultBy = store.Clock(*a.DefaultAt, time.Now())
	}
	if a.ByDefault && a.State == store.AskAnswered.String() {
		out.Taken = p.taken(a)
	}
	if a.State == store.AskAside.String() && a.ReturnAt != nil {
		out.Aside = "Put aside until " + store.Clock(*a.ReturnAt, time.Now())
	}
	out.Approve = a.Run != nil && approvable(a.Weight, true, p.site.Gate, p.site.Operator, ownCard(a, p.As))
	out.Give = a.Secret != nil && p.site.Gate && p.site.Operator
	if a.Secret != nil {
		out.Secret = &cardSecret{Line: a.Secret.Line, Env: a.Secret.Env, Login: a.Secret.LoginLines(), Reach: a.Secret.Reach}
	}
	out.ShowsCode, out.LoginCode = a.ShowsCode, p.LoginCodes[a.Ask]
	if a.Run != nil {
		out.Run = &cardRun{Command: a.Run.Command, Description: a.Run.Description, Does: a.Run.Does, Back: a.Run.Back, BackBy: a.Run.BackBy, Ask: a.Run.Ask}
		if store.IsDevicePairRun(a.Run.Argv) {
			out.Run.Door = pairingDoorLine
		}
		// The files behind a summary card open for an operator alone, as the
		// pages answer: a link to a page that would not open is not drawn.
		if p.site.Operator {
			out.Run.Pages, out.Run.FullText = packFileLinks(p.Bead.ID, a)
		}
	}
	return out
}

// Card is the wait's ask reason as the ask partial renders it: away from
// its bead's page, so with the about line, and with the overview's form, which
// offers no giving and approves a weighty card alone. The form posts to the
// bead's handler, so the approval goes through the gate the bead page's does,
// and the page's answer takes the stage.
func (w Waiting) Card(r Reason) AskCard {
	out := AskCard{
		Bead: w.Bead, Ask: r.Ask,
		Yard: w.site.Yard, Title: w.Title, Stage: w.Stage, Topic: w.Topic,
		Weight: lettered(r.Weight), Question: r.Text, Age: age(time.Since(r.Since)),
		Asker: r.Asker, Talk: w.site.talkTo(w.As, r.Asker),
		Context: r.Context, Options: r.Options, Recommend: r.Recommend, Why: r.RecommendWhy, Several: r.Several, Recommended: r.Recommended,
		Files: askFiles(w.site.Home, r.Files), home: w.site.Home,
		Mapping: r.Identity != nil, User: r.To,
		Form: w.As != "", ReadOnly: w.As == "", Rev: w.Revision, Action: "/beads/" + url.PathEscape(w.Bead),
		Picks: len(r.Weight) == 0 || r.Identity == nil && len(r.Follows) == 0 || (w.site.Gate && w.site.Operator),
		Words: r.SecretLine == "", Follows: cardFollows(r.Follows, w.site.Operator),
	}
	out.ShowsCode, out.LoginCode = r.ShowsCode, r.LoginCode
	out.Answer = out.Words && len(r.Options) == 0 && !r.IsRun
	out.Says, out.Signed = r.IsRun, r.Says
	out.Approve = r.IsRun && approvable(r.Weight, false, w.site.Gate, w.site.Operator, r.Own && r.To == w.As)
	if r.SecretLine != "" {
		out.Secret = &cardSecret{Line: r.SecretLine, Login: r.SecretLogin, Reach: r.SecretReach}
	}
	if r.IsRun {
		out.Run = &cardRun{Command: r.RunCommand, Description: r.RunDesc, Does: r.RunDoes, Back: r.RunBack, BackBy: r.RunBackBy, Ask: r.RunAsk}
	}
	return out
}

// FirstCard is the wait's oldest open ask as the ask partial renders it,
// nil when the bead carries no ask: the card the overview stands whole.
func (w Waiting) FirstCard() *AskCard {
	if r := w.FirstAsk(); r != nil {
		c := w.Card(*r)
		return &c
	}
	return nil
}

// LoginGone is what a code card shows in the code's place once the yard
// holds none for it: the store's refusal, in its words.
func (AskCard) LoginGone() string { return store.ErrLoginCodeGone.Error() }
