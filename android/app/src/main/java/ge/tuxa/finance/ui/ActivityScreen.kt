package ge.tuxa.finance.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.net.TxDetail
import ge.tuxa.finance.net.TxQuery
import kotlinx.coroutines.delay
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.util.Locale

/** Activity: every transaction, newest first, by day; search and quick filters, more pages as you scroll. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ActivityScreen(session: DashboardSession, openTx: (Long) -> Unit) {
    val a = session.activity
    val list = rememberLazyListState()
    var search by remember { mutableStateOf(a.query.q) }

    // Typing searches after a short pause.
    LaunchedEffect(search) {
        if (search == a.query.q) return@LaunchedEffect
        delay(400)
        a.reset(a.query.copy(q = search))
    }
    // A new filter starts at the top; pages load as the end comes into view.
    LaunchedEffect(a.generation) {
        if (search != a.query.q) search = a.query.q
        if (a.rows.isEmpty()) list.scrollToItem(0)
        snapshotFlow { nearEnd(list) }.collect { near ->
            while (near && a.page < a.pages && a.error.isEmpty() && nearEnd(list)) {
                loadNext(session)
                withFrameNanos { }
            }
        }
    }

    val today = session.meta?.today?.let { runCatching { LocalDate.parse(it) }.getOrNull() } ?: LocalDate.now()
    PullToRefreshBox(false, onRefresh = { a.reset(a.query) }, Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = screenPadding(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            item { PageHead("Activity", "Transactions") }
            item {
                OutlinedTextField(search, { search = it }, Modifier.fillMaxWidth().padding(vertical = 8.dp),
                    placeholder = { Text("Search payee, description or note") }, singleLine = true, shape = RoundedCornerShape(16.dp),
                    leadingIcon = { Glyph(Glyphs.search, tint = Palette.text2) },
                    trailingIcon = {
                        if (search.isNotEmpty()) Box(Modifier.clip(CircleShape).clickable { search = "" }.padding(8.dp)) {
                            Glyph(Glyphs.x, tint = Palette.text2)
                        }
                    },
                    colors = fieldColors())
            }
            item { QuickFilters(a.query, today) { a.reset(it.copy(q = a.query.q)) } }
            item {
                val shown = if (a.page == 0 && a.loading) "" else plural(a.total, "transaction")
                Text(shown, color = Palette.text3, fontSize = 13.sp, modifier = Modifier.padding(start = 4.dp, top = 6.dp, bottom = 2.dp))
            }
            var lastDay: LocalDate? = null
            for (t in a.rows.toList()) {
                val day = dayOf(t.occurredAt)
                if (day != null && day != lastDay) {
                    lastDay = day
                    item(key = "day-$day") {
                        Text(dayLabel(day, today), color = Palette.text2, fontSize = 13.sp, fontWeight = FontWeight.SemiBold,
                            modifier = Modifier.padding(start = 4.dp, top = 14.dp, bottom = 4.dp))
                    }
                }
                item(key = t.id) { TxRow(t) { openTx(t.id) } }
            }
            item {
                when {
                    a.error.isNotEmpty() -> LoadState(a.error) { a.reset(a.query) }
                    a.loading -> LoadState("") {}
                    a.rows.isEmpty() && a.page > 0 -> Text("Nothing matches.", color = Palette.text2, fontSize = 14.sp,
                        modifier = Modifier.padding(4.dp))
                }
            }
        }
    }
}

private fun nearEnd(list: LazyListState): Boolean {
    val info = list.layoutInfo
    val last = info.visibleItemsInfo.lastOrNull()?.index ?: -1
    return last >= info.totalItemsCount - 10
}

/** Loads Activity's next page, unless the filter changed meanwhile. */
private suspend fun loadNext(session: DashboardSession) {
    val a = session.activity
    if (a.loading) return
    val gen = a.generation
    val query = a.query
    val page = a.page + 1
    a.loading = true
    try {
        val p = session.call({ if (gen == a.generation) a.error = it }) { transactions(query, page) } ?: return
        if (gen != a.generation) return
        val seen = a.rows.mapTo(HashSet()) { it.id }
        a.rows.addAll(p.rows.filter { it.id !in seen }) // new payments can shift a page
        a.page = p.page
        a.pages = maxOf(p.pages, 1)
        a.total = p.total
    } finally {
        a.loading = false
    }
}

/** The web's quick links, plus the filter Overview opened Activity with. */
@Composable
private fun QuickFilters(q: TxQuery, today: LocalDate, onPick: (TxQuery) -> Unit) {
    val month = today.withDayOfMonth(1)
    val options = listOf(
        "All" to TxQuery(),
        "This month" to TxQuery(from = month.toString()),
        "Last month" to TxQuery(from = month.minusMonths(1).toString(), to = month.minusDays(1).toString()),
        "Uncategorized" to TxQuery(category = "none", internal = "no"),
        "Own transfers" to TxQuery(internal = "yes"),
    )
    val bare = q.copy(q = "")
    LazyRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        if (q.label.isNotEmpty()) {
            item { Chip(q.label, on = true, close = true) { onPick(TxQuery()) } }
        }
        items(options) { (label, opt) -> Chip(label, on = q.label.isEmpty() && bare == opt) { onPick(opt) } }
    }
}

@Composable
private fun Chip(label: String, on: Boolean, close: Boolean = false, onClick: () -> Unit) {
    Row(
        Modifier.clip(CircleShape).background(if (on) Color.White else Palette.glass).border(1.dp, if (on) Color.White else Palette.edge, CircleShape)
            .clickable(onClick = onClick).padding(horizontal = 14.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Text(label, color = if (on) Color.Black else Color.White, fontSize = 13.sp, fontWeight = FontWeight.Medium,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (close) Glyph(Glyphs.x, tint = Color.Black, size = 14.dp)
    }
}

// ---------- One transaction ----------

/** A transaction's details over the tabs, read only for now (editing comes in the next build). */
@Composable
fun TransactionScreen(session: DashboardSession, id: Long, onBack: () -> Unit) {
    var d by remember { mutableStateOf<TxDetail?>(null) }
    var error by remember { mutableStateOf("") }
    var reload by remember { mutableIntStateOf(0) }
    LaunchedEffect(id, reload) {
        error = ""
        session.call({ error = it }) { transaction(id) }?.let { d = it }
    }
    LazyColumn(Modifier.fillMaxSize().background(Palette.bg), contentPadding = screenPadding(tabBar = false),
        verticalArrangement = Arrangement.spacedBy(14.dp)) {
        item {
            Row(Modifier.clip(CircleShape).clickable(onClick = onBack).padding(end = 12.dp, top = 6.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Glyph(Glyphs.chevronLeft, size = 24.dp)
                Text("Back", color = Color.White, fontSize = 15.sp)
            }
        }
        val t = d
        if (t == null) {
            item { LoadState(error) { reload++ } }
            return@LazyColumn
        }
        item { TxHead(t) }
        item {
            Glass {
                val type = session.meta?.types?.firstOrNull { it.value == t.type }?.label ?: t.type
                Field("Category", when {
                    t.category.isEmpty() && t.internal -> "Own transfer"
                    t.category.isEmpty() -> "Uncategorized"
                    t.categoryOrigin == "ai" -> t.category + " (AI suggestion: confirm it on the web)"
                    else -> t.category
                })
                Field("Account", t.account + if (t.cardLast4.isNotEmpty()) " · card •${t.cardLast4}" else "")
                Field("Kind", type + if (t.internal) " · own transfer, not counted" else "")
                Field("Status", statusLabel(t.status))
                if (t.merchant.isNotEmpty() && t.counterparty.isNotEmpty()) Field("Other party", t.counterparty)
                Field("Seen in", t.sources)
            }
        }
        if (t.original != null || t.gel != null || t.own != null) {
            item {
                Glass {
                    t.original?.let { Field("Charged", Money.format(it, t.originalCurrency)) }
                    t.gel?.let { Field("In GEL", Money.format(it)) }
                    t.own?.let { Field("Your part", Money.format(it, t.currency)) }
                }
            }
        }
        if (t.note.isNotEmpty() || t.tags.isNotEmpty() || t.description.isNotEmpty()) {
            item {
                Glass {
                    if (t.note.isNotEmpty()) Field("Note", t.note)
                    if (t.tags.isNotEmpty()) Field("Tags", t.tags.joinToString("  ") { "#" + it.name })
                    if (t.description.isNotEmpty()) Field("Bank's text", t.description)
                }
            }
        }
        if (t.splits.isNotEmpty()) {
            item {
                Glass {
                    Eyebrow("Split into")
                    for (s in t.splits) {
                        InfoRow(s.category, "", leading = { CategoryBadge(s.icon, s.color, 28.dp) },
                            trailing = { Text(Money.format(s.amount, t.currency), color = Color.White, fontSize = 14.sp) })
                    }
                }
            }
        }
        if (t.shares.isNotEmpty()) {
            item {
                Glass {
                    Eyebrow("Owed by")
                    for (s in t.shares) {
                        InfoRow(s.person, s.status, trailing = { Text(Money.format(s.amount, t.currency), color = Color.White, fontSize = 14.sp) })
                    }
                }
            }
        }
    }
}

@Composable
private fun TxHead(t: TxDetail) {
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        CategoryBadge(t.icon, t.color, 60.dp)
        Text(t.payee, color = Color.White, fontSize = 20.sp, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Amount(t.amount, t.currency, fontSize = 30.sp, missing = t.amountMissing)
        Text(longTime(t.occurredAt), color = Palette.text2, fontSize = 14.sp)
    }
}

@Composable
private fun Field(label: String, value: String) {
    Column(Modifier.fillMaxWidth()) {
        Text(label, color = Palette.text3, fontSize = 12.sp)
        Text(value, color = Color.White, fontSize = 15.sp)
    }
}

private fun statusLabel(s: String): String = when (s) {
    "pending" -> "Pending: confirmed by the next statement"
    "confirmed" -> "Confirmed by a statement"
    "missing" -> "Seen without an amount"
    "declined" -> "Declined"
    "not_in_statement" -> "Never reached a statement"
    else -> s
}

/** "Monday, 12 October 2026 · 14:05". */
private fun longTime(s: String): String {
    val t = parseTime(s) ?: return s
    val day = t.format(DateTimeFormatter.ofPattern("EEEE, d MMMM yyyy", Locale.ENGLISH))
    val clock = clock(s)
    return if (clock.isEmpty()) day else "$day · $clock"
}
