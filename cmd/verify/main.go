// Command verify exercises a dedicated, disposable deployment-check workspace.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

type result struct {
	Slug, Worker, ID, HeartbeatPath, DeliveryID, Status string
	Enabled                                             bool
	Items, Components                                   []struct{ ID, State string }
}

type probe struct {
	origin, key string
	client      *http.Client
}

func (p probe) call(method, path string, body any, status int) (result, error) {
	var out result
	var buf bytes.Buffer
	if body != nil {
		if e := json.NewEncoder(&buf).Encode(body); e != nil {
			return out, e
		}
	}
	req, e := http.NewRequest(method, p.origin+path, &buf)
	if e != nil {
		return out, errors.New("invalid request")
	}
	if strings.HasPrefix(path, "/v1/") {
		req.Header.Set("Authorization", "Bearer "+p.key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, e := p.client.Do(req)
	if e != nil {
		return out, errors.New("request failed")
	}
	defer r.Body.Close()
	if r.StatusCode != status {
		return out, fmt.Errorf("%s returned %d, expected %d", method, r.StatusCode, status)
	}
	if status != 204 {
		e = json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&out)
	}
	return out, e
}

func (p probe) verify() (err error) {
	account, e := p.call("GET", "/v1/workspace", nil, 200)
	if e != nil || account.Slug != "deployment-check" {
		return errors.New("use a deployment-check workspace key")
	}
	health, e := p.call("GET", "/health", nil, 200)
	if e != nil || health.Worker != "online" {
		return errors.New("worker unavailable")
	}
	const page = "/v1/status-page"
	prior, e := p.call("GET", page, nil, 200)
	if e != nil {
		return e
	}
	cleanup := func(method, path string, body any, status int) {
		if _, e := p.call(method, path, body, status); e != nil {
			err = errors.Join(err, errors.New("check fixture cleanup"))
		}
	}
	const monitors = "/v1/monitors"
	check, e := p.call("POST", monitors, map[string]any{"name": "Deployment HTTPS check", "type": "http", "target": p.origin + "/health", "published": true}, 201)
	if e != nil {
		return e
	}
	defer cleanup("DELETE", monitors+"/"+check.ID, nil, 204)
	beat, e := p.call("POST", monitors, map[string]any{"name": "Deployment receiver", "type": "heartbeat", "intervalSeconds": 120}, 201)
	if e != nil {
		return e
	}
	defer cleanup("DELETE", monitors+"/"+beat.ID, nil, 204)
	if !regexp.MustCompile("^/heartbeat/[A-Za-z0-9_-]{43}$").MatchString(beat.HeartbeatPath) {
		return errors.New("missing heartbeat")
	}
	hook, e := p.call("POST", "/v1/webhooks", map[string]string{"name": "Deployment verification", "url": p.origin + beat.HeartbeatPath, "monitorId": check.ID}, 201)
	if e != nil {
		return e
	}
	defer cleanup("DELETE", "/v1/webhooks/"+hook.ID, nil, 204)
	job, e := p.call("POST", "/v1/webhooks/"+hook.ID+"/test", nil, 202)
	if e != nil {
		return e
	}
	deadline := time.Now().Add(100 * time.Second)
	for {
		deliveries, e := p.call("GET", "/v1/deliveries", nil, 200)
		if e != nil {
			return e
		}
		delivered := false
		for _, d := range deliveries.Items {
			if d.ID == job.DeliveryID {
				if d.State == "failed" {
					return errors.New("delivery failed")
				}
				delivered = d.State == "delivered"
			}
		}
		if delivered {
			a, e := p.call("GET", monitors+"/"+check.ID, nil, 200)
			if e != nil {
				return e
			}
			b, e := p.call("GET", monitors+"/"+beat.ID, nil, 200)
			if e != nil {
				return e
			}
			if a.Status == "operational" && b.Status == "operational" {
				break
			}
		}
		if time.Now().After(deadline) {
			return errors.New("worker verification timed out")
		}
		time.Sleep(2 * time.Second)
	}
	if !prior.Enabled {
		if _, e = p.call("PATCH", page, map[string]bool{"enabled": true}, 200); e != nil {
			return e
		}
		defer cleanup("PATCH", page, map[string]bool{"enabled": false}, 200)
	}
	feed, e := p.call("GET", "/status/deployment-check/data", nil, 200)
	if e != nil {
		return e
	}
	found := false
	for _, c := range feed.Components {
		if c.ID == beat.ID {
			return errors.New("private monitor published")
		}
		if c.ID == check.ID && c.State == "operational" {
			found = true
		}
	}
	if !found {
		return errors.New("public check missing")
	}
	return nil
}

func main() {
	origin, key := os.Getenv("RELEASE_ORIGIN"), os.Getenv("OVERLINE_VERIFY_API_KEY")
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host || !regexp.MustCompile("^ovl_[a-zA-Z0-9_-]{43}$").MatchString(key) {
		fmt.Fprintln(os.Stderr, "Set RELEASE_ORIGIN and OVERLINE_VERIFY_API_KEY")
		os.Exit(1)
	}
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if err := (probe{origin, key, client}).verify(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("HTTPS check, webhook, heartbeat and public feed verified")
}
