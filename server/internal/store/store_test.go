package store

import (
	"errors"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestUsersAreUniqueIgnoringCase(t *testing.T) {
	s := open(t)
	if _, err := s.CreateUser("Alice", "h"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser("alice", "h"); !errors.Is(err, ErrExists) {
		t.Fatalf("want ErrExists, got %v", err)
	}
	if u, err := s.UserByName("ALICE"); err != nil || u.Name != "Alice" {
		t.Fatalf("lookup: %v %v", u, err)
	}
	if _, err := s.UserByName("nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestHistoryReturnsLatestOldestFirst(t *testing.T) {
	s := open(t)
	u, _ := s.CreateUser("alice", "h")
	rooms, _ := s.Rooms()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, body := range []string{"one", "two", "three", "four"} {
		if _, err := s.AddMessage(rooms[0].ID, u.ID, body, base.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	h, err := s.History(rooms[0].ID, 3)
	if err != nil || len(h) != 3 || h[0].Body != "two" || h[2].Body != "four" {
		t.Fatalf("history: %v %v", h, err)
	}
	if !h[0].At.Equal(base.Add(time.Second)) {
		t.Fatalf("timestamp not preserved: %v", h[0].At)
	}
}

func TestDefaultRoomExistsAndNamesAreUnique(t *testing.T) {
	s := open(t)
	rooms, _ := s.Rooms()
	if len(rooms) != 1 || rooms[0].Name != "general" {
		t.Fatalf("rooms: %v", rooms)
	}
	if _, err := s.CreateRoom("General"); !errors.Is(err, ErrExists) {
		t.Fatalf("want ErrExists, got %v", err)
	}
}
