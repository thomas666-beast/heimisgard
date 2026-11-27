package relay

import (
	"context"
	"errors"
	"math"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/thomas666-beast/heimisgard/internal/admission"
	"github.com/thomas666-beast/heimisgard/internal/ban"
	"github.com/thomas666-beast/heimisgard/internal/limit"
	"github.com/thomas666-beast/heimisgard/internal/proto"
	"github.com/thomas666-beast/heimisgard/internal/registry"
	"github.com/thomas666-beast/heimisgard/internal/textsafe"
	"github.com/thomas666-beast/heimisgard/internal/tunnel"
)

const ConnectPath = tunnel.ConnectPath

// Opener is implemented by registry sessions that can open a stream to the node.
type Opener interface {
	Open() (net.Conn, error)
}

type TunnelSession struct {
	ys *yamux.Session
}

func (t *TunnelSession) Open() (net.Conn, error) { return t.ys.Open() }
func (t *TunnelSession) Close() error            { return t.ys.Close() }

type Server struct {
	Registry          *registry.Registry
	Audience          string
	HandshakeTimeout  time.Duration
	HeartbeatInterval time.Duration
	Logf              func(format string, args ...any)

	// Abuse protection. The zero value of each field means "unlimited".
	RequestLimiter  *limit.Limiter // per client IP, all HTTP requests except connects
	ConnectLimiter  *limit.Limiter // per client IP, /_connect only
	NodeStreams     int            // max concurrent proxied requests per node
	NodeBytesPerSec int64          // response bandwidth cap per node
	Ban             *ban.List
	TrustProxy      bool // use the last X-Forwarded-For entry as the client IP

	// Admission is optional. When set, only nodes holding a valid admission
	// token for their node ID may join (private relay). nil = open relay.
	Admission *admission.Verifier

	once sync.Once
	gate *limit.Gate
	bw   *limit.Limiter
}

func (s *Server) init() {
	s.once.Do(func() {
		if s.NodeStreams > 0 {
			s.gate = limit.NewGate(s.NodeStreams)
		}
		if s.NodeBytesPerSec > 0 {
			rate := float64(s.NodeBytesPerSec)
			s.bw = limit.New(limit.Config{Rate: rate, Burst: math.Max(rate, 32<<10)})
		}
	})
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *Server) handshakeTimeout() time.Duration {
	if s.HandshakeTimeout > 0 {
		return s.HandshakeTimeout
	}
	return 10 * time.Second
}

func (s *Server) heartbeatInterval() time.Duration {
	if s.HeartbeatInterval > 0 {
		return s.HeartbeatInterval
	}
	return 15 * time.Second
}

func (s *Server) Handler() http.Handler {
	s.init()
	mux := http.NewServeMux()
	mux.HandleFunc(ConnectPath, s.handleConnect)
	mux.HandleFunc("/api/nodes", s.handleNodes)
	mux.HandleFunc("/", s.handleRoot)
	return s.guard(mux)
}

// EvictBanned closes the tunnel of every online node that is on the ban list.
func (s *Server) EvictBanned() int {
	n := 0
	for _, id := range s.Ban.IDs() {
		if _, sess, ok := s.Registry.Lookup(id); ok {
			_ = sess.Close()
			n++
		}
	}
	return n
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(proto.MaxMessageSize)

	audience := s.Audience
	if audience == "" {
		audience = r.Host
	}

	hctx, cancel := context.WithTimeout(context.Background(), s.handshakeTimeout())
	var admitUntil time.Time
	info, ok := s.handshake(hctx, c, audience, &admitUntil)
	cancel()
	if !ok {
		return
	}

	nc := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
	ys, err := yamux.Client(nc, tunnel.YamuxConfig())
	if err != nil {
		return
	}
	sess := &TunnelSession{ys: ys}
	if err := s.Registry.Register(info, sess); err != nil {
		s.logf("reject %s: %v", info.ID, err)
		_ = ys.Close()
		return
	}
	defer func() {
		s.Registry.Unregister(info.ID, sess)
		_ = sess.Close()
		s.logf("node offline: %s", info.ID)
	}()
	s.logf("node online: %q (%s)", info.Name, info.ID)

	// In a private relay the session ends when the admission token expires.
	if !admitUntil.IsZero() {
		expiry := time.AfterFunc(time.Until(admitUntil), func() { _ = sess.Close() })
		defer expiry.Stop()
	}

	s.heartbeat(info.ID, sess)
}

func (s *Server) handshake(ctx context.Context, c *websocket.Conn, audience string, admitUntil *time.Time) (registry.Info, bool) {
	ch, err := proto.NewChallenge()
	if err != nil {
		return registry.Info{}, false
	}
	raw, err := proto.Encode(ch)
	if err != nil {
		return registry.Info{}, false
	}
	if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
		return registry.Info{}, false
	}

	_, data, err := c.Read(ctx)
	if err != nil {
		return registry.Info{}, false
	}
	h, err := proto.DecodeHello(data)
	if err != nil {
		reject(ctx, c, "bad_hello", err)
		return registry.Info{}, false
	}
	id, err := proto.VerifyHello(audience, ch, h)
	if err != nil {
		code := "bad_hello"
		if err == proto.ErrSignature {
			code = "auth_failed"
		}
		reject(ctx, c, code, err)
		return registry.Info{}, false
	}
	if s.Ban.Banned(id) {
		reject(ctx, c, "banned", errors.New("node is banned from this relay"))
		return registry.Info{}, false
	}
	if s.Admission != nil {
		if err := s.Admission.Verify(h.Admission, audience, id, time.Now()); err != nil {
			code, msg := "admission_denied", err.Error()
			switch {
			case h.Admission == "":
				code = "admission_required"
				msg = "this relay is private: ask its operator for an admission token for node " + id
			case errors.Is(err, admission.ErrExpired):
				code = "admission_expired"
			}
			reject(ctx, c, code, errors.New(msg))
			return registry.Info{}, false
		}
		if exp, err := admission.ExpiresAt(h.Admission); err == nil {
			*admitUntil = exp
		}
	}

	raw, err = proto.Encode(proto.Welcome{Type: proto.TypeWelcome, ID: id})
	if err != nil {
		return registry.Info{}, false
	}
	if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
		return registry.Info{}, false
	}
	return registry.Info{
		ID:          id,
		Name:        textsafe.Line(h.Name),
		Description: textsafe.Text(h.Description),
	}, true
}

func reject(ctx context.Context, c *websocket.Conn, code string, cause error) {
	raw, err := proto.Encode(proto.ErrorMsg{Type: proto.TypeError, Code: code, Message: cause.Error()})
	if err == nil {
		_ = c.Write(ctx, websocket.MessageText, raw)
	}
	_ = c.Close(websocket.StatusPolicyViolation, "handshake failed")
}

func (s *Server) heartbeat(id string, sess *TunnelSession) {
	t := time.NewTicker(s.heartbeatInterval())
	defer t.Stop()
	for {
		select {
		case <-sess.ys.CloseChan():
			return
		case <-t.C:
			if _, err := sess.ys.Ping(); err != nil {
				return
			}
			if !s.Registry.Touch(id, sess) {
				return
			}
		}
	}
}
