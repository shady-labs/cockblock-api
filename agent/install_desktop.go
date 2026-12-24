//go:build windows || darwin

package main

import (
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

func install(dir string, e enrollment) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("cannot create %s. If already installed, use start or uninstall before reinstalling: %w", dir, err)
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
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
	if err = os.WriteFile(filepath.Join(dir, "agent.json"), raw, 0600); err != nil {
		return err
	}
	keep = true
	fmt.Println("Installed Down Bad in", dir)
	return start(dir)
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
		data, readErr := os.ReadFile(filepath.Join(dir, "agent.json"))
		var c config
		if readErr != nil || json.Unmarshal(data, &c) != nil || !validOrigin(c.Origin) || !regexp.MustCompile("^ova_[A-Za-z0-9_-]{43}$").MatchString(c.Token) {
			log.Fatal("Missing or invalid Down Bad configuration")
		}
		run(dir, c)
	case "start":
		if _, err = os.Stat(filepath.Join(dir, "agent.json")); err == nil {
			err = start(dir)
		}
	case "uninstall":
		if err = stop(dir); err == nil {
			for _, file := range []string{"agent.json", "checks", "docker"} {
				if e := os.Remove(filepath.Join(dir, file)); e != nil && !os.IsNotExist(e) {
					log.Fatal(e)
				}
			}
			fmt.Println("Login startup and credentials removed. Remove the application folder after exit:", dir)
			return
		}
	default:
		log.Fatal("Unknown command")
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Down Bad starts at login. Check Infrastructure for the first report.")
}
