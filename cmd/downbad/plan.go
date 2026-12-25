package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/shady-labs/cockblock-api/internal/network"
)

// The unexported body can include a webhook URL. Never serialize it in plans.
type change struct {
	Method   string `json:"method"`
	Path     string `json:"path"`
	Settings object `json:"settings"`
	body     object
}

func diff(current, wanted object) object {
	patch := object{}
	for key, v := range wanted {
		if n, ok := v.(int); ok {
			if current[key] == float64(n) {
				continue
			}
		}
		if current[key] != v {
			patch[key] = v
		}
	}
	return patch
}

func (c *client) reconcile(cfg config, apply bool) (any, error) {
	ws, err := c.get("/v1/workspace")
	if err != nil {
		return nil, err
	}
	slug, _ := ws["slug"].(string)
	if slug == "" || cfg.Workspace != "" && slug != cfg.Workspace {
		return nil, errors.New("workspace does not match configuration")
	}
	changes := []change{}
	if len(cfg.Monitors) > 0 {
		items, err := c.list("/v1/monitors")
		if err != nil {
			return nil, err
		}
		for _, m := range cfg.Monitors {
			wanted, err := m.payload()
			if err != nil {
				return nil, err
			}
			if ws["selfServe"] == true && wanted["intervalSeconds"] != nil && wanted["intervalSeconds"].(int) < 120 {
				return nil, errors.New("self-serve monitors require an interval of at least 120s")
			}
			var match object
			for _, item := range items {
				if item["name"] != m.Name && (m.ID == "" || m.ID != item["id"]) {
					continue
				}
				if match != nil || m.ID != "" && item["id"] != m.ID {
					return nil, fmt.Errorf("name conflict for monitor %q", m.Name)
				}
				match = item
			}
			if match == nil {
				if m.ID != "" {
					return nil, fmt.Errorf("unknown monitor ID for %q", m.Name)
				}
				changes = append(changes, change{"POST", "/v1/monitors", wanted, wanted})
				continue
			}
			if match["type"] != wanted["type"] {
				return nil, fmt.Errorf("cannot change type of %q", m.Name)
			}
			patch := diff(match, wanted)
			if len(patch) > 0 {
				if m.ID == "" {
					return nil, fmt.Errorf("existing monitor %q differs. Set its id explicitly to manage updates", m.Name)
				}
				changes = append(changes, change{"PATCH", "/v1/monitors/" + m.ID, patch, patch})
			}
		}
	}
	if len(cfg.Alerts) > 0 {
		hooks, err := c.list("/v1/webhooks")
		if err != nil {
			return nil, err
		}
		for _, a := range cfg.Alerts {
			found := false
			for _, item := range hooks {
				if item["name"] != a.Name {
					continue
				}
				if found || item["monitor"] != nil || item["event"] != a.Event || item["enabled"] != true {
					return nil, fmt.Errorf("existing webhook conflicts with %q", a.Name)
				}
				found = true
			}
			if found {
				continue
			}
			target, err := network.Endpoint(os.Getenv(a.URLEnv))
			if err != nil || !strings.HasPrefix(target, "https://") {
				return nil, fmt.Errorf("set %s to an HTTPS endpoint", a.URLEnv)
			}
			summary := object{"name": a.Name, "event": a.Event, "url_env": a.URLEnv}
			body := object{"name": a.Name, "event": a.Event, "url": target}
			changes = append(changes, change{"POST", "/v1/webhooks", summary, body})
		}
	}
	if cfg.Page != nil {
		current, err := c.get("/v1/status-page")
		if err != nil {
			return nil, err
		}
		if patch := diff(current, cfg.Page.payload()); len(patch) > 0 {
			changes = append(changes, change{"PATCH", "/v1/status-page", patch, patch})
		}
	}
	hosts, err := c.hostChanges(cfg.Servers)
	if err != nil {
		return nil, err
	}
	changes = append(changes, hosts...)
	if apply {
		for i, item := range changes {
			if item.Method == "EXPORT" {
				err = exportPlan(item.Path, item.body["plan"].([]byte))
			} else {
				_, err = c.request(item.Method, item.Path, item.body)
			}
			if err != nil {
				return nil, fmt.Errorf("%d of %d changes confirmed. Review the workspace and plan again: %w", i, len(changes), err)
			}
		}
	}
	return object{"workspace": slug, "changes": changes, "applied": apply}, nil
}
