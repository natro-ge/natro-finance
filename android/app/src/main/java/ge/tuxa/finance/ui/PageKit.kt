package ge.tuxa.finance.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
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
    internal var tick by mutableIntStateOf(0)
    fun reload() {
        tick++
    }
}

/** Loads a page when the screen opens, when [keys] change, and on [PageState.reload]. */
@Composable
fun <T> rememberPage(session: DashboardSession, vararg keys: Any?, load: DashboardApi.() -> T): PageState<T> {
    val state = remember { PageState<T>() }
    LaunchedEffect(*keys, state.tick) {
        state.loading = true
        state.error = ""
        session.call({ state.error = it }) { load() }?.let { state.data = it }
        state.loading = false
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
    PullToRefreshBox(state.loading && state.data != null, onRefresh = { state.reload() }, Modifier.fillMaxSize().background(Palette.bg)) {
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

@Composable
fun BackLink(onBack: () -> Unit) {
    Row(Modifier.clip(CircleShape).clickable(onClick = onBack).padding(end = 12.dp, top = 6.dp, bottom = 6.dp),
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
        Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).let { if (onClick != null) it.clickable(onClick = onClick) else it }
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

/** The message a form left, floating over the tab bar for a few seconds. */
@Composable
fun FlashHost(session: DashboardSession, modifier: Modifier = Modifier) {
    val msg = session.flash
    LaunchedEffect(msg) {
        if (msg.isNotEmpty()) {
            kotlinx.coroutines.delay(3500)
            session.flash = ""
        }
    }
    if (msg.isEmpty()) return
    Box(modifier.padding(horizontal = 16.dp).fillMaxWidth().clip(RoundedCornerShape(16.dp)).background(Color(0xF22C2C2E))
        .clickable { session.flash = "" }.padding(horizontal = 16.dp, vertical = 12.dp)) {
        Text(msg, color = Color.White, fontSize = 14.sp)
    }
}
