package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/shady-labs/cockblock-api/internal/network"
	"gopkg.in/yaml.v3"
)

const filename = "downbad.yaml"
const example = `version: 1
# Replace the sample URL, then review with downbad plan.
monitors:
  - name: Website
    url: https://example.com
    interval: 120s
`

type config struct {
	Servers   []hostPlan `yaml:"servers"`
	Version   int        `yaml:"version"`
	Workspace string     `yaml:"workspace"`
	Monitors  []monitor  `yaml:"monitors"`
	Page      *page      `yaml:"status_page"`
	Alerts    []alert    `yaml:"alerts"`
}

type monitor struct {
	ReplaceFrom string `yaml:"replace_from"`
	ID          string `yaml:"id"`
	Name        string `yaml:"name"`
	URL         string `yaml:"url"`
	TCP         string `yaml:"tcp"`
	Interval    string `yaml:"interval"`
	Published   *bool  `yaml:"published"`
}

type page struct {
	Title   string `yaml:"title"`
	Theme   string `yaml:"theme"`
	Enabled *bool  `yaml:"enabled"`
}

type alert struct {
	Name   string `yaml:"name"`
	Event  string `yaml:"event"`
	URLEnv string `yaml:"url_env"`
}

func initConfig() (any, error) {
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	_, err = file.WriteString(example)
	closeErr := file.Close()
	return object{"created": filename, "next": "Replace the sample target before running downbad plan."}, errors.Join(err, closeErr)
}

func validName(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && len(utf16.Encode([]rune(value))) <= 80
}

func (m monitor) payload() (object, error) {
	if !validName(m.Name) || (m.URL == "") == (m.TCP == "") || m.ID != "" && !resourceID.MatchString(m.ID) {
		return nil, errors.New("provide a monitor name, exactly one of url or tcp, and a valid ID if updating")
	}
	body := object{"name": m.Name}
	var err error
	if m.URL != "" {
		if strings.Contains(m.URL, "?") {
			return nil, errors.New("keep query strings and credentials out of monitor URLs")
		}
		body["type"] = "http"
		body["target"], err = network.Endpoint(m.URL)
	} else {
		body["type"] = "tcp"
		body["target"], err = network.TCP(m.TCP)
	}
	if err != nil {
		return nil, err
	}
	if m.Interval != "" {
		d, err := time.ParseDuration(m.Interval)
		if err != nil || d%time.Second != 0 || d < 15*time.Second || d > 24*time.Hour {
			return nil, errors.New("interval must be a whole number of seconds between 15s and 24h")
		}
		body["intervalSeconds"] = int(d / time.Second)
	}
	if m.Published != nil {
		body["published"] = *m.Published
	}
	return body, nil
}

func (p page) payload() object {
	body := object{}
	if p.Title != "" {
		body["title"] = p.Title
	}
	if p.Theme != "" {
		body["theme"] = p.Theme
	}
	if p.Enabled != nil {
		body["enabled"] = *p.Enabled
	}
	return body
}

var webhookEnv = regexp.MustCompile(`^DOWNBAD_WEBHOOK_[A-Z0-9_]+$`)

func parse(data []byte) (config, error) {
	var cfg config
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if len(data) > 65536 || d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF || (cfg.Version != 1 && cfg.Version != 2) {
		return cfg, errors.New("expected one version 1 or 2 YAML document with known fields, up to 64 KiB")
	}
	if err := cfg.checkHosts(); err != nil {
		return cfg, err
	}
	if len(cfg.Monitors) > 100 || len(cfg.Alerts) > 25 || len(cfg.Monitors)+len(cfg.Alerts)+len(cfg.Servers) == 0 && cfg.Page == nil {
		return cfg, errors.New("provide at least one resource with at most 100 monitors and 25 alerts")
	}
	names, ids := map[string]bool{}, map[string]bool{}
	for i, m := range cfg.Monitors {
		if _, err := m.payload(); err != nil {
			return cfg, fmt.Errorf("monitor %d: %w", i+1, err)
		}
		if names[m.Name] || m.ID != "" && ids[m.ID] {
			return cfg, errors.New("duplicate monitor name or ID")
		}
		names[m.Name], ids[m.ID] = true, true
	}
	if p := cfg.Page; p != nil {
		if len(p.payload()) == 0 || p.Title != "" && !validName(p.Title) || !slices.Contains([]string{"", "light", "graphite"}, p.Theme) {
			return cfg, errors.New("invalid status_page title, theme or enabled setting")
		}
	}
	names = map[string]bool{}
	for _, a := range cfg.Alerts {
		if !validName(a.Name) || names[a.Name] || !slices.Contains([]string{"both", "down", "recovery", "infrastructure"}, a.Event) || !webhookEnv.MatchString(a.URLEnv) {
			return cfg, errors.New("provide unique alert names, a webhook event and a DOWNBAD_WEBHOOK_* variable name")
		}
		names[a.Name] = true
	}
	return cfg, nil
}

func (c *client) configure(command string, apply bool) (any, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 65537))
	if err != nil {
		return nil, err
	}
	cfg, err := parse(data)
	if err != nil {
		return nil, err
	}
	if command == "validate" {
		return object{"valid": true}, nil
	}
	return c.reconcile(cfg, apply)
}
