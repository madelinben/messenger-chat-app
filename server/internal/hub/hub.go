// Package hub runs chat rooms over WebSockets: who is in which room, history on join,
// broadcast of messages, presence and typing, with size and rate limits.
package hub

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/madelinben/messenger-chat-app/server/internal/ratelimit"
	"github.com/madelinben/messenger-chat-app/server/internal/store"
)

const (
	MaxBodyRunes = 2000
	HistorySize  = 50
	readLimit    = 8 << 10 // bytes; a 2000 character message in JSON fits
)

type inbound struct {
	Type string `json:"type"`
	Room int64  `json:"room"`
	Body string `json:"body"`
}

// Out is what the server sends. Unused fields are left out of the JSON.
type Out struct {
	Type     string          `json:"type"`
	Room     int64           `json:"room,omitempty"`
	ID       int64           `json:"id,omitempty"`
	User     string          `json:"user,omitempty"`
	Body     string          `json:"body,omitempty"`
	TS       *time.Time      `json:"ts,omitempty"`
	Users    []string        `json:"users,omitempty"`
	Messages []store.Message `json:"messages,omitempty"`
	Code     string          `json:"code,omitempty"`
	Message  string          `json:"message,omitempty"`
}

type client struct {
	conn       *websocket.Conn
	userID     int64
	name       string
	send       chan []byte
	room       int64
	bucket     *ratelimit.Bucket
	lastTyping time.Time
}

type Hub struct {
	st    *store.Store
	mu    sync.Mutex
	rooms map[int64]map[*client]struct{}
	now   func() time.Time
}

func New(st *store.Store) *Hub {
	return &Hub{st: st, rooms: map[int64]map[*client]struct{}{}, now: time.Now}
}

// Serve handles one connected user until they disconnect or the context ends.
func (h *Hub) Serve(ctx context.Context, conn *websocket.Conn, userID int64, name string) {
	conn.SetReadLimit(readLimit)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &client{conn: conn, userID: userID, name: name, send: make(chan []byte, 32), bucket: ratelimit.NewBucket(10, 5)}

	// The writer is the only goroutine that writes to the socket. `send` is never closed (other goroutines
	// may still be broadcasting into it): the writer stops when the context ends instead.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-c.send:
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, msg)
				wcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer h.leave(c)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		h.handle(c, data)
	}
}

func (h *Hub) handle(c *client, data []byte) {
	var in inbound
	if err := json.Unmarshal(data, &in); err != nil {
		h.reply(c, Out{Type: "error", Code: "bad_json", Message: "Messages must be JSON."})
		return
	}
	switch in.Type {
	case "join":
		h.join(c, in.Room)
	case "leave":
		h.leave(c)
	case "message":
		h.message(c, in)
	case "typing":
		h.typing(c, in.Room)
	default:
		h.reply(c, Out{Type: "error", Code: "unknown_type", Message: "Unknown message type."})
	}
}

func (h *Hub) reply(c *client, o Out) {
	b, _ := json.Marshal(o)
	select {
	case c.send <- b:
	default: // client is not reading: drop rather than block everyone
	}
}

func (h *Hub) join(c *client, room int64) {
	ok, err := h.st.RoomExists(room)
	if err != nil || !ok {
		h.reply(c, Out{Type: "error", Code: "no_such_room", Message: "That room does not exist."})
		return
	}
	h.leave(c)
	h.mu.Lock()
	if h.rooms[room] == nil {
		h.rooms[room] = map[*client]struct{}{}
	}
	h.rooms[room][c] = struct{}{}
	c.room = room
	h.mu.Unlock()
	msgs, _ := h.st.History(room, HistorySize)
	h.reply(c, Out{Type: "history", Room: room, Messages: msgs})
	h.presence(room)
}

func (h *Hub) leave(c *client) {
	h.mu.Lock()
	room := c.room
	if room != 0 {
		delete(h.rooms[room], c)
		if len(h.rooms[room]) == 0 {
			delete(h.rooms, room)
		}
		c.room = 0
	}
	h.mu.Unlock()
	if room != 0 {
		h.presence(room)
	}
}

func (h *Hub) message(c *client, in inbound) {
	if c.room == 0 || c.room != in.Room {
		h.reply(c, Out{Type: "error", Code: "not_in_room", Message: "Join the room first."})
		return
	}
	body := strings.TrimSpace(in.Body)
	if body == "" || utf8.RuneCountInString(body) > MaxBodyRunes {
		h.reply(c, Out{Type: "error", Code: "invalid_message", Message: "Messages must be 1 to 2000 characters."})
		return
	}
	if !c.bucket.Allow() {
		h.reply(c, Out{Type: "error", Code: "rate_limited", Message: "Slow down a little."})
		return
	}
	m, err := h.st.AddMessage(in.Room, c.userID, body, h.now())
	if err != nil {
		h.reply(c, Out{Type: "error", Code: "server_error", Message: "Could not save the message."})
		return
	}
	h.broadcast(in.Room, nil, Out{Type: "message", Room: m.RoomID, ID: m.ID, User: m.User, Body: m.Body, TS: &m.At})
}

func (h *Hub) typing(c *client, room int64) {
	if c.room == 0 || c.room != room {
		return
	}
	if now := h.now(); now.Sub(c.lastTyping) >= time.Second {
		c.lastTyping = now
		h.broadcast(room, c, Out{Type: "typing", Room: room, User: c.name})
	}
}

func (h *Hub) members(room int64) []*client {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*client, 0, len(h.rooms[room]))
	for c := range h.rooms[room] {
		out = append(out, c)
	}
	return out
}

func (h *Hub) broadcast(room int64, except *client, o Out) {
	b, _ := json.Marshal(o)
	for _, m := range h.members(room) {
		if m == except {
			continue
		}
		select {
		case m.send <- b:
		default:
			go m.conn.Close(websocket.StatusPolicyViolation, "too slow") // cannot keep up
		}
	}
}

func (h *Hub) presence(room int64) {
	seen := map[string]bool{}
	var names []string
	for _, m := range h.members(room) {
		if !seen[m.name] {
			seen[m.name] = true
			names = append(names, m.name)
		}
	}
	sort.Strings(names)
	h.broadcast(room, nil, Out{Type: "presence", Room: room, Users: names})
}
