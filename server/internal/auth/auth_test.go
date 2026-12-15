package auth

import (
	"testing"
	"time"
)

func TestTokensRoundTripAndExpire(t *testing.T) {
	tk, err := NewTokens([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := tk.Issue(Claims{UserID: 7, Name: "alice"})
	c, err := tk.Verify(raw)
	if err != nil || c.UserID != 7 || c.Name != "alice" {
		t.Fatalf("verify: %v %v", c, err)
	}
	later := *tk
	later.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := later.Verify(raw); err == nil {
		t.Fatal("expired token accepted")
	}
	if _, err := NewTokens([]byte("short"), time.Hour); err == nil {
		t.Fatal("short secret accepted")
	}
}

func TestValidation(t *testing.T) {
	for n, want := range map[string]bool{"ab": false, "abc": true, "a_b_9": true, "has space": false, "waytoolongusernamethatisbad": false} {
		if ValidName(n) != want {
			t.Errorf("ValidName(%q) = %v", n, !want)
		}
	}
	if ValidPassword("1234567") || !ValidPassword("12345678") {
		t.Error("password length rule")
	}
	h, _ := Hasher{Cost: 4}.Hash("correct horse")
	if !Check(h, "correct horse") || Check(h, "wrong") {
		t.Error("bcrypt check")
	}
}
