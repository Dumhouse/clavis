# CLI

Single Go binary `clavis` (same binary as the server). See [Install the CLI](#install-the-cli) for every method. The CLI and the server are the same binary, but each install is upgraded on its own; the CLI warns when it and your server differ in minor version (see [Updating Clavis](./updating)).

## Install the CLI

| Method | Command | Status |
| --- | --- | --- |
| Install script (signed) | `curl -fsSL https://raw.githubusercontent.com/dumhouse/clavis/main/scripts/install.sh \| bash` | Available |
| Release archive | Download from [GitHub Releases](https://github.com/dumhouse/clavis/releases) | Available |
| apt (Debian, Ubuntu) | `curl -1sLf 'https://dl.cloudsmith.io/public/dumhouse/clavis/setup.deb.sh' \| sudo -E bash` then `sudo apt install clavis` | Available |
| dnf / yum (Fedora, RHEL) | `curl -1sLf 'https://dl.cloudsmith.io/public/dumhouse/clavis/setup.rpm.sh' \| sudo -E bash` then `sudo dnf install clavis` | Available |
| `.deb`, `.rpm`, `.apk` files | Download from [GitHub Releases](https://github.com/dumhouse/clavis/releases) and install with your package manager | Available |
| Homebrew | `brew install dumhouse/tap/clavis` | Available |
| Scoop | `scoop bucket add dumhouse https://github.com/Dumhouse/scoop-bucket` then `scoop install clavis` | Available |
| Go | `go install github.com/dumhouse/clavis/cmd/clavis@latest` | Available, without the embedded web UI |
| Dev Container | Add `"ghcr.io/dumhouse/clavis/clavis:1": {}` to `features` in `devcontainer.json` | Once published |
| Docker (server) | `docker run -d --name clavis --restart unless-stopped -p 8080:8080 -v clavis-data:/data dumhouse/clavis` (see the [install wizard](./install)) or `ghcr.io/dumhouse/clavis` | Available |

winget is set up in the release pipeline and goes live once Microsoft accepts the first submission. The apt and rpm repositories are hosted on [Cloudsmith](https://cloudsmith.io/~dumhouse/repos/clavis/packages/). Read the setup script before you pipe it to a shell if you prefer. Alpine (`.apk`) installs from the release file.

## Shell completions

`clavis completion bash`, `zsh` and `fish` print a completion script. The
`.deb`, `.rpm` and `.apk` packages install them for you, and the release
archives and the Homebrew cask include them. Otherwise load one yourself:

```sh
# zsh: add to ~/.zshrc
source <(clavis completion zsh)

# bash: add to ~/.bashrc
source <(clavis completion bash)

# fish
clavis completion fish > ~/.config/fish/completions/clavis.fish
```

To show the project and environment in your prompt (production stands out),
run `clavis prompt --shell zsh` (or `bash`, `fish`) and add what it prints to
your startup file.

## UX rules

- **Pretty by default, scriptable always:** colored tables and prompts on a TTY; `--json` / `--quiet` for scripts; colors disabled automatically when not a TTY or when `NO_COLOR` is set.
- **Every error suggests a fix:** `Not logged in. Run: clavis login`.
- **Context from the repo:** `.clavis.yaml` (committed, contains no secrets) stores org/project/default env, so commands need no flags inside a repo.
- **Non-interactive mode** in CI: authenticates with `CLAVIS_TOKEN` (a machine or agent token) instead of the browser flow; a workload OIDC token can be exchanged for a short-lived token at `POST /api/v1/auth/oidc` (see [ci.md](ci.md)).
- **Production safety:** when the target env is `production`, the CLI shows a colored banner; writes and destructive commands require typing the project name (or `--yes` plus a non-TTY, for CI). Orgs can block CLI writes to production entirely.
- **Stable exit codes:** 0 ok, 1 general error, 2 usage, 3 auth, 4 permission, 5 not found, 6 validation failed (`check`), 7 leak found (`scan`).

## Finding your way

- `clavis help` opens a full-screen browser in your terminal. Type to search
  (`sec set`, `rotate`, `token`), switch groups with ←/→, press Enter to open
  a command, then `1`–`9` to pick an example, `c` to copy it, `r` to edit and
  run it (production and destructive commands ask you to type `yes`), and `f`
  to star the command. The header shows the project and environment commands
  will use, and the next step when you aren't signed in or linked yet. Mouse
  clicks and the wheel work. Outside a terminal it prints every command by
  group.
- `clavis help --tour` walks you through the first run: sign in, link the folder, store a value, run with it, and `clavis doctor`. It asks before each step and checks that it worked.
- `clavis help COMMAND` and `clavis COMMAND --help` show one command, from the
  same text as the [CLI reference](./reference/).
- `clavis help -s WORD` lists every command that mentions a word.
- `clavis help --all` prints the whole reference as plain markdown, and
  `clavis help --all --json` as JSON. It is meant for AI assistants and scripts:
  no colors, no screens, and it always matches the installed version. The docs
  site publishes the same text as [llms.txt](https://dumhouse.github.io/clavis/llms.txt)
  and [llms-full.txt](https://dumhouse.github.io/clavis/llms-full.txt).
- `clavis doctor` checks the setup and says how to fix what's wrong.

## Commands

The [CLI reference](./reference/) has a page for every command with its
usage, flags and examples. It is generated from the command tree and
`internal/cli/reference.yaml`, the same source as `clavis <command> --help`,
so it always matches the binary. Run `make docs-cli` after changing a command.

The first time, `clavis setup` walks you through sign-in, picking or creating
an organization and project, and adding secrets. After that, the everyday loop:

```sh
clavis login --server https://clavis.example.com
clavis init                 # link this folder, writes .clavis.yaml
clavis run npm run dev      # your command, with secrets as env vars
```

`--` before the command is optional: Clavis stops reading its own flags at
the first word of your command, so `clavis run rails s -p 3001` passes
`-p 3001` to Rails. Clavis flags go before the command
(`clavis run --env staging npm start`).

## When something is missing

In a terminal, a command that needs a sign-in or a linked folder offers to fix
it and then runs again: "You are not signed in to … Sign in now?" or "This
folder is not linked to a project yet. Set it up now?". Nothing is asked in
scripts, with `--json`, or when `CLAVIS_TOKEN` is set. `clavis doctor --fix`
does the same for everything it finds: it offers to sign in, link the folder,
trust a certificate and install the commit hook, asking before each, then
checks again.

## Fixing a wrong environment

Added secrets to `dev` but meant `prod`? Move them in one step, then check:

```sh
clavis secrets mv --all --from dev --to prod   # or name the keys instead of --all
clavis secrets ls --env prod
```

Add `--dry-run` to either command to see what would change, and what `mv` would
overwrite in the target, without changing anything.

`mv` keeps values, kinds and comments, and deletes the source copy (history
stays, so `clavis secrets rollback KEY` brings it back); add `--copy` to keep
it. To empty an environment instead, use `clavis secrets rm --all --env dev`; it
lists the keys and asks you to type the environment name. `clavis import` also
asks before writing, and says which environment it will write to.

## `.clavis.yaml`

```yaml
server: https://clavis.example.com
org: acme
project: web-app
env: dev               # default env
path: /                # default folder
run: npm run dev       # what a plain `clavis run` starts
branch_envs: true      # map git branches to dev/<branch>
cache: true            # encrypted offline cache
```

With `run:` set, a plain `clavis run` starts your app. `clavis init` fills it
in when it recognizes the project (npm, pnpm, yarn or bun scripts, Rails,
Django, Laravel, Go, Rust, Maven, Gradle, Docker Compose). See
[`.clavis.yaml`](./reference/clavis-yaml) for every key.

## Agent-safe mode (`clavis mcp`)

The MCP server exposes tools to AI coding agents:

| Tool | Behavior |
|---|---|
| `list_secrets` | Returns key names, descriptions, and schema info. **Never values.** |
| `check_env` | Reports missing or invalid keys. |
| `run_with_secrets` | Runs an allowed command with secrets injected; output is masked. |
| `request_secret` | Asks a human to add a missing secret (creates a notification). |

It authenticates as an **agent identity** holding only `secrets:read-names` + `secrets:use`. `clavis mcp --agent NAME` starts a one-hour session for that identity with your own `clavis login` and keeps it in memory, so no agent token is written to the MCP config. Logging out ends it. Static agent tokens (`CLAVIS_TOKEN=clv_at_…`) remain for headless agents.

- **Command allowlist is required and deny-all by default.** A human approves patterns (e.g. `npm test`, `go test ./...`, `pnpm dev`) in the UI or with `clavis agents allow`. Allowlists are stored server-side on the identity, not only in `.clavis.yaml`, so the agent can't edit its own allowlist.
- Agent identities can use development and preview environments. Staging and production are denied.
- Every call is audited with the agent's identity and the exact command.
- **Scope of the guarantee:** Clavis controls what reaches the agent through MCP. An agent with an unrestricted shell running as you can do anything you can; the guarantee holds when the agent's shell is sandboxed.
- On Linux, add `--sandbox` to isolate the child process and suppress its output. [Sandbox requirements](./agents).
- **Limitation:** an allowed command still receives the secrets. If that command runs code the agent wrote (e.g. a test file), the agent could exfiltrate values. Masking is a convenience, not a security boundary. Prefer dynamic, short-lived credentials for agent workflows.
