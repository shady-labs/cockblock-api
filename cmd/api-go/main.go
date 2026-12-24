package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/shady-labs/cockblock-api/internal/monitorapi"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"github.com/shady-labs/cockblock-api/internal/publicapi"
)

func run(logger *slog.Logger) error {
	startup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := postgres.Open(startup, os.Getenv("OVERLINE_DATABASE_URL"), os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		return err
	}
	defer store.Close()

	port := os.Getenv("PORT")
	if port == "" {
		port = "4390"
	}
	host := os.Getenv("OVERLINE_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	monitors := monitorapi.New(store, logger)
	dashboard, err := monitors.WithDashboard(store, os.Getenv("OVERLINE_APP_ORIGIN"))
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              net.JoinHostPort(host, port),
		Handler:           publicapi.New(store, logger, os.Getenv("OVERLINE_TICK_SECRET") != "", dashboard),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	logger.Info("Go API comparison server listening", "address", listener.Addr().String())
	stopping, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-stopping.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		err := server.Shutdown(deadline)
		if err != nil {
			_ = server.Close()
		}
		serveErr := <-done
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		return errors.Join(err, serveErr)
	}
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("Go monitor API stopped", "error", err)
		os.Exit(1)
	}
}
