// Standalone regional deployment. Never import the API, worker or database.
package main

import (
	"net/http"
	"os"
	"time"

	"github.com/shady-labs/cockblock-api/internal/regional"
)

func main() {
	server := http.Server{Addr: ":" + os.Getenv("PORT"), Handler: regional.Handler(os.Getenv("VERCEL_REGION"), os.Getenv("OVERLINE_PROBE_KEY")), ReadTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	if server.ListenAndServe() != nil {
		os.Exit(1)
	}
}
