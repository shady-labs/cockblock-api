package service

import (
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/cliinstall"
	"github.com/shady-labs/cockblock-api/internal/mcp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"github.com/shady-labs/cockblock-api/internal/worker"
)

// Serve the exact signed release bytes, independently of the API toolchain.
//
//go:embed agentrelease/install.sh
var linuxInstaller string

func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	secret := os.Getenv("OVERLINE_TICK_SECRET")
	database := os.Getenv("OVERLINE_DATABASE_URL")
	origin := os.Getenv("OVERLINE_APP_ORIGIN")
	vercel := os.Getenv("VERCEL") != ""
	preview := os.Getenv("VERCEL_ENV") == "preview"
	if vercel && !preview && (secret == "" || database == "" || origin == "") {
		return errors.New("production requires a database, browser origin and scheduler secret")
	}
	var api http.Handler
	if preview && database == "" {
		// Isolated Git previews can verify routing and packaging without any database.
		api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/openapi.json" && r.Method == "GET" {
				mcp.OpenAPI(w, r)
				return
			}
			if r.URL.Path == "/" && r.Method == "GET" {
				apihttp.JSON(w, 200, map[string]string{"service": "down bad", "api": "/v1", "health": "/health"})
				return
			}
			failure(w, 503, "Preview database is not configured.")
		})
	} else {
		startup, cancel := context.WithTimeout(ctx, 10*time.Second)
		store, err := postgres.Open(startup, database, os.Getenv("OVERLINE_DATABASE_CA"))
		cancel()
		if err != nil {
			return err
		}
		defer store.Close()
		jobs := worker.New(store.Pool())
		api, err = New(store, jobs, origin, secret, logger)
		if err != nil {
			return err
		}
		if len(os.Args) == 2 && os.Args[1] == "--check-runtime" {
			if secret == "" || origin == "" || os.Getenv("OVERLINE_LOCAL_WORKER") == "1" {
				return errors.New("invalid scheduled runtime configuration")
			}
			check, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			if err := store.CheckRuntime(check); err != nil {
				return errors.New("runtime database preflight failed")
			}
			logger.Info("Go runtime preflight passed")
			return nil
		}
		if os.Getenv("OVERLINE_LOCAL_WORKER") == "1" {
			if secret != "" || vercel {
				return errors.New("refusing to start a second scheduler")
			}
			go func() {
				ticker := time.NewTicker(time.Second)
				defer ticker.Stop()
				for {
					if err := jobs.Pulse(ctx); err != nil && ctx.Err() == nil {
						logger.Error("Worker cycle failed")
					}
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
				}
			}()
		}
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "4390"
	}
	host := os.Getenv("OVERLINE_HOST")
	if host == "" && !vercel {
		host = "127.0.0.1"
	}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.EscapedPath() == "/cli/install.sh" || r.URL.EscapedPath() == "/cli/install.ps1" {
				cliinstall.Serve(w, r)
				return
			}
			if r.URL.EscapedPath() == "/install.sh" && r.Method == "GET" {
				apihttp.Text(w, 200, linuxInstaller)
				return
			}
			timeout := 15 * time.Second
			if r.URL.Path == "/internal/tick" {
				timeout = 56 * time.Second
			}
			bounded, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			api.ServeHTTP(w, r.WithContext(bounded))
		}),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 * 1024,
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	logger.Info("Go API listening", "address", listener.Addr().String())
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := server.Shutdown(deadline); err != nil {
			_ = server.Close()
			return err
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
func Main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("Go API stopped", "error", err)
		os.Exit(1)
	}
}
