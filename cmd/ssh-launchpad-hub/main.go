package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/hub"
)

func main() {
	privateAddr := flag.String("private-listen", "127.0.0.1:18765", "private management HTTP listener (behind Tailnet HTTPS)")
	publicAddr := flag.String("public-listen", "127.0.0.1:18766", "ticket relay HTTP listener (behind the public HTTPS /t/* proxy)")
	data := flag.String("data", "/var/lib/ssh-launchpad-hub", "private data directory")
	legacy := flag.String("legacy-data", "", "optional read-only Remote Onboarder log directory")
	trustedProxy := flag.Bool("trust-loopback-proxy", false, "trust the X-SSHL-Client-IP header set by a local proxy")
	container := flag.Bool("allow-container-bind", false, "allow non-loopback binds inside a container; publish only to host loopback")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected positional arguments")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *privateAddr, *publicAddr, *container, hub.Config{DataDir: *data, LegacyDir: *legacy, TrustLoopbackProxy: *trustedProxy}); err != nil {
		log.Fatal(err)
	}
}

func listenAddresses(private, public string, container bool) error {
	for _, addr := range []string{private, public} {
		a, err := netip.ParseAddrPort(addr)
		if err != nil || a.Port() == 0 || a.Addr().Zone() != "" {
			return errors.New("listener must be a numeric address and nonzero port")
		}
		if !a.Addr().IsLoopback() && !container {
			return errors.New("listeners must bind loopback; use a private reverse proxy")
		}
	}
	if private == public {
		return errors.New("private and public listeners must be distinct")
	}
	return nil
}

func run(ctx context.Context, privateAddr, publicAddr string, container bool, config hub.Config) error {
	if err := listenAddresses(privateAddr, publicAddr, container); err != nil {
		return err
	}
	if config.TrustLoopbackProxy && container &&
		!strings.HasPrefix(publicAddr, "127.0.0.1:") && !strings.HasPrefix(publicAddr, "[::1]:") {
		return errors.New("client-IP headers require an explicitly loopback-bound public listener")
	}
	var lc net.ListenConfig
	private, err := lc.Listen(ctx, "tcp", privateAddr)
	if err != nil {
		return fmt.Errorf("bind private listener: %w", err)
	}
	defer private.Close()
	public, err := lc.Listen(ctx, "tcp", publicAddr)
	if err != nil {
		return fmt.Errorf("bind public listener: %w", err)
	}
	defer public.Close()
	app, err := hub.New(config)
	if err != nil {
		return fmt.Errorf("open Hub storage: %w", err)
	}
	defer app.Close()

	serviceCtx, stop := context.WithCancel(ctx)
	defer stop()
	go app.Reap(serviceCtx)
	privateServer := newHTTPServer(app.PrivateHandler(), 40*time.Second)
	publicServer := newHTTPServer(app.PublicHandler(), 12*time.Second)
	errs := make(chan error, 2)
	go func() { errs <- privateServer.Serve(private) }()
	go func() { errs <- publicServer.Serve(public) }()
	log.Print("Hub private and ticket listeners ready")
	var failure error
	select {
	case <-ctx.Done():
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			failure = err
		}
	}
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shutdown := make(chan error, 2)
	go func() { shutdown <- privateServer.Shutdown(cleanupCtx) }()
	go func() { shutdown <- publicServer.Shutdown(cleanupCtx) }()
	return errors.Join(failure, <-shutdown, <-shutdown)
}

func newHTTPServer(handler http.Handler, timeout time.Duration) *http.Server {
	return &http.Server{
		Handler: handler, ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout: timeout, WriteTimeout: timeout,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
	}
}
