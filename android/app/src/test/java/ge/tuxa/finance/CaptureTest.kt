package ge.tuxa.finance

import ge.tuxa.finance.capture.Filters
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.net.Signer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CaptureTest {
    private val senders = listOf("TBC", "4444", "BOG", "Bank of Georgia")

    @Test
    fun senders() {
        assertTrue(Filters.senderMatches("TBC SMS", senders))
        assertTrue(Filters.senderMatches("tbc sms", senders))
        assertTrue(Filters.senderMatches("4444", senders))
        assertTrue(Filters.senderMatches("BANKOFGEORGIA", listOf("bankofgeorgia")))
        // A short code matches only itself: not a phone number that contains it.
        assertFalse(Filters.senderMatches("+995544441234", senders))
        assertFalse(Filters.senderMatches("+995555123456", senders))
        assertFalse(Filters.senderMatches("", senders))
        assertTrue(Filters.senderMatches("+995555123456", listOf("995555123456")))
    }

    @Test
    fun oneTimeCodes() {
        // Same cases as the server's IsOTPOrNoise (internal/parse).
        assertTrue(Filters.isOneTimeCode("Your code: 482913. Do not share it. Amount 25.00 GEL"))
        assertTrue(Filters.isOneTimeCode("ერთჯერადი კოდი: 1234"))
        assertTrue(Filters.isOneTimeCode("3D Secure password 556677 for 12.00 USD"))
        assertFalse(Filters.isOneTimeCode("გადახდა 12.50 GEL NIKORA ბარათი ••••5678"))
        assertFalse(Filters.isOneTimeCode("Payment: GEL 5.00, card ***1234, SPAR"))
        assertFalse(Filters.isOneTimeCode("Your code word is ready"))
    }

    @Test
    fun ids() {
        val a = Filters.smsId("TBC SMS", "12.00 GEL", 1_760_950_800_000)
        assertEquals(a, Filters.smsId("TBC SMS", "12.00 GEL", 1_760_950_800_000))
        assertNotEquals(a, Filters.smsId("TBC SMS", "12.00 GEL", 1_760_950_860_000))
        assertTrue(a.startsWith("sms:") && a.length == 36)
    }

    @Test
    fun canonicalMatchesTheServer() {
        // The same vector is in internal/device/device_test.go.
        val got = Signer.canonical("post", "/ingest/batch", "1760950800000", "0123456789abcdef", """{"events":[]}""".toByteArray())
        assertEquals(
            "FINANCE-V1\nPOST\n/ingest/batch\n1760950800000\n0123456789abcdef\n" +
                "24de1c4a19c43ad41b013f13dcd858c17b0daa7f33a53f19913e5b11366d1c2e", got
        )
        assertEquals("FINANCE-LOGIN-V1\n7\nabc", Signer.loginText(7, "abc"))
        val n = Signer.nonce()
        assertTrue(n.length in 16..64 && n.all { it.isLetterOrDigit() || it == '-' || it == '_' })
    }

    @Test
    fun money() {
        assertEquals("1,234.50 ₾", Money.format(123450))
        assertEquals("−0.05 $", Money.format(-5, "USD"))
        assertEquals("1,235 ₾", Money.formatShort(123450))
        assertEquals(1500L, Money.parse("15"))
        assertEquals(1550L, Money.parse("15.5"))
        assertEquals(1550L, Money.parse("15,50"))
        assertEquals(123450L, Money.parse("1,234.50"))
        assertNull(Money.parse("1.234"))
        assertNull(Money.parse("abc"))
        assertNull(Money.parse(""))
    }
}
