package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/admission"
	"github.com/thomas666-beast/heimisgard/internal/identity"
)

const tokenUsage = `usage (every command accepts -dir <folder> that holds admission.key, admission.pub, tokens.jsonl, bans.txt):
  heimisgard-relay token keygen -dir relay-admin
  heimisgard-relay token issue  -dir relay-admin -audience relay.example.org -node <node-id> [-expires 365d]
  heimisgard-relay token list   -dir relay-admin [-node <node-id>] [-active]
  heimisgard-relay token check  -dir relay-admin (-token <token> | -node <node-id>)
  heimisgard-relay token revoke -dir relay-admin -node <node-id>      (alias: remove)
  heimisgard-relay token verify -dir relay-admin -audience relay.example.org -node <node-id> -token <token>

Single-file flags (-key, -pub, -ledger, -banlist, and -out for keygen) override -dir.`

func runToken(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(tokenUsage)
	}
	switch args[0] {
	case "keygen":
		return tokenKeygen(args[1:], stderr)
	case "issue":
		return tokenIssue(args[1:], stdout, stderr)
	case "list":
		return tokenList(args[1:], stdout, stderr)
	case "check":
		return tokenCheck(args[1:], stdout, stderr)
	case "revoke", "remove":
		return tokenRevoke(args[1:], stdout, stderr)
	case "verify":
		return tokenVerify(args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown token command %q\n%s", args[0], tokenUsage)
	}
}

// pick returns the explicit path, else <dir>/<name>, else <name> in the current folder.
func pick(explicit, dir, name string) string {
	if explicit != "" {
		return explicit
	}
	if dir != "" {
		return filepath.Join(dir, name)
	}
	return name
}

func parseExpiry(s string) (time.Duration, error) {
	if num, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(num)
		if err != nil || n < 1 || n > 3650 {
			return 0, fmt.Errorf("bad expiry %q (use 1d to 3650d, or a duration like 720h)", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("bad expiry %q (use 90d or 720h)", s)
	}
	return d, nil
}

func short(fp string) string {
	if len(fp) > 16 {
		return fp[:16]
	}
	return fp
}

func day(t time.Time) string { return t.UTC().Format("2006-01-02") }

func tokenKeygen(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("token keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "admin folder: writes admission.key and admission.pub (created if missing)")
	out := fs.String("out", "", "alternative: path prefix, writes <out>.key and <out>.pub")
	if err := fs.Parse(args); err != nil {
		return err
	}
	keyPath, pubPath := "admission.key", "admission.pub"
	switch {
	case *dir != "":
		if err := os.MkdirAll(*dir, 0o700); err != nil {
			return err
		}
		keyPath, pubPath = filepath.Join(*dir, "admission.key"), filepath.Join(*dir, "admission.pub")
	case *out != "":
		keyPath, pubPath = *out+".key", *out+".pub"
	}
	s, err := admission.GenerateKey()
	if err != nil {
		return err
	}
	if err := admission.SaveSigner(keyPath, s); err != nil {
		return err
	}
	if err := admission.SaveVerifier(pubPath, s.Verifier()); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "wrote %s (secret, keep it offline) and %s (give this one to the relay)\n", keyPath, pubPath)
	return nil
}

func tokenIssue(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("token issue", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "admin folder holding admission.key and tokens.jsonl")
	keyFlag := fs.String("key", "", "operator secret key file (default: <dir>/admission.key)")
	audience := fs.String("audience", "", "relay address exactly as nodes dial it, e.g. relay.example.org")
	node := fs.String("node", "", "node ID the token is for (52 characters)")
	expires := fs.String("expires", "365d", "validity, e.g. 90d, 365d or 720h")
	ledger := fs.String("ledger", "", "ledger file (default: <dir>/tokens.jsonl)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *audience == "" || *node == "" {
		return errors.New("-audience and -node are required")
	}
	d, err := parseExpiry(*expires)
	if err != nil {
		return err
	}
	keyPath := pick(*keyFlag, *dir, "admission.key")
	s, err := admission.LoadSigner(keyPath)
	if err != nil {
		return err
	}
	until := time.Unix(time.Now().Add(d).Unix(), 0).UTC()
	tok, err := s.Issue(*audience, *node, until)
	if err != nil {
		return err
	}
	path := *ledger
	if path == "" {
		if *dir != "" {
			path = filepath.Join(*dir, "tokens.jsonl")
		} else {
			path = filepath.Join(filepath.Dir(keyPath), "tokens.jsonl")
		}
	}
	err = admission.AppendIssued(path, admission.Entry{
		Node: *node, Audience: *audience, IssuedAt: time.Now().UTC(),
		ExpiresAt: until, Fingerprint: admission.Fingerprint(tok),
	})
	if err != nil {
		return fmt.Errorf("could not record the token in the ledger (not issued): %w", err)
	}
	fmt.Fprintln(stdout, tok)
	fmt.Fprintf(stderr, "token for node %s on %s, valid until %s (recorded in %s)\n",
		*node, *audience, until.Format(time.RFC3339), path)
	return nil
}

func tokenList(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("token list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "admin folder holding tokens.jsonl")
	ledger := fs.String("ledger", "", "ledger file (default: <dir>/tokens.jsonl)")
	node := fs.String("node", "", "only this node ID")
	onlyActive := fs.Bool("active", false, "only active tokens")
	if err := fs.Parse(args); err != nil {
		return err
	}
	recs, err := admission.ReadLedger(pick(*ledger, *dir, "tokens.jsonl"), time.Now())
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(tw, "STATUS\tNODE\tAUDIENCE\tEXPIRES\tFINGERPRINT")
	rows := 0
	for _, r := range recs {
		if (*node != "" && r.Node != *node) || (*onlyActive && r.Status != admission.StatusActive) {
			continue
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Status, r.Node, r.Audience, day(r.ExpiresAt), short(r.Fingerprint))
		rows++
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if rows == 0 {
		fmt.Fprintln(stderr, "no matching tokens in the ledger")
	}
	return nil
}

func tokenCheck(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("token check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "admin folder holding tokens.jsonl")
	ledger := fs.String("ledger", "", "ledger file (default: <dir>/tokens.jsonl)")
	token := fs.String("token", "", "token text to look up")
	node := fs.String("node", "", "node ID to look up")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*token == "") == (*node == "") {
		return errors.New("give exactly one of -token or -node")
	}
	recs, err := admission.ReadLedger(pick(*ledger, *dir, "tokens.jsonl"), time.Now())
	if err != nil {
		return err
	}
	fp := ""
	if *token != "" {
		fp = admission.Fingerprint(*token)
	}
	active, found := false, false
	for _, r := range recs {
		if (fp != "" && r.Fingerprint != fp) || (fp == "" && r.Node != *node) {
			continue
		}
		found = true
		fmt.Fprintf(stdout, "%s  node=%s  audience=%s  issued=%s  expires=%s  fingerprint=%s\n",
			r.Status, r.Node, r.Audience, day(r.IssuedAt), day(r.ExpiresAt), short(r.Fingerprint))
		if r.Status == admission.StatusActive {
			active = true
		}
	}
	if !found {
		return errors.New("not found in the ledger")
	}
	if !active {
		return errors.New("no active token")
	}
	return nil
}

func tokenRevoke(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("token revoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "admin folder holding tokens.jsonl and bans.txt")
	ledger := fs.String("ledger", "", "ledger file (default: <dir>/tokens.jsonl)")
	node := fs.String("node", "", "node ID to remove")
	banlist := fs.String("banlist", "", "relay ban list file (default: <dir>/bans.txt); the relay disconnects the node within seconds")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !identity.ValidID(*node) {
		return errors.New("-node must be a valid node ID")
	}
	now := time.Now().UTC()
	if err := admission.AppendRevoked(pick(*ledger, *dir, "tokens.jsonl"), *node, now); err != nil {
		return err
	}
	banPath := *banlist
	if banPath == "" && *dir != "" {
		banPath = filepath.Join(*dir, "bans.txt")
	}
	if banPath == "" {
		fmt.Fprintln(stderr, "warning: no ban list given; the relay keeps accepting this node until its token expires")
	} else {
		f, err := os.OpenFile(banPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(f, "\n%s # token revoked %s\n", *node, day(now)); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "revoked node %s\n", *node)
	return nil
}

func tokenVerify(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("token verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "admin folder holding admission.pub")
	pubPath := fs.String("pub", "", "operator public key file (default: <dir>/admission.pub)")
	audience := fs.String("audience", "", "relay address")
	node := fs.String("node", "", "node ID")
	token := fs.String("token", "", "token to check")
	if err := fs.Parse(args); err != nil {
		return err
	}
	v, err := admission.LoadVerifier(pick(*pubPath, *dir, "admission.pub"))
	if err != nil {
		return err
	}
	if err := v.Verify(*token, *audience, *node, time.Now()); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "valid")
	return nil
}

func tokenMain(args []string) {
	if err := runToken(args, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
