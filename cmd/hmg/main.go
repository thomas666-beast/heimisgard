// hmg: control tool for local Heimisgard relays and nodes.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

type instance struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"` // "relay" or "node"
	Dir     string   `json:"dir"`
	Port    int      `json:"port"`           // relay: listen port, node: admin port
	Host    string   `json:"host,omitempty"` // relay: IP it listens on
	Private bool     `json:"private,omitempty"`
	ID      string   `json:"id,omitempty"`
	Title   string   `json:"title,omitempty"`
	Relays  []string `json:"relays,omitempty"`
}

type registry struct {
	Instances []instance `json:"instances"`
}

type app struct {
	home string
	reg  registry
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	args := os.Args[1:]
	home := os.Getenv("HMG_HOME")
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".heimisgard")
		} else {
			home = ".heimisgard"
		}
	}
	if len(args) >= 2 && args[0] == "--home" {
		home, args = args[1], args[2:]
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage()
		return
	}
	a := &app{home: home}
	if err := a.load(); err != nil {
		fail(err)
	}
	var err error
	switch args[0] {
	case "relay":
		err = a.relayCmd(args[1:])
	case "node":
		err = a.nodeCmd(args[1:])
	case "token":
		err = a.tokenCmd(args[1:])
	case "status":
		err = a.statusAll()
	case "up":
		err = a.upAll()
	case "down":
		err = a.downAll()
	default:
		err = fmt.Errorf("unknown command %q (try: hmg help)", args[0])
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func usage() {
	fmt.Print(`hmg - manage your local Heimisgard relays and nodes

  hmg relay create <name> [--host IP] [--port N] [--private]
  hmg relay list
  hmg relay show <name>
  hmg relay remove <name> [-y]

  hmg node create <name> [--relay <relay-name|url>]... [--title T] [--description D] [--admin-port N] [--insecure]
  hmg node list
  hmg node show <name>
  hmg node id <name>
  hmg node insecure <node> on|off
  hmg node remove <name> [-y]

  hmg relay|node start|stop|restart <name>... | all
  hmg relay|node logs <name> [-n 40] [-f]
  hmg status | up | down

  hmg token issue <relay> <node> | --id <node-id> [--public URL] [--expires 30d]
  hmg token list <relay>
  hmg token revoke <relay> <node> | --id <node-id>
  hmg token add <node> <relay-name|url> <token>

Global: --home <dir> (or HMG_HOME), default ~/.heimisgard
`)
}

// ---------- registry ----------

func (a *app) regPath() string { return filepath.Join(a.home, "registry.json") }

func (a *app) load() error {
	b, err := os.ReadFile(a.regPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &a.reg); err != nil {
		return err
	}
	a.indexHosts()
	return nil
}

func (a *app) save() error {
	if err := os.MkdirAll(a.home, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(a.reg, "", "  ")
	if err != nil {
		return err
	}
	tmp := a.regPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.regPath())
}

func (a *app) find(kind, name string) int {
	for i, in := range a.reg.Instances {
		if in.Kind == kind && in.Name == name {
			return i
		}
	}
	return -1
}

func (a *app) of(kind string) []instance {
	var out []instance
	for _, in := range a.reg.Instances {
		if in.Kind == kind {
			out = append(out, in)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (a *app) portTaken(p int) bool {
	for _, in := range a.reg.Instances {
		if in.Port == p {
			return true
		}
	}
	return busy(p)
}

func (a *app) freePort(start int) int {
	for a.portTaken(start) {
		start++
	}
	return start
}

// ---------- addresses ----------

var hostOf = map[int]string{} // relay port -> IP it listens on

func (a *app) indexHosts() {
	for _, in := range a.reg.Instances {
		if in.Kind == "relay" && in.Host != "" {
			hostOf[in.Port] = in.Host
		}
	}
}

func dialHost(p int) string {
	h := hostOf[p]
	if h == "" || h == "0.0.0.0" || h == "::" {
		return "127.0.0.1"
	}
	return h
}

func busyAt(host string, p int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(p)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func busy(p int) bool { return busyAt(dialHost(p), p) }

func relayURL(port int) string {
	return "http://" + net.JoinHostPort(dialHost(port), strconv.Itoa(port))
}

// ---------- helpers ----------

// parse accepts flags before or after positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos, flags []string
	for i := 0; i < len(args); i++ {
		s := args[i]
		if s == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(s, "-") && len(s) > 1 {
			flags = append(flags, s)
			name := strings.TrimLeft(s, "-")
			if strings.Contains(name, "=") {
				continue
			}
			if f := fs.Lookup(name); f != nil {
				bf, ok := f.Value.(interface{ IsBoolFlag() bool })
				if !(ok && bf.IsBoolFlag()) && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		pos = append(pos, s)
	}
	return pos, fs.Parse(flags)
}

func oneName(pos []string, what string) (string, error) {
	if len(pos) != 1 {
		return "", fmt.Errorf("expected exactly one %s name", what)
	}
	return pos[0], nil
}

func binary(name string) (string, error) {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s not found next to hmg or in PATH (run: make build)", name)
	}
	return p, nil
}

func confirm(q string, yes bool) bool {
	if yes {
		return true
	}
	fmt.Printf("%s [y/N] ", q)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	l := strings.ToLower(strings.TrimSpace(line))
	return l == "y" || l == "yes"
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `'`) + `"` }

func printFile(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	fmt.Printf("\n%s:\n", path)
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		fmt.Println("  " + l)
	}
}

// ---------- relay ----------

func (a *app) relayCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: hmg relay create|list|show|remove|start|stop|restart|logs")
	}
	switch args[0] {
	case "create":
		return a.relayCreate(args[1:])
	case "list", "ls":
		return a.relayList()
	case "show":
		return a.show("relay", args[1:])
	case "remove", "rm":
		return a.remove("relay", args[1:])
	case "start", "stop", "restart", "logs":
		return a.control("relay", args[0], args[1:])
	}
	return fmt.Errorf("unknown relay command %q", args[0])
}

func (a *app) relayCreate(args []string) error {
	fs := flag.NewFlagSet("relay create", flag.ContinueOnError)
	port := fs.Int("port", 0, "listen port (default: first free from 8080)")
	host := fs.String("host", "127.0.0.1", "IP address to listen on (0.0.0.0 = all interfaces)")
	private := fs.Bool("private", false, "require admission tokens")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName(pos, "relay")
	if err != nil {
		return err
	}
	if !nameRe.MatchString(name) {
		return errors.New("name: use lowercase letters, digits and dashes (max 31)")
	}
	if a.find("relay", name) >= 0 {
		return fmt.Errorf("relay %q already exists", name)
	}
	ip := net.ParseIP(*host)
	if ip == nil {
		return errors.New("--host must be an IP address, for example 127.0.0.1, 192.168.1.20 or 0.0.0.0")
	}
	p := *port
	if p == 0 {
		p = a.freePort(8080)
	} else if a.portTaken(p) {
		return fmt.Errorf("port %d is already in use", p)
	}
	probe := *host
	if ip.IsUnspecified() {
		probe = "127.0.0.1"
	}
	if busyAt(probe, p) {
		return fmt.Errorf("%s:%d is already in use", *host, p)
	}
	dir := filepath.Join(a.home, "relays", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	conf := fmt.Sprintf("listen = %s\n", net.JoinHostPort(*host, strconv.Itoa(p)))
	if *private {
		bin, err := binary("heimisgard-relay")
		if err != nil {
			return err
		}
		out, err := exec.Command(bin, "token", "keygen", "-dir", filepath.Join(dir, "admin")).CombinedOutput()
		if err != nil {
			return fmt.Errorf("token keygen failed: %v\n%s", err, out)
		}
		conf += "APP_TOKEN = 1\nadmission-pub = admin/admission.pub\nbanlist = admin/bans.txt\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "relay.conf"), []byte(conf), 0o600); err != nil {
		return err
	}
	a.reg.Instances = append(a.reg.Instances, instance{
		Name: name, Kind: "relay", Dir: dir, Port: p, Private: *private, Host: *host,
	})
	hostOf[p] = *host
	if err := a.save(); err != nil {
		return err
	}
	mode := "open"
	if *private {
		mode = "private"
	}
	fmt.Printf("relay %q created (%s), listening on %s\n  address here: %s\n  folder: %s\n",
		name, mode, net.JoinHostPort(*host, strconv.Itoa(p)), relayURL(p), dir)
	if !ip.IsLoopback() {
		fmt.Println("  note: the relay speaks plain HTTP. Put HTTPS in front of it (for example Caddy) before nodes on other networks connect, and open the port in your firewall.")
	}
	return nil
}

func (a *app) relayList() error {
	rs := a.of("relay")
	if len(rs) == 0 {
		fmt.Println("no relays yet. Create one: hmg relay create main")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tMODE\tADDRESS\tIP\tPORT\tSTATUS")
	for _, r := range rs {
		mode := "open"
		if r.Private {
			mode = "private"
		}
		host := r.Host
		if host == "" {
			host = "127.0.0.1"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n", r.Name, mode, relayURL(r.Port), host, r.Port, status(r))
	}
	return w.Flush()
}

// ---------- node ----------

func (a *app) nodeCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: hmg node create|list|show|id|insecure|remove|start|stop|restart|logs")
	}
	switch args[0] {
	case "create":
		return a.nodeCreate(args[1:])
	case "list", "ls":
		return a.nodeList()
	case "show":
		return a.show("node", args[1:])
	case "id":
		name, err := oneName(args[1:], "node")
		if err != nil {
			return err
		}
		i := a.find("node", name)
		if i < 0 {
			return fmt.Errorf("no node named %q", name)
		}
		fmt.Println(a.reg.Instances[i].ID)
		return nil
	case "insecure":
		return a.nodeInsecure(args[1:])
	case "remove", "rm":
		return a.remove("node", args[1:])
	case "start", "stop", "restart", "logs":
		return a.control("node", args[0], args[1:])
	}
	return fmt.Errorf("unknown node command %q", args[0])
}

func (a *app) nodeCreate(args []string) error {
	fs := flag.NewFlagSet("node create", flag.ContinueOnError)
	var relays stringList
	fs.Var(&relays, "relay", "relay name or full URL (repeatable)")
	title := fs.String("title", "", "display name (default: the node name)")
	desc := fs.String("description", "", "short description")
	admin := fs.Int("admin-port", 0, "admin port (default: first free from 9090)")
	insecure := fs.Bool("insecure", false, "allow plain http to relays on other machines (testing only)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName(pos, "node")
	if err != nil {
		return err
	}
	if !nameRe.MatchString(name) {
		return errors.New("name: use lowercase letters, digits and dashes (max 31)")
	}
	if a.find("node", name) >= 0 {
		return fmt.Errorf("node %q already exists", name)
	}
	var urls []string
	for _, r := range relays {
		if strings.Contains(r, "://") {
			urls = append(urls, r)
			continue
		}
		i := a.find("relay", r)
		if i < 0 {
			return fmt.Errorf("no relay named %q (use a name from 'hmg relay list' or a full URL such as https://relay.example.org)", r)
		}
		urls = append(urls, relayURL(a.reg.Instances[i].Port))
	}
	if len(urls) == 0 {
		if rs := a.of("relay"); len(rs) == 1 {
			urls = append(urls, relayURL(rs[0].Port))
			fmt.Printf("using the only relay: %s\n", rs[0].Name)
		} else {
			fmt.Println("warning: no relay configured; pass --relay <name or URL>")
		}
	}
	needInsecure := false
	for _, u := range urls {
		if plainRemote(u) {
			needInsecure = true
		}
	}
	if needInsecure && !*insecure {
		return errors.New("a relay uses plain http on another machine, which nodes refuse. Use https, or add --insecure for testing on a trusted network")
	}
	p := *admin
	if p == 0 {
		p = a.freePort(9090)
	} else if a.portTaken(p) {
		return fmt.Errorf("port %d is already in use", p)
	}
	t := *title
	if t == "" {
		t = name
	}
	dir := filepath.Join(a.home, "nodes", name)
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o700); err != nil {
		return err
	}
	var sb strings.Builder
	sb.WriteString("data = data\n")
	for _, u := range urls {
		sb.WriteString("relay = " + u + "\n")
	}
	if needInsecure {
		sb.WriteString("insecure-relay = true\n")
	}
	sb.WriteString("name = " + quote(t) + "\n")
	if *desc != "" {
		sb.WriteString("description = " + quote(*desc) + "\n")
	}
	fmt.Fprintf(&sb, "admin = 127.0.0.1:%d\n", p)
	if err := os.WriteFile(filepath.Join(dir, "node.conf"), []byte(sb.String()), 0o600); err != nil {
		return err
	}
	bin, err := binary("heimisgard-node")
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "-print-id")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("could not read the node ID: %v", err)
	}
	id := strings.TrimSpace(string(out))
	a.reg.Instances = append(a.reg.Instances, instance{
		Name: name, Kind: "node", Dir: dir, Port: p, ID: id, Title: t, Relays: urls,
	})
	if err := a.save(); err != nil {
		return err
	}
	fmt.Printf("node %q created\n  id:     %s\n  admin:  127.0.0.1:%d\n  folder: %s\n", name, id, p, dir)
	return nil
}

func (a *app) nodeList() error {
	ns := a.of("node")
	if len(ns) == 0 {
		fmt.Println("no nodes yet. Create one: hmg node create odin --relay main")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tTITLE\tID\tADMIN\tRELAYS\tSTATUS")
	for _, n := range ns {
		id := n.ID
		if len(id) > 16 {
			id = id[:16] + "…"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t127.0.0.1:%d\t%s\t%s\n",
			n.Name, n.Title, id, n.Port, strings.Join(n.Relays, ","), status(n))
	}
	return w.Flush()
}

// ---------- shared: show / remove ----------

func (a *app) show(kind string, args []string) error {
	name, err := oneName(args, kind)
	if err != nil {
		return err
	}
	i := a.find(kind, name)
	if i < 0 {
		return fmt.Errorf("no %s named %q", kind, name)
	}
	in := a.reg.Instances[i]
	fmt.Printf("name:    %s\nkind:    %s\nfolder:  %s\nstatus:  %s\n", in.Name, in.Kind, in.Dir, status(in))
	if kind == "relay" {
		mode := "open"
		if in.Private {
			mode = "private (admission tokens required)"
		}
		host := in.Host
		if host == "" {
			host = "127.0.0.1"
		}
		fmt.Printf("mode:    %s\naddress: %s\nlistens: %s\n", mode, relayURL(in.Port), net.JoinHostPort(host, strconv.Itoa(in.Port)))
		printFile(filepath.Join(in.Dir, "relay.conf"))
		return nil
	}
	fmt.Printf("title:   %s\nid:      %s\nadmin:   127.0.0.1:%d\nrelays:  %s\n", in.Title, in.ID, in.Port, strings.Join(in.Relays, ", "))
	printFile(filepath.Join(in.Dir, "node.conf"))
	return nil
}

func (a *app) remove(kind string, args []string) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	yes := fs.Bool("y", false, "do not ask")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	name, err := oneName(pos, kind)
	if err != nil {
		return err
	}
	i := a.find(kind, name)
	if i < 0 {
		return fmt.Errorf("no %s named %q", kind, name)
	}
	in := a.reg.Instances[i]
	if isRunning(in) || busy(in.Port) {
		return fmt.Errorf("%s %q is running; stop it first", kind, name)
	}
	warn := "This deletes its folder and config."
	if kind == "node" {
		warn = "This deletes the node's folder, files and identity key; its ID can never be recovered."
	} else if in.Private {
		warn = "This deletes its folder, including the signing keys; every token it issued becomes useless."
	}
	if !confirm(fmt.Sprintf("Remove %s %q? %s", kind, name, warn), *yes) {
		fmt.Println("cancelled")
		return nil
	}
	if err := os.RemoveAll(in.Dir); err != nil {
		return err
	}
	a.reg.Instances = append(a.reg.Instances[:i], a.reg.Instances[i+1:]...)
	if err := a.save(); err != nil {
		return err
	}
	fmt.Printf("%s %q removed\n", kind, name)
	return nil
}
