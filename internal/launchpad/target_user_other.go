//go:build !windows

package launchpad

import (
	"context"
	"errors"
	"os"
	"os/user"
	"strings"
)

func nativeWindowsProgramFiles() string { return "" }

func CurrentWindowsTarget() (*WindowsTarget, error) { return nil, nil }

func resolveWindowsTarget(context.Context) (*resolvedWindowsTarget, error) {
	return nil, errors.New("cannot resolve the Windows target identity")
}

func targetUserHome() (string, error) {
	if os.Geteuid() == 0 {
		if sudoUser := strings.TrimSpace(os.Getenv("SUDO_USER")); sudoUser != "" && sudoUser != "root" {
			account, err := user.Lookup(sudoUser)
			if err == nil && account.HomeDir != "" {
				return account.HomeDir, nil
			}
		}
	}
	return os.UserHomeDir()
}

func targetUserIdentity() (string, bool) {
	name := strings.TrimSpace(os.Getenv("SUDO_USER"))
	if name == "" {
		if account, err := user.Current(); err == nil {
			name = account.Username
		}
	}
	return name, os.Geteuid() == 0
}
