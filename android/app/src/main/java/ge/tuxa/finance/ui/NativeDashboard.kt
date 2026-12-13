package ge.tuxa.finance.ui

import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.animation.SharedTransitionLayout
import androidx.compose.animation.SizeTransform
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import ge.tuxa.finance.net.BankCard
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.BoxWithConstraints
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
    /** Each page's last answer, by screen and keys: shown at once when it opens again. */
    val pages = HashMap<String, Any?>()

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

/** A list of transactions: the filter, the pages loaded so far, and where loading stands. */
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
    /** A bank card with its balances and transactions. */
    data class Card(val card: BankCard) : Route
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

/**
 * Where a natrofinance:// link goes (Natro's money answers, docs/CONNECT.md): a tab, and maybe a screen over it.
 * transaction/{id}, merchant/{id}, overview, activity, budgets, goals, subscriptions, networth, owed. Ids only.
 */
class Linked(val tab: Tab, val route: Route?) {
    companion object {
        fun parse(uri: Uri?): Linked? {
            if (uri?.scheme != "natrofinance") return null
            val id = uri.pathSegments.firstOrNull()?.toLongOrNull()
            return when (uri.host) {
                "transaction" -> id?.let { Linked(Tab.Overview, Route.Transaction(it)) }
                "merchant" -> id?.let { Linked(Tab.Overview, Route.Merchant(it)) }
                "overview" -> Linked(Tab.Overview, null)
                "activity" -> Linked(Tab.Activity, null)
                "budgets" -> Linked(Tab.Budgets, null)
                "goals" -> Linked(Tab.Overview, Route.Goals)
                "subscriptions" -> Linked(Tab.Overview, Route.Subscriptions)
                "networth" -> Linked(Tab.Overview, Route.NetWorth)
                "owed" -> Linked(Tab.Overview, Route.Owed)
                else -> null
            }
        }
    }
}

/** A screen on the stack; [id] tells two visits of the same page apart. */
private data class Entry(val route: Route, val id: Long)

/** How a screen opens others: one over the tabs, or Activity with a filter. */
class Nav(val open: (Route) -> Unit, val back: () -> Unit, val activity: (TxQuery) -> Unit)

/**
 * The dashboard as native screens: the web's tab bar (Overview, Activity,
 * Trends, Budgets, More) and every other page over it. A screen slides in
 * over the one it came from; a bank card flies from its list into its page.
 */
@OptIn(ExperimentalSharedTransitionApi::class)
@Composable
fun NativeDashboard(
    session: DashboardSession, importFile: Uri?, onImportTaken: () -> Unit, onCaptureSettings: () -> Unit, onLock: () -> Unit,
    linked: Linked? = null, onLinkTaken: () -> Unit = {},
) {
    var tab by remember { mutableStateOf(Tab.Overview) }
    val stack = remember { mutableStateListOf<Entry>() }
    var nextId by remember { mutableLongStateOf(1L) }
    var forward by remember { mutableStateOf(true) }
    val saved = rememberSaveableStateHolder()
    fun push(r: Route) {
        forward = true
        stack.add(Entry(r, nextId++))
    }
    fun pop() {
        if (stack.isEmpty()) return
        forward = false
        saved.removeState("screen-" + stack.removeAt(stack.lastIndex).id)
    }
    LaunchedEffect(session) {
        if (session.meta == null) session.refreshMeta()
    }
    LaunchedEffect(importFile) {
        if (importFile != null) {
            push(Route.Import(importFile))
            onImportTaken()
        }
    }
    LaunchedEffect(linked) {
        val link = linked ?: return@LaunchedEffect
        while (stack.isNotEmpty()) saved.removeState("screen-" + stack.removeAt(stack.lastIndex).id)
        tab = link.tab
        link.route?.let { push(it) }
        onLinkTaken()
    }
    BackHandler(enabled = stack.isNotEmpty() || tab != Tab.Overview) {
        if (stack.isNotEmpty()) pop() else tab = Tab.Overview
    }
    val nav = remember {
        Nav(
            open = { push(it) },
            back = { pop() },
            activity = { q ->
                session.activity.reset(q)
                forward = false
                while (stack.isNotEmpty()) saved.removeState("screen-" + stack.removeAt(stack.lastIndex).id)
                tab = Tab.Activity
            },
        )
    }

    SharedTransitionLayout(Modifier.fillMaxSize().background(Palette.bg)) {
      Box(Modifier.fillMaxSize()) {
        CompositionLocalProvider(LocalShared provides this@SharedTransitionLayout) {
            AnimatedContent(
                targetState = stack.lastOrNull(),
                transitionSpec = {
                    if (forward) {
                        (slideInHorizontally(Motion.screen()) { it } + fadeIn(tween(200)))
                            .togetherWith(slideOutHorizontally(tween(380, easing = Motion.emphasized)) { -it / 4 } +
                                fadeOut(tween(320)) + scaleOut(tween(380), targetScale = 0.94f))
                            .apply { targetContentZIndex = 1f }
                    } else {
                        (slideInHorizontally(tween(380, easing = Motion.emphasized)) { -it / 4 } + fadeIn(tween(260)) +
                            scaleIn(tween(380), initialScale = 0.94f))
                            .togetherWith(slideOutHorizontally(Motion.screen()) { it } + fadeOut(tween(260, delayMillis = 80)))
                            .apply { targetContentZIndex = -1f }
                    }.using(SizeTransform(clip = false))
                },
                contentKey = { it?.id ?: 0L },
                label = "screens",
            ) { entry ->
                CompositionLocalProvider(LocalNavScope provides this) {
                    Box(Modifier.fillMaxSize().background(Palette.bg)) {
                        if (entry == null) {
                            saved.SaveableStateProvider("tabs") {
                                Tabs(tab, session, nav, onCaptureSettings, onLock)
                            }
                        } else {
                            saved.SaveableStateProvider("screen-" + entry.id) { RouteScreen(entry.route, session, nav) }
                        }
                    }
                }
            }
        }
        StatusBarScrim(Modifier.align(Alignment.TopCenter))
        Column(Modifier.align(Alignment.BottomCenter)) {
            FlashHost(session, Modifier.padding(bottom = 8.dp).then(if (stack.isEmpty()) Modifier else Modifier.windowInsetsPadding(WindowInsets.navigationBars)))
            AnimatedVisibility(stack.isEmpty(),
                enter = slideInVertically(Motion.screen()) { it } + fadeIn(),
                exit = slideOutVertically(tween(260, easing = Motion.emphasized)) { it } + fadeOut(tween(200))) {
                TabBar(tab, { tab = it })
            }
        }
      }
    }
}

/** The five tabs; a switch slides toward the tab picked. */
@Composable
private fun Tabs(tab: Tab, session: DashboardSession, nav: Nav, onCaptureSettings: () -> Unit, onLock: () -> Unit) {
    val saved = rememberSaveableStateHolder()
    AnimatedContent(
        targetState = tab,
        transitionSpec = {
            val dir = if (targetState.ordinal > initialState.ordinal) 1 else -1
            (slideInHorizontally(Motion.screen()) { dir * it / 6 } + fadeIn(tween(240, delayMillis = 40)))
                .togetherWith(slideOutHorizontally(tween(260)) { -dir * it / 10 } + fadeOut(tween(160)))
                .using(SizeTransform(clip = false))
        },
        label = "tabs",
    ) { t ->
        Box(Modifier.fillMaxSize().background(Palette.bg)) {
            saved.SaveableStateProvider("tab-" + t.name) {
                when (t) {
                    Tab.Overview -> OverviewScreen(session, { nav.open(Route.Transaction(it)) }, nav.activity) { nav.open(Route.Card(it)) }
                    Tab.Activity -> ActivityScreen(session, nav)
                    Tab.Trends -> TrendsScreen(session, nav)
                    Tab.Budgets -> BudgetsScreen(session, nav)
                    Tab.More -> MoreScreen(nav, onCaptureSettings, onLock)
                }
            }
        }
    }
}

@Composable
private fun RouteScreen(r: Route, session: DashboardSession, nav: Nav) {
    when (r) {
        is Route.Transaction -> TransactionScreen(session, r.id, nav)
        is Route.Merchant -> MerchantScreen(session, r.id, nav)
        is Route.TagDetail -> TagScreen(session, r.id, nav)
        is Route.Report -> ReportScreen(session, r.month, nav)
        is Route.Import -> ImportScreen(session, r.file, nav)
        is Route.Card -> CardScreen(session, r.card, nav)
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

/** Room the fixed tab bar takes at the bottom of a screen (above the gesture area). */
val TabBarSpace = 80.dp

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

/**
 * The tab bar, fixed to the bottom edge: full width over the gesture area,
 * frosted glass with a hairline on top. A small white pill behind the
 * current tab's icon glides to the tab picked.
 */
@Composable
private fun TabBar(current: Tab, onSelect: (Tab) -> Unit, modifier: Modifier = Modifier) {
    val haptics = LocalHapticFeedback.current
    Column(modifier.fillMaxWidth().background(Palette.barGlass)) {
        Box(Modifier.fillMaxWidth().height(1.dp).background(Palette.edge))
        BoxWithConstraints(Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.navigationBars).padding(top = 8.dp, bottom = 6.dp)) {
            val w = maxWidth / Tab.entries.size
            val pill = 60.dp
            val x by animateDpAsState(w * current.ordinal + (w - pill) / 2, spring(dampingRatio = 0.72f, stiffness = 520f), label = "pill")
            Box(Modifier.offset(x = x).size(width = pill, height = 32.dp).clip(CircleShape).background(Color.White))
            Row(Modifier.fillMaxWidth()) {
                for (t in Tab.entries) {
                    val on = t == current
                    val ink by animateColorAsState(if (on) Palette.text else Palette.text2, tween(220), label = "ink")
                    val icon by animateColorAsState(if (on) Palette.blue else Palette.text2, tween(220), label = "icon")
                    Column(
                        Modifier.weight(1f)
                            .pressable(pressedScale = 0.9f, ripple = false) {
                                if (t != current) haptics.performHapticFeedback(HapticFeedbackType.SegmentTick)
                                onSelect(t)
                            },
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Box(Modifier.height(32.dp), contentAlignment = Alignment.Center) {
                            Glyph(
                                when (t) {
                                    Tab.Overview -> Glyphs.overview
                                    Tab.Activity -> Glyphs.receipt
                                    Tab.Trends -> Glyphs.trends
                                    Tab.Budgets -> Glyphs.target
                                    Tab.More -> Glyphs.more
                                },
                                tint = icon, size = 22.dp,
                            )
                        }
                        Text(t.label, color = ink, fontSize = 11.sp, fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(top = 4.dp))
                    }
                }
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
fun LoadState(error: String, skeleton: Boolean = true, onRetry: () -> Unit) {
    if (error.isEmpty() && skeleton) {
        Skeleton()
        return
    }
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
        item { PageHead("Natro Finance", "More") }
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
                MoreRow(Glyphs.settings, "Settings", "App updates, accounts, salary, security") { nav.open(Route.Settings) }
                MoreRow(Glyphs.sliders, "Capture settings", "This phone: bank SMS and notifications", onCaptureSettings)
                MoreRow(Glyphs.lock, "Lock now", "Unlock again with your fingerprint", onLock)
            }
        }
    }
}

@Composable
private fun MoreRow(icon: Int, title: String, detail: String, onClick: () -> Unit) {
    InfoRow(title, detail, Modifier.pressable(pressedScale = 0.98f, onClick = onClick).clip(RoundedCornerShape(14.dp)).padding(vertical = 6.dp),
        leading = { Glyph(icon, tint = Palette.text2, size = 22.dp) },
        trailing = { Glyph(Glyphs.chevronRight, tint = Palette.text3) })
}
