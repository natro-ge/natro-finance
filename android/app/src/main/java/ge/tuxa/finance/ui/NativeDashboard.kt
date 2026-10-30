package ge.tuxa.finance.ui

import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.calculateEndPadding
import androidx.compose.foundation.layout.calculateStartPadding
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.net.ApiException
import ge.tuxa.finance.net.DashboardApi
import ge.tuxa.finance.net.Meta
import ge.tuxa.finance.net.Overview
import ge.tuxa.finance.net.Tx
import ge.tuxa.finance.net.TxQuery
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * One unlocked dashboard: the API with this login's token, and what the
 * screens loaded. It's dropped when the app locks, so no financial data
 * outlives the session (nothing is written to the phone).
 */
class DashboardSession(val api: DashboardApi, private val onEnded: () -> Unit) {
    var meta by mutableStateOf<Meta?>(null)
    var overview by mutableStateOf<Overview?>(null)
    var spentRange by mutableStateOf("this-month")
    var flowRange by mutableStateOf("6m")
    val activity = ActivityState()
    /** The message a form left, shown at the bottom for a moment. */
    var flash by mutableStateOf("")

    /** Runs a request off the main thread. On failure it reports the message and returns null; a 401 locks the app. */
    suspend fun <T> call(onError: (String) -> Unit, block: DashboardApi.() -> T): T? = try {
        withContext(Dispatchers.IO) { api.block() }
    } catch (e: ApiException) {
        if (e.kind == ApiException.Kind.SESSION) onEnded() else onError(e.message.orEmpty())
        null
    }

    /** Fetches the pickers' lists again (after a category or tag changed). */
    suspend fun refreshMeta() {
        call({}) { meta() }?.let { meta = it }
    }
}

/** Activity's list: the filter, the pages loaded so far, and where loading stands. */
class ActivityState {
    var query by mutableStateOf(TxQuery())
    val rows = mutableStateListOf<Tx>()
    var page by mutableIntStateOf(0)
    var pages by mutableIntStateOf(1)
    var total by mutableIntStateOf(0)
    var loading by mutableStateOf(false)
    var error by mutableStateOf("")
    /** Bumped to start over: a new filter, or a change made elsewhere. */
    var generation by mutableIntStateOf(0)

    fun reset(q: TxQuery) {
        query = q
        rows.clear()
        page = 0
        pages = 1
        total = 0
        error = ""
        generation++
    }
}

enum class Tab(val label: String) { Overview("Overview"), Activity("Activity"), Trends("Trends"), Budgets("Budgets"), More("More") }

/** A screen over the tabs. */
sealed interface Route {
    data class Transaction(val id: Long) : Route
    data class Merchant(val id: Long) : Route
    data class TagDetail(val id: Long) : Route
    data class Report(val month: String) : Route
    data class Import(val file: Uri? = null) : Route
    data object NetWorth : Route
    data object Goals : Route
    data object Subscriptions : Route
    data object Owed : Route
    data object Rules : Route
    data object Categories : Route
    data object Tags : Route
    data object Health : Route
    data object Devices : Route
    data object Settings : Route
}

/** How a screen opens others: one over the tabs, or Activity with a filter. */
class Nav(val open: (Route) -> Unit, val back: () -> Unit, val activity: (TxQuery) -> Unit)

/**
 * The dashboard as native screens: the web's tab bar (Overview, Activity,
 * Trends, Budgets, More) and every other page over it.
 */
@Composable
fun NativeDashboard(session: DashboardSession, importFile: Uri?, onImportTaken: () -> Unit, onCaptureSettings: () -> Unit, onLock: () -> Unit) {
    var tab by remember { mutableStateOf(Tab.Overview) }
    val stack = remember { mutableStateListOf<Route>() }
    LaunchedEffect(session) {
        if (session.meta == null) session.refreshMeta()
    }
    LaunchedEffect(importFile) {
        if (importFile != null) {
            stack.add(Route.Import(importFile))
            onImportTaken()
        }
    }
    BackHandler(enabled = stack.isNotEmpty() || tab != Tab.Overview) {
        if (stack.isNotEmpty()) stack.removeAt(stack.lastIndex) else tab = Tab.Overview
    }
    val nav = remember {
        Nav(
            open = { stack.add(it) },
            back = { if (stack.isNotEmpty()) stack.removeAt(stack.lastIndex) },
            activity = { q ->
                session.activity.reset(q)
                stack.clear()
                tab = Tab.Activity
            },
        )
    }

    Box(Modifier.fillMaxSize().background(Palette.bg)) {
        when (tab) {
            Tab.Overview -> OverviewScreen(session, { nav.open(Route.Transaction(it)) }, nav.activity)
            Tab.Activity -> ActivityScreen(session, nav)
            Tab.Trends -> TrendsScreen(session, nav)
            Tab.Budgets -> BudgetsScreen(session, nav)
            Tab.More -> MoreScreen(nav, onCaptureSettings, onLock)
        }
        stack.lastOrNull()?.let { r ->
            Box(Modifier.fillMaxSize().background(Palette.bg)) {
                when (r) {
                    is Route.Transaction -> TransactionScreen(session, r.id, nav)
                    is Route.Merchant -> MerchantScreen(session, r.id, nav)
                    is Route.TagDetail -> TagScreen(session, r.id, nav)
                    is Route.Report -> ReportScreen(session, r.month, nav)
                    is Route.Import -> ImportScreen(session, r.file, nav)
                    Route.NetWorth -> NetWorthScreen(session, nav)
                    Route.Goals -> GoalsScreen(session, nav)
                    Route.Subscriptions -> SubscriptionsScreen(session, nav)
                    Route.Owed -> OwedScreen(session, nav)
                    Route.Rules -> RulesScreen(session, nav)
                    Route.Categories -> CategoriesScreen(session, nav)
                    Route.Tags -> TagsScreen(session, nav)
                    Route.Health -> HealthScreen(session, nav)
                    Route.Devices -> DevicesScreen(session, nav)
                    Route.Settings -> SettingsPageScreen(session, nav)
                }
            }
        }
        Column(Modifier.align(Alignment.BottomCenter)) {
            FlashHost(session, Modifier.padding(bottom = 8.dp).then(if (stack.isEmpty()) Modifier else Modifier.windowInsetsPadding(WindowInsets.navigationBars)))
            if (stack.isEmpty()) TabBar(tab, { tab = it })
        }
    }
}

/** Room the floating tab bar takes at the bottom of a screen. */
val TabBarSpace = 96.dp

/** The padding a screen's list needs: the system bars, and the tab bar at the bottom. */
@Composable
fun screenPadding(tabBar: Boolean = true): PaddingValues {
    val bars = WindowInsets.safeDrawing.asPaddingValues()
    val dir = LocalLayoutDirection.current
    return PaddingValues(
        start = bars.calculateStartPadding(dir) + 16.dp, end = bars.calculateEndPadding(dir) + 16.dp,
        top = bars.calculateTopPadding() + 12.dp,
        bottom = bars.calculateBottomPadding() + if (tabBar) TabBarSpace else 40.dp,
    )
}

/** The floating glass tab bar (.tabbar): the current tab white with a blue icon. */
@Composable
private fun TabBar(current: Tab, onSelect: (Tab) -> Unit, modifier: Modifier = Modifier) {
    Row(
        modifier.windowInsetsPadding(WindowInsets.navigationBars).padding(horizontal = 12.dp, vertical = 12.dp).fillMaxWidth()
            .clip(CircleShape).background(Palette.barGlass).border(1.dp, Palette.edge, CircleShape).padding(6.dp),
        horizontalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        for (t in Tab.entries) {
            val on = t == current
            Column(
                Modifier.weight(1f).heightIn(min = 52.dp).clip(CircleShape).background(if (on) Color.White else Color.Transparent)
                    .clickable { onSelect(t) }.padding(vertical = 4.dp),
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center,
            ) {
                Glyph(
                    when (t) {
                        Tab.Overview -> Glyphs.overview
                        Tab.Activity -> Glyphs.receipt
                        Tab.Trends -> Glyphs.trends
                        Tab.Budgets -> Glyphs.target
                        Tab.More -> Glyphs.more
                    },
                    tint = if (on) Palette.blue else Palette.text2, size = 22.dp,
                )
                Text(t.label, color = if (on) Color.Black else Palette.text2, fontSize = 11.sp, fontWeight = FontWeight.SemiBold)
            }
        }
    }
}

/** A screen's title, as the web's page head: a grey eyebrow over a big heading. */
@Composable
fun PageHead(eyebrow: String, title: String) {
    Column(Modifier.padding(horizontal = 4.dp, vertical = 4.dp)) {
        Eyebrow(eyebrow)
        Text(title, color = Color.White, fontSize = 30.sp, fontWeight = FontWeight.Bold)
    }
}

/** Shown while a screen loads, or when it couldn't. */
@Composable
fun LoadState(error: String, onRetry: () -> Unit) {
    Column(Modifier.fillMaxWidth().padding(vertical = 40.dp), horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(14.dp)) {
        if (error.isEmpty()) {
            CircularProgressIndicator(color = Color.White, strokeWidth = 2.dp)
        } else {
            Text(error, color = Palette.text2, fontSize = 14.sp)
            GhostButton("Try again", onRetry)
        }
    }
}

/** More: every page the tab bar doesn't hold, as the web's menu lists them. */
@Composable
private fun MoreScreen(nav: Nav, onCaptureSettings: () -> Unit, onLock: () -> Unit) {
    LazyColumn(Modifier.fillMaxSize(), contentPadding = screenPadding(), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        item { PageHead("Finance", "More") }
        item {
            Glass {
                Eyebrow("Money")
                MoreRow(Glyphs.wallet, "Net worth", "Balances, cash wallet, assets and debts") { nav.open(Route.NetWorth) }
                MoreRow(Glyphs.flag, "Goals", "Savings goals and their pace") { nav.open(Route.Goals) }
                MoreRow(Glyphs.repeat, "Subscriptions", "Recurring charges and bills") { nav.open(Route.Subscriptions) }
                MoreRow(Glyphs.users, "Owed to you", "Shares of payments people owe") { nav.open(Route.Owed) }
                MoreRow(Glyphs.note, "Reports", "A month's report") {
                    nav.open(Route.Report(java.time.LocalDate.now().minusMonths(1).toString().take(7)))
                }
            }
        }
        item {
            Glass {
                Eyebrow("Data")
                MoreRow(Glyphs.upload, "Import", "A bank statement (.xlsx)") { nav.open(Route.Import()) }
                MoreRow(Glyphs.sliders, "Rules", "How payments get their category") { nav.open(Route.Rules) }
                MoreRow(Glyphs.tag, "Categories", "Names, icons, colours, merging") { nav.open(Route.Categories) }
                MoreRow(Glyphs.hash, "Tags", "Payments across categories") { nav.open(Route.Tags) }
            }
        }
        item {
            Glass {
                Eyebrow("System")
                MoreRow(Glyphs.pulse, "Health", "Capture, failed messages, backups") { nav.open(Route.Health) }
                MoreRow(Glyphs.phone, "Devices", "Paired phones") { nav.open(Route.Devices) }
                MoreRow(Glyphs.settings, "Settings", "Accounts, salary, security") { nav.open(Route.Settings) }
                MoreRow(Glyphs.sliders, "Capture settings", "This phone: bank SMS and notifications", onCaptureSettings)
                MoreRow(Glyphs.lock, "Lock now", "Unlock again with your fingerprint", onLock)
            }
        }
    }
}

@Composable
private fun MoreRow(icon: Int, title: String, detail: String, onClick: () -> Unit) {
    InfoRow(title, detail, Modifier.clip(RoundedCornerShape(14.dp)).clickable(onClick = onClick).padding(vertical = 6.dp),
        leading = { Glyph(icon, tint = Palette.text2, size = 22.dp) },
        trailing = { Glyph(Glyphs.chevronRight, tint = Palette.text3) })
}
