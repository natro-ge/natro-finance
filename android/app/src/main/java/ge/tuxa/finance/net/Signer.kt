package ge.tuxa.finance.net

import ge.tuxa.finance.capture.Filters
import java.security.SecureRandom
import java.util.Base64

/**
 * What the phone's keys sign. The server builds the same text
 * (internal/device/device.go: Canonical and LoginText); keep the two in step.
 */
object Signer {
    fun canonical(method: String, path: String, timestamp: String, nonce: String, body: ByteArray): String =
        listOf("FINANCE-V1", method.uppercase(), path, timestamp, nonce, Filters.sha256(body)).joinToString("\n")

    fun loginText(deviceId: Long, challenge: String): String = "FINANCE-LOGIN-V1\n$deviceId\n$challenge"

    private val random = SecureRandom()

    fun nonce(): String {
        val b = ByteArray(18)
        random.nextBytes(b)
        return Base64.getUrlEncoder().withoutPadding().encodeToString(b)
    }

    fun b64(bytes: ByteArray): String = Base64.getEncoder().encodeToString(bytes)
}
