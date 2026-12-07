package ge.tuxa.finance.ui

import android.graphics.BitmapFactory
import android.net.Uri
import android.provider.OpenableColumns
import android.util.Base64
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.net.ApiException
import ge.tuxa.finance.net.CategoriesPage
import ge.tuxa.finance.net.CategoryRow
import ge.tuxa.finance.net.DevicesPage
import ge.tuxa.finance.work.Updater
import ge.tuxa.finance.net.HealthPage
import ge.tuxa.finance.net.ImportPage
import ge.tuxa.finance.net.RecoveryCodes
import ge.tuxa.finance.net.ReviewMerchant
import ge.tuxa.finance.net.RulesPage
import ge.tuxa.finance.net.SettingsAccount
import ge.tuxa.finance.net.SettingsPage
import ge.tuxa.finance.net.Suggestion
import ge.tuxa.finance.net.TxQuery
import kotlinx.coroutines.launch
import java.io.IOException

// Import, rules, categories, health, devices and settings: the web's data
// and system pages.

// ---------- Import ----------

/** A bank statement (.xlsx): picked here or shared to the app, previewed, then imported. */
@Composable
fun ImportScreen(session: DashboardSession, shared: Uri?, nav: Nav) {
    val state = rememberPage(session) { page<ImportPage>("/api/v1/import") }
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var bank by remember { mutableStateOf("auto") }
    var busy by remember { mutableStateOf(false) }
    var file by remember { mutableStateOf(shared) }
    var answer by remember { mutableStateOf<ImportPage?>(null) }
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri -> if (uri != null) file = uri }

    LaunchedEffect(file, bank) {
        val uri = file ?: return@LaunchedEffect
        busy = true
        answer = null
        answer = session.call({ session.flash = it }) {
            val (name, bytes) = try {
                fileName(context, uri) to (context.contentResolver.openInputStream(uri)?.use { it.readBytes() }
                    ?: throw IOException("the file can't be opened"))
            } catch (e: Exception) {
                throw ApiException(ApiException.Kind.REFUSED, "Couldn't read the file: ${e.message}")
            }
            upload<ImportPage>("/api/v1/import/preview", "file", name, bytes, listOf("bank" to if (bank == "auto") "" else bank))
        }
        busy = false
    }

    PageScreen(state, "Data", "Import", onBack = nav.back) { p ->
        val a = answer
        when {
            busy -> item { LoadState("") {} }
            a?.result != null -> item {
                val r = a.result
                Glass {
                    CardHead("Imported")
                    Text("${r.bank}: ${shortDate(r.periodFrom)} – ${shortDate(r.periodTo)}", color = Palette.text2, fontSize = 14.sp)
                    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Stat("New", r.new.toString(), Modifier.weight(1f))
                        Stat("Confirmed", r.matched.toString(), Modifier.weight(1f))
                        Stat("Already in", r.duplicates.toString(), Modifier.weight(1f))
                    }
                    if (r.failed > 0) Text("${plural(r.failed, "line")} couldn't be read.", color = Palette.orange, fontSize = 13.sp)
                    if (r.uncategorized > 0) GhostButton("${r.uncategorized} uncategorized", {
                        nav.activity(TxQuery(category = "none", internal = "no", label = "Uncategorized"))
                    })
                    if (a.fxNote.isNotEmpty()) Text(a.fxNote, color = Palette.text3, fontSize = 12.sp)
                    GhostButton("Import another", { answer = null; file = null; state.reload() })
                }
            }
            a != null && a.statement != null -> {
                val st = a.statement
                item {
                    Glass {
                        CardHead(st.filename)
                        Text("${st.bank} · ${shortDate(st.periodFrom)} – ${shortDate(st.periodTo)} · ${plural(st.rows, "row")}", color = Palette.text2, fontSize = 14.sp)
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            Stat("New", a.counts.new.toString(), Modifier.weight(1f))
                            Stat("Confirms", a.counts.matches.toString(), Modifier.weight(1f))
                            Stat("Already in", a.counts.duplicate.toString(), Modifier.weight(1f))
                        }
                        if (a.counts.uncategorized > 0) Text("${a.counts.uncategorized} of the new ones have no category yet.", color = Palette.text3, fontSize = 12.sp)
                        if (st.errors > 0) Text("${plural(st.errors, "line")} couldn't be read.", color = Palette.orange, fontSize = 13.sp)
                        for (w in st.warnings) Text(w, color = Palette.orange, fontSize = 13.sp)
                        ButtonRow {
                            PrimaryButton("Import", {
                                scope.launch {
                                    busy = true
                                    session.call({ session.flash = it }) { form<ImportPage>("/api/v1/import/confirm", listOf("token" to a.token)) }?.let { answer = it }
                                    busy = false
                                }
                            })
                            GhostButton("Cancel", { answer = null; file = null })
                        }
                    }
                }
                item {
                    Glass {
                        Eyebrow("The first rows")
                        for (r in a.preview.take(60)) {
                            ListRow(r.payee.ifEmpty { r.description }, shortDate(r.date) + " · " + when {
                                r.duplicate -> "already imported"
                                r.matches -> "confirms a captured payment"
                                else -> r.category.ifEmpty { "no category" }
                            }, Money.format(r.amount, r.currency), if (r.amount > 0) Palette.green else if (r.duplicate) Palette.text3 else Color.White)
                        }
                    }
                }
            }
            else -> item {
                Glass {
                    Text("Export a statement (.xlsx) from TBC or Bank of Georgia internet banking, then pick it here or share it to Finance.",
                        color = Palette.text2, fontSize = 14.sp)
                    Eyebrow("Bank")
                    Choices(listOf("auto" to "Recognize it", "tbc" to "TBC", "bog" to "Bank of Georgia"), bank) { bank = it }
                    PrimaryButton("Choose a statement", {
                        pick.launch(arrayOf("application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "application/octet-stream", "*/*"))
                    }, Modifier.fillMaxWidth())
                    a?.error?.takeIf { it.isNotEmpty() }?.let { Text(it, color = Palette.red, fontSize = 13.sp) }
                }
            }
        }
        if (p.recent.isNotEmpty()) item {
            Glass {
                CardHead("Imported before")
                for (im in p.recent) {
                    ListRow(im.filename, "${im.bank} · ${shortDate(im.importedAt)}" +
                        (if (im.periodFrom.isNotEmpty()) " · ${shortDate(im.periodFrom)} – ${shortDate(im.periodTo)}" else "") +
                        " · ${im.new} new, ${im.matched} confirmed, ${im.dupe} already in")
                }
            }
        }
    }
}

private fun fileName(context: android.content.Context, uri: Uri): String {
    context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
        if (c.moveToFirst()) c.getString(0)?.let { return it }
    }
    return uri.lastPathSegment ?: "statement.xlsx"
}

// ---------- Rules ----------

@Composable
fun RulesScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<RulesPage>("/api/v1/rules") }
    val send = rememberSend(session)
    var categorize by remember { mutableStateOf<Pair<Long, String>?>(null) }
    var adding by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf<ge.tuxa.finance.net.Rule?>(null) }
    val setMerchant = { id: Long, cat: Long -> send("/api/v1/merchants/$id/category", listOf("category" to cat.toString())) { state.reload() } }
    PageScreen(state, "Data", "Rules", onBack = nav.back) { r ->
        item {
            Glass {
                Stat("Categorized", "${r.coverage.percent}%")
                Text("${r.coverage.categorized} of ${r.coverage.total} transactions · ${r.coverage.byUser} by you", color = Palette.text2, fontSize = 13.sp)
                ButtonRow {
                    if (r.coverage.uncategorized > 0) GhostButton("${r.coverage.uncategorized} uncategorized", {
                        nav.activity(TxQuery(category = "none", internal = "no", label = "Uncategorized"))
                    })
                    GhostButton("Run the rules again", { send("/api/v1/recategorize", emptyList()) { state.reload() } })
                    GhostButton("Add a rule", { adding = true })
                }
            }
        }
        if (r.ai.isNotEmpty()) item {
            Glass {
                CardHead("AI suggestions")
                Text("Only merchant names were sent. Accepting one makes a rule.", color = Palette.text3, fontSize = 12.sp)
                for (s in r.ai) SuggestionRow(s, { setMerchant(s.merchantId, s.categoryId) }) { categorize = s.merchantId to s.merchant }
            }
        }
        if (r.review.isNotEmpty()) item {
            Glass {
                CardHead("Merchants to categorize")
                for (m in r.review) ReviewRow(m) { categorize = m.id to m.name }
            }
        }
        item {
            Glass {
                CardHead("All rules")
                if (r.rules.isEmpty()) Text("No rules yet.", color = Palette.text2, fontSize = 14.sp)
                for (rule in r.rules) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        CategoryBadge(rule.icon, rule.color, 28.dp)
                        Column(Modifier.weight(1f)) {
                            Text("${rule.field} ${rule.match} “${rule.pattern}”", color = Color.White, fontSize = 14.sp)
                            Text("→ ${rule.category} · ${rule.origin}", color = Palette.text3, fontSize = 12.sp)
                        }
                        Box(Modifier.clip(CircleShape).clickable { deleting = rule }.padding(6.dp)) { Glyph(Glyphs.trash, tint = Palette.text2, size = 18.dp) }
                    }
                }
            }
        }
    }
    categorize?.let { (id, name) ->
        var cat by remember(id) { mutableStateOf(0L) }
        FormDialog("Category for $name", "Save", enabled = cat > 0, onDismiss = { categorize = null }, onConfirm = {
            categorize = null
            setMerchant(id, cat)
        }) {
            CategoryPicker(session.meta?.categories.orEmpty(), cat, { cat = it })
            Text("Every payment from it, earlier and later, gets this category.", color = Palette.text3, fontSize = 12.sp)
        }
    }
    if (adding) {
        var pattern by remember { mutableStateOf("") }
        var field by remember { mutableStateOf("merchant") }
        var match by remember { mutableStateOf("contains") }
        var cat by remember { mutableStateOf(0L) }
        FormDialog("Add a rule", "Add", enabled = pattern.isNotBlank() && cat > 0, onDismiss = { adding = false }, onConfirm = {
            adding = false
            send("/api/v1/rules", listOf("pattern" to pattern, "field" to field, "match" to match, "category" to cat.toString())) { state.reload() }
        }) {
            Eyebrow("When the")
            Choices(listOf("merchant" to "Merchant", "description" to "Description", "counterparty" to "Other party"), field) { field = it }
            Choices(listOf("contains" to "contains", "equals" to "is", "regex" to "matches (regex)"), match) { match = it }
            TextInput(pattern, { pattern = it }, "Text")
            CategoryPicker(session.meta?.categories.orEmpty(), cat, { cat = it }, label = "Category")
        }
    }
    deleting?.let { rule ->
        ConfirmDialog("Delete this rule?", "${rule.field} ${rule.match} “${rule.pattern}” → ${rule.category}. Categorization runs again.", "Delete",
            onConfirm = { send("/api/v1/rules/${rule.id}/delete", emptyList()) { state.reload() } }, onDismiss = { deleting = null })
    }
}

@Composable
private fun SuggestionRow(s: Suggestion, onAccept: () -> Unit, onChange: () -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        CategoryBadge(s.icon, s.color, 28.dp)
        Column(Modifier.weight(1f)) {
            Text(s.merchant, color = Color.White, fontSize = 14.sp)
            Text("${s.category}? · ${plural(s.count, "payment")}", color = Palette.text3, fontSize = 12.sp)
        }
        GhostButton("Yes", onAccept)
        GhostButton("Other", onChange, color = Palette.text2)
    }
}

@Composable
private fun ReviewRow(m: ReviewMerchant, onClick: () -> Unit) {
    ListRow(m.name, (if (m.category.isNotEmpty()) m.category + " · " else "") + "${m.uncategorized} of ${plural(m.count, "payment")} uncategorized",
        onClick = onClick)
}

// ---------- Categories ----------

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun CategoriesScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<CategoriesPage>("/api/v1/categories") }
    val send0 = rememberSend(session)
    val scope = rememberCoroutineScope()
    /** Category changes reach the pickers everywhere. */
    val send = { path: String, fields: List<Pair<String, String>> ->
        send0(path, fields) { state.reload(); scope.launch { session.refreshMeta() } }
    }
    var editing by remember { mutableStateOf<CategoryRow?>(null) }
    var removing by remember { mutableStateOf<CategoryRow?>(null) }
    var adding by remember { mutableStateOf(false) }
    PageScreen(state, "Data", "Categories", onBack = nav.back) { p ->
        item { PrimaryButton("Add a category", { adding = true }, Modifier.fillMaxWidth()) }
        for (g in p.groups) {
            item(key = g.kind) {
                Glass {
                    CardHead(g.title)
                    for (c in g.rows) {
                        val use = listOfNotNull(
                            plural(c.transactions, "transaction"),
                            if (c.splits > 0) plural(c.splits, "split") else null,
                            if (c.rules > 0) plural(c.rules, "rule") else null,
                            if (c.budget) "budget" else null,
                        ).joinToString(" · ")
                        ListRow(c.name, use, leading = { CategoryBadge(c.iconKey, c.color, 32.dp) }) { editing = c }
                    }
                }
            }
        }
    }
    val p = state.data
    if (p != null) editing?.let { c ->
        var name by remember(c) { mutableStateOf(c.name) }
        var icon by remember(c) { mutableStateOf(c.iconKey) }
        var color by remember(c) { mutableStateOf(c.pickedColor) }
        FormDialog(c.name, "Save", enabled = name.isNotBlank(), onDismiss = { editing = null }, onConfirm = {
            editing = null
            send("/api/v1/categories/${c.id}", listOf("name" to name, "icon" to icon, "color" to color))
        }) {
            TextInput(name, { name = it }, "Name")
            Eyebrow("Icon")
            IconGrid(p, icon, color.ifEmpty { null }) { icon = it }
            Eyebrow("Colour")
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for (sw in p.palette) Swatch(sw.value, sw.value.equals(color, true)) { color = sw.value }
            }
            GhostButton("The icon's own colour", { color = "" }, color = if (color.isEmpty()) Color.White else Palette.text2)
            if (!c.protected) GhostButton(if (c.targets.isEmpty()) "Remove" else "Remove or merge", { editing = null; removing = c }, color = Palette.red)
            else Text("The app books into this category itself, so it can be renamed but not removed.", color = Palette.text3, fontSize = 12.sp)
        }
    }
    if (p != null) removing?.let { c ->
        val all = p.groups.flatMap { it.rows }
        val targets = listOf(0L to "Nowhere: its payments become uncategorized") + c.targets.mapNotNull { id -> all.firstOrNull { it.id == id }?.let { id to "Merge into ${it.name}" } }
        var into by remember(c) { mutableStateOf(0L) }
        FormDialog("Remove ${c.name}", if (into > 0) "Merge" else "Remove", onDismiss = { removing = null }, onConfirm = {
            removing = null
            send("/api/v1/categories/${c.id}/remove", listOf("into" to if (into > 0) into.toString() else ""))
        }) {
            Text("${plural(c.transactions, "transaction")}, ${plural(c.rules, "rule")}" + if (c.budget) " and a budget" else "", color = Palette.text2, fontSize = 14.sp)
            Picker("Its payments go", targets, targets.firstOrNull { it.first == into }, { it.second }, { into = it.first })
        }
    }
    if (adding && p != null) {
        var name by remember { mutableStateOf("") }
        var kind by remember { mutableStateOf("expense") }
        var icon by remember { mutableStateOf("tag") }
        FormDialog("Add a category", "Add", enabled = name.isNotBlank(), onDismiss = { adding = false }, onConfirm = {
            adding = false
            send("/api/v1/categories", listOf("name" to name, "kind" to kind, "icon" to icon))
        }) {
            TextInput(name, { name = it }, "Name")
            Choices(listOf("expense" to "Spending", "income" to "Income", "transfer" to "Neither"), kind) { kind = it }
            Eyebrow("Icon")
            IconGrid(p, icon, null) { icon = it }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun IconGrid(p: CategoriesPage, selected: String, color: String?, onPick: (String) -> Unit) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        for (ic in p.icons) {
            val on = ic.value == selected
            Box(Modifier.size(40.dp).clip(CircleShape).background(if (on) Color.White else Palette.glass2).clickable { onPick(ic.value) },
                contentAlignment = Alignment.Center) {
                Glyph(Glyphs.category(ic.value), tint = if (on) (color?.let { hexColor(it) } ?: Color.Black) else Color.White, size = 20.dp)
            }
        }
    }
}

// ---------- Health ----------

@Composable
fun HealthScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<HealthPage>("/api/v1/health") }
    val send = rememberSend(session)
    PageScreen(state, "System", "Health", onBack = nav.back) { h ->
        if (h.stuckCount > 0) item {
            Alarm("Messages aren't being read",
                plural(h.stuckCount, "bank message") + " still waiting to become transactions, the oldest since " + longTime(h.stuckSince) +
                    ". Check the server log: journalctl -u finance -n 50")
        }
        item {
            Glass {
                InfoRow("Phone capture", if (h.ingestOn) "On" + if (h.tokenOn) " · MacroDroid's token still accepted" else "" else "Off",
                    leading = { StatusDot(if (h.ingestOn) Palette.green else Palette.text3) })
                InfoRow("Telegram bot", if (h.botOn) "On" else "Off", leading = { StatusDot(if (h.botOn) Palette.green else Palette.text3) })
                InfoRow("Nightly backup", when {
                    !h.backupOn -> "Hasn't run yet"
                    else -> "Last " + longTime(h.lastBackup) + if (h.backupLate) " · late" else ""
                }, leading = { StatusDot(if (h.backupOn && !h.backupLate) Palette.green else Palette.orange) })
                for ((bank, at) in h.lastImports) InfoRow("$bank statement", "Last imported " + shortDate(at), leading = { StatusDot(Palette.text3) })
            }
        }
        item {
            Glass {
                CardHead("Messages, the last 7 days")
                for (s in h.sources) {
                    ListRow(s.name, (if (s.last.isNotEmpty()) "Last " + longTime(s.last) else "Never") +
                        " · ${s.parsed} read" + (if (s.failed > 0) " · ${s.failed} failed" else "") +
                        (if (s.pending > 0) " · ${s.pending} waiting" else "") + if (s.ignored > 0) " · ${s.ignored} not payments" else "",
                        leading = { StatusDot(if (s.failed > 0) Palette.orange else if (s.last.isEmpty()) Palette.text3 else Palette.green) })
                }
            }
        }
        if (h.failed.isNotEmpty()) item {
            Glass {
                CardHead("Messages that couldn't be read")
                for (f in h.failed) {
                    Column(Modifier.padding(vertical = 4.dp)) {
                        Text("${f.source} · ${longTime(f.receivedAt)}", color = Color.White, fontSize = 14.sp)
                        Text(f.error, color = Palette.orange, fontSize = 12.sp)
                        Text(f.body, color = Palette.text3, fontSize = 12.sp, maxLines = 3)
                    }
                }
                GhostButton("Read them again", { send("/api/v1/health/retry", emptyList()) { state.reload() } })
            }
        }
        if (h.missing.isNotEmpty()) item {
            Glass {
                CardHead("Payments waiting for an amount")
                for (t in h.missing) TxRow(t, onClick = { nav.open(Route.Transaction(t.id)) })
            }
        }
        if (h.oldPending.isNotEmpty()) item {
            Glass {
                CardHead("Not in a statement after a week")
                for (t in h.oldPending) TxRow(t, onClick = { nav.open(Route.Transaction(t.id)) })
            }
        }
        if (h.compare.isNotEmpty()) item {
            Glass {
                CardHead("Phone app and MacroDroid")
                for (c in h.compare) ListRow(c.name, "both ${c.both} · app only ${c.appOnly} · MacroDroid only ${c.tokenOnly}")
            }
        }
    }
}

// ---------- Devices ----------

@Composable
fun DevicesScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<DevicesPage>("/api/v1/devices") }
    val scope = rememberCoroutineScope()
    val send = rememberSend(session)
    var pairing by remember { mutableStateOf<ge.tuxa.finance.net.Pairing?>(null) }
    var removing by remember { mutableStateOf<ge.tuxa.finance.net.Device?>(null) }
    PageScreen(state, "System", "Devices", onBack = nav.back) { d ->
        item {
            Glass {
                CardHead("Paired phones")
                for (dv in d.devices) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        StatusDot(if (dv.revokedAt.isEmpty()) Palette.green else Palette.text3)
                        Column(Modifier.weight(1f)) {
                            Text(dv.name, color = Color.White, fontSize = 15.sp)
                            Text(if (dv.revokedAt.isNotEmpty()) "Removed " + shortDate(dv.revokedAt)
                                else "Paired " + shortDate(dv.createdAt) + if (dv.lastSeen.isNotEmpty()) " · last seen " + longTime(dv.lastSeen) else "",
                                color = Palette.text3, fontSize = 12.sp)
                        }
                        if (dv.revokedAt.isEmpty()) GhostButton("Remove", { removing = dv }, color = Palette.red)
                    }
                }
                GhostButton("Pair a phone", {
                    scope.launch {
                        session.call({ session.flash = it }) { form<DevicesPage>("/api/v1/devices/pair") }?.let { pairing = it.pairing; state.data = it }
                    }
                })
            }
        }
        pairing?.let { p ->
            item {
                Glass {
                    CardHead("Pair a phone")
                    Text("On the other phone, open Finance and scan this, or type the code. It works until ${p.expires}.", color = Palette.text2, fontSize = 14.sp)
                    val bitmap = remember(p.qr) {
                        runCatching { Base64.decode(p.qr.substringAfter("base64,"), Base64.DEFAULT) }.getOrNull()
                            ?.let { BitmapFactory.decodeByteArray(it, 0, it.size) }
                    }
                    if (bitmap != null) {
                        Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                            Image(bitmap.asImageBitmap(), "Pairing code", Modifier.size(220.dp).clip(RoundedCornerShape(12.dp)))
                        }
                    }
                    SelectionContainer { Text(p.code, color = Color.White, fontSize = 22.sp, fontWeight = FontWeight.Bold, fontFamily = FontFamily.Monospace) }
                    Text("Server: ${p.server}", color = Palette.text3, fontSize = 12.sp)
                }
            }
        }
    }
    removing?.let { dv ->
        ConfirmDialog("Remove ${dv.name}?", "It stops sending bank messages and can't open the dashboard any more. If it's this phone, the app locks and has to be paired again.",
            "Remove", onConfirm = { send("/api/v1/devices/${dv.id}/revoke", emptyList()) { state.reload() } }, onDismiss = { removing = null })
    }
}

// ---------- Settings ----------

/** The dashboard's Settings (the app's own capture settings are a separate screen). */
@Composable
fun SettingsPageScreen(session: DashboardSession, nav: Nav) {
    val state = rememberPage(session) { page<SettingsPage>("/api/v1/settings") }
    val send = rememberSend(session)
    val scope = rememberCoroutineScope()
    var names by remember(state.data) { mutableStateOf(state.data?.ownerNames ?: "") }
    val salary = remember(state.data) { mutableStateListOf<String>().apply { addAll(state.data?.inflows.orEmpty().filter { it.salary }.map { it.iban }) } }
    var account by remember { mutableStateOf<SettingsAccount?>(null) }
    var newCodes by remember { mutableStateOf(false) }
    var codes by remember { mutableStateOf<List<String>?>(null) }
    var logoutAll by remember { mutableStateOf(false) }
    PageScreen(state, "System", "Settings", onBack = nav.back) { s ->
        if (Updater.enabled) item { UpdateCard() }
        item {
            Glass {
                CardHead("Your names")
                Text("As the banks write them, comma-separated: transfers between people with these names count as your own.",
                    color = Palette.text3, fontSize = 12.sp)
                TextInput(names, { names = it }, "Names", singleLine = false)
                GhostButton("Save", { send("/api/v1/settings", listOf("owner_names" to names)) { state.reload() } })
            }
        }
        item {
            Glass {
                CardHead("Accounts")
                for (a in s.accounts) ListRow(a.label, "${a.bank} · ${a.ibanMasked} · ${a.type}", onClick = { account = a })
            }
        }
        if (s.inflows.isNotEmpty()) item {
            Glass {
                CardHead("Salary accounts")
                Text("Your accounts at other banks that money came from. Transfers from the ones ticked count as salary.", color = Palette.text3, fontSize = 12.sp)
                for (i in s.inflows) {
                    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.clickable { if (i.iban in salary) salary.remove(i.iban) else salary.add(i.iban) }) {
                        Checkbox(i.iban in salary, { on -> if (on) salary.add(i.iban) else salary.remove(i.iban) },
                            colors = CheckboxDefaults.colors(checkedColor = Color.White, checkmarkColor = Color.Black, uncheckedColor = Palette.text2))
                        Column(Modifier.weight(1f)) {
                            Text("${i.bank} ${i.iban}", color = Color.White, fontSize = 14.sp)
                            Text("${plural(i.count, "transfer")} · ${Money.formatShort(i.total)} · last ${shortDate(i.last)}", color = Palette.text3, fontSize = 12.sp)
                        }
                    }
                }
                GhostButton("Save", { send("/api/v1/settings/salary", salary.map { "salary" to it }) { state.reload() } })
            }
        }
        item {
            Glass {
                CardHead("Run again")
                ButtonRow {
                    GhostButton("Detect own transfers", { send("/api/v1/settings/detect-transfers", emptyList()) {} })
                    GhostButton("Fetch NBG rates", { send("/api/v1/settings/fx", emptyList()) {} })
                    GhostButton("Categorize again", { send("/api/v1/recategorize", emptyList()) {} })
                }
            }
        }
        if (s.authOn) item {
            Glass {
                CardHead("Security")
                Text("${plural(s.recoveryLeft, "recovery code")} left for the browser login.", color = Palette.text2, fontSize = 14.sp)
                ButtonRow {
                    GhostButton("New recovery codes", { newCodes = true })
                    GhostButton("Log out everywhere", { logoutAll = true }, color = Palette.red)
                }
            }
        }
    }
    account?.let { a ->
        var name by remember(a) { mutableStateOf(a.name) }
        var type by remember(a) { mutableStateOf(a.type) }
        FormDialog(a.label, "Save", onDismiss = { account = null }, onConfirm = {
            account = null
            send("/api/v1/settings/accounts/${a.id}", listOf("name" to name, "type" to type)) { state.reload() }
        }) {
            TextInput(name, { name = it }, "Name", placeholder = "${a.bank} •${a.number} ${a.currency}")
            Choices((state.data?.types ?: listOf(type)).map { it to it.replaceFirstChar { c -> c.uppercase() } }, type) { type = it }
        }
    }
    if (newCodes) ConfirmDialog("New recovery codes?", "The old ones stop working. Keep the new ones somewhere safe, away from this phone.", "Make new ones",
        danger = false, onDismiss = { newCodes = false }, onConfirm = {
            scope.launch {
                session.call({ session.flash = it }) { form<RecoveryCodes>("/api/v1/settings/recovery") }?.let { codes = it.codes; state.reload() }
            }
        })
    codes?.let { list ->
        FormDialog("Recovery codes", "Done", onConfirm = { codes = null }, onDismiss = { codes = null }) {
            Text("Each works once instead of the 6-digit code. They're shown only now.", color = Palette.text2, fontSize = 14.sp)
            SelectionContainer {
                Text(list.joinToString("\n"), color = Color.White, fontSize = 16.sp, fontFamily = FontFamily.Monospace)
            }
        }
    }
    if (logoutAll) ConfirmDialog("Log out everywhere?", "Every browser and this app need to log in again.", "Log out",
        onDismiss = { logoutAll = false }, onConfirm = { send("/api/v1/settings/logout-all", emptyList()) { state.reload() } })
}
