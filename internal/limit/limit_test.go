package limit

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestAllowBurstAndRefill(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := New(Config{Rate: 2, Burst: 4, Now: c.now})
	for i := 0; i < 4; i++ {
		if !l.Allow("a") {
			t.Fatalf("burst request %d denied", i)
		}
	}
	if l.Allow("a") {
		t.Fatal("request over the burst allowed")
	}
	c.t = c.t.Add(500 * time.Millisecond)
	if !l.Allow("a") || l.Allow("a") {
		t.Fatal("expected exactly one token after 500ms at 2/s")
	}
	c.t = c.t.Add(time.Hour)
	for i := 0; i < 4; i++ {
		if !l.Allow("a") {
			t.Fatal("bucket did not refill")
		}
	}
	if l.Allow("a") {
		t.Fatal("refill exceeded the burst")
	}
}

func TestKeysAreIndependent(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := New(Config{Rate: 1, Burst: 1, Now: c.now})
	if !l.Allow("a") || l.Allow("a") {
		t.Fatal("key a misbehaves")
	}
	if !l.Allow("b") {
		t.Fatal("key b was affected by key a")
	}
}

func TestReserve(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := New(Config{Rate: 100, Burst: 100, Now: c.now})
	if d := l.Reserve("n", 100); d != 0 {
		t.Fatalf("full bucket should not wait, got %v", d)
	}
	if d := l.Reserve("n", 50); d != 500*time.Millisecond {
		t.Fatalf("want 500ms, got %v", d)
	}
	c.t = c.t.Add(time.Second)
	if d := l.Reserve("n", 10); d != 0 {
		t.Fatalf("after refill want 0, got %v", d)
	}
}

func TestSweepDropsIdleKeys(t *testing.T) {
	c := &clock{t: time.Unix(1000, 0)}
	l := New(Config{Rate: 10, Burst: 10, Now: c.now})
	for i := 0; i < 1100; i++ {
		l.Allow(fmt.Sprintf("k%d", i))
	}
	if l.Len() != 1100 {
		t.Fatalf("want 1100 keys, got %d", l.Len())
	}
	c.t = c.t.Add(2 * time.Minute)
	l.Allow("new")
	if l.Len() != 1 {
		t.Fatalf("idle keys were not swept: %d left", l.Len())
	}
}

func TestGate(t *testing.T) {
	g := NewGate(2)
	r1, ok1 := g.Acquire("n")
	r2, ok2 := g.Acquire("n")
	if !ok1 || !ok2 {
		t.Fatal("first two acquires must succeed")
	}
	if _, ok := g.Acquire("n"); ok {
		t.Fatal("third acquire must fail")
	}
	if _, ok := g.Acquire("other"); !ok {
		t.Fatal("other key must be independent")
	}
	r1()
	r1() // releasing twice must not free a second slot
	if _, ok := g.Acquire("n"); !ok {
		t.Fatal("slot not freed")
	}
	if _, ok := g.Acquire("n"); ok {
		t.Fatal("double release freed two slots")
	}
	r2()
}

func TestGateCleansUp(t *testing.T) {
	g := NewGate(1)
	r, _ := g.Acquire("n")
	r()
	if g.Len() != 0 {
		t.Fatal("empty key left in gate")
	}
}

func TestGateConcurrent(t *testing.T) {
	g := NewGate(5)
	var cur, peak int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, ok := g.Acquire("n")
			if !ok {
				return
			}
			n := atomic.AddInt32(&cur, 1)
			for {
				p := atomic.LoadInt32(&peak)
				if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			atomic.AddInt32(&cur, -1)
			rel()
		}()
	}
	wg.Wait()
	if peak > 5 {
		t.Fatalf("peak concurrency %d exceeds the gate", peak)
	}
}
