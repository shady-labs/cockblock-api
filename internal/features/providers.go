package features

import (
	"crypto/hmac"
	"crypto/sha1" // Vercel's webhook signature protocol
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The provider signs both identifiers. Only operator configuration selects the tenant.
type deploymentBinding struct{ Provider, Account, Project, Workspace, Secret string }
type release struct {
	source, environment, revision string
	created                       int64
}

var providerID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,100}$")

func verifyRelease(provider string, h http.Header, data []byte, bindings []deploymentBinding, now time.Time) (string, release, int) {
	var account, project string
	var d release
	bad := func(code int) (string, release, int) { return "", release{}, code }
	switch provider {
	case "github":
		var e struct {
			Installation, Repository struct{ ID int64 }
			Deployment               struct {
				ID               int64
				SHA, Environment string
			}
			Status struct {
				State   string
				Created time.Time `json:"created_at"`
			} `json:"deployment_status"`
		}
		if json.Unmarshal(data, &e) != nil || e.Installation.ID <= 0 || e.Repository.ID <= 0 || e.Deployment.ID <= 0 || h.Get("X-GitHub-Event") != "deployment_status" {
			return bad(400)
		}
		account = strconv.FormatInt(e.Installation.ID, 10)
		project = strconv.FormatInt(e.Repository.ID, 10)
		if e.Status.State == "success" {
			d = release{strconv.FormatInt(e.Deployment.ID, 10), e.Deployment.Environment, e.Deployment.SHA, e.Status.Created.UnixMilli()}
		}
	case "vercel":
		var e struct {
			Type      string
			CreatedAt int64
			Payload   struct {
				Team, Project struct{ ID string }
				Target        string
				Deployment    struct {
					ID   string
					Meta struct{ GithubCommitSha, GitlabCommitSha, BitbucketCommitSha string }
				}
			}
		}
		if json.Unmarshal(data, &e) != nil {
			return bad(400)
		}
		p := e.Payload
		account = p.Team.ID
		project = p.Project.ID
		if e.Type == "deployment.succeeded" {
			if p.Target == "" {
				p.Target = "preview"
			}
			m := p.Deployment.Meta
			d = release{p.Deployment.ID, p.Target, firstSHA(m.GithubCommitSha, m.GitlabCommitSha, m.BitbucketCommitSha), e.CreatedAt}
		}
	default:
		return bad(404)
	}
	if !providerID.MatchString(account) || !providerID.MatchString(project) {
		return bad(400)
	}
	var slug string
	for _, b := range bindings {
		if b.Provider != provider || b.Account != account || b.Project != project {
			continue
		}
		if slug != "" || b.Workspace == "" || len(b.Secret) < 16 {
			return bad(403)
		}
		name, prefix, hash := "X-Hub-Signature-256", "sha256=", sha256.New
		if provider == "vercel" {
			name, prefix, hash = "X-Vercel-Signature", "", sha1.New
		}
		raw, ok := strings.CutPrefix(h.Get(name), prefix)
		sig, err := hex.DecodeString(raw)
		mac := hmac.New(hash, []byte(b.Secret))
		mac.Write(data)
		if !ok || err != nil || len(h.Values(name)) != 1 || !hmac.Equal(mac.Sum(nil), sig) {
			return bad(403)
		}
		slug = b.Workspace
	}
	if slug == "" {
		return bad(403)
	}
	if d == (release{}) {
		return bad(204)
	}
	if !providerID.MatchString(d.source) || !commitRef.MatchString(d.revision) || !environmentName.MatchString(d.environment) || d.created <= 0 || d.created > now.Add(5*time.Minute).UnixMilli() {
		return bad(400)
	}
	d.source = provider + ":" + project + ":" + d.source
	return slug, d, 200
}

func firstSHA(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
func ProviderHook(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	var bindings []deploymentBinding
	if r.Method != "POST" || json.Unmarshal([]byte(os.Getenv("DOWNBAD_DEPLOYMENT_BINDINGS")), &bindings) != nil || len(bindings) == 0 {
		w.WriteHeader(404)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	slug, d, status := verifyRelease(strings.TrimPrefix(r.URL.EscapedPath(), "/hooks/deployments/"), r.Header, data, bindings, time.Now())
	if status != 200 {
		w.WriteHeader(status)
		return
	}
	err = pgx.BeginFunc(r.Context(), pool, func(tx pgx.Tx) error {
		q := request{ctx: r.Context(), tx: tx, slug: slug}
		if err := q.exec(`INSERT INTO overline.deployments(workspace,id,environment,commit_ref,created) VALUES($1,$2,$3,$4,$5) ON CONFLICT(workspace,id) DO NOTHING`, d.source, d.environment, strings.ToLower(d.revision), d.created); err != nil {
			return err
		}
		return q.trimReleases()
	})
	if err != nil {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(204)
}
