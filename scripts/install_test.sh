#!/bin/sh
# Tests scripts/install.sh against made-up releases served from 127.0.0.1, with uname and sysctl faked. Every case
# runs under dash and under bash --posix (the nearest stand-in for macOS's sh), with a PATH that holds only the
# commands the script may call, from a working folder that holds sentinel README.md and LICENSE files.
set -u

here=$(cd "$(dirname "$0")" && pwd)
script=$here/install.sh
# Physical, as install.sh resolves its folder: on macOS, TMPDIR lies under the /var link to /private/var.
tmp=$(mktemp -d) && tmp=$(cd -P "$tmp" && pwd -P) || exit 1
server_pid=
cleanup() {
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null
    wait "$server_pid" 2>/dev/null
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT INT TERM
n=0
out=

fail() {
  echo "FAIL: $1" >&2
  printf '%s\n' "$out" >&2
  exit 1
}

for tool in dash bash node curl tar gzip sha256sum; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is not installed; this test needs it"
done
dash=$(command -v dash)
bash=$(command -v bash)
sha256sum=$(command -v sha256sum)

# bin: the commands install.sh may call, with uname and sysctl faked from FAKE_OS, FAKE_ARCH and FAKE_TRANSLATED.
# gzip is there for tar -z. bin_shasum is the same without sha256sum and with shasum, as on macOS.
# mktemp refuses to run without a template, since macOS's then ignores TMPDIR.
bin=$tmp/bin
bin_shasum=$tmp/bin-shasum
mkdir "$bin" "$bin_shasum"
for tool in curl tar gzip mkdir cp chmod mv rm; do
  ln -s "$(command -v "$tool")" "$bin/$tool"
  ln -s "$(command -v "$tool")" "$bin_shasum/$tool"
done
cat >"$bin/mktemp" <<END
#!/bin/sh
case "\$*" in
*XXXXXX*) exec "$(command -v mktemp)" "\$@" ;;
*) echo "mktemp: no template" >&2 && exit 1 ;;
esac
END
ln -s "$sha256sum" "$bin/sha256sum"
cat >"$bin/uname" <<'EOF'
#!/bin/sh
case $1 in
-s) echo "$FAKE_OS" ;;
-m) echo "$FAKE_ARCH" ;;
*) exit 2 ;;
esac
EOF
cat >"$bin/sysctl" <<'EOF'
#!/bin/sh
if [ "$1 $2" = "-n sysctl.proc_translated" ] && [ -n "${FAKE_TRANSLATED:-}" ]; then
  echo "$FAKE_TRANSLATED"
  exit 0
fi
echo "sysctl: unknown oid '$2'" >&2
exit 1
EOF
cat >"$bin_shasum/shasum" <<EOF
#!/bin/sh
[ "\$1 \$2" = "-a 256" ] || exit 2
exec "$sha256sum" "\$3"
EOF
cp "$bin/uname" "$bin/sysctl" "$bin/mktemp" "$bin_shasum/"
chmod 755 "$bin/uname" "$bin/sysctl" "$bin/mktemp" "$bin_shasum/uname" "$bin_shasum/sysctl" "$bin_shasum/mktemp" \
  "$bin_shasum/shasum"

# make_release <tag>: builds <tag>'s four archives and checksums.txt under $www/download/<tag>.
www=$tmp/www
make_release() {
  rel=$www/download/$1
  mkdir -p "$rel"
  for plat in darwin_amd64 darwin_arm64 linux_amd64 linux_arm64; do
    pkg=$tmp/pkg/$1/$plat
    mkdir -p "$pkg"
    if [ "$1" = v9.0.0-norun ]; then
      printf '#!/bin/sh\nexit 1\n' >"$pkg/schematicx"
    else
      printf '#!/bin/sh\n[ "$1" = version ] && echo "schematicx %s %s"\n' "$1" "$plat" >"$pkg/schematicx"
    fi
    chmod 755 "$pkg/schematicx"
    echo "archive readme" >"$pkg/README.md"
    echo "archive license" >"$pkg/LICENSE"
    tar -czf "$rel/schematicx_${1#v}_$plat.tar.gz" -C "$pkg" schematicx README.md LICENSE
  done
  (cd "$rel" && sha256sum ./*.tar.gz | while read -r sum file; do printf '%s  %s\n' "$sum" "${file#./}"; done) \
    >"$rel/checksums.txt"
}
for tag in v0.1.0 v0.1.0-rc.1 v0.2.0 v9.0.0-badsum v9.0.0-missing v9.0.0-noentry v9.0.0-norun; do
  make_release "$tag"
done
zeros=0000000000000000000000000000000000000000000000000000000000000000
while read -r sum file; do
  printf '%s  %s\n' "$zeros" "$file"
done <"$www/download/v9.0.0-badsum/checksums.txt" >"$tmp/badsum" &&
  mv "$tmp/badsum" "$www/download/v9.0.0-badsum/checksums.txt"
rm "$www/download/v9.0.0-missing"/*.tar.gz
grep -v linux_arm64 "$www/download/v9.0.0-noentry/checksums.txt" >"$tmp/noentry" &&
  mv "$tmp/noentry" "$www/download/v9.0.0-noentry/checksums.txt"
echo v0.2.0 >"$www/latest"

mkfifo "$tmp/port"
node "$here/install_test_server.mjs" "$www" >"$tmp/port" &
server_pid=$!
read -r port <"$tmp/port"
[ -n "$port" ] || fail "the release server did not start"
base=http://127.0.0.1:$port

# new_case: a fresh HOME, TMPDIR, install folder and working folder with sentinels; old is a program installed earlier.
new_case() {
  n=$((n + 1))
  c=$tmp/case$n
  home=$c/home
  tmpdir=$c/tmp
  inst=$c/inst
  work=$c/work
  mkdir -p "$home/.config/fish" "$tmpdir" "$inst" "$work"
  echo "# profile" >"$home/.profile"
  echo "# bashrc" >"$home/.bashrc"
  echo "# zshrc" >"$home/.zshrc"
  echo "# fish" >"$home/.config/fish/config.fish"
  echo "sentinel readme" >"$work/README.md"
  echo "sentinel license" >"$work/LICENSE"
  old=$c/old-schematicx
  printf '#!/bin/sh\necho "schematicx old"\n' >"$old"
  chmod 755 "$old"
}

# run_install <env assignment>...: runs install.sh under $shell from $work, in an environment of only what is given
# here and in the arguments; reads the first $feed lines of the script from stdin when feed is set. Sets rc and out.
feed=
# SHELL is empty unless a case sets it: bash fills in an unset one from the user's account, which differs by machine.
run_install() {
  if [ -n "$feed" ]; then
    out=$(cd "$work" && head -n "$feed" "$script" | env -i PATH="$bin" HOME="$home" TMPDIR="$tmpdir" LC_ALL=C \
      NO_PROXY=127.0.0.1,localhost no_proxy=127.0.0.1,localhost \
      SCHEMATICX_RELEASES_URL="$base" SCHEMATICX_INSTALL_DIR="$inst" FAKE_OS=Linux FAKE_ARCH=aarch64 SHELL= "$@" \
      $shell 2>&1)
  else
    out=$(cd "$work" && env -i PATH="$bin" HOME="$home" TMPDIR="$tmpdir" LC_ALL=C \
      NO_PROXY=127.0.0.1,localhost no_proxy=127.0.0.1,localhost \
      SCHEMATICX_RELEASES_URL="$base" SCHEMATICX_INSTALL_DIR="$inst" FAKE_OS=Linux FAKE_ARCH=aarch64 SHELL= "$@" \
      $shell "$script" 2>&1)
  fi
  rc=$?
  expect_left_clean
}

# Every run leaves the working folder's sentinels alone, adds nothing there and empties its temporary folder.
expect_left_clean() {
  [ "$(cat "$work/README.md")" = "sentinel readme" ] || fail "$name: README.md in the working folder changed"
  [ "$(cat "$work/LICENSE")" = "sentinel license" ] || fail "$name: LICENSE in the working folder changed"
  [ "$(ls -A "$work" | tr '\n' ' ')" = "LICENSE README.md " ] || fail "$name: working folder holds $(ls -A "$work")"
  [ -z "$(ls -A "$tmpdir")" ] || fail "$name: temporary folder holds $(ls -A "$tmpdir")"
}

# Only the program is left in the install folder, with no half-written copy beside it.
expect_only_program_in() {
  [ "$(ls -A "$1")" = schematicx ] || fail "$name: install folder holds $(ls -A "$1")"
}

expect_installs() {
  name=$1
  want=$2
  shift 2
  # Given a fresh install folder
  new_case
  # When installing with the given environment
  run_install "$@"
  # Then it exits 0 and the installed program's version names the wanted tag and system
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  [ "$("$inst/schematicx" version)" = "schematicx $want" ] ||
    fail "$name: installed version is '$("$inst/schematicx" version)', want 'schematicx $want'"
  expect_only_program_in "$inst"
}

expect_refuses() {
  name=$1
  cause=$2
  shift 2
  # Given a program installed earlier
  new_case
  cp "$old" "$inst/schematicx"
  # When installing with the given environment
  run_install "$@"
  # Then it exits non-zero naming the cause, and the program is byte-for-byte as it was
  [ "$rc" -ne 0 ] || fail "$name: exit status 0, want non-zero"
  case "$out" in
  *"$cause"*) ;;
  *) fail "$name: output does not name '$cause'" ;;
  esac
  cmp -s "$old" "$inst/schematicx" || fail "$name: the program installed earlier changed"
  expect_only_program_in "$inst"
}

# macOS Terminal starts bash as a login shell.
new_terminal_finds() {
  case "$1 $2" in
  *"bash Darwin") flag=-l ;;
  *) flag=-i ;;
  esac
  # The last line, since a system's own startup files may print a greeting.
  found=$(cd "$home" && env -i HOME="$home" PATH=/usr/bin:/bin ENV="$home/.shrc" "$1" $flag -c 'command -v schematicx' \
    2>/dev/null | tail -n 1)
  [ "$found" = "$3" ]
}

# zsh is not installed everywhere. ~/.zshrc gets one export line, which a POSIX sh reads as zsh does.
zshrc_finds() {
  found=$(cd "$home" && env -i HOME="$home" PATH=/usr/bin:/bin "$dash" -c '. ./.zshrc; command -v schematicx' \
    2>/dev/null | tail -n 1)
  [ "$found" = "$1" ]
}

# run_fix <shell>: runs the printed command in $fix as it stands in <shell>.
run_fix() {
  (cd "$home" && env -i HOME="$home" PATH=/usr/bin:/bin "$1" -c "$fix") || fail "$name: the printed command failed"
}

home_files() {
  (cd "$home" && find . -path ./.local -prune -o -type f -exec cksum {} + | LC_ALL=C sort)
}

for shell in "$dash" "$bash --posix"; do
  echo "$shell" | grep -q bash && shell_name="bash --posix" || shell_name=dash

  # Given each supported system, with the latest release v0.2.0
  expect_installs "$shell_name linux x86_64" "v0.2.0 linux_amd64" FAKE_OS=Linux FAKE_ARCH=x86_64
  expect_installs "$shell_name linux amd64" "v0.2.0 linux_amd64" FAKE_OS=Linux FAKE_ARCH=amd64
  expect_installs "$shell_name linux aarch64" "v0.2.0 linux_arm64" FAKE_OS=Linux FAKE_ARCH=aarch64
  expect_installs "$shell_name linux arm64" "v0.2.0 linux_arm64" FAKE_OS=Linux FAKE_ARCH=arm64
  expect_installs "$shell_name darwin arm64" "v0.2.0 darwin_arm64" FAKE_OS=Darwin FAKE_ARCH=arm64
  expect_installs "$shell_name darwin x86_64" "v0.2.0 darwin_amd64" FAKE_OS=Darwin FAKE_ARCH=x86_64 FAKE_TRANSLATED=0
  expect_installs "$shell_name darwin x86_64 without the sysctl" "v0.2.0 darwin_amd64" FAKE_OS=Darwin FAKE_ARCH=x86_64

  # Given a Mac whose shell runs under Rosetta
  expect_installs "$shell_name darwin under Rosetta" "v0.2.0 darwin_arm64" \
    FAKE_OS=Darwin FAKE_ARCH=x86_64 FAKE_TRANSLATED=1

  # Given a chosen pre-release
  expect_installs "$shell_name SCHEMATICX_VERSION" "v0.1.0-rc.1 linux_arm64" SCHEMATICX_VERSION=v0.1.0-rc.1

  # Given a system with shasum and no sha256sum, as macOS
  expect_installs "$shell_name shasum" "v0.2.0 darwin_arm64" PATH="$bin_shasum" FAKE_OS=Darwin FAKE_ARCH=arm64

  # Given releases that are broken for linux_arm64, or a system with no download
  expect_refuses "$shell_name wrong hash" "checksum mismatch" SCHEMATICX_VERSION=v9.0.0-badsum
  expect_refuses "$shell_name missing archive" "download failed" SCHEMATICX_VERSION=v9.0.0-missing
  expect_refuses "$shell_name missing tag" "download failed" SCHEMATICX_VERSION=v8.0.0
  expect_refuses "$shell_name no checksum entry" "no checksum" SCHEMATICX_VERSION=v9.0.0-noentry
  expect_refuses "$shell_name program that does not run" "did not run" SCHEMATICX_VERSION=v9.0.0-norun
  expect_refuses "$shell_name TMPDIR that does not exist" "could not make a temporary folder" \
    TMPDIR="$tmp/no-such-folder"
  expect_refuses "$shell_name no latest release" "could not find the latest release" \
    SCHEMATICX_RELEASES_URL="$base/nowhere"
  for system in "FreeBSD amd64" "Linux riscv64" "Darwin ppc"; do
    expect_refuses "$shell_name $system" "unsupported system: $system" FAKE_OS="${system% *}" FAKE_ARCH="${system#* }"
    for listed in darwin_amd64 darwin_arm64 linux_amd64 linux_arm64; do
      case "$out" in
      *"$listed"*) ;;
      *) fail "$name: output does not list $listed" ;;
      esac
    done
  done

  name="$shell_name upgrade"
  # Given v0.1.0 installed as the latest release
  new_case
  echo v0.1.0 >"$www/latest"
  run_install
  [ "$rc" -eq 0 ] || fail "$name: first install's exit status $rc, want 0"
  [ "$("$inst/schematicx" version)" = "schematicx v0.1.0 linux_arm64" ] || fail "$name: first install is not v0.1.0"
  ln "$inst/schematicx" "$c/running-schematicx"
  # When v0.2.0 becomes the latest and the script runs again
  echo v0.2.0 >"$www/latest"
  run_install
  # Then the program is replaced by v0.2.0's in a new file, leaving the old one, as a running copy sees it, whole
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  [ "$("$inst/schematicx" version)" = "schematicx v0.2.0 linux_arm64" ] || fail "$name: the program is not v0.2.0's"
  [ "$("$c/running-schematicx" version)" = "schematicx v0.1.0 linux_arm64" ] ||
    fail "$name: the old program was written over in place"
  expect_only_program_in "$inst"

  name="$shell_name default folder out of PATH"
  # Given no install folder set and HOME's shell files
  new_case
  before=$(home_files)
  # When installing
  run_install SCHEMATICX_INSTALL_DIR=
  # Then it installs to ~/.local/bin, prints the line that adds it to PATH, and changes no other file under HOME
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  [ "$("$home/.local/bin/schematicx" version)" = "schematicx v0.2.0 linux_arm64" ] ||
    fail "$name: ~/.local/bin/schematicx is not v0.2.0's"
  case "$out" in
  *'export PATH="$HOME/.local/bin:$PATH"'*) ;;
  *) fail "$name: output has no export PATH line for ~/.local/bin" ;;
  esac
  case "$out" in
  *"schematicx v0.2.0 linux_arm64"*"schematicx init"*) ;;
  *) fail "$name: output does not show the version and then schematicx init" ;;
  esac
  [ "$(home_files)" = "$before" ] || fail "$name: files under HOME changed"
  expect_only_program_in "$home/.local/bin"

  name="$shell_name folder at the program's place"
  # Given an install folder holding a folder named schematicx
  new_case
  mkdir "$inst/schematicx"
  # When installing
  run_install
  # Then it exits non-zero naming the folder, and leaves the folder empty
  [ "$rc" -ne 0 ] || fail "$name: exit status 0, want non-zero"
  case "$out" in
  *"$inst/schematicx is a folder"*) ;;
  *) fail "$name: output does not name the folder" ;;
  esac
  [ -z "$(ls -A "$inst/schematicx")" ] || fail "$name: the folder holds files"
  expect_only_program_in "$inst"

  name="$shell_name symlink to a folder at the program's place"
  # Given an install folder whose schematicx is a symlink to a folder
  new_case
  mkdir "$c/checkout"
  ln -s "$c/checkout" "$inst/schematicx"
  # When installing
  run_install
  # Then it exits non-zero and leaves the linked folder empty
  [ "$rc" -ne 0 ] || fail "$name: exit status 0, want non-zero"
  [ -z "$(ls -A "$c/checkout")" ] || fail "$name: the linked folder holds files"

  for system in Linux Darwin; do
    name="$shell_name zsh on $system"
    # Given the default folder, out of PATH, and a SHELL naming zsh
    new_case
    # When installing
    run_install SCHEMATICX_INSTALL_DIR= SHELL=/bin/zsh FAKE_OS=$system
    # Then the printed command, run as it stands with sh, makes ~/.zshrc find the program
    [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
    fix=$(printf '%s\n' "$out" | grep '^  echo ') || fail "$name: output has no echo command"
    run_fix "$dash"
    zshrc_finds "$home/.local/bin/schematicx" ||
      fail "$name: ~/.zshrc finds '$found', want $home/.local/bin/schematicx"

    name="$shell_name bash on $system"
    # Given the default folder, out of PATH, and a SHELL naming bash
    new_case
    # When installing
    run_install SCHEMATICX_INSTALL_DIR= SHELL=/bin/bash FAKE_OS=$system
    # Then the printed command, run as it stands, makes a new terminal's bash find the program
    [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
    fix=$(printf '%s\n' "$out" | grep '^  echo ') || fail "$name: output has no echo command"
    run_fix "$bash"
    new_terminal_finds "$bash" "$system" "$home/.local/bin/schematicx" ||
      fail "$name: a new bash finds '$found', want $home/.local/bin/schematicx"
  done

  name="$shell_name zsh command"
  # Given the default folder, out of PATH, and a SHELL naming zsh
  new_case
  # When installing
  run_install SCHEMATICX_INSTALL_DIR= SHELL=/usr/bin/zsh
  # Then it prints to open a new terminal after the command that adds the folder to ~/.zshrc
  case "$out" in
  *"new terminal"*"  echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.zshrc"*) ;;
  *) fail "$name: output has no command adding ~/.local/bin to ~/.zshrc after the new terminal note" ;;
  esac

  name="$shell_name unknown shell"
  # Given the default folder, out of PATH, and a SHELL the script does not know
  new_case
  # When installing
  run_install SCHEMATICX_INSTALL_DIR= SHELL="$dash"
  # Then the printed line, added to that shell's own startup file, makes a new terminal find the program
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  case "$out" in
  *"shell's own startup file"*) ;;
  *) fail "$name: output does not say the line goes in the shell's own startup file" ;;
  esac
  line=$(printf '%s\n' "$out" | grep '^  export PATH=') || fail "$name: output has no export PATH line"
  printf '%s\n' "$line" >>"$home/.shrc"
  new_terminal_finds "$dash" Linux "$home/.local/bin/schematicx" ||
    fail "$name: a new dash finds '$found', want $home/.local/bin/schematicx"

  name="$shell_name chosen folder with zsh"
  # Given a chosen install folder of plain characters, and a SHELL naming zsh
  new_case
  # When installing into it
  run_install SHELL=/bin/zsh
  # Then the printed command, run as it stands with sh, makes ~/.zshrc find the program there
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  fix=$(printf '%s\n' "$out" | grep '^  echo ') || fail "$name: output has no echo command"
  run_fix "$dash"
  zshrc_finds "$inst/schematicx" || fail "$name: ~/.zshrc finds '$found', want $inst/schematicx"

  name="$shell_name folder name with shell characters"
  # Given an install folder whose name holds a dollar sign, a command substitution, a quote and a backslash, and zsh
  new_case
  odd="$c/tools\$dev \$(touch $c/ran) it's a\\n"
  # When installing into it
  run_install SCHEMATICX_INSTALL_DIR="$odd" SHELL=/bin/zsh
  # Then the printed command, run as it stands with sh, makes ~/.zshrc find the program there and runs nothing else
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  fix=$(printf '%s\n' "$out" | grep -e '^  echo ' -e '^  printf ') || fail "$name: output has no command"
  run_fix "$dash"
  zshrc_finds "$odd/schematicx" || fail "$name: ~/.zshrc finds '$found', want $odd/schematicx"
  [ ! -e "$c/ran" ] || fail "$name: the printed command ran a command"

  name="$shell_name folder in PATH, named with a trailing slash"
  # Given an install folder first in PATH
  new_case
  # When installing into it, named with a trailing slash
  run_install PATH="$inst:$bin" SCHEMATICX_INSTALL_DIR="$inst/"
  # Then it prints no export PATH line
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  case "$out" in
  *"export PATH"*) fail "$name: output has an export PATH line" ;;
  esac

  name="$shell_name folder in PATH through a link"
  # Given a link to the install folder, first in PATH
  new_case
  ln -s "$inst" "$c/link"
  # When installing into the folder
  run_install PATH="$c/link:$bin"
  # Then it prints no export PATH line
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  case "$out" in
  *"export PATH"*) fail "$name: output has an export PATH line" ;;
  esac

  name="$shell_name folder named through a link and .."
  # Given a link to releases/current, a releases/bin, and a bin beside the link holding another schematicx
  new_case
  mkdir -p "$c/releases/current" "$c/releases/bin" "$c/bin"
  ln -s "$c/releases/current" "$c/link"
  cp "$old" "$c/bin/schematicx"
  # When installing into link/../bin
  run_install SCHEMATICX_INSTALL_DIR="$c/link/../bin"
  # Then the program goes into releases/bin, where the link leads, and the bin beside the link is left as it was
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  [ "$("$c/releases/bin/schematicx" version)" = "schematicx v0.2.0 linux_arm64" ] ||
    fail "$name: releases/bin holds '$(ls -A "$c/releases/bin")'"
  cmp -s "$old" "$c/bin/schematicx" || fail "$name: the schematicx in the bin beside the link changed"

  name="$shell_name folder in PATH"
  # Given an install folder that is in PATH
  new_case
  before=$(home_files)
  # When installing
  run_install PATH="$inst:$bin"
  # Then it prints no export PATH line and changes no file under HOME
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  case "$out" in
  *"export PATH"*) fail "$name: output has an export PATH line" ;;
  esac
  [ "$(home_files)" = "$before" ] || fail "$name: files under HOME changed"

  name="$shell_name older schematicx earlier in PATH"
  # Given an install folder in PATH behind a folder with an older schematicx
  new_case
  mkdir "$c/early"
  cp "$old" "$c/early/schematicx"
  # When installing
  run_install PATH="$c/early:$inst:$bin"
  # Then the printed export line puts the install folder first
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  line=$(printf '%s\n' "$out" | grep '^  export PATH=') || fail "$name: output has no export PATH line"
  got=$(env -i PATH=/rest "$dash" -c "$line; printf '%s' \"\$PATH\"")
  [ "$got" = "$inst:/rest" ] || fail "$name: the printed line sets PATH to '$got', want '$inst:/rest'"

  name="$shell_name relative install folder"
  # Given an install folder named relative to the working folder
  new_case
  # When installing into it
  run_install SCHEMATICX_INSTALL_DIR=../inst
  # Then the printed export line still finds the program from another folder
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
  line=$(printf '%s\n' "$out" | grep '^  export PATH=') || fail "$name: output has no export PATH line"
  got=$(cd / && env -i PATH="$bin" "$dash" -c "$line; schematicx version")
  [ "$got" = "schematicx v0.2.0 linux_arm64" ] || fail "$name: from / the printed line runs '$got'"

  lines=$(wc -l <"$script")
  feed=$lines
  # Given the whole script on stdin, as from curl
  expect_installs "$shell_name whole script from stdin" "v0.2.0 linux_arm64"
  for feed in $((lines / 2)) $((lines - 1)); do
    name="$shell_name first $feed of $lines lines from stdin"
    # Given an empty install folder
    new_case
    # When only the script's first lines reach the shell
    run_install
    # Then nothing is installed
    [ ! -e "$inst/schematicx" ] || fail "$name: installed a program"

    # Given a program installed earlier
    new_case
    cp "$old" "$inst/schematicx"
    # When only the script's first lines reach the shell
    run_install
    # Then the program is byte-for-byte as it was
    cmp -s "$old" "$inst/schematicx" || fail "$name: the program installed earlier changed"
    expect_only_program_in "$inst"
  done
  feed=
done

echo "install_test: $n cases passed"
