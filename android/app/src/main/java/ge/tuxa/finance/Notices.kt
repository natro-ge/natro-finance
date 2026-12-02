package ge.tuxa.finance

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import ge.tuxa.finance.capture.NotificationCapture
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.ui.MainActivity
import ge.tuxa.finance.ui.SettingsActivity
import java.time.LocalDate

/** The app's own notifications: when capturing stops working, and new versions. */
object Notices {
    private const val CHANNEL = "problems"
    private const val ID_REVOKED = 1
    private const val ID_CAPTURE = 2
    private const val ID_UPDATE = 3
    private const val UPDATES = "updates"

    fun createChannel(context: Context) {
        val ch = NotificationChannel(CHANNEL, "Capture problems", NotificationManager.IMPORTANCE_DEFAULT).apply {
            description = "When the app can't read bank messages or send them to the server"
        }
        val updates = NotificationChannel(UPDATES, "App updates", NotificationManager.IMPORTANCE_LOW).apply {
            description = "When a new version of the app is on your server"
        }
        context.getSystemService(NotificationManager::class.java).createNotificationChannels(listOf(ch, updates))
    }

    fun update(context: Context, version: String) = show(
        context, ID_UPDATE, "Finance $version is available",
        "Tap to install it from your server.",
        Intent(context, SettingsActivity::class.java), UPDATES
    )

    fun revoked(context: Context) = show(
        context, ID_REVOKED, "Phone removed from the dashboard",
        "Bank messages aren't sent any more. Pair the phone again on the Devices page.",
        Intent(context, MainActivity::class.java)
    )

    /** Once a day at most: missing SMS permission or notification access. */
    fun checkCapture(context: Context) {
        val prefs = Prefs(context)
        // Not while the checklist after pairing is still open, and only if it can be shown.
        if (!prefs.setupDone || !canNotify(context)) return
        val problem = when {
            prefs.captureSms && context.checkSelfPermission(Manifest.permission.RECEIVE_SMS) != PackageManager.PERMISSION_GRANTED ->
                "The app may not read SMS any more, so bank SMS aren't sent."
            prefs.captureNotifications && !NotificationCapture.enabled(context) ->
                "Notification access is off, so bank app notifications aren't sent."
            else -> return
        }
        val today = LocalDate.now().toEpochDay()
        if (prefs.problemNoticeDay == today) return
        prefs.problemNoticeDay = today
        show(context, ID_CAPTURE, "Finance isn't capturing everything", "$problem Tap to fix.",
            Intent(context, SettingsActivity::class.java))
    }

    private fun canNotify(context: Context) =
        context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    private fun show(context: Context, id: Int, title: String, text: String, open: Intent, channel: String = CHANNEL) {
        if (!canNotify(context)) return
        val pi = PendingIntent.getActivity(context, id, open.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val n = NotificationCompat.Builder(context, channel)
            .setSmallIcon(R.drawable.ic_stat)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setContentIntent(pi)
            .setAutoCancel(true)
            .build()
        NotificationManagerCompat.from(context).notify(id, n)
    }
}
