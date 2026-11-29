#!/bin/sh
# Print a private directory containing the verified upstream binary. Does not
# modify the system package database or replace an existing installation.
set -eu
version=v0.11.0
arch=$(uname -m)
case "$arch" in
    x86_64) sha=8c3be12b05d5c177a04c29e3c78ce89ac86f1595681cab149b65b97c4e227198 ;;
    aarch64) sha=12b331c1d2db6b9eb13cfca64306b1b157a86eb69db83023e261eaa7e7c14588 ;;
    *) echo "No pinned Linux ShellCheck for $arch" >&2; exit 1 ;;
esac
[ "$(uname -s)" = Linux ] || { echo 'Linux only' >&2; exit 1; }
dir=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/launchpad-shellcheck.XXXXXX")
cd "$dir"
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --retry 2 \
    "https://github.com/koalaman/shellcheck/releases/download/$version/shellcheck-$version.linux.$arch.tar.xz" -o tool.tar.xz
printf '%s  tool.tar.xz\n' "$sha" | sha256sum --check --status
tar -xJf tool.tar.xz --strip-components=1 "shellcheck-$version/shellcheck"
rm tool.tar.xz
printf '%s\n' "$dir"
