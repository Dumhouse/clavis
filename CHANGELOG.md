# Changelog

## v0.4.1 — 2026-12-15

- `clavis setup` is a guided first run: it signs you in, lets you pick or
  create an organization, project and environment, imports your `.env` files
  or lets you type secrets in, and offers the pre-commit hook. `clavis login`
  offers to continue into it from a folder that is not linked yet, and
  `clavis init` can now create an organization or project when none fits.
- Commands that need a sign-in or a linked folder now offer to fix it in a
  terminal ("Sign in now?", "Set it up now?") and run again. `clavis doctor
  --fix` offers the same fixes for everything it finds, asking before each.
- `clavis ci setup github|gitlab` creates a CI identity that trusts the
  pipeline's OIDC token (or a static token with `--static-token`) and prints the
  workflow snippet to paste.
- `clavis secrets rm --all` and `clavis secrets mv` take `--dry-run` to preview
  the change.
- `clavis secrets mv KEY... --from dev --to prod` (or `--all`) moves secrets
  between environments to fix a wrong one, and `--copy` keeps the originals.
  `clavis import` now says which environment it will write to and asks first.
- `clavis help --all` prints the whole CLI reference as plain markdown (`--json`
  for JSON) for AI assistants, and the docs site publishes `llms.txt` and
  `llms-full.txt`.
- `clavis orgs ls` and `clavis orgs create` manage organizations.
- `clavis identities create` takes `--only-env`, a clearer name for
  `--identity-env`, which still works.
- A rejected or expired sign-in now says to run `clavis login` (or that
  `CLAVIS_TOKEN` was rejected), and `clavis doctor` explains the macOS Local
  Network block.
- `clavis secrets rm --all --env dev` deletes every secret in an environment,
  for example after adding them to the wrong one. It lists the keys, asks you
  to type the environment name, keeps history so keys can be rolled back, and
  takes `--yes` and `--json` for scripts.
- `clavis identities create` asks for the name, role, project and environment
  in plain words when you run it in a terminal and leave them out. Scripts and
  `--json` are unchanged, and the result now says what the token can reach, how
  to use it and when it expires.
- When the server can't be reached, CLI commands now say so in plain words
  (and, on macOS, point at the Local Network permission) instead of printing
  the raw connection error.
### Added

- Every authorization denial (`403`) is recorded as an `authz.denied` event in
  the per-org audit hash chain, with actor, requested permission, scope,
  reason, method, path, and request id — closing the gap where brute-force
  permission probing left no trace. Recording is best-effort and can never
  fail the denied request itself.
- Identity token minting accepts a lifetime: `expires_in_days` (clamped to
  [1, 365]; agent tokens [1, 7]) or `ttl_seconds` (rounded up to whole days)
  on `POST /orgs/{org}/identities/{id}/tokens`. Empty body keeps the
  previous 90-day default.

### Fixed

- A request carrying both a session cookie and an `Authorization: Bearer`
  header is now served from the bearer credential only. Previously the session
  won, so an invalid or expired token was silently ignored, audit events were
  attributed to the wrong actor, and a leaked token could not be detected
  while its owner had a live session. Invalid bearers now return `401`.
- Audit chain verification now hashes each event's stored `details` JSON
  verbatim instead of re-encoding it through the typed schema. Editing the
  `details` column directly in the database — including injecting keys the
  schema does not know — used to pass `GET /audit-events/verify` with
  `chain_valid: true`; such edits now break the hash and are reported as a
  corrupt chain at the exact sequence number.
- A rotation run whose provider fails (unreachable webhook or database,
  denied assume-role) now returns a 2xx response with `status: "failed"` in
  the run payload instead of an opaque `500 internal_error`. The failure is
  already recorded in the run history and the audit log; the API no longer
  hides it. `POST leases` on a dynamic config whose engine endpoint is
  unreachable returns `422 validation_failed` with the provider detail
  instead of a 500.
- Concurrent writes of the same secret no longer fail with `500`: the write
  that loses the version race returns `409` with code `stale_write` and a
  re-read-and-retry hint. Stored versions remain gapless.

### Security

- `golang.org/x/net` is 0.64.0 in the CSI driver and operator modules too,
  fixing GO-2026-7051 and GO-2026-7052 there. The main module, Go 1.27.5 and
  minimatch 11.0.10 were already updated.
- The Python SDK is built from a hash-locked `requirements-build.txt` in CI and
  in the PyPI publish workflow.
- The SSO and SAML sign-in callbacks set the session and CSRF cookies one at a
  time. The session cookie was already `HttpOnly`; nothing changes for users.

## v0.4.0 — 2026-12-02

### Added

- Clavis signs audit checkpoints automatically and can export them to separate storage. Verification rejects untrusted signing keys.
- Create and restore encrypted portable secret archives in the web app or CLI. Instance operators can use a local browser interface for full database backups.
- MCP supports opt-in Linux isolation for secret-bearing commands and scoped schema access for agent sessions.

- Fly.io app secrets can be synced with `clavis syncs create --provider
  flyio --flyio-app <app>` through the Machines API, with drift checks on
  secret names and reusable platform tokens. Running Machines keep the values
  they booted with until the app is redeployed.
- The root key can be wrapped by Azure Key Vault (`keys.provider: azure-kv`).
  Clavis uses workload identity (AKS, GitHub Actions), the App Service and
  Container Apps identity endpoint, or managed identity, with no static
  secrets in the configuration. The wrapped key file records the Key Vault
  key id, so rotating the key version does not lock the database out.
- A recorded tour of the web UI in the README, made by
  `CAPTURE_GIF=1 node scripts/capture-screenshots.mjs` from `web/`.
- `clavis healthcheck` asks the server on this machine whether it is ready, and the Docker image now runs it as its
  `HEALTHCHECK`, so `docker ps` and `docker compose up --wait` know when
  Clavis is healthy.
- `deploy/compose.yaml` is a production setup: pinned version in `.env`, daily
  backups to their own volume, read-only filesystem, no extra privileges. The
  install wizard's compose file also turns on backups and uses `--wait`.
- `deploy/update.sh VERSION` updates a Compose install: it backs up the data
  volume, pulls, starts, waits for healthy, and rolls back if the new version
  does not start. A rollback also restores the data, since the new version may
  have migrated it. The backup leaves out the root key, and the script only
  touches the volume of its own Compose project.
- The server checks its root key against the database at startup. It refuses
  to start with a key that cannot open the existing org keys (a mistyped
  `CLAVIS_ROOT_KEY`, a key from another install), and the file provider no
  longer creates a new `root.key` for a database that already has data.
- `.env.example` and the self-hosting guide show how to keep the root key in
  `.env` instead of the data volume, for new and existing installs.
- Container images are signed with cosign (keyless) on release, and the release
  check verifies the signatures. Base images are pinned by digest and grouped
  in Renovate updates; CI checks that the two Dockerfiles' runtime stages match.
- The install wizard's compose file and `docker run` command now run with a
  read-only filesystem, no capabilities and no extra privileges, like
  `deploy/compose.yaml`. The Docker CI job also checks that a missing root key
  stops the server instead of replacing the key.
- `.dockerignore` keeps `.git`, `node_modules`, local data, keys and `.env`
  files out of the image build context.
- Docs: health check and "Updating a Docker install" in the self-hosting guide.
- `clavis doctor` checks the project's `.env` files with git: ones the next
  commit could include, ones already tracked, and ones that were ever
  committed (the keys stay in the history, so rotate them). It looks at the
  repository root, the current folder and the folder of `.clavis.yaml`, and
  matches `.env`, `.env.*`, `.envrc` and `*.env` in any case, skipping
  templates such as `.env.example`. Only names are read. Untracked files are
  not reported in CI. If git cannot answer, the line says so instead of
  staying silent.
- `committed_env_files` in `.clavis.yaml` lists `.env` files committed on
  purpose (for example Next.js defaults), so doctor does not warn about them.
- `clavis import --provider bitwarden` imports from Bitwarden Secrets Manager
  through the user's own `bws` CLI and `BWS_ACCESS_TOKEN`, with the same dry
  run and conflict handling as the other providers.
- A dependency-free Ruby client in `sdk/ruby`, with `Clavis.fetch_secrets` and
  `Clavis.load_secrets` matching the Node.js and Python clients.
- Dynamic credentials can target MySQL and MariaDB: `clavis lease setup
  --engine mysql` creates a user per lease with configurable privileges and
  drops it on revoke or expiry. `clavis rotation create --provider mysql`
  rotates a user's password.
- `clavis codegen --lang rust` generates a Rust struct and env loader with
  `load`, `load_for` and `load_from`, using only the standard library. CI
  compiles the generated code with `cargo check`.

### Changed

- `clavis export -o FILE` asks git whether the file is ignored, so wildcard,
  nested and negated `.gitignore` rules count, and it warns when the file is
  already tracked.

## v0.3.4 — 2026-11-15

### Added

- The Node.js and Python clients are packaged as `@dumhouse/clavis-client`
  (npm) and `clavis-client` (PyPI), and the Dev Container Feature as
  `ghcr.io/dumhouse/clavis/clavis`. A new release workflow publishes them once
  each channel is turned on (see Releasing). CI tests and builds both clients.
- `scripts/scan-history.sh` is removed: `clavis scan --history` replaces it.
- Docs: a guide to consoles and masking (with and without `--no-mask`,
  side by side) and a FAQ for the common problems.
- `clavis run` in a terminal now prints one line at the end when it hid
  secret values, with the `--no-mask` command to read them on your own screen.
- `clavis doctor` checks that `clavis run` can give consoles a terminal, and,
  in a git repository, whether a pre-commit hook stops secrets from being
  committed.
- Docs: the apt and rpm repositories on Cloudsmith are public. Install with
  the setup scripts shown on the CLI page.
- CI runs the terminal and masking tests on macOS as well as Linux.

- `clavis run --reveal KEY` shows the named secrets in a console and keeps the
  rest masked (terminal only).
- `clavis prompt` prints the project and environment for your shell prompt
  (`--shell bash|zsh|fish` prints the setup), and production stands out.
- Shell completions ship in the `.deb`, `.rpm` and `.apk` packages, the release
  archives and the Homebrew cask.
- `clavis init` recognizes `bin/dev`, `Procfile.dev` and Phoenix projects.
- `clavis doctor` warns when an environment's secrets have not changed in 90
  days (names and dates only).
- Docs: guides for CircleCI, Kubernetes and hosting platforms (Vercel, Fly.io,
  Render), and a GitHub workflow that fails a pull request on a leaked token.
- CI runs the CLI against a real server (`scripts/cli-e2e.sh`).

- `clavis secrets duplicates` finds secrets that share a value (under different
  keys, or across environments, flagged when production is involved) and
  `clavis env similar` shows how alike each pair of environments is. Values are
  compared on your computer and never printed. The web Compare tab shows the
  same findings.
- `clavis env rm SLUG` deletes an environment (the web app already could),
  with a typed confirmation, or `--yes` in scripts.
- `clavis scan --history` scans every line any commit on any branch added, so
  deleted secrets are found.
- `clavis admin verify-backup FILE` checks that a backup decrypts, opens,
  upgrades to this version's schema and holds data, without touching the live
  database.
- `clavis run` uses a Windows pseudo console (ConPTY, Windows 10 1809 and
  later), so consoles show their prompts there too.
- Small Node.js and Python clients (`sdk/`) that fetch an environment's
  secrets at start-up, an Arch Linux PKGBUILD and a Dev Container Feature
  (`packaging/`, `devcontainer/`).
- CI runs the terminal tests on Windows as well as macOS and Linux.
- The README shows a GIF recorded from a real server and CLI
  (`scripts/demo/`).

### Fixed

- Rotation reports old credential revocation failures, and webhook revoke and rollback accept an empty success response.
- `clavis init` rejects an unknown explicit project instead of linking a different one.
- Machine tokens resolve custom roles by ID and fail closed for legacy name-only roles. Recreate legacy custom-role identities to reassign them.

- Tables in a terminal were misaligned: column widths counted the color codes
  of the bold header. Widths are now measured without them.
- The masked-output hint quotes the command so it can be pasted back as is.
- Audit events could also be lost on Postgres when appends raced on the
  chain's sequence number; appends to one organization's chain now take a
  lock and wait their turn.
- Audit events could be lost on SQLite when several requests wrote at once,
  for example the web Compare view revealing every environment in parallel:
  the insert failed with "database is locked" instead of waiting. Write
  transactions now take SQLite's write lock up front, so they wait their turn.
- `clavis env diff` said values are "compared server-side" and its reference
  said they are not compared. It fetches values (audited), compares them on
  your computer and never prints them; both now say so.
- `clavis doctor` no longer reports a working CI or machine token as refused.
  Those tokens cannot read their own profile; doctor now checks them against
  the project instead.
- `clavis run` no longer looks frozen with interactive programs such as
  `rails c`, `irb` or `psql`. Two causes: output masking held back the last
  bytes of every write (as many as the longest secret) until more output
  arrived, so a prompt with no newline never appeared; and the program's
  output was a pipe, so many programs (Ruby's console among them) printed no
  prompt at all. In a terminal, the command now runs on a pseudo-terminal
  (Linux and macOS) with masking applied to its output, and masking holds back
  only bytes that could still become part of a secret. Scripts and CI keep
  pipes. `--no-pty` turns this off.

## v0.3.3 — 2026-11-14

### Added

- `clavis help` is now a full-screen browser in a terminal: group tabs, a
  searchable list, a live preview with numbered examples that you can copy
  (`c`) or edit and run (`r`, with a "type yes" check for production and
  destructive commands), starred commands (`f`) and the ones you open most
  first, mouse and resize support, and a header that shows where commands
  will run and the next step (sign in, link the folder).
- `clavis help --tour` is a guided first run (sign in, link, store, run,
  doctor) that asks before each step and checks it worked.
- Help menu in the web app (documentation, shortcuts, Discussions, issues)
  with "Copy diagnostics" for bug reports.
- Leave an organization, or delete it (owners), from Org settings → Leave or
  delete. New endpoint `POST /api/v1/orgs/{org}/leave`; the last owner can't
  leave.
- The setup checklist adds "Invite a teammate" and "Connect CI" for owners
  and admins, ticked from real data.
- A release workflow that mirrors the GitHub action to `dumhouse/clavis-action`
  for the Marketplace (off until the repository and token exist; see the
  releasing guide).
- GitLab CI include file (`integrations/gitlab/clavis.gitlab-ci.yml`) and a
  pre-commit hook (`clavis-scan`), with guides.
- `clavis doctor` checks the CLI install, `.clavis.yaml`, the server address
  (and where it came from), reachability, HTTPS trust, the server and CLI
  versions, the clock, the sign-in and project access, and prints the command
  that fixes each problem. `--json` for scripts; exit code 1 on failures.
- `clavis help` is rebuilt from the CLI reference: a grouped overview with a
  "Start here" section, a page per command with examples and a docs link,
  `--search`, and, in a terminal, a finder you type into (↑/↓, Tab, Enter).
- `clavis upgrade` installs the latest release the way Clavis was installed:
  it runs `brew`, `scoop`, `winget` or `go install` after you confirm, or,
  for the install script and downloaded binaries, downloads the release,
  checks it against `checksums.txt` (and its cosign signature when `cosign`
  is installed) and replaces itself. Docker, Helm, packages and source
  builds get the command to run. `clavis update` only checks.
  `--version`, `--download-base` / `CLAVIS_DOWNLOAD_BASE` and `--yes` are
  supported; `clavis upgrade ARCHIVE [--install]` still verifies a
  downloaded archive.

- Update notices. The server checks GitHub once a day for a newer release
  and shows owners and admins a notice with the command that updates this
  install; "Later" hides it for a week. The CLI prints a short note at most
  every three days and warns when it and the server differ in minor version.
  Both work out how Clavis was installed (Homebrew, Scoop, WinGet, Docker,
  Helm, .deb, .rpm, .apk, `go install`, the install script, or a build from
  source) and show the matching command. `clavis update` checks right away.
  The check sends nothing about the install; turn it off with
  `CLAVIS_UPDATE_CHECK=false` (server and CLI),
  or point it at a mirror with `CLAVIS_UPDATE_CHECK_URL`. New endpoint:
  `GET /api/v1/system/update`.
- Date format, time format and fonts are saved to your account
  (`PATCH /api/v1/auth/preferences` takes `date_format`, `time_format`,
  `font` and `font_mono`, and keeps fields you leave out), so they follow you
  to other browsers.
- "Not logged in" errors say where the server address came from and, when
  you are signed in to a different server, how to use it.
- The key panel's environment tabs show each environment's version, or
  "inherited" / "unset", with the last update in the tooltip.
- New docs pages: Using the web app, and Updating Clavis.
- Web unit tests (`pnpm --dir web test`) for date parsing and formatting.
- The Clavis action works on Forgejo and Gitea Actions as well as GitHub:
  `environment: prod` plus a machine token loads that environment into the job.
  It installs the CLI itself (checksum verified), keeps multi-line values,
  masks secrets, and takes `server-fingerprint` or `ca-cert` for self-signed
  servers. This gives Forgejo, which has no deployment environments, separate
  staging and production values under the same names. The old `export`,
  `export-env` and `export-project` inputs still work; the `secrets-json`
  output was removed, since it put every value into step outputs.
- Integrations page reworked around the two ways to deliver secrets: **CI
  access** (jobs fetch from Clavis with a machine token) and **syncs** (Clavis
  pushes into a platform with that platform's access token, now called saved
  credentials). A setup guide asks for the platform, recommends one way with
  the reasons and the platform's limits (for example, Forgejo has no
  per-environment secrets), then creates the CI tokens and writes the workflow,
  or opens the sync form. Wider sync form with an explanation panel; it lists
  the repositories a Forgejo, GitHub or GitLab token can reach, flags missing
  admin rights, and warns when two syncs would overwrite each other in the same
  repository. Syncs now report their target (`target` in the API).
- The CI setup maps a branch to each environment (or deploy by hand), writes
  one load step per environment, and can store the new tokens as repository
  secrets for you (`POST …/syncs/ci-secrets`, `CLAVIS_*` names only). For
  Forgejo it offers the action from GitHub, from a mirror on your Forgejo, or
  plain `run:` steps without the action.
- `clavis export --format github-env` (and so the Clavis action) reports failures as annotations with the cause and fix
  (empty or rejected token, wrong environment, untrusted certificate,
  unreachable server) and warns when an environment has no values.
- Integrations opens on CI access; adding a sync goes through the guide, which
  lists only platforms Clavis can push to.
- Shared sets page reworked: a list of sets and the selected set, with keys
  grouped into secrets, variables and files, inline editing, "Show values",
  renaming (`PATCH /orgs/{org}/sets/{slug}`; the slug stays) and "Use in an
  environment". Using a set is shown as the live link it is: nothing is copied.
- `clavis login` remembers the server, so `clavis init` and other commands
  in a new directory use it instead of `http://localhost:8080`.
- Fixed: adding or signing in with a passkey failed with "can't access
  property replace" (the WebAuthn options were passed one level too deep).
  On an IP address, where browsers refuse passkeys, the app now says so. On a
  self-signed server it explains that passkeys need the certificate trusted on
  this computer, and a refused passkey says that instead of a generic error.
- Organizations can be created and renamed (name and slug) from the
  organization menu in the sidebar.
- The hint bar and the shortcuts sheet (`?`) show the Clavis version.
- Fixed: importing the same .env again showed secrets as changed when they
  weren't (the secret list carries no secret values, so every secret looked
  different), and wrote a new version of every key. A new endpoint,
  `POST …/environments/{env}/secrets:compare`, compares values on the server
  and returns only new / changed / same per key; it needs permission to read
  values and is audited as `secret.compare`. The import now skips unchanged
  keys and keeps the kind and folder of existing keys.
- The import dialog is full-height: paste or load a file on the left, map keys
  on the right with filters (new, changed, unchanged), masked values with
  "Show values", a checkbox per key, and folder and kind for all checked keys
  at once. Folders are picked from the environment's existing folders or typed
  as new ones; new keys get a suggested kind (variable for `*_HOST`, `*_PORT`,
  `NODE_ENV`, `VITE_*`…, file for multi-line values).
- The secret generator shows the value as soon as it opens and explains how
  each type is made. "JWT signing key" is labelled as the HMAC key that signs
  tokens (32/48/64 bytes for HS256/384/512). Key pairs show the private and the
  public key, save the private key as a file and can save the public key as
  `…_PUBLIC_KEY`. RSA can be 2048, 3072 or 4096 bits. New types: AES-256 key,
  numeric code, and a letters-and-digits token.
- Compare shows every environment side by side instead of two, can hide
  environments, and can include identical keys. Any value can be copied to
  another environment from its cell.
- The secrets table fits the page (columns share the width; "Wide values"
  still scrolls), rows stay one line high, each key shows whether it is a
  secret, variable or file, and the toolbar filters by kind or groups the
  table into sections.
- Add secret has cards for Secret, Variable and File, loads or drops a file
  into the value, can generate the value, and has an Advanced section: folder,
  expiry date, comment, tags, provider URL, runbook notes and the change
  message (shown in the key's History).
- History can preview any earlier version before restoring it
  (`GET …/secrets/{key}/versions/{version}`, audited as a reveal; production
  asks for a reason).
- "Edit value" in the key panel loads the current value into the editor
  (audited as a reveal; production asks for a reason), so a typo can be fixed
  without retyping it. "Replace with a new value…" still starts empty.
- Date fields (Expires on) follow the date format setting instead of the
  browser's language, accept typed dates, and keep a calendar picker.
- A Generate icon next to Add secret, and Generate buttons in Replace value
  and in the table's inline edit.
- The filter also searches tags, comments, folders, owner groups and variable
  values, and several words must all match. The secrets header counts all
  keys, and folder counts are distinct keys.
- Group by kind is now the default.
- "Reveal all" shows every value in the table at once; production asks for a
  reason. The list endpoint takes an optional `reason`, recorded in the audit.
- Settings → Appearance: date format (31.12.2026, 31/12/2026, 12/31/2026,
  2026-12-31), 24- or 12-hour time, and the interface and code fonts (Geist,
  Manrope, Inter, IBM Plex Sans, JetBrains Mono, IBM Plex Mono or system
  fonts). Fonts are bundled and load only when chosen. Saved in this browser.
- Builds outside a release tag are stamped `0.3.2+dev.<commit>[.dirty]`
  (latest release, commit, uncommitted changes) by `scripts/version.sh`, used
  by `make build`. `GET /api/v1/version` adds `built`. The web UI shows a
  development build as `0.3.2 dev 14.11.26 14:23*` (commit in the tooltip)
  and a release as `v0.3.3`.
- Fixed: with Wide values on, hovering a row widened the other environments'
  cells (their copy/edit buttons took space) and pushed the last
  environment out of view. The buttons now float over the cell.
- Fixed: dialogs focused their close button instead of the first field, so
  typing right away went nowhere and Enter closed the dialog.
- Fixed: keys from shared sets showed as "106751 days old" in Health; they
  now carry the set's timestamps and are not reported per environment.
- The CI setup lists the repositories a saved platform token can see. Shared
  set files can be loaded from disk, and a set can be used in all of a
  project's environments at once.
- Saved sync credentials are now called platform tokens in the app (still
  `connections` in the API and CLI). Forms ask for the server URL before the
  token, so the "Create a token" link points at your own server.
- `clavis export --format github-env` appends values to `$GITHUB_ENV` with
  masking and multi-line support.

### Changed

- `clavis tokens` is the main name for `clavis connections` (the web app calls
  them platform tokens). The old name keeps working.
- Shorter, clearer command names: `clavis sets use` (was `sets import`),
  `clavis access ls` (was `access requests`) and `clavis lease setup` (was
  `lease config-create`). The old names keep working.
- `clavis link` is now another name for `clavis init` (it ran the same code),
  and `clavis agents revoke` is `clavis agents disallow`, so it isn't
  confused with `clavis identities revoke`. The old names keep working.
- The CLI's update notes are turned off with `CLAVIS_UPDATE_CHECK=false`, the
  same variable as the server.
- Setting only `CLAVIS_DB_DSN` now selects Postgres; before, the server stayed
  on SQLite and ignored it unless `CLAVIS_DB_DRIVER=postgres` was set too.
- Sidebar: Secrets (projects, shared sets, integrations, health), Access
  (members, agents, who has access, access requests, audit log) and Settings.
- CI snippets pin the Clavis action to this server's release (a development
  build uses the release it comes after) instead of a fixed tag.
- `/shared-sets` redirects to Shared sets instead of a "coming soon" page, and
  in-app doc snippets show this server's address.
- The setup checklist only needs the first three steps. "Invite a teammate"
  and "Connect CI" are marked optional, never block it, and the whole card
  can be dismissed for good.
- Fixed: an agent or machine reading secrets logged `record reveal event
  failed` (a database foreign-key error) on every read. Reveal history is for
  people, so machines are skipped; their reads stay in the audit log.
- The setup checklist ticks "Connect the CLI" once you sign in with
  `clavis login`, and hides when every step is done. The sessions list names
  CLI sessions "Clavis CLI".

## v0.3.2 — 2026-11-13

### Added

- `CLAVIS_OUTBOUND_ALLOWLIST` (`security.outbound_allowlist`): IPs or CIDRs that syncs,
  webhooks, SSO discovery and audit exporters may reach even though they are
  private, for example a Forgejo or Vault on your LAN. Everything else private
  stays blocked, and the blocked-address error now names this setting.
  The Helm chart exposes it as `security.outboundAllowlist`.

### Fixed

- Removing a member now opens their offboarding checklist of revealed secrets
  straight away, instead of leaving it unreachable once they vanish from the
  members list. The offboarding report says whether the person was removed.

## v0.3.1 — 2026-11-13

Finishes the v0.3.0 release, whose run stopped at the winget step before the
Cloudsmith packages, the Docker Hub description and the Helm chart.

### Added

- The Helm chart is published to `oci://ghcr.io/dumhouse/charts/clavis` with
  every release. The chart version and `appVersion` are the release version, so
  `--version 0.3.1` installs Clavis 0.3.1. Each chart is signed with cosign,
  is only published from a release tag, and a published version is never
  overwritten. The docs site has an install, verify and upgrade guide.
- CI installs the chart into a kind cluster on every pull request.
- A manual Release backfill workflow re-runs the Cloudsmith, Docker Hub and
  Helm steps for a tag, from that tag.

### Fixed

- A failure to open the winget pull request no longer fails the release; it is
  a warning, and the pull request is opened by its own step.
- `cloudsmith-cli` is installed into a virtual environment, which newer Ubuntu
  runners require.

## v0.3.0 — 2026-11-13

### Added

- Built-in HTTPS with `CLAVIS_TLS`: `self-signed` (a certificate for the base URL
  host, renewed automatically), `file` (your certificate, reloaded when it
  changes) and `acme` (Let's Encrypt). The default stays `off` for localhost and
  reverse proxies. With TLS on, the HTTP port redirects to HTTPS and keeps
  `/healthz` and `/readyz`.
- `clavis setup-token` prints the first-run token, so
  `docker exec clavis clavis setup-token` works in the distroless image.
- The server log prints a setup link with the token built in
  (`/setup#token=…`), and the setup page fills the token from it.
- `CLAVIS_SETUP_TOKEN` presets the setup token and `CLAVIS_SETUP_OWNER_EMAIL`
  locks the owner email, for compose files and automation.
- An install wizard on the docs site writes a `compose.yaml` for localhost, a
  home lab, a public domain, or a reverse proxy.
- New docs page: HTTPS and certificates.
- First-run setup only asks for the owner account. A welcome flow after sign-in
  names the organization, creates the first project and shows how to connect
  an app for your OS (macOS, Windows, Linux) and stack (Node.js, Python, Go,
  Ruby, PHP, Java, .NET, Rust, Docker Compose, or any command). The setup API
  accepts `skip_project`, and `org_name` is now optional.
- The setup page explains where to find the token, with copy buttons, and warns
  when the connection is not encrypted. The projects page shows the four CLI
  steps (install, login, init, run) with copy buttons.

- `clavis run` no longer needs `--`: Clavis stops reading its own flags at the
  first word of your command, so `clavis run rails s -p 3001` works. The old
  `clavis run -- …` form still works.
- `run:` in `.clavis.yaml` saves a default command, so a plain `clavis run`
  starts your app. `clavis init` fills it in for npm, pnpm, yarn and bun
  scripts, Rails, Django, Laravel, Go, Rust, Maven, Gradle and Docker Compose.
- The CLI handles self-signed servers without copying certificates around: on
  first contact `clavis login` shows the SHA-256 fingerprint and asks once, like
  SSH. The answer is pinned to the server's public key, which the server keeps
  across renewals and host changes; a changed key stops the CLI with a warning
  and needs `trust` typed to accept. New `clavis trust add|ls|rm` (with
  `--fingerprint` for scripts) and the variables `CLAVIS_SERVER_FINGERPRINT`,
  `CLAVIS_CA_CERT` and `CLAVIS_TRUST_FILE`.
- `clavis admin tls-info` shows the served certificate and its fingerprints.
  On a self-signed server, the app's connect guide and Docs page show the
  same fingerprint next to `clavis login`.
- Let's Encrypt with the DNS challenge (`CLAVIS_ACME_DNS=cloudflare|duckdns`)
  gives a LAN-only server a publicly trusted certificate, wildcards included.
  A temporary certificate keeps HTTPS up until issuance, failures retry with
  backoff, renewal runs in the background, and propagation is checked on the
  zone's own nameservers (works with split DNS). `CLAVIS_ACME_DNS_TOKEN_FILE`
  reads the token from a Docker secret.
- Self-signed certificates now renew while the server runs, keeping the key.
- `clavis admin reset-password EMAIL` prints a one-time password reset link,
  for servers without email (SMTP). The reset is audited.
- A new CLI reference with a page per command (usage, flags with defaults,
  titled examples, related commands) plus pages for `.clavis.yaml`,
  environment variables, exit codes, output, offline cache, overlays and shell
  completion. It is generated from the command tree and
  `internal/cli/reference.yaml` (`make docs-cli`), and the in-app docs, the
  docs site and `clavis <command> --help` examples all use it. Tests fail when
  a command is undocumented or an example uses a flag that doesn't exist.

### Fixed

- Signing in at a plain `http://` LAN address no longer fails with "Sign in to
  continue": Clavis uses non-Secure cookies there and logs a warning.

### Changed

- Docs and examples publish the web UI on port 80 (`-p 80:8080`) and use
  `--restart unless-stopped`.

## v0.2.5 — 2026-11-13

Includes everything that v0.2.3 and v0.2.4 were meant to ship.


### Added

- Releases upload `.deb` and `.rpm` packages to Cloudsmith, so Debian, Ubuntu,
  Fedora and RHEL systems can install from an apt or rpm repository.
- A post-release check pulls and runs both container images and confirms the
  release assets, Homebrew cask and Scoop manifest list the new version.
- Releases open a pull request to `microsoft/winget-pkgs`, so Windows users can
  install with `winget install Dumhouse.Clavis` once the package is accepted.
- Release notes open with a download table by operating system and CPU, then
  install commands, and explain which files are only for verification.
- A Download page on the docs site builds the same table from the latest release.
- Releases sign archives and `checksums.txt` only, so a release has about 27
  files instead of 39. Packages and SBOMs are verified through the signed
  checksums.
- Publishing a release now waits for a maintainer's approval, and release tags
  are protected from being moved or deleted.
- `SUPPORT.md`, a pull request template, an OpenSSF Scorecard workflow, and real
  security and conduct contact addresses.
- The container image carries OCI title, description, documentation and vendor
  labels, and its Docker Hub overview is published on every release.
- The docs site includes an OCI Helm installation and upgrade guide.

### Fixed

- Publishing the Homebrew, Scoop and winget updates failed in v0.2.3 because of
  how the repository tokens were written in the release configuration.
- The winget submission is off until `WINGET_ENABLED` is set, so a problem with
  it can no longer stop a release before the later steps run.
- GoReleaser no longer fails a local snapshot when the Homebrew or Scoop token
  is unset.
- `deploy/compose.yaml` pulls `ghcr.io/dumhouse/clavis` instead of an image
  name that does not exist.

## v0.2.4 — 2026-11-13

Incomplete release: the winget submission failed and stopped publishing before the
Cloudsmith upload, Docker Hub description and verification. Use v0.2.5.

## v0.2.3 — 2026-11-13

Incomplete release: publishing stopped partway. Use v0.2.5.

## v0.2.2 — 2026-11-13

### Added

- Container image published to Docker Hub (`dumhouse/clavis`) as well as
  `ghcr.io/dumhouse/clavis`, as one multi-arch image.
- Homebrew install through a cask: `brew install dumhouse/tap/clavis`. It
  replaces the formula published in v0.2.1.
- Releasing guide covering tags, tokens and each distribution channel.

### Changed

- Release configuration moved to GoReleaser's `dockers_v2` and
  `homebrew_casks`.

## v0.2.1 — 2026-11-13

### Added

- `.deb`, `.rpm` and `.apk` packages attached to every release.
- Scoop bucket for Windows: `scoop bucket add dumhouse https://github.com/Dumhouse/scoop-bucket`.
- Homebrew tap with a formula (replaced by a cask in v0.2.2).
- Helm chart metadata for Artifact Hub, and a workflow that publishes the chart
  to `oci://ghcr.io/dumhouse/charts`.
- Documentation: guides for replacing `.env` files, GitHub Actions and coding
  agents; comparison pages for Vault, Infisical and Doppler; a Changelog page; a
  custom 404 page; per-page meta descriptions.

### Fixed

- Install documentation described Homebrew, Scoop, winget, apt and a Docker Hub
  image that did not exist yet; it now describes what ships.
- The account menu and appearance switch now include their visible text in their
  accessible names.
- A malformed SAML response now fails the login instead of risking a panic in the
  response parser.

## v0.2.0 — 2026-11-13

### Added

- Secrets manager with SQLite/Postgres, embedded React UI, and single binary.
- Typed schema, validation, `clavis check`, `schema pull/push/infer`, and
  TypeScript/Go/Python codegen.
- Dynamic PostgreSQL and AWS STS credentials with leases and revocation.
- Rotation policies for PostgreSQL, AWS IAM, and webhooks.
- JIT access requests, multi-approver email/Slack links, break-glass, change
  freezes, and access reviews.
- AI agent identities, server-side command allowlists, `clavis mcp`, and the
  Identities activity view.
- Forgejo Actions sync (Codeberg, self-hosted Forgejo, and Gitea) for
  repository and organization secrets and variables, with drift checks.
- `clavis mcp --agent NAME`: a one-hour agent session started with your own
  login and kept in memory, so MCP configs hold no token. Logging out or
  revoking the parent token ends it.
- Client-side encrypted share links, offline encrypted cache, scan, export,
  importers for Infisical/Doppler/Vault/1Password/AWS/GCP.
- Kubernetes operator, Helm chart, External Secrets webhook integration, and
  Secrets Store CSI driver.
- Audit hash chain, signed checkpoints, exporters, health dashboard, offboarding
  assistant, Shamir unseal, and encrypted backup/restore.

### Security

- Argon2id passwords, TOTP/passkeys, OIDC/SAML/SCIM, scoped tokens, OIDC/AWS/GCP
  workload federation.
- AES-256-GCM envelope encryption, encrypted key names, blind indexes, CSRF,
  CSP, SSRF guard, audit redaction.
- cosign-signed releases, SBOMs, SLSA provenance workflow, fuzz targets.

## v0.4.0

- Developer magic: schema, checks, codegen, agents, MCP, overlays, branch
  environments, generator, expiry, shell, watch, cache, scan, share links,
  Vault sync.

## v0.3.0

- Postgres, multi-replica, workload identity, KMS, shared sets, previews, syncs,
  operator, ESO.

## v0.2.0

- Teams, RBAC, audit, MFA/passkeys, sessions, protected environments, personal
  overrides.

## v0.1.0

- Core secrets, environments, encryption, CLI, web UI.
