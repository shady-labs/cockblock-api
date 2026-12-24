package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type serviceCheck struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Up      bool   `json:"up"`
	Latency int64  `json:"latency"`
	Code    int    `json:"code,omitempty"`
	target  string
}
type containerStatus struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Health string `json:"health"`
}
type services struct {
	Checks     []serviceCheck    `json:"checks"`
	Containers []containerStatus `json:"containers"`
	Docker     string            `json:"docker"`
	Config     string            `json:"config"`
}

var label = regexp.MustCompile("^[A-Za-z0-9_.-]{1,48}$")

// Targets only come from the local file. No DNS, proxy, credentials or redirects.
func parseCheck(line string) (serviceCheck, error) {
	fields := strings.Fields(line)
	invalid := errors.New("invalid local check")
	if len(fields) != 2 || !label.MatchString(fields[0]) || len(fields[1]) > 512 {
		return serviceCheck{}, invalid
	}
	u, err := url.Parse(fields[1])
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return serviceCheck{}, invalid
	}
	host := u.Hostname()
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || !(ip.IsLoopback() || ip.IsPrivate()) {
		return serviceCheck{}, invalid
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "http" {
			port = "80"
		} else if u.Scheme == "https" {
			port = "443"
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return serviceCheck{}, invalid
	}
	u.Host = net.JoinHostPort(host, port)
	c := serviceCheck{Name: fields[0], Type: u.Scheme, target: u.String()}
	switch u.Scheme {
	case "tcp":
		if u.Path != "" {
			return serviceCheck{}, invalid
		}
		c.target = u.Host
	case "http", "https":
	default:
		return serviceCheck{}, invalid
	}
	return c, nil
}

func (c *serviceCheck) run(ctx context.Context) {
	start := time.Now()
	defer func() { c.Latency = time.Since(start).Milliseconds() }()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if c.Type == "tcp" {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.target)
		if err == nil {
			conn.Close()
			c.Up = true
		}
		return
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.target, nil)
	if err != nil {
		return
	}
	transport := http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384}
	res, err := transport.RoundTrip(req)
	if err == nil {
		res.Body.Close()
		c.Code = res.StatusCode
		c.Up = c.Code >= 200 && c.Code < 400
	}
}

func collectServices(dir string) services {
	return collectServicesContext(context.Background(), dir, true)
}

func collectServicesContext(ctx context.Context, dir string, dockerSnapshot bool) services {
	s := services{Checks: []serviceCheck{}, Containers: []containerStatus{}, Docker: "off", Config: "ok"}
	if f, err := os.Open(filepath.Join(dir, "checks")); err == nil {
		defer f.Close()
		seen := map[string]bool{}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			c, err := parseCheck(line)
			if err != nil || seen[c.Name] || len(s.Checks) >= 8 {
				s.Config = "invalid"
				continue
			}
			seen[c.Name] = true
			s.Checks = append(s.Checks, c)
		}
		if scanner.Err() != nil {
			s.Config = "invalid"
		}
	} else if !os.IsNotExist(err) {
		s.Config = "invalid"
	}
	var wg sync.WaitGroup
	for i := range s.Checks {
		wg.Add(1)
		go func() { defer wg.Done(); s.Checks[i].run(ctx) }()
	}
	if dockerSnapshot {
		readDockerSnapshot(dir, &s)
	}
	wg.Wait()
	return s
}

func readDockerSnapshot(dir string, s *services) {
	if f, err := os.Open(filepath.Join(dir, "docker")); err == nil {
		defer f.Close()
		s.Docker = "ok"
		info, err := f.Stat()
		if err != nil || time.Since(info.ModTime()) > 150*time.Second {
			s.Docker = "stale"
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			row := strings.Split(scanner.Text(), "\t")
			if len(row) != 3 || len(row[0]) > 128 || len(row[1]) > 24 {
				s.Docker = "invalid"
				continue
			}
			if len(s.Containers) >= 50 {
				if s.Docker == "ok" {
					s.Docker = "limited"
				}
				break
			}
			health := "none"
			for _, name := range []string{"healthy", "unhealthy", "starting"} {
				if strings.Contains(row[2], "("+name+")") || strings.Contains(row[2], "(health: "+name+")") {
					health = name
				}
			}
			s.Containers = append(s.Containers, containerStatus{row[0], row[1], health})
		}
		if scanner.Err() != nil {
			s.Docker = "invalid"
		}
	} else if !os.IsNotExist(err) {
		s.Docker = "invalid"
	}
}
