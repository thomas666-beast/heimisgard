package ban

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var (
	idA = strings.Repeat("a", 52)
	idB = strings.Repeat("b", 52)
)

func TestParse(t *testing.T) {
	ids, err := Parse(strings.NewReader("# header\n\n" + idA + "  # spam\n  " + idB + "\n" + idA + "\n"))
	if err != nil || len(ids) != 2 {
		t.Fatalf("got %v, %v", ids, err)
	}
	for _, bad := range []string{"nope\n", idA + "x\n", "../../etc/passwd\n", strings.ToUpper(idA) + "\n"} {
		if _, err := Parse(strings.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "line 1") {
			t.Errorf("Parse(%q): want a line-1 error, got %v", bad, err)
		}
	}
}

func TestNilListBansNobody(t *testing.T) {
	var l *List
	if l.Banned(idA) || len(l.IDs()) != 0 {
		t.Fatal("nil list must be empty")
	}
}

func TestReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ban.txt")
	l := New()

	if changed, err := l.Reload(path); err != nil || !changed || len(l.IDs()) != 0 {
		t.Fatalf("missing file: %v %v", changed, err)
	}
	if changed, _ := l.Reload(path); changed {
		t.Fatal("unchanged missing file reported as changed")
	}

	_ = os.WriteFile(path, []byte(idA+"\n"), 0o600)
	if changed, err := l.Reload(path); err != nil || !changed || !l.Banned(idA) || l.Banned(idB) {
		t.Fatalf("first load: %v %v %v", changed, err, l.IDs())
	}
	if changed, _ := l.Reload(path); changed {
		t.Fatal("unchanged file reported as changed")
	}

	_ = os.WriteFile(path, []byte(idA+"\n"+idB+"\n"), 0o600)
	if changed, _ := l.Reload(path); !changed || !l.Banned(idB) {
		t.Fatal("added id not picked up")
	}

	_ = os.WriteFile(path, []byte(idA+"\nnot-an-id\n"), 0o600)
	if _, err := l.Reload(path); err == nil {
		t.Fatal("invalid file accepted")
	}
	if !l.Banned(idA) || !l.Banned(idB) {
		t.Fatal("previous list was lost after a bad edit")
	}

	_ = os.Remove(path)
	if changed, _ := l.Reload(path); !changed || len(l.IDs()) != 0 {
		t.Fatal("deleting the file should clear the list")
	}
}

func TestWatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ban.txt")
	l := New()
	var calls int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.Watch(ctx, path, 10*time.Millisecond, func() { atomic.AddInt32(&calls, 1) }, nil)

	time.Sleep(50 * time.Millisecond)
	_ = os.WriteFile(path, []byte(idA+"\n"), 0o600)
	deadline := time.Now().Add(2 * time.Second)
	for !l.Banned(idA) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !l.Banned(idA) || atomic.LoadInt32(&calls) == 0 {
		t.Fatalf("watch did not reload (calls=%d)", atomic.LoadInt32(&calls))
	}
}
