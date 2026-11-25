#!/bin/sh
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# PromptGate installer for Linux and macOS:
#
#   curl -fsSL https://install.promptgate.dev/install.sh | sh
#
# Environment:
#   PROMPTGATE_VERSION         tag to install, e.g. v0.1.0 (default: the
#                              latest, read from version.json)
#   PROMPTGATE_INSTALL_DIR     target directory (default: /usr/local/bin if
#                              writable, else ~/.local/bin)
#   PROMPTGATE_NO_MODIFY_PATH  set to leave shell profiles alone
#   PROMPTGATE_BASE_URL        download root (default: https://install.promptgate.dev)
#   NO_COLOR                   plain output
set -eu

BASE_URL="${PROMPTGATE_BASE_URL:-https://install.promptgate.dev}"
VERSION="${PROMPTGATE_VERSION:-}"

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
	C="$(printf '\033[36m')" G="$(printf '\033[32m')" R="$(printf '\033[31m')"
	B="$(printf '\033[1m')" D="$(printf '\033[2m')" N="$(printf '\033[0m')"
else
	C="" G="" R="" B="" D="" N=""
fi

say() { printf '%s\n' "$*"; }
# The literal ~ is for display only.
# shellcheck disable=SC2088
tilde() { case "$1" in "$HOME"/*) printf '~/%s' "${1#"$HOME"/}" ;; *) printf '%s' "$1" ;; esac; }
ok() { printf '  %s✓%s %s\n' "$G" "$N" "$*"; }
fail() { printf '  %s✗ promptgate install: %s%s\n' "$R" "$*" "$N" >&2; exit 1; }

banner() {
	printf '%s' "$C"
	cat <<'EOF'
  ____                            _    ____       _
 |  _ \ _ __ ___  _ __ ___  _ __ | |_ / ___| __ _| |_ ___
 | |_) | '__/ _ \| '_ ` _ \| '_ \| __| |  _ / _` | __/ _ \
 |  __/| | | (_) | | | | | | |_) | |_| |_| | (_| | ||  __/
 |_|   |_|  \___/|_| |_| |_| .__/ \__|\____|\__,_|\__\___|
                           |_|
EOF
	printf '%s' "$N"
	printf '  %s%s%s %s· the self-hosted AI gateway%s\n' "$B" "${1#v}" "$N" "$D" "$N"
	printf '  %sby Akyros Labs · promptgate.dev%s\n\n' "$D" "$N"
}

detect_platform() {
	case "$(uname -s)" in
		Linux) os=linux ;;
		Darwin) os=darwin ;;
		*) fail "unsupported OS $(uname -s) — on Windows use install.ps1" ;;
	esac
	case "$(uname -m)" in
		x86_64 | amd64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		*) fail "unsupported architecture $(uname -m)" ;;
	esac
}

download() { # url file
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		fail "need curl or wget"
	fi
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		fail "need sha256sum or shasum to verify the download"
	fi
}

# version.json is uploaded last, so the version it names is complete.
latest_version() {
	download "$BASE_URL/version.json" "$tmp/version.json" 2>/dev/null || return 0
	sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' "$tmp/version.json" | head -n 1
}

choose_dir() {
	if [ -n "${PROMPTGATE_INSTALL_DIR:-}" ]; then
		dir="$PROMPTGATE_INSTALL_DIR"
	elif [ -w /usr/local/bin ]; then
		dir=/usr/local/bin
	else
		dir="$HOME/.local/bin"
	fi
	mkdir -p "$dir"
}

# profile prints the startup file of the user's login shell.
profile() {
	case "${SHELL##*/}" in
		zsh) printf '%s' "${ZDOTDIR:-$HOME}/.zshrc" ;;
		bash) if [ "$os" = darwin ]; then printf '%s' "$HOME/.bash_profile"; else printf '%s' "$HOME/.bashrc"; fi ;;
		fish) printf '%s' "${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/promptgate.fish" ;;
		*) printf '%s' "$HOME/.profile" ;;
	esac
}

# add_to_path adds $dir to the shell profile once; this script can't
# change the PATH of the shell that runs it, so it says how to.
add_to_path() {
	case ":$PATH:" in *":$dir:"*) return 0 ;; esac
	# $HOME stays a variable in the profile, so the line survives a
	# renamed home directory.
	case "$dir" in "$HOME"/*) pdir="\$HOME/${dir#"$HOME"/}" ;; *) pdir="$dir" ;; esac
	fresh="export PATH=\"$pdir:\$PATH\""
	if [ -n "${PROMPTGATE_NO_MODIFY_PATH:-}" ]; then
		say "  $(tilde "$dir") is not on your PATH — add: $fresh"
		return 0
	fi
	file="$(profile)"
	case "$file" in *.fish) line="fish_add_path -g \"$pdir\"" ;; *) line="$fresh" ;; esac
	if ! grep -qsF "$line" "$file"; then
		mkdir -p "$(dirname "$file")"
		printf '\n# Added by the PromptGate installer\n%s\n' "$line" >>"$file"
	fi
	ok "Added $(tilde "$dir") to PATH in $(tilde "$file")"
	path_hint="Open a new terminal, or run: ${B}$fresh${N}"
}

main() {
	detect_platform
	name="promptgate-$os-$arch"
	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT INT TERM

	[ -n "$VERSION" ] || VERSION="$(latest_version)"
	[ -n "$VERSION" ] || VERSION=latest
	banner "$VERSION"

	download "$BASE_URL/$VERSION/$name" "$tmp/promptgate" || fail "could not download $BASE_URL/$VERSION/$name"
	download "$BASE_URL/$VERSION/checksums.txt" "$tmp/checksums.txt" || fail "could not download checksums.txt"
	size="$(wc -c <"$tmp/promptgate" | awk '{ printf "%.1f MB", $1 / 1048576 }')"
	ok "Downloaded $name ($size)"

	want="$(awk -v n="$name" '$2 == n { print $1 }' "$tmp/checksums.txt")"
	[ -n "$want" ] || fail "$name is not listed in checksums.txt"
	got="$(sha256_of "$tmp/promptgate")"
	[ "$want" = "$got" ] || fail "checksum mismatch for $name — refusing to install"
	ok "Checksum verified (SHA-256)"

	choose_dir
	chmod 755 "$tmp/promptgate"
	mv "$tmp/promptgate" "$dir/promptgate"
	"$dir/promptgate" version >/dev/null 2>&1 || fail "$dir/promptgate does not run on this machine"
	ok "Installed to $(tilde "$dir/promptgate")"

	path_hint=""
	add_to_path

	say ""
	say "  Next: ${B}promptgate start${N}"
	say "  ${D}The first start sets everything up: six questions, then it runs.${N}"
	if [ -n "$path_hint" ]; then
		say ""
		say "  $path_hint"
	fi
	say ""
}

main "$@"
