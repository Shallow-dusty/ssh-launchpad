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
	account, err := user.Current()
	if name := strings.TrimSpace(os.Getenv("SUDO_USER")); os.Geteuid() == 0 && name != "" {
		account, err = user.Lookup(name)
		if err != nil {
			return name, false
		}
	}
	if err != nil {
		return "", false
	}
	if account.Uid == "0" {
		return account.Username, true
	}
	ids, err := account.GroupIds()
	if err == nil {
		for _, id := range ids {
			group, err := user.LookupGroupId(id)
			if err == nil && (group.Name == "admin" || group.Name == "sudo" || group.Name == "wheel") {
				return account.Username, true
			}
		}
	}
	return account.Username, false
}
