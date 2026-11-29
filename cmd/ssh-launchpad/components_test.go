package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func TestComponentsListIsMachineReadableWithoutCache(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	var stdout, stderr bytes.Buffer
	code := runComponents(context.Background(), []string{"list", "--platform", "windows/arm64"}, true, &stdout, &stderr)
	var result components.Catalog
	if code != launchpad.ExitOK || json.Unmarshal(stdout.Bytes(), &result) != nil || result.SchemaVersion != 1 ||
		!strings.Contains(stdout.String(), "OpenSSH-ARM64") || strings.Contains(stdout.String(), "OpenSSH-Win64") {
		t.Fatalf("bad catalog output: %d %s %s", code, stdout.String(), stderr.String())
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("catalog list wrote to local state")
	}
}

func TestComponentsCacheRejectsNonInstallerSelectionBeforeCreatingDirectory(t *testing.T) {
	var stdout, stderr bytes.Buffer
	dir := filepath.Join(t.TempDir(), "new-cache")
	code := runComponents(context.Background(), []string{"cache", "--platform", "linux/amd64", "--components", "telemetry", "--dir", dir}, true, &stdout, &stderr)
	if code != launchpad.ExitUnsupported || !strings.Contains(stdout.String(), "no downloadable catalog artifact") {
		t.Fatalf("bad cache usage result: %d %s", code, stdout.String())
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("invalid cache selection changed files: %v", err)
	}
}
