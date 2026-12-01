package ge.tuxa.finance.data

import android.content.Context
import androidx.core.content.edit

/** The app's settings: the server it's paired with and what it captures. */
class Prefs(context: Context) {
    private val p = context.applicationContext.getSharedPreferences("finance", Context.MODE_PRIVATE)

    var server: String
        get() = p.getString("server", "") ?: ""
        set(v) = p.edit { putString("server", v.trim().trimEnd('/')) }

    var deviceId: Long
        get() = p.getLong("device_id", 0)
        set(v) = p.edit { putLong("device_id", v) }

    var deviceName: String
        get() = p.getString("device_name", "") ?: ""
        set(v) = p.edit { putString("device_name", v) }

    val paired: Boolean get() = deviceId > 0 && server.isNotEmpty()

    /** The dashboard removed this phone: stop sending until it's paired again. */
    var revoked: Boolean
        get() = p.getBoolean("revoked", false)
        set(v) = p.edit { putBoolean("revoked", v) }

    /** The checklist after pairing was seen once; later the app opens the dashboard. */
    var setupDone: Boolean
        get() = p.getBoolean("setup_done", false)
        set(v) = p.edit { putBoolean("setup_done", v) }

    var captureSms: Boolean
        get() = p.getBoolean("capture_sms", true)
        set(v) = p.edit { putBoolean("capture_sms", v) }

    var captureNotifications: Boolean
        get() = p.getBoolean("capture_notifications", true)
        set(v) = p.edit { putBoolean("capture_notifications", v) }

    /** SMS senders to capture. Digits match the whole number, words match part of the name. */
    var senders: List<String>
        get() = list("senders", DEFAULT_SENDERS)
        set(v) = putList("senders", v)

    /** Apps whose notifications are captured (package names). */
    var apps: List<String>
        get() {
            // TBC's app joined the defaults in 1.1: a list saved before then gets it once.
            if (!p.getBoolean("apps_has_tbc", false)) {
                if (p.contains("apps")) putList("apps", list("apps", DEFAULT_APPS) + TBC_APP)
                p.edit { putBoolean("apps_has_tbc", true) }
            }
            return list("apps", DEFAULT_APPS)
        }
        set(v) = putList("apps", v)

    /** When the SMS inbox was last checked for messages the receiver missed. */
    var lastInboxScan: Long
        get() = p.getLong("last_inbox_scan", 0)
        set(v) = p.edit { putLong("last_inbox_scan", v) }

    var lastUploadAt: Long
        get() = p.getLong("last_upload_at", 0)
        set(v) = p.edit { putLong("last_upload_at", v) }

    /** "" after a successful upload, else what went wrong. */
    var lastUploadError: String
        get() = p.getString("last_upload_error", "") ?: ""
        set(v) = p.edit { putString("last_upload_error", v) }

    /** The widget's data (/api/app/summary), as JSON. */
    var summaryJson: String
        get() = p.getString("summary_json", "") ?: ""
        set(v) = p.edit { putString("summary_json", v) }

    var summaryAt: Long
        get() = p.getLong("summary_at", 0)
        set(v) = p.edit { putLong("summary_at", v) }

    /** Day (epoch day) a capture problem was last shown, so it's shown once a day. */
    var problemNoticeDay: Long
        get() = p.getLong("problem_notice_day", 0)
        set(v) = p.edit { putLong("problem_notice_day", v) }

    fun clearPairing() = p.edit {
        remove("server"); remove("device_id"); remove("device_name"); remove("revoked")
        remove("setup_done"); remove("summary_json"); remove("summary_at")
        remove("last_upload_at"); remove("last_upload_error")
    }

    private fun list(key: String, default: List<String>): List<String> {
        val s = p.getString(key, null) ?: return default
        return s.split('\n').filter { it.isNotBlank() }
    }

    private fun putList(key: String, v: List<String>) =
        p.edit { putString(key, v.map { it.trim() }.filter { it.isNotEmpty() }.distinct().joinToString("\n")) }

    companion object {
        /** TBC texts as "TBC SMS", Bank of Georgia from the short code 4444. */
        val DEFAULT_SENDERS = listOf("TBC", "4444", "BOG", "Bank of Georgia")
        const val BOG_APP = "ge.bog.mobilebank"
        const val TBC_APP = "com.icomvision.bsc.tbc"
        const val GOOGLE_WALLET = "com.google.android.apps.walletnfcrel"
        val DEFAULT_APPS = listOf(BOG_APP, TBC_APP, GOOGLE_WALLET)
    }
}
