package ge.tuxa.finance.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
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
import ge.tuxa.finance.net.BankCard
import ge.tuxa.finance.net.BudgetsPage
import ge.tuxa.finance.net.Goal
import ge.tuxa.finance.net.GoalsPage
import ge.tuxa.finance.net.Item
import ge.tuxa.finance.net.NetWorthPage
import ge.tuxa.finance.net.OwedPage
import ge.tuxa.finance.net.OwedShare
import ge.tuxa.finance.net.Recurring
import ge.tuxa.finance.net.ReportPage
import ge.tuxa.finance.net.SubscriptionsPage
import ge.tuxa.finance.net.TxQuery
import java.time.LocalDate

// Budgets, net worth and cash, subscriptions, what people owe, goals, and
// the monthly report: the web's money pages.

// ---------- Budgets ----------

@Composable
fun BudgetsScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<BudgetsPage>("/api/v1/budgets") }
    val send = rememberSend(session)
    var editing by remember { mutableStateOf(false) }
    val limits = remember { mutableStateMapOf<Long, String>() }
    PageScreen(state, "Budgets", state.data?.let { "${it.month} budgets" } ?: "Budgets") { b ->
        val budgeted = b.lines.filter { it.limit > 0 }.sortedByDescending { it.percent }
        item {
            Glass {
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Stat("Spent", Money.formatShort(b.spent), Modifier.weight(1f))
                    Stat("Of budgets", Money.formatShort(b.limit), Modifier.weight(1f))
                    Stat("Days left", b.daysLeft.toString(), Modifier.weight(1f))
                }
                if (b.limit > 0) {
                    BudgetBar(b.spent, b.limit, if (b.limit > 0) b.spent * 100 / b.limit else 0)
                    Text("At an even pace you'd have spent ${Money.formatShort(b.pace)} by today: " +
                        if (b.spent > b.pace) "${Money.formatShort(b.spent - b.pace)} ahead of it." else "${Money.formatShort(b.pace - b.spent)} under it.",
                        color = if (b.spent > b.pace) Palette.orange else Palette.text2, fontSize = 13.sp)
                }
                ButtonRow {
                    if (editing) {
                        PrimaryButton("Save budgets", {
                            editing = false
                            send("/api/v1/budgets", b.lines.map { "limit_${it.categoryId}" to (limits[it.categoryId] ?: "") }) { state.reload() }
                        })
                        GhostButton("Cancel", { editing = false })
                    } else {
                        GhostButton("Change budgets", {
                            limits.clear()
                            b.lines.forEach { limits[it.categoryId] = if (it.limit > 0) formAmount(it.limit) else "" }
                            editing = true
                        })
                    }
                }
            }
        }
        if (editing) {
            item {
                Glass {
                    Eyebrow("Monthly limit per category")
                    Text("Empty means no budget. The average is over the last ${plural(b.averageMonths, "full month")}.", color = Palette.text3, fontSize = 12.sp)
                    for (l in b.lines) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            CategoryBadge(l.icon, l.color, 28.dp)
                            Column(Modifier.weight(1f)) {
                                Text(l.name, color = Color.White, fontSize = 14.sp, maxLines = 1)
                                Text("avg ${Money.formatShort(l.average)} · last month ${Money.formatShort(l.lastMonth)}", color = Palette.text3, fontSize = 11.sp)
                            }
                            TextInput(limits[l.categoryId] ?: "", { limits[l.categoryId] = it }, "₾", Modifier.weight(0.7f), number = true)
                        }
                    }
                }
            }
            return@PageScreen
        }
        if (budgeted.isEmpty()) item {
            Glass { Text("No budgets yet. “Change budgets” suggests amounts from your average spending.", color = Palette.text2, fontSize = 14.sp) }
        }
        if (budgeted.isNotEmpty()) item {
            Glass {
                val month = b.historyMonths.lastOrNull() ?: LocalDate.now().toString().take(7)
                for (l in budgeted) {
                    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp))
                        .clickable { nav.activity(monthQuery(month, "${l.name} · ${monthLabel(month)}").copy(category = l.categoryId.toString())) }
                        .padding(vertical = 6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            CategoryBadge(l.icon, l.color, 28.dp)
                            Text(l.name, color = Color.White, fontSize = 15.sp, modifier = Modifier.weight(1f))
                            Text("${l.percent}%", color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                        }
                        BudgetBar(l.spent, l.limit, l.percent)
                        val left = l.limit - l.spent
                        Text(Money.formatShort(l.spent) + " of " + Money.formatShort(l.limit) +
                            (if (left < 0) " · over by " + Money.formatShort(-left) else " · " + Money.formatShort(left) + " left") +
                            " · last month " + Money.formatShort(l.lastMonth),
                            color = if (left < 0) Palette.red else Palette.text3, fontSize = 12.sp)
                    }
                }
            }
        }
        val unbudgeted = b.lines.filter { it.limit == 0L && it.spent > 0 }
        if (unbudgeted.isNotEmpty()) item {
            Glass {
                Eyebrow("Spent without a budget")
                for (l in unbudgeted) ListRow(l.name, "avg ${Money.formatShort(l.average)}", Money.formatShort(l.spent),
                    leading = { CategoryBadge(l.icon, l.color, 28.dp) })
            }
        }
        if (b.history.isNotEmpty()) item {
            Glass {
                CardHead("The last ${b.historyMonths.size} months")
                for (h in b.history) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        CategoryBadge(h.icon, h.color, 24.dp)
                        Text(h.name, color = Color.White, fontSize = 14.sp, modifier = Modifier.weight(1f))
                        Text("limit " + Money.formatShort(h.limit), color = Palette.text3, fontSize = 12.sp)
                    }
                    BarChart(h.values, Modifier.fillMaxWidth().height(48.dp), avg = h.limit)
                }
                ChartLabels(b.historyMonths.map { monthLabel(it).take(3) })
            }
        }
    }
}

// ---------- Net worth and cash ----------

/** The card colours the dashboard offers (web.cardColors). */
private val cardColors = listOf(
    "#f26722" to "Orange", "#0086c9" to "Sky", "#0a84ff" to "Blue", "#5e5ce6" to "Indigo", "#bf5af2" to "Purple",
    "#ff375f" to "Pink", "#ff453a" to "Red", "#30d158" to "Green", "#00a99d" to "Teal", "#c9a227" to "Gold",
    "#8e8e93" to "Silver", "#3a3a3c" to "Graphite", "#f2f2f7" to "White", "#1c1c1e" to "Black",
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun NetWorthScreen(session: DashboardSession, nav: Nav) {
    var range by remember { mutableStateOf("") }
    val state = rememberPage(session, range) { page<NetWorthPage>("/api/v1/networth", listOf("range" to range)) }
    val send = rememberSend(session)
    var colorFor by remember { mutableStateOf<BankCard?>(null) }
    var editItem by remember { mutableStateOf<Item?>(null) }
    var addItem by remember { mutableStateOf(false) }
    var count by remember { mutableStateOf(false) }
    var spend by remember { mutableStateOf(false) }
    PageScreen(state, "Money", "Net worth", onBack = nav.back) { n ->
        item {
            var picked by remember(n) { mutableIntStateOf(-1) }
            Glass {
                Text(Money.format(n.total), color = Color.White, fontSize = 32.sp, fontWeight = FontWeight.Bold)
                Delta(n.total - n.monthStart, "since ${n.monthLabel}", moreIsWorse = false)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Stat("Assets", Money.formatShort(n.assets), Modifier.weight(1f))
                    Stat("Debts", Money.formatShort(n.debts), Modifier.weight(1f))
                    if (n.owed > 0) Stat("Owed to you", Money.formatShort(n.owed), Modifier.weight(1f))
                }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(n.chart.getOrNull(picked)?.let { shortDate(it.day) + ": " + Money.format(it.total) } ?: "Over time",
                        color = Palette.text2, fontSize = 13.sp, modifier = Modifier.weight(1f))
                    RangePicker(n.range, session.meta) { range = it }
                }
                LineChart(n.chart.map { it.total }, Modifier.fillMaxWidth().height(150.dp)) { picked = it }
                if (n.noRate.isNotEmpty()) Text("No NBG rate yet for ${n.noRate.joinToString()}: counted as 0.", color = Palette.orange, fontSize = 12.sp)
            }
        }
        if (n.cards.isNotEmpty()) item {
            Glass {
                CardHead("Bank accounts")
                LazyRow(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    items(n.cards) { c -> Column(Modifier.clickable { colorFor = c }) { BankCardView(c) } }
                }
                for (c in n.cards) for (l in c.lines) {
                    val name = c.name.ifEmpty { c.bank } + " •${c.number} ${l.currency}"
                    val detail = if (!l.known) "No balance yet" else listOfNotNull(
                        l.source.ifEmpty { null }, l.anchorAt.takeIf { it.isNotEmpty() }?.let { shortDate(it) },
                        if (l.after > 0) "+${plural(l.after, "capture")} since" else null,
                    ).joinToString(" · ")
                    ListRow(name, detail, if (l.known) Money.format(l.balance, l.currency) else "")
                }
                Text("Tap a card to change its colour.", color = Palette.text3, fontSize = 12.sp)
            }
        }
        item {
            Glass {
                CardHead("Cash wallet")
                if (!n.cashOn) {
                    Text("Count your cash once to start: ATM withdrawals then fill the wallet instead of counting as spending, and Sunday counts book what wasn't logged.",
                        color = Palette.text2, fontSize = 14.sp)
                }
                for (c in n.cashCards) for (l in c.lines) ListRow("Cash ${l.currency}", "", Money.format(l.balance, l.currency))
                ButtonRow {
                    GhostButton(if (n.cashOn) "Count cash" else "Start with a count", { count = true })
                    if (n.cashOn) GhostButton("Log cash spending", { spend = true })
                }
            }
        }
        item {
            Glass {
                CardHead("Assets and debts by hand")
                if (n.items.isEmpty()) Text("Another bank's account, a loan, savings elsewhere.", color = Palette.text2, fontSize = 14.sp)
                for (entry in n.items) {
                    ListRow(entry.name, (if (entry.kind == "debt") "Debt" else "Asset") + " · " + shortDate(entry.date) +
                        if (entry.currency != "GEL") " · " + Money.format(entry.gel) else "",
                        (if (entry.kind == "debt") "−" else "") + Money.format(entry.value, entry.currency),
                        valueColor = if (entry.kind == "debt") Palette.red else Color.White) { editItem = entry }
                }
                GhostButton("Add", { addItem = true })
            }
        }
        if (n.monthEnds.isNotEmpty()) item {
            Glass {
                CardHead("At each month's end")
                n.monthEnds.forEachIndexed { i, p ->
                    val prev = n.monthEnds.getOrNull(i + 1)
                    ListRow(shortDate(p.day), prev?.let { (if (p.total >= it.total) "+" else "") + Money.format(p.total - it.total) } ?: "",
                        Money.format(p.total))
                }
            }
        }
    }
    val n = state.data
    colorFor?.let { c ->
        FormDialog("Colour of ${c.name.ifEmpty { c.bank }} •${c.number}", "Close", onConfirm = { colorFor = null }, onDismiss = { colorFor = null }) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for ((hex, _) in cardColors) Swatch(hex, hex.equals(c.color, true)) {
                    colorFor = null
                    send("/api/v1/accounts/${c.id}/color", listOf("color" to hex)) { state.reload() }
                }
            }
            GhostButton("The bank's colour", {
                colorFor = null
                send("/api/v1/accounts/${c.id}/color", listOf("color" to "default")) { state.reload() }
            })
        }
    }
    if (count && n != null) {
        var amount by remember { mutableStateOf("") }
        var ccy by remember { mutableStateOf("GEL") }
        FormDialog("How much cash do you have?", "Save", enabled = amount.isNotBlank(), onDismiss = { count = false }, onConfirm = {
            count = false
            send("/api/v1/cash/count", listOf("amount" to amount, "currency" to ccy)) { state.reload() }
        }) {
            TextInput(amount, { amount = it }, "Amount", number = true)
            CurrencyChoice(n.currencies, ccy) { ccy = it }
            Text("What's missing since the last count is booked as cash spending.", color = Palette.text3, fontSize = 12.sp)
        }
    }
    if (spend && n != null) {
        var amount by remember { mutableStateOf("") }
        var ccy by remember { mutableStateOf("GEL") }
        var cat by remember { mutableStateOf(0L) }
        var what by remember { mutableStateOf("") }
        FormDialog("Cash spending", "Log", enabled = amount.isNotBlank(), onDismiss = { spend = false }, onConfirm = {
            spend = false
            send("/api/v1/cash/expense", listOf("amount" to amount, "currency" to ccy, "category" to if (cat > 0) cat.toString() else "",
                "description" to what)) { state.reload() }
        }) {
            TextInput(amount, { amount = it }, "Amount", number = true)
            CurrencyChoice(n.currencies, ccy) { ccy = it }
            CategoryPicker(session.meta?.categories.orEmpty(), cat, { cat = it }, kind = "expense")
            TextInput(what, { what = it }, "What for")
        }
    }
    if (addItem && n != null) {
        var name by remember { mutableStateOf("") }
        var kind by remember { mutableStateOf("asset") }
        var ccy by remember { mutableStateOf("GEL") }
        var value by remember { mutableStateOf("") }
        var date by remember { mutableStateOf(n.today) }
        FormDialog("Add an asset or debt", "Add", enabled = name.isNotBlank() && value.isNotBlank(), onDismiss = { addItem = false }, onConfirm = {
            addItem = false
            send("/api/v1/networth/items", listOf("name" to name, "kind" to kind, "currency" to ccy, "value" to value, "date" to date)) { state.reload() }
        }) {
            Choices(listOf("asset" to "Asset", "debt" to "Debt"), kind) { kind = it }
            TextInput(name, { name = it }, "Name")
            TextInput(value, { value = it }, if (kind == "debt") "What's owed" else "Value", number = true)
            CurrencyChoice(n.currencies, ccy) { ccy = it }
            TextInput(date, { date = it }, "As of", placeholder = "2026-10-31")
        }
    }
    editItem?.let { it ->
        var value by remember(it) { mutableStateOf(formAmount(it.value)) }
        var date by remember(it) { mutableStateOf(n?.today ?: "") }
        var remove by remember(it) { mutableStateOf(false) }
        if (remove) {
            ConfirmDialog("Remove ${it.name}?", "Its history goes too.", "Remove", onConfirm = {
                editItem = null
                send("/api/v1/networth/items/${it.id}/delete", emptyList()) { state.reload() }
            }, onDismiss = { remove = false })
        } else {
            FormDialog(it.name, "Update", enabled = value.isNotBlank(), onDismiss = { editItem = null }, onConfirm = {
                editItem = null
                send("/api/v1/networth/items/${it.id}/value", listOf("value" to value, "date" to date)) { state.reload() }
            }) {
                TextInput(value, { v -> value = v }, "Value, ${it.currency}", number = true)
                TextInput(date, { d -> date = d }, "As of", placeholder = "2026-10-31")
                for (p in it.values.takeLast(6).reversed()) Text(shortDate(p.day) + ": " + Money.format(p.total, it.currency), color = Palette.text3, fontSize = 12.sp)
                GhostButton("Remove", { remove = true }, color = Palette.red)
            }
        }
    }
}

// ---------- Subscriptions ----------

@Composable
fun SubscriptionsScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<SubscriptionsPage>("/api/v1/subscriptions") }
    val send = rememberSend(session)
    val status = { r: Recurring, s: String -> send("/api/v1/subscriptions/${r.id}", listOf("status" to s)) { state.reload() } }
    var open by remember { mutableStateOf<Recurring?>(null) }
    PageScreen(state, "Money", "Subscriptions", onBack = nav.back) { s ->
        item {
            Glass {
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Stat("A month", Money.formatShort(s.monthly), Modifier.weight(1f))
                    Stat("A year", Money.formatShort(s.monthly * 12), Modifier.weight(1f))
                }
                s.confirmed.firstOrNull { it.id == s.nextId }?.let {
                    Text("Next: ${it.name}, ${inDays(it.daysUntil)}", color = Palette.text2, fontSize = 13.sp)
                }
            }
        }
        item {
            Glass {
                CardHead("Confirmed")
                if (s.confirmed.isEmpty()) Text("Nothing confirmed yet. Confirm the suggestions below to get reminders before each charge.",
                    color = Palette.text2, fontSize = 14.sp)
                for (r in s.confirmed) RecurringRow(r) { open = r }
            }
        }
        if (s.candidates.isNotEmpty()) item {
            Glass {
                CardHead("Suggestions")
                Text("Charges that came back regularly.", color = Palette.text3, fontSize = 12.sp)
                for (r in s.candidates) {
                    RecurringRow(r) { open = r }
                    ButtonRow {
                        GhostButton("Confirm", { status(r, "confirmed") })
                        GhostButton("Dismiss", { status(r, "dismissed") }, color = Palette.text2)
                    }
                }
            }
        }
        if (s.dismissed.isNotEmpty()) item {
            Glass {
                CardHead("Dismissed")
                for (r in s.dismissed) RecurringRow(r) { open = r }
            }
        }
    }
    open?.let { r ->
        FormDialog(r.name, "Close", onConfirm = { open = null }, onDismiss = { open = null }) {
            Field("Charge", (if (r.varies) "about " else "") + Money.format(r.amount, r.currency) + " " + r.period)
            Field("Seen", "${plural(r.charges, "time")}, ${shortDate(r.firstSeen)} – ${shortDate(r.lastSeen)}")
            if (r.nextExpected.isNotEmpty()) Field("Next", shortDate(r.nextExpected) + " (" + inDays(r.daysUntil) + ")")
            ButtonRow {
                if (r.status != "confirmed") GhostButton("Confirm", { open = null; status(r, "confirmed") })
                if (r.status != "dismissed") GhostButton("Dismiss", { open = null; status(r, "dismissed") }, color = Palette.text2)
                if (r.status != "candidate") GhostButton("Back to suggestions", { open = null; status(r, "candidate") }, color = Palette.text2)
                if (r.merchantId > 0) GhostButton("Its payments", { open = null; nav.open(Route.Merchant(r.merchantId)) })
            }
        }
    }
}

@Composable
private fun RecurringRow(r: Recurring, onClick: () -> Unit) {
    ListRow(r.name, r.period.replaceFirstChar { it.uppercase() } + (if (r.nextExpected.isNotEmpty()) " · next ${inDays(r.daysUntil)}" else ""),
        (if (r.varies) "≈ " else "") + Money.format(r.amount, r.currency), leading = { CategoryBadge(r.icon, r.color, 32.dp) }, onClick = onClick)
}

/** "today", "in 3 days", "due 2 days ago" (web.inDays). */
fun inDays(d: Int): String = when {
    d == 0 -> "today"
    d == 1 -> "tomorrow"
    d > 1 -> "in ${plural(d, "day")}"
    d == -1 -> "due yesterday"
    else -> "due ${plural(-d, "day")} ago"
}

// ---------- Owed to you ----------

@Composable
fun OwedScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<OwedPage>("/api/v1/owed") }
    val send = rememberSend(session)
    val picked = remember { mutableStateListOf<Long>() }
    var share by remember { mutableStateOf<OwedShare?>(null) }
    PageScreen(state, "Money", "Owed to you", onBack = nav.back) { o ->
        item {
            Glass {
                Stat("People owe you", Money.format(o.total))
                Text("Add a share in a payment's editor: only your part counts as spending.", color = Palette.text3, fontSize = 12.sp)
            }
        }
        for (p in o.people) {
            item(key = p.person) {
                Glass {
                    CardHead(p.person)
                    Text("Owes ${Money.format(p.gel)}", color = Palette.text2, fontSize = 14.sp)
                    for (s in p.shares) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Checkbox(s.id in picked, { on -> if (on) picked.add(s.id) else picked.remove(s.id) },
                                colors = CheckboxDefaults.colors(checkedColor = Color.White, checkmarkColor = Color.Black, uncheckedColor = Palette.text2))
                            Column(Modifier.weight(1f).clickable { share = s }) {
                                Text(s.payee.ifEmpty { "Payment" }, color = Color.White, fontSize = 14.sp)
                                Text(shortDate(s.occurredAt) + " · of " + Money.format(-s.payment, s.currency), color = Palette.text3, fontSize = 12.sp)
                            }
                            Text(Money.format(s.amount, s.currency), color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                        }
                    }
                    val ids = p.shares.map { it.id }.filter { it in picked }
                    if (p.candidates.isNotEmpty()) {
                        Eyebrow("Paid back by")
                        for (c in p.candidates) {
                            val covers = c.covers.isNotEmpty()
                            ListRow(c.payee, shortDate(c.occurredAt) + " · " + c.account + (if (c.nameMatch) " · their name" else "") +
                                (if (covers) " · covers ${plural(c.covers.size, "share")} exactly" else ""),
                                Money.format(c.amount, c.currency), valueColor = Palette.green) {
                                val settle = ids.ifEmpty { c.covers }
                                if (settle.isEmpty()) session.flash = "Tick the shares this paid back first."
                                else send("/api/v1/owed/settle", settle.map { "ids" to it.toString() } + ("repayment" to c.id.toString())) {
                                    picked.clear(); state.reload()
                                }
                            }
                        }
                        Text("Tick the shares, then tap the payment that paid them back.", color = Palette.text3, fontSize = 12.sp)
                    }
                    if (o.walletOn && ids.isNotEmpty()) GhostButton("Paid back in cash", {
                        send("/api/v1/owed/cash", ids.map { "ids" to it.toString() }) { picked.clear(); state.reload() }
                    })
                }
            }
        }
        if (o.people.isEmpty()) item { Glass { Text("Nobody owes you anything.", color = Palette.text2, fontSize = 14.sp) } }
        if (o.settled.isNotEmpty()) item {
            Glass {
                CardHead("Settled")
                for (s in o.settled) {
                    ListRow(s.person + " · " + s.payee, (if (s.status == "forgiven") "Forgiven" else if (s.inCash) "Paid back in cash" else "Paid back") +
                        if (s.settledAt.isNotEmpty()) " · " + shortDate(s.settledAt) else "", Money.format(s.amount, s.currency)) { share = s }
                }
            }
        }
    }
    share?.let { s ->
        FormDialog("${s.person}: ${Money.format(s.amount, s.currency)}", "Close", onConfirm = { share = null }, onDismiss = { share = null }) {
            Text("${s.payee} on ${shortDate(s.occurredAt)}", color = Palette.text2, fontSize = 14.sp)
            ButtonRow {
                GhostButton("The payment", { share = null; nav.open(Route.Transaction(s.transactionId)) })
                if (s.status == "open") GhostButton("Forgive", { share = null; send("/api/v1/shares/${s.id}/forgive", emptyList()) { state.reload() } })
                else GhostButton("Owes it again", { share = null; send("/api/v1/shares/${s.id}/reopen", emptyList()) { state.reload() } })
                GhostButton("Remove", { share = null; send("/api/v1/shares/${s.id}/remove", emptyList()) { state.reload() } }, color = Palette.red)
            }
            if (s.status == "open") Text("Forgiving it makes their part your spending.", color = Palette.text3, fontSize = 12.sp)
        }
    }
}

// ---------- Goals ----------

@Composable
fun GoalsScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<GoalsPage>("/api/v1/goals") }
    val send = rememberSend(session)
    var editing by remember { mutableStateOf<Goal?>(null) }
    var adding by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf<Goal?>(null) }
    PageScreen(state, "Money", "Goals", onBack = nav.back) { g ->
        item { PrimaryButton("New goal", { adding = true }, Modifier.fillMaxWidth()) }
        if (g.goals.isEmpty()) item {
            Glass { Text("No goals yet. A goal follows the balances of the accounts you link to it.", color = Palette.text2, fontSize = 14.sp) }
        }
        items(g.goals, key = { it.id }) { goal -> GoalCard(goal, g) {
            ButtonRow {
                GhostButton("Change", { editing = goal })
                GhostButton("Archive", { send("/api/v1/goals/${goal.id}/archive", emptyList()) { state.reload() } }, color = Palette.text2)
            }
        } }
        if (g.archived.isNotEmpty()) {
            item { SectionLabel("Archived") }
            items(g.archived, key = { it.id }) { goal -> GoalCard(goal, g) {
                ButtonRow {
                    GhostButton("Restore", { send("/api/v1/goals/${goal.id}/restore", emptyList()) { state.reload() } })
                    GhostButton("Delete", { deleting = goal }, color = Palette.red)
                }
            } }
        }
    }
    val g = state.data
    if (g != null && (adding || editing != null)) {
        val goal = editing
        GoalDialog(g, goal, onDismiss = { adding = false; editing = null }) { fields ->
            adding = false
            editing = null
            send(if (goal == null) "/api/v1/goals" else "/api/v1/goals/${goal.id}", fields) { state.reload() }
        }
    }
    deleting?.let { goal ->
        ConfirmDialog("Delete ${goal.name}?", "The goal goes; the accounts it followed don't change.", "Delete",
            onConfirm = { send("/api/v1/goals/${goal.id}/delete", emptyList()) { state.reload() } }, onDismiss = { deleting = null })
    }
}

@Composable
private fun GoalCard(goal: Goal, page: GoalsPage, actions: @Composable () -> Unit) {
    Glass {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(goal.name, color = Color.White, fontSize = 17.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
            Text("${goal.percent}%", color = Color.White, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
        }
        BudgetBar(goal.current, goal.target, 0)
        Text(Money.format(goal.current, goal.currency) + " of " + Money.format(goal.target, goal.currency) +
            if (!goal.reached) " · " + Money.format(goal.left, goal.currency) + " to go" else " · reached",
            color = Palette.text2, fontSize = 13.sp)
        val status = when (goal.status) {
            "reached" -> "Reached" to Palette.green
            "on track" -> "On track" to Palette.green
            "behind" -> "Behind" to Palette.orange
            else -> null
        }
        val facts = listOfNotNull(
            status?.first,
            if (goal.targetDate.isNotEmpty()) "by ${shortDate(goal.targetDate)}" + if (goal.daysLeft >= 0) " (${plural(goal.daysLeft, "day")})" else "" else null,
            if (goal.perMonth > 0 && !goal.reached) Money.formatShort(goal.perMonth) + " a month needed" else null,
            if (goal.pace > 0) "saving ${Money.formatShort(goal.pace)} a month" else null,
            if (goal.eta.isNotEmpty() && !goal.reached) "at this pace: ${shortDate(goal.eta)}" else null,
        )
        Text(facts.joinToString(" · "), color = status?.second ?: Palette.text3, fontSize = 12.sp)
        if (goal.chart.values.size > 1) {
            LineChart(goal.chart.values, Modifier.fillMaxWidth().height(110.dp), goal.chart.plan, goal.chart.target)
        }
        val follows = page.links.filter { it.value in goal.links }.joinToString { it.label }
        if (follows.isNotEmpty()) Text("Follows $follows", color = Palette.text3, fontSize = 12.sp)
        if (goal.noRate) Text("A linked balance has no exchange rate yet: counted as 0.", color = Palette.orange, fontSize = 12.sp)
        actions()
    }
}

@Composable
private fun GoalDialog(page: GoalsPage, goal: Goal?, onDismiss: () -> Unit, onSave: (List<Pair<String, String>>) -> Unit) {
    var name by remember { mutableStateOf(goal?.name ?: "") }
    var target by remember { mutableStateOf(goal?.let { formAmount(it.target) } ?: "") }
    var ccy by remember { mutableStateOf(goal?.currency ?: "GEL") }
    var start by remember { mutableStateOf(goal?.startDate ?: page.today) }
    var by by remember { mutableStateOf(goal?.targetDate ?: "") }
    val links = remember { mutableStateListOf<String>().apply { addAll(goal?.links.orEmpty()) } }
    FormDialog(if (goal == null) "New goal" else goal.name, "Save", enabled = name.isNotBlank() && target.isNotBlank() && links.isNotEmpty(),
        onDismiss = onDismiss, onConfirm = {
            onSave(listOf("name" to name, "target" to target, "currency" to ccy, "start_date" to start, "target_date" to by) + links.map { "link" to it })
        }) {
        TextInput(name, { name = it }, "Name")
        TextInput(target, { target = it }, "Target", number = true)
        CurrencyChoice(page.currencies, ccy) { ccy = it }
        TextInput(start, { start = it }, "Counts from", placeholder = "2026-10-31")
        TextInput(by, { by = it }, "Target date (optional)", placeholder = "2027-06-30")
        Eyebrow("Follows")
        for (l in page.links) {
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.clickable { if (l.value in links) links.remove(l.value) else links.add(l.value) }) {
                Checkbox(l.value in links, { on -> if (on) links.add(l.value) else links.remove(l.value) },
                    colors = CheckboxDefaults.colors(checkedColor = Color.White, checkmarkColor = Color.Black, uncheckedColor = Palette.text2))
                Text(l.label, color = Color.White, fontSize = 14.sp)
            }
        }
    }
}

// ---------- The monthly report ----------

@Composable
fun ReportScreen(session: DashboardSession, start: String, nav: Nav) {
    var month by remember { mutableStateOf(start) }
    val state = rememberPage(session, month) { page<ReportPage>("/api/v1/reports/$month") }
    PageScreen(state, "Report" + if (state.data?.partial == true) " · so far" else "", monthLabel(month), onBack = nav.back) { r ->
        item {
            ButtonRow {
                if (r.prev.isNotEmpty()) GhostButton("‹ " + monthLabel(r.prev), { month = r.prev })
                if (r.next.isNotEmpty()) GhostButton(monthLabel(r.next) + " ›", { month = r.next })
            }
        }
        item {
            Glass {
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Stat("Spent", Money.formatShort(r.totals.spending), Modifier.weight(1f))
                    Stat("Income", Money.formatShort(r.totals.income), Modifier.weight(1f), Palette.green)
                    if (r.hasIncome) Stat("Saved", "${r.savedPct}%", Modifier.weight(1f), if (r.saved < 0) Palette.red else Palette.green)
                }
                Delta(r.totals.spending - r.prevTotals.spending, "vs ${r.prevLabel}")
                r.yearAgo?.let { Delta(r.totals.spending - it, "vs a year before") }
                if (r.avgMonths > 0) Delta(r.totals.spending - r.avg, "vs the ${plural(r.avgMonths, "month")} average")
                if (r.hasIncome) Text("Saved " + Money.format(r.saved), color = Palette.text2, fontSize = 13.sp)
            }
        }
        item {
            Glass {
                CardHead("By category")
                for (c in r.categories) {
                    ListRow(c.name, "${c.share}% · ${plural(c.count, "payment")}" + if (c.hasPrev) " · ${Money.formatShort(c.prev)} the month before" else "",
                        Money.format(c.amount), leading = { CategoryBadge(c.icon, c.color, 30.dp) }) {
                        nav.activity(monthQuery(r.month, "${c.name} · ${monthLabel(r.month)}").copy(
                            category = if (c.categoryId == 0L) "none" else c.categoryId.toString(), kind = "spending"))
                    }
                }
            }
        }
        if (r.days.isNotEmpty()) item {
            var picked by remember(r) { mutableIntStateOf(-1) }
            Glass {
                CardHead("Day by day")
                BarChart(r.days.map { it.amount }, Modifier.fillMaxWidth().height(110.dp), picked) { picked = it }
                r.days.getOrNull(picked)?.let { d ->
                    ListRow(shortDate(d.from), if (d.weekend) "weekend" else "", Money.format(d.amount)) {
                        nav.activity(TxQuery(from = d.from, to = d.from, kind = "spending", label = shortDate(d.from)))
                    }
                }
            }
        }
        if (r.income.isNotEmpty()) item {
            Glass {
                CardHead("Income")
                for (c in r.income) ListRow(c.name, plural(c.count, "payment"), Money.format(c.amount), Palette.green,
                    leading = { CategoryBadge(c.icon, c.color, 30.dp) })
            }
        }
        if (r.merchants.isNotEmpty()) item {
            Glass {
                CardHead("Where it went most")
                for (m in r.merchants) ListRow(m.name, plural(m.count, "payment"), Money.format(m.amount)) { nav.open(Route.Merchant(m.merchantId)) }
            }
        }
        if (r.largest.isNotEmpty()) item {
            Glass {
                CardHead("The biggest payments")
                for (t in r.largest) TxRow(t, onClick = { nav.open(Route.Transaction(t.id)) })
            }
        }
        if (r.budgets.isNotEmpty()) item {
            Glass {
                CardHead("Budgets")
                Text("${r.budgetsKept} of ${r.budgets.size} kept", color = Palette.text2, fontSize = 13.sp)
                for (b in r.budgets) {
                    ListRow(b.name, Money.formatShort(b.spent) + " of " + Money.formatShort(b.limit), "${b.percent}%",
                        if (b.percent > 100) Palette.red else Color.White, leading = { CategoryBadge(b.icon, b.color, 28.dp) })
                }
            }
        }
        if (r.subscriptions.isNotEmpty()) item {
            Glass {
                CardHead("Subscriptions")
                Text(Money.format(r.subsMonthly) + " a month", color = Palette.text2, fontSize = 13.sp)
                for (s in r.subscriptions) ListRow(s.name, s.period, Money.format(s.amount, s.currency))
            }
        }
        if (r.hasNetWorth || r.goals.isNotEmpty() || r.owed.isNotEmpty()) item {
            Glass {
                if (r.hasNetWorth) {
                    CardHead("Net worth")
                    Text(Money.format(r.netWorthStart) + " → " + Money.format(r.netWorthEnd), color = Color.White, fontSize = 15.sp)
                    Delta(r.netWorthEnd - r.netWorthStart, "over the month", moreIsWorse = false)
                }
                for (g in r.goals) ListRow(g.name, g.status.ifEmpty { "no date" }, "${g.percent}%")
                if (r.owed.isNotEmpty()) {
                    Eyebrow("Owed to you · ${Money.format(r.owedTotal)}")
                    for (o in r.owed) ListRow(o.person, "", Money.format(o.gel))
                }
            }
        }
    }
}
