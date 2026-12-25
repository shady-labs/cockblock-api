// Command build packages the API, then gates production promotion.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func compile(output string) error {
	build := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-o", output, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	build.Stderr = os.Stderr
	return build.Run()
}

func run() error {
	output := os.Getenv("VERCEL_OUTPUT_FILE")
	if output == "" {
		output = "server"
	}
	binary, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	files, err := load("supabase")
	if err != nil {
		return err
	}
	production, err := gate(os.Getenv)
	if err != nil {
		return err
	}
	if err = compile(binary); err != nil {
		return err
	}
	if !production {
		fmt.Println("Migration checks complete: validation only")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	db, err := postgres.Open(ctx, os.Getenv("SUPABASE_MIGRATION_URL"), os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		return err
	}
	applied, err := migrate(ctx, db, files)
	db.Close()
	if err != nil {
		return err
	}
	fmt.Println("New migrations applied", applied)
	fmt.Println("Migration checks complete: production")
	check, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	cmd := exec.CommandContext(check, binary, "--check-runtime")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func main() {
	if run() != nil {
		// Database errors can contain SQL, credentials and tenant data.
		fmt.Fprintln(os.Stderr, "Build, migration or runtime check failed. Release stopped.")
		os.Exit(1)
	}
}
