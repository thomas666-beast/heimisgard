package ban

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/identity"
)

// List is a set of banned node IDs. A nil *List bans nobody.
type List struct {
	mu     sync.RWMutex
	ids    map[string]struct{}
	sig    string
	loaded bool
}

func New() *List { return &List{ids: map[string]struct{}{}} }

func (l *List) Banned(id string) bool {
	if l == nil {
		return false
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	_, ok := l.ids[id]
	return ok
}

func (l *List) IDs() []string {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]string, 0, len(l.ids))
	for id := range l.ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Parse reads one node ID per line. Text after '#' is a comment.
func Parse(r io.Reader) (map[string]struct{}, error) {
	ids := map[string]struct{}{}
	sc := bufio.NewScanner(r)
	line := 0
	for sc.Scan() {
		line++
		s := sc.Text()
		if i := strings.IndexByte(s, '#'); i >= 0 {
			s = s[:i]
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !identity.ValidID(s) {
			return nil, fmt.Errorf("line %d: %q is not a valid node id", line, s)
		}
		ids[s] = struct{}{}
	}
	return ids, sc.Err()
}

// Reload re-reads path if it changed since the last successful load. A missing
// file means an empty list. On a parse error the previous list stays active.
func (l *List) Reload(path string) (changed bool, err error) {
	sig := "missing"
	st, err := os.Stat(path)
	switch {
	case err == nil:
		sig = fmt.Sprintf("%d/%d", st.ModTime().UnixNano(), st.Size())
	case !errors.Is(err, os.ErrNotExist):
		return false, err
	}

	l.mu.RLock()
	same := l.loaded && l.sig == sig
	l.mu.RUnlock()
	if same {
		return false, nil
	}

	ids := map[string]struct{}{}
	if sig != "missing" {
		f, err := os.Open(path)
		if err != nil {
			return false, err
		}
		defer f.Close()
		if ids, err = Parse(f); err != nil {
			return false, err
		}
	}
	l.mu.Lock()
	l.ids, l.sig, l.loaded = ids, sig, true
	l.mu.Unlock()
	return true, nil
}

// Watch polls path every interval and calls onChange after each reload.
func (l *List) Watch(ctx context.Context, path string, every time.Duration, onChange func(), logf func(string, ...any)) {
	t := time.NewTicker(every)
	defer t.Stop()
	lastErr := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			changed, err := l.Reload(path)
			if err != nil {
				if msg := err.Error(); msg != lastErr && logf != nil {
					logf("banlist %s: %v (keeping previous list)", path, err)
					lastErr = msg
				}
				continue
			}
			lastErr = ""
			if changed && onChange != nil {
				onChange()
			}
		}
	}
}
