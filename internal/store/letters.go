package store

import "time"

// Reaction is one party's emoji on a letter: who put it and which of the
// fixed reactions it is.
type Reaction struct {
	From  string `json:"from"`
	Emoji string `json:"emoji"`
}

// Letter is one mail as a conversation and a user's inbox show it.
type Letter struct {
	Seq  uint64    `json:"seq"`
	At   time.Time `json:"at"`
	From string    `json:"from"`
	To   string    `json:"to"`
	Text string    `json:"text"`
	// Read is whether the receiver acknowledged it.
	Read bool `json:"read"`
	// Reactions are the parties' emoji on the mail.
	Reactions []Reaction `json:"reactions,omitempty"`
	// Timer is the timer id, "" for sender-written mail.
	Timer string `json:"timer,omitempty"`
	// Delivery is the linked-yard queue state.
	Delivery string `json:"delivery,omitempty"`
	// As is the trusted linked-yard user name.
	As string `json:"as,omitempty"`
	// Via is the writing device.
	Via string `json:"via,omitempty"`
	// On is the sender's window line.
	On string `json:"on,omitempty"`
	// Files are the blobs the mail carries.
	Files []BlobRef `json:"files,omitempty"`
	// Answered is the seq this mail answers.
	Answered uint64 `json:"answered,omitempty"`
	// AnsweredPreview is the first-line preview of the answered mail.
	AnsweredPreview string `json:"answered_preview,omitempty"`
}

// Mailbox is a user's mail: what they have not acknowledged, and the
// latest of what they have.
type Mailbox struct {
	// Mail is the unread, oldest first, then the read, newest first; at
	// most the limit in all.
	Mail   []Letter `json:"mail"`
	Unread int      `json:"unread"` // all unread, shown or not
	Last   uint64   `json:"last"`   // seq of the newest unread
	// From is who the unread are from, in the order they first wrote.
	From []string `json:"from"`
}
