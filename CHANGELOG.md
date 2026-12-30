# Changelog

All notable changes to this project are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[semantic versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.2.0] - 2026-12-30

Two-factor login, an audit log that shows tampering, tested backups, ready-made release packages and
a demo that needs no server.

### Added

- **In-browser demo**: a public build serves the whole console under `/demo` on made-up data held
  in the tab, with no login and no server, and the front page links to it
- **The audit log is tamper-evident**: entries are numbered and chained with an HMAC whose key the
  master key wraps, and `keys verify-audit` reports the first entry that was changed, removed,
  inserted or cut off. Entries an older instance writes while this version is being deployed can
  be reviewed and taken into the chain with `keys accept-audit-gap`; see
  [docs/operations.md](docs/operations.md#checking-the-audit-log)
- **Two-factor login** with an authenticator app (TOTP): turn it on under Settings with a QR code
  drawn in the browser, keep ten single-use recovery codes, and enter a code at login in the web
  app or `secrets login` (`--code` or `SECRETS_MFA_CODE`). Wrong codes count towards the account
  lockout. `keys disable-mfa <email>` helps someone who lost their device and codes;
  `keys rotate-kek` and `keys status` cover the encrypted secrets. Migration 000022
- **Keys by environment** on a vault's page: one column per key, so a key that is missing from an
  environment shows as a gap, and choosing the gap starts adding it
- The public front page opens with the break-in picker, shows a working health map with example
  data, and gives the setup as three steps to copy
- `scripts/restore.sh` restores a backup in one transaction after checking its checksum, and
  `keys verify-data` proves the master key still decrypts every value
- `scripts/backup.sh` writes a SHA-256 checksum beside each dump, and both scripts take
  `--compose`
- Releases publish API and web images to GitHub Container Registry (amd64 and arm64, with SBOM
  and provenance), run with `docker-compose.release.yml`; upgrade and rollback steps are in
  [docs/operations.md](docs/operations.md)
- An aarch64 Linux build of the CLI, and build provenance attestations for every CLI archive
- A release stops when the tag and the versions in the web app, CLI and changelog disagree
- Optional crash reports to Sentry (`APP_SENTRY_DSN`), which never include error texts, names,
  emails or values, and a window that offers to reload when the web app crashes
- A link to one break-in answer, such as `/?breakin=token`

### Changed

- `APP_SERVER_HOST` limits the API to one address; `scripts/dev-env.sh` sets it to this machine
- CI upgrades a seeded database from the last release, with both versions running for a while, and
  goes back to it from the backup
- A busy or restarting server no longer sends people who are logged in to the login page; the page
  says so and opens when the server answers. Restoring sessions is limited to 120 per minute per
  address, up from 30, so that an office can share one
- Login, registration and email verification errors are announced to screen readers
- Compose publishes PostgreSQL on this machine only (`127.0.0.1:5433`), and
  `docker-compose.release.yml` needs a `DATABASE_PASSWORD`
- Logging in, refreshing and signing out take turns for one account, so a session cannot slip past
  a password change, a sign-out or two-factor login being turned on
- Of two requests that use the same refresh token, only one gets a new one
- Changing a password is limited to 10 attempts per 15 minutes per person
- Every console page is one window on a desktop, with its totals in a single strip
- Revealing a value opens the seals it is stored under, and says which vault and environment it
  belongs to
- The dashboard and the health map count "needs attention" the same way, and each item opens the
  exact secret
- On a phone a secret takes two lines, so its buttons are always in reach, and audit events open in
  a dialog
- Rotating a vault key draws one block per secret, and no progress the server did not report
- Revoking a service token or an invitation asks first
- New secrets no longer promise more than the encryption gives: names, descriptions and labels are
  not encrypted

### Fixed

- A secret that had expired could not be given a new value without also changing its date
- Bulk delete could remove a selected secret that the filter had hidden
- A service token created just before switching environment could appear under the other one
- An environment whose secrets failed to load looked empty and could be deleted as such; deleting
  one now checks the number of secrets again first
- Cancelling a bulk delete left it running; it now stops and says how many were deleted
- A failed export said nothing
- **Export CSV** on the audit log exported only the page on screen; it now exports every match
- A filter or search with no match claimed that there was no data
- Audit events could not be opened from the keyboard
- The front page moved while its font loaded

## [1.1.0] - 2026-12-29

A clearer console, an optional public front page, current dependencies, and hosting for the
instance at `devops.msbutt.com` on Render, Neon, Resend and Cloudflare Pages.

### Added

- A health map on the dashboard, and `GET /health-map` behind it: every secret you can see as one
  block, marked expired, overdue, due soon, on schedule or without a schedule
- **Rotate Key** on a vault's page, for owners and admins; until now this needed the API
- A taskbar with a Start menu and your open vaults, and a Run dialog (Ctrl+K) that opens any page,
  vault or secret by name
- An optional public front page, off unless the web app is built with `VITE_PUBLIC_SITE=true`
- `render.yaml`, a Render blueprint for the API, and a runbook for the deployment in
  `docs/hosting-devops-msbutt-com.md`, including keeping a free instance warm
- The API listens on `PORT` when the platform sets one, after `APP_SERVER_PORT`

### Changed

- Pages line up at phone, tablet and desktop widths, and each page's code loads when first opened
- A revealed value is hidden by the clock rather than by counting ticks, so a background tab no
  longer keeps it on screen longer than promised; the title bar shows the time left
- The console no longer calls the audit log immutable or claims a secure connection it had not
  checked
- CI tests PostgreSQL 17 and 19; Go 1.27, Node.js 26 and all dependencies are current

### Fixed

- Writes that met a vault key rotation could fail with a 500 when rotations kept coming. They now
  retry for longer, and answer `503 vault_busy` with `Retry-After` if the vault stays busy
- Migrations failed to load on Windows
- Selected secrets stayed selected after switching vault or environment, so a bulk delete could
  remove secrets other than the ones on screen
- A slow reveal could show one secret's value under another secret's name
- Refreshing the page's data restarted the countdown that hides a revealed value
- Earlier values revealed from the history now hide themselves too
- Copying secrets between environments could fail while the vault key was being rotated
- Rotating the key of a very large vault could lose its answer after 15 seconds
- Signing out clears cached vault data, and failed saves and deletes are reported on screen
- `APP_EDGE_TOKEN` was not passed to the API by Docker Compose
- A deployment waits for the checks, and for the API to report the commit being deployed

### Security

- Every advisory reported by `govulncheck`, `npm audit` and `cargo audit` is resolved; four Rust
  crates are still flagged as unmaintained
- Names in an exported audit log can no longer run as formulas when the CSV opens in a spreadsheet
- `APP_EDGE_TOKEN`: behind a CDN, requests must carry the shared secret in `X-Edge-Token` or be
  answered `404`. The hosting platform's own hostname stays publicly reachable, so without it
  the CDN's rate limits and its `CF-Connecting-IP` header could be skipped entirely
- `APP_CLIENT_IP_HEADER`: the audit log and per-IP rate limits can be told to read a
  single-address header written by the edge, instead of `X-Forwarded-For`, which a client can
  prepend a fake hop to

## [1.0.0] - 2026-09-16

First release: the API, web console and CLI are feature complete, tested and documented.

### Added

**Secrets**
- Version history for every secret, with reveal and rollback of earlier values (`secret.restored`)
- Import and export a whole environment as a `.env` file, with a dry-run preview; the format
  round-trips with the CLI
- Copy chosen keys from one environment to another in the same vault
- Search key names across every vault the caller can read
- Expiry and rotation due dates shown as badges in the web app and warnings in the CLI

**Access and accounts**
- Organizations with email invitations, per-vault membership and five roles
- Service tokens scoped to a single environment for CI, stored as hashes and audited as
  `token:<name>`
- Sessions list with sign-out per device and "sign out everywhere"
- Password reset by email, resend verification, and a password policy checked against the
  10,000 most common passwords
- Dashboard built from real counts, with alerts for expired, expiring and overdue secrets

**Keys**
- Master key rotation: vaults record the key version that wrapped their data key, old keys stay
  configured during a rotation, and `make rotate-kek` re-wraps every data key
- Per-vault data key rotation that re-encrypts the vault's values and their history in one
  transaction

**Operations**
- Structured JSON logs with a request ID per request and no credentials in them
- Rate limits on authentication, reveal and token endpoints, plus account lockout with backoff
- Security headers on the API and nginx, configurable CORS allowlist and trusted proxies
- Dependency scanning (govulncheck, npm audit, cargo audit) on every push and weekly, Dependabot
- `scripts/backup.sh` for rotating database dumps, with a tested restore procedure
- Deployment, operations and security documentation: `docs/deployment.md`,
  `docs/operations.md`, `SECURITY.md`

### Fixed

- Viewers could reveal secret values: permission checks used the organization role instead of
  the effective vault role
- Editing a secret's description wiped its value, because the update always re-encrypted the
  submitted (empty) value
- Registration was not atomic: a failure left an account with no organization that could never
  register again
- Email addresses were case-sensitive, so `Ada@x.test` and `ada@x.test` were two accounts
- Registration accepted any password, including a single character
- Changing a password left every other session signed in
- The web app kept its refresh token in memory, so a page reload signed the user out; token
  refresh also failed silently because it read a snake_case response as camelCase
- The CLI wrote its token file with default permissions when no keyring was available, and
  called the base64 file "encrypted"
- `secrets logout` did not revoke the session on the server, and `secrets pull` wrote
  world-readable `.env` files
- The audit log showed empty vault and user columns, and its date filter used UTC instead of the
  viewer's day
- The dashboard showed invented numbers
- The bulk delete button logged to the console instead of deleting; the vault Edit button did
  nothing; environments could not be deleted at all
- Labels on secrets were renamed by the camelCase transform
- Accessibility: unlabelled inputs and icon buttons, text below 4.5:1 contrast, and dialogs that
  could not be closed or escaped from the keyboard
- Every page scrolled sideways below about 730px

### Security

- Refresh tokens for the web app moved into an `HttpOnly`, `SameSite=Strict` cookie
- Access tokens carry and validate issuer, audience, expiry and token type, and pin HS256
- Updated dependencies with known vulnerabilities: pgx (SQL injection through placeholder
  confusion), x/text, chi, x/crypto, the Go standard library, React Router (open redirect),
  Vite, Vitest and reqwest (rustls-webpki, h2)

### Known limitations

- No multi-factor authentication or single sign-on
- Keys come from environment variables; there is no cloud KMS or HSM integration
- Docker images are defined and validated but were never built locally (no Docker daemon
  available on the development machine); CI builds them on every push
- macOS and Windows CLI binaries are built by the release workflow and have not been run by hand

[1.0.0]: https://github.com/msbutt1/DevOps-Secrets-Manager/releases/tag/v1.0.0
