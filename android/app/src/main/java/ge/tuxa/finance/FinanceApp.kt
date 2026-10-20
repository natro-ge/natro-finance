package ge.tuxa.finance

import android.app.Application
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.work.Sync

class FinanceApp : Application() {
    override fun onCreate() {
        super.onCreate()
        Notices.createChannel(this)
        if (Prefs(this).paired) Sync.schedulePeriodic(this)
    }
}
