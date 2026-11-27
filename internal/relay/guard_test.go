package relay

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct {
		remote, xff string
		trust       bool
		want        string
	}{
		{"1.2.3.4:5555", "", false, "1.2.3.4"},
		{"1.2.3.4:5555", "9.9.9.9", false, "1.2.3.4"},
		{"1.2.3.4:5555", "9.9.9.9, 5.6.7.8", true, "5.6.7.8"},
		{"1.2.3.4:5555", "garbage", true, "1.2.3.4"},
		{"1.2.3.4:5555", "", true, "1.2.3.4"},
		{"[2001:db8::1]:80", "", false, "2001:db8::1"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = c.remote
		if c.xff != "" {
			req.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := clientIP(req, c.trust); got != c.want {
			t.Errorf("clientIP(%q, xff=%q, trust=%v) = %q, want %q", c.remote, c.xff, c.trust, got, c.want)
		}
	}
}

func TestIPKey(t *testing.T) {
	if ipKey("2001:db8:0:1::1") != ipKey("2001:db8:0:1::ffff") {
		t.Fatal("addresses in one /64 must share a key")
	}
	if ipKey("2001:db8:0:1::1") == ipKey("2001:db8:0:2::1") {
		t.Fatal("different /64 subnets must not share a key")
	}
	if ipKey("1.2.3.4") == ipKey("1.2.3.5") || ipKey("1.2.3.4") != "1.2.3.4" {
		t.Fatal("IPv4 addresses must be keyed individually")
	}
	if ipKey("not-an-ip") != "not-an-ip" {
		t.Fatal("unparseable input should pass through")
	}
}
