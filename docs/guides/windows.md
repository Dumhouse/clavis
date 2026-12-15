---
description: "Install the Clavis CLI with Scoop, run the server with Docker Desktop, and use clavis login, init, and run from PowerShell on Windows."
---

# Windows and PowerShell

Run the Clavis server with Docker Desktop and use the `clavis` CLI from PowerShell.

::: info Verification scope
The `pnpm` docs build and PowerShell syntax checks were run on Windows. The Scoop installation, Docker Desktop container startup, and live `clavis` CLI commands against a running server are adapted from the [Quickstart](/quickstart) and [Download](/download) pages and were not executed live on this host.
:::

## 1. Install the CLI with Scoop

In PowerShell, add the Dumhouse bucket and install `clavis` (PowerShell 5.1 does not support `&&`, so run these as separate lines):

```powershell
scoop bucket add dumhouse https://github.com/Dumhouse/scoop-bucket
scoop install clavis
```

If you prefer not to use Scoop, prebuilt Windows archives (`windows_amd64` and `windows_arm64`) are listed on the [Download](/download) page.

## 2. Run the server with Docker Desktop

Start [Docker Desktop](https://www.docker.com/products/docker-desktop/) and run the Clavis container:

```powershell
docker run -d --name clavis --restart unless-stopped `
  -p 8080:8080 -v clavis-data:/data `
  ghcr.io/dumhouse/clavis:latest
```

- Backtick (`` ` ``) is PowerShell's line-continuation character (instead of `\` in bash).
- Data and the root key persist in the `clavis-data` Docker volume.

### Claim the instance

Find the one-time setup URL in the container logs using `Select-String` (the PowerShell equivalent of `grep`):

```powershell
docker logs clavis 2>&1 | Select-String setup_url
```

Open that URL in your browser, or open <http://localhost:8080/setup> and retrieve the token directly:

```powershell
docker exec clavis clavis setup-token
```

If you used the [Install wizard](/install) with Docker Compose, run:

```powershell
docker compose exec clavis clavis setup-token
```

## 3. Sign in, initialize, and run from PowerShell

From your project directory in PowerShell:

```powershell
# Sign in via the browser device flow (stores the token in Windows Credential Manager)
clavis login --server http://localhost:8080

# Link this repository to a Clavis project and default environment
clavis init

# List or update secrets
clavis secrets ls
clavis secrets set DATABASE_URL

# Run your command with secrets injected into its environment
clavis run -- npm run dev
```

Use `--` when you want to keep Clavis flags clearly separated from the child command's flags, or pass `clavis run` on its own if `.clavis.yaml` already defines a `run:` command.

## 4. Environment variables in PowerShell

Where Linux/macOS guides use `export`, set session environment variables in PowerShell with `$env:`:

```powershell
$env:CLAVIS_TOKEN = "clv_mt_..."
$env:CLAVIS_SERVER = "http://localhost:8080"
```

To clear them in the current shell session:

```powershell
Remove-Item Env:CLAVIS_TOKEN
Remove-Item Env:CLAVIS_SERVER
```

Those `$env:` values apply only to the current PowerShell session (and child processes it starts, such as `clavis run`).

## 5. Windows-specific behavior

- **Interactive commands (ConPTY):** `clavis run` executes child commands in a Windows pseudo-terminal (ConPTY), so interactive prompts and TUI tools work from PowerShell and Windows Terminal.
- **Paths:** Configuration files like `.clavis.yaml` and YAML/JSON inputs work with standard Windows paths, though forward slashes (`C:/path/to/file`) avoid backslash escaping issues inside quoted strings or YAML values.
- **Line endings (CRLF vs. LF):** If you commit `.clavis.yaml` on Windows with `core.autocrlf=true`, Git converts line endings on checkout/commit. Keep consistent LF or repository `.gitattributes` rules if your team shares `.clavis.yaml` across Windows, macOS, and Linux, and ensure any `.env` files imported via `clavis import` do not carry unexpected `\r` characters when consumed by Linux containers.
- **Shell differences:** PowerShell 5.1 does not support `&&` command chaining or `VAR=val command` inline prefixes. Run commands on separate lines (or use `;` and check `$LASTEXITCODE`) and set `$env:VAR = "val"` before invoking `clavis`.
