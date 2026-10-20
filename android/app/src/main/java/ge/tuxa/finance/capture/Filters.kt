package ge.tuxa.finance.capture

import java.security.MessageDigest

/** What gets captured, decided on the phone: personal SMS and one-time codes never leave it. */
object Filters {
    /**
     * A sender matches an entry made of digits when it's that number (short
     * codes like 4444), and a word entry when its name contains it ("TBC" in
     * "TBC SMS"). Case doesn't matter.
     */
    fun senderMatches(sender: String, entries: List<String>): Boolean {
        val s = sender.trim().uppercase()
        if (s.isEmpty()) return false
        return entries.any { raw ->
            val e = raw.trim().uppercase()
            when {
                e.isEmpty() -> false
                e.all { it.isDigit() || it == '+' } -> s.trimStart('+') == e.trimStart('+')
                else -> s.contains(e)
            }
        }
    }

    fun appMatches(pkg: String, apps: List<String>): Boolean = apps.any { it.trim().equals(pkg, ignoreCase = true) }

    // The server's rule (internal/parse/message.go): a code word together
    // with a 4–8 digit number, Latin or Georgian.
    private val otpWord = Regex(
        """(?:\b(?:code|kodi|otp|password|paroli?|verification|3d ?secure)\b|კოდი|კოდს|პაროლი|ერთჯერადი|დადასტურების|დარწმუნდი)""",
        RegexOption.IGNORE_CASE
    )
    private val otpNumber = Regex("""(?:^|\D)\d{4,8}(?:\D|$)""")

    fun isOneTimeCode(body: String): Boolean = otpWord.containsMatchIn(body) && otpNumber.containsMatchIn(body)

    /**
     * The id an SMS is sent with. The receiver and the inbox catch-up both
     * know the sender, the text and the time the network stamped on it, so
     * they make the same id and the server keeps one copy.
     */
    fun smsId(sender: String, body: String, sentAt: Long): String = "sms:" + sha256("$sender|$body|$sentAt").take(32)

    fun notificationId(pkg: String, title: String, text: String, postedFor: Long): String =
        "ntf:" + sha256("$pkg|$title|$text|$postedFor").take(32)

    fun sha256(s: String): String = sha256(s.toByteArray(Charsets.UTF_8))

    fun sha256(b: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(b).joinToString("") { "%02x".format(it) }
}
