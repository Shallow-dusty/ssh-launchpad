package launchpad

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func readLinuxProcessStat(pid int) (string, error) {
	// #nosec G304 -- pid is a positive integer from the kernel process tree.
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	return string(data), err
}

// linuxSSHAncestor only reads process metadata, never argv or environments.
// No commands, shell, or PATH lookup are involved, including under sudo.
func linuxSSHAncestor(pid int, readStat func(int) (string, error)) (remote, complete bool) {
	for depth := 0; depth < 128 && pid > 1; depth++ {
		stat, err := readStat(pid)
		if err != nil {
			return false, false
		}
		// /proc/<pid>/stat: pid (comm) state ppid ... . comm can contain spaces
		// and parentheses, so the final ')' delimits the name.
		start, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
		if start < 0 || start >= end || strings.TrimSpace(stat[:start]) != strconv.Itoa(pid) {
			return false, false
		}
		switch stat[start+1 : end] {
		case "sshd", "sshd-session", "sshd-auth", "dropbear", "tailscaled":
			return true, true
		}
		fields := strings.Fields(stat[end+1:])
		if len(fields) < 2 {
			return false, false
		}
		parent, err := strconv.Atoi(fields[1])
		if err != nil || parent <= 0 || parent == pid {
			return false, false
		}
		pid = parent
	}
	return false, pid == 1
}
