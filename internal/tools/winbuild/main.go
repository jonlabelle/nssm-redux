package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jonlabelle/nssm-redux/internal/versioninfo"
)

const versionVariable = "github.com/jonlabelle/nssm-redux/internal/cli.Version"

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	var (
		source          string
		output          string
		arch            string
		version         string
		versionInfoPath string
	)

	flag.StringVar(&source, "source", "./cmd/nssmr", "Go package path for the Windows build")
	flag.StringVar(&output, "out", "", "output executable path")
	flag.StringVar(&arch, "arch", "", "target Windows architecture")
	flag.StringVar(&version, "version", "dev", "application version to embed")
	flag.StringVar(&versionInfoPath, "versioninfo", "", "path to the VERSIONINFO JSON config")
	flag.Parse()

	if output == "" {
		return errors.New("missing required -out argument")
	}
	if arch == "" {
		return errors.New("missing required -arch argument")
	}

	machine, err := versioninfo.MachineForGOARCH(arch)
	if err != nil {
		return err
	}

	cfg, err := versioninfo.LoadConfig(versionInfoPath)
	if err != nil {
		return err
	}
	cfg.ApplyDefaults(version, filepath.Base(output))
	warnings, err := cfg.FixedVersionWarnings()
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		_, _ = fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}

	resourceObject, err := versioninfo.Generate(cfg, machine)
	if err != nil {
		return err
	}

	sourceDir, err := resolvePackageDir(source)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	resourcePath := filepath.Join(sourceDir, fmt.Sprintf("zz_versioninfo_windows_%s.syso", arch))
	if err := os.WriteFile(resourcePath, resourceObject, 0o644); err != nil {
		return fmt.Errorf("write generated version resource %q: %w", resourcePath, err)
	}
	defer func() {
		_ = os.Remove(resourcePath)
	}()

	ldflags := fmt.Sprintf("-s -w -X %s=%s", versionVariable, version)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", ldflags, "-o", output, source)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"CGO_ENABLED=0",
		"GOOS=windows",
		"GOARCH="+arch,
	)

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build failed: %w", err)
	}

	return nil
}

func resolvePackageDir(source string) (string, error) {
	cmd := exec.Command("go", "list", "-f", "{{.Dir}}", source)
	output, err := cmd.Output()
	if err != nil {
		stderr := ""
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			stderr = strings.TrimSpace(string(exitError.Stderr))
		}
		if stderr != "" {
			return "", fmt.Errorf("resolve package directory for %q: %w\n%s", source, err, stderr)
		}
		return "", fmt.Errorf("resolve package directory for %q: %w", source, err)
	}

	dir := strings.TrimSpace(string(output))
	if dir == "" {
		return "", fmt.Errorf("resolve package directory for %q: empty result", source)
	}

	return dir, nil
}
