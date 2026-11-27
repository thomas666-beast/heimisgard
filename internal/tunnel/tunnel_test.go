package tunnel

import "testing"

func TestConnectURL(t *testing.T) {
	ok := map[string]string{
		"http://127.0.0.1:8080":  "ws://127.0.0.1:8080/_connect",
		"https://relay.example/": "wss://relay.example/_connect",
		"ws://r:1/base/":         "ws://r:1/base/_connect",
		"http://r:1?x=1#frag":    "ws://r:1/_connect",
	}
	for in, want := range ok {
		got, err := ConnectURL(in)
		if err != nil || got != want {
			t.Errorf("ConnectURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"ftp://x", "127.0.0.1:8080", "", "http://"} {
		if _, err := ConnectURL(in); err == nil {
			t.Errorf("ConnectURL(%q): expected error", in)
		}
	}
}
