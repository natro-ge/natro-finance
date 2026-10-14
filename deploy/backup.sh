#!/usr/bin/env bash
# Nightly backup: consistent snapshot → age-encrypted → uploaded with rclone,
# keeping BACKUP_KEEP_DAYS days (PLAN.md section 12). Run by finance-backup.timer.
set -euo pipefail
source /etc/finance/finance.env

: "${BACKUP_AGE_RECIPIENT:?set BACKUP_AGE_RECIPIENT in /etc/finance/finance.env}"
: "${BACKUP_REMOTE:?set BACKUP_REMOTE in /etc/finance/finance.env}"
keep="${BACKUP_KEEP_DAYS:-30}"
# The app reads this to show the last backup and warn when it's overdue.
stampfile=/var/lib/finance/last-backup

stamp=$(date -u +%Y-%m-%dT%H%M%SZ)
name="finance-$stamp.db.age"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

/opt/finance/finance backup -db /var/lib/finance/finance.db -out "$work/finance-$stamp.db"
age -r "$BACKUP_AGE_RECIPIENT" -o "$work/$name" "$work/finance-$stamp.db"
rm -f "$work/finance-$stamp.db"

# --s3-no-head: Cloudflare R2 answers rclone's read-back after an upload with
# "NotImplemented", so check the size here instead.
rclone copy "$work/$name" "$BACKUP_REMOTE/" --s3-no-check-bucket --s3-no-head
uploaded=$(rclone lsf --format s "$BACKUP_REMOTE/$name" --s3-no-check-bucket)
local_size=$(stat -c %s "$work/$name")
if [ "$uploaded" != "$local_size" ]; then
	echo "backup $name: uploaded size '$uploaded' isn't $local_size" >&2
	exit 1
fi

rclone delete "$BACKUP_REMOTE/" --min-age "${keep}d" --include 'finance-*.db.age'
date -u +%Y-%m-%dT%H:%M:%SZ > "$stampfile"
chmod 0644 "$stampfile"
echo "backup $name ($local_size bytes) uploaded to $BACKUP_REMOTE"
