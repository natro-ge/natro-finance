package ge.tuxa.finance.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.net.Bars
import ge.tuxa.finance.net.MerchantPage
import ge.tuxa.finance.net.MerchantTotal
import ge.tuxa.finance.net.TagPage
import ge.tuxa.finance.net.TagsPage
import ge.tuxa.finance.net.TrendsPage
import ge.tuxa.finance.net.TxQuery
import kotlinx.coroutines.delay

// Trends, a merchant, tags: the web's exploring pages.

/** Trends: spending (summary, day by day, month by month, top merchants), year over year, or every merchant. */
@Composable
fun TrendsScreen(session: DashboardSession, nav: Nav) {
    var view by remember { mutableStateOf("") }
    var category by remember { mutableStateOf(0L) }
    var tag by remember { mutableStateOf(0L) }
    val ranges = remember { mutableStateMapOf<String, String>() }
    var search by remember { mutableStateOf("") }
    var searched by remember { mutableStateOf("") }
    LaunchedEffect(search) {
        delay(400)
        searched = search
    }
    val state = rememberPage(session, view, category, tag, ranges.toMap(), searched) {
        page<TrendsPage>("/api/v1/trends", listOf("view" to view, "category" to if (category > 0) category.toString() else "",
            "tag" to if (tag > 0) tag.toString() else "", "q" to searched) + ranges.toList())
    }
    val meta = session.meta
    val scope = TxQuery(category = if (category > 0) category.toString() else "", tag = if (tag > 0) tag.toString() else "")
    val scopeName = listOfNotNull(state.data?.category?.ifEmpty { null }, state.data?.tag?.ifEmpty { null }?.let { "#$it" }).joinToString(" · ")

    PageScreen(state, "Trends", when (view) {
        "yoy" -> "Year over year"
        "merchants" -> "Merchants"
        else -> "Spending"
    }) { t ->
        item { Choices(listOf("" to "Spending", "yoy" to "Year over year", "merchants" to "Merchants"), view) { view = it } }
        item {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                val cats = listOf(0L to "All categories") + meta?.categories.orEmpty().filter { it.kind == "expense" }.map { it.id to it.name }
                Picker("Category", cats, cats.firstOrNull { it.first == category }, { it.second }, { category = it.first }, Modifier.weight(1f))
                val tags = listOf(0L to "All tags") + meta?.tags.orEmpty().map { it.id to "#" + it.name }
                Picker("Tag", tags, tags.firstOrNull { it.first == tag }, { it.second }, { tag = it.first }, Modifier.weight(1f))
            }
        }
        when (t.view) {
            "yoy" -> t.yoy?.let { y ->
                item {
                    var picked by remember(y) { mutableIntStateOf(-1) }
                    Glass {
                        Text(y.names.getOrNull(1) ?: "This year", color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
                        Text("against " + (y.names.getOrNull(0) ?: "last year"), color = Palette.text2, fontSize = 13.sp)
                        if (y.compared > 0) {
                            Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                                Stat("This year", Money.formatShort(y.thisYear), Modifier.weight(1f))
                                Stat("Last year", Money.formatShort(y.lastYear), Modifier.weight(1f))
                            }
                            Delta(y.thisYear - y.lastYear, "over ${plural(y.compared, "month")} compared")
                        }
                        PairBars(y.months.map { it.thisYear }, y.months.map { it.lastYear }, Modifier.fillMaxWidth().height(150.dp),
                            firstColor = Color.White, secondColor = Palette.text3) { picked = it }
                        ChartLabels(y.months.map { it.label.take(3) }, 12)
                        Row(horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
                            StatusDot(Color.White); Text("This year", color = Palette.text2, fontSize = 12.sp)
                            StatusDot(Palette.text3); Text("Last year", color = Palette.text2, fontSize = 12.sp)
                        }
                        y.months.getOrNull(picked)?.let { m ->
                            ListRow(m.label, "last year " + (m.lastYear?.let { Money.format(it) } ?: "not covered"), Money.format(m.thisYear)) {
                                nav.activity(scope.copy(from = m.thisFrom, to = m.thisTo, kind = "spending", label = m.label))
                            }
                        }
                    }
                }
                if (y.items.isNotEmpty()) item {
                    Glass {
                        CardHead(if (category > 0) "By merchant" else "By category")
                        for (it in y.items) {
                            ListRow(it.name, "last year " + Money.formatShort(it.lastYear), Money.formatShort(it.thisYear),
                                leading = { CategoryBadge(it.icon, it.color, 30.dp) })
                        }
                    }
                }
            }
            "merchants" -> {
                item { TextInput(search, { search = it }, "Search merchants") }
                t.listRange?.let { r ->
                    item {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(plural(t.merchants.size, "merchant") + if (t.merchantsFull) "+" else "", color = Palette.text3, fontSize = 13.sp,
                                modifier = Modifier.weight(1f))
                            RangePicker(r, meta) { ranges["range"] = it }
                        }
                    }
                }
                item {
                    Glass {
                        for (m in t.merchants) {
                            ListRow(m.name, m.category.ifEmpty { "Uncategorized" } + " · " + plural(m.count, "payment") + " · last " + shortDate(m.last),
                                Money.format(m.amount), leading = { CategoryBadge(m.icon, m.color, 30.dp) }) { nav.open(Route.Merchant(m.merchantId)) }
                        }
                        if (t.merchants.isEmpty()) Text("No merchants.", color = Palette.text2, fontSize = 14.sp)
                    }
                }
            }
            else -> {
                t.summaryRange?.let { r ->
                    item {
                        Glass {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text(scopeName.ifEmpty { "Spending" }, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold,
                                    modifier = Modifier.weight(1f))
                                RangePicker(r, meta) { ranges["period"] = it }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                                Stat("Spent", Money.formatShort(t.totals?.spending ?: 0), Modifier.weight(1f))
                                Stat("Per day", Money.formatShort(t.perDay), Modifier.weight(1f))
                                Stat("Income", Money.formatShort(t.totals?.income ?: 0), Modifier.weight(1f), Palette.green)
                            }
                        }
                    }
                }
                t.spent?.let { s -> item { WhereItWent(s, meta, null, nav.activity, scope, "By category") } }
                if (t.categoryId > 0) item {
                    MerchantsCard("By merchant", t.inCategory, nav)
                }
                t.daily?.let { d ->
                    item {
                        BarsCard("Day by day", d, t.dailyRange, meta, { ranges["daily"] = it }, nav, scope) {
                            val parts = mutableListOf<String>()
                            if (t.peak > 0) parts += "Biggest: ${t.peakLabel}, ${Money.format(t.peak)}"
                            parts += "${plural(t.quietDays, "day")} without spending"
                            Text(parts.joinToString(" · "), color = Palette.text3, fontSize = 12.sp)
                        }
                    }
                }
                t.monthly?.let { m ->
                    item {
                        var picked by remember(m) { mutableIntStateOf(-1) }
                        Glass {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text("Month by month", color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                                RangePicker(m.range, meta) { ranges["monthly"] = it }
                            }
                            StackedBars(m.series.map { (if (it.color.isEmpty()) Palette.text3 else hexColor(it.color)) to it.values },
                                Modifier.fillMaxWidth().height(160.dp)) { picked = it }
                            ChartLabels(m.months.map { monthLabel(it).take(3) }, 12)
                            val i = picked.takeIf { it in m.months.indices }
                            if (i != null) {
                                val range = m.ranges.getOrNull(i)
                                ListRow(monthLabel(m.months[i]), "", Money.format(m.totals.getOrElse(i) { 0 })) {
                                    if (range != null) nav.activity(scope.copy(from = range[0], to = range[1], kind = "spending", label = monthLabel(m.months[i])))
                                }
                            }
                            for (s in m.series) {
                                val v = if (i != null) s.values.getOrElse(i) { 0 } else s.values.sum()
                                ListRow(s.label, "", Money.formatShort(v), leading = { StatusDot(if (s.color.isEmpty()) Palette.text3 else hexColor(s.color)) })
                            }
                            if (i == null) Text("Tap a month for its own figures.", color = Palette.text3, fontSize = 12.sp)
                        }
                    }
                }
                t.topRange?.let { r ->
                    item {
                        Glass {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text("Top merchants", color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                                RangePicker(r, meta) { ranges["top"] = it }
                            }
                            MerchantRows(t.topMerchants, nav)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun MerchantsCard(title: String, list: List<MerchantTotal>, nav: Nav) {
    Glass {
        CardHead(title)
        MerchantRows(list, nav)
    }
}

/** Merchants with a bar of how much each took, the biggest full. */
@Composable
private fun MerchantRows(list: List<MerchantTotal>, nav: Nav) {
    if (list.isEmpty()) {
        Text("No merchants.", color = Palette.text2, fontSize = 14.sp)
        return
    }
    val top = list.maxOf { it.amount }.coerceAtLeast(1)
    for (m in list) {
        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).clickable { nav.open(Route.Merchant(m.merchantId)) }.padding(vertical = 4.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Row {
                Text(m.name, color = Color.White, fontSize = 14.sp, modifier = Modifier.weight(1f), maxLines = 1)
                Text(Money.formatShort(m.amount), color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            }
            BudgetBar(m.amount, top, 0)
            Text(plural(m.count, "payment"), color = Palette.text3, fontSize = 11.sp)
        }
    }
}

/** A bar chart card whose bars open their payments in Activity. */
@Composable
private fun BarsCard(
    title: String,
    bars: Bars,
    range: ge.tuxa.finance.net.Range?,
    meta: ge.tuxa.finance.net.Meta?,
    onRange: ((String) -> Unit)?,
    nav: Nav,
    scope: TxQuery,
    footer: @Composable () -> Unit = {},
) {
    var picked by remember(bars) { mutableIntStateOf(-1) }
    Glass {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(title, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
            if (range != null && onRange != null) RangePicker(range, meta, onRange)
        }
        BarChart(bars.bars.map { it.amount }, Modifier.fillMaxWidth().height(140.dp), picked, bars.avg) { picked = it }
        ChartLabels(bars.bars.map { it.label })
        bars.bars.getOrNull(picked)?.let { b ->
            ListRow(b.title, "", Money.format(b.amount)) { nav.activity(scope.copy(from = b.from, to = b.to, kind = "spending", label = b.title)) }
        }
        if (bars.avg > 0) Text("Dashed: the average, ${Money.format(bars.avg)} a ${bars.unit}", color = Palette.text3, fontSize = 12.sp)
        footer()
    }
}

// ---------- A merchant ----------

@Composable
fun MerchantScreen(session: DashboardSession, id: Long, nav: Nav) {
    var range by remember { mutableStateOf("") }
    val state = rememberPage(session, id, range) { page<MerchantPage>("/api/v1/merchants/$id", listOf("range" to range)) }
    val send = rememberSend(session)
    var pick by remember { mutableStateOf(false) }
    PageScreen(state, "Merchant", state.data?.name ?: "", onBack = nav.back) { m ->
        item {
            Glass {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    CategoryBadge(m.icon, m.color)
                    Column(Modifier.weight(1f)) {
                        Text(m.category.ifEmpty { "No category of its own" }, color = Color.White, fontSize = 15.sp)
                        Text("Its payments get this category", color = Palette.text3, fontSize = 12.sp)
                    }
                    GhostButton("Change", { pick = true })
                }
            }
        }
        item {
            Glass {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(m.range.label, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                    RangePicker(m.range, session.meta) { range = it }
                }
                val st = m.stats
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Stat("Spent", Money.formatShort(st.spent), Modifier.weight(1f))
                    Stat("Payments", st.payments.toString(), Modifier.weight(1f))
                    Stat("Biggest", Money.formatShort(st.largest), Modifier.weight(1f))
                }
                Text(listOfNotNull(
                    if (st.first.isNotEmpty()) "Since ${shortDate(st.first)}" else null,
                    if (st.months > 0) "in ${plural(st.months, "month")}" else null,
                    if (st.refunds > 0) "${Money.format(st.refunds)} came back" else null,
                ).joinToString(" · "), color = Palette.text3, fontSize = 12.sp)
            }
        }
        item { BarsCard("Over time", m.chart, null, null, null, nav, TxQuery(merchant = m.id.toString())) }
        item {
            Glass {
                CardHead("Payments", if (m.total > m.rows.size) "All ${m.total}" else null) {
                    nav.activity(TxQuery(merchant = m.id.toString(), from = m.range.from, to = m.range.to, label = m.name))
                }
                for (t in m.rows) TxRow(t, onClick = { nav.open(Route.Transaction(t.id)) })
            }
        }
    }
    if (pick) {
        val m = state.data
        var cat by remember { mutableStateOf(m?.categoryId ?: 0L) }
        FormDialog("Category for ${m?.name}", "Save", enabled = cat > 0, onDismiss = { pick = false }, onConfirm = {
            pick = false
            send("/api/v1/merchants/$id/category", listOf("category" to cat.toString())) { state.reload() }
        }) {
            CategoryPicker(session.meta?.categories.orEmpty(), cat, { cat = it })
            Text("Makes a rule: every payment from it, earlier and later, gets this category.", color = Palette.text3, fontSize = 12.sp)
        }
    }
}

// ---------- Tags ----------

@Composable
fun TagsScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<TagsPage>("/api/v1/tags") }
    PageScreen(state, "Data", "Tags", onBack = nav.back) { p ->
        if (p.tags.isEmpty()) item {
            Glass { Text("No tags yet. Tag payments in their editor, or select several in Activity.", color = Palette.text2, fontSize = 14.sp) }
        }
        items(p.tags, key = { it.id }) { t ->
            Glass(Modifier.clickable { nav.open(Route.TagDetail(t.id)) }, padding = 14.dp) {
                ListRow("#" + t.name, plural(t.count, "transaction") + if (t.first.isNotEmpty()) " · ${shortDate(t.first)} – ${shortDate(t.last)}" else "",
                    Money.formatShort(t.spent))
            }
        }
    }
}

@Composable
fun TagScreen(session: DashboardSession, id: Long, nav: Nav) {
    var range by remember { mutableStateOf("") }
    val state = rememberPage(session, id, range) { page<TagPage>("/api/v1/tags/$id", listOf("range" to range)) }
    val send = rememberSend(session)
    var rename by remember { mutableStateOf(false) }
    var remove by remember { mutableStateOf(false) }
    PageScreen(state, "Tag", state.data?.tag?.name?.let { "#$it" } ?: "", onBack = nav.back) { t ->
        val scope = TxQuery(tag = id.toString())
        item {
            Glass {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(t.range.label, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                    RangePicker(t.range, session.meta) { range = it }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Stat("Spent", Money.formatShort(t.totals.spending), Modifier.weight(1f))
                    Stat("Payments", t.totals.count.toString(), Modifier.weight(1f))
                    Stat("Days", t.days.toString(), Modifier.weight(1f))
                }
                ButtonRow {
                    GhostButton("Rename", { rename = true })
                    GhostButton("Remove the tag", { remove = true }, color = Palette.red)
                }
            }
        }
        item { WhereItWent(t.spent, session.meta, null, nav.activity, scope, "By category") }
        item { BarsCard("Over time", t.chart, null, null, null, nav, scope) }
        item { MerchantsCard("Merchants", t.merchants, nav) }
        item {
            Glass {
                CardHead("Payments", if (t.total > t.rows.size) "All ${t.total}" else null) {
                    nav.activity(scope.copy(from = t.range.from, to = t.range.to, label = "#" + t.tag.name))
                }
                for (tx in t.rows) TxRow(tx, onClick = { nav.open(Route.Transaction(tx.id)) })
            }
        }
    }
    val tag = state.data?.tag
    if (rename && tag != null) {
        var name by remember { mutableStateOf(tag.name) }
        FormDialog("Rename #${tag.name}", "Rename", enabled = name.isNotBlank(), onDismiss = { rename = false }, onConfirm = {
            rename = false
            send("/api/v1/tags/$id", listOf("name" to name)) { state.reload() }
        }) {
            TextInput(name, { name = it }, "Name")
            Text("A name another tag has merges the two.", color = Palette.text3, fontSize = 12.sp)
        }
    }
    if (remove && tag != null) {
        ConfirmDialog("Remove #${tag.name}?", "It comes off every transaction; the transactions themselves stay as they are.", "Remove",
            onConfirm = { send("/api/v1/tags/$id/delete", emptyList()) { nav.back() } }, onDismiss = { remove = false })
    }
}
