package node

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// checkTransport refuses plain http:// relays that are not on this machine.
// Other malformed URLs are reported later by tunnel.ConnectURL.
func checkTransport(base string, allowInsecure bool) error {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme != "http" || allowInsecure {
		return nil
	}
	host := u.Hostname()
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("relay %q uses plain http; use https, or pass -insecure-relay to allow it", base)
}
