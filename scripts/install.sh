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
  if [ -n "$stage" ]; then
    rm -rf "$stage"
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

# path_fix: sets fix to a command keeping $dir first in PATH for $SHELL's shell, and rc_file to the file it writes.
path_fix() {
  if [ -z "${SCHEMATICX_INSTALL_DIR:-}" ]; then
    line='export PATH="$HOME/.local/bin:$PATH"'
  else
    case $dir in
    *[\\\$\`\"]*) line="export PATH=$(shell_quote "$dir"):\"\$PATH\"" ;;
    *) line="export PATH=\"$dir:\$PATH\"" ;;
    esac
  fi
  case ${SHELL:-} in
  */zsh | zsh) rc_file='~/.zshrc' ;;
  */bash | bash) if [ "$os" = darwin ]; then rc_file='~/.bash_profile'; else rc_file='~/.bashrc'; fi ;;
  *) rc_file= ;;
  esac
  if [ -z "$rc_file" ]; then
    fix=$line
    return
  fi
  # zsh's echo turns backslashes into escapes, so a line holding one is written with printf.
  case $line in
  *\\*) fix="printf '%s\\n' $(shell_quote "$line") >> $rc_file" ;;
  *) fix="echo $(shell_quote "$line") >> $rc_file" ;;
  esac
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
  stage=
  trap cleanup EXIT
  trap 'exit 1' INT TERM

  command -v curl >/dev/null 2>&1 || die "needs curl"
  command -v tar >/dev/null 2>&1 || die "needs tar"

  # SCHEMATICX_RELEASES_URL exists for tests, which serve made-up releases from a local server.
  releases=${SCHEMATICX_RELEASES_URL:-https://github.com/schematicx/schematicx/releases}
  dir=${SCHEMATICX_INSTALL_DIR:-$HOME/.local/bin}
  case $dir in
  /*) ;;
  *) dir=$PWD/$dir ;;
  esac

  detect_platform
  resolve_tag
  archive=schematicx_${tag#v}_${os}_${arch}.tar.gz
  say "Installing Schematicx $tag for ${os}_$arch into $dir"

  tmp=$(mktemp -d "${TMPDIR:-/tmp}/schematicx-install.XXXXXX") || die "could not make a temporary folder"
  download "$archive"
  download checksums.txt
  verify
  tar -xzf "$tmp/$archive" -C "$tmp" schematicx || die "could not unpack schematicx from $archive"

  mkdir -p "$dir" || die "could not make $dir"
  dir=$(cd -P "$dir" && pwd -P) || die "could not open $dir"
  [ ! -d "$dir/schematicx" ] || die "$dir/schematicx is a folder; move it away or set SCHEMATICX_INSTALL_DIR"
  # Staged on the install folder's file system, so the rename replaces a running program in one step.
  stage=$(mktemp -d "$dir/.schematicx-install.XXXXXX") || die "could not write to $dir"
  cp "$tmp/schematicx" "$stage/schematicx" || die "could not write to $dir"
  chmod 755 "$stage/schematicx" || die "could not make $stage/schematicx executable"
  version=$("$stage/schematicx" version) || die "the downloaded schematicx did not run; installed nothing"
  mv -f "$stage/schematicx" "$dir/schematicx" || die "could not move the program to $dir/schematicx"

  say "$version"
  found=$(command -v schematicx 2>/dev/null || true)
  # Physical, as $dir is, so a PATH entry through a link to the folder counts as the folder.
  found_dir=$(cd -P "${found%/*}" 2>/dev/null && pwd -P || true)
  if [ "$found_dir/${found##*/}" != "$dir/schematicx" ]; then
    path_fix
    say "$dir is not first in your PATH for schematicx."
    if [ -n "$rc_file" ]; then
      say "Run this once to put it first, then open a new terminal:"
    else
      say "Add this line to your shell's own startup file to put it first, then open a new terminal:"
    fi
    say "  $fix"
  fi
  say "Next, in your repo: schematicx init"
}

main "$@"
