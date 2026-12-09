package ge.tuxa.finance.widget

import android.content.Context
import android.text.format.DateUtils
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.glance.GlanceId
import androidx.glance.GlanceModifier
import androidx.glance.action.clickable
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.GlanceAppWidgetReceiver
import androidx.glance.appwidget.LinearProgressIndicator
import androidx.glance.action.actionStartActivity
import androidx.glance.appwidget.cornerRadius
import androidx.glance.appwidget.provideContent
import androidx.glance.appwidget.updateAll
import androidx.glance.background
import androidx.glance.layout.Alignment
import androidx.glance.layout.Box
import androidx.glance.layout.Column
import androidx.glance.layout.Row
import androidx.glance.layout.Spacer
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.height
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.layout.width
import androidx.glance.text.FontWeight
import androidx.glance.text.Text
import androidx.glance.text.TextStyle
import androidx.glance.unit.ColorProvider
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.data.Outbox
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.ui.MainActivity
import org.json.JSONObject
import java.time.OffsetDateTime
import java.time.YearMonth
import java.time.format.TextStyle as MonthStyle
import java.util.Locale

/** What the widget shows, read from the last /api/app/summary. */
data class WidgetData(
    val month: String,
    val spentMinor: Long,
    val budgets: List<Budget>,
    val lastCapture: Long,
    val paired: Boolean,
) {
    data class Budget(val name: String, val limitMinor: Long, val spentMinor: Long)

    companion object {
        fun load(context: Context): WidgetData {
            val prefs = Prefs(context)
            val local = Outbox.get(context).lastSentCapture()
            val json = runCatching { JSONObject(prefs.summaryJson) }.getOrNull()
                ?: return WidgetData("", 0, emptyList(), local, prefs.paired)
            val month = runCatching {
                YearMonth.parse(json.optString("month")).month.getDisplayName(MonthStyle.FULL, Locale.ENGLISH)
            }.getOrDefault("")
            val budgets = buildList {
                val arr = json.optJSONArray("budgets")
                if (arr != null) for (i in 0 until arr.length()) {
                    val b = arr.getJSONObject(i)
                    add(Budget(b.optString("category"), b.optLong("limit_minor"), b.optLong("spent_minor")))
                }
            }.sortedByDescending { if (it.limitMinor > 0) it.spentMinor * 1000 / it.limitMinor else 0 }
            // The newest message any capturer sent, or this phone's own last upload.
            var last = local
            json.optJSONObject("last_capture")?.let { o ->
                for (k in o.keys()) runCatching { OffsetDateTime.parse(o.getString(k)).toInstant().toEpochMilli() }
                    .getOrNull()?.let { if (it > last) last = it }
            }
            return WidgetData(month, json.optLong("spent_minor"), budgets, last, prefs.paired)
        }
    }
}

class SummaryWidget : GlanceAppWidget() {
    override suspend fun provideGlance(context: Context, id: GlanceId) {
        val data = WidgetData.load(context)
        provideContent { Content(data) }
    }

    @Composable
    private fun Content(d: WidgetData) {
        val white = ColorProvider(Color.White)
        val grey = ColorProvider(Color(0xFFA1A1A6))
        val dim = ColorProvider(Color(0xFF6E6E73))
        Column(
            GlanceModifier.fillMaxSize().cornerRadius(22.dp).background(Color(0xE6101012)).padding(16.dp)
                .clickable(actionStartActivity<MainActivity>()),
        ) {
            if (!d.paired) {
                Text("Natro Finance", style = TextStyle(color = white, fontSize = 16.sp, fontWeight = FontWeight.Bold))
                Text("Open the app to pair it with the dashboard.", style = TextStyle(color = grey, fontSize = 13.sp))
                return@Column
            }
            Text(d.month.ifEmpty { "This month" }.uppercase(), style = TextStyle(color = dim, fontSize = 11.sp, fontWeight = FontWeight.Medium))
            Text(Money.format(d.spentMinor), style = TextStyle(color = white, fontSize = 24.sp, fontWeight = FontWeight.Bold))
            Text("spent", style = TextStyle(color = grey, fontSize = 12.sp))
            Spacer(GlanceModifier.height(8.dp))
            for (b in d.budgets.take(3)) {
                val left = b.limitMinor - b.spentMinor
                Row(GlanceModifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text(b.name, style = TextStyle(color = white, fontSize = 12.sp), maxLines = 1, modifier = GlanceModifier.defaultWeight())
                    Text(if (left >= 0) Money.formatShort(left) + " left" else Money.formatShort(-left) + " over",
                        style = TextStyle(color = if (left >= 0) grey else ColorProvider(Color(0xFFFF453A)), fontSize = 12.sp))
                }
                LinearProgressIndicator(
                    progress = if (b.limitMinor > 0) (b.spentMinor.toFloat() / b.limitMinor).coerceIn(0f, 1f) else 0f,
                    modifier = GlanceModifier.fillMaxWidth().height(4.dp),
                    color = ColorProvider(if (left >= 0) Color(0xFF0A84FF) else Color(0xFFFF453A)),
                    backgroundColor = ColorProvider(Color(0x1FFFFFFF)),
                )
                Spacer(GlanceModifier.height(6.dp))
            }
            Spacer(GlanceModifier.defaultWeight())
            Row(verticalAlignment = Alignment.CenterVertically) {
                val fresh = d.lastCapture > 0 && System.currentTimeMillis() - d.lastCapture < 2 * DateUtils.DAY_IN_MILLIS
                Box(GlanceModifier.size(7.dp).cornerRadius(4.dp).background(if (fresh) Color(0xFF30D158) else Color(0xFFFF9F0A))) {}
                Spacer(GlanceModifier.width(6.dp))
                Text(
                    if (d.lastCapture > 0) "Last capture " + DateUtils.getRelativeTimeSpanString(d.lastCapture, System.currentTimeMillis(), DateUtils.MINUTE_IN_MILLIS)
                    else "Nothing captured yet",
                    style = TextStyle(color = dim, fontSize = 11.sp),
                )
            }
        }
    }

    companion object {
        suspend fun updateAll(context: Context) = SummaryWidget().updateAll(context)
    }
}

class SummaryWidgetReceiver : GlanceAppWidgetReceiver() {
    override val glanceAppWidget: GlanceAppWidget = SummaryWidget()
}
