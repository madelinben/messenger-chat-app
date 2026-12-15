// Package store keeps users, rooms and messages in SQLite (pure Go driver, no cgo).
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrExists   = errors.New("already exists")
	ErrNotFound = errors.New("not found")
)

type User struct {
	ID           int64
	Name         string
	PasswordHash string
}

type Room struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Message struct {
	ID     int64     `json:"id"`
	RoomID int64     `json:"room"`
	User   string    `json:"user"`
	Body   string    `json:"body"`
	At     time.Time `json:"ts"`
}

type Store struct{ db *sql.DB }

// Open opens (and migrates) the database at path. Use ":memory:" for tests.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One connection keeps ":memory:" databases consistent and is plenty for a chat demo.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	stmts := []string{
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE COLLATE NOCASE,
			password_hash TEXT NOT NULL,
			created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')))`,
		`CREATE TABLE IF NOT EXISTS rooms (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE COLLATE NOCASE)`,
		`CREATE TABLE IF NOT EXISTS messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			room_id INTEGER NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
			user_id INTEGER NOT NULL REFERENCES users(id),
			body TEXT NOT NULL,
			created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS messages_room_idx ON messages(room_id, id)`,
		`INSERT OR IGNORE INTO rooms(name) VALUES ('general')`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func isUnique(err error) bool {
	return err != nil && (contains(err.Error(), "UNIQUE constraint failed"))
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func (s *Store) CreateUser(name, hash string) (User, error) {
	res, err := s.db.Exec(`INSERT INTO users(name, password_hash) VALUES (?, ?)`, name, hash)
	if isUnique(err) {
		return User{}, ErrExists
	}
	if err != nil {
		return User{}, err
	}
	id, _ := res.LastInsertId()
	return User{ID: id, Name: name, PasswordHash: hash}, nil
}

func (s *Store) UserByName(name string) (User, error) {
	var u User
	err := s.db.QueryRow(`SELECT id, name, password_hash FROM users WHERE name = ?`, name).Scan(&u.ID, &u.Name, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) CreateRoom(name string) (Room, error) {
	res, err := s.db.Exec(`INSERT INTO rooms(name) VALUES (?)`, name)
	if isUnique(err) {
		return Room{}, ErrExists
	}
	if err != nil {
		return Room{}, err
	}
	id, _ := res.LastInsertId()
	return Room{ID: id, Name: name}, nil
}

func (s *Store) Rooms() ([]Room, error) {
	rows, err := s.db.Query(`SELECT id, name FROM rooms ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Room
	for rows.Next() {
		var r Room
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RoomExists(id int64) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM rooms WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

func (s *Store) AddMessage(roomID, userID int64, body string, at time.Time) (Message, error) {
	at = at.UTC().Truncate(time.Millisecond)
	res, err := s.db.Exec(`INSERT INTO messages(room_id, user_id, body, created_at) VALUES (?, ?, ?, ?)`,
		roomID, userID, body, at.Format(time.RFC3339Nano))
	if err != nil {
		return Message{}, err
	}
	id, _ := res.LastInsertId()
	var name string
	if err := s.db.QueryRow(`SELECT name FROM users WHERE id = ?`, userID).Scan(&name); err != nil {
		return Message{}, err
	}
	return Message{ID: id, RoomID: roomID, User: name, Body: body, At: at}, nil
}

// History returns the latest `limit` messages of a room, oldest first.
func (s *Store) History(roomID int64, limit int) ([]Message, error) {
	rows, err := s.db.Query(`SELECT m.id, m.room_id, u.name, m.body, m.created_at
		FROM messages m JOIN users u ON u.id = m.user_id
		WHERE m.room_id = ? ORDER BY m.id DESC LIMIT ?`, roomID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var ts string
		if err := rows.Scan(&m.ID, &m.RoomID, &m.User, &m.Body, &ts); err != nil {
			return nil, err
		}
		m.At, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, m)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}
