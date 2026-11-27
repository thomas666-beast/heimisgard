package registry

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeSession struct{ closed int32 }

func (f *fakeSession) Close() error {
	atomic.StoreInt32(&f.closed, 1)
	return nil
}
func (f *fakeSession) isClosed() bool { return atomic.LoadInt32(&f.closed) == 1 }

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newReg(max int) (*Registry, *clock) {
	c := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	return New(Config{TTL: 30 * time.Second, Max: max, Now: c.now}), c
}

func info(id, name string) Info { return Info{ID: id, Name: name} }

func TestRegisterAndListSorted(t *testing.T) {
	r, _ := newReg(0)
	r.Register(info("c", "bravo"), &fakeSession{})
	r.Register(info("b", "Alpha"), &fakeSession{})
	r.Register(info("a", "alpha"), &fakeSession{})
	got := r.List()
	want := []string{"a", "b", "c"}
	if len(got) != 3 {
		t.Fatalf("want 3 nodes, got %d", len(got))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("pos %d: want %s, got %s", i, id, got[i].ID)
		}
	}
}

func TestSinceIsSet(t *testing.T) {
	r, c := newReg(0)
	r.Register(info("a", "A"), &fakeSession{})
	if !r.List()[0].Since.Equal(c.t) {
		t.Fatal("since not set to registration time")
	}
}

func TestExpiryHidesNode(t *testing.T) {
	r, c := newReg(0)
	r.Register(info("a", "A"), &fakeSession{})
	c.advance(31 * time.Second)
	if len(r.List()) != 0 || r.Len() != 0 {
		t.Fatal("expired node still listed")
	}
	if _, _, ok := r.Lookup("a"); ok {
		t.Fatal("expired node still found")
	}
}

func TestTouchExtendsLife(t *testing.T) {
	r, c := newReg(0)
	s := &fakeSession{}
	r.Register(info("a", "A"), s)
	c.advance(20 * time.Second)
	if !r.Touch("a", s) {
		t.Fatal("touch failed")
	}
	c.advance(20 * time.Second)
	if _, _, ok := r.Lookup("a"); !ok {
		t.Fatal("touched node expired too early")
	}
}

func TestTouchWrongSessionOrExpired(t *testing.T) {
	r, c := newReg(0)
	s := &fakeSession{}
	r.Register(info("a", "A"), s)
	if r.Touch("a", &fakeSession{}) {
		t.Fatal("touch with wrong session succeeded")
	}
	if r.Touch("missing", s) {
		t.Fatal("touch on unknown id succeeded")
	}
	c.advance(31 * time.Second)
	if r.Touch("a", s) {
		t.Fatal("touch on expired node succeeded")
	}
}

func TestReplaceClosesOldSession(t *testing.T) {
	r, _ := newReg(0)
	old, fresh := &fakeSession{}, &fakeSession{}
	r.Register(info("a", "A"), old)
	r.Register(info("a", "A2"), fresh)
	if !old.isClosed() || fresh.isClosed() {
		t.Fatal("wrong session closed on replace")
	}
	if r.Unregister("a", old) {
		t.Fatal("stale unregister removed the new session")
	}
	_, s, ok := r.Lookup("a")
	if !ok || s != Session(fresh) {
		t.Fatal("new session lost")
	}
}

func TestUnregister(t *testing.T) {
	r, _ := newReg(0)
	s := &fakeSession{}
	r.Register(info("a", "A"), s)
	if !r.Unregister("a", s) {
		t.Fatal("unregister failed")
	}
	if r.Unregister("a", s) {
		t.Fatal("second unregister succeeded")
	}
	if r.Len() != 0 {
		t.Fatal("node still present")
	}
}

func TestReap(t *testing.T) {
	r, c := newReg(0)
	s1, s2 := &fakeSession{}, &fakeSession{}
	r.Register(info("a", "A"), s1)
	c.advance(20 * time.Second)
	r.Register(info("b", "B"), s2)
	c.advance(15 * time.Second)
	ids := r.Reap()
	if len(ids) != 1 || ids[0] != "a" {
		t.Fatalf("want [a], got %v", ids)
	}
	if !s1.isClosed() || s2.isClosed() {
		t.Fatal("wrong sessions closed by reap")
	}
	if r.Len() != 1 {
		t.Fatal("live node was removed")
	}
}

func TestMaxCapacity(t *testing.T) {
	r, c := newReg(2)
	r.Register(info("a", "A"), &fakeSession{})
	expiring := &fakeSession{}
	r.Register(info("b", "B"), expiring)
	if err := r.Register(info("c", "C"), &fakeSession{}); err != ErrFull {
		t.Fatalf("want ErrFull, got %v", err)
	}
	if err := r.Register(info("a", "A again"), &fakeSession{}); err != nil {
		t.Fatalf("re-register at capacity failed: %v", err)
	}
	c.advance(31 * time.Second)
	if err := r.Register(info("c", "C"), &fakeSession{}); err != nil {
		t.Fatalf("expired entries should free space: %v", err)
	}
	if !expiring.isClosed() {
		t.Fatal("evicted session not closed")
	}
}

func TestListReturnsCopy(t *testing.T) {
	r, _ := newReg(0)
	r.Register(info("a", "A"), &fakeSession{})
	l := r.List()
	l[0].Name = "hacked"
	if r.List()[0].Name != "A" {
		t.Fatal("list leaked internal state")
	}
}

func TestRunReapsInBackground(t *testing.T) {
	r := New(Config{TTL: 20 * time.Millisecond})
	s := &fakeSession{}
	r.Register(info("a", "A"), s)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx, 5*time.Millisecond); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for !s.isClosed() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !s.isClosed() {
		t.Fatal("reaper never closed expired session")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop on cancel")
	}
}

func TestConcurrentUse(t *testing.T) {
	r := New(Config{TTL: time.Minute})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				id := fmt.Sprintf("n%d", i%10)
				s := &fakeSession{}
				r.Register(info(id, id), s)
				r.Touch(id, s)
				r.List()
				r.Lookup(id)
				r.Unregister(id, s)
				r.Reap()
			}
		}(g)
	}
	wg.Wait()
}

func TestPage(t *testing.T) {
	r, c := newReg(0)
	for i, n := range []string{"bravo", "Alpha", "charlie", "delta", "echo"} {
		r.Register(Info{ID: fmt.Sprintf("id%d", i), Name: n}, &fakeSession{})
	}
	r.Register(Info{ID: "v", Name: "zeta", Description: "Viking tutorials"}, &fakeSession{})

	names := func(in []Info) string {
		var out []string
		for _, i := range in {
			out = append(out, i.Name)
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		offset, limit int
		q, want       string
		total         int
	}{
		{0, 2, "", "Alpha,bravo", 6},
		{2, 2, "", "charlie,delta", 6},
		{4, 2, "", "echo,zeta", 6},
		{6, 2, "", "", 6},
		{100, 2, "", "", 6},
		{-5, 1, "", "Alpha", 6},
		{0, 0, "", "", 6},
		{0, 10, "ALPHA", "Alpha", 1},
		{0, 10, "viking", "zeta", 1},
		{0, 10, "   ", "Alpha,bravo,charlie,delta,echo,zeta", 6},
		{0, 10, "nomatch", "", 0},
	}
	for _, tc := range cases {
		got, total := r.Page(tc.offset, tc.limit, tc.q)
		if names(got) != tc.want || total != tc.total || got == nil {
			t.Errorf("Page(%d,%d,%q) = %q (total %d), want %q (total %d)",
				tc.offset, tc.limit, tc.q, names(got), total, tc.want, tc.total)
		}
	}

	c.advance(31 * time.Second)
	if got, total := r.Page(0, 10, ""); len(got) != 0 || total != 0 {
		t.Fatalf("expired nodes listed: %d (total %d)", len(got), total)
	}
}
