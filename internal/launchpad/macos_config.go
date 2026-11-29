package launchpad

import (
	"fmt"
	"path/filepath"
	"strconv"
)

const macDropInHeader = "# Managed by ssh-launchpad"

func macOSDropInCommands(config string, profile Profile, sshd string) ([]string, []string) {
	base := filepath.Dir(config)
	dir := filepath.Join(base, "sshd_config.d")
	dropin := filepath.Join(dir, macDropInName)
	// The stock Include glob matches every file in the directory. Backup
	// copies, markers and the staging file must stay outside that glob.
	backup := filepath.Join(base, ".ssh-launchpad-dropin-"+backupStamp())
	prelude := fmt.Sprintf("set -eu; dir=%s; dropin=%s; backup=%s; guard() { "+
		"if [ -L \"$dir\" ] || [ -L \"$dropin\" ] || [ -L \"$backup\" ] || [ -L \"$backup.created\" ]; then exit 1; fi; }; guard; ",
		shQuote(dir), shQuote(dropin), shQuote(backup))
	restore := `if [ -f "$backup" ]; then mv -f "$backup" "$dropin"; elif [ -f "$backup.created" ]; then rm -f "$dropin" "$backup.created"; fi; rm -f "$backup.tmp"; `
	apply := prelude + "config=" + shQuote(config) + `; if [ ! -f "$config" ] || [ -L "$config" ]; then exit 1; fi; ` +
		`awk -v pattern="$dir/*" 'tolower($1) == "include" {for (i=2; i<=NF && $i !~ /^#/; i++) if ($i==pattern) found=1} END{exit !found}' "$config" || { echo 'sshd_config has no supported Include for the managed drop-in' >&2; exit 1; }; ` +
		`if [ -e "$backup" ] || [ -e "$backup.created" ] || [ -e "$backup.tmp" ] || [ -L "$backup.tmp" ]; then exit 1; fi; ` +
		`if [ ! -d "$dir" ]; then mkdir -m 755 "$dir"; fi; ` +
		`if [ -e "$dropin" ]; then [ -f "$dropin" ] && [ "$(head -n 1 "$dropin")" = ` + shQuote(macDropInHeader) + ` ] || { echo 'Unmanaged sshd drop-in at the reserved path' >&2; exit 1; }; cp -p "$dropin" "$backup.tmp"; mv "$backup.tmp" "$backup"; else (set -C; : > "$backup.created"); fi; ` +
		`tmp=; recover() { code=$?; trap - EXIT HUP INT TERM; if [ -n "$tmp" ]; then rm -f "$tmp"; fi; ` + restore + `exit "$code"; }; trap recover EXIT; trap 'exit 1' HUP INT TERM; ` +
		`tmp="$(mktemp "$backup.write.XXXXXX")"; `
	block := macDropInHeader + "\nPasswordAuthentication " + yesNo(profile.SSH.PasswordAuthentication) +
		"\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\n"
	apply += `printf %s ` + shQuote(block) + ` > "$tmp"; chmod 644 "$tmp"; mv -f "$tmp" "$dropin"; `
	if sshd == "/usr/sbin/sshd" {
		// Remote Login can be disabled on a fresh host. OpenSSH's -A
		// initializes only missing host keys before the config syntax test.
		apply += "/usr/bin/ssh-keygen -A; "
	}
	apply += shQuote(sshd) + ` -t -f "$config"; effective="$(` + shQuote(sshd) + ` -T -f "$config")"; ` +
		`printf '%s\n' "$effective" | awk -v port=` + strconv.Itoa(profile.SSH.Port) + ` -v password=` + yesNo(profile.SSH.PasswordAuthentication) +
		` '$1=="port" {n++; p=$2} $1=="passwordauthentication" {a=$2} $1=="kbdinteractiveauthentication" {k=$2} $1=="pubkeyauthentication" {u=$2} END {exit !(n==1 && p==port && a==password && k=="no" && u=="yes")}' || { echo 'Existing sshd policy overrides the managed drop-in; restored prior state' >&2; exit 1; }; trap - EXIT HUP INT TERM`
	// launchd accepts each connection through the stock socket and starts a
	// fresh sshd; no daemon restart is needed to adopt the drop-in.
	return unixCommand(apply), unixCommand(prelude + restore)
}
