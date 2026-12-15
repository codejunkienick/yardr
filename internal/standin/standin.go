// Package standin serves outside services for tests and isolated trials,
// without calls to the real ones. A declared source's base points its
// commands here: see contrib/isolated-yard/sources. It is written from the
// services' documentation, not recorded traffic.
//
// It is a service that takes a message for a person at POST
// /1/messages.json, for a declared source with a notify key, as a JSON
// body or as a multipart form that carries a picture: see Message.
//
// It is a chat service's bot API at /bot<token>/, for a declared source
// whose credential rides in the path: a text, a photo or a document sent to
// a chat, kept with its bytes in a directory of its own: see BotRequest.
//
// And it is a customer system under /crm/, for a declared source whose
// calls a session makes with yardr call: see Server.crm.
//
// Chat is Google as a Chat app meets it, for the google-chat connector, behind
// an egress proxy of its own so that the connector runs as it ships.
//
// Edge is another kind: yardr's own edge, as a yard calls it, written for the
// calls internal/edgelink makes.
package standin

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Server is the stand-in. Each service's credential is a field of its own;
// a request with another is refused as the service refuses one.
type Server struct {
	// PushToken is the application token a message is taken with; "" takes
	// any.
	PushToken string
	// BotToken is the token the bot API takes in a request's path; "" takes
	// any. BotDir is where it keeps the bytes of every file it is sent, one
	// file for each request; without a BotDir it serves nothing.
	BotToken, BotDir string
	// CRMToken is the bearer token the customer system under /crm/ takes;
	// "" takes any.
	CRMToken string
	// CRMUpdateToken is the bearer token a note on a customer is taken
	// with, for a source whose file names a second credential for its
	// updates (credential.update_env); "" for CRMToken.
	CRMUpdateToken string

	mu       sync.Mutex
	messages []Message
	asked    int // requests to /1/messages.json, taken or not
	answer   int // what one is answered with, 0 for 200
	bot      []BotRequest
	notes    []CustomerNote
	notesFor int           // requests for a note, written or not
	hold     bool          // the next note is written and its answer held
	holdNote chan struct{} // closed when that note is written and held
}

// CustomerNote is a note the customer system took at POST
// /crm/customers/<id>/notes. Key is what the request's Idempotency-Key
// header held: a second request with the key of a note is answered with
// that note and writes nothing.
type CustomerNote struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Text     string `json:"text"`
	Key      string `json:"key,omitempty"`
}

// CustomerNotes are the notes written, in order, and NotesAsked how many
// requests there were for one, written or not.
func (s *Server) CustomerNotes() []CustomerNote {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]CustomerNote{}, s.notes...)
}

func (s *Server) NotesAsked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.notesFor
}

// HoldNote has the next note written and its answer held until the caller
// gives up: a service that took an update and whose answer was lost on the
// way, which is what a key is sent for. It returns a channel closed once
// the service has taken the note, so a test can wait on that effect.
func (s *Server) HoldNote() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = true
	s.holdNote = make(chan struct{})
	return s.holdNote
}

// Message is a message the stand-in took at POST /1/messages.json, whose
// JSON body has token, user, title, message, url. The same names in a
// multipart form do as well, and with them a part called attachment: a
// picture, which the service takes from a client as a file with a name and
// a content type. The token is checked and not kept.
type Message struct {
	User  string `json:"user"`
	Title string `json:"title,omitempty"`
	Text  string `json:"message"`
	URL   string `json:"url,omitempty"`
	// Attachment is the picture the message came with, nil for one without.
	// A pointer, so that a Message can still be compared.
	Attachment *Attachment `json:"attachment,omitempty"`
}

// Attachment is the picture of a message: the name and the content type
// its part was sent with, and its bytes, kept for a test to compare with
// the file that was sent. A trial that asks GET /messages is told its size
// and its SHA-256 instead.
type Attachment struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
	Data   []byte `json:"-"`
}

// attachmentMax is the most a message's picture may hold, 5,242,880 bytes:
// the service's API page (read 22 October 2026) says one over it is
// rejected, and that making a picture fit is the sender's work.
const attachmentMax = 5 << 20

// pushBody is what a request for a message carries. refused is why the
// service would refuse its picture, "" for one it takes and for none.
type pushBody struct {
	Token string `json:"token"`
	Message
	refused string
}

// readMessage reads the message a request carries: a JSON object, or a
// multipart form with the same names whose attachment part must come with a
// file name and a content type, as the service's API page says. The error
// is for a body that cannot be read at all.
func readMessage(r *http.Request) (pushBody, error) {
	var body pushBody
	if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); media != "multipart/form-data" {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return pushBody{}, errors.New("the body is no JSON")
		}
		// A picture in JSON is the service's attachment_base64, which this
		// stand-in does not read; a field of the same name as the form's
		// part is no picture.
		body.Attachment = nil
		return body, nil
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return pushBody{}, errors.New("the body is no multipart form")
	}
	body.Token = r.PostFormValue("token")
	body.Message = Message{User: r.PostFormValue("user"), Title: r.PostFormValue("title"), Text: r.PostFormValue("message"), URL: r.PostFormValue("url")}
	files := r.MultipartForm.File["attachment"]
	switch {
	case len(files) == 0 && r.PostForm.Has("attachment"):
		// A part with no file name is a field, not a file.
		body.refused = "attachment needs a file name and a content type"
	case len(files) == 0:
	case files[0].Size > attachmentMax:
		body.refused = fmt.Sprintf("attachment is over the %d bytes a message takes", attachmentMax)
	case files[0].Header.Get("Content-Type") == "":
		body.refused = "attachment needs a file name and a content type"
	default:
		f, err := files[0].Open()
		if err != nil {
			return pushBody{}, errors.New("the attachment cannot be read")
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			return pushBody{}, errors.New("the attachment cannot be read")
		}
		body.Attachment = &Attachment{Name: files[0].Filename, Type: files[0].Header.Get("Content-Type"),
			Bytes: len(data), SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Data: data}
	}
	return body, nil
}

// Messages are the messages taken, in order, and Asked how many requests
// there were for one, taken or refused.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message{}, s.messages...)
}

func (s *Server) Asked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

// Answer has every message from now on answered with status and not taken,
// as a service that is failing (500) or refuses (400) does; 200 takes them
// again.
func (s *Server) Answer(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = status
}

// message takes one message. It answers 400 for a token that is not the
// application's, for a message without a user or a text, and for a picture
// the service would refuse (see readMessage).
func (s *Server) message(w http.ResponseWriter, r *http.Request) {
	body, err := readMessage(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	answer := func(status int, v map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.Method != http.MethodPost:
		answer(http.StatusMethodNotAllowed, map[string]any{"status": 0, "errors": []string{"POST a message"}})
	case s.answer != 0 && s.answer != http.StatusOK:
		answer(s.answer, map[string]any{"status": 0, "errors": []string{"the stand-in was told to answer this"}})
	case err != nil:
		answer(http.StatusBadRequest, map[string]any{"status": 0, "errors": []string{err.Error()}})
	case s.PushToken != "" && body.Token != s.PushToken:
		answer(http.StatusBadRequest, map[string]any{"status": 0, "token": "invalid", "errors": []string{"application token is invalid"}})
	case body.User == "" || body.Text == "":
		answer(http.StatusBadRequest, map[string]any{"status": 0, "errors": []string{"user and message are required"}})
	case body.refused != "":
		answer(http.StatusBadRequest, map[string]any{"status": 0, "errors": []string{body.refused}})
	default:
		s.messages = append(s.messages, body.Message)
		answer(http.StatusOK, map[string]any{"status": 1, "request": fmt.Sprintf("standin-%d", len(s.messages))})
	}
}

// crm is a customer system, for a declared source with `base: http://A/crm`
// and the header "Authorization: Bearer {credential}". It answers GET
// /crm/me (who the token is), GET /crm/customers/<id> (a customer of any id
// of digits, with a field a call's select leaves out), GET /crm/moved (a
// redirect, which yardr does not follow) and GET /crm/big (an answer of 200
// KB, over the bound of a call that raises none). And it takes a note on a
// customer: see note.
func (s *Server) crm(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	path := strings.TrimPrefix(r.URL.Path, "/crm")
	id, isCustomer := strings.CutPrefix(path, "/customers/")
	if of, ok := strings.CutSuffix(id, "/notes"); isCustomer && ok && r.Method == http.MethodPost {
		s.note(w, r, of)
		return
	}
	switch {
	case r.Method != http.MethodGet:
		w.WriteHeader(http.StatusMethodNotAllowed)
	case s.CRMToken != "" && r.Header.Get("Authorization") != "Bearer "+s.CRMToken:
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "the token is not taken"})
	case path == "/me":
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "yard", "name": "The yard's service account"})
	case path == "/moved":
		w.Header().Set("Location", "/crm/me")
		w.WriteHeader(http.StatusFound)
	case path == "/big":
		_ = json.NewEncoder(w).Encode(map[string]any{"text": strings.Repeat("x", 200<<10)})
	case isCustomer && id != "" && strings.Trim(id, "0123456789") == "":
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "name": "Customer " + id, "plan": "pro", "owner": "ada", "open_tickets": 2,
			"internal_note": "a field the call's select leaves out"})
	default:
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
	}
}

// note takes POST /crm/customers/<id>/notes with a JSON body {"text": …},
// under CRMUpdateToken where one is set, and answers 201 with the note. It
// honours the Idempotency-Key header as a service that has one does: a
// request with the key of a note it took is answered with that note, and
// nothing is written. After HoldNote the note is written and the answer
// held until the caller gives up.
func (s *Server) note(w http.ResponseWriter, r *http.Request, customer string) {
	var in struct {
		Text string `json:"text"`
	}
	token := s.CRMUpdateToken
	if token == "" {
		token = s.CRMToken
	}
	s.mu.Lock()
	s.notesFor++
	s.mu.Unlock()
	switch {
	case token != "" && r.Header.Get("Authorization") != "Bearer "+token:
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "the token may not write"})
		return
	case customer == "" || strings.Trim(customer, "0123456789") != "":
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
		return
	case json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in) != nil || in.Text == "":
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "want a JSON body with a text"})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	s.mu.Lock()
	var n CustomerNote
	for _, had := range s.notes {
		if key != "" && had.Key == key {
			n = had
		}
	}
	if n.ID == "" {
		n = CustomerNote{ID: fmt.Sprintf("n%d", len(s.notes)+1), Customer: customer, Text: in.Text, Key: key}
		s.notes = append(s.notes, n)
	}
	hold := s.hold
	held := s.holdNote
	s.hold = false
	s.holdNote = nil
	s.mu.Unlock()
	if hold {
		if held != nil {
			close(held)
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Minute):
		}
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": n.ID, "customer": n.Customer, "text": n.Text, "internal_note": "a field the call's select leaves out"})
}

// Handler takes a message for a person at POST /1/messages.json, and for a
// trial GET /messages (the messages taken, each picture by its name, type,
// size and hash, and how many were asked for) and POST /messages/answer
// (status: what the next ones are answered with). Under /bot<token>/ it is
// a bot API (see botAPI), and for a trial GET /requests (what it was sent,
// each upload by its name, type, size and hash) and GET /requests/<n>/file
// (the bytes of the nth, as they came). Under /crm/ it is a customer system
// (see crm), and for a trial GET /notes (the notes written on customers,
// and how many were asked for) and POST /notes/hold (the next note is
// written and its answer held).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/1/messages.json", s.message)
	mux.HandleFunc("/requests", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"requests": s.BotRequests()})
	})
	mux.HandleFunc("/requests/", s.botFile)
	mux.HandleFunc("/", s.botAPI)
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"messages": s.Messages(), "asked": s.Asked()})
	})
	mux.HandleFunc("/messages/answer", func(w http.ResponseWriter, r *http.Request) {
		status, err := strconv.Atoi(r.FormValue("status"))
		if err != nil || status < 200 || status > 599 {
			http.Error(w, "want status=<an HTTP status>", http.StatusBadRequest)
			return
		}
		s.Answer(status)
		fmt.Fprintf(w, "messages are answered %d\n", status)
	})
	mux.HandleFunc("/crm/", s.crm)
	mux.HandleFunc("/notes", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"notes": s.CustomerNotes(), "asked": s.NotesAsked()})
	})
	mux.HandleFunc("/notes/hold", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST holds the answer of the next note", http.StatusMethodNotAllowed)
			return
		}
		s.HoldNote()
		fmt.Fprintln(w, "the next note is written, and its answer held until the caller gives up")
	})
	return mux
}
