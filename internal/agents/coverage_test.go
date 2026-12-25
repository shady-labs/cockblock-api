package agents

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestObservationContract(t *testing.T) {
	for _, scenario := range []string{"legacy", "empty", "partial"} {
		raw, err := os.ReadFile("testdata/report-" + scenario + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var data object
		if err = json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		parsed, err := sample(data)
		if err != nil {
			t.Fatal(err)
		}
		services := parsed["services"].(object)
		if scenario == "partial" && (services["dockerComplete"] != false || services["checksComplete"] != false || services["checksIssue"] != "permission") {
			t.Fatal("lost incompleteness")
		}
		if scenario == "empty" && services["dockerComplete"] != true {
			t.Fatal("valid empty observation missed")
		}
		data["services"].(object)["dockerIssue"] = "unsafe"
		if _, err = sample(data); err == nil {
			t.Fatal("accepted unknown issue text")
		}
	}
}

func TestConcurrentRecovery(t *testing.T) {
	dsn := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires a disposable local fixture")
	}
	loc, err := url.Parse(dsn)
	if err != nil || loc.Hostname() != "127.0.0.1" || loc.Path != "/cockblock_go_test" {
		t.Fatal("need loopback fixture")
	}
	ctx := t.Context()
	store, err := postgres.Open(ctx, dsn, os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	slug := "retry-" + uuid.NewString()[:8]
	id := uuid.NewString()
	pool := store.Pool()
	if _, err = pool.Exec(ctx, "INSERT INTO overline.workspaces(slug,name,token_hash,created) VALUES($1,$1,$1,0)", slug); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM overline.workspaces WHERE slug=$1", slug)
	if _, err = pool.Exec(ctx, "INSERT INTO overline.servers(workspace,id,name,token_hash,created,enrollment_digest) VALUES($1,$2,'Host',$2,0,$2)", slug, id); err != nil {
		t.Fatal(err)
	}
	results := make(chan int, 2)
	for range 2 {
		go func() {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/v1/servers/"+id+"/recover", strings.NewReader(`{"expectedName":"Host"}`))
			r.Header.Set("Content-Type", "application/json")
			Server{Pool: pool}.Serve(w, r, slug)
			results <- w.Code
		}()
	}
	a, b := <-results, <-results
	if (a != 204 || b != 409) && (a != 409 || b != 204) {
		t.Fatal("need one winner", a, b)
	}
}
