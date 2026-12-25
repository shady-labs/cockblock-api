// Package main implements the down bad CLI. It only calls the public HTTP API.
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
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"golang.org/x/term"
)

type object = map[string]any

type client struct {
	origin string
	token  string
}

func apiOrigin() (string, error) {
	value := strings.TrimSuffix(os.Getenv("DOWNBAD_URL"), "/")
	if value == "" {
		return "https://overline-pilot.vercel.app", nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || value != u.Scheme+"://"+u.Host {
		return "", errors.New("DOWNBAD_URL must be an origin with no path or credentials")
	}
	loopback := u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || u.Hostname() == "localhost"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New("DOWNBAD_URL requires HTTPS except for local development")
	}
	return value, nil
}

var developerKey = regexp.MustCompile(`^db[ak]_[a-zA-Z0-9_-]{43}$`)

func credentialPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "downbad", "credentials"), nil
}

func (c *client) loadKey() error { return c.loadCredential("") }
func (c *client) loadCredential(suffix string) error {
	if c.token == "" {
		path, err := credentialPath()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// A change in API origin must never forward a stored credential.
		if origin, key, ok := strings.Cut(string(data), "\n"); ok && origin == c.origin {
			c.token = key
		}
	}
	if !developerKey.MatchString(c.token) {
		return errors.New("run downbad login or set DOWNBAD_TOKEN to a scoped developer key for this origin")
	}
	return nil
}

func (c *client) login() (any, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil, errors.New("login needs an interactive terminal. Use DOWNBAD_TOKEN for automation")
	}
	if c.token != "" {
		return nil, errors.New("unset DOWNBAD_TOKEN before interactive login")
	}
	link := c.origin + "/app#developers"
	fmt.Fprintln(os.Stderr, "Create a scoped developer key at", link)
	openBrowser(link)
	fmt.Fprint(os.Stderr, "Developer key (hidden): ")
	raw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, err
	}
	c.token = strings.TrimSpace(string(raw))
	if !developerKey.MatchString(c.token) {
		return nil, errors.New("expected a scoped developer key")
	}
	workspace, err := c.get("/v1/workspace")
	if err != nil {
		return nil, err
	}
	return workspace, c.saveCredential("")
}
func (c *client) saveCredential(suffix string) error {
	path, err := credentialPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "login-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.WriteString(f, c.origin+"\n"+c.token)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path+suffix)
}

var transport = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c *client) get(path string) (object, error) { return c.request("GET", path, nil) }

func (c *client) request(method, path string, body object) (object, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.origin+path, r)
	if err != nil {
		return nil, err
	}
	if path != "/health" && path != "/v1/authorization/start" && path != "/v1/authorization/poll" {
		if err = c.loadKey(); err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := transport.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		hint := map[int]string{400: "check request fields and workspace limits", 401: "check your key or sign in again", 403: "check key scopes and workspace permissions", 404: "resource unavailable", 409: "check conflicts or workspace limits", 429: "retry later"}[resp.StatusCode]
		if hint == "" {
			hint = http.StatusText(resp.StatusCode)
		}
		return nil, fmt.Errorf("%s %s returned %d (%s)", method, path, resp.StatusCode, hint)
	}
	if resp.StatusCode == 204 {
		return object{"ok": true}, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	var result object
	if err != nil || json.Unmarshal(data, &result) != nil || result == nil {
		return nil, errors.New("invalid API response")
	}
	return result, nil
}

func (c *client) list(path string) ([]object, error) {
	result, err := c.get(path)
	if err != nil {
		return nil, err
	}
	raw, ok := result["items"].([]any)
	if !ok {
		return nil, errors.New("invalid list response")
	}
	items := make([]object, 0, len(raw))
	for _, v := range raw {
		item, ok := v.(object)
		if !ok {
			return nil, errors.New("invalid list item")
		}
		items = append(items, item)
	}
	return items, nil
}

func openBrowser(link string) {
	var opener *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		opener = exec.Command("open", link)
	case "windows":
		opener = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", link)
	default:
		opener = exec.Command("xdg-open", link)
	}
	// Headless machines can use the printed link.
	if opener.Start() == nil {
		go opener.Wait()
	}
}
