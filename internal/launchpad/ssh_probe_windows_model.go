package launchpad

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
)

// The service registration is authoritative. PATH may still point to the
// capability binary while SCM starts an MSI binary (or a different config).
const windowsSSHServiceQuery = `$ErrorActionPreference='Stop'; [Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); $s=Get-CimInstance Win32_Service -Filter "Name='sshd'" -ErrorAction Stop; $listeners=@(); $checked=$false; if($s){try{$listeners=@(Get-NetTCPConnection -State Listen -ErrorAction Stop | Select-Object LocalPort,OwningProcess); $checked=$true}catch{}}; [pscustomobject]@{installed=[bool]$s;running=($s.State -eq 'Running');startPolicy=$s.StartMode;pathName=[string]$s.PathName;expandedPathName=[Environment]::ExpandEnvironmentVariables([string]$s.PathName);processId=[int]$s.ProcessId;listeners=$listeners;listenersChecked=$checked}|ConvertTo-Json -Depth 4 -Compress`

type windowsSSHSocket struct {
	LocalPort     int
	OwningProcess int
}

type windowsSSHRegistration struct {
	Installed        bool               `json:"installed"`
	Running          bool               `json:"running"`
	StartPolicy      string             `json:"startPolicy"`
	PathName         string             `json:"pathName"`
	ExpandedPathName string             `json:"expandedPathName"`
	ProcessID        int                `json:"processId"`
	Listeners        []windowsSSHSocket `json:"listeners"`
	ListenersChecked bool               `json:"listenersChecked"`
}

func systemWindowsSSHServer(ctx context.Context, port int) (Capability, ServiceState, int) {
	var registration windowsSSHRegistration
	if err := runJSON(ctx, &registration, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", windowsSSHServiceQuery); err != nil {
		return Capability{}, ServiceState{Name: "sshd", BindingError: "Cannot read Win32_Service registration for sshd; repair the service probe before Apply."}, 0
	}
	roots := []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramW6432")}
	windir := os.Getenv("SystemRoot")
	if windir == "" {
		windir = `C:\Windows`
	}
	config := strings.TrimRight(programDataDir(), `/\`) + `\ssh\sshd_config`
	server, service, listening := windowsSSHServiceEvidence(registration, port, windir, roots, config)
	if server.Path != "" && service.BindingError == "" {
		info, err := os.Stat(server.Path)
		present := err == nil && info.Mode().IsRegular()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			service.BindingError = "Cannot read the registered sshd binary; repair its permissions before Apply."
		}
		server.BinaryExists = &present
	}
	return server, service, listening
}

func windowsSSHServiceEvidence(r windowsSSHRegistration, desiredPort int, windir string, programFiles []string, defaultConfig string) (Capability, ServiceState, int) {
	service := ServiceState{Name: "sshd", Installed: r.Installed, Running: r.Running, StartPolicy: r.StartPolicy, PathName: r.PathName, ProcessID: r.ProcessID, ListenerChecked: r.ListenersChecked}
	server := Capability{Installed: r.Installed}
	if !r.Installed {
		return server, service, 0
	}
	cmd := r.ExpandedPathName
	if cmd == "" {
		cmd = r.PathName
	}
	binary, config, err := parseWindowsSSHRegistration(cmd, windir, programFiles, defaultConfig)
	if err != nil {
		service.BindingError = err.Error()
		return server, service, 0
	}
	server.Path, service.ConfigPath = binary, config
	var ownedPorts []int
	if r.ListenersChecked {
		for _, socket := range r.Listeners {
			owned := r.ProcessID > 0 && socket.OwningProcess == r.ProcessID
			if socket.LocalPort == desiredPort && !owned {
				service.ListenerConflict = true
			}
			if owned && socket.LocalPort > 0 && socket.LocalPort < 65536 {
				ownedPorts = append(ownedPorts, socket.LocalPort)
			}
		}
	}
	if containsInt(ownedPorts, desiredPort) && !service.ListenerConflict {
		service.ListenerOwned = true
		return server, service, desiredPort
	}
	if len(ownedPorts) == 0 {
		return server, service, 0
	}
	sort.Ints(ownedPorts)
	return server, service, ownedPorts[0]
}

// Only the canonical executable with either no arguments or the equivalent
// explicit stock config is supported. Other switches can change effective
// authentication or listening behavior and must be reviewed by the operator.
func parseWindowsSSHRegistration(command, windir string, programFiles []string, defaultConfig string) (binary, config string, err error) {
	binary, rest, ok := takeWindowsServiceArg(command)
	if !ok {
		return "", "", fmt.Errorf("Cannot parse the registered sshd PathName; repair it before Apply.")
	}
	known := sameWindowsServicePath(binary, windir+`\System32\OpenSSH\sshd.exe`)
	for _, root := range programFiles {
		if root == "" {
			continue
		}
		for _, dir := range []string{"OpenSSH", "OpenSSH-Win64", "OpenSSH-WinARM64"} {
			known = known || sameWindowsServicePath(binary, root+`\`+dir+`\sshd.exe`)
		}
	}
	if !known {
		return "", "", fmt.Errorf("The sshd service is bound to an unsupported executable path; repair the registration before Apply.")
	}
	if rest == "" {
		return binary, defaultConfig, nil
	}
	flag, rest, ok := takeWindowsServiceArg(rest)
	if !ok || flag != "-f" {
		return "", "", fmt.Errorf("The sshd service uses unsupported startup options; review its PathName before Apply.")
	}
	config, rest, ok = takeWindowsServiceArg(rest)
	if !ok || rest != "" || !sameWindowsServicePath(config, defaultConfig) {
		return "", "", fmt.Errorf("The sshd service uses a custom or unrecognized -f config; review it before Apply.")
	}
	return binary, defaultConfig, nil
}

func takeWindowsServiceArg(line string) (word, rest string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.ContainsAny(line, "\r\n\x00") {
		return "", "", false
	}
	if line[0] == '"' {
		end := strings.IndexByte(line[1:], '"') + 1
		if end < 2 || (end+1 < len(line) && line[end+1] != ' ' && line[end+1] != '\t') {
			return "", "", false
		}
		return line[1:end], strings.TrimSpace(line[end+1:]), true
	}
	end := strings.IndexAny(line, " \t")
	if end < 0 {
		end = len(line)
	}
	word = line[:end]
	return word, strings.TrimSpace(line[end:]), !strings.ContainsRune(word, '"')
}

var windowsLocalAbsolute = regexp.MustCompile(`^[A-Za-z]:/`)

func sameWindowsServicePath(first, second string) bool {
	normalize := func(value string) string {
		return strings.ReplaceAll(value, `\`, "/")
	}
	first, second = normalize(first), normalize(second)
	return windowsLocalAbsolute.MatchString(first) && path.Clean(first) == first && strings.EqualFold(first, path.Clean(second))
}

func powershellLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// Recheck the service registration in mutation commands after the Apply-time
// re-plan, before touching the policy on disk or starting/restarting sshd.
func windowsSSHBindingGuard(service ServiceState) string {
	if service.PathName == "" {
		return ""
	}
	return `$slpService=Get-CimInstance Win32_Service -Filter "Name='sshd'" -ErrorAction Stop; if(!$slpService -or [string]$slpService.PathName -cne ` + powershellLiteral(service.PathName) + `){throw 'sshd service registration changed; run Plan again'}; `
}
