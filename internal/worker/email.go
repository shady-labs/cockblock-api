package worker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/emaildelivery"
)

type emailRule struct {
	ID, Source, Target string
	Policy             emaildelivery.Settings
	Created            int64
}

type emailState struct {
	FailedChecks     map[string]bool  `json:"failedChecks,omitempty"`
	FailedContainers map[string]bool  `json:"failedContainers,omitempty"`
	Breaches         map[string]int64 `json:"breaches,omitempty"`
	LastSample       int64            `json:"lastSample,omitempty"`
	Since            int64            `json:"since,omitempty"`
	Sent             int64            `json:"sent,omitempty"`
	Notified         []string         `json:"notified,omitempty"`
}

func (s emailState) equal(other emailState) bool {
	return maps.Equal(s.FailedChecks, other.FailedChecks) && maps.Equal(s.FailedContainers, other.FailedContainers) &&
		s.LastSample == other.LastSample && s.Since == other.Since && s.Sent == other.Sent &&
		slices.Equal(s.Notified, other.Notified) && maps.Equal(s.Breaches, other.Breaches)
}

// Only continuous, fresh samples count. A worker tick cannot turn one high
// sample into a sustained breach. Reset the timer after a reporting gap.
func (s *emailState) measure(p emaildelivery.Settings, sample sample) {
	if sample.Time <= s.LastSample {
		return
	}
	if s.Breaches == nil || sample.Time-s.LastSample > 90000 {
		s.Breaches = map[string]int64{}
	}
	s.LastSample = sample.Time
	track := func(metric string, threshold int, value, total float64) {
		if threshold <= 0 || total <= 0 || value*100 < total*float64(threshold) {
			delete(s.Breaches, metric)
			return
		}
		if _, ok := s.Breaches[metric]; !ok {
			s.Breaches[metric] = sample.Time
		}
	}
	track("CPU", p.CPU, sample.CPU, 100)
	track("Memory", p.Memory, sample.MemoryUsed, sample.Memory)
	track("Disk", p.Disk, sample.DiskUsed, sample.Disk)
}

// Include only fixed descriptions. Never put a private check label, container
// identifier, endpoint, command or raw probe response in an email.
func (s *emailState) serverProblems(rule emailRule, history []sample, now int64) []string {
	p := rule.Policy
	if len(history) == 0 {
		return s.Notified
	}
	last := history[len(history)-1]
	if now-last.Time > 90000 {
		if p.Offline {
			return []string{"Server offline"}
		}
		return s.Notified // A missing report cannot establish recovery.
	}
	for _, point := range history {
		if point.Time >= rule.Created || p.Sustain == 0 && point.Time == last.Time {
			s.measure(p, point)
		}
	}
	var issues []string
	for _, metric := range []struct {
		name      string
		threshold int
	}{{"CPU", p.CPU}, {"Memory", p.Memory}, {"Disk", p.Disk}} {
		description := fmt.Sprintf("%s at or above %d%%", metric.name, metric.threshold)
		if since, ok := s.Breaches[metric.name]; ok && (last.Time-since >= int64(p.Sustain)*60000 || slices.Contains(s.Notified, description)) {
			issues = append(issues, description)
		}
	}
	// A missing or incomplete collector cannot establish recovery. Store
	// only digests of failed names and require a later healthy observation.
	svc := last.Services
	if p.Checks && svc != nil {
		complete := svc.Config == "ok" && (svc.ChecksComplete == nil || *svc.ChecksComplete)
		for _, c := range svc.Checks {
			trackFailure(&s.FailedChecks, c.Name, !c.Up, complete)
		}
	}
	if p.Containers && svc != nil && svc.Docker == "ok" {
		complete := svc.DockerComplete == nil || *svc.DockerComplete
		for _, c := range svc.Containers {
			trackFailure(&s.FailedContainers, c.Name, c.Health == "unhealthy" || c.State == "dead" || c.State == "restarting" || c.State == "exited", complete)
		}
	}
	if len(s.FailedChecks) > 0 {
		issues = append(issues, "Private check failed")
	}
	if len(s.FailedContainers) > 0 {
		issues = append(issues, "Container unhealthy")
	}
	if len(s.Breaches) == 0 {
		s.LastSample = 0
	}
	return issues
}

func trackFailure(failed *map[string]bool, name string, unhealthy, complete bool) {
	if !unhealthy && len(*failed) == 0 {
		return
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
	if unhealthy {
		if *failed == nil {
			*failed = map[string]bool{}
		}
		// Bound persistent state under changing, untrusted container names.
		if len(*failed) < 100 {
			(*failed)[key] = true
		}
	} else if complete {
		delete(*failed, key)
	}
}

// Cooldown suppresses churn, not recovery. A new problem still present when
// cooldown ends gets an alert. Never send a recovery for a suppressed outage.
func (s *emailState) transition(rule emailRule, issues []string, now int64) (string, int64) {
	down, up := "infrastructure", "infrastructure_recovery"
	if rule.Source == "monitors" {
		down, up = "down", "recovery"
	}
	cooldown := int64(rule.Policy.Cooldown) * 60000
	if len(issues) == 0 {
		notified, since := len(s.Notified) > 0, s.Since
		s.Since, s.Notified = 0, nil
		if now-s.Sent >= cooldown {
			s.Sent = 0
		}
		if notified && rule.Policy.Recovery {
			return up, since
		}
		return "", 0
	}
	if s.Since == 0 {
		s.Since = now
	}
	if slices.Equal(s.Notified, issues) || s.Sent > 0 && now-s.Sent < cooldown {
		return "", 0
	}
	s.Sent, s.Notified = now, issues
	return down, s.Since
}

type emailResource struct {
	ID, Name, Status string
	History          []sample
}

func inspectRule(ctx context.Context, tx pgx.Tx, workspace string, rule emailRule, resources []emailResource, now int64) error {
	rows, err := tx.Query(ctx, "SELECT resource,state FROM overline.email_state WHERE workspace=$1 AND rule=$2", workspace, rule.ID)
	if err != nil {
		return err
	}
	prev := map[string]emailState{}
	for rows.Next() {
		var id string
		var s emailState
		if err = rows.Scan(&id, &s); err != nil {
			rows.Close()
			return err
		}
		prev[id] = s
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var writes pgx.Batch
	for _, item := range resources {
		if rule.Target != "" && rule.Target != item.ID {
			continue
		}
		s := prev[item.ID]
		s.Breaches = maps.Clone(s.Breaches)
		s.FailedChecks = maps.Clone(s.FailedChecks)
		s.FailedContainers = maps.Clone(s.FailedContainers)
		var issues []string
		if rule.Source == "servers" {
			issues = s.serverProblems(rule, item.History, now)
		} else if item.Status == "down" {
			issues = []string{"Monitor down"}
		}
		event, since := s.transition(rule, issues, now)
		if s.equal(prev[item.ID]) {
			delete(prev, item.ID)
			continue
		}
		if !s.equal(emailState{}) {
			delete(prev, item.ID)
			encoded, err := json.Marshal(s)
			if err != nil {
				return err
			}
			writes.Queue(`INSERT INTO overline.email_state(workspace,rule,resource,state) VALUES ($1,$2,$3,$4)
    ON CONFLICT (workspace,rule,resource) DO UPDATE SET state=excluded.state`, workspace, rule.ID, item.ID, string(encoded))
		}
		if event != "" {
			payload := emaildelivery.Payload{Resource: item.ID, Name: item.Name, Problems: issues, Since: since}
			encoded, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			writes.Queue(`INSERT INTO overline.email_outbox(workspace,id,recipient,rule,event,payload,created,due)
 SELECT t.workspace, gen_random_uuid()::text, t.recipient, t.rule, $3, $4, $5, $5
 FROM overline.email_targets t JOIN overline.email_recipients r ON r.workspace=t.workspace AND r.id=t.recipient
 WHERE t.workspace=$1 AND t.rule=$2 AND r.verified`, workspace, rule.ID, event, string(encoded), now)
		}
	}
	for id := range prev {
		writes.Queue("DELETE FROM overline.email_state WHERE workspace=$1 AND rule=$2 AND resource=$3", workspace, rule.ID, id)
	}
	if writes.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, &writes).Close()
}

func (w *Worker) inspectEmail(ctx context.Context, workspace string, now int64) error {
	return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT e.id,e.source,COALESCE(e.monitor,e.server,''),e.settings,e.created
    FROM overline.email_rules e WHERE e.workspace=$1 AND e.enabled AND EXISTS(SELECT 1 FROM overline.email_targets t JOIN overline.email_recipients r ON r.workspace=t.workspace AND r.id=t.recipient
      WHERE t.workspace=e.workspace AND t.rule=e.id AND r.verified) ORDER BY e.id FOR UPDATE OF e SKIP LOCKED`, workspace)
		if err != nil {
			return err
		}
		rules, err := pgx.CollectRows(rows, pgx.RowToStructByPos[emailRule])
		if err != nil {
			return err
		}
		loaded := map[string][]emailResource{}
		for _, rule := range rules {
			if _, ok := loaded[rule.Source]; !ok {
				query := `SELECT id,name,state,'[]'::jsonb FROM overline.monitors WHERE workspace=$1 AND NOT paused AND coverage_gap IS NULL AND checked IS NOT NULL AND state IN ('operational','degraded','down') ORDER BY id FOR SHARE`
				if rule.Source == "servers" {
					query = "SELECT id,name,'',history FROM overline.servers WHERE workspace=$1"
				}
				rows, err = tx.Query(ctx, query, workspace)
				if err != nil {
					return err
				}
				loaded[rule.Source], err = pgx.CollectRows(rows, pgx.RowToStructByPos[emailResource])
				if err != nil {
					return err
				}
			}
			if err = inspectRule(ctx, tx, workspace, rule, loaded[rule.Source], now); err != nil {
				return err
			}
		}
		return nil
	})
}

// A single bounded sweep, independent of webhook attempts. Keep the pool free
// while waiting on Brevo and rotate the first workspace on subsequent cycles.
func (w *Worker) emailCycle(ctx context.Context, now time.Time, cursor, limit int) error {
	rows, err := w.pool.Query(ctx, `SELECT workspace FROM overline.email_rules WHERE enabled
  UNION SELECT workspace FROM overline.email_outbox WHERE state='queued' AND due<=$1 ORDER BY workspace`, now.UnixMilli())
	if err != nil {
		return err
	}
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	failures := make(chan error, limit)
	var outcome error
	for i := range tenants {
		if ctx.Err() != nil {
			outcome = errors.Join(outcome, ctx.Err())
			break
		}
		workspace := tenants[(cursor+i)%len(tenants)]
		if err = w.inspectEmail(ctx, workspace, now.UnixMilli()); err != nil {
			outcome = errors.Join(outcome, err)
			continue
		}
		if limit == 0 {
			continue
		}
		jobs, e := w.email.Claim(ctx, w.pool, workspace, w.now(), limit)
		if e != nil {
			outcome = errors.Join(outcome, e)
			continue
		}
		limit -= len(jobs)
		for _, j := range jobs {
			wg.Go(func() {
				if err := j.Run(ctx, w.now); err != nil {
					failures <- err
				}
			})
		}
	}
	wg.Wait()
	close(failures)
	for e := range failures {
		outcome = errors.Join(outcome, e)
	}
	return outcome
}
