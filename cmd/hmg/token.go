package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (a *app) tokenCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: hmg token issue|list|revoke|add")
	}
	switch args[0] {
	case "issue":
		return a.tokenIssue(args[1:])
	case "list", "ls":
		return a.tokenList(args[1:])
	case "revoke":
		return a.tokenRevoke(args[1:])
	case "add":
		return a.tokenAdd(args[1:])
	}
	return fmt.Errorf("unknown token command %q", args[0])
}

func tokensPath(in instance) string { return filepath.Join(in.Dir, "data", "relay-tokens") }

func (a *app) vipRelay(name string) (instance, error) {
	i := a.find("relay", name)
	if i < 0 {
		return instance{}, fmt.Errorf("no relay named %q", name)
	}
	r := a.reg.Instances[i]
	if !r.Private {
		return instance{}, fmt.Errorf("relay %q is open: nodes need no token. Create a VIP relay with: hmg relay create <name> --private", name)
	}
	return r, nil
}

// resolveNode returns (local node name or "", node ID).
func (a *app) resolveNode(rest []string, id string) (string, string, error) {
	switch {
	case len(rest) > 1:
		return "", "", errors.New("too many arguments")
	case len(rest) == 1 && id != "":
		return "", "", errors.New("give either a local node name or --id, not both")
	case len(rest) == 1:
		i := a.find("node", rest[0])
		if i < 0 {
			return "", "", fmt.Errorf("no local node named %q (for a node on another machine use --id <node-id>)", rest[0])
		}
		return rest[0], a.reg.Instances[i].ID, nil
	case id != "":
		if strings.ContainsAny(id, " \t[]()") {
			return "", "", errors.New("--id must be the plain node ID")
		}
		return "", id, nil
	}
	return "", "", errors.New("give a local node name, or --id <node-id> for a node on another machine")
}

func plainCheck(what, s string) error {
	if s == "" || strings.ContainsAny(s, " \t[]()") {
		return fmt.Errorf("%s must be plain text, without spaces, brackets or Markdown link formatting", what)
	}
	return nil
}

func upsertToken(path, relURL, token string) error {
	var lines []string
	if b, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			if strings.TrimSpace(l) == "" {
				continue
			}
			if f := strings.Fields(l); len(f) > 0 && f[0] == relURL {
				continue // replaced by the new line
			}
			lines = append(lines, l)
		}
	}
	lines = append(lines, relURL+" "+token)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func (a *app) restartIfRunning(in instance) {
	if isRunning(in) {
		if err := a.stop(in); err == nil {
			if err := a.start(in); err != nil {
				fmt.Fprintf(os.Stderr, "restart failed: %v\n", err)
			}
		}
	} else {
		fmt.Printf("  node %q is not running; start it with: hmg node start %s\n", in.Name, in.Name)
	}
}

func (a *app) tokenIssue(args []string) error {
	fs := flag.NewFlagSet("token issue", flag.ContinueOnError)
	expires := fs.String("expires", "30d", "token lifetime")
	id := fs.String("id", "", "node ID of a node on another machine")
	public := fs.String("public", "", "public relay URL, e.g. https://relay.example.org")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: hmg token issue <relay> <node> | --id <node-id> [--public URL] [--expires 30d]")
	}
	r, err := a.vipRelay(pos[0])
	if err != nil {
		return err
	}
	nodeName, nodeID, err := a.resolveNode(pos[1:], *id)
	if err != nil {
		return err
	}
	relURL := relayURL(r.Port)
	pu, _ := url.Parse(relURL)
	audience := pu.Host
	if *public != "" {
		u, err := url.Parse(*public)
		if err != nil || u.Host == "" || !strings.Contains(*public, "://") {
			return errors.New("--public must be a full URL such as https://relay.example.org")
		}
		audience, relURL = u.Host, strings.TrimRight(*public, "/")
	}
	bin, err := binary("heimisgard-relay")
	if err != nil {
		return err
	}
	out, err := exec.Command(bin, "token", "issue",
		"-dir", filepath.Join(r.Dir, "admin"), "-audience", audience,
		"-node", nodeID, "-expires", *expires).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("token issue failed: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return err
	}
	token := strings.TrimSpace(string(out))

	if nodeName != "" { // node lives here: deliver the token directly
		in := a.reg.Instances[a.find("node", nodeName)]
		if err := upsertToken(tokensPath(in), relURL, token); err != nil {
			return err
		}
		fmt.Printf("token issued for node %q on relay %q (expires in %s)\n  saved to %s\n", nodeName, r.Name, *expires, tokensPath(in))
		a.restartIfRunning(in)
		return nil
	}
	fmt.Printf("token issued for node %s on relay %q (expires in %s)\n\n", nodeID, r.Name, *expires)
	fmt.Printf("Send this to the node owner privately (it is a secret):\n\n  %s %s\n\n", relURL, token)
	fmt.Printf("The owner adds it with:\n  hmg token add <their-node> %s %s\nor by appending the line above to <node folder>/data/relay-tokens and restarting the node.\n", relURL, token)
	return nil
}

func (a *app) tokenAdd(args []string) error {
	if len(args) != 3 {
		return errors.New("usage: hmg token add <node> <relay-name|relay-url> <token>")
	}
	ni := a.find("node", args[0])
	if ni < 0 {
		return fmt.Errorf("no local node named %q", args[0])
	}
	relURL := args[1]
	if ri := a.find("relay", relURL); ri >= 0 {
		relURL = relayURL(a.reg.Instances[ri].Port)
	} else if !strings.Contains(relURL, "://") {
		return fmt.Errorf("%q is neither a local relay name nor a full URL", relURL)
	}
	if err := plainCheck("relay URL", relURL); err != nil {
		return err
	}
	if err := plainCheck("token", args[2]); err != nil {
		return err
	}
	in := a.reg.Instances[ni]
	if err := upsertToken(tokensPath(in), strings.TrimRight(relURL, "/"), args[2]); err != nil {
		return err
	}
	fmt.Printf("token saved for node %q (%s)\n", in.Name, relURL)
	a.restartIfRunning(in)
	return nil
}

func (a *app) tokenList(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: hmg token list <relay>")
	}
	r, err := a.vipRelay(args[0])
	if err != nil {
		return err
	}
	bin, err := binary("heimisgard-relay")
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "token", "list", "-dir", filepath.Join(r.Dir, "admin"))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func (a *app) tokenRevoke(args []string) error {
	fs := flag.NewFlagSet("token revoke", flag.ContinueOnError)
	id := fs.String("id", "", "node ID of a node on another machine")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: hmg token revoke <relay> <node> | --id <node-id>")
	}
	r, err := a.vipRelay(pos[0])
	if err != nil {
		return err
	}
	_, nodeID, err := a.resolveNode(pos[1:], *id)
	if err != nil {
		return err
	}
	bin, err := binary("heimisgard-relay")
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "token", "revoke", "-dir", filepath.Join(r.Dir, "admin"), "-node", nodeID)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	fmt.Println("revoked. A running relay applies this within about 10 seconds.")
	return nil
}
