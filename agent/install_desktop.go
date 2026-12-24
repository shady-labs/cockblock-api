//go:build windows || darwin

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type config struct {
	Origin string
	Docker bool
	Token  string
}
type enrollment struct {
	Origin string
	Docker bool
	Code   string
	Checks string
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Hostname() != "" && u.User == nil && origin == u.Scheme+"://"+u.Host &&
		(u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")))
}

func parseInput(r io.Reader) (enrollment, error) {
	var e enrollment
	input, err := io.ReadAll(io.LimitReader(r, 16384))
	if err != nil {
		return e, err
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(input)))
	if err != nil || json.Unmarshal(b, &e) != nil || !validOrigin(e.Origin) || !regexp.MustCompile("^ovi_[A-Za-z0-9_-]{43}$").MatchString(e.Code) {
		return e, errors.New("invalid install command. Copy a fresh command from Infrastructure")
	}
	seen := map[string]bool{}
	if e.Checks != "" {
		for _, line := range strings.Split(e.Checks, "\n") {
			c, err := parseCheck(line)
			if err != nil || seen[c.Name] || len(seen) >= 8 {
				return e, errors.New("invalid private checks")
			}
			seen[c.Name] = true
		}
	}
	return e, nil
}

func claim(e enrollment) (config, error) {
	var c config
	req, err := http.NewRequest(http.MethodPost, e.Origin+"/v1/agent/claim", nil)
	if err != nil {
		return c, err
	}
	req.Header.Set("Authorization", "Bearer "+e.Code)
	resp, err := client.Do(req)
	if err != nil {
		return c, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 {
		return c, errors.New("install code expired or already used. Get a fresh code in Infrastructure")
	}
	if resp.StatusCode != 200 {
		return c, fmt.Errorf("enrollment failed: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 48))
	if err != nil || !regexp.MustCompile("^ova_[A-Za-z0-9_-]{43}$").Match(raw) {
		return c, errors.New("invalid reporting token")
	}
	return config{e.Origin, e.Docker, string(raw)}, nil
}

func writeInstall(dir string, e enrollment) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, binaryName), data, 0700); err != nil {
		return err
	}
	if e.Checks != "" {
		if err = os.WriteFile(filepath.Join(dir, "checks"), []byte(e.Checks), 0600); err != nil {
			return err
		}
	}
	if _, err = readCounters(); err != nil {
		return err
	}
	c, err := claim(e)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "agent.json"), raw, 0600)
}

func loadConfig(dir string) (config, error) {
	data, err := os.ReadFile(filepath.Join(dir, "agent.json"))
	var c config
	if err != nil || json.Unmarshal(data, &c) != nil || !validOrigin(c.Origin) || !regexp.MustCompile("^ova_[A-Za-z0-9_-]{43}$").MatchString(c.Token) {
		return config{}, errors.New("missing or invalid Down Bad configuration")
	}
	return c, nil
}

func removeLocalConfig(dir string) error {
	for _, file := range []string{"agent.json", "checks", "docker"} {
		if err := os.Remove(filepath.Join(dir, file)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func main() {
	log.SetFlags(0)
	dir, err := agentDir()
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) != 2 {
		log.Fatal("Usage: downbad-agent install | start | run | uninstall")
	}
	switch os.Args[1] {
	case "install":
		var e enrollment
		e, err = parseInput(os.Stdin)
		if err == nil {
			err = install(dir, e)
		}
	case "run":
		var c config
		c, err = loadConfig(dir)
		if err == nil {
			log.Print("Down Bad agent running. Reports every 30 seconds.")
			run(context.Background(), dir, c, func(err error) { log.Print(err) })
		}
	case "service":
		err = runService(dir)
	case "start":
		if _, err = os.Stat(filepath.Join(dir, "agent.json")); err == nil {
			err = start(dir)
		}
	case "uninstall":
		err = uninstall(dir)
	default:
		log.Fatal("Unknown command")
	}
	if err != nil {
		log.Fatal(err)
	}
}
