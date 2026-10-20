package ge.tuxa.finance.work

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import ge.tuxa.finance.capture.InboxScanner
import ge.tuxa.finance.capture.Recorder
import ge.tuxa.finance.data.Prefs

/** After a restart or an app update: catch up on SMS and keep the hourly job. */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        if (!Prefs(context).paired) return
        Sync.schedulePeriodic(context)
        val pending = goAsync()
        Recorder.background {
            try {
                InboxScanner.scan(context)
                Sync.uploadNow(context)
            } finally {
                pending.finish()
            }
        }
    }
}
