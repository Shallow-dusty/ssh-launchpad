//go:build windows

package launchpad

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func nativeWindowsProgramFiles() string {
	path, _ := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	return path
}

func targetUserHome() (string, error) {
	return os.UserHomeDir()
}

func targetUserIdentity() (string, bool) {
	target, err := resolveWindowsTarget(context.Background())
	if err != nil {
		return "", false
	}
	return target.Name, target.Admin
}

func CurrentWindowsTarget() (*WindowsTarget, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("identify initiating Windows user: %w", err)
	}
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, err
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return nil, err
	}
	target := &WindowsTarget{SID: user.User.Sid.String()}
	for _, group := range groups.AllGroups() {
		// A split-token administrator has the SID even when that SID is
		// deny-only in the unelevated token.
		if group.Sid != nil && group.Sid.Equals(admin) {
			target.Admin = true
			break
		}
	}
	return target, target.Validate()
}

func resolveWindowsTarget(ctx context.Context) (*resolvedWindowsTarget, error) {
	target, present := ctx.Value(windowsTargetContextKey{}).(WindowsTarget)
	if !present {
		current, err := CurrentWindowsTarget()
		if err != nil {
			return nil, err
		}
		target = *current
	}
	if err := target.Validate(); err != nil {
		return nil, err
	}
	sid, err := windows.StringToSid(target.SID)
	if err != nil {
		return nil, err
	}
	name, domain, kind, err := sid.LookupAccount("")
	host, hostErr := os.Hostname()
	if err != nil || hostErr != nil || kind != windows.SidTypeUser || !strings.EqualFold(domain, host) || !validWindowsMatchUser(name) {
		return nil, fmt.Errorf("SSH onboarding requires an unambiguous local Windows login for the initiating user")
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\`+sid.String(), registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil, fmt.Errorf("read Windows target profile registration: %w", err)
	}
	defer key.Close()
	home, kind, err := key.GetStringValue("ProfileImagePath")
	if err == nil && kind == registry.EXPAND_SZ {
		home, err = registry.ExpandString(home)
	}
	home = filepath.Clean(home)
	if err != nil || !windowsLocalAbsolute.MatchString(strings.ReplaceAll(home, `\`, "/")) || home == filepath.VolumeName(home)+`\` {
		return nil, fmt.Errorf("target account has no registered local Windows profile directory")
	}
	return &resolvedWindowsTarget{Name: windowsMatchUser(name), Home: home, WindowsTarget: target}, nil
}
