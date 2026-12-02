package ge.tuxa.finance.work

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.provider.Settings
import android.util.Log
import androidx.core.content.edit
import ge.tuxa.finance.BuildConfig
import ge.tuxa.finance.net.Api
import ge.tuxa.finance.net.ApiException
import java.io.File
import java.security.MessageDigest

/**
 * Updates over the network: the server publishes the signed release APK
 * (deploy/deploy-app.ps1); the app downloads it with a signed request, checks
 * its SHA-256 and hands it to Android's package installer. Android refuses an
 * APK not signed with this app's key. The debug build never updates itself
 * (the release would install as a second app).
 */
object Updater {
    data class Release(val code: Long, val name: String, val size: Long, val sha256: String)

    val enabled: Boolean get() = !BuildConfig.DEBUG

    private const val PREFS = "updates"

    /** The newer release on the server, or null when this is the latest. */
    fun check(context: Context): Release? {
        if (!enabled) return null
        val j = Api(context).latestRelease()
        val r = Release(j.optLong("version_code"), j.optString("version_name"), j.optLong("size"), j.optString("sha256"))
        val p = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        p.edit { putLong("checked_at", System.currentTimeMillis()) }
        return r.takeIf { it.code > BuildConfig.VERSION_CODE && it.sha256.isNotEmpty() }
    }

    /** Once a day from the hourly job: a notification when there's a new version (once per version). */
    fun checkInBackground(context: Context) {
        if (!enabled) return
        val p = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        if (System.currentTimeMillis() - p.getLong("checked_at", 0) < 20 * 3600_000L) return
        val r = try { check(context) } catch (e: ApiException) { return } ?: return
        if (p.getLong("noticed", 0) == r.code) return
        p.edit { putLong("noticed", r.code) }
        ge.tuxa.finance.Notices.update(context, r.name)
    }

    /** Whether Android lets this app install packages; if not, [allowIntent] opens the switch. */
    fun canInstall(context: Context) = context.packageManager.canRequestPackageInstalls()

    fun allowIntent(context: Context) =
        Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}"))

    /**
     * Downloads [r], checks it and starts the install. Blocking: call off the
     * main thread. Android then shows its confirmation (the first time at least)
     * and restarts the app on the new version.
     */
    fun install(context: Context, r: Release, progress: (Float) -> Unit) {
        val file = File(context.cacheDir, "update.apk")
        try {
            Api(context).downloadApk(file) { n -> if (r.size > 0) progress(n.toFloat() / r.size) }
            if (sha256(file) != r.sha256.lowercase()) {
                throw ApiException(ApiException.Kind.SERVER, "The download was damaged. Try again.")
            }
            val installer = context.packageManager.packageInstaller
            val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
                setAppPackageName(context.packageName)
                setSize(file.length())
                // Without a prompt once this app is the one that installed itself.
                setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
            }
            val id = installer.createSession(params)
            installer.openSession(id).use { session ->
                session.openWrite("finance.apk", 0, file.length()).use { out ->
                    file.inputStream().use { it.copyTo(out) }
                    session.fsync(out)
                }
                val intent = Intent(context, UpdateReceiver::class.java)
                val pi = PendingIntent.getBroadcast(context, id, intent,
                    PendingIntent.FLAG_MUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
                session.commit(pi.intentSender)
            }
        } finally {
            file.delete()
        }
    }

    /** Why the last install failed ("" = it didn't), for the Settings screen. */
    fun lastError(context: Context): String =
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("error", "").orEmpty()

    fun setError(context: Context, msg: String) =
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit { putString("error", msg) }

    private fun sha256(f: File): String {
        val md = MessageDigest.getInstance("SHA-256")
        f.inputStream().use { input ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                md.update(buf, 0, n)
            }
        }
        return md.digest().joinToString("") { "%02x".format(it) }
    }
}

/** The package installer's answers: show its confirmation when it asks for one. */
class UpdateReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        when (val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                @Suppress("DEPRECATION")
                val confirm = intent.getParcelableExtra<Intent>(Intent.EXTRA_INTENT) ?: return
                context.startActivity(confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
            }
            PackageInstaller.STATUS_SUCCESS -> Updater.setError(context, "")
            PackageInstaller.STATUS_FAILURE_ABORTED -> Updater.setError(context, "The update was cancelled.")
            else -> {
                val msg = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty()
                Log.w("Updater", "install failed ($status): $msg")
                Updater.setError(context, "The update didn't install ($status). $msg".trim())
            }
        }
    }
}
