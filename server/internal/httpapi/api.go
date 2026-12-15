// Package httpapi wires the REST endpoints, the WebSocket endpoint and the static client.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/madelinben/messenger-chat-app/server/internal/auth"
	"github.com/madelinben/messenger-chat-app/server/internal/hub"
	"github.com/madelinben/messenger-chat-app/server/internal/ratelimit"
	"github.com/madelinben/messenger-chat-app/server/internal/store"
)

const cookieName = "session"

type Config struct {
	// AllowedOrigins are host patterns allowed to call the API and open the socket from a browser
	// (for example "localhost:5173"). The server's own host is always allowed.
	AllowedOrigins []string
	// ClientDir, when set, is a built client served at "/".
	ClientDir    string
	SecureCookie bool
	BcryptCost   int
}

type API struct {
	cfg    Config
	st     *store.Store
	hub    *hub.Hub
	tokens *auth.Tokens
	hasher auth.Hasher
	logins *ratelimit.Window
	dummy  string // hash to compare against when a user does not exist, so timing does not reveal it
}

func New(cfg Config, st *store.Store, h *hub.Hub, tokens *auth.Tokens) (*API, error) {
	if cfg.BcryptCost == 0 {
		cfg.BcryptCost = 10
	}
	hasher := auth.Hasher{Cost: cfg.BcryptCost}
	dummy, err := hasher.Hash("not-a-real-password")
	if err != nil {
		return nil, err
	}
	return &API{cfg: cfg, st: st, hub: h, tokens: tokens, hasher: hasher, logins: ratelimit.NewWindow(20, time.Minute), dummy: dummy}, nil
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/register", a.register)
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc("POST /api/logout", a.logout)
	mux.HandleFunc("GET /api/me", a.authed(a.me))
	mux.HandleFunc("GET /api/rooms", a.authed(a.rooms))
	mux.HandleFunc("POST /api/rooms", a.authed(a.createRoom))
	mux.HandleFunc("GET /ws", a.ws)
	if a.cfg.ClientDir != "" {
		mux.Handle("/", spa(a.cfg.ClientDir))
	}
	return secure(a.sameOrigin(mux))
}

// ---- middleware ---------------------------------------------------------------------------------------

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' ws: wss:; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects browser requests that change data from an origin we do not allow (CSRF defence on
// top of SameSite cookies). Requests without an Origin header (curl, tests, native apps) pass.
func (a *API) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && r.Method != http.MethodGet && r.Method != http.MethodHead && !a.originAllowed(o, r.Host) {
			writeErr(w, http.StatusForbidden, "bad_origin", "Origin not allowed.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) originAllowed(origin, host string) bool {
	u := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	if u == host {
		return true
	}
	for _, p := range a.cfg.AllowedOrigins {
		if p == u {
			return true
		}
	}
	return false
}

type handlerWithUser func(http.ResponseWriter, *http.Request, auth.Claims)

func (a *API) authed(next handlerWithUser) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := a.claims(r)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorised", "Please sign in.")
			return
		}
		next(w, r, c)
	}
}

func (a *API) claims(r *http.Request) (auth.Claims, error) {
	ck, err := r.Cookie(cookieName)
	if err != nil {
		return auth.Claims{}, auth.ErrInvalid
	}
	return a.tokens.Verify(ck.Value)
}

// ---- helpers ------------------------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": code, "message": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeErr(w, http.StatusUnsupportedMediaType, "bad_content_type", "Send application/json.")
		return false
	}
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", "Could not read the request.")
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Forwarded-For"); ip != "" {
		return strings.TrimSpace(strings.Split(ip, ",")[0])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func (a *API) setSession(w http.ResponseWriter, c auth.Claims) error {
	tok, err := a.tokens.Issue(c)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", HttpOnly: true, Secure: a.cfg.SecureCookie, SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600})
	return nil
}

// ---- handlers -----------------------------------------------------------------------------------------

type credentials struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (a *API) register(w http.ResponseWriter, r *http.Request) {
	if !a.logins.Allow(clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Try again in a minute.")
		return
	}
	var cr credentials
	if !readJSON(w, r, &cr) {
		return
	}
	if !auth.ValidName(cr.Name) || !auth.ValidPassword(cr.Password) {
		writeErr(w, http.StatusBadRequest, "invalid_credentials", "Name: 3 to 20 letters, digits or underscores. Password: 8 to 72 characters.")
		return
	}
	hash, err := a.hasher.Hash(cr.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "Could not create the account.")
		return
	}
	u, err := a.st.CreateUser(cr.Name, hash)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "name_taken", "That name is taken.")
		return
	}
	if err != nil || a.setSession(w, auth.Claims{UserID: u.ID, Name: u.Name}) != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "Could not create the account.")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": u.ID, "name": u.Name})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.logins.Allow(clientIP(r)) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Try again in a minute.")
		return
	}
	var cr credentials
	if !readJSON(w, r, &cr) {
		return
	}
	u, err := a.st.UserByName(cr.Name)
	hash := a.dummy
	if err == nil {
		hash = u.PasswordHash
	}
	ok := auth.Check(hash, cr.Password) // always run, so a missing user takes as long as a wrong password
	if err != nil || !ok {
		writeErr(w, http.StatusUnauthorized, "bad_login", "Wrong name or password.")
		return
	}
	if a.setSession(w, auth.Claims{UserID: u.ID, Name: u.Name}) != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "Could not sign in.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "name": u.Name})
}

func (a *API) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) me(w http.ResponseWriter, _ *http.Request, c auth.Claims) {
	writeJSON(w, http.StatusOK, map[string]any{"id": c.UserID, "name": c.Name})
}

func (a *API) rooms(w http.ResponseWriter, _ *http.Request, _ auth.Claims) {
	rooms, err := a.st.Rooms()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "Could not load rooms.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rooms": rooms})
}

func (a *API) createRoom(w http.ResponseWriter, r *http.Request, _ auth.Claims) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if len(name) < 2 || len(name) > 30 {
		writeErr(w, http.StatusBadRequest, "invalid_room", "Room names are 2 to 30 characters.")
		return
	}
	room, err := a.st.CreateRoom(name)
	if errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "room_exists", "That room already exists.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "Could not create the room.")
		return
	}
	writeJSON(w, http.StatusCreated, room)
}

func (a *API) ws(w http.ResponseWriter, r *http.Request) {
	c, err := a.claims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorised", "Please sign in.")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: a.cfg.AllowedOrigins})
	if err != nil {
		return // Accept has already answered (for example 403 for a bad origin)
	}
	defer conn.CloseNow()
	a.hub.Serve(context.WithoutCancel(r.Context()), conn, c.UserID, c.Name)
	conn.Close(websocket.StatusNormalClosure, "")
}

// spa serves the built client and falls back to index.html for client-side routes.
func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if st, err := os.Stat(p); err != nil || st.IsDir() && r.URL.Path != "/" {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
}
