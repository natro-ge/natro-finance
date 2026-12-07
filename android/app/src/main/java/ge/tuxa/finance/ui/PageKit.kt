package ge.tuxa.finance.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.windowInsetsTopHeight
import androidx.compose.ui.layout.layout
import androidx.compose.ui.unit.Dp
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.net.DashboardApi
import kotlinx.coroutines.launch

// How a native screen loads its page, sends its forms and is laid out.

/** A page's data as it loads: the last answer stays while a new one comes. */
class PageState<T> {
    var data by mutableStateOf<T?>(null)
    var error by mutableStateOf("")
    var loading by mutableStateOf(false)
    /** Pulled down to refresh: the spinner shows until the answer is in. */
    var pulled by mutableStateOf(false)
    internal var tick by mutableIntStateOf(0)
    fun reload() {
        tick++
    }
    fun pull() {
        pulled = true
        tick++
    }
}

/**
 * Loads a page when the screen opens, when [keys] change, and on
 * [PageState.reload]. What it last loaded for the same keys this session
 * shows at once (coming back to a screen), and is refreshed behind it.
 *
 * The cache is keyed by the page's type, not the lambda's class: R8 merges
 * lambdas into shared classes in release builds, so two screens' loaders can
 * have the same class name and one screen got the other's page (a crash).
 */
@Composable
inline fun <reified T> rememberPage(session: DashboardSession, vararg keys: Any?, noinline load: DashboardApi.() -> T): PageState<T> =
    rememberPageKeyed(session, T::class.java.name + keys.contentDeepToString(), keys, load)

@Composable
fun <T> rememberPageKeyed(session: DashboardSession, cacheKey: String, keys: Array<out Any?>, load: DashboardApi.() -> T): PageState<T> {
    val state = remember { PageState<T>() }
    @Suppress("UNCHECKED_CAST")
    remember(cacheKey) { (session.pages[cacheKey] as T?)?.let { state.data = it } }
    LaunchedEffect(*keys, state.tick) {
        state.loading = true
        state.error = ""
        session.call({ state.error = it }) { load() }?.let {
            state.data = it
            session.pages[cacheKey] = it
        }
        state.loading = false
        state.pulled = false
    }
    return state
}

/**
 * Sends a dashboard form: the message the web would have flashed shows at the
 * bottom of the screen, and [then] runs once the server answered.
 */
@Composable
fun rememberSend(session: DashboardSession): (path: String, fields: List<Pair<String, String>>, then: () -> Unit) -> Unit {
    val scope = rememberCoroutineScope()
    return { path, fields, then ->
        scope.launch {
            val msg = session.call({ session.flash = it }) { send(path, fields) }
            if (msg != null) {
                if (msg.isNotEmpty()) session.flash = msg
                then()
            }
        }
    }
}

/**
 * A screen of the dashboard: a back link (for screens over the tabs), the
 * heading, then [content] once the page has loaded; pull to refresh.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun <T> PageScreen(
    state: PageState<T>,
    eyebrow: String,
    title: String,
    onBack: (() -> Unit)? = null,
    tabBar: Boolean = onBack == null,
    content: LazyListScope.(T) -> Unit,
) {
    // Cards ease in when the content first shows.
    val entrance = remember(state.data == null) { Entrance() }
    PullToRefreshBox(state.pulled, onRefresh = { state.pull() }, Modifier.fillMaxSize().background(Palette.bg)) {
        CompositionLocalProvider(LocalEntrance provides entrance) {
            LazyColumn(Modifier.fillMaxSize(), contentPadding = screenPadding(tabBar), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                if (onBack != null) item { BackLink(onBack) }
                item { PageHead(eyebrow, title) }
                val d = state.data
                if (d == null) {
                    item { LoadState(state.error) { state.reload() } }
                    return@LazyColumn
                }
                if (state.error.isNotEmpty()) item { Notice(state.error) }
                content(d)
            }
        }
    }
}

@Composable
fun BackLink(onBack: () -> Unit) {
    Row(Modifier.clip(CircleShape).pressable(onClick = onBack).padding(end = 12.dp, top = 6.dp, bottom = 6.dp),
        verticalAlignment = Alignment.CenterVertically) {
        Glyph(Glyphs.chevronLeft, size = 24.dp)
        Text("Back", color = Color.White, fontSize = 15.sp)
    }
}

/** A small grey heading over a group of cards. */
@Composable
fun SectionLabel(text: String) {
    Eyebrow(text, Modifier.padding(start = 4.dp, top = 8.dp))
}

/** A row in a list card that opens something: title, detail, value on the right. */
@Composable
fun ListRow(
    title: String,
    detail: String = "",
    value: String = "",
    valueColor: Color = Color.White,
    leading: @Composable (() -> Unit)? = null,
    onClick: (() -> Unit)? = null,
) {
    Row(
        Modifier.fillMaxWidth().let { if (onClick != null) it.pressable(pressedScale = 0.98f, onClick = onClick) else it }.clip(RoundedCornerShape(12.dp))
            .padding(vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        leading?.invoke()
        Column(Modifier.weight(1f)) {
            Text(title, color = Color.White, fontSize = 15.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (detail.isNotEmpty()) Text(detail, color = Palette.text3, fontSize = 12.sp, maxLines = 3, overflow = TextOverflow.Ellipsis)
        }
        if (value.isNotEmpty()) Text(value, color = valueColor, fontSize = 15.sp, fontWeight = FontWeight.SemiBold, maxLines = 1)
        if (onClick != null && value.isEmpty()) Glyph(Glyphs.chevronRight, tint = Palette.text3)
    }
}

/** A figure with its label, for a row of small numbers. */
@Composable
fun Stat(label: String, value: String, modifier: Modifier = Modifier, color: Color = Color.White) {
    Column(modifier) {
        Text(label, color = Palette.text3, fontSize = 12.sp, maxLines = 1)
        Text(value, color = color, fontSize = 17.sp, fontWeight = FontWeight.Bold, maxLines = 1)
    }
}

/** The message a form left, rising over the tab bar for a few seconds. */
@Composable
fun FlashHost(session: DashboardSession, modifier: Modifier = Modifier) {
    val msg = session.flash
    LaunchedEffect(msg) {
        if (msg.isNotEmpty()) {
            kotlinx.coroutines.delay(3500)
            session.flash = ""
        }
    }
    // The last message stays drawn while it slides away.
    var last by remember { mutableStateOf("") }
    if (msg.isNotEmpty()) last = msg
    AnimatedVisibility(msg.isNotEmpty(), modifier,
        enter = slideInVertically(Motion.bouncy()) { it } + fadeIn() + scaleIn(initialScale = 0.9f),
        exit = slideOutVertically(tween(220)) { it / 2 } + fadeOut(tween(200))) {
        Box(Modifier.padding(horizontal = 16.dp).fillMaxWidth().clip(RoundedCornerShape(18.dp)).background(Color(0xF22C2C2E))
            .border(1.dp, Palette.edge, RoundedCornerShape(18.dp))
            .clickable { session.flash = "" }.padding(horizontal = 16.dp, vertical = 13.dp)) {
            Text(last, color = Color.White, fontSize = 14.sp)
        }
    }
}

/** Widens a row by [by] on both sides, past the screen's margin to its edges. */
fun Modifier.bleed(by: Dp): Modifier = layout { measurable, constraints ->
    val extra = by.roundToPx() * 2
    val p = measurable.measure(constraints.copy(minWidth = constraints.minWidth + extra, maxWidth = constraints.maxWidth + extra))
    layout(p.width - extra, p.height) { p.place(-extra / 2, 0) }
}

/**
 * Black under the status bar, so the clock and icons don't sit on top of
 * whatever scrolls up beneath them.
 */
@Composable
fun StatusBarScrim(modifier: Modifier = Modifier) {
    Box(modifier.fillMaxWidth().windowInsetsTopHeight(WindowInsets.statusBars).background(Palette.bg.copy(alpha = 0.94f)))
}

/** Grey cards breathing in and out where a page's cards will be. */
@Composable
fun Skeleton() {
    val pulse = rememberInfiniteTransition(label = "skeleton")
    val a by pulse.animateFloat(0.05f, 0.11f, infiniteRepeatable(tween(850, easing = LinearEasing), RepeatMode.Reverse), label = "alpha")
    Column(verticalArrangement = Arrangement.spacedBy(14.dp)) {
        for (h in listOf(150, 96, 210)) {
            Box(Modifier.fillMaxWidth().height(h.dp).clip(RoundedCornerShape(20.dp)).background(Color.White.copy(alpha = a)))
        }
    }
}
