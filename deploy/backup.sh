#!/usr/bin/env bash
# Nightly backup: consistent snapshot → age-encrypted → uploaded with rclone,
# keeping BACKUP_KEEP_DAYS days (PLAN.md section 12). Run by finance-backup.timer.
set -euo pipefail
source /etc/finance/finance.env

: "${BACKUP_AGE_RECIPIENT:?set BACKUP_AGE_RECIPIENT in /etc/finance/finance.env}"
: "${BACKUP_REMOTE:?set BACKUP_REMOTE in /etc/finance/finance.env}"
keep="${BACKUP_KEEP_DAYS:-30}"

stamp=$(date -u +%Y-%m-%dT%H%M%SZ)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

/opt/finance/finance backup -db /var/lib/finance/finance.db -out "$work/finance-$stamp.db"
age -r "$BACKUP_AGE_RECIPIENT" -o "$work/finance-$stamp.db.age" "$work/finance-$stamp.db"
rm -f "$work/finance-$stamp.db"

rclone copy "$work/finance-$stamp.db.age" "$BACKUP_REMOTE/" --s3-no-check-bucket
rclone delete "$BACKUP_REMOTE/" --min-age "${keep}d" --include 'finance-*.db.age'
echo "backup finance-$stamp.db.age uploaded to $BACKUP_REMOTE"
