# Running it day to day

Backups, monitoring and the demo setup. The deployment itself is in
[deployment.md](deployment.md); the threat model is in [SECURITY.md](../SECURITY.md).

## Backups

`scripts/backup.sh` writes a compressed `pg_dump`, a SHA-256 checksum beside it
(`<dump>.sha256`), and keeps the newest 14 of them:

```bash
scripts/backup.sh                      # ~/.local/share/devops-secrets-manager/backups
BACKUP_DIR=/srv/backups KEEP=30 scripts/backup.sh
```

It reads the usual PostgreSQL variables (`PGHOST`, `PGPORT`, `PGUSER`, `PGPASSWORD`, `DB_NAME`),
writes the files with mode 600 and only gives a dump its final name once it finishes, so an
interrupted run cannot leave a half-written backup looking complete. `pg_dump` must be at least
as new as the server.

With Docker Compose, add `--compose`. The dump is taken inside the `db` container, with that
container's database and role, so the host needs no PostgreSQL tools. Run it from the directory
with the Compose file, or set `COMPOSE_FILE`:

```bash
scripts/backup.sh --compose /srv/backups
```

Nightly with cron (03:15, log kept for the last run):

```cron
15 3 * * * /srv/app/scripts/backup.sh /srv/backups >> /var/log/secrets-backup.log 2>&1
```

Or as a systemd timer, if you would rather have status and failure mail:

```ini
# /etc/systemd/system/secrets-backup.service
[Service]
Type=oneshot
Environment=PGHOST=localhost PGPORT=5432 PGUSER=secrets_user DB_NAME=secrets_db BACKUP_DIR=/srv/backups
ExecStart=/srv/app/scripts/backup.sh

# /etc/systemd/system/secrets-backup.timer
[Timer]
OnCalendar=03:15
Persistent=true
[Install]
WantedBy=timers.target
```

**Only secret values are encrypted in the dump.** The names and email addresses of people, the
names of vaults, environments and secrets, their descriptions and labels, the audit log with IP
addresses, and password hashes are readable by anyone who has the file. Encrypt it before it goes
to storage you do not control, for example with `age` or an encrypted bucket.

Whoever holds both a dump and `MASTER_KEK` can read every secret as well, so keep them apart: the
key in the platform's secret store, the dumps in storage that the API host cannot read. Without
the key the values are lost to you too, so write the key down somewhere safe (a password manager, a sealed envelope) before you
need it.

The checksum catches a damaged or half-copied file, so copy both files to wherever you keep
backups. It is not a signature: someone who can rewrite a dump can rewrite its checksum too.

### Restoring

`scripts/restore.sh` checks the dump before touching anything (checksum, gzip, and that the dump
finished), says which database it is about to write to, and loads it in one transaction that
stops at the first error. Either the whole dump is applied or nothing changes.

It connects as `PGUSER` (default `secrets_user`) to `DB_NAME` (default `secrets_db`). Use **the
role the API connects with**: a dump restored by a superuser leaves every table owned by that
superuser, and the API then fails with `permission denied for table schema_migrations`. The
script refuses a superuser on a database that another role owns.

Into a new, empty database:

```bash
createdb -h localhost -p 5432 -U postgres -O secrets_user secrets_db_restored
PGPORT=5432 DB_NAME=secrets_db_restored scripts/restore.sh backup.sql.gz
```

Over an existing database. The script refuses one that holds anything unless you pass `--force`,
which drops the `public` schema, with everything in it, and loads the dump in the same
transaction. Stop the API first:

```bash
docker compose stop api web
scripts/restore.sh --compose --force /srv/backups/secrets_db-20260916T031500Z.sql.gz
docker compose run --rm --no-deps api ./keys verify-data
docker compose up -d
```

For a dump made without a checksum, and only if you trust the file, write one first:
`sha256sum backup.sql.gz > backup.sql.gz.sha256`.

### Checking that the key still opens the data

A backup is only useful with the master key that goes with it. `keys verify-data` unwraps every
vault key, decrypts every current and earlier value and every two-factor secret, prints how many
worked, and exits 1 if any did not. It never prints a value, and it only reads:

```bash
APP_DATABASE_NAME=secrets_db_restored go run ./apps/api/cmd/keys verify-data
docker compose run --rm --no-deps api ./keys verify-data     # with Compose
```

It takes the same `MASTER_KEK`, `MASTER_KEK_VERSION`, `MASTER_KEK_PREVIOUS` and database settings
as the API. Run it after every restore, then point the API at the restored database and check
that `/health` reports the expected `migration_version`.

Then run `keys verify-audit` the same way, with the head you last noted if you have one: see
[Checking the audit log](#checking-the-audit-log).

Test the restore on a schedule, not on the day you need it. A backup you have never restored is
a hypothesis. CI does it on every change (`scripts/test-backup-restore.sh`): seed, back up,
restore into a fresh database, verify, compare row counts, and check that a wrong key and a
damaged dump both fail.

## Releases and upgrades

A `v1.2.0` tag publishes, after CI has passed on that commit (each workflow runs it first):

- `ghcr.io/msbutt1/devops-secrets-manager-api` and `-web`, for amd64 and arm64, tagged `1.2.0`,
  `1.2` and `latest` (a prerelease such as `v1.2.0-rc.1` gets only `1.2.0-rc.1`), with an SBOM
  and build provenance attached
- the CLI archives with their checksums, on the GitHub release

The web image reaches the API through its own `/api` proxy, to a host named `api` on port 8080,
so it needs no rebuild for another domain. The public front page is a build-time option and is
not in the published image; build from source for that.

### Running the published images

`docker-compose.release.yml` is `docker-compose.yml` with images in place of builds, on the same
database volume. Check out the release you want, so the Compose file and the scripts match it,
and put the version in `.env`:

```bash
git fetch --tags && git checkout v1.2.0
# .env, beside the settings from .env.example:
#   VAULT_CONSOLE_VERSION=1.2.0
#   COMPOSE_FILE=docker-compose.release.yml
docker compose pull
docker compose up -d
```

`DATABASE_PASSWORD` has to be set. The database keeps the password it was created with, so if you
have been running `docker-compose.yml` without one, that is `secrets_password`: put that in `.env`
first, then change it in both places:

```bash
docker compose stop api web
docker compose exec db sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"'   # then: \password
# put the new password in .env as DATABASE_PASSWORD
docker compose up -d
```

The version is always named, never `latest`, so a restart cannot upgrade you by surprise.

### Upgrading

1. Note the current state, and back up. Keep the dump until you are happy with the new version:

   ```bash
   curl -s http://localhost:8080/health        # note "version" and "migration_version"
   scripts/backup.sh --compose /srv/backups
   ```

2. Read the [changelog](../CHANGELOG.md) for the versions you are crossing.
3. Check out the new tag and set `VAULT_CONSOLE_VERSION` in `.env` to match.
4. `docker compose pull && docker compose up -d`. The API applies any new migrations as it
   starts.
5. Check `/health`: `"status":"ok"`, the new `version` and `"migration_dirty":false`. Then sign
   in and reveal one secret.

### Going back

Compare `migration_version` with the number you noted.

- **Unchanged:** set `VAULT_CONSOLE_VERSION` back, check out the old tag, then
  `docker compose pull && docker compose up -d`.
- **Higher:** the old version cannot run on this database. It refuses to start with
  `no migration found for version N`. Restore the backup from step 1, then start the old
  version. **Everything written since that backup is lost**, including new and changed secrets.

  ```bash
  docker compose stop api web
  scripts/restore.sh --compose --force /srv/backups/secrets_db-<time>.sql.gz
  # set VAULT_CONSOLE_VERSION back in .env and check out the old tag
  docker compose pull
  docker compose run --rm --no-deps api ./keys verify-data
  docker compose up -d
  ```

  `verify-data` exists from the first release with published images, so the old version has it.

### Two-factor login and older versions

A version from before two-factor login checks only the password. While one is still running, during
an overlapping deploy or against a database restored for it, the database refuses to start or
continue sessions for accounts that use two-factor login, so their owners get an error there
instead of being let in with a password.

A version from before organizations could require two-factor login does not enforce it, and does
not refuse actions when the audit log fails. Stop the old API before the new one starts where you
can, and turn the requirement on only after the upgrade has finished.

## Error reports

Off by default. To hear about crashes, create a project in [Sentry](https://sentry.io) (or a
self-hosted copy) and set `APP_SENTRY_DSN` on the API to its DSN. Crashes in the web app go
through the API, so browsers never contact Sentry and the content security policy stays closed.

A report is built from a fixed list of fields, not cleaned up afterwards:

- the log message, which is always a constant in the source, and where it was logged from
- the types in the error chain, and the code of a PostgreSQL error, but not the error's text
- the method, route pattern (`/vaults/{id}`, never the real path) and status
- the request ID, to find the full entry in your own logs; only if it looks randomly generated,
  because a caller can choose its own
- the version and the environment name
- for the web app: the error's type, the page with IDs replaced, and positions in the minified
  scripts, which are named by the hash in their file name

Never sent: secret values, key names, vault names, emails, user IDs, visitor addresses, headers,
bodies or query strings. One process sends at most 30 reports a minute, and up to 10 more for web
app crashes. Anyone can call the endpoint those use, so a stranger can send made-up reports of the
same shape. Without a DSN, web app
crashes still appear in the API's log as `web app error`.

## When the audit log cannot be written

Every change, sign-in and value release is committed with its audit entry. If the entry cannot be
written, the API answers 503 `audit_unavailable`, changes nothing and returns no value. In practice
the service is then read-only and nobody can sign in, so treat it as an outage.

1. Read the API's logs for `failed to append audit log` or `Audit log chain is not usable`.
2. Run `keys verify-audit`. It says which entry or record is wrong.
3. A database that is down, full or locked: fix the database. Writes resume by themselves.
4. Entries without a number after a deploy: see
   [Entries written during a deploy](#entries-written-during-a-deploy).
5. An altered or removed chain record: find out who could write to the database, then restore a
   backup taken before the change.

A 500 `outcome_unknown` means the connection was lost while saving. The change and its entry are
either both there or both absent: check before repeating it.

## Checking the audit log

Run this on a schedule, with the same `DATABASE_URL` and master keys as the API. It only reads,
and the API can keep running:

```bash
go run ./apps/api/cmd/keys verify-audit     # in the Docker image: ./keys verify-audit
```

It exits 0 and prints the head, or exits 1 and names the first entry that fails and how:
`changed`, `missing`, `inserted` or `truncated`. Sequence 0 means the entries from before the
chain, or the chain's own record. Keep each `Head:` value outside the database, and check that
the log still contains it:

```bash
go run ./apps/api/cmd/keys verify-audit --expect-head 1234:<hash>
```

[SECURITY.md](../SECURITY.md#tamper-evidence-in-the-audit-log) says what this cannot detect.

### Entries written during a deploy

A version from before the chain that writes an entry after the chain has begun leaves it without
a number, and verification reports `BROKEN at seq 0: inserted`. Render and Fly start the new
instance before they stop the old one, so **the first upgrade to a version with the chain can do
this** if anyone uses the app during the switch. So can rolling back to an older version and
upgrading again. Where you can, stop the old API before the new one starts.

If it has happened, first list the entries. This changes nothing:

```bash
go run ./apps/api/cmd/keys accept-audit-gap     # in the Docker image: ./keys accept-audit-gap
```

It prints each one's ID, time, action and resource type. Check them against what you expect from
the deploy window: nothing proves who wrote them, and a row inserted by hand looks the same. If
they are right, run it again with the code it printed, then verify. The code stands for exactly
those rows: if one changes in between, nothing is accepted.

```bash
go run ./apps/api/cmd/keys accept-audit-gap --yes 3-<16 characters>
go run ./apps/api/cmd/keys verify-audit
```

Accepting records an `audit.gap_accepted` entry with their count and digest and chains them after
it. A head you noted earlier still verifies. The entry has no user and no organization, so the
audit page does not show it to anyone; `verify-audit` lists every accepted gap. The command
refuses, and changes nothing, if any other part of the log does not verify.

## Monitoring

The API serves `/health` without authentication:

```json
{"status":"ok","database":"ok","migration_version":21,"migration_dirty":false,
 "started_at":"2026-09-15T08:18:32Z","uptime_seconds":842,"version":"v1.0.0","timestamp":"..."}
```

`version` is the tag the image was built with. Where the platform builds the Dockerfile itself
and cannot pass that in, the API falls back to `VERSION` or to the commit the host reports
(`RENDER_GIT_COMMIT` and the like), so `/health` still says which build is answering.

It returns 503 with `"status":"unavailable"` when the database cannot be reached, so it works as
both a platform health check and an external monitor. `migration_dirty: true` means a migration
failed half-way and needs looking at.

Point an uptime service (cron-job.org, UptimeRobot, Better Stack — all free, none needs a card)
at `https://your-host/api/health` and alert on two consecutive failures. On a free host that
sleeps when idle, the same check keeps it awake: see
[the keep-warm step](hosting-devops-msbutt-com.md#6-keeping-it-warm-you). Most of them
give you a status badge; add it at the top of the README once a monitor exists, rather than
linking to one that does not:

```markdown
[![Uptime](https://your-monitor.example.com/badge/123)](https://status.example.com)
```

Worth watching beyond uptime:

- `login.locked` and repeated `login.failure` in the audit log: someone is guessing passwords
- `secret.revealed` and `env.exported` volume: a person or token reading far more than usual
- 5xx rate and `duration_ms` in the JSON access logs, keyed by `request_id`
- Certificate expiry, and the `Dependency scan` workflow's weekly run

## Two-factor lockouts

Where an organization requires two-factor login, `keys disable-mfa` also blocks that person from
the organization until they set it up again (`org_mfa_required`).

Someone who has lost both their authenticator and their recovery codes cannot log in, and a
password reset does not turn two-factor login off. Confirm out of band that the request really
comes from that person, then run on the server:

```bash
docker compose exec api ./keys disable-mfa person@example.com   # Compose
fly ssh console -C "/app/keys disable-mfa person@example.com"   # Fly
go run ./apps/api/cmd/keys disable-mfa person@example.com       # from a checkout
```

It turns two-factor login off, signs the person out everywhere, ends any login lock, and records
`user.mfa_disabled` with `"by": "operator"` in their audit log. They can then log in with their
password (reset it if in doubt) and set two-factor login up again.

## The in-browser demo

A build with `VITE_PUBLIC_SITE=true` also serves the console under `/demo`, and the front page
links to it. It needs no setup, no account and no server: every request is answered in the
browser from made-up data, nothing is sent to the API, and reloading resets it. Two-factor login
there takes any password and any six digits. Other builds leave the demo out. `npm run
test:e2e:demo` in `apps/web` tests it without a running stack.

The demo's fake API is `apps/web/src/demo/fake.ts`. A new API client function needs an answer
there too; the tests fail until it has one.

## A demo deployment

The demo above is enough to show the console. If you want a public demo with a real API behind
it, treat it as a throwaway:

- Seed it with `make seed` locally, or against a real deployment with `--database-url`:

  ```bash
  go run ./apps/api/cmd/seed --api-url https://demo.example.com/api --database-url "$DATABASE_URL"
  ```

  That creates four vaults, four people and sixteen fake secrets, none of them real. Use
  `--database-url` for anything hosted: without it the seed registers the demo users through
  the API, which emails verification and invitation links to four addresses that do not exist,
  and the bounces damage the sending domain's reputation for real users. With it the accounts
  are written to the database already verified, and no mail is sent.

- Reset it on a schedule so anything visitors add disappears, if the data really is
  disposable. Truncate every table except `schema_migrations`, so the API does not try to
  migrate again on its next start, then seed it once more. Do not do this on an instance people
  keep real credentials in: to them it is data loss, however clearly the banner was worded.

- Say so in the interface. The web app shows a banner when it is built with
  `VITE_DEMO_BANNER` set:

  ```bash
  VITE_DEMO_BANNER="Demo data resets daily. Never store real secrets here." npm run build
  ```

- Give visitors an account that cannot do damage: create a separate organization, add the demo
  user to a vault as `viewer` (read, no reveal) or `oncall` (reveal, no writes), and keep the
  owner account for yourself. The demo user then cannot delete vaults or change members.
- Keep the rate limits on (they are on by default) and leave `APP_ENV=production` so email links
  are never written to the logs.

## The public front page

By default the web app opens at its login page and asks search engines not to index it. An
instance that introduces the project to visitors can turn on a front page at `/` instead:

```bash
VITE_PUBLIC_SITE=true VITE_SITE_URL=https://secrets.example.com npm run build
```

Signed-out visitors then see the front page at `/`, and `robots.txt` allows that page and nothing
else. Signed-in users still get their dashboard there. `VITE_SITE_URL` fills in the canonical link
and the share image; leave it out if you do not need them. Both are read when the app is built, so
changing them needs a new build. With Docker Compose, set the same two names in `.env`.
