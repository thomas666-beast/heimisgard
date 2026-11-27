package nodeapi

import (
	"sync/atomic"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/store"
)

func TestProfileChangeHook(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	api := New(s)
	var calls int32
	api.OnProfileChange = func() { atomic.AddInt32(&calls, 1) }
	h := api.Admin(tok, 1<<20)

	rec := call(h, "PUT", "/admin/api/profile", jb(map[string]string{"name": "Odin", "description": "d"}), nil)
	if rec.Code != 200 || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("valid update: %d, hook calls %d", rec.Code, calls)
	}
	rec = call(h, "PUT", "/admin/api/profile", jb(map[string]string{"name": "", "description": "d"}), nil)
	if rec.Code != 400 || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("invalid update: %d, hook calls %d", rec.Code, calls)
	}
}
