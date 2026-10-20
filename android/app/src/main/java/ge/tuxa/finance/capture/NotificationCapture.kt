package ge.tuxa.finance.capture

import android.app.Notification
import android.content.ComponentName
import android.content.Context
import android.service.notification.NotificationListenerService
import android.service.notification.StatusBarNotification
import androidx.core.app.NotificationManagerCompat

/** Notifications from the bank's app and Google Wallet (the apps chosen in settings). */
class NotificationCapture : NotificationListenerService() {

    override fun onNotificationPosted(sbn: StatusBarNotification) {
        val n = sbn.notification ?: return
        if (n.flags and Notification.FLAG_GROUP_SUMMARY != 0) return
        val ex = n.extras
        val title = ex.getCharSequence(Notification.EXTRA_TITLE)?.toString().orEmpty().trim()
        // The expanded text when there is one: the collapsed one can be cut short.
        val text = (ex.getCharSequence(Notification.EXTRA_BIG_TEXT)?.toString()?.takeIf { it.isNotBlank() }
            ?: ex.getCharSequence(Notification.EXTRA_TEXT)?.toString()?.takeIf { it.isNotBlank() }
            ?: ex.getCharSequenceArray(Notification.EXTRA_TEXT_LINES)?.joinToString("\n")
            ?: "").trim()
        if (title.isEmpty() && text.isEmpty()) return
        // An app that updates a notification posts it again: "when" stays the
        // same, so the update gets the same id and isn't sent twice.
        val postedFor = if (n.`when` > 0) n.`when` else sbn.postTime
        val pkg = sbn.packageName
        val app = applicationContext
        Recorder.background { Recorder.notification(app, pkg, title, text, postedFor, sbn.postTime) }
    }

    companion object {
        fun enabled(context: Context): Boolean =
            NotificationManagerCompat.getEnabledListenerPackages(context).contains(context.packageName)

        fun component(context: Context) = ComponentName(context, NotificationCapture::class.java)
    }
}
