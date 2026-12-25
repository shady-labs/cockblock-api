package worker

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
)

type sample struct {
	Time                                    int64
	CPU, Memory, MemoryUsed, Disk, DiskUsed float64
	Services                                *struct {
		Config, Docker                 string
		DockerComplete, ChecksComplete *bool
		Checks                         []struct {
			Name string
			Up   bool
		}
		Containers []struct{ Name, Health, State string }
	}
}

// Issues returns the same live problems shown on the dashboard and delivered
// to infrastructure subscribers, excluding the time-dependent offline status.
func Issues(raw []byte) ([]string, error) {
	var s sample
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return s.issues(), nil
}

func (s sample) issues() []string {
	problems := []string{}
	if s.CPU >= 90 {
		problems = append(problems, "CPU ≥ 90%")
	}
	if s.Memory > 0 && s.MemoryUsed/s.Memory >= .9 {
		problems = append(problems, "Memory ≥ 90%")
	}
	if s.Disk > 0 && s.DiskUsed/s.Disk >= .9 {
		problems = append(problems, "Disk ≥ 90%")
	}
	if service := s.Services; service != nil {
		if service.Config != "ok" {
			problems = append(problems, "Invalid check configuration")
		}
		for _, check := range service.Checks {
			if !check.Up {
				problems = append(problems, "Check failed · "+check.Name)
			}
		}
		if service.Config == "ok" && service.ChecksComplete != nil && !*service.ChecksComplete {
			problems = append(problems, "Private checks incomplete")
		}
		if service.Docker == "limited" || (service.Docker == "ok" && service.DockerComplete != nil && !*service.DockerComplete) {
			problems = append(problems, "Docker coverage limited")
		}
		if service.Docker == "stale" || service.Docker == "invalid" {
			problems = append(problems, "Docker snapshot unavailable")
		} else {
			for _, container := range service.Containers {
				status := container.State
				if container.Health == "unhealthy" || status == "dead" || status == "restarting" || status == "exited" {
					if status == "running" {
						status = container.Health
					}
					problems = append(problems, "Container · "+container.Name+" · "+status)
				}
			}
		}
	}
	// Match JS sort order to avoid resending existing alerts on cutover.
	slices.SortFunc(problems, func(a, b string) int { return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b))) })
	return problems
}

type server struct {
	ID, Name string
	Latest   *sample
}

func (w *Worker) infrastructure(ctx context.Context, workspace string, now int64) error {
	return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM overline.subscriptions
   WHERE workspace=$1 AND enabled AND event='infrastructure' ORDER BY id FOR UPDATE`, workspace)
		if err != nil {
			return err
		}
		routes, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(routes) == 0 {
			return err
		}
		rows, err = tx.Query(ctx, "SELECT id,name,history->-1 FROM overline.servers WHERE workspace=$1 ORDER BY id", workspace)
		if err != nil {
			return err
		}
		servers, err := pgx.CollectRows(rows, pgx.RowToStructByPos[server])
		if err != nil {
			return err
		}
		for _, route := range routes {
			previous := map[string][]string{}
			err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT active FROM overline.infrastructure_alerts
    WHERE workspace=$1 AND subscription=$2),'{}'::jsonb)`, workspace, route).Scan(&previous)
			if err != nil {
				return err
			}
			active := map[string][]string{}
			changed := false
			for _, srv := range servers {
				if srv.Latest == nil {
					continue
				}
				current := srv.Latest.issues()
				if now-srv.Latest.Time > 90000 {
					current = []string{"Offline"}
				}
				before := previous[srv.ID]
				if before == nil {
					before = []string{}
				}
				current = srv.Latest.retain(before, current)
				if len(current) > 0 {
					active[srv.ID] = current
				}
				if slices.Equal(before, current) {
					continue
				}
				changed = true
				event, detail := "infrastructure", strings.Join(current, ", ")
				if len(current) == 0 {
					event, detail = "infrastructure_recovery", "All clear"
				}
				data := map[string]any{"server": map[string]string{"id": srv.ID, "name": srv.Name}, "problems": current,
					"previous": before, "lastReport": srv.Latest.Time, "detail": detail}
				if err = enqueue(ctx, tx, workspace, route, event, data, now); err != nil {
					return err
				}
			}
			if changed || len(previous) != len(active) {
				encoded, err := json.Marshal(active)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `INSERT INTO overline.infrastructure_alerts(workspace,subscription,active)
     VALUES($1,$2,$3) ON CONFLICT (workspace,subscription) DO UPDATE SET active=excluded.active`, workspace, route, string(encoded))
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s sample) retain(before, current []string) []string {
	svc := s.Services
	offline := slices.Contains(current, "Offline")
	docker := !offline && svc != nil && svc.Docker == "ok" && (svc.DockerComplete == nil || *svc.DockerComplete)
	checks := !offline && svc != nil && svc.Config == "ok" && (svc.ChecksComplete == nil || *svc.ChecksComplete)
	for _, issue := range before {
		hold := false
		if strings.HasPrefix(issue, "Container · ") {
			hold = true
			if docker {
				for _, c := range svc.Containers {
					if strings.HasPrefix(issue, "Container · "+c.Name+" · ") {
						hold = false
						break
					}
				}
			}
			if hold && !offline && !slices.Contains(current, "Docker coverage limited") {
				current = append(current, "Docker coverage limited")
			}
		}
		if strings.HasPrefix(issue, "Check failed · ") {
			hold = true
			if checks {
				for _, c := range svc.Checks {
					if issue == "Check failed · "+c.Name {
						hold = false
						break
					}
				}
			}
			if hold && !offline && !slices.Contains(current, "Private checks incomplete") {
				current = append(current, "Private checks incomplete")
			}
		}
		if hold && !slices.Contains(current, issue) {
			current = append(current, issue)
		}
	}
	slices.SortFunc(current, func(a, b string) int { return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b))) })
	return current
}
