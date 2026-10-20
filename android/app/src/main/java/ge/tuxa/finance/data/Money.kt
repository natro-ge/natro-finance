package ge.tuxa.finance.data

/** Amounts as the dashboard writes them (internal/money): "1,234.50 ₾". */
object Money {
    fun format(minor: Long, currency: String = "GEL"): String {
        val sign = if (minor < 0) "−" else ""
        val m = kotlin.math.abs(minor)
        val whole = (m / 100).toString().reversed().chunked(3).joinToString(",").reversed()
        return "%s%s.%02d %s".format(sign, whole, m % 100, symbol(currency))
    }

    /** Whole units only, for the widget's small labels: "1,235 ₾". */
    fun formatShort(minor: Long, currency: String = "GEL"): String {
        val m = kotlin.math.abs(minor)
        val whole = ((m + 50) / 100).toString().reversed().chunked(3).joinToString(",").reversed()
        return (if (minor < 0) "−" else "") + whole + " " + symbol(currency)
    }

    fun symbol(currency: String): String = when (currency.uppercase()) {
        "GEL" -> "₾"
        "USD" -> "$"
        "EUR" -> "€"
        "GBP" -> "£"
        else -> currency
    }

    /** Reads "15", "15.5", "15,50" or "1 234.50" into minor units; null if it isn't an amount. */
    fun parse(text: String): Long? {
        val s = text.trim().replace(" ", "").replace(" ", "")
        if (s.isEmpty()) return null
        val norm = if (s.count { it == ',' } == 1 && !s.contains('.')) s.replace(',', '.') else s.replace(",", "")
        val m = Regex("""^(\d+)(?:\.(\d{1,2}))?$""").matchEntire(norm) ?: return null
        val whole = m.groupValues[1].toLongOrNull() ?: return null
        val frac = m.groupValues[2].padEnd(2, '0').ifEmpty { "00" }.toLong()
        return whole * 100 + frac
    }
}
