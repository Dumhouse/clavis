# CI and machine tokens

Local use needs only `clavis login` and `clavis init`. CI runners and other
non-interactive machines cannot complete the browser login, so they authenticate
with a token instead.

## Minimum setup

If the repository commits `.clavis.yaml` (written by `clavis init`), a job needs
only the token, plus the server URL when the instance is not on localhost:

```sh
export CLAVIS_TOKEN=clv_mt_…                       # from the CI secret store
export CLAVIS_SERVER=https://clavis.example.com    # only when not localhost
clavis run npm test
```

`.clavis.yaml` supplies the organization, project, and default environment.

## When to set the scope variables

Set these when there is no `.clavis.yaml`, or when a job targets a different
environment than the default:

```sh
export CLAVIS_SERVER=https://clavis.example.com
export CLAVIS_ORG=acme
export CLAVIS_PROJECT=web-app
export CLAVIS_ENV=staging
export CLAVIS_TOKEN=clv_mt_…
clavis run npm test
```

Precedence for every setting is: **CLI flag → environment variable →
`.clavis.yaml` → default**.

- `CLAVIS_ENV` defaults to `dev`.
- `CLAVIS_TOKEN` always wins over the token saved by `clavis login`, so unset it
  when you switch back to interactive use.
- `.clavis.yaml` is safe to commit; it never contains secrets.

## Fastest setup: `clavis ci setup`

For GitHub Actions and GitLab CI, one command creates the identity and prints
the pipeline config to paste:

```sh
clavis ci setup github      # or: clavis ci setup gitlab
```

In a terminal it reads the repository from your git remote and asks what is
left (which branch, if only one may use it). By default the identity trusts the
pipeline's own short-lived OIDC token for that repository, so there is no
secret to store in CI. It is limited to the linked project and environment and
to the Developer role (`--role` changes that). For a self-hosted GitLab add
`--issuer https://gitlab.example.com`. If your platform can't issue an OIDC
token, `--static-token` creates a machine token and tells you where to store
it. In scripts pass the CI system and `--repo owner/name`; `--json` returns the
identity, the token (static mode) and the workflow text.

The sections below explain each part, for when you want to do it by hand.

## Create the token

1. Open **Agents & machines** in the web app.
2. Choose **Add agent or machine → A machine**.
3. Pick a role, project, environment glob, and expiry. Prefer the narrowest
   scope and shortest expiry that work.
4. Copy the `clv_mt_…` token once and store it in the CI secret store.

The same operation from the CLI. In a terminal, run it with nothing else and it
asks for the name, what the identity may do, which project and which
environment, in plain words:

```sh
clavis identities create
```

In scripts and for AI agents nothing is asked; pass everything as flags:

```sh
clavis identities create ci-deploy --role Developer --project web-app --only-env staging
```

Without `--role` the identity is a Developer. Without `--project` and
`--only-env` it can reach every project and environment, so set both to
the narrowest scope that works. Tokens last 90 days unless you pass
`--expires-in-days`. The command prints the token once, how to use it
(`CLAVIS_TOKEN=<token> clavis run -- <your command>`), and how to revoke it
with `clavis identities revoke NAME`. Add `--json` for machine-readable output.

Tokens are stored hashed and cannot be read again. Rotate them on the same page
or with `clavis identities` commands.

## GitHub Actions

```yaml
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4 # brings the committed .clavis.yaml
      - run: clavis run npm test
        env:
          CLAVIS_SERVER: https://clavis.example.com
          CLAVIS_TOKEN: ${{ secrets.CLAVIS_TOKEN }}
```

Install the Clavis binary earlier in the job. If `.clavis.yaml` is not
committed, add `CLAVIS_ORG`, `CLAVIS_PROJECT`, and `CLAVIS_ENV` to `env`.

Or let the Clavis action install the CLI and load one environment into the
job:

```yaml
      - uses: dumhouse/clavis/integrations/github-action@v0.3.3
        with:
          server: https://clavis.example.com
          token: ${{ secrets.CLAVIS_TOKEN }}
          environment: staging
```

## Forgejo and Gitea Actions

Forgejo has no deployment environments, so one repository can't hold separate
staging and production values for the same name. Store one machine token per
environment and load the right one at run time with the same action:
[Forgejo and Gitea Actions](./guides/forgejo-actions-secrets).

## GitLab CI

```yaml
test:
  script:
    - clavis run npm test
  variables:
    CLAVIS_SERVER: https://clavis.example.com
    CLAVIS_ENV: staging
  # CLAVIS_TOKEN comes from a masked, protected CI/CD variable.
```

## Workload identity instead of a long-lived token

If the pipeline can request a short-lived OIDC token (GitHub Actions, GitLab,
Kubernetes), configure an identity with OIDC trust and exchange the platform
token for a Clavis token:

```sh
TOKEN=$(curl -sS https://clavis.example.com/api/v1/auth/oidc \
  -H 'Content-Type: application/json' \
  -d "{\"org\":\"acme\",\"identity\":\"github-actions\",\"token\":\"$OIDC_TOKEN\"}" |
  jq -r .token)
export CLAVIS_TOKEN="$TOKEN"
```

The exchange is audited and the resulting token is short-lived. See
[agents.md](agents.md) for identity setup and claim conditions, and
`clavis identities create --help` for the OIDC flags.

## Security notes

- Never commit a token or pass it as a command-line argument; use the CI secret
  store and an environment variable.
- Scope each identity to one project and the environments it needs.
- Use the shortest practical expiry and rotate on a schedule.
- Revoke the token when a pipeline or person no longer needs it.
- Prefer workload OIDC for cloud pipelines; use static machine tokens only where
  the platform cannot issue an OIDC token.

## Check a token's scope

A valid token can still receive a 403 if its permissions or scope do not match
the request. Call `GET /api/v1/auth/token-info` with that token to see its
organization and project slugs, environment and path constraints, permissions
per binding, and expiry. A permission listed in one binding does not apply to
another binding's scope. Resource policies still apply.

```sh
curl -fsS -H "Authorization: Bearer ${CLAVIS_TOKEN}" \
  https://clavis.example.com/api/v1/auth/token-info
```

Creating or rotating a machine or agent token also returns a `usage` object
with the scope and expiry. Keep the token itself in your CI secret store.
