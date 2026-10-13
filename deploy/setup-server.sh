#!/usr/bin/env bash
# One-time setup of a fresh Ubuntu 24.04 VPS (run as root, after the first
# SSH login with your key). Safe to re-run.
#
#   scp -r deploy root@SERVER:/root/ && ssh root@SERVER bash /root/deploy/setup-server.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)

if ! grep -qE '^(ssh-ed25519|ssh-rsa|ecdsa-)' /root/.ssh/authorized_keys 2>/dev/null; then
  echo "No SSH key in /root/.ssh/authorized_keys: add yours first, or you'd be locked out." >&2
  exit 1
fi

export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get upgrade -yq
apt-get install -yq ufw age rclone unattended-upgrades sqlite3 curl
dpkg-reconfigure -f noninteractive unattended-upgrades

# SSH: keys only.
cat > /etc/ssh/sshd_config.d/10-finance.conf <<'EOF'
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
EOF
systemctl reload ssh

# Firewall: everything closed except SSH, and 443 from Cloudflare only.
ufw default deny incoming
ufw default allow outgoing
ufw allow OpenSSH
ufw --force enable
install -m 0755 "$here/cloudflare-ufw.sh" /usr/local/sbin/cloudflare-ufw
/usr/local/sbin/cloudflare-ufw

# App user and directories.
id finance >/dev/null 2>&1 || useradd --system --home /var/lib/finance --shell /usr/sbin/nologin finance
install -d -o finance -g finance -m 0750 /var/lib/finance
install -d -o root -g finance -m 0750 /etc/finance
install -d -m 0755 /opt/finance
if [ ! -f /etc/finance/finance.env ]; then
  install -m 0640 -o root -g finance "$here/finance.env.example" /etc/finance/finance.env
  echo ">>> Fill in /etc/finance/finance.env (chmod 640, readable by the finance group only)."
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
cat > /etc/systemd/system/cloudflare-ufw.service <<'EOF'
[Unit]
Description=Refresh Cloudflare IP ranges in the firewall
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/cloudflare-ufw
EOF
cat > /etc/systemd/system/cloudflare-ufw.timer <<'EOF'
[Unit]
Description=Monthly Cloudflare IP refresh
[Timer]
OnCalendar=monthly
Persistent=true
[Install]
WantedBy=timers.target
EOF
systemctl daemon-reload
systemctl enable finance.service finance-backup.timer cloudflare-ufw.timer
systemctl start cloudflare-ufw.timer finance-backup.timer
echo "Setup done. Next: put origin.pem/origin.key in /etc/finance, fill finance.env, then deploy the binary (deploy.ps1)."
