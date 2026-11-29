#!/bin/sh
set -eu

# Download this script from the SSH Launchpad release before running it.
# Installer diagnostics use stderr; CLI stdout and argument boundaries survive.
umask 077
version="${SSH_LAUNCHPAD_VERSION:-1.0.0}"
base="${SSH_LAUNCHPAD_BASE_URL:-https://github.com/Shallow-dusty/ssh-launchpad/releases/download}"
fixtures="${SSH_LAUNCHPAD_RELEASE_DIR:-}"

fail() { printf '%s\n' "$1" >&2; exit 8; }
case "$version" in *[!0-9A-Za-z.-]*|'') fail 'Invalid release version' ;; esac
printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || fail 'Invalid release version'
case "$(uname -s)" in Linux) os=Linux ;; Darwin) os=macOS ;; *) fail 'Only Linux and macOS are supported by install.sh' ;; esac
case "$(uname -m)" in x86_64|amd64) arch=x64 ;; aarch64|arm64) arch=ARM64 ;; *) fail 'Unsupported architecture' ;; esac

bundle="SSH-Launchpad_${version}_${os}_${arch}_Portable"
name="$bundle.tar.gz"
path="$bundle/ssh-launchpad"
tmp="$(mktemp -d "${TMPDIR:-/tmp}/slp-install.XXXXXXXX")"
trap 'rm -rf "$tmp"' EXIT
trap 'exit 8' HUP INT TERM

download() {
    case "$1" in https://*) ;; *) fail 'Release downloads require HTTPS' ;; esac
    curl --disable --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
      --connect-timeout 10 --max-time 180 --max-filesize "$3" --retry 2 --output "$2" "$1"
}

if [ -n "$fixtures" ]; then
    [ -f "$fixtures/$name" ] && [ -f "$fixtures/SHA256SUMS" ] || fail 'Offline release or SHA256SUMS is missing'
    cp "$fixtures/$name" "$tmp/$name"
    cp "$fixtures/SHA256SUMS" "$tmp/SHA256SUMS"
else
    download "${base%/}/v$version/SHA256SUMS" "$tmp/SHA256SUMS" 1048576 || fail 'Could not download SHA256SUMS'
    download "${base%/}/v$version/$name" "$tmp/$name" 268435456 || fail 'Could not download the platform archive'
fi

expected="$(LC_ALL=C awk -v asset="$name" '
  { candidate = $2; sub(/^\*/, "", candidate); sub(/\r$/, "", candidate); if (candidate == asset) { fingerprint = $1; count++ } }
  END { if (count != 1 || length(fingerprint) != 64 || fingerprint !~ /^[[:xdigit:]]+$/) exit 1; print tolower(fingerprint) }
' "$tmp/SHA256SUMS")" || fail 'Expected one SHA-256 entry for this archive'

if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$tmp/$name" | awk '{print $1}')"
else
    actual="$(shasum -a 256 "$tmp/$name" | awk '{print $1}')"
fi
[ "$expected" = "$actual" ] || fail 'Release archive SHA-256 mismatch'

# Extract only the package's exact binary to stdout. Tar cannot create a
# symlink, hard link or attacker-selected pathname in the staging directory.
tar -tzf "$tmp/$name" > "$tmp/toc" || fail 'Could not read release archive'
[ "$(grep -Fxc "$path" "$tmp/toc" || true)" = 1 ] || fail 'Expected exactly one SSH Launchpad binary'
tar -xOzf "$tmp/$name" "$path" > "$tmp/ssh-launchpad" || fail 'Could not extract SSH Launchpad'
[ -s "$tmp/ssh-launchpad" ] || fail 'Archive did not contain a regular binary'
chmod 0700 "$tmp/ssh-launchpad"
"$tmp/ssh-launchpad" "$@"
