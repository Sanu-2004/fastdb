//go:build linux

package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/httpapi"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := serve(logger); err != nil {
		logger.Error("FastDB server exited", "error", err)
		os.Exit(1)
	}
}

func serve(logger *slog.Logger) error {
	var config httpapi.Config
	flag.StringVar(&config.DataRoot, "data-root", "", "existing private FastDB registry directory")
	flag.StringVar(&config.ListenAddress, "listen", "127.0.0.1:8080", "numeric loopback address and port")
	flag.BoolVar(&config.LocalDevelopment, "dev-local", false, "enable loopback-only unauthenticated development mode")
	flag.IntVar(&config.MaxConcurrentRequests, "max-requests", 0, "concurrent HTTP request limit (0 uses the default)")
	flag.Parse()
	if flag.NArg() != 0 {
		return fastdb.InvalidArgument
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server, err := httpapi.Open(config)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve() }()
	logger.Info("FastDB listening", "address", server.Addr().String(), "mode", "local-development")
	var serveErr error
	var serveExited bool
	select {
	case <-ctx.Done():
	case serveErr = <-done:
		serveExited = true
	}
	drain, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(drain); err != nil {
		return errors.Join(serveErr, err)
	}
	if !serveExited {
		serveErr = <-done
	}
	if ctx.Err() != nil && errors.Is(serveErr, fastdb.Closed) {
		// Shutdown can win the race with Serve on an early signal.
		return nil
	}
	return serveErr
}
