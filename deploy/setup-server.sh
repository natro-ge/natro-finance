#!/usr/bin/env bash
# One-time setup of the finance app on an Ubuntu server that also runs
# other things (run as root). Safe to re-run.
#
#   scp -r deploy root@SERVER:/root/ && ssh root@SERVER bash /root/deploy/setup-server.sh
#
# It only adds the app's own pieces: a "finance" system user, its
# directories, systemd units and the backup script. It installs no
# packages and doesn't touch the firewall, SSH or other services. The
# app listens on 127.0.0.1:8080 and is published by a Cloudflare Tunnel
# (docs/GO-LIVE.md), so no port is opened.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
port=8080

# Refuse if something else already uses the port.
if ss -tlnH "sport = :$port" | grep -q . && ! systemctl is-active --quiet finance; then
  echo "Port $port is already in use by another program:" >&2
  ss -tlnpH "sport = :$port" >&2
  echo "Pick another port (FINANCE_ADDR in finance.env) and edit this script." >&2
  exit 1
fi

# App user and directories.
id finance >/dev/null 2>&1 || useradd --system --home /var/lib/finance --shell /usr/sbin/nologin finance
install -d -o finance -g finance -m 0750 /var/lib/finance
install -d -o root -g finance -m 0750 /etc/finance
install -d -m 0755 /opt/finance
if [ ! -f /etc/finance/finance.env ]; then
  install -m 0640 -o root -g finance "$here/finance.env.example" /etc/finance/finance.env
  echo ">>> Fill in /etc/finance/finance.env (readable by root and the finance group only)."
fi
install -m 0755 "$here/backup.sh" /usr/local/sbin/finance-backup

install -m 0644 "$here/finance.service" /etc/systemd/system/finance.service
cat > /etc/systemd/system/finance-backup.service <<'EOF'
[Unit]
Description=Encrypted nightly backup of the finance database
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/finance-backup
EOF
cat > /etc/systemd/system/finance-backup.timer <<'EOF'
[Unit]
Description=Nightly finance backup
[Timer]
OnCalendar=*-*-* 03:30:00
Persistent=true
RandomizedDelaySec=15m
[Install]
WantedBy=timers.target
EOF
systemctl daemon-reload
systemctl enable finance.service
# The backup timer is enabled once backups are configured (GO-LIVE.md step 4):
#   apt-get install -y --no-install-recommends age rclone
#   systemctl enable --now finance-backup.timer
echo "Setup done. Next: deploy the binary (deploy.ps1), fill finance.env, set up the tunnel."
