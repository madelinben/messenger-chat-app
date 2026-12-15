package ratelimit

import (
	"testing"
	"time"
)

func TestBucketAllowsBurstThenRefills(t *testing.T) {
	now := time.Now()
	b := NewBucket(3, 1)
	b.now, b.last = func() time.Time { return now }, now
	for i := 0; i < 3; i++ {
		if !b.Allow() {
			t.Fatalf("burst %d refused", i)
		}
	}
	if b.Allow() {
		t.Fatal("4th immediate action allowed")
	}
	now = now.Add(1500 * time.Millisecond)
	if !b.Allow() {
		t.Fatal("no refill after 1.5s")
	}
	if b.Allow() {
		t.Fatal("refill gave more than 1 token")
	}
}

func TestWindowCountsPerKeyAndResets(t *testing.T) {
	now := time.Now()
	w := NewWindow(2, time.Minute)
	w.now = func() time.Time { return now }
	if !w.Allow("a") || !w.Allow("a") || w.Allow("a") {
		t.Fatal("limit of 2 not enforced")
	}
	if !w.Allow("b") {
		t.Fatal("other key should be independent")
	}
	now = now.Add(61 * time.Second)
	if !w.Allow("a") {
		t.Fatal("window did not reset")
	}
}
