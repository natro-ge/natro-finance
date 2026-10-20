package ge.tuxa.finance.capture

import android.content.Context
import ge.tuxa.finance.data.Event
import ge.tuxa.finance.data.Outbox
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.work.Sync
import java.util.concurrent.Executors

/** Applies the capture filters, writes to the outbox, and asks for an upload. */
object Recorder {
    private val io = Executors.newSingleThreadExecutor()

    /** Runs capture work off the main thread (receivers and the listener call in on it). */
    fun background(block: () -> Unit) = io.execute(block)

    /**
     * An SMS from the receiver or the inbox. [sentAt] is the time the network
     * stamped on it (part of its id), [receivedAt] when the phone got it.
     * Returns whether it was queued.
     */
    fun sms(context: Context, sender: String, body: String, sentAt: Long, receivedAt: Long, upload: Boolean = true): Boolean {
        val prefs = Prefs(context)
        if (!prefs.paired || prefs.revoked || !prefs.captureSms) return false
        if (!Filters.senderMatches(sender, prefs.senders) || body.isBlank() || Filters.isOneTimeCode(body)) return false
        val added = Outbox.get(context).add(
            Event(clientId = Filters.smsId(sender, body, sentAt), kind = "sms", sender = sender, text = body, receivedAt = receivedAt)
        )
        if (added && upload) Sync.uploadNow(context)
        return added
    }

    /** A notification from one of the chosen apps. */
    fun notification(context: Context, pkg: String, title: String, text: String, postedFor: Long, postedAt: Long): Boolean {
        val prefs = Prefs(context)
        if (!prefs.paired || prefs.revoked || !prefs.captureNotifications) return false
        if (!Filters.appMatches(pkg, prefs.apps) || Filters.isOneTimeCode("$title\n$text")) return false
        val added = Outbox.get(context).add(
            Event(
                clientId = Filters.notificationId(pkg, title, text, postedFor), kind = "notification",
                sender = pkg, title = title, text = text, receivedAt = postedAt
            )
        )
        if (added) Sync.uploadNow(context)
        return added
    }
}
