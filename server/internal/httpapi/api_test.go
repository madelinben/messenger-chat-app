package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/golang-jwt/jwt/v5"
	"github.com/madelinben/messenger-chat-app/server/internal/auth"
	"github.com/madelinben/messenger-chat-app/server/internal/httpapi"
	"github.com/madelinben/messenger-chat-app/server/internal/hub"
	"github.com/madelinben/messenger-chat-app/server/internal/store"
	"golang.org/x/crypto/bcrypt"
)

const secret = "0123456789abcdef0123456789abcdef"

type env struct {
	t   *testing.T
	srv *httptest.Server
	st  *store.Store
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := auth.NewTokens([]byte(secret), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	api, err := httpapi.New(httpapi.Config{BcryptCost: bcrypt.MinCost}, st, hub.New(st), tokens)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(func() { srv.Close(); st.Close() })
	return &env{t: t, srv: srv, st: st}
}

// user is a signed-in person with a cookie jar.
type user struct {
	e    *env
	name string
	http *http.Client
}

func (e *env) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func (e *env) post(c *http.Client, path string, body any, headers map[string]string) *http.Response {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", e.srv.URL+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func (e *env) register(name string) *user {
	e.t.Helper()
	c := e.client()
	res := e.post(c, "/api/register", map[string]string{"name": name, "password": "correct horse"}, nil)
	if res.StatusCode != http.StatusCreated {
		e.t.Fatalf("register %s: %d", name, res.StatusCode)
	}
	return &user{e: e, name: name, http: c}
}

func (u *user) connect() *websocket.Conn {
	u.e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	base, _ := url.Parse(u.e.srv.URL)
	var cookie []string
	for _, ck := range u.http.Jar.Cookies(base) {
		cookie = append(cookie, ck.Name+"="+ck.Value)
	}
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(u.e.srv.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {strings.Join(cookie, "; ")}}})
	if err != nil {
		u.e.t.Fatalf("dial: %v", err)
	}
	u.e.t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func send(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

// waitFor reads until a message of the given type arrives.
func waitFor(t *testing.T, c *websocket.Conn, typ string) hub.Out {
	t.Helper()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, data, err := c.Read(ctx)
		cancel()
		if err != nil {
			t.Fatalf("waiting for %q: %v", typ, err)
		}
		var o hub.Out
		if err := json.Unmarshal(data, &o); err != nil {
			t.Fatal(err)
		}
		if o.Type == typ {
			return o
		}
	}
}

func generalID(t *testing.T, e *env) int64 {
	rooms, err := e.st.Rooms()
	if err != nil || len(rooms) == 0 {
		t.Fatalf("rooms: %v", err)
	}
	return rooms[0].ID
}

func TestAccountsAndAuth(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	if res := e.post(c, "/api/register", map[string]string{"name": "ab", "password": "correct horse"}, nil); res.StatusCode != 400 {
		t.Fatalf("short name: %d", res.StatusCode)
	}
	if res := e.post(c, "/api/register", map[string]string{"name": "alice", "password": "short"}, nil); res.StatusCode != 400 {
		t.Fatalf("short password: %d", res.StatusCode)
	}
	e.register("alice")
	if res := e.post(e.client(), "/api/register", map[string]string{"name": "ALICE", "password": "correct horse"}, nil); res.StatusCode != 409 {
		t.Fatalf("names are case-insensitive: %d", res.StatusCode)
	}
	if res := e.post(e.client(), "/api/login", map[string]string{"name": "alice", "password": "wrong password"}, nil); res.StatusCode != 401 {
		t.Fatalf("wrong password: %d", res.StatusCode)
	}
	if res := e.post(e.client(), "/api/login", map[string]string{"name": "nobody", "password": "wrong password"}, nil); res.StatusCode != 401 {
		t.Fatalf("unknown user: %d", res.StatusCode)
	}
	good := e.client()
	if res := e.post(good, "/api/login", map[string]string{"name": "alice", "password": "correct horse"}, nil); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}
	res, _ := good.Get(e.srv.URL + "/api/me")
	if res.StatusCode != 200 {
		t.Fatalf("me: %d", res.StatusCode)
	}
	res, _ = e.client().Get(e.srv.URL + "/api/me")
	if res.StatusCode != 401 {
		t.Fatalf("me without login: %d", res.StatusCode)
	}
	found := false
	for _, ck := range good.Jar.Cookies(mustURL(e.srv.URL)) {
		found = found || ck.Name == "session"
	}
	if !found {
		t.Fatal("no session cookie")
	}
}

func mustURL(s string) *url.URL { u, _ := url.Parse(s); return u }

func TestTamperedAndUnsignedTokensAreRejected(t *testing.T) {
	e := newEnv(t)
	for name, tok := range map[string]string{
		"garbage": "not.a.token",
		"none": func() string {
			s, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"iss": "messenger-chat-app", "sub": "1", "name": "x", "exp": time.Now().Add(time.Hour).Unix()}).SignedString(jwt.UnsafeAllowNoneSignatureType)
			return s
		}(),
		"wrong key": func() string {
			s, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"iss": "messenger-chat-app", "sub": "1", "name": "x", "exp": time.Now().Add(time.Hour).Unix()}).SignedString([]byte("a completely different secret key!!"))
			return s
		}(),
	} {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/me", nil)
		req.AddCookie(&http.Cookie{Name: "session", Value: tok})
		res, _ := http.DefaultClient.Do(req)
		if res.StatusCode != 401 {
			t.Errorf("%s: got %d, want 401", name, res.StatusCode)
		}
	}
}

func TestChatDeliversStoresAndReplaysHistory(t *testing.T) {
	e := newEnv(t)
	room := generalID(t, e)
	alice, bob := e.register("alice"), e.register("bob")
	ac, bc := alice.connect(), bob.connect()

	send(t, ac, map[string]any{"type": "join", "room": room})
	if h := waitFor(t, ac, "history"); len(h.Messages) != 0 {
		t.Fatalf("new room should have no history, got %d", len(h.Messages))
	}
	send(t, bc, map[string]any{"type": "join", "room": room})
	waitFor(t, bc, "history")
	if p := waitFor(t, ac, "presence"); len(p.Users) == 0 {
		t.Fatal("empty presence")
	}
	p := waitFor(t, bc, "presence")
	if strings.Join(p.Users, ",") != "alice,bob" {
		t.Fatalf("presence: %v", p.Users)
	}

	send(t, ac, map[string]any{"type": "message", "room": room, "body": "  hello bob  "})
	for _, c := range []*websocket.Conn{ac, bc} {
		m := waitFor(t, c, "message")
		if m.User != "alice" || m.Body != "hello bob" || m.ID == 0 || m.TS == nil {
			t.Fatalf("message: %+v", m)
		}
	}

	// A third person joining later sees it in the history (it was saved).
	carol := e.register("carol")
	cc := carol.connect()
	send(t, cc, map[string]any{"type": "join", "room": room})
	h := waitFor(t, cc, "history")
	if len(h.Messages) != 1 || h.Messages[0].Body != "hello bob" || h.Messages[0].User != "alice" {
		t.Fatalf("history: %+v", h.Messages)
	}

	// Leaving updates presence for the others.
	bc.Close(websocket.StatusNormalClosure, "")
	for {
		p := waitFor(t, ac, "presence")
		if strings.Join(p.Users, ",") == "alice,carol" {
			break
		}
	}
}

func TestTypingGoesToOthersNotSender(t *testing.T) {
	e := newEnv(t)
	room := generalID(t, e)
	ac, bc := e.register("alice").connect(), e.register("bob").connect()
	for _, c := range []*websocket.Conn{ac, bc} {
		send(t, c, map[string]any{"type": "join", "room": room})
		waitFor(t, c, "history")
	}
	send(t, ac, map[string]any{"type": "typing", "room": room})
	if o := waitFor(t, bc, "typing"); o.User != "alice" {
		t.Fatalf("typing: %+v", o)
	}
	send(t, ac, map[string]any{"type": "message", "room": room, "body": "x"})
	// The next thing alice sees must be the message, not her own typing notice.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for {
		_, data, err := ac.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var o hub.Out
		_ = json.Unmarshal(data, &o)
		if o.Type == "typing" {
			t.Fatal("sender received own typing notice")
		}
		if o.Type == "message" {
			break
		}
	}
}

func TestMessageRules(t *testing.T) {
	e := newEnv(t)
	room := generalID(t, e)
	c := e.register("alice").connect()

	send(t, c, map[string]any{"type": "message", "room": room, "body": "too early"})
	if o := waitFor(t, c, "error"); o.Code != "not_in_room" {
		t.Fatalf("before join: %+v", o)
	}
	send(t, c, map[string]any{"type": "join", "room": 9999})
	if o := waitFor(t, c, "error"); o.Code != "no_such_room" {
		t.Fatalf("bad room: %+v", o)
	}
	send(t, c, map[string]any{"type": "join", "room": room})
	waitFor(t, c, "history")
	send(t, c, map[string]any{"type": "message", "room": room, "body": strings.Repeat("a", hub.MaxBodyRunes+1)})
	if o := waitFor(t, c, "error"); o.Code != "invalid_message" {
		t.Fatalf("too long: %+v", o)
	}
	send(t, c, map[string]any{"type": "message", "room": room, "body": "   "})
	if o := waitFor(t, c, "error"); o.Code != "invalid_message" {
		t.Fatalf("blank: %+v", o)
	}
	send(t, c, map[string]any{"type": "dance"})
	if o := waitFor(t, c, "error"); o.Code != "unknown_type" {
		t.Fatalf("unknown: %+v", o)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.Write(ctx, websocket.MessageText, []byte("not json"))
	if o := waitFor(t, c, "error"); o.Code != "bad_json" {
		t.Fatalf("bad json: %+v", o)
	}
}

func TestFloodingIsRateLimited(t *testing.T) {
	e := newEnv(t)
	room := generalID(t, e)
	c := e.register("alice").connect()
	send(t, c, map[string]any{"type": "join", "room": room})
	waitFor(t, c, "history")
	for i := 0; i < 30; i++ {
		send(t, c, map[string]any{"type": "message", "room": room, "body": "spam"})
	}
	if o := waitFor(t, c, "error"); o.Code != "rate_limited" {
		t.Fatalf("expected rate_limited, got %+v", o)
	}
}

func TestSocketNeedsLoginAndAllowedOrigin(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/ws"

	if _, res, err := websocket.Dial(ctx, wsURL, nil); err == nil || res == nil || res.StatusCode != 401 {
		t.Fatalf("no login should be 401, got %v %v", res, err)
	}
	alice := e.register("alice")
	var cookie []string
	for _, ck := range alice.http.Jar.Cookies(mustURL(e.srv.URL)) {
		cookie = append(cookie, ck.Name+"="+ck.Value)
	}
	hdr := http.Header{"Cookie": {strings.Join(cookie, "; ")}, "Origin": {"https://evil.example"}}
	if _, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr}); err == nil || res == nil || res.StatusCode != 403 {
		t.Fatalf("foreign origin should be 403, got %v %v", res, err)
	}
}

func TestRoomsAndCsrf(t *testing.T) {
	e := newEnv(t)
	u := e.register("alice")
	res := e.post(u.http, "/api/rooms", map[string]string{"name": "random"}, nil)
	if res.StatusCode != 201 {
		t.Fatalf("create room: %d", res.StatusCode)
	}
	if res := e.post(u.http, "/api/rooms", map[string]string{"name": "RANDOM"}, nil); res.StatusCode != 409 {
		t.Fatalf("duplicate room: %d", res.StatusCode)
	}
	if res := e.post(u.http, "/api/rooms", map[string]string{"name": "x"}, nil); res.StatusCode != 400 {
		t.Fatalf("short room name: %d", res.StatusCode)
	}
	// A browser on another site cannot make the logged-in user create rooms.
	if res := e.post(u.http, "/api/rooms", map[string]string{"name": "sneaky"}, map[string]string{"Origin": "https://evil.example"}); res.StatusCode != 403 {
		t.Fatalf("cross-site post: %d", res.StatusCode)
	}
	// Non-JSON bodies are refused.
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/rooms", strings.NewReader("name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if res, _ := u.http.Do(req); res.StatusCode != 415 {
		t.Fatalf("form post: %d", res.StatusCode)
	}
	list, _ := u.http.Get(e.srv.URL + "/api/rooms")
	var body struct {
		Rooms []store.Room `json:"rooms"`
	}
	_ = json.NewDecoder(list.Body).Decode(&body)
	if len(body.Rooms) != 2 {
		t.Fatalf("rooms: %+v", body.Rooms)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	res, _ := http.Get(e.srv.URL + "/api/me")
	for _, h := range []string{"X-Content-Type-Options", "Content-Security-Policy", "Referrer-Policy"} {
		if res.Header.Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Error("API responses must not be cached")
	}
}
