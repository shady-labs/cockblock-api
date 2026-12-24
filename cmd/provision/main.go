package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func run(args []string, out io.Writer) error {
	if len(args) < 2 || !regexp.MustCompile("^[a-z][a-z0-9-]{2,39}$").MatchString(args[1]) {
		return fmt.Errorf("invalid workspace")
	}
	mode, slug, name := args[0], args[1], strings.TrimSpace(strings.Join(args[2:], " "))
	if !(mode == "create" && name != "" && len([]rune(name)) <= 80 || mode == "rotate" && len(args) == 2) {
		return fmt.Errorf("invalid arguments")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, e := postgres.Open(ctx, os.Getenv("OVERLINE_DATABASE_URL"), os.Getenv("OVERLINE_DATABASE_CA"))
	if e != nil {
		return e
	}
	defer db.Close()
	var b [32]byte
	rand.Read(b[:])
	key := "ovl_" + base64.RawURLEncoding.EncodeToString(b[:])
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	if mode == "create" {
		_, e = db.Pool().Exec(ctx, "INSERT INTO overline.workspaces (slug,token_hash,name,created) VALUES ($1,$2,$3,$4)", slug, digest, name, time.Now().UnixMilli())
	} else {
		var result string
		e = db.Pool().QueryRow(ctx, "UPDATE overline.workspaces SET token_hash=$1 WHERE slug=$2 RETURNING slug", digest, slug).Scan(&result)
	}
	if e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(map[string]string{"workspace": slug, "apiKey": key})
}

func main() {
	if run(os.Args[1:], os.Stdout) != nil {
		fmt.Fprintln(os.Stderr, "Provisioning failed. Check database, slug and usage: provision create <slug> <name> | rotate <slug>")
		os.Exit(1)
	}
}
