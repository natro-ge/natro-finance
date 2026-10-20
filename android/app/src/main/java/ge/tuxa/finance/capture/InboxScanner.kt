package ge.tuxa.finance.capture

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.provider.Telephony
import ge.tuxa.finance.data.Outbox
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.work.Sync

/**
 * Catch-up: bank SMS that arrived while the app couldn't receive them (killed,
 * updating, just installed) are still in the inbox. Notifications can't be
 * recovered this way.
 */
object InboxScanner {
    private const val HOUR = 3600_000L
    /** How far back a scan looks at most. */
    const val MAX_BACK = 3 * 24 * HOUR
    /** An inbox SMS this close to a captured one with the same text is that one. */
    private const val SAME_WINDOW = 10 * 60_000L

    fun canRead(context: Context) =
        context.checkSelfPermission(Manifest.permission.READ_SMS) == PackageManager.PERMISSION_GRANTED

    /** Queues bank SMS from the inbox that aren't in the outbox yet; returns how many. */
    fun scan(context: Context, maxBack: Long = MAX_BACK): Int {
        val prefs = Prefs(context)
        if (!prefs.paired || prefs.revoked || !prefs.captureSms || !canRead(context)) return 0
        val now = System.currentTimeMillis()
        val since = maxOf(prefs.lastInboxScan - HOUR, now - maxBack)
        val outbox = Outbox.get(context)
        var added = 0
        context.contentResolver.query(
            Telephony.Sms.Inbox.CONTENT_URI,
            arrayOf(Telephony.Sms.ADDRESS, Telephony.Sms.BODY, Telephony.Sms.DATE, Telephony.Sms.DATE_SENT),
            "${Telephony.Sms.DATE} > ?", arrayOf(since.toString()), "${Telephony.Sms.DATE} ASC"
        )?.use { c ->
            while (c.moveToNext()) {
                val sender = c.getString(0) ?: continue
                val body = c.getString(1) ?: continue
                val date = c.getLong(2)
                val sent = c.getLong(3).takeIf { it > 0 } ?: date
                if (!Filters.senderMatches(sender, prefs.senders)) continue
                if (outbox.hasSimilarSms(sender, body, date, SAME_WINDOW)) continue
                if (Recorder.sms(context, sender, body, sent, date, upload = false)) added++
            }
        }
        prefs.lastInboxScan = now
        if (added > 0) Sync.uploadNow(context)
        return added
    }
}
