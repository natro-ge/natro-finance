package ge.tuxa.finance.work

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.OutOfQuotaPolicy
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import ge.tuxa.finance.Notices
import ge.tuxa.finance.capture.InboxScanner
import ge.tuxa.finance.data.Outbox
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.net.Api
import ge.tuxa.finance.net.ApiException
import ge.tuxa.finance.widget.SummaryWidget
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.util.concurrent.TimeUnit

/** Background jobs: uploads, an hourly catch-up, and the widget's data. */
object Sync {
    private val online = Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()

    /** Sends the outbox as soon as there's a connection, retrying with backoff. */
    fun uploadNow(context: Context) {
        val req = OneTimeWorkRequestBuilder<UploadWorker>()
            .setConstraints(online)
            .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST)
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
            .build()
        // Appended, so a message that arrives during an upload gets its own run.
        WorkManager.getInstance(context).enqueueUniqueWork("upload", ExistingWorkPolicy.APPEND_OR_REPLACE, req)
    }

    fun schedulePeriodic(context: Context) {
        val req = PeriodicWorkRequestBuilder<PeriodicWorker>(1, TimeUnit.HOURS).setConstraints(online).build()
        WorkManager.getInstance(context).enqueueUniquePeriodicWork("periodic", ExistingPeriodicWorkPolicy.KEEP, req)
    }

    fun refreshSummary(context: Context) {
        val req = OneTimeWorkRequestBuilder<SummaryWorker>().setConstraints(online).build()
        WorkManager.getInstance(context).enqueueUniqueWork("summary", ExistingWorkPolicy.REPLACE, req)
    }

    fun cancelAll(context: Context) = WorkManager.getInstance(context).cancelAllWork()

    /** Uploads everything queued. Returns null when done, or the error that stopped it. */
    fun uploadQueued(context: Context): ApiException? {
        val prefs = Prefs(context)
        if (!prefs.paired || prefs.revoked) return null
        val outbox = Outbox.get(context)
        val api = Api(context)
        var sent = false
        repeat(50) {
            val batch = outbox.queued(100)
            if (batch.isEmpty()) {
                prefs.lastUploadError = ""
                if (sent) refreshSummary(context)
                return null
            }
            val (cash, messages) = batch.partition { it.kind == "cash" }
            try {
                if (messages.isNotEmpty()) {
                    val answers = api.upload(messages)
                    for (e in messages) {
                        when (val st = answers[e.clientId]) {
                            "stored" -> outbox.finish(e.id, Outbox.SENT)
                            "duplicate", "copy", "ignored", "test" -> outbox.finish(e.id, st)
                            else -> outbox.failed(listOf(e.id), "The server couldn't store it (${st ?: "no answer"}).")
                        }
                    }
                }
                for (c in cash) {
                    val r = api.cash(c.payload)
                    when (r.optString("status")) {
                        "stored", "duplicate" -> outbox.finish(c.id, Outbox.SENT, r.optString("message"))
                        else -> outbox.finish(c.id, Outbox.REFUSED, r.optString("message"))
                    }
                }
                sent = true
                prefs.lastUploadAt = System.currentTimeMillis()
            } catch (e: ApiException) {
                outbox.failed(batch.map { it.id }, e.message.orEmpty())
                prefs.lastUploadError = e.message.orEmpty()
                if (e.kind == ApiException.Kind.REVOKED) Notices.revoked(context)
                return e
            }
        }
        return null
    }
}

class UploadWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result = withContext(Dispatchers.IO) {
        when (Sync.uploadQueued(applicationContext)?.kind) {
            null -> Result.success()
            ApiException.Kind.REVOKED -> Result.failure()
            // Network, server or a refused signature (a wrong clock gets fixed): later.
            else -> Result.retry()
        }
    }
}

/** Hourly: catch up on missed SMS, retry uploads, refresh the widget, check permissions. */
class PeriodicWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result = withContext(Dispatchers.IO) {
        val ctx = applicationContext
        if (!Prefs(ctx).paired) return@withContext Result.success()
        InboxScanner.scan(ctx)
        Sync.uploadQueued(ctx)
        SummaryWorker.refresh(ctx)
        Outbox.get(ctx).prune(System.currentTimeMillis())
        Notices.checkCapture(ctx)
        Updater.checkInBackground(ctx)
        Result.success()
    }
}

class SummaryWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result = withContext(Dispatchers.IO) {
        if (refresh(applicationContext)) Result.success() else Result.retry()
    }

    companion object {
        /** Fetches the widget's data and redraws the widgets; false if it couldn't. */
        suspend fun refresh(context: Context): Boolean {
            val prefs = Prefs(context)
            if (!prefs.paired || prefs.revoked) return true
            return try {
                prefs.summaryJson = Api(context).summary().toString()
                prefs.summaryAt = System.currentTimeMillis()
                SummaryWidget.updateAll(context)
                true
            } catch (e: ApiException) {
                e.kind == ApiException.Kind.REVOKED
            }
        }
    }
}
