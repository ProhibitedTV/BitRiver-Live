#!/usr/bin/env bash
set -euo pipefail

repo_root=$(CDPATH=; cd -- "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
tmp_root=$(mktemp -d "${TMPDIR:-/tmp}/bitriver-release-bundle.XXXXXX")
cleanup() {
  rm -rf -- "$tmp_root"
}
trap cleanup EXIT

bundle_root="$tmp_root/release bundle with spaces"
bash "$repo_root/scripts/stage-release-assets.sh" --output "$bundle_root"

manifest="$repo_root/deploy/install/release-assets.txt"
while IFS= read -r line || [[ -n $line ]]; do
  line=${line%$'\r'}
  [[ -n $line && $line != \#* ]] || continue
  source="$repo_root/$line"
  staged="$bundle_root/$line"
  if [[ -d $source ]]; then
    [[ -d $staged ]] || { echo "missing staged directory: $line" >&2; exit 1; }
  else
    [[ -f $staged ]] || { echo "missing staged file: $line" >&2; exit 1; }
    cmp "$source" "$staged"
  fi
done <"$manifest"

source_env_snapshot="$tmp_root/source-env.example"
cp "$repo_root/deploy/.env.example" "$source_env_snapshot"
tagged_bundle_root="$tmp_root/tagged release bundle"
release_tag="v1.2.3-rc.12"
bash "$repo_root/scripts/stage-release-assets.sh" \
  --output "$tagged_bundle_root" \
  --release-tag "$release_tag"

tagged_env="$tagged_bundle_root/deploy/.env.example"
first_party_tag_keys=(
  BITRIVER_LIVE_IMAGE_TAG
  BITRIVER_VIEWER_IMAGE_TAG
  BITRIVER_SRS_CONTROLLER_IMAGE_TAG
  BITRIVER_TRANSCODER_IMAGE_TAG
  BITRIVER_OME_CONFIG_IMAGE_TAG
)
for key in "${first_party_tag_keys[@]}"; do
  [[ $(grep -c "^${key}=${release_tag}" "$tagged_env") -eq 1 ]] || {
    echo "tagged release bundle does not contain exactly one ${key}=${release_tag}" >&2
    exit 1
  }
done
if grep -Eq '^BITRIVER_(LIVE|VIEWER|SRS_CONTROLLER|TRANSCODER|OME_CONFIG)_IMAGE_TAG=v1\.2\.3$' "$tagged_env"; then
  echo "tagged release bundle retained a stable first-party image tag" >&2
  exit 1
fi
cmp "$source_env_snapshot" "$repo_root/deploy/.env.example"
if bash "$repo_root/scripts/stage-release-assets.sh" \
  --output "$tmp_root/invalid-tag-bundle" \
  --release-tag '1.2.3-rc.12' >/dev/null 2>&1; then
  echo "release asset staging accepted a tag without the required v prefix" >&2
  exit 1
fi
[[ ! -e $tmp_root/invalid-tag-bundle ]] || {
  echo "invalid release tag created a partial bundle" >&2
  exit 1
}
if bash "$repo_root/scripts/stage-release-assets.sh" \
  --output "$tmp_root/invalid-prerelease-bundle" \
  --release-tag 'v1.2.3-rc.012' >/dev/null 2>&1; then
  echo "release asset staging accepted a numeric prerelease identifier with leading zeroes" >&2
  exit 1
fi
[[ ! -e $tmp_root/invalid-prerelease-bundle ]] || {
  echo "invalid prerelease tag created a partial bundle" >&2
  exit 1
}

required=(
  deploy/docker-compose.yml
  deploy/docker-compose.backups.yml
  deploy/.env.example
  deploy/postgres-migrate.sh
  deploy/migrations/0011_channel_schedule.sql
  deploy/ome/Server.xml
  deploy/srs/conf/srs.conf
  deploy/nginx/transcoder-public.conf
  deploy/install/compose-host.sh
  deploy/systemd/bitriver-live-compose.service
  scripts/render-srs-config.sh
  scripts/bitriver-live-wrapper.sh
  scripts/backup-postgres.sh
  scripts/restore-postgres.sh
  scripts/prune-backups.sh
  scripts/qualify_offhost_backup.py
  scripts/verify_host_reboot.py
  scripts/backup-host-state.sh
  scripts/restore-host-state.sh
  scripts/host_recovery.py
  scripts/python.sh
  scripts/stage-release-assets.sh
  docs/installing-on-ubuntu.md
  docs/offhost-backup-qualification.md
)
for relative in "${required[@]}"; do
  [[ -f $bundle_root/$relative ]] || { echo "required release asset missing: $relative" >&2; exit 1; }
done

for executable in \
  scripts/backup-postgres.sh \
  scripts/restore-postgres.sh \
  scripts/prune-backups.sh \
  scripts/backup-host-state.sh \
  scripts/restore-host-state.sh; do
  [[ -x $bundle_root/$executable ]] || {
    echo "packaged recovery command is not executable: $executable" >&2
    exit 1
  }
done

for generated in \
  deploy/ome/Server.generated.xml \
  deploy/srs/conf/srs.generated.conf \
  .env; do
  if [[ -e $bundle_root/$generated ]]; then
    echo "credential-bearing/generated runtime output was packaged: $generated" >&2
    exit 1
  fi
done

grep -Fq "scripts/stage-release-assets.sh --output \"\$out_dir\"" "$repo_root/.github/workflows/release.yml"
grep -Fq "scripts/stage-release-assets.sh --output \"\$launcher_root/share/bitriver-live\"" "$repo_root/.github/workflows/release.yml"
[[ $(grep -Fc -- "--release-tag \"\$RELEASE_TAG\"" "$repo_root/.github/workflows/release.yml") -eq 3 ]] || {
  echo "every release asset staging path must pass the exact immutable release tag" >&2
  exit 1
}
grep -q 'image_name: bitriver-ome-config' "$repo_root/.github/workflows/release.yml"
grep -q 'BITRIVER_IMAGE_NAMESPACE:-ghcr.io/prohibitedtv}/bitriver-ome-config' "$repo_root/deploy/docker-compose.yml"
grep -q 'dst: /usr/local/sbin/bitriver-host' "$repo_root/deploy/installers/nfpm.yaml"

# Check actual Compose interpolation and command splitting without a daemon.
# Keep the rendered environment private, even with disposable fixture values.
compose=()
if docker compose version >/dev/null 2>&1; then
  compose=(docker compose)
elif [[ $(docker-compose version --short 2>/dev/null) =~ ^v?([2-9]|[1-9][0-9]+)\. ]]; then
  compose=(docker-compose)
fi
if (( ${#compose[@]} )); then
  cp "$tagged_env" "$tagged_bundle_root/.env"
  printf '\nBITRIVER_UNRELATED_SENTINEL=omitted\n' >> "$tagged_bundle_root/.env"
  BITRIVER_BACKUP_SOURCE_RELEASE="$release_tag" \
    BITRIVER_BACKUP_SOURCE_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa \
    BITRIVER_POSTGRES_IMAGE_DIGEST="@sha256:$(printf '%064d' 1)" \
    "${compose[@]}" -p backup-check --env-file "$tagged_bundle_root/.env" \
      -f "$tagged_bundle_root/deploy/docker-compose.yml" \
      -f "$tagged_bundle_root/deploy/docker-compose.backups.yml" \
      config --format json > "$tmp_root/compose.json"
  bash "$bundle_root/scripts/python.sh" - "$tmp_root/compose.json" "$release_tag" <<'PY'
import json
import sys
from pathlib import Path

services = json.loads(Path(sys.argv[1]).read_text())["services"]
cron, db = services["backup-cron"], services["postgres"]
env = cron["environment"]
assert "BITRIVER_UNRELATED_SENTINEL" not in env and "BITRIVER_LIVE_ADMIN_PASSWORD" not in env
assert env["BITRIVER_BACKUP_SOURCE_RELEASE"] == sys.argv[2]
assert env["BITRIVER_BACKUP_SOURCE_COMMIT"] == "a" * 40
assert cron["image"] == db["image"] and "@sha256:" in cron["image"]
assert set(cron["networks"]) == set(db["networks"]) == {"internal"}
assert cron["entrypoint"] == ["/bin/sh", "-ec"]
script, = cron["command"]
assert "0 2 * * * /bin/bash /opt/bitriver/scripts/backup-postgres.sh" in script
assert "prune-backups.sh" not in script and "exec crond -f" in script
PY
else
  echo "Skipping backup scheduler render: Docker Compose v2 unavailable."
fi

echo "PASS: release bundle is complete, source-free, tag-correct, and excludes generated credentials"
