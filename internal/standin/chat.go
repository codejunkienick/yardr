package standin

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// The hosts of Google's the Chat stand-in serves: where the keys of the
// tokens Chat posts with are published, where the app's key is exchanged for
// a token, and the Chat API.
const (
	chatKeysHost  = "www.googleapis.com"
	chatTokenHost = "oauth2.googleapis.com"
	chatAPIHost   = "chat.googleapis.com"
)

const (
	// ChatDM is a person's direct message with the app and ChatRoom a space
	// the app was added to: the two spaces the app is in.
	ChatDM   = "spaces/DMAAAAAAAAA"
	ChatRoom = "spaces/AAAAAAAAAAA"
	// ChatAddOnEmail is the service account the tokens of the app's events
	// name, as the Chat API's configuration page shows it.
	ChatAddOnEmail = "service-123456789012@gcp-sa-gsuiteaddons.iam.gserviceaccount.com"

	// chatAccount is the app's own service account, whose key it calls with.
	chatAccount = "yardr-chat@example-project.iam.gserviceaccount.com"
	chatScope   = "https://www.googleapis.com/auth/chat.bot"
	chatKeyID   = "standin-1"
)

// Chat is Google as a Chat app meets it: the signer of the events Chat posts
// and the keys it publishes, the token endpoint, the Chat API, and the app's
// service account key, written from Google's reference and not recorded from
// it.
//
// They are served at Google's own hosts, so the google-chat connector runs as
// it ships: serve Handler with TLSConfig, and give whatever is to reach it
// the egress proxy Proxy handles and, as its certificate authority, CA. The
// proxy carries those hosts to the stand-in and refuses every other, so a
// trial behind it reaches nothing of Google's.
type Chat struct {
	ca     []byte
	tls    *tls.Config
	signer *rsa.PrivateKey // Google's, of the events' tokens
	app    *rsa.PrivateKey // the app's service account's

	mu       sync.Mutex
	tokens   map[string]time.Time // access tokens given, by when they lapse
	threads  map[string]string    // thread name to its space
	posted   []ChatMessage        // by the app
	requests map[string]int       // requestId to its message in posted
	files    map[string]chatFile  // by media resource name
	asked    []string
	refused  []string
	ids      int
}

// ChatMessage is a message the app posted: Client is the id it named it by,
// which it can be read back with.
type ChatMessage struct {
	Name, Space, Thread, Text, Client string
}

// ChatEvent is what a person does in Chat: adds the app to Space, or sends it
// a message there.
type ChatEvent struct {
	User, Name string // the user's numeric id and display name
	Space      string // ChatDM or ChatRoom
	// Added says the person added the app, which posts no message.
	Added bool
	Text  string // in ChatRoom, after a mention of the app
	// File is uploaded with the message under FileName, and Sizeless serves
	// its download with no length said.
	FileName string
	File     []byte
	Sizeless bool
}

// ChatSent is an event as Chat sent it: the message and thread it named, and
// what the yard answered.
type ChatSent struct {
	Message, Thread string
	Status          int
	Answer          string
}

type chatFile struct {
	data     []byte
	sizeless bool
}

// NewChat makes the keys and certificates of a stand-in Chat.
func NewChat() (*Chat, error) {
	c := &Chat{tokens: map[string]time.Time{}, threads: map[string]string{}, requests: map[string]int{}, files: map[string]chatFile{}}
	var err error
	if c.signer, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
		return nil, err
	}
	if c.app, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
		return nil, err
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Chat stand-in CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(7 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Chat stand-in"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, DNSNames: []string{chatKeysHost, chatTokenHost, chatAPIHost},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	c.ca = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	c.tls = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}}}
	return c, nil
}

// CA is the certificate authority, PEM, that the stand-in's hosts are signed by.
func (c *Chat) CA() []byte { return c.ca }

// TLSConfig is what Handler is served with.
func (c *Chat) TLSConfig() *tls.Config { return c.tls.Clone() }

// Key is the app's service account key as a person copies it out of the key
// file Google hands them: client_email, and private_key as it stands between
// its quotes, each line break the two characters \n.
func (c *Chat) Key() (email, privateKey string) {
	der, _ := x509.MarshalPKCS8PrivateKey(c.app)
	quoted, _ := json.Marshal(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
	return chatAccount, strings.Trim(string(quoted), `"`)
}

// Posted are the messages the app posted, in order.
func (c *Chat) Posted() []ChatMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.posted)
}

// Asked is every request served, as "METHOD host/path", and Refused what the
// proxy would not carry.
func (c *Chat) Asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.asked)
}

func (c *Chat) Refused() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.refused)
}

// Proxy is the egress proxy: it carries a CONNECT to one of the stand-in's
// hosts to the server at addr, and refuses every other request.
func (c *Chat) Proxy(addr string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, _ := net.SplitHostPort(r.Host)
		if r.Method != http.MethodConnect || port != "443" || !slices.Contains([]string{chatKeysHost, chatTokenHost, chatAPIHost}, host) {
			c.mu.Lock()
			c.refused = append(c.refused, r.Method+" "+r.Host)
			c.mu.Unlock()
			http.Error(w, "the Chat stand-in's proxy carries its own hosts alone", http.StatusForbidden)
			return
		}
		up, err := net.Dial("tcp", addr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = up.Close() }()
		down, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer func() { _ = down.Close() }()
		if _, err := io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
			return
		}
		go func() { _, _ = io.Copy(up, buf); _ = up.Close() }()
		_, _ = io.Copy(down, up)
	})
}

// Handler is the three hosts: the published keys, the token endpoint, and
// spaces.list, spaces.messages.create and get, and media.download of the Chat
// API.
func (c *Chat) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+chatKeysHost+"/oauth2/v3/certs", c.keys)
	mux.HandleFunc("POST "+chatTokenHost+"/token", c.token)
	mux.HandleFunc("GET "+chatAPIHost+"/v1/spaces", c.authed(c.spaces))
	mux.HandleFunc("POST "+chatAPIHost+"/v1/spaces/{space}/messages", c.authed(c.create))
	mux.HandleFunc("GET "+chatAPIHost+"/v1/spaces/{space}/messages/{message}", c.authed(c.get))
	mux.HandleFunc("GET "+chatAPIHost+"/v1/media/{name...}", c.authed(c.media))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		chatRefuse(w, http.StatusNotFound, "NOT_FOUND", "no such method")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.asked = append(c.asked, r.Method+" "+r.Host+r.URL.Path)
		c.mu.Unlock()
		mux.ServeHTTP(w, r)
	})
}

// chatJSON writes v as an answer of code.
func chatJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// chatRefuse answers as Google's APIs refuse: an error of a code, a status and
// a message.
func chatRefuse(w http.ResponseWriter, code int, status, message string) {
	chatJSON(w, code, map[string]any{"error": map[string]any{"code": code, "status": status, "message": message}})
}

// keys is the key set the events' tokens are checked with.
func (c *Chat) keys(w http.ResponseWriter, _ *http.Request) {
	b64 := base64.RawURLEncoding.EncodeToString
	chatJSON(w, http.StatusOK, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": chatKeyID, "alg": "RS256", "use": "sig",
		"n": b64(c.signer.N.Bytes()), "e": b64(big.NewInt(int64(c.signer.E)).Bytes())}}})
}

// token exchanges an assertion the app's account signed for an access token:
// for the chat.bot scope, for this endpoint, good for no more than an hour
// from when it says it was made, and acting as no one else.
func (c *Chat) token(w http.ResponseWriter, r *http.Request) {
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(r.PostFormValue("assertion"), claims, func(*jwt.Token) (any, error) { return &c.app.PublicKey, nil },
		jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(chatAccount), jwt.WithAudience("https://"+chatTokenHost+"/token"),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	iat, _ := claims.GetIssuedAt()
	exp, _ := claims.GetExpirationTime()
	_, sub := claims["sub"]
	if r.PostFormValue("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || err != nil ||
		iat == nil || exp.Sub(iat.Time) > time.Hour || claims["scope"] != chatScope || sub {
		chatJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant",
			"error_description": "want an assertion the app's account made for chat.bot, for this endpoint, for at most an hour"})
		return
	}
	token := "ya29." + rand.Text()
	c.mu.Lock()
	c.tokens[token] = time.Now().Add(time.Hour)
	c.mu.Unlock()
	chatJSON(w, http.StatusOK, map[string]any{"access_token": token, "expires_in": 3599, "token_type": "Bearer"})
}

// authed serves h to a call with a token the endpoint gave that has not
// lapsed, and refuses any other. A call into a space the app is not in is
// refused too.
func (c *Chat) authed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		c.mu.Lock()
		lapses := c.tokens[token]
		c.mu.Unlock()
		if !bearer || time.Now().After(lapses) {
			chatRefuse(w, http.StatusUnauthorized, "UNAUTHENTICATED", "Request had invalid authentication credentials.")
			return
		}
		if space := r.PathValue("space"); space != "" && "spaces/"+space != ChatDM && "spaces/"+space != ChatRoom {
			chatRefuse(w, http.StatusForbidden, "PERMISSION_DENIED", "The caller does not have permission")
			return
		}
		h(w, r)
	}
}

func (c *Chat) spaces(w http.ResponseWriter, _ *http.Request) {
	chatJSON(w, http.StatusOK, map[string]any{"spaces": []any{
		map[string]any{"name": ChatDM, "spaceType": "DIRECT_MESSAGE", "singleUserBotDm": true},
		map[string]any{"name": ChatRoom, "spaceType": "SPACE", "displayName": "Shed works"}}})
}

var chatClientID = regexp.MustCompile(`^client-[a-z0-9-]{1,56}$`)

// create is spaces.messages.create: the same requestId again answers the
// message it made, a thread the space does not have is replaced by a new one,
// and a client id names one message of a space.
func (c *Chat) create(w http.ResponseWriter, r *http.Request) {
	space := "spaces/" + r.PathValue("space")
	q := r.URL.Query()
	var m struct {
		Text   string `json:"text"`
		Thread struct {
			Name string `json:"name"`
		} `json:"thread"`
	}
	client := q.Get("messageId")
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil || m.Text == "" || len(m.Text) > 32000 ||
		client != "" && !chatClientID.MatchString(client) {
		chatRefuse(w, http.StatusBadRequest, "INVALID_ARGUMENT", "a message needs text of at most 32000 bytes, and a messageId begins client-")
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	id := q.Get("requestId")
	n, again := c.requests[id]
	if !again || id == "" {
		if client != "" && slices.ContainsFunc(c.posted, func(p ChatMessage) bool { return p.Space == space && p.Client == client }) {
			chatRefuse(w, http.StatusConflict, "ALREADY_EXISTS", "Message already exists")
			return
		}
		thread := m.Thread.Name
		if c.threads[thread] != space {
			thread = space + "/threads/" + c.id()
			c.threads[thread] = space
		}
		n = len(c.posted)
		c.posted = append(c.posted, ChatMessage{Name: space + "/messages/" + c.id(), Space: space, Thread: thread, Text: m.Text, Client: client})
		c.requests[id] = n
	}
	chatJSON(w, http.StatusOK, chatResource(c.posted[n]))
}

// get is spaces.messages.get, of the app's own messages, by their name or by
// the client id the app gave one.
func (c *Chat) get(w http.ResponseWriter, r *http.Request) {
	space, message := "spaces/"+r.PathValue("space"), r.PathValue("message")
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.posted {
		if p.Space == space && (p.Client == message || path.Base(p.Name) == message) {
			chatJSON(w, http.StatusOK, chatResource(p))
			return
		}
	}
	chatRefuse(w, http.StatusNotFound, "NOT_FOUND", "Message not found")
}

func chatResource(m ChatMessage) map[string]any {
	return map[string]any{"name": m.Name, "text": m.Text, "thread": map[string]any{"name": m.Thread}, "space": map[string]any{"name": m.Space},
		"sender": map[string]any{"name": "users/app", "type": "BOT"}}
}

// media is media.download of an upload a person's message carried: the bytes
// themselves, with their length unless the event said Sizeless.
func (c *Chat) media(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	f, held := c.files[r.PathValue("name")]
	c.mu.Unlock()
	if !held || r.URL.Query().Get("alt") != "media" {
		chatRefuse(w, http.StatusNotFound, "NOT_FOUND", "Attachment not found")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	if f.sizeless {
		_ = http.NewResponseController(w).Flush() // before the body, so none is said
	}
	_, _ = w.Write(f.data)
}

// id is the next of the stand-in's ids; c.mu is held.
func (c *Chat) id() string {
	c.ids++
	return fmt.Sprintf("S%04d", c.ids)
}

// Send does e in Chat: it posts the event to the hook at url as Google does,
// signed for that address as the app's add-on account, and repeats the token
// in the body, as Google does.
func (c *Chat) Send(ctx context.Context, url string, e ChatEvent) (ChatSent, error) {
	var sent ChatSent
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": "https://accounts.google.com", "aud": url,
		"email": ChatAddOnEmail, "email_verified": true, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	token.Header["kid"] = chatKeyID
	signed, err := token.SignedString(c.signer)
	if err != nil {
		return sent, err
	}
	user := map[string]any{"name": "users/" + e.User, "displayName": e.Name, "type": "HUMAN"}
	space := map[string]any{"name": e.Space, "spaceType": "SPACE", "displayName": "Shed works"}
	if e.Space == ChatDM {
		space = map[string]any{"name": e.Space, "spaceType": "DIRECT_MESSAGE", "singleUserBotDm": true}
	}
	chat := map[string]any{"user": user, "eventTime": now.UTC().Format(time.RFC3339Nano)}
	if e.Added {
		chat["addedToSpacePayload"] = map[string]any{"space": space, "interactionAdd": false}
	} else {
		c.mu.Lock()
		sent.Thread = e.Space + "/threads/" + c.id()
		c.threads[sent.Thread] = e.Space
		sent.Message = e.Space + "/messages/" + c.id()
		message := map[string]any{"name": sent.Message, "sender": user, "createTime": chat["eventTime"],
			"thread": map[string]any{"name": sent.Thread}, "space": map[string]any{"name": e.Space}}
		text := e.Text
		if e.Space == ChatRoom {
			text = "@yardr " + e.Text
			message["argumentText"] = " " + e.Text
			message["annotations"] = []any{map[string]any{"type": "USER_MENTION", "startIndex": 0, "length": len("@yardr"),
				"userMention": map[string]any{"type": "MENTION", "user": map[string]any{"name": "users/999000000000000000009", "displayName": "yardr", "type": "BOT"}}}}
		}
		if text != "" {
			message["text"] = text
		}
		if e.File != nil {
			resource := e.Space + "/attachments/" + c.id()
			c.files[resource] = chatFile{data: e.File, sizeless: e.Sizeless}
			kind := mime.TypeByExtension(path.Ext(e.FileName))
			if kind == "" {
				kind = "application/octet-stream"
			}
			message["attachment"] = []any{map[string]any{"name": sent.Message + "/attachments/" + path.Base(resource), "contentName": e.FileName,
				"contentType": kind, "source": "UPLOADED_CONTENT", "attachmentDataRef": map[string]any{"resourceName": resource}}}
		}
		c.mu.Unlock()
		chat["messagePayload"] = map[string]any{"space": space, "message": message}
	}
	body, err := json.Marshal(map[string]any{
		"commonEventObject":        map[string]any{"userLocale": "en", "hostApp": "CHAT", "platform": "WEB"},
		"authorizationEventObject": map[string]any{"systemIdToken": signed},
		"chat":                     chat,
	})
	if err != nil {
		return sent, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return sent, err
	}
	req.Header.Set("Authorization", "Bearer "+signed)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return sent, err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	sent.Status, sent.Answer = resp.StatusCode, strings.TrimSpace(string(answer))
	return sent, err
}
