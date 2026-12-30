# Running it day to day

Backups, monitoring and the demo setup. The deployment itself is in
[deployment.md](deployment.md); the threat model is in [SECURITY.md](../SECURITY.md).

## Backups

`scripts/backup.sh` writes a compressed `pg_dump` and keeps the newest 14:

```bash
scripts/backup.sh                      # ~/.local/share/devops-secrets-manager/backups
BACKUP_DIR=/srv/backups KEEP=30 scripts/backup.sh
```

It reads the usual PostgreSQL variables (`PGHOST`, `PGPORT`, `PGUSER`, `DB_NAME`), writes the
file with mode 600 and only replaces the previous file once the dump finishes, so an interrupted
run cannot leave a half-written backup looking complete.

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

With Docker Compose, dump from inside the database container:

```bash
docker compose exec -T db pg_dump --no-owner --clean --if-exists -U secrets_user secrets_db \
  | gzip -9 > backup-$(date -u +%Y%m%dT%H%M%SZ).sql.gz
```

**The dump holds ciphertext only.** Whoever holds both a dump and `MASTER_KEK` can read every
secret, so keep them apart: the key in the platform's secret store, the dumps in storage that the
API host cannot read. A backup without the key is useless to an attacker — and also useless to
you, so write the key down somewhere safe (a password manager, a sealed envelope) before you
need it.

### Restoring

Tested on this project: dump, drop, restore, then read a secret back through the API.

```bash
createdb -h localhost -p 5432 -U postgres -O secrets_user secrets_db_restored
gunzip -c backup-20260916T031500Z.sql.gz | psql -h localhost -p 5432 -U secrets_user secrets_db_restored
```

Restore **as the role the API connects with** (`secrets_user` above), not as a superuser. A dump
restored by `postgres` leaves every table owned by `postgres`, and the API then fails at startup
with `permission denied for table schema_migrations`. If that has already happened:

```sql
REASSIGN OWNED BY postgres TO secrets_user;
```

Then point the API at the restored database (`APP_DATABASE_NAME=secrets_db_restored`), check
`/health` reports the expected `migration_version`, and reveal one secret to prove the values
decrypt with the master key you still hold. Restore the key first if it also needs restoring:
without it the data is unreadable.

Test the restore on a schedule, not on the day you need it. A backup you have never restored is
a hypothesis.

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
they are right, run it again with the number it printed, then verify:

```bash
go run ./apps/api/cmd/keys accept-audit-gap --yes 3
go run ./apps/api/cmd/keys verify-audit
```

Accepting records an `audit.gap_accepted` entry with their count and digest and chains them after
it. A head you noted earlier still verifies. The entry has no user and no organization, so the
audit page does not show it to anyone; `verify-audit` lists every accepted gap. The command
refuses, and changes nothing, if the other unnumbered entries are not exactly the ones sealed
when the chain began.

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

## A demo deployment

If you put a public demo online, treat it as a throwaway:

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
