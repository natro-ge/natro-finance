#!/usr/bin/env bash
# Allow HTTPS (443) only from Cloudflare's published IP ranges, so the raw
# server IP answers nothing to scanners (PLAN.md section 11). Run as root;
# setup-server.sh installs a monthly timer for it.
set -euo pipefail

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsS --max-time 30 https://www.cloudflare.com/ips-v4 -o "$tmp/v4"
curl -fsS --max-time 30 https://www.cloudflare.com/ips-v6 -o "$tmp/v6"
# Refuse to continue on an empty or suspicious download (that would lock everyone out).
[ "$(grep -cE '^[0-9a-f.:]+/[0-9]+$' "$tmp/v4")" -ge 10 ] || { echo "bad ips-v4 list" >&2; exit 1; }
[ "$(grep -cE '^[0-9a-f.:]+/[0-9]+$' "$tmp/v6")" -ge 5 ] || { echo "bad ips-v6 list" >&2; exit 1; }

# Drop old Cloudflare rules (tagged by comment), then add the current ones.
while true; do
  n=$(ufw status numbered | grep 'cloudflare' | head -1 | sed -E 's/^\[ *([0-9]+)\].*/\1/') || true
  [ -n "${n:-}" ] || break
  ufw --force delete "$n" >/dev/null
done
while read -r cidr; do
  [ -n "$cidr" ] && ufw allow proto tcp from "$cidr" to any port 443 comment 'cloudflare' >/dev/null
done < <(cat "$tmp/v4" "$tmp/v6")
ufw reload >/dev/null
echo "443 allowed from $(cat "$tmp/v4" "$tmp/v6" | wc -l) Cloudflare ranges"
