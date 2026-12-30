#!/bin/sh
# Keep the whole installer in one command so a truncated script won't run.
(
set -eu
umask 077
die() { printf 'PulseDash: %s\n' "$*" >&2; exit 1; }

case "$(uname -s)/$(uname -m)" in
  Darwin/arm64|Darwin/x86_64) asset=pulse-macos ;;
  Linux/x86_64|Linux/amd64)   asset=pulse-linux-x64 ;;
  Linux/aarch64|Linux/arm64)  asset=pulse-linux-arm64 ;;
  *) die "Expected macOS or Linux on x64 or ARM64." ;;
esac

# Pinned by scripts/release.py. Never mix binaries from different releases.
version='1.2.0'
case "$asset" in
  pulse-macos) expected='105684f3a22ed9eeca4a8369f105c902d32b917e463be19044af15f5fe12abeb' ;;
  pulse-linux-x64) expected='e3509c3ce4da9349e8bd30c942c36e834e3c29995eb4fa55199826612c1298df' ;;
  pulse-linux-arm64) expected='7b8bf1253b3f483c68e5feced5e46cf728888859abbb262eae88cff9e896a174' ;;
esac
url="https://github.com/sushiramenboi/PulseDash/releases/download/v$version/$asset"

if command -v sha256sum >/dev/null 2>&1; then
  checksum() { sha256sum < "$1"; }
elif command -v shasum >/dev/null 2>&1; then
  checksum() { shasum -a 256 < "$1"; }
else
  die "Install sha256sum or shasum to verify the download."
fi
digest() {
  sum=$(checksum "$1") || die "Cannot read $1."
  printf '%s' "${sum%% *}"
}

case "${HOME:-}" in /*) ;; *) die "HOME must be an absolute path." ;; esac
bin="$HOME/.local/bin"
target="$bin/pulse"
receipt="$bin/.pulsedash.sha256"
existing=$(command -v pulse || :)
if [ -n "$existing" ] && [ "$existing" != "$target" ]; then
  die "Another pulse command is already on PATH at $existing. Resolve the name conflict first."
fi
for file in "$target" "$receipt"; do
  if [ -L "$file" ] || { [ -e "$file" ] && [ ! -f "$file" ]; }; then
    die "Refusing to replace $file."
  fi
done
current=''
if [ -f "$target" ]; then
  current=$(digest "$target")
  if [ "$current" != "$expected" ]; then
    [ -f "$receipt" ] && [ "$(cat "$receipt")" = "$current" ] ||
      die "Refusing to replace an unrelated or modified file at $target."
  fi
fi

# Stage on the destination filesystem. Failed downloads leave the old copy intact.
mkdir -p "$bin"
tmp=$(mktemp -d "$bin/.pulsedash.XXXXXXXX")
trap 'rm -f "$tmp/pulse" "$tmp/receipt"; rmdir "$tmp" 2>/dev/null || :' EXIT
trap 'exit 1' HUP INT TERM
if [ "$current" != "$expected" ] || [ ! -x "$target" ]; then
  printf 'Downloading PulseDash %s (%s)\n' "$version" "$asset"
  curl -q -fsSL --proto '=https' --proto-redir '=https' --retry 3 \
    --connect-timeout 15 --max-time 180 --output "$tmp/pulse" "$url"
  [ "$(digest "$tmp/pulse")" = "$expected" ] || die "SHA-256 mismatch. Nothing installed."
  chmod 755 "$tmp/pulse"
  mv -f "$tmp/pulse" "$target"
fi
printf '%s\n' "$expected" > "$tmp/receipt"
mv -f "$tmp/receipt" "$receipt"

add_path() {
  profile=$1
  if [ -L "$profile" ] || { [ -e "$profile" ] && [ ! -f "$profile" ]; }; then
    printf 'Skipped %s. Add %s to PATH manually.\n' "$profile" "$bin" >&2
  elif ! grep -Fqs '# PulseDash user bin' "$profile"; then
    printf '\n%s\n%s\n' '# PulseDash user bin' \
      'case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac' >> "$profile"
    printf 'Added %s to PATH in %s\n' "$bin" "$profile"
  fi
}

case ":${PATH:-}:" in
  *":$bin:"*) ;;
  *)
    case "${SHELL:-/bin/bash}" in
      */zsh) add_path "${ZDOTDIR:-$HOME}/.zshrc" ;;
      */bash)
        add_path "$HOME/.bashrc"
        if [ -f "$HOME/.bash_profile" ]; then add_path "$HOME/.bash_profile"
        elif [ -f "$HOME/.bash_login" ]; then add_path "$HOME/.bash_login"
        else add_path "$HOME/.profile"; fi ;;
      */sh|*/dash|*/ksh) add_path "$HOME/.profile" ;;
      *) printf 'For future terminals, add %s to your PATH.\n' "$bin" ;;
    esac
    ;;
esac
printf 'Installed PulseDash %s at %s\nRun pulse to start or pulse local to monitor this computer.\n' "$version" "$target"
)
