package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// plainRemote reports whether a relay URL is plain http to another machine.
func plainRemote(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return false
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return false
	}
	return true
}

// nodeInsecure turns "allow plain http to remote relays" on or off for a node.
func (a *app) nodeInsecure(args []string) error {
	if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
		return errors.New("usage: hmg node insecure <node> on|off")
	}
	i := a.find("node", args[0])
	if i < 0 {
		return fmt.Errorf("no node named %q", args[0])
	}
	in := a.reg.Instances[i]
	path := filepath.Join(in.Dir, "node.conf")
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if strings.TrimSpace(strings.SplitN(l, "=", 2)[0]) == "insecure-relay" {
			continue
		}
		lines = append(lines, l)
	}
	if args[1] == "on" {
		lines = append(lines, "insecure-relay = true")
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	if args[1] == "on" {
		fmt.Printf("node %q may now use plain http relays on other machines (testing only)\n", in.Name)
	} else {
		fmt.Printf("node %q now requires https for relays on other machines\n", in.Name)
	}
	a.restartIfRunning(in)
	return nil
}
