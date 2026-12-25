package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
)

var version = "dev"

type binding struct {
	Ref      string `json:"ref"`
	Protocol string `json:"protocol"`
}
type hostPlan struct {
	Version  int       `json:"version" yaml:"-"`
	Server   string    `json:"server"`
	Revision int       `json:"revision"`
	Checks   []binding `json:"checks"`
	Docker   bool      `json:"docker"`
}

var hostID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var bindingID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,31}$")

func (cfg config) checkHosts() error {
	if cfg.Servers == nil {
		return nil
	}
	if cfg.Version != 2 || cfg.Workspace == "" || len(cfg.Servers) > 50 {
		return errors.New("servers require version 2, a workspace and at most 50 hosts")
	}
	seen := map[string]bool{}
	for _, p := range cfg.Servers {
		if !hostID.MatchString(p.Server) || seen[p.Server] || p.Revision < 1 || p.Revision > 2147483647 || len(p.Checks) > 8 || len(p.Checks) == 0 && !p.Docker {
			return errors.New("expected unique server IDs, positive revisions and up to eight checks or docker")
		}
		seen[p.Server] = true
		refs := map[string]bool{}
		for _, b := range p.Checks {
			if !bindingID.MatchString(b.Ref) || refs[b.Ref] || !slices.Contains([]string{"tcp", "http", "https"}, b.Protocol) {
				return errors.New("expected unique opaque refs and tcp, http or https protocols")
			}
			refs[b.Ref] = true
		}
	}
	return nil
}

func (c *client) hostChanges(plans []hostPlan) ([]change, error) {
	if len(plans) == 0 {
		return nil, nil
	}
	servers, err := c.list("/v1/servers")
	if err != nil {
		return nil, fmt.Errorf("server inventory requires servers:read: %w", err)
	}
	var changes []change
	for _, p := range plans {
		idx := slices.IndexFunc(servers, func(s object) bool { return s["id"] == p.Server })
		if idx < 0 {
			return nil, errors.New("server must be enrolled in this workspace")
		}
		reports, _ := servers[idx]["history"].([]any)
		if len(reports) == 0 {
			return nil, errors.New("wait for the first server report")
		}
		latest, _ := reports[len(reports)-1].(object)
		svc, _ := latest["services"].(object)
		if svc == nil || p.Docker && svc["docker"] != "ok" {
			return nil, errors.New("agent services unavailable or Docker snapshots not enabled and healthy")
		}
		p.Version = 1
		if p.Checks == nil {
			p.Checks = []binding{}
		}
		data, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		name := fmt.Sprintf("downbad-host-%s-%d.json", p.Server, p.Revision)
		if info, err := os.Lstat(name); !os.IsNotExist(err) {
			if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(data)) {
				return nil, errors.New("host plan conflict, inspect the file and bump revision")
			}
			old, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(old, data) {
				return nil, errors.New("changed host plan requires a new revision")
			}
			continue
		}
		changes = append(changes, change{"EXPORT", name, object{"plan": p, "requires": "servers:read and separate host operator approval via agentctl", "effect": "local export only"}, object{"plan": data}})
	}
	return changes, nil
}

// Publish a complete, immutable plan without overwriting an existing path.
func exportPlan(name string, data []byte) error {
	f, err := os.CreateTemp(".", ".host-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err = errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), name)
}
