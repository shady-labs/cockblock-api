package agents

import (
	"encoding/json"
	"testing"
)

func TestReportValidation(t *testing.T) {
	const input = `{"os":"windows","kernel":"11","arch":"amd64","cores":8,"uptime":1234,"cpu":40,"memory":9000,"memoryUsed":500,"disk":1024,"diskUsed":123,"rx":1,"tx":1,"services":{"docker":"off","config":"ok","containers":[],"checks":[]}}`
	for _, test := range []struct {
		name, key string
		bad       any
	}{
		{"unknown OS", "os", "other"}, {"unsafe integer", "rx", float64(1 << 53)}, {"fraction", "cpu", 1.5},
		{"negative", "diskUsed", -1.0}, {"usage exceeds capacity", "memoryUsed", 9001.0},
		{"invalid config", "services", nil}, {"missing inventory", "services", object{"checks": []any{}}},
		{"excessive checks", "services", object{"containers": []any{}, "checks": make([]any, 9)}},
		{"bad health", "services", object{"containers": []any{object{"name": "db", "state": "running", "health": "oops"}}, "checks": []any{}, "docker": "ok", "config": "ok"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var body object
			if err := json.Unmarshal([]byte(input), &body); err != nil {
				t.Fatal(err)
			}
			if _, err := sample(body); err != nil {
				t.Fatal(err)
			}
			body[test.key] = test.bad
			if _, err := sample(body); err == nil {
				t.Fatal("invalid report accepted")
			}
		})
	}
}

func TestServerStates(t *testing.T) {
	for _, c := range []struct {
		age         int64
		extra, want string
	}{
		{90001, `"cpu":100`, "offline"}, {90000, `"cpu":90`, "warning"},
		{100, `"memory":100,"memoryUsed":90`, "warning"}, {100, `"disk":100,"diskUsed":90`, "warning"},
		{500, `"services":{"docker":"stale","config":"ok"}`, "attention"}, {1, `"cpu":89`, "online"},
	} {
		state, err := serverState([]json.RawMessage{json.RawMessage(`{"time":100,` + c.extra + "}")}, 100+c.age)
		if err != nil || state != c.want {
			t.Errorf("got %s %v, want %s", state, err, c.want)
		}
	}
}
