package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/proto"
)

var ErrRejected = errors.New("relay rejected handshake")

func YamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 10 * time.Second
	cfg.LogOutput = io.Discard
	return cfg
}

// Dial connects to a public relay: no admission token.
func Dial(ctx context.Context, relayURL string, id *identity.Identity, name, description string) (*yamux.Session, error) {
	return DialWithToken(ctx, relayURL, id, name, description, "")
}

// DialWithToken connects to a relay, completes the signed handshake and
// returns the yamux session. Serve it with http.Serve(session, handler).
// admission is an optional token for private relays; pass "" for public ones.
func DialWithToken(ctx context.Context, relayURL string, id *identity.Identity, name, description, admission string) (*yamux.Session, error) {
	u, err := url.Parse(relayURL)
	if err != nil {
		return nil, fmt.Errorf("parse relay url: %w", err)
	}
	switch u.Scheme {
	case "ws", "wss", "http", "https":
	default:
		return nil, fmt.Errorf("unsupported relay scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("relay url has no host")
	}

	c, _, err := websocket.Dial(ctx, relayURL, nil)
	if err != nil {
		return nil, fmt.Errorf("dial relay: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = c.CloseNow()
		}
	}()
	c.SetReadLimit(proto.MaxMessageSize)

	_, data, err := c.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("read challenge: %w", err)
	}
	ch, err := proto.DecodeChallenge(data)
	if err != nil {
		return nil, fmt.Errorf("bad challenge: %w", err)
	}

	hello, err := proto.NewHello(id, u.Host, ch, name, description)
	if err != nil {
		return nil, err
	}
	hello.Admission = admission
	raw, err := proto.Encode(hello)
	if err != nil {
		return nil, err
	}
	if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
		return nil, fmt.Errorf("send hello: %w", err)
	}

	_, data, err = c.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("read welcome: %w", err)
	}
	switch proto.PeekType(data) {
	case proto.TypeWelcome:
		w, err := proto.DecodeWelcome(data)
		if err != nil {
			return nil, err
		}
		if w.ID != id.ID() {
			return nil, errors.New("relay returned a different node id")
		}
	case proto.TypeError:
		e, err := proto.DecodeErrorMsg(data)
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s: %s", ErrRejected, e.Code, e.Message)
	default:
		return nil, errors.New("unexpected message from relay")
	}

	nc := websocket.NetConn(context.Background(), c, websocket.MessageBinary)
	ys, err := yamux.Server(nc, YamuxConfig())
	if err != nil {
		return nil, fmt.Errorf("yamux: %w", err)
	}
	ok = true
	return ys, nil
}

const ConnectPath = "/_connect"

// ConnectURL turns a relay base URL into its WebSocket connect URL.
func ConnectURL(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parse relay url: %w", err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported relay scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("relay url has no host")
	}
	u.Path = strings.TrimRight(u.Path, "/") + ConnectPath
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}
