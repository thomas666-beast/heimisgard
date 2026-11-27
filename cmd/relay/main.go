package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/admission"
	"github.com/thomas666-beast/heimisgard/internal/ban"
	"github.com/thomas666-beast/heimisgard/internal/conf"
	"github.com/thomas666-beast/heimisgard/internal/limit"
	"github.com/thomas666-beast/heimisgard/internal/registry"
	"github.com/thomas666-beast/heimisgard/internal/relay"
	"github.com/thomas666-beast/heimisgard/internal/version"
)

// envOn reports whether an environment variable is set to 1 or true.
func envOn(name string) bool {
	v := strings.ToLower(os.Getenv(name))
	return v == "1" || v == "true"
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "token" {
		tokenMain(os.Args[2:])
		return
	}

	cfgPath := flag.String("config", "", "config file (default: ./relay.conf, then /etc/heimisgard/relay.conf)")
	listen := flag.String("listen", "127.0.0.1:8080", "listen address")
	audience := flag.String("audience", "", "public host:port nodes dial (default: request Host)")
	maxNodes := flag.Int("max-nodes", 1000, "max online nodes (0 = unlimited)")
	rate := flag.Float64("rate", 20, "requests per second per client IP (0 = unlimited)")
	burst := flag.Int("burst", 100, "request burst per client IP")
	connects := flag.Float64("connects-per-minute", 30, "node connection attempts per minute per client IP (0 = unlimited)")
	streams := flag.Int("node-streams", 32, "max concurrent requests per node (0 = unlimited)")
	bandwidth := flag.Int64("node-bandwidth", 20, "per-node bandwidth cap in MiB/s (0 = unlimited)")
	banlist := flag.String("banlist", "", "file with banned node IDs, one per line")
	trustProxy := flag.Bool("trust-proxy", false, "use the last X-Forwarded-For entry as client IP (only behind your own reverse proxy)")
	appToken := flag.Bool("app-token", envOn("APP_TOKEN"), "private relay: only nodes with a valid admission token can join (also: APP_TOKEN=1)")
	admissionPub := flag.String("admission-pub", "admission.pub", "operator public key for admission tokens (used when app-token is on)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Full("heimisgard-relay"))
		return
	}

	path, err := conf.Find(*cfgPath, "relay.conf", "/etc/heimisgard/relay.conf")
	if err != nil {
		log.Fatal(err)
	}
	if path != "" {
		entries, err := conf.Load(path)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := conf.Apply(flag.CommandLine, entries, filepath.Dir(path), "banlist", "admission-pub"); err != nil {
			log.Fatalf("%s: %v", path, err)
		}
		log.Printf("config: %s", path)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reg := registry.New(registry.Config{TTL: 45 * time.Second, Max: *maxNodes})
	srv := &relay.Server{
		Registry:        reg,
		Audience:        *audience,
		Logf:            log.Printf,
		NodeStreams:     *streams,
		NodeBytesPerSec: *bandwidth << 20,
		TrustProxy:      *trustProxy,
	}
	if *rate > 0 {
		srv.RequestLimiter = limit.New(limit.Config{Rate: *rate, Burst: float64(*burst)})
	}
	if *connects > 0 {
		srv.ConnectLimiter = limit.New(limit.Config{Rate: *connects / 60, Burst: 10})
	}
	if *banlist != "" {
		srv.Ban = ban.New()
		if _, err := srv.Ban.Reload(*banlist); err != nil {
			log.Fatalf("banlist: %v", err)
		}
		log.Printf("banlist: %d ids", len(srv.Ban.IDs()))
		go srv.Ban.Watch(ctx, *banlist, 10*time.Second, func() {
			log.Printf("banlist reloaded: %d ids, evicted %d online nodes", len(srv.Ban.IDs()), srv.EvictBanned())
		}, log.Printf)
	}
	if *appToken {
		v, err := admission.LoadVerifier(*admissionPub)
		if err != nil {
			log.Fatalf("token mode is on but the admission key could not be loaded: %v", err)
		}
		srv.Admission = v
		log.Printf("token mode: only nodes with a valid admission token can join")
		if *banlist == "" {
			log.Printf("warning: no banlist set, so 'token revoke' cannot disconnect nodes before their token expires")
		}
	}
	go reg.Run(ctx, 5*time.Second)

	hs := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()

	log.Printf("%s listening on %s", version.Full("heimisgard-relay"), *listen)
	if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
