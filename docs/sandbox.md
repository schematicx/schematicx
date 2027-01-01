# Running Schematicx in a sandbox

Schematicx's agents run commands on their own: they read and write files, run the project's tests, install packages
and reach the network. They do this as the user who started `schematicx start`, on the machine it runs on. A sandbox
keeps them away from the rest of that machine. This page describes three ways to run Schematicx: without a sandbox, in
a Docker Sandboxes sandbox with `sbx` (the recommended way), and in a sandbox from another tool.

## Without a sandbox

Schematicx works without a sandbox, and the [quick start](../README.md#quick-start) runs it that way. It is fine for
trying Schematicx out. But the agents can reach whatever you can reach: your files, your keys and sign-ins, your other
repositories and your network.

## With `sbx`, the recommended way

[Docker Sandboxes](https://docs.docker.com/ai/sandboxes/) runs an agent in a small virtual machine of its own, with
its own disk, and lets it reach only the hosts its network policy allows. Its command is `sbx`. The kit in
[sandbox/kit](../sandbox/kit/kit.yaml) sets up such a sandbox for Schematicx: it installs the system packages, Node.js
and Go, builds Schematicx from source into `~/.local/bin`, installs Codex beside Claude Code, and relays a port so
the page can be reached from your machine. Its network policy has two lists: while the kit installs, it opens GitHub and
the Debian, Go, Node.js and npm package servers; once installed, it opens only GitHub and the providers, so the package
servers are closed to the agents. The kit installs in about 75 seconds.

You need `sbx` installed and signed in, a GitHub key that can work on your repository, and a Claude account for the
agents. A ChatGPT account is optional: Codex runs read-only, and only for stations whose definition names
`provider: codex`; every other station, and every station of the factory `init` sets up, runs on Claude Code.

`sbx` installs kits only from the sources in its `kit.allowedSources` setting, by default only `docker.io/` and
`dhi.io/`. Allow Schematicx's kits first, on your machine:

```sh
sbx settings set kit.allowedSources '["docker.io/","dhi.io/","github.com/schematicx/"]'
```

This command replaces the whole list. If you have added sources of your own, include them in it, or `sbx` no longer
installs kits from them.

Then, also on your machine:

```sh
# 1. Create the sandbox. The disk's size can't be changed later.
DOCKER_SANDBOXES_ROOT_SIZE=50g sbx create --name schematicx -m 8g -p 127.0.0.1:7243:17243 \
  --kit "git+https://github.com/schematicx/schematicx.git#dir=sandbox/kit" claude

# 2. Give it the GitHub key. The sandbox only sees the word github-key; sbx swaps it for the key on the way out.
read -rs KEY
sbx secret set-custom --sandbox schematicx --host api.github.com --host github.com --placeholder github-key --value "$KEY"
unset KEY

# 3. Open a shell in it, sign in to claude (and codex, optionally), clone the repository and set up the factory.
sbx exec -it schematicx bash -l
export GITHUB_TOKEN=github-key
git clone https://github.com/<owner>/<repo>.git && cd <repo>
schematicx init
schematicx start
```

Step 1 creates a sandbox named `schematicx` with a 50 GB disk and 8 GB of memory, and publishes the sandbox's port
17243 on your machine's `127.0.0.1:7243`. Step 2 reads the key without showing it and stores it with `sbx`, outside
the sandbox. In step 3, the commands after `sbx exec` run inside the sandbox: sign in to `claude` there before
`schematicx init` (see [providers](providers/) for each CLI). For stations that name `provider: codex`, also sign in
with `codex login --device-auth`: plain `codex login` sends the browser back to a port in the sandbox that isn't
published. `init` asks for each value it needs and prints an access token once.

Commits take git's identity in the sandbox. When git there has no `user.name` or `user.email`, the runner's commits
and the agents' commits are made as `Schematicx <schematicx@example.com>`. To commit as someone else, run
`git config --global user.name "<name>"` and `git config --global user.email "<name>@<domain>"` in the sandbox, or
set them in the repository's clone. Settings that are there always win; Schematicx never changes them.

`schematicx start` runs as long as that shell is open: it stops when you close the shell or press Ctrl-C. Run it again
from a new `sbx exec -it schematicx bash -l`, with `GITHUB_TOKEN=github-key` set and from the repository's folder, to
start the factory again. The sandbox keeps its disk, so the home `init` made, the clone and the sign-ins stay.

Open the page at `http://localhost:7243` on your machine and sign in with the access token. It must be that port:
Schematicx serves `127.0.0.1:7243` by default and refuses a request that names a host other than `localhost` or a
loopback address on that port, so a different published port, such as `-p 127.0.0.1:8080:17243`, gives an error page.
Inside the sandbox, the kit relays port 17243, which the sandbox publishes, to Schematicx on `127.0.0.1:7243`.

The kit installs only what Schematicx needs. The tools a project's tests need, such as a JDK or Python packages, can go
in a kit of your own, added with a second `--kit` in step 1. When the tests fetch packages as they run, such as
`npm ci` or `go mod download`, that kit must allow the registries they need under `runtime`, not only under `install`.

The source of your own kit must be allowed too. The command replaces the whole list here as well, so keep Schematicx's
source and any others you use in it:

```sh
sbx settings set kit.allowedSources '["docker.io/","dhi.io/","github.com/schematicx/","github.com/<owner>/"]'

DOCKER_SANDBOXES_ROOT_SIZE=50g sbx create --name schematicx -m 8g -p 127.0.0.1:7243:17243 \
  --kit "git+https://github.com/schematicx/schematicx.git#dir=sandbox/kit" \
  --kit "git+https://github.com/<owner>/<repo>.git#dir=<folder of your kit>" claude
```

## What a single sandbox doesn't protect

The sandbox keeps the agents away from your machine, but Schematicx and its agents share it. An agent in the sandbox
can't read the GitHub key: it only sees the stand-in `github-key`, which `sbx` swaps for the key on requests to GitHub
as they leave the sandbox. But it can use the key, since any request it sends to GitHub carries it, so it can do on
GitHub whatever the key allows. Give the key only the repositories and permissions the factory needs. Two sandboxes,
one with the keys for Schematicx and one for the agents, are planned in #811.

A station's `tools` decide which of Claude Code's tools its agent has, but a station with `Bash` can run any command,
so its agent can do anything the sandbox allows.

## With another tool

Another sandbox, such as a container or a virtual machine of your own, works as well when it provides:

- `git`;
- Claude Code, signed in, and Codex, signed in, when a station names `provider: codex` (see [providers](providers/));
- the tools the project's tests need;
- network access to GitHub and to the provider;
- a way to reach the page from your browser, at `http://localhost:7243` or at the address `schematicx start` listens
  on;
- storage that is kept when the sandbox stops, for Schematicx's home, the clone and the sign-ins.

Install Schematicx in it as the [quick start](../README.md#quick-start) does, or as the kit's install steps do.
