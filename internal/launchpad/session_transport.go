package launchpad

import (
	"os"
	"runtime"
)

// CurrentSessionIsSSH reports SSH evidence for callers that forward revoke
// options across elevation. Revoke also checks its own current session.
func CurrentSessionIsSSH() bool { return detectSessionTransport() == "ssh" }

func detectSessionTransport() string {
	return sessionTransport(os.Getenv, runtime.GOOS == "linux", os.Getppid(), readLinuxProcessStat)
}

func sessionTransport(getenv func(string) string, linux bool, parent int, readStat func(int) (string, error)) string {
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_CLIENT") != "" || getenv("SSH_TTY") != "" {
		return "ssh"
	}
	if linux {
		remote, complete := linuxSSHAncestor(parent, readStat)
		// sudo normally strips SSH_*; if we cannot inspect the full ancestry,
		// don't treat an unclassified sudo invocation as a safe local session.
		if remote || (!complete && (getenv("SUDO_UID") != "" || getenv("SUDO_COMMAND") != "")) {
			return "ssh"
		}
	}
	if getenv("WT_SESSION") != "" {
		return "terminal"
	}
	return "local"
}
