#!/bin/sh
# Installs Schematicx from its GitHub releases, the latest one or SCHEMATICX_VERSION's (such as v0.1.0-rc.1), into
# SCHEMATICX_INSTALL_DIR, by default ~/.local/bin:
#   curl -fsSL https://schematicx.ai/install.sh | sh
# All of the work is in main, called on the last line, so a download cut off part way runs nothing.
set -eu

supported="darwin_amd64, darwin_arm64, linux_amd64, linux_arm64"

say() {
  printf '%s\n' "$*"
}

die() {
  printf 'install.sh: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  if [ -n "$partial" ]; then
    rm -f "$partial"
  fi
  if [ -n "$tmp" ]; then
    rm -rf "$tmp"
  fi
}

detect_platform() {
  kernel=$(uname -s)
  machine=$(uname -m)
  case $kernel in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) die "unsupported system: $kernel $machine; there are downloads for $supported" ;;
  esac
  case $machine in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) die "unsupported system: $kernel $machine; there are downloads for $supported" ;;
  esac
  # A shell under Rosetta reports x86_64 on an Apple chip, where the arm64 program runs natively.
  if [ "$os" = darwin ] && [ "$arch" = amd64 ]; then
    if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
      arch=arm64
    fi
  fi
}

# shell_quote <text>: <text> in single quotes, for a line a person pastes into a shell.
shell_quote() {
  rest=$1
  quoted=
  while :; do
    case $rest in
    *"'"*)
      quoted="$quoted${rest%%"'"*}'\\''"
      rest=${rest#*"'"}
      ;;
    *) break ;;
    esac
  done
  printf "'%s%s'" "$quoted" "$rest"
}

resolve_tag() {
  if [ -n "${SCHEMATICX_VERSION:-}" ]; then
    tag=$SCHEMATICX_VERSION
    return
  fi
  # <releases>/latest redirects to <releases>/tag/<tag> of the latest release, which never is a pre-release.
  url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$releases/latest") ||
    die "could not find the latest release: $releases/latest did not answer"
  case $url in
  */tag/?*) tag=${url##*/tag/} ;;
  *) die "could not find the latest release: $releases/latest led to $url, not to a tag" ;;
  esac
}

download() {
  curl -fsSL -o "$tmp/$1" "$releases/download/$tag/$1" ||
    die "download failed: $releases/download/$tag/$1"
}

verify() {
  want=
  while read -r sum name || [ -n "${sum:-}" ]; do
    if [ "$name" = "$archive" ]; then
      want=$sum
    fi
  done <"$tmp/checksums.txt"
  [ -n "$want" ] || die "no checksum for $archive in $tag's checksums.txt"

  if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum "$tmp/$archive")
  elif command -v shasum >/dev/null 2>&1; then
    got=$(shasum -a 256 "$tmp/$archive")
  else
    die "found neither sha256sum nor shasum to check the download with"
  fi
  got=${got%% *}
  [ "$got" = "$want" ] || die "checksum mismatch for $archive: checksums.txt has $want, the download has $got"
}

main() {
  tmp=
  partial=
  trap cleanup EXIT
  trap 'exit 1' INT TERM

  command -v curl >/dev/null 2>&1 || die "needs curl"
  command -v tar >/dev/null 2>&1 || die "needs tar"

  # SCHEMATICX_RELEASES_URL exists for tests, which serve made-up releases from a local server.
  releases=${SCHEMATICX_RELEASES_URL:-https://github.com/schematicx/schematicx/releases}
  dir=${SCHEMATICX_INSTALL_DIR:-$HOME/.local/bin}

  detect_platform
  resolve_tag
  archive=schematicx_${tag#v}_${os}_${arch}.tar.gz
  say "Installing Schematicx $tag for ${os}_$arch into $dir"

  tmp=$(mktemp -d) || die "could not make a temporary folder"
  download "$archive"
  download checksums.txt
  verify
  tar -xzf "$tmp/$archive" -C "$tmp" schematicx || die "could not unpack schematicx from $archive"

  mkdir -p "$dir" || die "could not make $dir"
  [ ! -d "$dir/schematicx" ] || die "$dir/schematicx is a folder; move it away or set SCHEMATICX_INSTALL_DIR"
  # A rename within one folder replaces the program in one step, so a running copy is never left half written.
  partial=$dir/.schematicx.install.$$
  cp "$tmp/schematicx" "$partial" || die "could not write to $dir"
  chmod 755 "$partial" || die "could not make $partial executable"
  mv -f "$partial" "$dir/schematicx" || die "could not move the program to $dir/schematicx"
  partial=

  version=$("$dir/schematicx" version) || die "installed $dir/schematicx, but it did not run"
  say "$version"
  case ":$PATH:" in
  *":$dir:"*) ;;
  *)
    say "$dir is not in your PATH; add it with:"
    say "  export PATH=$(shell_quote "$dir"):\"\$PATH\""
    ;;
  esac
  say "Next, in your repo: schematicx init"
}

main "$@"
