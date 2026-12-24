package features

import (
	"encoding/json"
	"regexp"
	"time"
)

var subscriptionRoute = regexp.MustCompile(`^/v1/webhooks/([a-f0-9-]+)(/test)?$`)

const subscriptionFields = "id,name,monitor,event,enabled,created"

func (q *request) alerts() (result, error) {
	if q.path == "/v1/deliveries" && q.method == "GET" {
		return q.list(`SELECT id,subscription,event,state,attempts,created,detail
    FROM overline.outbox WHERE workspace=$1 ORDER BY created DESC LIMIT 100`)
	}
	if q.path == "/v1/webhooks" {
		switch q.method {
		case "GET":
			return q.list("SELECT " + subscriptionFields + " FROM overline.subscriptions WHERE workspace=$1 ORDER BY created DESC")
		case "POST":
			return q.createSubscription()
		}
	}
	m := subscriptionRoute.FindStringSubmatch(q.path)
	if m == nil || m[2] == "/test" && q.method != "POST" || m[2] == "" && q.method != "PATCH" && q.method != "DELETE" {
		return result{}, missing
	}
	id := m[1]
	var name string
	if err := q.row("SELECT name FROM overline.subscriptions WHERE workspace=$1 AND id=$2 FOR UPDATE", id).Scan(&name); err != nil {
		return result{}, err
	}
	if m[2] == "/test" {
		return q.enqueueTest(id, name)
	}
	switch q.method {
	case "PATCH":
		enabled := q.boolean("enabled", nil)
		if q.err != nil {
			return result{}, q.err
		}
		item, err := q.one("UPDATE overline.subscriptions SET enabled=$3 WHERE workspace=$1 AND id=$2 RETURNING "+subscriptionFields, id, enabled)
		return ok(item), err
	case "DELETE":
		return result{204, nil}, q.changed("DELETE FROM overline.subscriptions WHERE workspace=$1 AND id=$2", id)
	}
	return result{}, missing
}

func (q *request) createSubscription() (result, error) {
	if q.err != nil {
		return result{}, q.err
	}
	l, err := q.limits(true)
	if err != nil {
		return result{}, err
	}
	// The hard 25-webhook cap is reported before field validation. Lower
	// workspace-specific limits are checked after the request passes validation.
	capacityErr := q.checkCapacity(l, "subscriptions")
	if capacityErr == webhookCap {
		return result{}, capacityErr
	}
	if id := q.values["monitorId"]; q.values["event"] == "infrastructure" && id != nil && id != "" && id != false && id != float64(0) {
		return result{}, bad("Infrastructure alerts apply to all servers.")
	}
	name := q.text("name", 80, nil)
	url := q.endpoint("url", nil)
	monitor := q.monitorReference()
	event := q.choice("event", q.get("event", "both"), "both", "down", "recovery", "infrastructure")
	if q.err != nil {
		return result{}, q.err
	}
	if capacityErr != nil {
		return result{}, capacityErr
	}
	item, err := q.one(`INSERT INTO overline.subscriptions (workspace,id,monitor,name,url,event,created)
  VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+subscriptionFields, uuid(), monitor, name, url, event, time.Now().UnixMilli())
	return result{201, item}, err
}

func (q *request) enqueueTest(id, name string) (result, error) {
	l, err := q.limits(false)
	if err != nil {
		return result{}, err
	}
	delay, msg := 5*time.Second, "Wait five seconds between webhook tests."
	if l.pilot {
		delay, msg = time.Minute, "Wait one minute between webhook tests."
	}
	now := time.Now().UTC()
	var recent bool
	err = q.row(`SELECT EXISTS (SELECT 1 FROM (
  SELECT subscription,event,created FROM overline.outbox WHERE workspace=$1 ORDER BY created DESC LIMIT 100
 ) deliveries WHERE subscription=$2 AND event='test' AND created>$3)`, id, now.Add(-delay).UnixMilli()).Scan(&recent)
	if err != nil {
		return result{}, err
	}
	if recent {
		return result{}, &Error{429, msg}
	}
	delivery := uuid()
	payload, err := json.Marshal(object{"detail": "Test alert", "subscription": name, "event": "test",
		"workspace": q.slug, "deliveryId": delivery, "time": now.Format("2006-01-02T15:04:05.000Z")})
	if err != nil {
		return result{}, err
	}
	err = q.exec(`INSERT INTO overline.outbox (workspace,id,subscription,event,payload,due,created)
  VALUES ($1,$2,$3,$4,$5,$6,$6)`, delivery, id, "test", string(payload), now.UnixMilli())
	return result{202, object{"deliveryId": delivery}}, err
}
