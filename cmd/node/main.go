package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/conf"
	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/node"
	"github.com/thomas666-beast/heimisgard/internal/nodeapi"
	"github.com/thomas666-beast/heimisgard/internal/store"
	"github.com/thomas666-beast/heimisgard/internal/version"
)

type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

type options struct {
	configPath    string
	configUsed    string
	dataDir       string
	relays        []string
	cmdSet        map[string]bool // flags given on the command line
	cfgSet        map[string]bool // options that came from the config file
	name, desc    string
	demo          bool
	adminAddr     string
	maxUploadMiB  int64
	insecureRelay bool
	tokensPath    string
	printID       bool
}

func main() {
	var relays stringList
	var showVersion bool
	o := options{cmdSet: map[string]bool{}, cfgSet: map[string]bool{}}
	flag.StringVar(&o.configPath, "config", "", "config file (default: ./node.conf, then /etc/heimisgard/node.conf)")
	flag.StringVar(&o.dataDir, "data", "heimisgard-data", "data directory")
	flag.Var(&relays, "relay", "relay base URL (repeatable; default http://127.0.0.1:8080)")
	flag.StringVar(&o.name, "name", "", "set the node name")
	flag.StringVar(&o.desc, "description", "", "set the node description")
	flag.BoolVar(&o.demo, "demo", false, "create a demo post if the node has no posts")
	flag.StringVar(&o.adminAddr, "admin", "127.0.0.1:9090", `loopback address for the admin API ("" disables it)`)
	flag.Int64Var(&o.maxUploadMiB, "max-upload", 2048, "maximum upload size in MiB")
	flag.BoolVar(&o.insecureRelay, "insecure-relay", false, "allow plain http relays that are not on this machine")
	flag.StringVar(&o.tokensPath, "tokens", "", "file with '<relay-url> <token>' lines for private relays (default: <data>/relay-tokens)")
	flag.BoolVar(&o.printID, "print-id", false, "print this node's ID and exit (creates the key on first use)")
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.Parse()

	if showVersion {
		fmt.Println(version.Full("heimisgard-node"))
		return
	}
	flag.Visit(func(f *flag.Flag) { o.cmdSet[f.Name] = true })

	path, err := conf.Find(o.configPath, "node.conf", "/etc/heimisgard/node.conf")
	if err != nil {
		log.Fatal(err)
	}
	if path != "" {
		entries, err := conf.Load(path)
		if err != nil {
			log.Fatal(err)
		}
		applied, err := conf.Apply(flag.CommandLine, entries, filepath.Dir(path), "data", "tokens")
		if err != nil {
			log.Fatalf("%s: %v", path, err)
		}
		for _, n := range applied {
			o.cfgSet[n] = true
		}
		o.configUsed = path
	}

	if len(relays) == 0 {
		relays = stringList{"http://127.0.0.1:8080"}
	}
	o.relays = relays

	if err := run(o); err != nil {
		log.Fatal(err)
	}
}

func checkLoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("-admin: %w", err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("-admin must be a loopback address (got %q)", addr)
	}
	return nil
}

func run(o options) error {
	st, err := store.Open(o.dataDir)
	if err != nil {
		return err
	}
	defer st.Close()

	id, err := identity.LoadOrCreate(filepath.Join(o.dataDir, "node.key"))
	if err != nil {
		return err
	}
	if o.printID {
		fmt.Println(id.ID())
		return nil
	}
	if o.configUsed != "" {
		fmt.Printf("config %s\n", o.configUsed)
	}

	tokensPath := o.tokensPath
	if tokensPath == "" {
		tokensPath = filepath.Join(o.dataDir, "relay-tokens")
	}
	relayTokens, err := node.LoadTokens(tokensPath)
	if err != nil {
		return fmt.Errorf("tokens file %s: %w", tokensPath, err)
	}

	// Command-line -name/-description always apply. From a config file they only
	// seed the profile the first time, so restarts never overwrite admin UI edits.
	marker := filepath.Join(o.dataDir, "profile.seeded")
	_, statErr := os.Stat(marker)
	firstRun := errors.Is(statErr, os.ErrNotExist)
	useName := o.cmdSet["name"] || (firstRun && o.cfgSet["name"])
	useDesc := o.cmdSet["description"] || (firstRun && o.cfgSet["description"])
	if useName || useDesc {
		p, err := st.GetProfile()
		if err != nil {
			return err
		}
		n, d := p.Name, p.Description
		if useName {
			n = o.name
		}
		if useDesc {
			d = o.desc
		}
		if err := st.SetProfile(n, d, p.AvatarHash); err != nil {
			return err
		}
	}
	if firstRun && (o.cfgSet["name"] || o.cfgSet["description"]) {
		if err := os.WriteFile(marker, []byte("profile seeded from the config file\n"), 0o600); err != nil {
			return err
		}
	}
	if o.demo {
		if posts, err := st.ListPosts(1, 0); err == nil && len(posts) == 0 {
			if _, err := st.CreatePost("Welcome to Heimisgard", "This is a demo post."); err != nil {
				return err
			}
		}
	}

	p, _ := st.GetProfile()
	fmt.Printf("node %q\nid   %s\n", p.Name, id.ID())
	for _, r := range o.relays {
		fmt.Printf("url  %s/%s/\n", strings.TrimRight(r, "/"), id.ID())
	}
	if len(relayTokens) > 0 {
		fmt.Printf("tokens for %d relay(s) loaded from %s\n", len(relayTokens), tokensPath)
	}

	api := nodeapi.New(st)
	sig := node.NewSignal()
	api.OnProfileChange = sig.Trigger

	if o.adminAddr != "" {
		if err := checkLoopbackAddr(o.adminAddr); err != nil {
			return err
		}
		tokenPath := filepath.Join(o.dataDir, "admin.token")
		token, err := nodeapi.LoadOrCreateToken(tokenPath)
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp", o.adminAddr)
		if err != nil {
			return fmt.Errorf("admin listener: %w", err)
		}
		adm := &http.Server{
			Handler:           api.Admin(token, o.maxUploadMiB<<20),
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			if err := adm.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("admin server: %v", err)
			}
		}()
		defer adm.Close()
		fmt.Printf("admin http://%s/#token=%s\n", ln.Addr(), token)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return node.Run(ctx, node.Config{
		Relays:        o.relays,
		Identity:      id,
		Store:         st,
		Handler:       api.Handler(),
		Logf:          log.Printf,
		Refresh:       sig,
		RelayTokens:   relayTokens,
		AllowInsecure: o.insecureRelay,
	})
}
