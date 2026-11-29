package launchpad

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// WindowsTarget carries the initiating token's identity across UAC. The
// elevated probe resolves its SID via Windows, never trusting a home path or
// login name serialized by the caller.
type WindowsTarget struct {
	SID   string `json:"sid"`
	Admin bool   `json:"admin"`
}

type windowsTargetContextKey struct{}

func WithWindowsTarget(ctx context.Context, target *WindowsTarget) context.Context {
	if target == nil {
		return ctx
	}
	return context.WithValue(ctx, windowsTargetContextKey{}, *target)
}

var localUserSID = regexp.MustCompile(`^S-1-5-21-(?:[0-9]{1,10}-){3}[0-9]{1,10}$`)

func (target WindowsTarget) Validate() error {
	if !localUserSID.MatchString(target.SID) {
		return fmt.Errorf("invalid Windows target user SID")
	}
	return nil
}

type resolvedWindowsTarget struct {
	Name string
	Home string
	WindowsTarget
}

// Match User is an OpenSSH pattern list, not just a string. Keep the generated
// Match literal: no glob, comments, comma, or connection-test separators.
func validWindowsMatchUser(name string) bool {
	return name != "" && len(name) <= 128 && strings.TrimSpace(name) == name &&
		!strings.ContainsFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !strings.ContainsRune(" ._-", r)
		})
}

func windowsMatchUser(name string) string {
	return strings.ToLower(name)
}

func authorizedKeysPath(snapshot Snapshot) (string, error) {
	if snapshot.SSHAuthorizedKeysFile != "" {
		return snapshot.SSHAuthorizedKeysFile, nil
	}
	if snapshot.windowsTarget != nil {
		return filepath.Join(snapshot.windowsTarget.Home, ".ssh", "authorized_keys"), nil
	}
	home, err := targetUserHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "authorized_keys"), nil
}
