// Command smoke checks the public production API without changing tenant data.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

func check(origin string) error {
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || origin != "https://"+u.Host {
		return fmt.Errorf("set RELEASE_ORIGIN to an HTTPS origin without a trailing slash")
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for _, c := range []struct {
		path   string
		status int
	}{{"/health", 200}, {"/app/auth/session", 200}, {"/admin", 302}, {"/admin/overview", 401}, {"/v1/monitors", 401}} {
		r, e := client.Get(origin + c.path)
		if e != nil {
			return fmt.Errorf("request failed for %s", c.path)
		}
		data, e := io.ReadAll(io.LimitReader(r.Body, 65536))
		r.Body.Close()
		if e != nil || r.StatusCode != c.status {
			return fmt.Errorf("unexpected response for %s (%d)", c.path, r.StatusCode)
		}
		if c.path == "/admin" && r.Header.Get("Location") != "/app?admin-login" {
			return fmt.Errorf("unexpected admin redirect")
		}
		if c.path == "/health" {
			var h struct{ API, Worker string }
			if json.Unmarshal(data, &h) != nil || h.API != "online" || h.Worker != "online" {
				return fmt.Errorf("API or worker offline")
			}
		}
	}
	return nil
}

func main() {
	if err := check(os.Getenv("RELEASE_ORIGIN")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("API release checks passed.")
}
