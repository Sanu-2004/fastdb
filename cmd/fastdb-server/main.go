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
	config, err := loadConfiguration(os.Args[1:], os.LookupEnv, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config.Logger = logger
	server, err := httpapi.Open(config.Config)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve() }()
	mode := "authenticated-loopback"
	if config.LocalDevelopment {
		mode = "local-development"
	} else if config.TLSCertFile != "" {
		mode = "authenticated-tls"
	}
	logger.Info("FastDB listening", "address", server.Addr().String(), "mode", mode)
	var serveErr error
	var serveExited bool
	select {
	case <-ctx.Done():
	case serveErr = <-done:
		serveExited = true
	}
	drain, cancel := context.WithTimeout(context.Background(), config.shutdownTimeout)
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
