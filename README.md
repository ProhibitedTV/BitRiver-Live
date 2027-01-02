# BitRiver Live

[English](README.md) · [Español](docs/i18n/es.md) · [Français](docs/i18n/fr.md) · [Deutsch](docs/i18n/de.md) · [Português (Brasil)](docs/i18n/pt-BR.md) · [日本語](docs/i18n/ja.md) · [简体中文](docs/i18n/zh-CN.md)

[Documentation languages and translation scope](docs/i18n/README.md)

[![CI](https://github.com/ProhibitedTV/BitRiver-Live/actions/workflows/ci.yml/badge.svg)](https://github.com/ProhibitedTV/BitRiver-Live/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ProhibitedTV/BitRiver-Live?include_prereleases&sort=semver)](https://github.com/ProhibitedTV/BitRiver-Live/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

BitRiver Live is a self-hosted streaming website for one operator-managed host.
Creators publish from OBS over RTMP; viewers discover channels, watch low-latency
video, chat, follow creators, and play published VODs. The Go control plane,
Next.js viewer, media services, Postgres, and Redis ship as one Docker Compose
stack.

**Trying BitRiver Live for the first time?** Start with the
[local setup](docs/quickstart.md#first-successful-run) from current source.
You'll need Docker, Git and Go. Keep the stack on a private test machine.

**Release status.** [v1.2.3-rc.23](https://github.com/ProhibitedTV/BitRiver-Live/releases/tag/v1.2.3-rc.23)
is the latest published prerelease. It predates fixes for stream key
exposure, uploads and administrator sign-in. Keep it off the public
Internet. See the [release notes](docs/releases/v1.2.3-rc.23.md) and
[precautions for existing installations](docs/production-release.md).

![Live 720p video of a mountain sunset with playback statistics and channel chat](docs/assets/screenshots/watch-stats.png)

_The public viewer playing a synthetic broadcast through the local Docker
Compose stack. Riverlight Studio and the chat participants are demo accounts._

## What you get

- A public Next.js viewer with live discovery, channel pages, chat, follows,
  schedules, and published VODs.
- [Playback stats and quality selection](docs/viewer-compatibility.md#quality-selection).
  Auto adapts to your connection. When hls.js offers multiple resolutions,
  you can choose one and check the picture size below the video.
- Creator setup with channel creation, masked OBS credentials, live-state
  monitoring, share links, and uploads.
- Optional [BTCPay and Lightning donations](docs/bitcoin-invoices.md)
  with creator-owned stores and settlement notifications. Invoicing is
  off by default. Check the [local settings](docs/bitcoin-invoices.md#check-before-starting-a-server)
  before starting a server.
- A Go API and control centre with session auth, moderation, analytics,
  liveness, readiness, and aggregate dependency health.
- SRS RTMP ingest with authenticated callbacks and public channel mapping.
- OvenMediaEngine (OME) LL-HLS playback on the viewer's `/live/` origin.
- FFmpeg transcoding with 1080p, 720p, and 480p HLS renditions.
- Postgres persistence, Redis coordination, checksummed installers, SBOMs, and
  a boot-managed Ubuntu Compose lifecycle.

### Explore the viewer

![Viewer home with search and a featured live channel](docs/assets/screenshots/viewer-home.png)

Select **Browse** to filter by category or tag, then **Open channel** to
[watch and chat](docs/assets/screenshots/channel-watch.png).

<details>
<summary>Browse live channels on desktop</summary>

![Live directory with channel search, filters and a live channel card](docs/assets/screenshots/live-directory.png)

</details>

See the [mobile layouts](web/viewer/README.md#watch-on-a-phone) and the
[guide to refreshing screenshots](docs/assets/screenshots/README.md).

## Choose your path

| Goal | Supported entry point | What has been proved |
| --- | --- | --- |
| Evaluate on Windows | Source checkout + Docker Desktop Linux containers | Native PowerShell contract check and full local Compose/OME startup |
| Evaluate the Ubuntu installer | RC23 `.deb` or launcher archive on an isolated Ubuntu Server 24.04 amd64 VM | Signed release set, package install/remove, anonymous exact-image pulls, and pull-only media/API product gate |
| Develop or contribute | Source checkout on Windows, macOS, or Linux | Cross-platform Go and entrypoint CI plus the canonical repository gate |

**Ubuntu RC23 has a known playback issue.** In a clean Ubuntu VM the package
passed all seven smoke checks after reboot, but nginx returned HTTP 403 on
transcoder HLS. The [installer fix and reboot check](docs/installing-on-ubuntu.md#7-reboot-acceptance-on-xoa)
passed locally with the same images. RC23 does not include them. See the
[production evidence boundary](#production-evidence-boundary) before deployment.

## How a release is trusted

BitRiver builds once at a prerelease tag. The candidate workflow publishes the
cross-platform artifacts, five digest-addressed images, SBOMs, sanitized gate
evidence, complete checksums, and a keylessly signed `release-set.json`.
Stable promotion is a separate protected workflow: it copies those exact bytes
and retags those exact image digests after the tracked clean-host, recovery,
capacity, security, and browser gates pass. A stable tag never rebuilds an RC.

For production, trust the candidate or stable tag together with the digest in
the signed manifest. Do not use `latest` as an integrity or rollback source.
Revoked candidates receive signed append-only markers and cannot be promoted.
See [immutable candidate and stable promotion](docs/release-promotion.md) for
verification commands, approval records, rollback metadata, and the guarded
workflow.

## Try it on Docker Desktop for Windows

Prerequisites:

- Windows 11 with Docker Desktop using Linux containers and the WSL 2 backend
- Git
- Go 1.26 or newer. Use the [pinned Go patch](.go-version) to match CI and production builds.
- At least 4 logical CPUs, 8 GiB RAM, and 20 GiB free disk available to the stack

Hosting for others? Check your **upload speed**. Our local 1080p test used
6.20 Mbps per viewer in steady playback with the default encoder settings.
See [server sizing, bandwidth and measured results](docs/capacity.md) before
planning a public launch.

From PowerShell:

```powershell
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
Set-Location BitRiver-Live
.\scripts\verify-windows-docker.ps1 -Start
```

On first start, BitRiver checks Docker Desktop and creates `.env` with
private credentials. It [chooses video qualities and database connection
limits](docs/quickstart.md#automatic-hardware-settings) using the CPU and
memory Docker can use. Later starts keep your choices.

The command validates Compose, builds the images, runs migrations and
checks all four routes before reporting success.

- Viewer: <http://localhost:8080/viewer>
- Control centre: <http://localhost:8080/admin>
- Liveness: <http://localhost:8080/healthz>
- Dependency readiness: <http://localhost:8080/readyz>

At the email prompt, enter your address or press Enter to use the local
default. Keep the generated `.env` for future starts. Never share or commit it.
The stack stays running after the four checks pass.

On Linux, macOS, or Git Bash, start from a fresh terminal with Git, Go
and Docker Compose V2 installed. Skip the first two commands if you are
already in the checkout.

```bash
git clone https://github.com/ProhibitedTV/BitRiver-Live.git
cd BitRiver-Live
BITRIVER_LIVE_MODE=development ./scripts/quickstart.sh --image-source build
```

### Sign in for the first time

Run these commands from the checkout in a private terminal. The second
prints the initial admin password. Keep it out of screenshots and logs.

```sh
go run ./cmd/bitriver smoke --env-file ./.env
go run ./cmd/bitriver env admin --env-file ./.env --show-password
```

1. Expect **7/7** smoke checks. Open <http://localhost:8080/admin> and enter
   the email and password from the terminal in the sign-in dialog.
2. Add the displayed secret to your authenticator app and store the recovery
   codes somewhere private. Enter the current code and choose **Verify**.
3. Check [Overview](deploy/README.md#first-sign-in) in the control centre,
   then open <http://localhost:8080/viewer> for the public site.

To stop and keep your data, run
`docker compose --env-file .env -f deploy/docker-compose.yml down`.
To start again, repeat the start command for your platform with the same
`.env`. See the [quickstart guide](docs/quickstart.md) for troubleshooting.

## Install the Ubuntu release candidate

Use a private Ubuntu Server 24.04 amd64 test VM with disposable data.
For your first trial, follow the [source quickstart](docs/quickstart.md).
Use the package below only to evaluate the published installer.

```bash
release_tag=v1.2.3-rc.23
base_url="https://github.com/ProhibitedTV/BitRiver-Live/releases/download/${release_tag}"
curl -fLO "${base_url}/bitriver-live_${release_tag}_amd64.deb"
```

**Before installing**, follow the [Ubuntu verification and installation
steps](docs/installing-on-ubuntu.md#2-download-and-verify-a-release-artifact)
in the same directory. Verify the signed release manifest and compare the
package digest. Stop on any failure. The installer stages a disabled service.
Activation is a separate step after configuration and health checks.

Prefer a portable archive? The same release includes
`bitriver-launcher-linux-amd64.tar.gz`, plus Linux arm64 packages, RPMs, a
Windows MSI, launcher archives, a Homebrew formula, checksums, signatures, and
software bills of materials.

Maintainers can also dispatch the manual **Clean host qualification** workflow
with the candidate tag and signed release-set SHA-256. It performs no source
checkout: it installs the public Ubuntu package on a clean Ubuntu 24.04 VM,
verifies all five image signatures, starts the systemd-managed stack, exercises
doctor/smoke/authenticated OME, same-tag upgrade and restart recovery, and
proves ordinary uninstall retains configuration and data. This hosted proof
complements rather than replaces the real XOA/Nginx Proxy Manager checklist
below.

## First broadcast

1. Sign in with the bootstrapped administrator, or enable self-signup for a
   private evaluation.
2. Open **Creator setup**, create a channel, and copy the masked OBS settings.
3. In OBS, put the displayed RTMP URL in **Server** and the secret stream key in
   its separate **Stream Key** field.
4. Start streaming and wait for the channel to become live.
5. Open its public channel page in a second browser session. Confirm video,
   audio, chat, and the offline transition after OBS stops.

Never put a stream key in screenshots, issue bodies, logs, or committed files.

**Using BitRiver Studio OS?** Channel owners can download a
[profile without the stream key](docs/studio-os-integration.md) from
**Stream settings**. The companion importer is still under review.
OBS works independently of this optional download.

## How media moves

```mermaid
flowchart LR
  OBS["OBS / RTMP encoder"] -->|"RTMP + private stream key"| SRS["SRS ingest"]
  SRS -->|"authenticated publish callback"| API["Go control plane"]
  API -->|"public channel mapping"| SRS
  SRS -->|"private RTMP forward"| OME["OvenMediaEngine"]
  API -->|"job lifecycle"| FFmpeg["FFmpeg transcoder"]
  OME -->|"LL-HLS at /live/"| Viewer["Next.js viewer"]
  FFmpeg -->|"HLS renditions at /hls/"| Viewer
  API --> Postgres[("Postgres")]
  API --> Redis[("Redis")]
```

The private stream key never becomes the public OME stream name. SRS validates
the key through the control plane and forwards the broadcast as
`default/live/<channel-id>`. Public LL-HLS is then
`https://your-host/live/<channel-id>/llhls.m3u8`.

OME process health is not playback proof. Release and production acceptance
also require the declared `default/live` application, a real publish, manifest
retrieval, and several seconds of decoded audio/video.

## Home hosting behind Nginx Proxy Manager

The intended home-hosting shape is an Ubuntu VM on XCP-ng/XOA with Nginx Proxy
Manager (NPM) at the HTTPS edge:

- Forward the public app host to the VM on TCP `8080`; `/viewer`, `/api`,
  `/admin`, websocket routes, and `/live/` stay on that origin.
- Forward `/hls/` to the VM on TCP `9080` for transcoder renditions.
- Publish creator ingest separately on TCP `1935`. NPM's HTTP Proxy Host cannot
  carry RTMP; use an NPM Stream entry or another L4 path.
- Keep Postgres, Redis, SRS control, transcoder control, and the OME manager API
  private.
- Open OME signalling, relay, and UDP ICE ports only when you deliberately
  enable and test WebRTC. An HTTP reverse proxy does not replace those NAT and
  firewall rules.

Use the complete [NPM/Cloudflare guide](docs/reverse-proxy-npm-cloudflare.md)
and [single-host production runbook](docs/production-single-host.md), including
the exact trusted-proxy, TLS, firewall, and media-port guidance.

## Production evidence boundary

RC23 proves:

- a checksum-complete, signed public release set and five signed, anonymously
  readable GHCR image digests;
- package install/inspect/remove on Ubuntu 24.04, Debian 12, and Rocky Linux 9;
- a pull-only tagged stack with authenticated configuration and bounded OME
  startup; and
- an eight-stage product gate covering accounts/channel creation, RTMP live
  state, decoded live media, offline transition, chat/moderation, VOD upload and
  playback, and aggregate status.

Before calling your own host production-ready, also record on that host:

- clean Ubuntu/XOA installation and firewall/NAT behavior;
- browser access through the real NPM/TLS path;
- authenticated OME manager access plus live and rendition playback;
- boot recovery after a VM reboot; and
- repeated OME restart/media recovery without stale live state or jobs.

The commands and evidence checklist are in the
[Ubuntu guide](docs/installing-on-ubuntu.md),
[release gates](docs/release-gates.md), and
[production release runbook](docs/production-release.md).

## Operate and recover

Installed Ubuntu host:

```bash
sudo bitriver-host status
sudo bitriver-host logs
sudo journalctl -u bitriver-live-compose.service -n 200 --no-pager
```

Source checkout:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml ps
docker compose --env-file .env -f deploy/docker-compose.yml logs --tail=200 \
  bitriver-live srs-controller ome transcoder
go run ./cmd/bitriver smoke --env-file ./.env
```

Back up configuration, Postgres, and media state before upgrades. The Ubuntu
uninstaller preserves `/etc/bitriver-live` and `/var/lib/bitriver-live` unless
you supply both explicit purge flags. See [operations](docs/operations.md),
[upgrades and rollback](docs/upgrades.md), and
[security](docs/security.md).

## Support boundary

Supported and actively hardened:

- One operator-managed host using the canonical Docker Compose contract
- Source-checkout evaluation on Windows Docker Desktop, macOS, and Linux
- Ubuntu Server 24.04 amd64 as the first packaged production target
- RTMP ingest, OME LL-HLS, transcoding, viewer, chat, moderation, and VOD

Not promised:

- A managed BitRiver service
- Hands-off high availability, autoscaling, or multi-host failover
- Kubernetes as the primary installation path
- CDN or global-distribution guarantees
- Stable-release support while `v1.2.3` remains a release candidate

## Verify or contribute

Run the repository gate from Git Bash, Linux, or macOS:

```bash
./scripts/verify.sh --viewer
```

Read [CONTRIBUTING.md](CONTRIBUTING.md), [testing](docs/testing.md), and the
[deployment contract](docs/contract.md) before changing runtime behavior.
Security reports belong through [SECURITY.md](SECURITY.md), not a public issue.

Repository map:

- [`cmd/`](cmd) — process entrypoints and the deployment CLI
- [`internal/`](internal) — API, auth, ingest, storage, server, and runtime code
- [`web/viewer/`](web/viewer) — the public Next.js application
- [`deploy/`](deploy) — Compose, migrations, media config, and installers
- [`scripts/`](scripts) — quickstart, validation, backup, and release helpers
- [`docs/`](docs) — architecture, operator, security, testing, and release docs

Start with [quickstart](docs/quickstart.md), [architecture](docs/architecture.md),
[stream lifecycle](docs/stream-lifecycle.md), [support](SUPPORT.md), and the
[changelog](CHANGELOG.md).
