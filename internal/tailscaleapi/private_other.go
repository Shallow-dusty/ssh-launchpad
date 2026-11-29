//go:build !windows

package tailscaleapi

func checkWindowsPrivateFile(string) error { return nil }
