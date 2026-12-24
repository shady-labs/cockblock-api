package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Vercel bundles the assembled script at build time. Local source builds read
// the same six allowlisted files from the repository root.
var bundledInstaller string

func Installer() (string, error) {
	if bundledInstaller != "" {
		return bundledInstaller, nil
	}
	template, err := os.ReadFile("agent/install.sh")
	if err != nil {
		return "", err
	}
	var inputs []string
	for _, name := range []string{"Dockerfile", "go.mod", "report.go", "services.go", "main.go"} {
		source, err := os.ReadFile(filepath.Join("agent", name))
		if err != nil {
			return "", err
		}
		inputs = append(inputs, fmt.Sprintf("cat > \"$build/%s\" <<'OVERLINE_EOF'\n%s\nOVERLINE_EOF", name, source))
	}
	return strings.Replace(string(template), "# BUILD_INPUTS", strings.Join(inputs, "\n"), 1), nil
}
