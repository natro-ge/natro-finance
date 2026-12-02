# The Finance phone app

The Android app in `android/` replaces MacroDroid (PLAN.md section 10.1). It sends bank SMS and bank-app notifications to the server, keeps them while the phone is offline, opens the dashboard with a fingerprint, and adds a home-screen widget and a "Log cash" tile.

## What it does

| Part | How |
|---|---|
| SMS | Bank senders only (TBC, BoG's 4444; editable). Personal SMS and one-time codes never leave the phone |
| Notifications | The Bank of Georgia app and Google Wallet (editable) |
| Outbox | Every capture is saved on the phone first and retried until the server answers |
| Catch-up | After a restart, an update, or hourly, the app checks the SMS inbox for bank SMS it missed (up to 3 days back) |
| Dashboard | Every page of the dashboard as native screens (PLAN.md section 10.2), unlocked with a fingerprint. It locks again 2 minutes after you leave the app. Nothing financial is stored on the phone |
| Import | Share a bank statement (.xlsx) to Finance from the browser or Files, or pick one in More → Import |
| Widget | This month's spending, the 3 fullest budgets, when the last payment was captured |
| Log cash | Quick Settings tile and app shortcut (long-press the icon). Works offline |
| Capture settings | From the dashboard's More, the lock screen, or the app shortcut |

## Security

- Pairing makes two keys in the phone's hardware keystore. The private halves never leave it.
  - The **upload key** signs every request with a timestamp and a one-time nonce, so a copied request can't be sent again.
  - The **login key** only works right after a fingerprint. It signs a one-time challenge, and the server opens a 12-hour dashboard session for the app. No password or 6-digit code is typed in the app; browsers still use them.
- **Lost phone:** dashboard → Devices → Remove. Both keys stop working at once, and a dashboard the app has open logs out.
- **Fingerprints changed** (one added or removed): Android retires the login key. Pair the phone again from a browser, then remove the old entry on the Devices page.
- The app talks HTTPS only (release builds refuse plain HTTP).

## Build

Needs JDK 17+ and the Android SDK (`android/local.properties` points at it).

```bash
cd android
./gradlew assembleRelease
```

The APK is `android/app/build/outputs/apk/release/app-release.apk`.

**Signing key.** Release builds are signed with `android/keystore/finance-release.jks`, whose passwords are in `android/keystore.properties`. Neither is in git. Keep a copy next to `finance-backup.key`: an update must be signed with the same key, or Android makes you uninstall first (which deletes the app's keys, so you'd pair again).

## Install on the phone (Nothing Phone 2)

1. Settings → About phone → tap **Build number** 7 times, then Settings → System → Developer options → **USB debugging** on.
2. Connect the phone by USB and accept the "Allow USB debugging" prompt.
3. Install:
   ```bash
   adb install -r android/app/build/outputs/apk/release/app-release.apk
   ```
   Play Protect may warn about an unknown app that reads SMS. That's expected for a self-built app.
4. Open **Finance**, then on the dashboard (in a browser) open **Devices → Pair a phone** and scan the code with the app.
5. The app lists what it needs. Allow each:
   - **Bank SMS** (SMS permission).
   - **Bank app notifications** (notification access for "Finance: bank notifications"). If Android says it's a restricted setting: App info → ⋮ → **Allow restricted settings**, then try again.
   - **Not stopped to save battery**. On Nothing OS also check Settings → Apps → Finance → Battery → **Unrestricted**.
   - **Problem alerts** (optional): a notification if capturing stops working.
6. **Test capture** on the settings screen should show "Server OK" within seconds.

Updating later is the same `adb install -r` with a newer APK; pairing and settings stay.

## Updates over the network (from 1.4)

1. Raise `versionCode` (and `versionName`) in `android/app/build.gradle.kts`.
2. `.\deploy\deploy-app.ps1 -Server root@SERVER`: builds the release and puts
   `finance.apk` and `output-metadata.json` in `/var/lib/finance/app/`.
3. On the phone, Settings → App version → Update (or tap the daily "Finance x.y is
   available" notification). The first time, Android asks to allow Finance to
   install apps and to confirm. After that, updates may install without asking.

Only paired phones can download it (`POST /api/app/update` and `/api/app/update/apk`
are signed like uploads). Android refuses an APK not signed with the release key.
The debug app never updates itself.

## Running next to MacroDroid

Keep MacroDroid's macros for two weeks. Each message is booked once: whichever copy reaches the server second is kept aside (`raw_events.duplicate_of`). The Health page then shows **Phone app and MacroDroid**: messages both sent, the app only, MacroDroid only. When "MacroDroid only" stays at 0 for two weeks:

1. Delete the two macros (or MacroDroid).
2. Remove `FINANCE_INGEST_TOKEN` from `/etc/finance/finance.env` and restart the service. `/ingest` then only takes paired phones.

## Trouble

| Symptom | Fix |
|---|---|
| "The server didn't accept this phone's signature" | The phone's clock is more than 5 minutes off (Settings → System → Date & time → automatic), or the phone was paired with another server |
| "This phone was removed on the dashboard" | Pair again (Devices → Pair a phone) |
| Uploads wait for hours | Battery restrictions: see step 5 |
| A notification wasn't sent | Notification access was turned off (the app warns once a day if problem alerts are allowed) |

## Testing without the phone

The emulator gets SMS from the host, so capture can be tested end to end against a local demo server:

```bash
finance demo -db %TEMP%\e2e.db
finance serve -db %TEMP%\e2e.db -fx=false
adb reverse tcp:8080 tcp:8080
adb install -r android/app/build/outputs/apk/debug/app-debug.apk
adb emu sms send 4444 "Payment: GEL 1.00"
```

Debug builds (`ge.tuxa.finance.debug`) may use `http://localhost:8080`; release builds may not. Release builds are optimized with R8; `./gradlew assembleDebug -PminifyDebug` checks the optimized code on the emulator. The dashboard's token works over plain http too, so the whole dashboard can be tried against a local demo server.

The emulator `finance` has a screen lock (for the fingerprint), and after a cold boot Android starts no app until it's unlocked. Without its PIN, try builds on the phone instead.

The dashboard's screens read `/api/v1` (internal/web/api.go, apiweb.go). Its icons are generated from internal/web/icons.go: after changing an icon, run `go generate ./internal/web`.
