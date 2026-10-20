package ge.tuxa.finance.capture

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.provider.Telephony

/**
 * Incoming SMS. Android starts the app for this broadcast even when it isn't
 * running; only bank senders go further (see [Filters]).
 */
class SmsReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Telephony.Sms.Intents.SMS_RECEIVED_ACTION) return
        val parts = Telephony.Sms.Intents.getMessagesFromIntent(intent)?.filterNotNull().orEmpty()
        if (parts.isEmpty()) return
        val now = System.currentTimeMillis()
        // A long SMS arrives in parts from one sender; join them back up.
        val bySender = parts.groupBy { it.displayOriginatingAddress ?: it.originatingAddress ?: "" }
        val pending = goAsync()
        Recorder.background {
            try {
                for ((sender, msgs) in bySender) {
                    val body = msgs.joinToString("") { it.displayMessageBody ?: it.messageBody ?: "" }
                    Recorder.sms(context, sender, body, msgs.first().timestampMillis, now)
                }
            } finally {
                pending.finish()
            }
        }
    }
}
