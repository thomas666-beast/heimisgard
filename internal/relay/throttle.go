package relay

import (
	"context"
	"io"
	"time"
)

const throttleChunk = 32 << 10

// throttledBody delays reads so the bytes flowing through it respect a
// shared bandwidth bucket. It gives up as soon as the visitor goes away.
type throttledBody struct {
	rc   io.ReadCloser
	ctx  context.Context
	take func(n int) time.Duration
}

func (t *throttledBody) Read(p []byte) (int, error) {
	if len(p) > throttleChunk {
		p = p[:throttleChunk]
	}
	n, err := t.rc.Read(p)
	if n > 0 {
		if d := t.take(n); d > 0 {
			timer := time.NewTimer(d)
			select {
			case <-timer.C:
			case <-t.ctx.Done():
				timer.Stop()
				return n, t.ctx.Err()
			}
		}
	}
	return n, err
}

func (t *throttledBody) Close() error { return t.rc.Close() }
