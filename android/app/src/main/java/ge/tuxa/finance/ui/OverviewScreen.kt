package ge.tuxa.finance.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.net.BankCard
import ge.tuxa.finance.net.Meta
import ge.tuxa.finance.net.Overview
import ge.tuxa.finance.net.Range
import ge.tuxa.finance.net.Spent
import ge.tuxa.finance.net.TxQuery
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.util.Locale

/** How many categories the donut shows; the rest fold into "Other" (web.maxSlices). */
private const val MAX_SLICES = 8

/** The Overview, card for card as on the web dashboard. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun OverviewScreen(session: DashboardSession, openTx: (Long) -> Unit, openActivity: (TxQuery) -> Unit, openCard: (BankCard) -> Unit) {
    var error by remember { mutableStateOf("") }
    var refreshing by remember { mutableStateOf(false) }
    var reload by remember { mutableIntStateOf(0) }
    LaunchedEffect(session.spentRange, session.flowRange, reload) {
        error = ""
        session.call({ error = it }) { overview(session.spentRange, session.flowRange) }?.let { session.overview = it }
        refreshing = false
    }
    val o = session.overview
    val entrance = remember(o == null) { Entrance() }
    PullToRefreshBox(refreshing, onRefresh = { refreshing = true; reload++ }, Modifier.fillMaxSize()) {
      CompositionLocalProvider(LocalEntrance provides entrance) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = screenPadding(), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            item { PageHead("Overview", o?.let { monthLabel(it.month) } ?: "") }
            if (o == null) {
                item { LoadState(error) { reload++ } }
                return@LazyColumn
            }
            if (error.isNotEmpty()) item { Notice(error) }
            if (!o.hasData) {
                item {
                    Glass {
                        Text("No transactions yet", color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
                        Text("Import a statement (.xlsx) from TBC or Bank of Georgia on the web dashboard, or send it to the Telegram bot.",
                            color = Palette.text2, fontSize = 14.sp)
                    }
                }
                return@LazyColumn
            }
            item { SpentTiles(o) }
            if (o.thisMonth.unconverted > 0) {
                item { Notice("${o.thisMonth.unconverted} foreign-currency payments this month have no GEL amount yet and are left out of the totals.") }
            }
            item { WhereItWent(o.spent, session.meta, { session.spentRange = it }, openActivity) }
            item { NetWorthCard(o, openCard) }
            item { FlowCard(o, session.meta, { session.flowRange = it }, openActivity) }
            item { BudgetsCard(o, openActivity) }
            item {
                Glass {
                    CardHead("Latest transactions", "All") { openActivity(TxQuery()) }
                    Column { for (t in o.latest) TxRow(t, onClick = { openTx(t.id) }) }
                }
            }
        }
      }
    }
}

/** Something is wrong and needs looking at: red, above everything else on the page. */
@Composable
fun Alarm(title: String, text: String) {
    Row(Modifier.fillMaxWidth().entrance().clip(RoundedCornerShape(18.dp)).background(Color(0x29FF453A))
        .border(1.dp, Color(0x66FF453A), RoundedCornerShape(18.dp)).padding(14.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Glyph(Glyphs.alert, tint = Palette.red)
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, color = Color.White, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
            Text(text, color = Palette.text2, fontSize = 13.sp)
        }
    }
}

@Composable
fun Notice(text: String) {
    Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(16.dp)).background(Color(0x1FFF9F0A)).padding(14.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Glyph(Glyphs.alert, tint = Palette.orange)
        Text(text, color = Color.White, fontSize = 14.sp)
    }
}

private val english = Locale.ENGLISH

private fun monthStart(month: String): LocalDate = LocalDate.parse("$month-01")

/** A month's first and last day, as Activity's filter. */
fun monthQuery(month: String, label: String = monthLabel(month)): TxQuery {
    val start = monthStart(month)
    return TxQuery(from = start.toString(), to = start.plusMonths(1).minusDays(1).toString(), label = label)
}

@Composable
private fun SpentTiles(o: Overview) {
    val start = monthStart(o.month)
    val prev = start.minusMonths(1).format(DateTimeFormatter.ofPattern("MMMM", english))
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Glass {
            Text("Spent this month", color = Palette.text2, fontSize = 14.sp, fontWeight = FontWeight.Medium)
            AnimatedMoney(o.thisMonth.spending, key = "overview-spent", fontSize = 34.sp, minFontSize = 24.sp)
            if (o.lastMonthSoFar.spending > 0) {
                Delta(o.thisMonth.spending - o.lastMonthSoFar.spending, "vs $prev at this point")
            } else {
                Text("nothing to compare yet", color = Palette.text3, fontSize = 13.sp)
            }
            o.yearAgo?.let {
                Delta(o.thisMonth.spending - it, "vs " + start.minusYears(1).format(DateTimeFormatter.ofPattern("MMM yyyy", english)))
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Glass(Modifier.weight(1f), padding = 14.dp) {
                Text("Income this month", color = Palette.text2, fontSize = 13.sp)
                Text(Money.formatShort(o.thisMonth.income), color = Palette.green, fontSize = 22.sp, fontWeight = FontWeight.Bold, maxLines = 1)
                Text("$prev: " + Money.formatShort(o.lastMonth.income), color = Palette.text3, fontSize = 12.sp, maxLines = 1)
            }
            Glass(Modifier.weight(1f), padding = 14.dp) {
                val net = o.lastMonth.income - o.lastMonth.spending
                Text("$prev spending", color = Palette.text2, fontSize = 13.sp)
                Text(Money.formatShort(o.lastMonth.spending), color = Color.White, fontSize = 22.sp, fontWeight = FontWeight.Bold, maxLines = 1)
                Text("net " + (if (net > 0) "+" else "") + Money.formatShort(net), color = if (net < 0) Palette.red else Palette.green,
                    fontSize = 12.sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
            }
        }
    }
}

/** A card's range: the label, and the presets and months to pick from. */
@Composable
fun RangePicker(range: Range, meta: Meta?, onPick: (String) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        Row(Modifier.clip(CircleShape).background(Palette.glass2).clickable { open = true }.padding(start = 12.dp, end = 8.dp, top = 6.dp, bottom = 6.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Text(range.label, color = Color.White, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            Glyph(Glyphs.chevronDown, tint = Palette.text2, size = 16.dp)
        }
        DropdownMenu(open, { open = false }) {
            meta?.ranges?.forEach { c ->
                DropdownMenuItem({ Text(c.label, fontWeight = if (c.value == range.value) FontWeight.Bold else FontWeight.Normal) },
                    { open = false; onPick(c.value) })
            }
            if (meta != null) {
                HorizontalDivider(color = Palette.edge)
                for (m in months(meta)) {
                    DropdownMenuItem({ Text(monthLabel(m), fontWeight = if (m == range.value) FontWeight.Bold else FontWeight.Normal) },
                        { open = false; onPick(m) })
                }
            }
        }
    }
}

/** The ledger's months, newest first, as the web's range picker lists them (up to 36). */
private fun months(meta: Meta): List<String> {
    val today = runCatching { LocalDate.parse(meta.today) }.getOrNull() ?: return emptyList()
    val first = runCatching { LocalDate.parse(meta.firstDay) }.getOrNull() ?: today
    val out = mutableListOf<String>()
    var m = today.withDayOfMonth(1)
    while (!m.isBefore(first.withDayOfMonth(1)) && out.size < 36) {
        out += m.toString().take(7)
        m = m.minusMonths(1)
    }
    return out
}

/**
 * Spending by category as a donut and its legend; a category opens its
 * payments in Activity, kept to [scope] (a tag, say). Without [onRange] the
 * range is fixed by the page.
 */
@Composable
fun WhereItWent(s: Spent, meta: Meta?, onRange: ((String) -> Unit)?, openActivity: (TxQuery) -> Unit, scope: TxQuery = TxQuery(), title: String = "Where it went") {
    Glass {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(title, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
            if (onRange != null) RangePicker(s.range, meta, onRange)
        }
        if (s.categories.isEmpty()) {
            Text("Nothing spent in ${s.range.label.lowercase()}.", color = Palette.text2, fontSize = 14.sp)
            return@Glass
        }
        val shown = s.categories.take(MAX_SLICES)
        val rest = s.categories.drop(MAX_SLICES)
        val slices = shown.map { Slice(it.amount, hexColor(it.color)) } +
            listOfNotNull(rest.sumOf { it.amount }.takeIf { it > 0 }?.let { Slice(it, Palette.text3) })
        Donut(slices, Modifier.fillMaxWidth().height(200.dp).padding(vertical = 6.dp)) {
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                Text("Spent", color = Palette.text2, fontSize = 13.sp)
                Text(Money.formatShort(s.total), color = Color.White, fontSize = 22.sp, fontWeight = FontWeight.Bold)
            }
        }
        val query = { category: String, cats: String, name: String ->
            openActivity(scope.copy(from = s.range.from, to = s.range.to, category = category, cats = cats, kind = "spending",
                label = "$name · ${s.range.label}"))
        }
        for (c in shown) {
            LegendRow(c.icon, c.color, c.name,
                plural(c.count, "payment") + if (c.prev > 0) " · " + Money.formatShort(c.prev) + " " + s.comparedWith else "",
                c.amount, s.total) {
                query(if (c.categoryId == 0L) "none" else c.categoryId.toString(), "", c.name)
            }
        }
        if (rest.isNotEmpty()) {
            LegendRow("tag", "#6e6e73", "Other", rest.joinToString(", ") { it.name }, rest.sumOf { it.amount }, s.total) {
                query("", rest.filter { it.categoryId > 0 }.joinToString(",") { it.categoryId.toString() }, "Other")
            }
        }
    }
}

@Composable
private fun LegendRow(icon: String, color: String, name: String, detail: String, amount: Long, total: Long, onClick: () -> Unit) {
    Row(Modifier.fillMaxWidth().pressable(pressedScale = 0.98f, onClick = onClick).clip(RoundedCornerShape(14.dp)).padding(vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        CategoryBadge(icon, color, 32.dp)
        Column(Modifier.weight(1f)) {
            Text(name, color = Color.White, fontSize = 15.sp, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(detail, color = Palette.text3, fontSize = 12.sp, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Column(horizontalAlignment = Alignment.End) {
            Text(Money.format(amount), color = Color.White, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
            Text("${if (total > 0) amount * 100 / total else 0}%", color = Palette.text3, fontSize = 12.sp)
        }
    }
}

fun plural(n: Int, word: String): String = "$n $word" + if (n == 1) "" else "s"

@Composable
private fun NetWorthCard(o: Overview, openCard: (BankCard) -> Unit) {
    val nw = o.netWorth
    Glass {
        Text("Net worth", color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
        AnimatedMoney(nw.total, key = "overview-networth", fontSize = 32.sp, minFontSize = 22.sp)
        Delta(nw.total - nw.lastMonthEnd, "this month", moreIsWorse = false)
        if (o.cards.isNotEmpty()) {
            CardCarousel(o.cards, openCard)
        }
        if (nw.owed > 0) Text("Includes ${Money.format(nw.owed)} people owe you.", color = Palette.text3, fontSize = 12.sp)
    }
}

/**
 * A bank card in its colour (.bank-card), shaped like a real card: bank and
 * number, the main balance, the other currencies on one line, the total.
 * Every amount shrinks to fit rather than run off the card. [large] is the
 * card's own page; the two are one shared element, so a tap flies it there.
 */
@Composable
fun BankCardView(c: BankCard, modifier: Modifier = Modifier, large: Boolean = false, fill: Boolean = false, onClick: (() -> Unit)? = null) {
    val bg = hexColor(c.color)
    val ink = if (bg.luminance() > 0.4f) Color.Black else Color.White
    val soft = ink.copy(alpha = 0.72f)
    val radius = if (large) 22.dp else 16.dp
    val shape = RoundedCornerShape(radius)
    val main = c.lines.firstOrNull()
    val rest = c.lines.drop(1)
    Column(
        modifier
            .then(if (large || fill) Modifier.fillMaxWidth().aspectRatio(1.586f) else Modifier.width(214.dp).height(135.dp))
            .sharedThing("card-${c.id}", shape)
            .then(if (onClick != null) Modifier.pressable(pressedScale = 0.95f, onClick = onClick) else Modifier)
            .clip(shape).background(bg).border(1.dp, Color(0x26FFFFFF), shape)
            .padding(if (large) 22.dp else 14.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(c.name.ifEmpty { c.bank }, color = ink, fontSize = if (large) 17.sp else 13.sp, fontWeight = FontWeight.SemiBold,
                maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            if (c.number.isNotEmpty()) Text("•• " + c.number, color = soft, fontSize = if (large) 15.sp else 12.sp, maxLines = 1)
        }
        Spacer(Modifier.weight(1f))
        if (main != null) {
            if (main.known) {
                AnimatedMoney(main.balance, main.currency, key = if (large) "card-${c.id}-${main.currency}" else null, color = ink,
                    fontSize = if (large) 38.sp else 22.sp, minFontSize = if (large) 20.sp else 13.sp, modifier = Modifier.fillMaxWidth())
            } else {
                FitText("${main.currency}: no balance yet", ink, if (large) 20.sp else 14.sp, FontWeight.Bold, Modifier.fillMaxWidth(), 11.sp)
            }
        }
        if (rest.isNotEmpty()) {
            FitText(rest.joinToString("  ·  ") { if (it.known) Money.format(it.balance, it.currency) else it.currency + " —" },
                ink, if (large) 17.sp else 13.sp, FontWeight.SemiBold, Modifier.fillMaxWidth().padding(top = 2.dp), if (large) 11.sp else 9.sp)
        }
        if (rest.any { it.known }) {
            FitText("≈ " + Money.format(c.gel) + " in all", soft, if (large) 14.sp else 11.sp, FontWeight.Normal,
                Modifier.fillMaxWidth().padding(top = 2.dp), 9.sp)
        }
    }
}

@Composable
private fun FlowCard(o: Overview, meta: Meta?, onRange: (String) -> Unit, openActivity: (TxQuery) -> Unit) {
    val f = o.flow
    var picked by remember(f) { mutableStateOf(-1) }
    Glass {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("Income and spending", color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
            RangePicker(f.range, meta, onRange)
        }
        FlowBars(f.points.map { it.income }, f.points.map { it.spending }, Modifier.fillMaxWidth().height(150.dp), picked) { picked = it }
        // As many labels as fit: every one up to 12 bars, then every few.
        val step = (f.points.size + 11) / 12
        Row(Modifier.fillMaxWidth()) {
            f.points.forEachIndexed { i, p ->
                Text(if (i % step == 0) p.label else "", color = Palette.text3, fontSize = 10.sp, maxLines = 1,
                    modifier = Modifier.weight(1f), textAlign = androidx.compose.ui.text.style.TextAlign.Center)
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                StatusDot(Palette.green); Text("Income", color = Palette.text2, fontSize = 12.sp)
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                StatusDot(Color.White); Text("Spending", color = Palette.text2, fontSize = 12.sp)
            }
        }
        f.points.getOrNull(picked)?.let { p ->
            Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(Palette.glass2)
                .clickable { openActivity(TxQuery(from = p.from, to = p.to, label = p.label)) }.padding(12.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(p.label, color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                    Text("in " + Money.format(p.income) + " · out " + Money.format(p.spending), color = Palette.text2, fontSize = 13.sp)
                }
                Glyph(Glyphs.chevronRight, tint = Palette.text2)
            }
        }
        Spacer(Modifier.height(2.dp))
        for (m in o.months.take(6)) {
            Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).clickable { openActivity(monthQuery(m.month)) }.padding(vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(monthLabel(m.month), color = Color.White, fontSize = 14.sp)
                    Text("in " + Money.formatShort(m.income) + " · out " + Money.formatShort(m.spending), color = Palette.text3, fontSize = 12.sp)
                }
                Text((if (m.net > 0) "+" else "") + Money.format(m.net),
                    color = when {
                        m.net < 0 -> Palette.red
                        m.net > 0 -> Palette.green
                        else -> Palette.text3
                    }, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
            }
        }
    }
}

@Composable
private fun BudgetsCard(o: Overview, openActivity: (TxQuery) -> Unit) {
    Glass {
        if (o.budgets.isEmpty()) {
            Text("No budgets yet", color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
            Text("Set monthly budgets on the web dashboard's Budgets page: it suggests amounts from your average spending.",
                color = Palette.text2, fontSize = 14.sp)
            return@Glass
        }
        CardHead("Budgets")
        Text(plural(o.budgetDaysLeft, "day") + " left" + if (o.budgetsMore > 0) " · ${o.budgetsMore} more on the web" else "",
            color = Palette.text3, fontSize = 13.sp)
        for (b in o.budgets) {
            Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp))
                .clickable { openActivity(monthQuery(o.month, b.name + " · " + monthLabel(o.month)).copy(category = b.categoryId.toString())) }
                .padding(vertical = 6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    CategoryBadge(b.icon, b.color, 28.dp)
                    Text(b.name, color = Color.White, fontSize = 15.sp, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text("${b.percent}%", color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                }
                BudgetBar(b.spent, b.limit, b.percent)
                val over = b.spent - b.limit
                Text(Money.formatShort(b.spent) + " of " + Money.formatShort(b.limit) + if (over > 0) " · over by " + Money.formatShort(over) else "",
                    color = if (over > 0) Palette.red else Palette.text3, fontSize = 12.sp)
            }
        }
    }
}
