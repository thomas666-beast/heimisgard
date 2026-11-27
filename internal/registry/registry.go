package registry

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrFull = errors.New("registry full")

// Session is a live tunnel to a node. Implementations must be comparable
// (use a pointer type).
type Session interface {
	Close() error
}

type Info struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Since       time.Time `json:"since"`
}

type Config struct {
	TTL time.Duration
	Max int
	Now func() time.Time
}

type entry struct {
	info     Info
	session  Session
	lastSeen time.Time
}

type Registry struct {
	mu    sync.RWMutex
	nodes map[string]*entry
	ttl   time.Duration
	max   int
	now   func() time.Time
}

func New(cfg Config) *Registry {
	if cfg.TTL <= 0 {
		cfg.TTL = 45 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Registry{
		nodes: make(map[string]*entry),
		ttl:   cfg.TTL,
		max:   cfg.Max,
		now:   cfg.Now,
	}
}

func (r *Registry) expired(e *entry, now time.Time) bool {
	return now.Sub(e.lastSeen) > r.ttl
}

func closeAll(ss []Session) {
	for _, s := range ss {
		_ = s.Close()
	}
}

// Register adds a node or replaces its previous session.
func (r *Registry) Register(info Info, s Session) error {
	now := r.now()
	var toClose []Session

	r.mu.Lock()
	old, exists := r.nodes[info.ID]
	if exists {
		toClose = append(toClose, old.session)
	} else if r.max > 0 && len(r.nodes) >= r.max {
		for id, e := range r.nodes {
			if r.expired(e, now) {
				toClose = append(toClose, e.session)
				delete(r.nodes, id)
			}
		}
		if len(r.nodes) >= r.max {
			r.mu.Unlock()
			closeAll(toClose)
			return ErrFull
		}
	}
	info.Since = now
	r.nodes[info.ID] = &entry{info: info, session: s, lastSeen: now}
	r.mu.Unlock()

	closeAll(toClose)
	return nil
}

// Unregister removes the node only if s is still its current session.
func (r *Registry) Unregister(id string, s Session) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.nodes[id]
	if !ok || e.session != s {
		return false
	}
	delete(r.nodes, id)
	return true
}

// Touch records a heartbeat for the node's current session.
func (r *Registry) Touch(id string, s Session) bool {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.nodes[id]
	if !ok || e.session != s || r.expired(e, now) {
		return false
	}
	e.lastSeen = now
	return true
}

// Lookup returns a live node and its session.
func (r *Registry) Lookup(id string) (Info, Session, bool) {
	now := r.now()
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.nodes[id]
	if !ok || r.expired(e, now) {
		return Info{}, nil, false
	}
	return e.info, e.session, true
}

// List returns live nodes sorted by name, then ID.
func (r *Registry) List() []Info {
	now := r.now()
	r.mu.RLock()
	out := make([]Info, 0, len(r.nodes))
	for _, e := range r.nodes {
		if !r.expired(e, now) {
			out = append(out, e.info)
		}
	}
	r.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (r *Registry) Len() int {
	return len(r.List())
}

// Reap removes expired nodes, closes their sessions and returns their IDs.
func (r *Registry) Reap() []string {
	now := r.now()
	var ids []string
	var toClose []Session

	r.mu.Lock()
	for id, e := range r.nodes {
		if r.expired(e, now) {
			ids = append(ids, id)
			toClose = append(toClose, e.session)
			delete(r.nodes, id)
		}
	}
	r.mu.Unlock()

	closeAll(toClose)
	sort.Strings(ids)
	return ids
}

// Run calls Reap every interval until ctx is cancelled.
func (r *Registry) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Reap()
		}
	}
}

// Page returns one page of live nodes (sorted by name) matching query, plus
// the total number of matches. An empty query matches everything.
func (r *Registry) Page(offset, limit int, query string) ([]Info, int) {
	all := r.List()
	if q := strings.ToLower(strings.TrimSpace(query)); q != "" {
		kept := make([]Info, 0, len(all))
		for _, in := range all {
			if strings.Contains(strings.ToLower(in.Name), q) ||
				strings.Contains(strings.ToLower(in.Description), q) {
				kept = append(kept, in)
			}
		}
		all = kept
	}
	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if limit < 0 {
		limit = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total || end < offset {
		end = total
	}
	out := make([]Info, end-offset)
	copy(out, all[offset:end])
	return out, total
}
