#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

BACKUP_DIR="${BITRIVER_BACKUP_DIR:-$REPO_ROOT/data/backups/postgres}"
RETENTION_DAYS="${BITRIVER_BACKUP_RETENTION_DAYS:-14}"
KEEP_MIN="${BITRIVER_BACKUP_KEEP_MIN:-3}"

if [[ ! $KEEP_MIN =~ ^[1-9][0-9]{0,8}$ || ! $RETENTION_DAYS =~ ^(0|[1-9][0-9]{0,8})$ ]]; then
  echo "error: BITRIVER_BACKUP_KEEP_MIN must be positive and BITRIVER_BACKUP_RETENTION_DAYS non-negative (up to 9 decimal digits)" >&2
  exit 1
fi

if [[ ! -d "$BACKUP_DIR" ]]; then
  echo "backup directory does not exist, skipping prune: $BACKUP_DIR" >&2
  exit 0
fi

# Compare only the producer's two known paths, never filenames supplied by
# the checksum file. Leave incomplete sets and unexpected files for review.
valid_set() {
  local file=$1 asset
  for asset in "$file" "$file.manifest.json" "$file.sha256"; do
    [[ -f $asset && ! -L $asset && -s $asset ]] || return 1
  done
  sha256sum "$file" "$file.manifest.json" | cmp -s - "$file.sha256"
}

export LC_ALL=C
CDPATH='' cd -- "$BACKUP_DIR"
shopt -s nullglob
backups=(bitriver-postgres-*.sql.gz)
if (( ${#backups[@]} <= KEEP_MIN )); then
  echo "found ${#backups[@]} archives, keep_min=$KEEP_MIN; nothing to prune" >&2
  exit 0
fi

# Avoid reading large archives until at least one is eligible for pruning.
expired=$(find . -maxdepth 1 -type f -name 'bitriver-postgres-*.sql.gz' -mtime "+$RETENTION_DAYS" -print -quit)
[[ -n $expired ]] || exit 0
for tool in sha256sum cmp; do
  command -v "$tool" >/dev/null || { echo "error: required command not found: $tool" >&2; exit 1; }
done

# Timestamp order is chronological. Protect the newest verified copies
# before considering an older set for deletion, even if all are expired.
kept=0
for ((i=${#backups[@]}-1; i>=0; i--)); do
  file=${backups[i]}
  [[ $file =~ ^bitriver-postgres-[0-9]{8}T[0-9]{6}Z\.sql\.gz$ ]] || continue
  if (( kept >= KEEP_MIN )); then
    expired=$(find "$file" -maxdepth 0 -type f -mtime "+$RETENTION_DAYS" -print)
    [[ -n $expired ]] || continue
  fi
  if ! valid_set "$file"; then
    echo "warning: preserving incomplete or invalid backup set: $file" >&2
    continue
  fi
  if (( kept < KEEP_MIN )); then
    kept=$((kept + 1))
    continue
  fi
  echo "pruning backup $file" >&2
  rm -f -- "$file" "$file.manifest.json" "$file.sha256"
done
