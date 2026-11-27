package limit

import (
	"math"
	"sync"
	"time"
)

type Config struct {
	Rate  float64 // tokens per second; must be > 0
	Burst float64 // bucket size
	Now   func() time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter is a set of token buckets, one per key.
type Limiter struct {
	mu        sync.Mutex
	rate      float64
	burst     float64
	now       func() time.Time
	m         map[string]*bucket
	lastSweep time.Time
}

func New(c Config) *Limiter {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Burst < 1 {
		c.Burst = 1
	}
	return &Limiter{rate: c.Rate, burst: c.Burst, now: c.Now, m: make(map[string]*bucket)}
}

func (l *Limiter) get(key string, now time.Time) *bucket {
	b, ok := l.m[key]
	if !ok {
		l.maybeSweep(now)
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
		return b
	}
	if el := now.Sub(b.last).Seconds(); el > 0 {
		b.tokens = math.Min(l.burst, b.tokens+el*l.rate)
		b.last = now
	}
	return b
}

// maybeSweep drops buckets idle for longer than a full refill: they are full
// again, so forgetting them loses nothing.
func (l *Limiter) maybeSweep(now time.Time) {
	if len(l.m) < 1024 || now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	ttl := time.Duration(l.burst / l.rate * float64(time.Second))
	if ttl < time.Minute {
		ttl = time.Minute
	}
	for k, b := range l.m {
		if now.Sub(b.last) > ttl {
			delete(l.m, k)
		}
	}
}

func (l *Limiter) Allow(key string) bool { return l.AllowN(key, 1) }

func (l *Limiter) AllowN(key string, n float64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key, l.now())
	if b.tokens >= n {
		b.tokens -= n
		return true
	}
	return false
}

// Reserve takes n tokens unconditionally and returns how long the caller
// should wait before using them (zero if the bucket had enough).
func (l *Limiter) Reserve(key string, n float64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key, l.now())
	b.tokens -= n
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / l.rate * float64(time.Second))
}

func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}

// Gate limits concurrent holders per key.
type Gate struct {
	mu  sync.Mutex
	max int
	n   map[string]int
}

func NewGate(max int) *Gate { return &Gate{max: max, n: make(map[string]int)} }

func (g *Gate) Acquire(key string) (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.n[key] >= g.max {
		return nil, false
	}
	g.n[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.n[key]--; g.n[key] <= 0 {
				delete(g.n, key)
			}
		})
	}, true
}

func (g *Gate) Len() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.n)
}
