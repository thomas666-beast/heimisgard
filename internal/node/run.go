package node

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/store"
	"github.com/thomas666-beast/heimisgard/internal/tunnel"
)

var (
	ErrConfig  = errors.New("invalid node config")
	errRefresh = errors.New("profile changed, reconnecting")
)

type Config struct {
	Relays        []string // relay base URLs, e.g. http://127.0.0.1:8080
	Identity      *identity.Identity
	Store         *store.Store
	Handler       http.Handler
	Refresh       *Signal           // optional: reconnect everywhere when triggered
	RelayTokens   map[string]string // relay connect URL -> admission token (private relays)
	AllowInsecure bool              // allow plain http relays that are not on loopback
	MinBackoff    time.Duration
	MaxBackoff    time.Duration
	StableAfter   time.Duration // a session this long resets the backoff
	DialTimeout   time.Duration
	Logf          func(format string, args ...any)
}

func (c Config) withDefaults() Config {
	if c.MinBackoff <= 0 {
		c.MinBackoff = time.Second
	}
	if c.MaxBackoff < c.MinBackoff {
		c.MaxBackoff = 60 * time.Second
		if c.MaxBackoff < c.MinBackoff {
			c.MaxBackoff = c.MinBackoff
		}
	}
	if c.StableAfter <= 0 {
		c.StableAfter = 30 * time.Second
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = 15 * time.Second
	}
	return c
}

func (c Config) logf(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

func (c Config) connectURLs() ([]string, error) {
	if c.Identity == nil || c.Store == nil || c.Handler == nil {
		return nil, fmt.Errorf("%w: identity, store and handler are required", ErrConfig)
	}
	if len(c.Relays) == 0 {
		return nil, fmt.Errorf("%w: at least one relay is required", ErrConfig)
	}
	seen := map[string]bool{}
	var out []string
	for _, base := range c.Relays {
		if err := checkTransport(base, c.AllowInsecure); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfig, err)
		}
		u, err := tunnel.ConnectURL(base)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrConfig, err)
		}
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out, nil
}

// Run keeps the node connected to every relay until ctx is cancelled.
func Run(ctx context.Context, cfg Config) error {
	cfg = cfg.withDefaults()
	urls, err := cfg.connectURLs()
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for _, u := range urls {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			cfg.maintain(ctx, u)
		}(u)
	}
	wg.Wait()
	return nil
}

func (c Config) maintain(ctx context.Context, relayURL string) {
	backoff := c.MinBackoff
	for ctx.Err() == nil {
		started := time.Now()
		err := c.session(ctx, relayURL)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errRefresh) {
			continue
		}
		if time.Since(started) >= c.StableAfter {
			backoff = c.MinBackoff
		}
		wait := jitter(backoff)
		c.logf("relay %s: %v; retrying in %s", relayURL, err, wait.Round(time.Millisecond))
		if !sleep(ctx, wait) {
			return
		}
		backoff = nextBackoff(backoff, c.MaxBackoff)
	}
}

func (c Config) session(ctx context.Context, relayURL string) error {
	// Grab the refresh channel before reading the profile so a change that
	// happens in between is never missed.
	refresh := c.Refresh.Wait()

	p, err := c.Store.GetProfile()
	if err != nil {
		return fmt.Errorf("read profile: %w", err)
	}
	dctx, cancel := context.WithTimeout(ctx, c.DialTimeout)
	ys, err := tunnel.DialWithToken(dctx, relayURL, c.Identity, p.Name, p.Description, c.RelayTokens[relayURL])
	cancel()
	if err != nil {
		return err
	}
	c.logf("connected to %s", relayURL)

	srv := &http.Server{Handler: c.Handler, ReadHeaderTimeout: 10 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ys) }()

	refreshed := false
	select {
	case <-ctx.Done():
	case <-ys.CloseChan():
	case <-refresh:
		refreshed = true
	case <-done:
		done = nil
	}
	_ = ys.Close()
	_ = srv.Close()
	if done != nil {
		<-done
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if refreshed {
		return errRefresh
	}
	return errors.New("tunnel closed")
}

func nextBackoff(cur, max time.Duration) time.Duration {
	n := cur * 2
	if n <= 0 || n > max {
		return max
	}
	return n
}

// jitter returns a duration in [d/2, d].
func jitter(d time.Duration) time.Duration {
	half := d / 2
	if half <= 0 {
		return d
	}
	return half + time.Duration(rand.Int63n(int64(half)+1))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
