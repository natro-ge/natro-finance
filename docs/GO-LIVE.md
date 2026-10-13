# Going live (Phase 2): your steps

Everything server-side is built: login with 2FA, `/ingest`, the Telegram
bot, Health page, deploy scripts and backups. These steps need your
accounts, phone or card, so they're yours. Do them in this order; each
takes 5–15 minutes. Wherever a step says "tell Claude", I can take it from
there.

> Never paste tokens, keys or passwords into the chat. They go into the
> settings file on the server, and only you edit it.

## 1. Telegram bot (5 min)

1. In Telegram, open **@BotFather** and send `/newbot`. Pick a name (e.g.
   "Finance") and a username ending in `bot`. BotFather replies with a
   **token**. Keep it for step 5.
2. Open **@userinfobot** and send `/start`. It replies with your numeric
   **Id**. Keep it for step 5.
3. Open your new bot and press **Start**, so it's allowed to message you.

## 2. Server (10 min)

1. Create a **Hetzner Cloud** account (or any VPS provider) and a project.
2. Create an SSH key on your PC, if you don't have one:
   ```powershell
   ssh-keygen -t ed25519 -C "finance-vps"
   ```
   Press Enter at every question. The public key is in
   `C:\Users\<you>\.ssh\id_ed25519.pub`.
3. Create a server: the smallest **x86** plan (CX22 or similar), image
   **Ubuntu 24.04**, any EU location. Under SSH keys, paste the contents of
   `id_ed25519.pub`.
4. Note the server's **IPv4 address** and tell Claude. I'll run the setup
   script, which locks SSH to keys only and sets the firewall to admit
   HTTPS from Cloudflare alone:
   ```powershell
   scp -r deploy root@SERVER_IP:/root/
   ```
   ```powershell
   ssh root@SERVER_IP bash /root/deploy/setup-server.sh
   ```

## 3. Cloudflare (10 min, in the dashboard for tuxa.ge)

This is PLAN.md section 12.1:

1. **DNS → Add record:** type `A`, name `fin`, IPv4 = the server's IP,
   proxy status **Proxied** (orange cloud).
2. **SSL/TLS → Overview:** mode **Full (strict)**.
3. **SSL/TLS → Origin Server → Create certificate:** keep the defaults (RSA,
   `*.tuxa.ge` and `tuxa.ge`, 15 years). You get two text blocks. Save them
   on the server:
   ```powershell
   ssh root@SERVER_IP "cat > /etc/finance/origin.pem"
   ```
   (paste the **certificate**, press Enter, then Ctrl+D), and
   ```powershell
   ssh root@SERVER_IP "cat > /etc/finance/origin.key && chmod 640 /etc/finance/origin.key && chgrp finance /etc/finance/origin.*"
   ```
   (paste the **private key**, Enter, Ctrl+D).
4. **SSL/TLS → Edge Certificates:** turn on **Always Use HTTPS**, and set
   **Minimum TLS Version** to 1.2.
5. **Security → Bots:** make sure **Bot Fight Mode is off**. Otherwise it
   blocks MacroDroid.
6. **Security → WAF → Custom rules → Create rule:** name "ingest POST only".
   Expression: `(http.request.uri.path contains "/ingest" and http.request.method ne "POST")`.
   Action: **Block**.
7. **Security → WAF → Rate limiting rules:** path equals `/login`, 10
   requests per 10 seconds per IP, action **Block**.

## 4. Backups (10 min, optional but recommended)

1. Create a **Cloudflare R2** bucket named `finance-backups` (R2 → Create
   bucket). Then go to R2 → Manage API tokens → create a token with
   *Object Read & Write* on that bucket.
2. On your **PC**, install `age` (`winget install FiloSottile.age`) and make
   a key pair:
   ```powershell
   age-keygen -o finance-backup.key
   ```
   It prints the public key (`age1…`). **Store `finance-backup.key` in your
   password manager or offline, not on the server.** It's the only way to
   open the backups.
3. Tell Claude the public key (it isn't secret). I'll configure rclone on
   the server; you'll type the R2 token there yourself.

## 5. Settings file (5 min)

On the server:
```powershell
ssh root@SERVER_IP nano /etc/finance/finance.env
```
Fill in:
- `TELEGRAM_BOT_TOKEN` and `TELEGRAM_USER_ID` from step 1;
- `FINANCE_INGEST_TOKEN`: run `.\finance.exe gen-token` on your PC and paste
  the result here. You'll also paste it into MacroDroid in step 8.
- `BACKUP_AGE_RECIPIENT` (the `age1…` key) and `BACKUP_REMOTE`, if you did step 4.

Save with Ctrl+O, Enter, Ctrl+X.

## 6. Deploy (2 min)

On your PC, in the project folder:
```powershell
.\deploy\deploy.ps1 -Server root@SERVER_IP
```
It runs the tests, builds the Linux binary, uploads it and restarts the
service. To copy your current data to the server (one time, right after
the first deploy):
```powershell
.\finance.exe backup -out private\finance-upload.db
```
```powershell
ssh root@SERVER_IP "systemctl stop finance && rm -f /var/lib/finance/finance.db*"
```
```powershell
scp private\finance-upload.db root@SERVER_IP:/var/lib/finance/finance.db
```
```powershell
ssh root@SERVER_IP "chown finance:finance /var/lib/finance/finance.db && systemctl start finance"
```
Then delete `private\finance-upload.db`.

## 7. Log in for the first time (3 min)

```powershell
ssh root@SERVER_IP "journalctl -u finance -n 20 --no-pager"
```
Find the line with `/setup?token=…` and open that link in your browser.
Scan the QR code with an authenticator app (Google Authenticator, Microsoft
Authenticator, Aegis…), choose a password, and **write down the 10
recovery codes**. Then, on your phone, open `https://fin.tuxa.ge` in
Chrome → ⋮ → **Add to Home screen**.

## 8. MacroDroid on the phone (15 min)

Install **MacroDroid** from Google Play. In Android settings, exclude
MacroDroid from battery optimization (Settings → Apps → MacroDroid →
Battery → **Unrestricted**).

**Macro 1: bank SMS**
1. Add macro → **Trigger:** *SMS Received* → incoming from the **TBC** and
   **Bank of Georgia** senders. Pick them from your conversations, or use
   "contains" on the sender name.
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
2. Action: the same HTTP Request, with body:
   ```json
   {"type":"notification","package":"APP_PACKAGE","title":"TITLE","text":"TEXT","received_at":"TIME"}
   ```
   using the magic text for the app's package name, the notification title
   and the notification text.

If MacroDroid offers a **form / URL-encoded** body instead of JSON, that
works too, with the same field names.

## 9. Test (2 min)

1. Send yourself a test: make a small card payment, or run *Test actions*
   on the macro.
2. Open **https://fin.tuxa.ge/health**. The source's "Last message" should
   show the time. Until the SMS parsers exist (they're built from your SMS
   export), messages sit under "Waiting for a parser". Nothing is lost:
   they're parsed as soon as the parsers ship.
3. The bot should answer `/today` in Telegram.

Done. From here on, every card payment is captured as it happens, and the
statement import confirms and completes them.
