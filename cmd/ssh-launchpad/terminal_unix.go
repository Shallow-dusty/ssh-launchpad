//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
	"strings"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func configureTerminal() func() { return func() {} }

func systemLanguage() language {
	locale := strings.ToLower(os.Getenv("LC_ALL") + " " + os.Getenv("LANG"))
	if strings.Contains(locale, "zh") && (strings.Contains(locale, "utf-8") || strings.Contains(locale, "utf8")) {
		return langZH
	}
	return langEN
}

func elevateAndApply(profile launchpad.Profile, options launchpad.ApplyOptions, lang language) (bool, int, error) {
	return executeElevatedRequest(profile, options, lang, false)
}

func sudoWithoutPrompt(ctx context.Context) bool {
	return exec.CommandContext(ctx, "sudo", "-n", "true").Run() == nil
}

func invokeElevated(ctx context.Context, executable, requestPath, digest string, nonInteractive bool) error {
	args := []string{executable, "__elevated-apply", "--request", requestPath, "--sha256", digest}
	if nonInteractive {
		args = append([]string{"-n"}, args...)
	}
	// #nosec G702 -- executable comes from os.Executable, requestPath is a
	// freshly created protocol file, and values are passed as separate argv.
	cmd := exec.CommandContext(ctx, "sudo", args...)
	if !nonInteractive {
		cmd.Stdin = os.Stdin
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}
