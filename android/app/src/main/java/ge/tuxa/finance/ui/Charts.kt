package ge.tuxa.finance.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlin.math.max
import kotlin.math.min

// Charts on a Canvas, drawn like the web dashboard's (white bars, green for
// income, category colours for categories). They draw themselves in when
// their data arrives or changes; a tap or a drag across reports the slot.

/** One bar per value; [picked] is drawn brighter, [avg] as a dashed line. */
@Composable
fun BarChart(values: List<Long>, modifier: Modifier = Modifier, picked: Int = -1, avg: Long = 0, color: Color = Color.White, onTap: ((Int) -> Unit)? = null) {
    val n = values.size
    val draw = rememberDraw(values)
    Canvas(modifier.chartScrub(n, onTap)) {
        if (n == 0) return@Canvas
        val p = draw.value
        val top = max(values.maxOrNull() ?: 0L, avg).takeIf { it > 0 } ?: 1L
        val slot = size.width / n
        val bar = min(slot * 0.7f, 22.dp.toPx())
        val r = CornerRadius(min(bar / 2, 4.dp.toPx()))
        for (i in 0 until n) {
            val h = size.height * values[i].coerceAtLeast(0) / top * stagger(p, i, n)
            val c = if (picked in 0 until n && i != picked) color.copy(alpha = 0.4f) else color
            drawRoundRect(c, Offset(slot * i + (slot - bar) / 2, size.height - h), Size(bar, h), r)
        }
        if (avg > 0) {
            val y = size.height - size.height * avg / top
            drawLine(Palette.text3.copy(alpha = p), Offset(0f, y), Offset(size.width * p, y), 1.dp.toPx(),
                pathEffect = PathEffect.dashPathEffect(floatArrayOf(8f, 8f)))
        }
    }
}

/** Two bars per slot side by side: income and spending, this year and last. */
@Composable
fun PairBars(first: List<Long>, second: List<Long?>, modifier: Modifier = Modifier, firstColor: Color = Palette.green, secondColor: Color = Color.White, picked: Int = -1, onTap: ((Int) -> Unit)? = null) {
    val n = first.size
    val draw = rememberDraw(first to second)
    Canvas(modifier.chartScrub(n, onTap)) {
        if (n == 0) return@Canvas
        val p = draw.value
        val top = (first + second.filterNotNull()).maxOrNull()?.takeIf { it > 0 } ?: 1L
        val slot = size.width / n
        val bar = min(slot * 0.32f, 14.dp.toPx())
        val r = CornerRadius(min(bar / 2, 4.dp.toPx()))
        for (i in 0 until n) {
            val dim = if (picked in 0 until n && i != picked) 0.4f else 1f
            val q = stagger(p, i, n)
            val cx = slot * i + slot / 2
            val h1 = size.height * first[i].coerceAtLeast(0) / top * q
            drawRoundRect(firstColor.copy(alpha = dim), Offset(cx - bar - 1.dp.toPx(), size.height - h1), Size(bar, h1), r)
            second.getOrNull(i)?.let {
                val h2 = size.height * it.coerceAtLeast(0) / top * q
                drawRoundRect(secondColor.copy(alpha = dim), Offset(cx + 1.dp.toPx(), size.height - h2), Size(bar, h2), r)
            }
        }
    }
}

/** Bars stacked from several series (spending by category, month by month). */
@Composable
fun StackedBars(series: List<Pair<Color, List<Long>>>, modifier: Modifier = Modifier, picked: Int = -1, onTap: ((Int) -> Unit)? = null) {
    val n = series.firstOrNull()?.second?.size ?: 0
    val draw = rememberDraw(series.map { it.second })
    Canvas(modifier.chartScrub(n, onTap)) {
        if (n == 0) return@Canvas
        val p = draw.value
        val totals = (0 until n).map { i -> series.sumOf { it.second.getOrElse(i) { 0L }.coerceAtLeast(0) } }
        val top = totals.maxOrNull()?.takeIf { it > 0 } ?: 1L
        val slot = size.width / n
        val bar = min(slot * 0.6f, 22.dp.toPx())
        for (i in 0 until n) {
            val q = stagger(p, i, n)
            val dim = if (picked in 0 until n && i != picked) 0.4f else 1f
            var y = size.height
            for ((color, values) in series) {
                val h = size.height * values.getOrElse(i) { 0L }.coerceAtLeast(0) / top * q
                if (h <= 0f) continue
                drawRect(color.copy(alpha = color.alpha * dim), Offset(slot * i + (slot - bar) / 2, y - h), Size(bar, (h - 1f).coerceAtLeast(0f)))
                y -= h
            }
        }
    }
}

/**
 * A line over time; nulls leave gaps. [plan] is drawn dashed (a goal's
 * straight line). It draws from left to right; [picked] gets a marker.
 */
@Composable
fun LineChart(values: List<Long?>, modifier: Modifier = Modifier, plan: List<Long?> = emptyList(), target: Long = 0, color: Color = Color.White, picked: Int = -1, onTap: ((Int) -> Unit)? = null) {
    val n = max(values.size, plan.size)
    val draw = rememberDraw(values)
    Canvas(modifier.chartScrub(n, onTap)) {
        if (n < 2) return@Canvas
        val all = (values + plan).filterNotNull() + if (target > 0) listOf(target) else emptyList()
        val hi = all.maxOrNull() ?: return@Canvas
        val lo = min(all.minOrNull() ?: 0L, 0L).let { if (it < 0) it else (all.minOrNull() ?: 0L) * 9 / 10 }
        val span = (hi - lo).takeIf { it > 0 } ?: 1L
        fun x(i: Int) = size.width * i / (n - 1)
        fun y(v: Long) = size.height - size.height * (v - lo) / span
        fun line(vs: List<Long?>, c: Color, dashed: Boolean) {
            val path = Path()
            var started = false
            vs.forEachIndexed { i, v ->
                if (v == null) {
                    started = false
                    return@forEachIndexed
                }
                if (!started) path.moveTo(x(i), y(v)) else path.lineTo(x(i), y(v))
                started = true
            }
            drawPath(path, c, style = Stroke(2.dp.toPx(), cap = StrokeCap.Round,
                pathEffect = if (dashed) PathEffect.dashPathEffect(floatArrayOf(10f, 10f)) else null))
        }
        if (target > 0) drawLine(Palette.text3, Offset(0f, y(target)), Offset(size.width, y(target)), 1.dp.toPx(),
            pathEffect = PathEffect.dashPathEffect(floatArrayOf(6f, 8f)))
        if (plan.isNotEmpty()) line(plan, Palette.text2, true)
        clipRect(right = size.width * draw.value + 4.dp.toPx()) { line(values, color, false) }
        values.getOrNull(picked)?.let { v ->
            val px = x(picked)
            drawLine(Color(0x40FFFFFF), Offset(px, 0f), Offset(px, size.height), 1.dp.toPx())
            drawCircle(Palette.bg, 6.dp.toPx(), Offset(px, y(v)))
            drawCircle(color, 4.dp.toPx(), Offset(px, y(v)))
        }
    }
}

/** Labels under a chart's slots: as many as fit, the rest left blank. */
@Composable
fun ChartLabels(labels: List<String>, max: Int = 8) {
    val step = (labels.size + max - 1) / max.coerceAtLeast(1)
    Row(Modifier.fillMaxWidth()) {
        labels.forEachIndexed { i, l ->
            Text(if (step <= 1 || i % step == 0) l else "", color = Palette.text3, fontSize = 10.sp, maxLines = 1,
                modifier = Modifier.weight(1f), textAlign = TextAlign.Center)
        }
    }
}
