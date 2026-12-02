package ge.tuxa.finance.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.layout.PaddingValues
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
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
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
import kotlinx.coroutines.launch
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.util.Locale

/**
 * Activity: every transaction, newest first, by day; search, quick filters
 * and all of the web's filters; more pages as you scroll. A long press
 * selects payments to recategorize or tag together.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ActivityScreen(session: DashboardSession, nav: Nav) {
    val a = session.activity
    val list = rememberLazyListState()
    var search by remember { mutableStateOf(a.query.q) }
    val selected = remember { mutableStateListOf<Long>() }
    var filters by remember { mutableStateOf(false) }
    var bulkCategory by remember { mutableStateOf(false) }
    var bulkTag by remember { mutableStateOf(false) }
    val send = rememberSend(session)
    val scope = rememberCoroutineScope()

    // Typing searches after a short pause.
    LaunchedEffect(search) {
        if (search == a.query.q) return@LaunchedEffect
        delay(400)
        a.reset(a.query.copy(q = search))
    }
    // A new filter starts at the top; pages load as the end comes into view.
    LaunchedEffect(a.generation) {
        if (search != a.query.q) search = a.query.q
        selected.clear()
        if (a.rows.isEmpty()) list.scrollToItem(0)
        snapshotFlow { nearEnd(list) }.collect { near ->
            while (near && a.page < a.pages && a.error.isEmpty() && nearEnd(list)) {
                loadNext(session)
                withFrameNanos { }
            }
        }
    }

    val today = session.meta?.today?.let { runCatching { LocalDate.parse(it) }.getOrNull() } ?: LocalDate.now()
    Box(Modifier.fillMaxSize()) {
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
                item { QuickFilters(a.query, today, onFilters = { filters = true }) { a.reset(it.copy(q = a.query.q)) } }
                item {
                    val shown = if (a.page == 0 && a.loading) "" else plural(a.total, "transaction") +
                        if (selected.isEmpty() && a.total > 0) " · long-press to select" else ""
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
                    item(key = t.id) {
                        val on = t.id in selected
                        val toggle = { if (on) selected.remove(t.id) else selected.add(t.id) }
                        TxRow(t, selected = on, onLongClick = { toggle() }) {
                            if (selected.isNotEmpty()) toggle() else nav.open(Route.Transaction(t.id))
                        }
                    }
                }
                item {
                    when {
                        a.error.isNotEmpty() -> LoadState(a.error) { a.reset(a.query) }
                        a.loading -> LoadState("", skeleton = false) {}
                        a.rows.isEmpty() && a.page > 0 -> Text("Nothing matches.", color = Palette.text2, fontSize = 14.sp,
                            modifier = Modifier.padding(4.dp))
                    }
                }
            }
        }
        if (selected.isNotEmpty()) {
            Row(
                Modifier.align(Alignment.BottomCenter).windowInsetsPadding(WindowInsets.navigationBars).padding(start = 12.dp, end = 12.dp, bottom = 92.dp)
                    .fillMaxWidth().clip(RoundedCornerShape(20.dp)).background(Palette.barGlass).border(1.dp, Palette.edge, RoundedCornerShape(20.dp))
                    .padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text("${selected.size} selected", color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                GhostButton("Category", { bulkCategory = true })
                GhostButton("Tag", { bulkTag = true })
                Box(Modifier.clip(CircleShape).clickable { selected.clear() }.padding(6.dp)) { Glyph(Glyphs.x, tint = Palette.text2) }
            }
        }
    }

    if (filters) FiltersDialog(session, a.query, onDismiss = { filters = false }) { q -> filters = false; a.reset(q) }
    if (bulkCategory) {
        var cat by remember { mutableStateOf(0L) }
        var learn by remember { mutableStateOf(true) }
        FormDialog("Category for ${plural(selected.size, "payment")}", "Change", enabled = cat > 0, onDismiss = { bulkCategory = false }, onConfirm = {
            bulkCategory = false
            send("/api/v1/transactions/bulk", selected.map { "ids" to it.toString() } + listOf("bulk_category" to cat.toString()) +
                (if (learn) listOf("bulk_apply" to "on") else emptyList())) { a.reset(a.query) }
        }) {
            CategoryPicker(session.meta?.categories.orEmpty(), cat, { cat = it })
            SwitchRow("Use it for their merchants", "Later payments from the same merchants get it too", learn) { learn = it }
        }
    }
    if (bulkTag) {
        var name by remember { mutableStateOf("") }
        var remove by remember { mutableStateOf(false) }
        FormDialog("Tag ${plural(selected.size, "payment")}", if (remove) "Take it off" else "Tag", enabled = name.isNotBlank(),
            onDismiss = { bulkTag = false }, onConfirm = {
                bulkTag = false
                send("/api/v1/transactions/bulk-tag", selected.map { "ids" to it.toString() } +
                    listOf("bulk_tag" to name, "tag_action" to if (remove) "remove" else "add")) {
                    a.reset(a.query)
                    scope.launch { session.refreshMeta() }
                }
            }) {
            Choices(listOf("add" to "Add a tag", "remove" to "Take a tag off"), if (remove) "remove" else "add") { remove = it == "remove" }
            TextInput(name, { name = it }, "Tag")
            TagSuggestions(session, name) { name = it }
        }
    }
}

/** Known tags matching what's typed, to tap instead. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TagSuggestions(session: DashboardSession, typed: String, onPick: (String) -> Unit) {
    val tags = session.meta?.tags.orEmpty().filter { typed.isBlank() || it.name.contains(typed.trim(), ignoreCase = true) }.take(12)
    if (tags.isEmpty()) return
    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        for (t in tags) {
            Box(Modifier.clip(CircleShape).background(Palette.glass2).clickable { onPick(t.name) }.padding(horizontal = 10.dp, vertical = 6.dp)) {
                Text("#" + t.name, color = Color.White, fontSize = 13.sp)
            }
        }
    }
}

fun nearEnd(list: LazyListState): Boolean {
    val info = list.layoutInfo
    val last = info.visibleItemsInfo.lastOrNull()?.index ?: -1
    return last >= info.totalItemsCount - 10
}

/** Loads a list's next page (Activity's unless [a] is another), unless the filter changed meanwhile. */
suspend fun loadNext(session: DashboardSession, a: ActivityState = session.activity) {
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

/** The web's quick links, a button for every filter, and the filter another screen opened Activity with. */
@Composable
private fun QuickFilters(q: TxQuery, today: LocalDate, onFilters: () -> Unit, onPick: (TxQuery) -> Unit) {
    val month = today.withDayOfMonth(1)
    val options = listOf(
        "All" to TxQuery(),
        "This month" to TxQuery(from = month.toString()),
        "Last month" to TxQuery(from = month.minusMonths(1).toString(), to = month.minusDays(1).toString()),
        "Uncategorized" to TxQuery(category = "none", internal = "no"),
        "Own transfers" to TxQuery(internal = "yes"),
    )
    val bare = q.copy(q = "")
    val quick = q.label.isEmpty() && options.any { it.second == bare }
    // The row runs to the screen's edges, so a chip slides off the glass rather than being cut at the margin.
    LazyRow(Modifier.bleed(16.dp), contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        item { Chip("Filters", on = !quick && q.label.isEmpty() && bare != TxQuery(), onClick = onFilters) }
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

/** Every filter of the web's Transactions page. */
@Composable
private fun FiltersDialog(session: DashboardSession, q: TxQuery, onDismiss: () -> Unit, onApply: (TxQuery) -> Unit) {
    val meta = session.meta
    var f by remember { mutableStateOf(q.copy(label = "")) }
    FormDialog("Filters", "Show", onConfirm = { onApply(f) }, onDismiss = onDismiss) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            TextInput(f.from, { f = f.copy(from = it) }, "From", Modifier.weight(1f), placeholder = "2026-01-31")
            TextInput(f.to, { f = f.copy(to = it) }, "To", Modifier.weight(1f), placeholder = "2026-12-31")
        }
        val accounts = listOf("" to "Any account") + meta?.accounts.orEmpty().map { it.id.toString() to (it.name.ifEmpty { it.bank }) + " •${it.number} ${it.currency}" }
        Picker("Account", accounts, accounts.firstOrNull { it.first == f.account }, { it.second }, { f = f.copy(account = it.first) })
        val cats = listOf("" to "Any category", "none" to "Uncategorized") + meta?.categories.orEmpty().map { it.id.toString() to it.name }
        Picker("Category", cats, cats.firstOrNull { it.first == f.category }, { it.second }, { f = f.copy(category = it.first, cats = "") })
        val tags = listOf("" to "Any tag") + meta?.tags.orEmpty().map { it.id.toString() to "#" + it.name }
        Picker("Tag", tags, tags.firstOrNull { it.first == f.tag }, { it.second }, { f = f.copy(tag = it.first) })
        val statuses = listOf("" to "Any status") + meta?.statuses.orEmpty().map { it to statusLabel(it) }
        Picker("Status", statuses, statuses.firstOrNull { it.first == f.status }, { it.second }, { f = f.copy(status = it.first) })
        Eyebrow("Counts as")
        Choices(listOf("" to "Anything", "spending" to "Spending", "income" to "Income"), f.kind) { f = f.copy(kind = it) }
        Eyebrow("Own transfers")
        Choices(listOf("" to "Included", "no" to "Left out", "yes" to "Only them"), f.internal) { f = f.copy(internal = it) }
        if (f.merchant.isNotEmpty()) Text("Also filtered to one merchant.", color = Palette.text3, fontSize = 12.sp)
    }
}

// ---------- One transaction ----------

/** A transaction: its details, and everything the web's editor changes. */
@Composable
fun TransactionScreen(session: DashboardSession, id: Long, nav: Nav) {
    var d by remember { mutableStateOf<TxDetail?>(null) }
    var error by remember { mutableStateOf("") }
    var reload by remember { mutableIntStateOf(0) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(id, reload) {
        error = ""
        session.call({ error = it }) { transaction(id) }?.let { d = it }
    }
    /** Sends one of the editor's forms; the answer is the transaction as it is now. */
    val edit = { path: String, fields: List<Pair<String, String>>, done: String ->
        scope.launch {
            session.call({ session.flash = it }) { form<TxDetail>("/api/v1/transactions/$id$path", fields) }?.let {
                d = it
                if (done.isNotEmpty()) session.flash = done
                session.activity.reset(session.activity.query) // Activity shows the change when you go back
            }
        }
        Unit
    }

    LazyColumn(Modifier.fillMaxSize().background(Palette.bg), contentPadding = screenPadding(tabBar = false),
        verticalArrangement = Arrangement.spacedBy(14.dp)) {
        item { BackLink(nav.back) }
        val t = d
        if (t == null) {
            item { LoadState(error) { reload++ } }
            return@LazyColumn
        }
        item { TxHead(t) }
        item { EditCard(session, t) { fields -> edit("", fields, "Saved.") } }
        item {
            Glass {
                val type = session.meta?.types?.firstOrNull { it.value == t.type }?.label ?: t.type
                Field("Account", t.account + if (t.cardLast4.isNotEmpty()) " · card •${t.cardLast4}" else "")
                Field("Kind", type + if (t.internal) " · own transfer, not counted" else "")
                Field("Status", statusLabel(t.status))
                if (t.merchant.isNotEmpty() && t.counterparty.isNotEmpty()) Field("Other party", t.counterparty)
                Field("Seen in", t.sources)
                t.original?.let { Field("Charged", Money.format(it, t.originalCurrency)) }
                t.gel?.let { Field("In GEL", Money.format(it)) }
                t.own?.let { Field("Your part", Money.format(it, t.currency)) }
                if (t.description.isNotEmpty()) Field("Bank's text", t.description)
                if (t.merchantId > 0) GhostButton("Everything at ${t.merchant}", { nav.open(Route.Merchant(t.merchantId)) })
            }
        }
        item { SplitsCard(session, t, edit) }
        item { SharesCard(session, t, edit) }
    }
}

/** The editor: category (and learning it for the merchant), note, tags, own transfer, a missing amount. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun EditCard(session: DashboardSession, t: TxDetail, onSave: (List<Pair<String, String>>) -> Unit) {
    var category by remember(t) { mutableStateOf(t.categoryId) }
    var note by remember(t) { mutableStateOf(t.note) }
    var internal by remember(t) { mutableStateOf(t.internal) }
    var apply by remember(t) { mutableStateOf(true) } // as on the web: a category is remembered unless switched off
    var amount by remember(t) { mutableStateOf("") }
    val tags = remember(t) { mutableStateListOf<String>().apply { addAll(t.tags.map { it.name }) } }
    var newTag by remember(t) { mutableStateOf("") }
    Glass {
        Eyebrow("Edit")
        if (t.amountMissing) {
            TextInput(amount, { amount = it }, "Amount paid, ${t.currency}", number = true, placeholder = "3.50")
            Text("The bank sent no amount for this payment. The statement import confirms it later.", color = Palette.text3, fontSize = 12.sp)
        }
        if (!internal) {
            CategoryPicker(session.meta?.categories.orEmpty(), category, { category = it }, none = true)
            if (t.categoryOrigin == "ai") Text("An AI suggestion: saving it confirms it.", color = Palette.text3, fontSize = 12.sp)
            val payee = if (t.merchantId > 0) t.merchant else t.counterparty
            if (payee.isNotBlank() && category != t.categoryId && category > 0) {
                SwitchRow("Every payment from $payee", "Earlier and later ones get this category too", apply) { apply = it }
            }
        }
        TextInput(note, { note = it }, "Note")
        Eyebrow("Tags")
        if (tags.isNotEmpty()) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                for (tag in tags.toList()) {
                    Row(Modifier.clip(CircleShape).background(Palette.glass2).clickable { tags.remove(tag) }.padding(horizontal = 10.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text("#$tag", color = Color.White, fontSize = 13.sp)
                        Glyph(Glyphs.x, tint = Palette.text2, size = 12.dp)
                    }
                }
            }
        }
        TextInput(newTag, { newTag = it }, "Add tags", placeholder = "trip, wedding")
        if (newTag.isNotBlank()) TagSuggestions(session, newTag) { name -> if (name !in tags) tags.add(name); newTag = "" }
        SwitchRow("Own transfer", "Money moving between your own accounts: not spending or income", internal) { internal = it }
        PrimaryButton("Save", {
            val fields = mutableListOf("note" to note, "tags_shown" to "1", "new_tags" to newTag,
                "category" to (if (category > 0) category.toString() else ""))
            tags.forEach { fields += "tag" to it }
            if (internal) fields += "internal" to "on"
            if (apply) fields += "apply" to "on"
            if (amount.isNotBlank()) fields += "amount" to amount
            onSave(fields)
        }, Modifier.fillMaxWidth())
    }
}

/** Parts of the payment booked to other categories. */
@Composable
private fun SplitsCard(session: DashboardSession, t: TxDetail, edit: (String, List<Pair<String, String>>, String) -> Unit) {
    var category by remember(t) { mutableStateOf(0L) }
    var amount by remember(t) { mutableStateOf("") }
    if (t.internal) return
    Glass {
        Eyebrow("Split across categories")
        if (t.splits.isEmpty()) Text("One payment can count in several categories, e.g. groceries and household from one receipt.",
            color = Palette.text3, fontSize = 13.sp)
        for (s in t.splits) {
            InfoRow(s.category, "", leading = { CategoryBadge(s.icon, s.color, 28.dp) }, trailing = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(Money.format(s.amount, t.currency), color = Color.White, fontSize = 14.sp)
                    Box(Modifier.clip(CircleShape).clickable { edit("/splits/${s.id}/remove", emptyList(), "Part given back to ${t.category.ifEmpty { "the payment" }}.") }
                        .padding(6.dp)) { Glyph(Glyphs.x, tint = Palette.text2, size = 16.dp) }
                }
            })
        }
        CategoryPicker(session.meta?.categories.orEmpty(), category, { category = it }, label = "Book a part to")
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            TextInput(amount, { amount = it }, "Amount, ${t.currency}", Modifier.weight(1f), number = true)
            GhostButton("Split", { edit("/splits", listOf("category" to category.toString(), "amount" to amount), "Split.") },
                enabled = category > 0 && amount.isNotBlank())
        }
    }
}

/** People who owe part of the payment. */
@Composable
private fun SharesCard(session: DashboardSession, t: TxDetail, edit: (String, List<Pair<String, String>>, String) -> Unit) {
    var person by remember(t) { mutableStateOf("") }
    var amount by remember(t) { mutableStateOf("") }
    if (t.amount >= 0) return
    Glass {
        Eyebrow("Someone owes you part of it")
        for (s in t.shares) {
            InfoRow(s.person, s.status, trailing = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(Money.format(s.amount, t.currency), color = Color.White, fontSize = 14.sp)
                    Box(Modifier.clip(CircleShape).clickable { edit("/shares/${s.id}/remove", emptyList(), "Share removed.") }.padding(6.dp)) {
                        Glyph(Glyphs.x, tint = Palette.text2, size = 16.dp)
                    }
                }
            })
        }
        TextInput(person, { person = it }, "Who")
        val people = session.meta?.people.orEmpty().filter { person.isBlank() || it.contains(person, true) }.take(8)
        if (people.isNotEmpty() && people != listOf(person)) {
            Choices(people.map { it to it }, person) { person = it }
        }
        val rest = -t.amount - t.shares.sumOf { it.amount }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            TextInput(amount, { amount = it }, "Their part, ${t.currency}", Modifier.weight(1f), number = true,
                placeholder = if (rest > 0) formAmount(rest / 2) else "")
            GhostButton("Add", { edit("/shares", listOf("person" to person, "amount" to amount.ifBlank { formAmount(rest / 2) }), "Added.") },
                enabled = person.isNotBlank())
        }
        Text("Only your part counts as spending; theirs is owed to you until they pay it back.", color = Palette.text3, fontSize = 12.sp)
    }
}

@Composable
private fun TxHead(t: TxDetail) {
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        CategoryBadge(t.icon, t.color, 60.dp)
        Text(t.payee, color = Color.White, fontSize = 20.sp, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Amount(t.amount, t.currency, fontSize = 30.sp, missing = t.amountMissing)
        Text(longTime(t.occurredAt), color = Palette.text2, fontSize = 14.sp)
        if (t.tags.isNotEmpty()) Text(t.tags.joinToString("  ") { "#" + it.name }, color = Palette.text2, fontSize = 13.sp)
    }
}

@Composable
fun Field(label: String, value: String) {
    Column(Modifier.fillMaxWidth()) {
        Text(label, color = Palette.text3, fontSize = 12.sp)
        Text(value, color = Color.White, fontSize = 15.sp)
    }
}

fun statusLabel(s: String): String = when (s) {
    "pending" -> "Pending: confirmed by the next statement"
    "confirmed" -> "Confirmed by a statement"
    "missing" -> "Seen without an amount"
    "declined" -> "Declined"
    "not_in_statement" -> "Never reached a statement"
    else -> s
}

/** "Monday, 12 October 2026 · 14:05". */
fun longTime(s: String): String {
    val t = parseTime(s) ?: return s
    val day = t.format(DateTimeFormatter.ofPattern("EEEE, d MMMM yyyy", Locale.ENGLISH))
    val clock = clock(s)
    return if (clock.isEmpty()) day else "$day · $clock"
}

/** "12 Oct 2026" for a day or a time. */
fun shortDate(s: String): String {
    val d = dayOf(s) ?: return s
    return d.format(DateTimeFormatter.ofPattern("d MMM yyyy", Locale.ENGLISH))
}
