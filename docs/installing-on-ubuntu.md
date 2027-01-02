# Install BitRiver Live on Ubuntu

This is the artifact-only installation path for an operator-managed Ubuntu VM. It installs the canonical Docker Compose stack; it does not build application images or require a source checkout.

> **For isolated evaluation only.** [v1.2.3-rc.23](releases/v1.2.3-rc.23.md)
> predates fixes for stream key exposure, upload authorization and first login.
> Keep it off the public Internet and use disposable accounts and media.
> For a first local stream, use the [source quickstart](quickstart.md).
> Review the [upgrade precautions](production-release.md) before reusing data.

A tag containing a hyphen is a GitHub prerelease and does not move the `latest`
image tag. Official images use `ghcr.io/prohibitedtv`; forks and mirrors can
override `BITRIVER_IMAGE_NAMESPACE`. The release workflow logs out of GHCR and
proves that all five exact-tag manifests are anonymously readable before it
publishes the GitHub prerelease.

## Support and evidence boundary

- Production target: Ubuntu Server 24.04 LTS on amd64.
- Package build coverage: amd64 and arm64 `.deb`/`.rpm` artifacts.
- Package install coverage: Ubuntu 24.04, Debian 12, and Rocky Linux 9 containers.
- RC23 release evidence: Ubuntu 24.04, Debian 12, and Rocky Linux 9 package
  install/inspect/remove passed; the pull-only five-image stack passed real
  RTMP, decoded OME/transcoder media, chat/moderation, VOD, and aggregate
  status checks. The release set binds that evidence to source commit
  `98d36dd3e344b83c6c1b949de9081a395625ad07` and workflow run `37222962594`.
- **Known RC23 package issue.** On a fresh Ubuntu VM, OME played but the
  installed media mount blocked nginx. See the [reboot test and HTTP 403
  diagnosis](#7-reboot-acceptance-on-xoa) before relying on smoke results.
- Provisional until target-host evidence is recorded: Debian/Rocky production
  support, arm64, clean XOA/XCP-ng installation, NPM browser access, reboot
  recovery, and repeated OME failure/media recovery.

The installer proves rendered configuration, migration completion, process
health, and critical Compose health. RC23's tag workflow also proved the real
media/API product path from published images. Stable promotion still requires
the package to be installed and exercised on the target Ubuntu VM through its
real proxy, firewall, authenticated OvenMediaEngine control path, and reboot
cycle.

The repository's manual **Clean host qualification** workflow automates the
release-only Ubuntu portion on an ephemeral Ubuntu 24.04 amd64 VM. It accepts
the candidate tag and expected signed-root SHA-256, performs no repository
checkout, verifies the root/package/five image signatures, installs the `.deb`,
activates the non-root systemd stack, and tests doctor, smoke, authenticated OME
control, same-tag upgrade, OME/Docker/systemd restart, and data-preserving
uninstall. Its
sanitized report remains partial evidence: an ephemeral hosted runner cannot
prove your XCP-ng/XOA reboot, NPM TLS/WebSocket route, router/firewall rules, or
post-reboot ingest and decoded playback.

## XOA/XCP-ng VM baseline

Create a bridged Ubuntu 24.04 VM with:

- 4 vCPU, 8 GiB RAM, and 40 GiB or more storage for a practical starting point.
- A stable DHCP reservation or static LAN address.
- Correct DNS, NTP, and a hostname that survives reboot.
- A separate backup target for Postgres, `/etc/bitriver-live`, and `/var/lib/bitriver-live`.

The built-in doctor floor is 4 logical CPUs, 8 GiB RAM, and 20 GiB free disk.
Transcoding, concurrent streams, and media retention normally need more. Take
an XOA snapshot before upgrades, but do not treat a VM snapshot as the only
database backup.

## 1. Install Docker Engine and Compose

Use Docker's official Ubuntu repository instructions rather than the convenience script for a production VM:

- [Install Docker Engine on Ubuntu](https://docs.docker.com/engine/install/ubuntu/)
- [Install the Docker Compose plugin](https://docs.docker.com/compose/install/linux/)

The required packages from that repository are:

```bash
sudo apt update
sudo apt install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
sudo systemctl enable --now docker
sudo usermod -aG docker "$USER"
```

Install the download, verification and recovery tools. Follow the
[Cosign installation instructions](https://docs.sigstore.dev/cosign/system_config/installation/)
to install Cosign before continuing.

```bash
sudo apt install curl jq openssl python3 tar postgresql-client
tar --version | head -n 1  # must identify GNU tar
cosign version
```

Sign out and back in after changing group membership, then verify the non-root operator can reach Docker:

```bash
docker version
docker compose version
docker run --rm hello-world
```

Membership in the `docker` group is effectively root-level host access. Use a dedicated operator account and do not grant it casually.

## 2. Download and verify a release artifact

Choose **one** file from the [RC23 release](https://github.com/ProhibitedTV/BitRiver-Live/releases/tag/v1.2.3-rc.23).
For Ubuntu use the default `.deb`. To test the portable launcher instead,
replace the `artifact=` line with `artifact=bitriver-launcher-linux-amd64.tar.gz`.
Use the same Bash session and an empty working directory. If you already
downloaded the package from the README, the block refreshes that copy.

```bash
release_tag=v1.2.3-rc.23
artifact="bitriver-live_${release_tag}_amd64.deb"
base_url="https://github.com/ProhibitedTV/BitRiver-Live/releases/download/${release_tag}"
identity="https://github.com/ProhibitedTV/BitRiver-Live/.github/workflows/release.yml@refs/tags/${release_tag}"
(
  set -euo pipefail
  for file in "$artifact" CHECKSUMS.txt release-set.json release-set.sigstore.json; do
    curl -fLO "${base_url}/${file}"
  done
  cosign verify-blob \
    --bundle release-set.sigstore.json \
    --certificate-identity "$identity" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    release-set.json
  expected="$(jq -er --arg name "$artifact" --arg tag "$release_tag" '
    select(.candidate.tag == $tag)
    | [.artifacts[] | select(.name == $name) | .sha256]
    | select(length == 1) | .[0] | select(test("^[0-9a-f]{64}$"))
  ' release-set.json)"
  printf '%s  %s\n' "$expected" "$artifact" | sha256sum --check -
  echo "Verified $artifact"
)
```

**Stop unless the last line says `Verified` followed by your file name.**
Stop if a signed revocation marker is attached to the release. Retain the
checksum list with the package. The signed manifest is the source of the
expected package hash.

For RC23, the expected `release-set.json` SHA-256 is
`1bc19e64a77e49924852d722e9672b5b43da3c1acea6b99614d26bfea68c7bdd`.
Compare with the [published snapshot](releases/v1.2.3-rc.23.md).

Confirm the matching images are public before changing the host:

```bash
for image in bitriver-live bitriver-viewer bitriver-srs-controller bitriver-transcoder bitriver-ome-config; do
  docker buildx imagetools inspect "ghcr.io/prohibitedtv/${image}:${release_tag}" >/dev/null
done
```

## 3. Stage the disabled service

### Ubuntu package

Run only for a verified `.deb`. Then skip the portable launcher section.

```bash
sudo apt install "./bitriver-live_${release_tag}_amd64.deb" &&
  sudo bitriver-host install --operator-user "$USER"
```

### Portable launcher

Run only for a verified launcher archive. Verify the binary inside the
archive before running its installer.

```bash
tar -xzf bitriver-launcher-linux-amd64.tar.gz &&
  cd bitriver-launcher-linux-amd64 &&
  cosign verify-blob \
    --bundle bin/bitriver.sigstore.json \
    --certificate-identity "$identity" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    bin/bitriver &&
  sudo ./install.sh install --operator-user "$USER"
```

### What to expect

Installation is deliberately two-phase. It rotates sample credentials and installs a disabled systemd unit, but it does not start public services before production network values pass validation.

The filesystem contract is:

| Path | Purpose | Removal behavior |
| --- | --- | --- |
| `/opt/bitriver-live` | Versioned program assets, binaries, and Compose workspace | Replaced on upgrade; removed on uninstall |
| `/etc/bitriver-live/bitriver.env` | Operator environment and secrets, mode `0600` | Preserved by default |
| `/etc/bitriver-live/deploy/ome/Server.generated.xml` | Deployment-time OME config, mode `0640`, operator UID/GID | Preserved by default; never publish it |
| `/etc/bitriver-live/deploy/srs/conf/srs.generated.conf` | Deployment-time SRS config, mode `0640`, operator UID/GID | Preserved by default; never publish it |
| `/var/lib/bitriver-live` | API and transcoder bind mounts. Postgres and Redis use separate Docker volumes. | Preserved by default |
| `/etc/systemd/system/bitriver-live-compose.service` | Bounded Compose lifecycle unit | Removed on uninstall |

The packaged installer persists `BITRIVER_CONFIG_ROOT=/etc/bitriver-live` and
the selected Docker operator's numeric `BITRIVER_HOST_UID`/
`BITRIVER_HOST_GID` in `bitriver.env`. The packaged unit supplies the same
values. Compose can therefore map the private config directory into its three
short-lived config helpers and run only config/data bind-writing services as
the host owner. Program assets stay read-only in those helpers; renderers write
through `/etc/bitriver-live/deploy` on the separate config bind and the token
verifier reads that same path. These values are
installer-managed: upgrades preserve every other operator setting and reject
any duplicate managed key before rewriting the file. Keep using
`bitriver-host activate` or the installed unit so durable config/data remains
reachable without loosening mode `0600` secrets or copying them into
`/opt/bitriver-live`.

Upgrades from candidates that stored generated output directly at
`/etc/bitriver-live/Server.generated.xml` or
`/etc/bitriver-live/srs.generated.conf` move a sole legacy file byte-for-byte
into the source-shaped tree and leave a compatibility link at the former path.
If both old and new locations contain different regular files, installation
stops before staging new program assets. Compare and reconcile those private
files locally, then rerun the upgrade; do not post their contents in an issue.
The OME and SRS containers receive the selected operator GID only as a
supplementary read group; their config mounts stay read-only and all Linux
capabilities remain dropped. Keep `/etc/bitriver-live/bitriver.env` mode `0600`.

Do not copy numeric IDs from another machine. If the Docker operator changes,
rerun `sudo bitriver-host install --operator-user NEW_USER` from the installed
release so all three managed values and the unit are regenerated together.

## 4. Configure public values

Run the guided wizard:

```bash
sudo bitriver-host configure
sudo bitriver-host doctor
```

For a VM behind Nginx Proxy Manager (NPM), use values equivalent to:

```dotenv
BITRIVER_LIVE_MODE=production
BITRIVER_DEPLOY_IMAGE_SOURCE=pull
NEXT_PUBLIC_API_BASE_URL=
NEXT_PUBLIC_VIEWER_URL=https://stream.example.com/viewer
BITRIVER_VIEWER_ORIGIN=https://stream.example.com
BITRIVER_LIVE_ADMIN_CORS_ORIGINS=https://stream.example.com
BITRIVER_LIVE_VIEWER_CORS_ORIGINS=https://stream.example.com
BITRIVER_PUBLIC_DOMAIN=stream.example.com
BITRIVER_LIVE_RATE_TRUSTED_PROXIES=10.0.10.5/32
BITRIVER_OME_BIND=0.0.0.0
BITRIVER_OME_IP=0.0.0.0
BITRIVER_OME_LLHLS_ORIGIN=http://ome:8080
BITRIVER_OME_PUBLIC_LLHLS_BASE_URL=https://stream.example.com/live
BITRIVER_TRANSCODER_PUBLIC_BASE_URL=https://stream.example.com/hls
BITRIVER_SRS_PUBLIC_RTMP_BASE_URL=rtmp://ingest.example.com:1935/live
```

Use the NPM host's exact LAN IP/CIDR for `BITRIVER_LIVE_RATE_TRUSTED_PROXIES`; do not trust an entire LAN unless every machine on it may set forwarded client-IP headers. OME's local listener remains wildcard inside Docker. Public LL-HLS is advertised through BitRiver's same-origin `/live` proxy, while the RTMP URL must name the TCP endpoint creators can reach.

Before activation, review the secret file without copying it into tickets or logs:

```bash
sudoedit /etc/bitriver-live/bitriver.env
sudo -u "$USER" /opt/bitriver-live/bin/bitriver env validate \
  --env-file /etc/bitriver-live/bitriver.env
```

Activation in production pull mode requires immutable first-party digests for `bitriver-live`, `bitriver-viewer`, `bitriver-srs-controller`, `bitriver-transcoder`, and `bitriver-ome-config`. Resolve each published tag as shown in [`docs/production-release.md`](production-release.md), then store it in the matching `/etc/bitriver-live/bitriver.env` key with an `@` prefix, for example `BITRIVER_OME_CONFIG_IMAGE_DIGEST=@sha256:...`. Pin the documented third-party image digests as well; never copy a digest from a different release tag or architecture set.

## 5. Configure Nginx Proxy Manager and the firewall

Create an NPM Proxy Host for `stream.example.com`:

- Forward scheme: `http`
- Forward host: the BitRiver VM's stable LAN address
- Forward port: `8080`
- Websockets Support: enabled
- TLS certificate: enabled, with Force SSL

The default API entrypoint serves `/`, `/api`, `/admin`, and reverse-proxies `/viewer` and `/live`, so keep those paths on the same upstream. Add an NPM custom location for `/hls/` that forwards to the same VM on port `9080` and preserves the prefix. The example above therefore advertises `https://stream.example.com/hls`. A separate media hostname is also valid when it forwards to `9080` and the public base URL matches it exactly.

Restrict host-published management ports to trusted networks. The default exposure plan is:

| Port | Protocol | Exposure |
| --- | --- | --- |
| `8080` | TCP/HTTP | NPM to BitRiver app; do not publish directly when NPM fronts it |
| `9080` | TCP/HTTP | NPM to transcoder media host |
| `1935` | TCP/RTMP | Direct/NAT only when remote encoders ingest |
| `8083` | TCP/HTTP | Private OME LL-HLS diagnostic mapping; the supported viewer path is `/live/` through port `8080` |
| `9000` or `9443` | TCP/WebSocket | OME signalling; requires a validated public WSS route |
| `3478` | TCP and UDP | OME relay when WebRTC uses it |
| `10000-10009` | UDP | OME ICE media range when WebRTC uses it |
| `8081`, `8082`, `9001`, `1985`, `1986`, `5432` | TCP | Management/internal; keep private unless a specific runbook requires access |

NPM is an HTTP reverse proxy and does not replace the UDP/NAT rules required by WebRTC. Docker-published ports can also bypass ordinary UFW expectations; enforce public exposure at the hypervisor/router and Docker `DOCKER-USER` chain as appropriate. Keep the XOA management network separate from public media traffic.

If Cloudflare is also in front of NPM, follow [`docs/reverse-proxy-npm-cloudflare.md`](reverse-proxy-npm-cloudflare.md). Do not assume Cloudflare's normal HTTP proxy carries RTMP, TURN, or arbitrary UDP.

## 6. Activate and prove OME is online

Activation validates the host and environment, enables the service, runs bounded quickstart, and fails when critical Compose services do not become healthy:

```bash
sudo bitriver-host activate
sudo bitriver-host status
curl -fsS https://stream.example.com/readyz
curl -fsS https://stream.example.com/healthz
```

For OME-specific diagnosis:

```bash
sudo -u "$USER" docker compose \
  --file /opt/bitriver-live/deploy/docker-compose.yml \
  --env-file /etc/bitriver-live/bitriver.env \
  ps ome ome-config ome-health-token-check bitriver-live

sudo -u "$USER" docker compose \
  --file /opt/bitriver-live/deploy/docker-compose.yml \
  --env-file /etc/bitriver-live/bitriver.env \
  logs --tail=120 ome ome-config ome-health-token-check bitriver-live
```

Do not paste the environment or generated OME XML into public logs. A green container root probe is necessary but not sufficient. Before release approval, also record:

1. Authenticated OME manager/control success using the deployment token.
2. Real RTMP publish from an encoder.
3. `https://stream.example.com/live/<channel-id>/llhls.m3u8` returns through NPM and several seconds of audio/video decode.
4. Every advertised transcoder rendition under `/hls/` returns successfully.
5. Stop/start and failure recovery without stale OME applications or jobs.

## 7. Reboot acceptance on XOA

Run the media checks in section 6 first. On a release containing
`scripts/verify_host_reboot.py`, run the following as the Docker operator.
Use a fresh path on persistent storage for each rehearsal. The helper
requires Python 3, the local default Docker context, all 13 image references
pinned by digest, and the standard packaged paths. RC23 lacks the helper
and the installer correction. On that tag use the manual checks below and
record a change of kernel boot ID on the same host privately.

```bash
python3 /opt/bitriver-live/scripts/verify_host_reboot.py before \
  --state "$HOME/bitriver-reboot.json"
```

Stop on failure. Schedule downtime, stop publishing and run `sudo reboot`
from the guest when ready. The helper never starts or restarts services.
After reconnecting, wait for startup to finish without manual intervention.
Check the service and public endpoint on every release, replacing the example
hostname with your own.

```bash
systemctl is-enabled bitriver-live-compose.service
systemctl is-active bitriver-live-compose.service
sudo bitriver-host status
curl -fsS https://stream.example.com/readyz
```

If you captured a baseline, finish within 24 hours as the same operator.

```bash
python3 /opt/bitriver-live/scripts/verify_host_reboot.py after \
  --state "$HOME/bitriver-reboot.json"
```

Both phases check service enablement and activity, Compose health and
completed jobs, nginx traversal, environment validation and smoke. The second
phase checks for a different kernel boot on the same machine with unchanged
environment, Compose file, binaries and image references. Keep the mode
`0600` baseline private. It contains fingerprints of sensitive inputs.
Record any manual recovery as a failed automatic restart even if later
checks pass.

Publish to the same channel again. Repeat authenticated OME control and
decode audio and video through the public proxy for OME and **every**
advertised rendition. Stop the encoder and confirm the channel goes offline.
Retain only the summary lines, tag, architecture, OS, Docker and Compose
versions, timestamps and redacted results.

### When OME plays but transcoder HLS returns HTTP 403

Check traversal as the actual nginx worker, after the first stream.

```bash
docker compose --file /opt/bitriver-live/deploy/docker-compose.yml \
  --env-file /etc/bitriver-live/bitriver.env \
  exec -T --user nginx transcoder-public sh -ec 'test -x /work && test -x /work/public'
```

The RC23 installer sets the mount root to `0750`. The corrected installer
sets only `/var/lib/bitriver-live/transcoder` to `0751` during install or
upgrade. This lets nginx reach public files without listing or writing to
the mount root. Keep the host parent and API directory at `0750`. Avoid
recursive permission changes. Check for symlinks at the data and transcoder
roots before upgrading. The installer refuses those layouts. Follow the
normal upgrade steps below with a verified package containing the fix,
then repeat the media and reboot checks.

### Local VM results on 2027-01-02

A disposable, NAT-isolated VirtualBox guest ran Ubuntu 24.04.5 amd64 with
four vCPUs, 9 GiB RAM, Docker Engine 29.10.2 and Compose v5.8.1. The host
had no checkout. We verified the RC23 release set, package checksum, five
first-party image signatures and all 13 image pins.

| Stage | Observed result |
| --- | --- |
| Published RC23 `.deb` | Install left the unit disabled. Doctor and activation passed. The unit recovered automatically on reboot. All seven smoke checks and authenticated OME passed. OME decoded, but the first transcoder playlist returned 403. The permission failure persisted after reboot. |
| Local installer upgrade with the same RC23 runtime | Traversal passed as nginx. Listing and writing the mount root remained blocked. The environment was unchanged. The helper rejected a same-boot comparison. |
| Second guest reboot | Nine services recovered and four initialization jobs succeeded. Before and after reboot, the same channel accepted synthetic RTMP. FFmpeg decoded three seconds with audio on OME and all three advertised renditions (1080p, 720p, 480p). The first post-reboot playlist request timed out and succeeded on retry. The channel returned offline. |
| Normal uninstall and package removal | The unit, binaries and running stack were gone. Configuration hashes, API and media markers, and the original Postgres and Redis volumes were retained. |

The corrected installer and helper were tested separately from the signed
package. A new signed candidate still needs a clean install and the target
XOA, TLS, browser and firewall checks.

## Operations

Status and logs:

```bash
sudo bitriver-host status
sudo bitriver-host logs
sudo journalctl -u bitriver-live-compose.service -n 200 --no-pager
```

Archive upgrade:

```bash
tar -xzf bitriver-launcher-linux-amd64.tar.gz
cd bitriver-launcher-linux-amd64
sudo ./install.sh upgrade --operator-user "$USER"
```

Package upgrade:

```bash
sudo apt install ./bitriver-live_vNEXT_amd64.deb
sudo bitriver-host upgrade --operator-user "$USER"
```

Back up and validate restore procedures before upgrading; see [`docs/upgrades.md`](upgrades.md).

### Lost-host recovery

Release payloads built after the packaged recovery foundation contain the
canonical commands under `/opt/bitriver-live/scripts` and in the launcher's
`share/bitriver-live/scripts` tree. Verify those files are present in the exact
release before relying on them; RC20 predates this payload, so its package alone
cannot satisfy the final artifact-only disaster-recovery gate.

Keep the encrypted `bitriver.host-backup/v1` archive, manifest, checksum,
separately protected passphrase, exact signed release set, and provider object
backup available off-host. On a replacement machine, verify and extract the
matching launcher first, restore host state before package installation, then
install the exact package so it preserves and reconnects recovered paths:

```bash
sudo share/bitriver-live/scripts/restore-host-state.sh \
  --archive /mnt/off-host/bitriver-host-YYYYMMDDTHHMMSSZ.tar.gz.enc \
  --expected-release "$release_tag" \
  --expected-commit "$release_commit" \
  --passphrase-file /root/bitriver-recovery.pass \
  --report /var/backups/bitriver-live/host-restore-report.json

sudo apt install "./bitriver-live_${release_tag}_amd64.deb"
sudo bitriver-host install --operator-user "$USER"
```

The recovered Postgres trio is under
`/var/backups/bitriver-live/recovery/postgres`. Restore it into a fresh database,
point the preserved environment at that database, restore external objects,
run migration preflight and the production golden path, then activate/reopen
traffic. Follow the complete sequence and safety boundary in
[`docs/operations.md`](operations.md#encrypted-packaged-host-recovery-set).

Safe uninstall removes program/service integration and retains configuration and data:

```bash
sudo bitriver-host uninstall
sudo apt remove bitriver-live  # package installs only
```

Permanent purge requires both explicit flags:

```bash
sudo bitriver-host uninstall --purge-data --yes-really-purge
sudo apt remove bitriver-live  # package installs only
```

The purge deletes `/etc/bitriver-live` and `/var/lib/bitriver-live`. Verify backups first.
