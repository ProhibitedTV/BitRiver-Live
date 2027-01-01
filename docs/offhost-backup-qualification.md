# Off-host backup qualification

This runbook covers the remaining scheduled/off-host freshness evidence for
production-release issue #1299. It verifies the **existing** PostgreSQL backup
contract produced by `scripts/backup-postgres.sh`; it does not introduce a
second backup format or scheduler.

The supported single-host recovery defaults remain:

- RPO target: 24 hours.
- RTO target: 2 hours.
- Restore rehearsal: at least every 30 days and after schema-heavy releases.

## What this proof verifies

`scripts/qualify_offhost_backup.py` is read-only. Against one configured
S3-compatible bucket/prefix it:

1. Lists all `bitriver-postgres-*.sql.gz` backup assets beneath the exact prefix
   shape used by the existing producer, including configured separator bytes.
2. Refuses any incomplete remote set. Every timestamp must have an archive,
   `.manifest.json`, and `.sha256` companion. **Every listed asset must
   have a positive object size**, including historical manifests and checksum
   files. Zero-byte sidecars never count toward retention.
3. Requires the configured minimum retained non-empty trios (default: 3).
4. Downloads only the newest complete trio and verifies the checksum file
   against the downloaded archive and manifest bytes. **Older retained sets
   are not downloaded or independently checksum-verified.**
5. Verifies the complete `bitriver.postgres-backup/v1` manifest contract used by
   restore: archive identity/hash/size, exact candidate release and full commit,
   database/server identity, a non-empty applied migration set with valid
   checksums and unique filenames, the migration fingerprint **recomputed from the producer's
   six-column, filename-sorted migration ledger**, numeric non-empty table row
   counts, pg_dump/psql identity, and exported-snapshot/exact-row-count consistency.
6. Measures backup age from manifest `createdAt` and fails when it exceeds the
   configured RPO threshold (default: 86,400 seconds).
7. Writes one `bitriver.offhost-backup-proof/v1` JSON report without AWS
   credentials, database credentials, provider stderr, command arguments, or
   backup payload contents.

The verifier never deletes, prunes, uploads, or rewrites remote objects. It also
does **not** infer scheduler provenance: a manual invocation of
`backup-postgres.sh` can produce the same valid trio as a scheduled invocation.
Scheduler execution evidence is therefore retained separately.

## Nightly Compose backups

Use a checkout or a package that includes `deploy/docker-compose.backups.yml`
and `scripts/qualify_offhost_backup.py`. RC23 predates this packaging change.
Start the main stack first and check that PostgreSQL is healthy and migrated.
The optional service shares the database network and image pin. At startup
it needs Alpine package access for the shell tools and, when enabled, the
AWS CLI. It exposes no host port.

For a local-only trial, use the first `--env-file` below and omit the
second. For off-host operation, create a private mode-0600 file at
`$HOME/.config/bitriver-backup.env` outside the shared application
environment. In that file set the following values.

- Set `BITRIVER_BACKUP_SOURCE_RELEASE` and `BITRIVER_BACKUP_SOURCE_COMMIT`
  from the verified deployment tag and full commit. Update both on upgrade.
- Set `BITRIVER_BACKUP_UPLOAD_ENABLED=1`, `BITRIVER_BACKUP_UPLOAD_BUCKET`
  and the intended prefix, region and optional HTTPS endpoint using the
  [backup settings](operations.md#packaged-recovery-commands).
- Supply a scoped workload role or dedicated upload credentials
  (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, optionally `AWS_SESSION_TOKEN`).
  Avoid unrelated AWS variables in the launching shell. Keep credentials and
  rendered Compose output private. Restrict access to the bucket and encrypt
  it at rest. The PostgreSQL dump is compressed and contains sensitive data.

From the project root (`/opt/bitriver-live` on a packaged host), use Bash
with the main stack's Compose project name and operator account.

```bash
backup_compose=(docker compose --env-file ./.env
  --env-file "$HOME/.config/bitriver-backup.env"
  -f deploy/docker-compose.yml -f deploy/docker-compose.backups.yml)
"${backup_compose[@]}" up -d --no-deps backup-cron
"${backup_compose[@]}" logs --timestamps --tail 50 backup-cron
```

Once cron starts, run a canary against a disposable destination outside
the scheduled window. The command runs a real backup and can prune old
local copies. Pass `-e BITRIVER_BACKUP_RUN_PRUNE=0` to `exec` as shown
to keep them during this check.

```bash
"${backup_compose[@]}" exec -T -e BITRIVER_BACKUP_RUN_PRUNE=0 backup-cron \
  /bin/bash /opt/bitriver/scripts/backup-postgres.sh
```

The job runs at **02:00 UTC**. Monitor the timestamped service logs for
`finished with exit status 0` and, when enabled, `uploaded backup set`.
Alert on nonzero exits, missing runs, or backups approaching 24 hours old.
The daemon stays up after job failures. Check free space on the
`postgres-backups` volume. Upload failures leave the local set there and
skip pruning. Reconcile any partial remote set from that exact local copy
before rechecking the prefix. A newer success cannot fix a missing sidecar.

Recreate the sidecar after switching from a test destination, rotating
credentials or upgrading scripts with
`"${backup_compose[@]}" up -d --no-deps --force-recreate backup-cron`.
To disable it or before bringing the main stack down, let any active job
finish and use `"${backup_compose[@]}" rm -s -f backup-cron`. Keep the named
volume. Arrange alternative coverage while the scheduler is disabled.

## Production-like qualification

Configure the existing scheduled producer first. The Compose example is
`deploy/docker-compose.backups.yml`; Helm deployments can use the existing
backup CronJob. In either case, enable the canonical S3-compatible upload path
in `scripts/backup-postgres.sh` and use an off-host bucket independent of the
BitRiver host's local backup volume.

Run the scheduler through at least three successful backup cycles so remote
retention is observable. On a separate trusted host with the packaged
verifier, set the same bucket, prefix and region in the shell. Use read-only
AWS CLI access and replace the example release and commit with verified values.

```bash
python3 scripts/qualify_offhost_backup.py \
  --bucket "$BITRIVER_BACKUP_UPLOAD_BUCKET" \
  --prefix "${BITRIVER_BACKUP_UPLOAD_PREFIX:-bitriver-live/postgres}" \
  --region "${BITRIVER_BACKUP_UPLOAD_REGION:-us-east-1}" \
  --expected-release v1.2.3-rc.XX \
  --expected-commit 0123456789abcdef0123456789abcdef01234567 \
  --max-age-seconds 86400 \
  --min-complete-sets 3 \
  --report ./offhost-backup-proof.json
```

Both `--expected-release` and `--expected-commit` are required for a qualifying
report. This prevents a fresh backup from a different otherwise-valid release
candidate from being accepted accidentally.

For MinIO or another S3-compatible service, add the endpoint used by the
scheduler:

```bash
  --endpoint-url "https://object-storage.example.invalid"
```

Do not pass credentials on this command line. `aws` obtains them from its
standard environment/profile/role configuration.

## Failure evidence

A release qualification must include failure behavior, not only a happy-path
upload. Use a disposable/test prefix or bucket and prove all of the following
without touching production backups:

- Break remote access (for example, invalid test-bucket permissions or an
  unreachable disposable endpoint) and confirm the scheduled producer exits
  non-zero instead of reporting success.
- Confirm the verifier rejects any partial remote trio left by a failed upload.
- In disposable remote fixtures, rewrite a manifest migration field or its
  fingerprint and regenerate the manifest checksum. Confirm the verifier still
  rejects the internally inconsistent ledger before claiming qualified evidence.
- Restore remote access, run the scheduled producer again, and confirm a fresh
  complete trio qualifies.
- Remove the local disposable backup copy after a successful upload, rerun this
  verifier from another host/context, and confirm the remote trio still
  qualifies. This demonstrates that qualification does not depend on the local
  backup volume.
- Retain at least the configured minimum complete remote sets. The current
  local `prune-backups.sh` policy does not delete remote objects; remote
  retention/lifecycle remains an operator storage policy and must not expire
  backups more aggressively than the supported recovery objective.

Record the failed scheduler exit/log excerpt separately. Do not put provider
credentials, database passwords, signed URLs, or backup payloads into release
evidence.

## Evidence to retain

For the exact release candidate attach or link:

- the secret-safe `bitriver.offhost-backup-proof/v1` report;
- scheduler timestamps or CronJob/service logs proving the selected remote set
  was produced by the scheduled path;
- the failure-path result proving remote upload errors are visible/non-zero;
- confirmation that the local disposable copy was removed before the remote
  re-verification;
- the independent restore/recovery report already required by the production
  release process.

A passing off-host report proves the **newest trio's** byte integrity,
freshness, canonical manifest validity (including recomputed ledger SHA-256)
and exact candidate identity. For historical retained sets, it proves only
that the archive, manifest and checksum keys exist and report positive
object sizes; it **does not** prove their contents match or that they can
restore. The configured retention minimum counts these non-empty trios.
The report **does not** by itself prove scheduled provenance, an S3 provider's
durability SLA, a restore, encrypted host-state recovery, alert delivery, or
stable-release promotion. Those claims require their own release evidence.

## Focused tests

The verifier has deterministic unit coverage and is also invoked from the
`scripts` Go test package, so the normal repository Go gate exercises it on
Linux, macOS, and Windows. The suite includes canonical manifest-shape refusal,
exact candidate identity, producer-prefix separator parity, stale RPO,
retention, zero-byte or invalid-size historical sidecars, incomplete sets,
checksum corruption, report atomicity, and credential-safe AWS failures.

```bash
python3 -m unittest scripts.qualify_offhost_backup_test
go test ./scripts -run TestOffhostBackupQualificationPythonSuite -count=1
```

Before merging repository changes, also run the canonical gate:

```bash
./scripts/verify.sh
```
