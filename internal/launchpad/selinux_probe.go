package launchpad

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

func checksSELinuxPort(profile Profile, platform Platform) bool {
	return (platform == PlatformLinux || platform == PlatformWSL) && profile.configuresSSH() && profile.SSH.Port != 22
}

func probeSELinuxPort(ctx context.Context, port int) error {
	return inspectSELinuxPort(port, os.ReadFile, func() ([]byte, error) {
		return runCommand(ctx, 8*time.Second, "semanage", "port", "-l")
	})
}

func inspectSELinuxPort(port int, readFile func(string) ([]byte, error), listPorts func() ([]byte, error)) error {
	enforce, err := readFile("/sys/fs/selinux/enforce")
	if errors.Is(err, os.ErrNotExist) {
		// A missing standard mount alone does not prove SELinux is disabled.
		// The kernel registers selinuxfs when SELinux initializes.
		filesystems, fsErr := readFile("/proc/filesystems")
		if fsErr == nil && procFilesystemsWithoutSELinux(string(filesystems)) {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("SELinux enforcement state could not be read; verify SELinux policy for TCP %d before Apply", port)
	}
	switch strings.TrimSpace(string(enforce)) {
	case "0": // Permissive: SELinux will not deny the bind.
		return nil
	case "1":
	default:
		return fmt.Errorf("SELinux enforcement state could not be interpreted; verify SELinux policy for TCP %d before Apply", port)
	}
	out, err := listPorts()
	if err != nil {
		return fmt.Errorf("SELinux is enforcing and the TCP %d label could not be checked with semanage port -l; ensure that the tool is installed and the port policy is readable: %w", port, err)
	}
	matched := false
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "ssh_port_t" || fields[1] != "tcp" {
			continue
		}
		for _, value := range strings.Split(strings.Join(fields[2:], " "), ",") {
			start, end, _, ok := parsePortSpec(strings.TrimSpace(value))
			if !ok {
				return fmt.Errorf("SELinux ssh_port_t TCP inventory is unreadable; review the port policy before Apply")
			}
			matched = matched || (port >= start && port <= end)
		}
	}
	if !matched {
		return fmt.Errorf("SELinux is enforcing and TCP %d is not listed under ssh_port_t; have an administrator review and configure the port label, or select an approved port, then run Check again", port)
	}
	return nil
}

func procFilesystemsWithoutSELinux(out string) bool {
	out = strings.TrimSpace(out)
	if out == "" {
		return false
	}
	for line := range strings.SplitSeq(out, "\n") {
		fields := strings.Fields(line)
		if (len(fields) != 1 && (len(fields) != 2 || fields[0] != "nodev")) || fields[len(fields)-1] == "selinuxfs" {
			return false
		}
	}
	return true
}
