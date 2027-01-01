# Changelog

All notable changes to BitRiver Live should be documented in this file.

The format is inspired by Keep a Changelog and the project follows the SemVer policy described in [`docs/versioning.md`](docs/versioning.md).

## [Unreleased]

### Added

- [PostgreSQL restore rehearsals](docs/operations.md#restore-rehearsal-isolated-db--invariant-report)
  can require an approved source commit with `BITRIVER_RESTORE_EXPECT_COMMIT`.
  They now verify the listed migrations against the recorded fingerprint
  before creating the isolated database.

- First startup selects [video and database settings](docs/quickstart.md#automatic-hardware-settings)
  from available CPU and RAM. Preview them with `bitriver doctor`.
  Windows users can start a fresh checkout with
  `.\scripts\verify-windows-docker.ps1 -Start` in PowerShell.

- Channel owners can download a [Studio OS profile](docs/studio-os-integration.md)
  from Stream settings without exporting their stream key. The Studio OS
  importer is still under review.

### Changed

- Pin the shared Go toolchain and production builders to 1.26.12, with exact
  builder-version guards and a documented patch-maintenance procedure. The
  source compatibility floor remains Go 1.26.0; published images are unchanged.
- Added a manual no-checkout Ubuntu 24.04 host-qualification workflow for
  signed public candidates, including package/systemd/Docker lifecycle,
  authenticated OME and restart recovery, retained-data uninstall, and
  sanitized evidence with explicit XOA/NPM limitations.
- Replaced pre-release-only onboarding with current RC13 download, Docker
  Desktop, Ubuntu package, first-stream, Nginx Proxy Manager, and recovery
  guidance backed by the published artifacts.
- Removed the unimplemented GitHub Pages viewer path and aligned public docs
  with the Node 24 / Next.js 16.2.11 release baseline.
- Cleaned up tracked temp files and release-evidence logs so the repository reads like a public project instead of an internal working directory.
- Added public collaboration and governance surfaces: `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, issue templates, and a PR template.
- Reworked the root README around an honest first-success path, explicit support boundaries, and a simpler architecture overview.
- Added `SUPPORT.md`, issue-template contact links, and clearer maintainer-priority guidance so newcomers can tell where to ask for help and what the project actively supports.
- Tightened the top of `docs/quickstart.md` so install paths, expected first success, and supported scope are clear before the advanced operator details begin.
- Corrected public GitHub repository URLs in packaging/docs metadata and clarified release-stage wording so the public release surface reads consistently.
- Fixed a stale quickstart link in `web/viewer/README.md`.
- Replaced dated internal release-check reports with a cleaner release-notes layout under `docs/releases/`.

### Fixed

- Repaired the optional [nightly PostgreSQL backup](docs/offhost-backup-qualification.md#nightly-compose-backups)
  and included it and its off-host verifier in release bundles. Completed
  dumps release their snapshots. Failed uploads retain local copies and
  damaged sets no longer count toward the pruning minimum. Host restores
  preserve archived permissions during non-root rehearsals.

- Fixed local source setup from a new or copied environment file. Windows
  shows build progress and keeps the saved login path. Bash keeps offline
  compilation settings out of Docker. Admin sign-in returns to the control
  centre after MFA. Quickstart no longer prints generated secrets, resets
  existing administrators or grants admin rights to a matching viewer.
  Use the CLI and service image from the same revision.

- Public playback responses no longer expose the private ingest origin. Operators
  upgrading an exposed instance should follow the stream-key rotation guidance.
- Live playback stays attached across unchanged metadata refreshes and reattaches
  on explicit retry. Default viewer media policy permits the blob source needed
  by MediaSource playback without widening script or API policies.
- Failed HTTP initialization no longer starts background chat, session-purge or
  upload-recovery workers against resources being closed.
- Image scanning now fails closed on missing/failed Compose inventories and
  verifies all required images before retaining the existing scan severities.
  Backup/recovery shell predicates consume their input without pipefail races;
  the generated Helm backup runner stays aligned with its canonical script.
- Corrected the VOD upload implementation guide to describe shipped validation,
  recording publication, retries and cleanup, with actual operator limitations.
- Upload creation now rejects client-supplied storage references and media
  capabilities, preventing newly forged cross-owner raw-source reads/deletes.
  Invalid multipart requests clean up their pending file immediately. Both JSON
  and multipart integrations must omit the four server-managed fields listed in
  [the upload security boundary](docs/security.md#upload-source-ownership-boundary);
  upgraded instances need a provenance review of existing upload references.
- Pinned the viewer's transitive Handlebars tooling dependency to 4.7.10 for
  critical JavaScript-injection advisories. Nested lock copies are checked;
  existing audit thresholds remain unchanged and published candidates need
  separate qualification.
- Creator setup browser qualification now controls the simulated encoder state
  explicitly, so background polling cannot skip its offline-state assertions.
- The current source tree requires Next.js and ESLint config 16.5.3.
  This update and the first-run fixes above require a new release.

## [v1.2.3-rc.23] - 2026-10-04

### Fixed

- Patched `golang.org/x/crypto` to v0.55.0 after CVE-2026-56854 invalidated RC22.
- Updated Next.js and ESLint config to 16.3.8 and brace-expansion to 5.0.12.
  The local braces fork limits nesting and validates syntax trees.

### Changed

- Qualified React/React DOM 19.3.0 and HLS 1.7.3 with a portable Windows/Alpine
  lockfile. Controlled metadata-only HLS fixtures and explicit playlist-failure/
  retry tests remove proven test races without changing the player, capability
  assertions or zero-retry CI policy.
- Qualified immutable QEMU 4.4.0, Buildx 4.4.1 and build-push 7.4.0 action pins
  with a cross-workflow regression guard.
- Corrected current public release/download references and signed-root/viewer
  digest examples; RC22 remains historical/rejected for stable promotion.

### Verified

- Release run `37222962594` passed, including release-only actions, package
  acceptance, blocking scans and the eight-stage tagged pull-only product gate.
- All 46 public assets match server digests and complete checksum coverage.
  The signed root and five exact anonymous image signatures verify against the
  RC23 workflow identity. No stable/latest promotion or deployment change.

See [published notes](docs/releases/v1.2.3-rc.23.md) for the exact root and
remaining candidate-bound external gates.

## [v1.2.3-rc.13] - 2026-08-03

### Added

- A deterministic signed `bitriver.release-set/v1` root covering every public
  payload, five exact image digests and signature bundles, SBOMs, dependency
  pins, sanitized workflow evidence, and remaining external gates.
- A protected stable-promotion transaction that can copy one accepted
  candidate byte-for-byte without rebuilding it, plus signed rollback metadata
  and append-only candidate revocation.

### Changed

- Candidate tags are now the only build inputs. Stable tags and `latest` cannot
  be produced by the candidate workflow.
- Release consumers can verify one exact root before selecting packages or
  image digests; stable promotion refuses incomplete, cross-candidate, revoked,
  or mismatched evidence.

### Verified

- All 46 public assets were downloaded and matched their server-reported and
  published SHA-256 values; `CHECKSUMS.txt` covers the other 45 assets.
- Checksum-matched Cosign v3.1.2 verified the release-set root and five exact
  GHCR image signatures against the RC13 tag workflow identity.
- Anonymous pull-only deployment passed real 1080p RTMP, decoded OME and
  transcoder media, offline transition, chat/moderation, VOD, and aggregate
  health in release run `30795492882`.

See [`docs/releases/v1.2.3-rc.13.md`](docs/releases/v1.2.3-rc.13.md) for the
signed-root identity, install entry points, and remaining target-host gates.

## [v1.2.3-rc.12] - 2026-07-31

### Fixed

- Release packages and launcher archives now stamp the exact immutable
  candidate tag into all five first-party image defaults. RC11 packages named
  unpublished stable `v1.2.3` images and should not be used for a first-time
  package installation.

### Added

- Public checksum-covered binaries, launcher archives, Linux `.deb`/`.rpm`
  packages for amd64/arm64, a Windows MSI, a Homebrew formula, signatures, and
  software bills of materials.
- Anonymous multi-architecture images for the API, viewer, SRS controller,
  transcoder, and OME configuration helper under `ghcr.io/prohibitedtv`.

### Verified

- Package install/inspect/remove on Ubuntu 24.04, Debian 12, and Rocky Linux 9.
- Pull-only tagged deployment with bounded OME startup and an eight-stage gate
  covering RTMP, decoded live media, offline transition, chat/moderation, VOD,
  and aggregate status.
- A 33-asset public prerelease with 32 checksum entries covering every other
  asset and retained passed publication scans bound to commit `3a9572f0`.

See [`docs/releases/v1.2.3-rc.12.md`](docs/releases/v1.2.3-rc.12.md) for install
entry points, evidence boundaries, and known limits.

## [v1.2.3] - Planned public release

### Highlights

- Operator-managed single-host live-streaming stack with a Go control plane, Next.js viewer, SRS ingest, OvenMediaEngine playback, FFmpeg-based transcoding, Postgres, and Redis.
- Canonical deployment contract built around the repository-root `.env` and `deploy/docker-compose.yml`.
- Source-based quickstart, packaged launcher workflows, multi-platform release artifacts, and CI/release automation.
- Operator docs for quickstart, upgrades, security hardening, monitoring, and release execution.

### Notes

- This changelog entry is the current public-release draft and should be finalized when the tag is published.
- Release-specific operator steps should be captured in the matching note under `docs/releases/`.
