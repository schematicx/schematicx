# Releasing

A release is a version tag pushed to GitHub. `.github/workflows/release.yml` does everything else: it publishes one
download per system (macOS and Linux, arm64 and amd64) with a checksums file, a build attestation and notes. No step is
done by hand.

## Install a release

```sh
curl -fsSL https://schematicx.ai/install.sh | sh
```

`scripts/install.sh` picks the archive for the system (`uname`; a shell under Rosetta on an Apple chip gets the arm64
one), downloads it and `checksums.txt` from the latest release, stops unless the archive's SHA-256 matches its line,
and installs `schematicx` into `~/.local/bin`, or into `SCHEMATICX_INSTALL_DIR` when that is set. It replaces an
installed program in one rename, never uses `sudo` and changes no shell file. When a bare `schematicx` would not run it, it
prints one command that adds the folder to the `PATH` in the startup file of the shell in `$SHELL` (`~/.zshrc`;
`~/.bash_profile` on macOS and `~/.bashrc` on Linux for bash), or for another shell the `export` line alone. Set `SCHEMATICX_VERSION` to install a
given release, pre-releases included:

```sh
curl -fsSL https://schematicx.ai/install.sh | SCHEMATICX_VERSION=v0.2.0-rc.1 sh
```

To install by hand, download the archive for the system and `checksums.txt` from the release, verify them as below,
unpack `schematicx` and move it onto the `PATH`; on macOS, see [Run a download on macOS](#run-a-download-on-macos).
`scripts/install_test.sh`, part of `make check-go`, tests the script against made-up releases on a local server. It
needs `dash`, `bash`, `node`, `curl`, `tar`, `gzip` and `sha256sum`; on macOS, install `dash` and `coreutils`
(for `sha256sum`) with Homebrew.

## Pick the number

Versions follow [semantic versioning](https://semver.org), `v<major>.<minor>.<patch>`:

- **Patch** (`v0.1.1`): only fixes.
- **Minor** (`v0.2.0`): new features, or a new database migration.
- **Major** (`v1.0.0`): a breaking change to the config or to definitions, so an existing home or definition needs
  changes to work.
- **Pre-release** (`v0.2.0-rc.1`, then `-rc.2`, …): a try of the next version. It is published as a pre-release and
  not marked as the latest release.

## Tag and push

Tag a commit on `main` with an annotated tag and push the tag:

```sh
git fetch origin
git tag -a v0.1.0 -m v0.1.0 <commit on main>
git push origin v0.1.0
```

## After the first release

Until `v0.1.0` is out, `README.md`'s quick start builds from source, since the one-line install finds no latest
release. Once the workflow has published `v0.1.0`, put the one-line install first in `README.md` again: make "Install a
release" the quick start, followed by `schematicx init` and `schematicx start`, drop the trial release
`v0.1.0-rc.1` and the note that the first release is on its way, and move building from source below it.

## What the workflow does

1. `checks` runs CI (`.github/workflows/ci.yml`) on the tagged commit: the same check-go, check-web and check-design
   jobs and `check` gate as a pull request.
2. `web` builds the client once; every build below embeds that same `web/dist`.
3. `build` builds every archive with GoReleaser (`.goreleaser.yaml`), with the tag stamped in, without publishing.
4. `smoke` unpacks each archive on a runner of its own system with no Go or Node set up, checks that
   `schematicx version` prints the tag and the tagged commit, makes a home from the minimal example, starts it and
   fetches the client page from the address it prints (`scripts/release-smoke.sh`).
5. `release` runs only when all of the above passed. It attests the build provenance of the archives and the
   checksums file, then publishes those same files, the ones the smoke test started, to a GitHub release with
   `checksums.txt` and notes from the merged pull requests' titles. A tag with a pre-release part is published as a
   pre-release.

When the checks or a smoke test fail, there is no release. Fix the cause on `main` and tag a new version; a tag that
was pushed is not moved.

To build the archives locally, build the client (`cd web && npm ci && npm run build`), then run
`goreleaser release --snapshot --clean --skip=publish`; they land in `dist/`.

## Verify a download

Check the archive against the checksums file from the same release, then check that GitHub's workflow built it:

```sh
sha256sum -c --ignore-missing checksums.txt   # on macOS: shasum -a 256 -c --ignore-missing checksums.txt
gh attestation verify schematicx_0.1.0_linux_amd64.tar.gz --repo <owner>/<repo>
```

## Run a download on macOS

The macOS binaries are not signed or notarized. A browser marks a downloaded archive as quarantined, the unpacked
`schematicx` inherits the mark, and Gatekeeper then refuses to open it. Remove the mark after unpacking:

```sh
xattr -d com.apple.quarantine schematicx
```

Or download with `curl -LO` or `gh release download`, which don't quarantine the file.

## Going back to an older version

A newer version may migrate the database when it first opens it, and an older version refuses to open a database
with a migration it doesn't know. So an older version can't use a database a newer one has opened: going back means
restoring the backup of the database made before the update (see Migrations in [CLAUDE.md](../CLAUDE.md)).

Back up the home's database before updating. It is `schematicx.db` in the home: the folder you pass as `--home`, or
else `$SCHEMATICX_HOME`, or else `~/.schematicx`. Set `home` to that folder first, so the commands below name the
database by its full path wherever you run them:

```sh
home=${SCHEMATICX_HOME:-$HOME/.schematicx}   # or the folder you pass as --home
ls "$home/schematicx.db"                     # check that this is the database
```

The database runs in WAL mode, so committed writes can still sit in `schematicx.db-wal` next to it, and a copy of
`schematicx.db` alone can miss them. Either stop `schematicx start` first (Ctrl-C, or `SIGTERM`), then copy the
database together with any `-wal` and `-shm` file beside it:

```sh
mkdir "$home/backup"
cp "$home"/schematicx.db* "$home/backup/"
```

or take a consistent copy, also while it runs, with SQLite's backup command:

```sh
sqlite3 "$home/schematicx.db" ".backup '$home/schematicx-backup.db'"
```
