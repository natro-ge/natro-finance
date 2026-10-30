package ge.tuxa.finance.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.net.Tx
import java.time.LocalDate
import java.time.OffsetDateTime
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlin.math.abs
import kotlin.math.min

// Pieces the native dashboard's screens share, drawn like the web
// dashboard's (internal/web/static/app.css).

/** "#34b25e" as a colour; grey if it isn't one. */
fun hexColor(hex: String, fallback: Color = Color(0xFF6F737B)): Color = try {
    Color(android.graphics.Color.parseColor(hex))
} catch (e: IllegalArgumentException) {
    fallback
}

/** A category's icon on its coloured disc (.cat-ico). */
@Composable
fun CategoryBadge(icon: String, color: String, size: Dp = 38.dp) {
    Box(Modifier.size(size).clip(CircleShape).background(hexColor(color)), contentAlignment = Alignment.Center) {
        Icon(painterResource(Glyphs.category(icon)), null, Modifier.size(size * 0.53f), tint = Color.White)
    }
}

/** An interface glyph from the dashboard's set. */
@Composable
fun Glyph(res: Int, modifier: Modifier = Modifier, tint: Color = Color.White, size: Dp = 18.dp) {
    Icon(painterResource(res), null, modifier.size(size), tint = tint)
}

/** An amount as a transaction row shows it: income green, spending white. */
@Composable
fun Amount(minor: Long, currency: String, fontSize: TextUnit = 15.sp, missing: Boolean = false) {
    if (missing) {
        Text("amount?", color = Palette.text3, fontSize = fontSize)
        return
    }
    Text(Money.format(minor, currency), color = if (minor > 0) Palette.green else Color.White,
        fontSize = fontSize, fontWeight = FontWeight.SemiBold, maxLines = 1)
}

/** A change against before: red when spending grew, green when it shrank (.delta). */
@Composable
fun Delta(diff: Long, suffix: String, moreIsWorse: Boolean = true) {
    val worse = if (moreIsWorse) diff > 0 else diff < 0
    val color = when {
        diff == 0L -> Palette.text2
        worse -> Palette.red
        else -> Palette.green
    }
    val text = if (diff == 0L) "no change $suffix" else (if (diff > 0) "▲ " else "▼ ") + Money.format(abs(diff)) + " " + suffix
    Text(text, color = color, fontSize = 13.sp, fontWeight = if (diff == 0L) FontWeight.Normal else FontWeight.SemiBold)
}

/** A card's heading with an optional link on the right. */
@Composable
fun CardHead(title: String, action: String? = null, onAction: () -> Unit = {}) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(title, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
        if (action != null) {
            Row(Modifier.clip(CircleShape).clickable(onClick = onAction).padding(horizontal = 8.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Text(action, color = Palette.text2, fontSize = 14.sp)
                Glyph(Glyphs.chevronRight, tint = Palette.text2, size = 16.dp)
            }
        }
    }
}

/** A budget's bar: white, yellow from 80%, red over (.bar). */
@Composable
fun BudgetBar(spent: Long, limit: Long, percent: Long) {
    val color = when {
        percent >= 100 -> Palette.red
        percent >= 80 -> Palette.yellow
        else -> Color.White
    }
    val frac = if (limit > 0) min(1f, spent.toFloat() / limit) else 0f
    Canvas(Modifier.fillMaxWidth().height(8.dp)) {
        val r = CornerRadius(size.height / 2)
        drawRoundRect(Color(0x1FFFFFFF), cornerRadius = r)
        if (frac > 0) drawRoundRect(color, size = Size(size.width * frac, size.height), cornerRadius = r)
    }
}

/** One transaction in a list (feedrow): icon, payee, category and account, amount and time. */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun TxRow(t: Tx, selected: Boolean = false, onLongClick: (() -> Unit)? = null, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(if (selected) Palette.glass2 else Color.Transparent)
            .combinedClickable(onClick = onClick, onLongClick = onLongClick).padding(vertical = 8.dp, horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (selected) {
            Box(Modifier.size(38.dp).clip(CircleShape).background(Palette.blue), contentAlignment = Alignment.Center) {
                Glyph(Glyphs.check, size = 20.dp)
            }
        } else {
            CategoryBadge(t.icon, t.color)
        }
        Column(Modifier.weight(1f)) {
            Text(t.payee, color = if (t.internal) Palette.text2 else Color.White, fontSize = 15.sp, fontWeight = FontWeight.Medium,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            val parts = buildList {
                add(when {
                    t.category.isNotEmpty() && t.categoryOrigin == "ai" -> t.category + "?"
                    t.category.isNotEmpty() -> t.category
                    t.internal -> "Own transfer"
                    else -> "Uncategorized"
                } + t.splitCategories.joinToString("") { " + $it" })
                add(t.account)
                t.tags.forEach { add("#" + it.name) }
                if (t.note.isNotEmpty()) add(t.note)
                if (t.status != "confirmed") add(t.status)
            }
            Text(parts.joinToString(" · "), color = Palette.text2, fontSize = 13.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Column(horizontalAlignment = Alignment.End) {
            Amount(t.amount, t.currency, missing = t.amountMissing)
            when {
                t.gel != null -> Text("≈ " + Money.format(t.gel), color = Palette.text3, fontSize = 12.sp)
                t.own != null -> Text("yours " + Money.format(t.own, t.currency), color = Palette.text3, fontSize = 12.sp)
            }
            Text(clock(t.occurredAt), color = Palette.text3, fontSize = 12.sp)
        }
    }
}

// ---------- Dates ----------

private val english = Locale.ENGLISH

fun parseTime(s: String): OffsetDateTime? = try {
    OffsetDateTime.parse(s)
} catch (e: Exception) {
    null
}

/** "14:05", or "" for a payment known only by its day. */
fun clock(s: String): String {
    val t = parseTime(s) ?: return ""
    if (t.hour == 0 && t.minute == 0 && t.second == 0) return ""
    return t.format(DateTimeFormatter.ofPattern("HH:mm", english))
}

fun dayOf(s: String): LocalDate? = parseTime(s)?.toLocalDate() ?: try {
    LocalDate.parse(s.take(10))
} catch (e: Exception) {
    null
}

/** A day's heading: "Today", "Yesterday", "Monday, 12 October" (with the year if it isn't this one). */
fun dayLabel(day: LocalDate, today: LocalDate): String = when (day) {
    today -> "Today"
    today.minusDays(1) -> "Yesterday"
    else -> day.format(DateTimeFormatter.ofPattern(if (day.year == today.year) "EEEE, d MMMM" else "EEEE, d MMMM yyyy", english))
}

/** "2026-10" as "October 2026". */
fun monthLabel(month: String): String = try {
    LocalDate.parse("$month-01").format(DateTimeFormatter.ofPattern("MMMM yyyy", english))
} catch (e: Exception) {
    month
}

// ---------- Charts ----------

/** A slice of the donut. */
data class Slice(val value: Long, val color: Color)

/** The "Where it went" donut: slices with small gaps, the total in the middle. */
@Composable
fun Donut(slices: List<Slice>, modifier: Modifier = Modifier, center: @Composable () -> Unit) {
    Box(modifier, contentAlignment = Alignment.Center) {
        Canvas(Modifier.matchParentSize()) {
            val total = slices.sumOf { it.value }.toFloat()
            val stroke = size.minDimension * 0.13f
            val d = size.minDimension - stroke
            val topLeft = Offset((size.width - d) / 2, (size.height - d) / 2)
            if (total <= 0f) {
                drawArc(Color(0x1FFFFFFF), 0f, 360f, false, topLeft, Size(d, d), style = Stroke(stroke))
                return@Canvas
            }
            val gap = if (slices.size > 1) 2.2f else 0f
            var start = -90f
            for (s in slices) {
                val sweep = s.value / total * 360f
                if (sweep > gap) drawArc(s.color, start + gap / 2, sweep - gap, false, topLeft, Size(d, d), style = Stroke(stroke, cap = StrokeCap.Butt))
                start += sweep
            }
        }
        center()
    }
}

/** Income and spending side by side per stretch; a tap reports the bar's index. */
@Composable
fun FlowBars(income: List<Long>, spending: List<Long>, modifier: Modifier = Modifier, onTap: (Int) -> Unit) {
    val n = income.size
    Canvas(modifier.pointerInput(n) {
        detectTapGestures { p -> if (n > 0) onTap((p.x / (size.width.toFloat() / n)).toInt().coerceIn(0, n - 1)) }
    }) {
        if (n == 0) return@Canvas
        val max = (income + spending).maxOrNull()?.takeIf { it > 0 } ?: 1L
        val slot = size.width / n
        val bar = min(slot * 0.32f, 14.dp.toPx())
        val r = CornerRadius(min(bar / 2, 4.dp.toPx()))
        for (i in 0 until n) {
            val cx = slot * i + slot / 2
            val hi = size.height * income[i] / max
            val hs = size.height * spending[i] / max
            drawRoundRect(Palette.green, Offset(cx - bar - 1.dp.toPx(), size.height - hi), Size(bar, hi), r)
            drawRoundRect(Color.White, Offset(cx + 1.dp.toPx(), size.height - hs), Size(bar, hs), r)
        }
    }
}
