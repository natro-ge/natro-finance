# Going live (Phase 2): your steps

Everything server-side is built: login with 2FA, `/ingest`, the Telegram
bot, the SMS parsers, the Health page, deploy scripts and backups. These
steps need your accounts or phone, so they're yours. Do them in this
order; each takes 5–15 minutes. Wherever a step says "tell Claude", I can
take it from there.

> Never paste tokens, keys or passwords into the chat. They go into the
> settings file on the server, and only you edit it.

All commands below are for **PowerShell on your PC**. `natro-vps` is the
server's Tailscale name, so Tailscale must be on. The first time you SSH to
it by name, answer `yes` to the host-key question.

## 1. Telegram bot ✅

Done: you have the bot's **token** from @BotFather. You also need your
numeric **Id**: open **@userinfobot** in Telegram and send `/start`. Open
your bot and press **Start**, so it's allowed to message you. Keep both for
step 4.

## 2. Server ✅ (set up 14 Oct 2026)

The app runs on `natro-vps` next to your other services, without touching
them:
- It has its own `finance` system user, `/opt/finance` (program),
  `/var/lib/finance` (database), `/etc/finance/finance.env` (settings), and
  a `finance` systemd service.
- It listens on **127.0.0.1:8080 only**. Cloudflare reaches it through a
  tunnel (step 3), so no port is opened and the firewall stays as it is.
- No packages were installed, and SSH and the firewall weren't changed.
  Ports and running services were compared before and after: identical.

Deploy (or update) the program:
```powershell
.\deploy\deploy.ps1 -Server root@natro-vps
```
It runs the tests, builds the Linux binary, uploads it and restarts the
service. The previous version stays as `/opt/finance/finance.prev`.

## 3. Cloudflare Tunnel (10 min)

1. In the Cloudflare dashboard, open **Zero Trust** (Cloudflare One) →
   **Networks → Connectors → Cloudflare Tunnels** (older dashboards:
   Networks → Tunnels) → **Create a tunnel** → **Cloudflared**. Name it
   `finance` and save.
2. Under *Choose an environment* pick **Debian**, **64-bit**. Copy the
   install command it shows. It contains the tunnel's token, so don't paste
   it anywhere but the server.
3. Open a session on the server and paste the command there:
   ```powershell
   ssh root@natro-vps
   ```
   When it finishes, type `exit`. In the dashboard the connector shows as
   **Healthy**. Select **Next** (or the tunnel's **Routes** tab).
4. Add a route → **Published application**: subdomain `fin`, domain
   `tuxa.ge`, path empty, **Service URL** `http://127.0.0.1:8080`. Save.
   Cloudflare creates the DNS record itself (if an old `fin` record
   exists, delete it first).
5. Back in the normal dashboard for **tuxa.ge**:
   - **SSL/TLS → Edge Certificates:** turn on **Always Use HTTPS**, and set
     **Minimum TLS Version** to 1.2.
   - **Security → Bots:** make sure **Bot Fight Mode is off**. Otherwise it
     blocks MacroDroid.
   - **Security → WAF → Custom rules → Create rule:** name "ingest POST
     only". Expression:
     `(http.request.uri.path contains "/ingest" and http.request.method ne "POST")`.
     Action: **Block**.
   - **Security → WAF → Rate limiting rules:** path equals `/login`, 10
     requests per 10 seconds per IP, action **Block**.

## 4. Settings file (5 min)

Make the phone-capture token first. It's printed once, so copy it now
(you'll paste it into the settings file and into MacroDroid in step 7):
```powershell
ssh root@natro-vps /opt/finance/finance gen-token
```
Then edit the settings file:
```powershell
ssh -t root@natro-vps nano /etc/finance/finance.env
```
Fill in `TELEGRAM_BOT_TOKEN`, `TELEGRAM_USER_ID` and
`FINANCE_INGEST_TOKEN`. Save with Ctrl+O, Enter, Ctrl+X. Then restart:
```powershell
ssh root@natro-vps "systemctl restart finance && journalctl -u finance -n 15 --no-pager"
```
The log should say `telegram bot on` and `phone capture on`.

## 5. Your data (2 min, tell Claude)

The server starts with an empty database. Tell Claude to copy your current
one (transactions, rules, categories). It's sent over Tailscale, which is
encrypted end to end.

## 6. Log in for the first time (3 min)

```powershell
ssh root@natro-vps "journalctl -u finance -n 30 --no-pager | grep setup"
```
Open the `https://fin.tuxa.ge/setup?token=…` link in your browser. Scan the
QR code with an authenticator app (Google Authenticator, Microsoft
Authenticator, Aegis…), choose a password, and **write down the 10
recovery codes**. Then, on your phone, open `https://fin.tuxa.ge` in
Chrome → ⋮ → **Add to Home screen**.

## 7. MacroDroid on the phone (15 min)

Install **MacroDroid** from Google Play. In Android settings, exclude
MacroDroid from battery optimization (Settings → Apps → MacroDroid →
Battery → **Unrestricted**).

**Macro 1: bank SMS**
1. Add macro → **Trigger:** *SMS Received* → incoming from the senders
   **TBC SMS** and **4444** (Bank of Georgia). Pick them from your
   conversations.
2. **Action:** *HTTP Request*:
   - Method **POST**, URL `https://fin.tuxa.ge/ingest`
   - Header: `X-Token` = your `FINANCE_INGEST_TOKEN`
   - Body type **JSON** (application/json), body:
     ```json
     {"type":"sms","sender":"SENDER","body":"MESSAGE","received_at":"TIME"}
     ```
     Replace `SENDER`, `MESSAGE` and `TIME` with MacroDroid's magic text
     for the SMS sender, the SMS message text and the current date/time:
     tap the **magic text** button (≡) and pick them from the list. Keep
     the quotes around them.
3. Save the macro as "Bank SMS".

**Macro 2: BoG app and Google Wallet notifications**
1. Trigger: *Notification Received* → apps **Bank of Georgia** and **Google
   Wallet**.
2. Action: the same HTTP Request as Macro 1 (method **POST**, the same URL,
   the same `X-Token` header, body type **JSON**). Only the body differs:
   ```json
   {"type":"notification","package":"APP_PACKAGE","title":"TITLE","text":"TEXT","received_at":"TIME"}
   ```
   using the magic text for the app's package name, the notification title
   and the notification text.

Message text can contain quotes and line breaks (BoG writes company names
as შპს "…"). The server accepts them as MacroDroid pastes them. If
MacroDroid offers a **form / URL-encoded** body instead of JSON, that works
too, with the same field names.

## 8. Test (2 min)

1. Make a small card payment, or run *Test actions* on the macro.
2. The bot should message you within seconds.
3. Open **https://fin.tuxa.ge/health**. The source's "Last message" shows
   the time. BoG app and Google Wallet notifications sit under "Waiting for
   a parser" until those parsers are built from the first real ones.
   Nothing is lost: they're parsed as soon as the parsers ship.
4. The bot should answer `/today`.

## 9. Backups (15 min)

Every night at 03:30 the server takes a consistent copy of the database,
encrypts it with a key only you hold, and uploads it to Cloudflare R2. It
keeps 30 days (about 6 MB each, well inside R2's free 10 GB).

**A. Cloudflare (you, 5 min).** R2 → Create bucket → name `finance-backups`.
Then R2 → Manage API tokens → Create API token → permissions *Object Read &
Write*, limited to that bucket. Keep the page open: you need the **Access Key
ID**, the **Secret Access Key** and your **Account ID** (shown on the R2
overview page).

**B. The encryption key (you, on your PC, 2 min).**
```powershell
winget install FiloSottile.age
```
```powershell
age-keygen -o finance-backup.key
```
It prints a public key starting with `age1…`. Put `finance-backup.key` in
your password manager or somewhere offline, **never on the server**: it's the
only way to open the backups. Send Claude the `age1…` line (it isn't secret).

**C. Server (Claude).** Installs `age` and `rclone`, and sets
`BACKUP_AGE_RECIPIENT=age1…` and `BACKUP_REMOTE=r2:finance-backups` in
`/etc/finance/finance.env`.

**D. The R2 login on the server (you, 2 min).** Log in with
`ssh root@natro-vps`, then run this with your values. The space before it
keeps the secret out of the shell history:
```bash
 rclone config create r2 s3 provider Cloudflare access_key_id KEY_ID secret_access_key SECRET endpoint https://ACCOUNT_ID.r2.cloudflarestorage.com no_check_bucket true
```
```bash
rclone ls r2:finance-backups && echo R2 OK
```

**E. First backup and the nightly timer (Claude).** Runs
`/usr/local/sbin/finance-backup` once, checks the file arrived in R2, then
`systemctl enable --now finance-backup.timer`.

**F. Restore test (you, on your PC, 3 min).** Download the newest
`finance-….db.age` from the bucket (R2 → finance-backups → the file →
Download), then:
```powershell
age -d -i finance-backup.key -o restored.db finance-2026-….db.age
```
```powershell
.\finance.exe stats -db restored.db
```
It should print the categorization numbers. Then delete `restored.db`. Do
this once a phase (PLAN.md section 12).

## 10. SSH: keys only (2 min, optional, recommended)

The server still accepts SSH passwords. In the last 30 days every login,
for `root` and `natro`, used a key, so turning passwords off locks no one
out. The provider's web console keeps working. Run:
```powershell
ssh root@natro-vps "printf 'PasswordAuthentication no\nKbdInteractiveAuthentication no\n' > /etc/ssh/sshd_config.d/10-keys-only.conf && sshd -t && systemctl reload ssh && sshd -T | grep -E '^(passwordauthentication|permitrootlogin)'"
```
It should print `passwordauthentication no`. Undo: delete that file and
run `systemctl reload ssh`.

> No firewall is needed for the finance app. If you ever turn on `ufw`,
> first allow SSH (22), port 8765 (the EarthMC monitor is used from
> outside), `in on tailscale0` and `41641/udp`, or those break.

Done. From here on, every card payment is captured as it happens, and the
statement import confirms and completes them.
