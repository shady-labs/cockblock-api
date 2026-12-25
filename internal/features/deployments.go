package features

import (
	"regexp"
	"strings"
	"time"

	"github.com/shady-labs/cockblock-api/internal/postgres"
)

var environmentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var commitRef = regexp.MustCompile(`^[a-fA-F0-9]{6,64}$`)

func (q *request) deployments() (result, error) {
	if q.path != "/v1/deployments" {
		return result{}, missing
	}
	switch q.method {
	case "GET":
		return q.list(postgres.DeploymentHistory)
	case "POST":
		env := q.text("environment", 64, nil)
		ref := q.text("commit", 64, nil)
		if q.err != nil {
			return result{}, q.err
		}
		if !environmentName.MatchString(env) || !commitRef.MatchString(ref) {
			return result{}, bad("Enter an environment name and a 6–64 character hexadecimal commit hash.")
		}
		event, err := q.one(`INSERT INTO overline.deployments(workspace,id,environment,commit_ref,created)
    VALUES($1,$2,$3,$4,$5) RETURNING id,environment,commit_ref AS "commit",created`, uuid(), env, strings.ToLower(ref), time.Now().UnixMilli())
		if err != nil {
			return result{}, err
		}
		err = q.trimReleases()
		return result{201, event}, err
	}
	return result{}, missing
}

func (q *request) trimReleases() error {
	return q.exec(`DELETE FROM overline.deployments WHERE workspace=$1 AND id IN (
    SELECT id FROM overline.deployments WHERE workspace=$1 ORDER BY created DESC,id OFFSET 500)`)
}
