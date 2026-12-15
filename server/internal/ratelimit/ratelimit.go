// Package ratelimit has two small in-memory limiters.
package ratelimit

import (
	"sync"
	"time"
)

// Bucket is a token bucket: `burst` actions at once, refilled at `perSecond`.
type Bucket struct {
	mu        sync.Mutex
	tokens    float64
	burst     float64
	perSecond float64
	last      time.Time
	now       func() time.Time
}

func NewBucket(burst int, perSecond float64) *Bucket {
	return &Bucket{tokens: float64(burst), burst: float64(burst), perSecond: perSecond, now: time.Now, last: time.Now()}
}

func (b *Bucket) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.tokens = min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.perSecond)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Window counts hits per key in a fixed window (for login attempts per address).
type Window struct {
	mu     sync.Mutex
	limit  int
	length time.Duration
	hits   map[string]*entry
	now    func() time.Time
}

type entry struct {
	count int
	reset time.Time
}

func NewWindow(limit int, length time.Duration) *Window {
	return &Window{limit: limit, length: length, hits: map[string]*entry{}, now: time.Now}
}

func (w *Window) Allow(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	for k, e := range w.hits {
		if !e.reset.After(now) {
			delete(w.hits, k)
		}
	}
	e := w.hits[key]
	if e == nil {
		e = &entry{reset: now.Add(w.length)}
		w.hits[key] = e
	}
	e.count++
	return e.count <= w.limit
}
