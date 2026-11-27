package node

import (
	"errors"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/nodeapi"
	"github.com/thomas666-beast/heimisgard/internal/store"
)

func TestCheckTransport(t *testing.T) {
	cases := []struct {
		base    string
		allow   bool
		wantErr bool
	}{
		{"https://relay.example.org", false, false},
		{"http://127.0.0.1:8080", false, false},
		{"http://localhost:8080", false, false},
		{"http://[::1]:8080", false, false},
		{"http://relay.example.org", false, true},
		{"http://203.0.113.5:8080", false, true},
		{"http://relay.example.org", true, false},
	}
	for _, c := range cases {
		err := checkTransport(c.base, c.allow)
		if (err != nil) != c.wantErr {
			t.Errorf("checkTransport(%q, %v) = %v, wantErr %v", c.base, c.allow, err, c.wantErr)
		}
	}
}

func TestConfigRefusesInsecureRemoteRelay(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _ := identity.Generate()
	cfg := Config{Relays: []string{"http://relay.example.org"}, Identity: id, Store: st, Handler: nodeapi.New(st).Handler()}
	if _, err := cfg.connectURLs(); !errors.Is(err, ErrConfig) {
		t.Fatalf("want ErrConfig, got %v", err)
	}
	cfg.AllowInsecure = true
	if _, err := cfg.connectURLs(); err != nil {
		t.Fatalf("with AllowInsecure: %v", err)
	}
}
