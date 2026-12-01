package ge.tuxa.finance.ui

import androidx.compose.animation.core.Animatable
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.net.BankCard
import ge.tuxa.finance.net.CardLine
import ge.tuxa.finance.net.TxQuery
import kotlinx.coroutines.launch
import java.time.LocalDate

/**
 * One bank card: the card itself on top (flown in from the list, it tilts
 * under the finger), each currency's balance and where it came from, then
 * the card's transactions by day, all of them or one currency's.
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun CardScreen(session: DashboardSession, start: BankCard, nav: Nav) {
    var card by remember { mutableStateOf(start) }
    val txs = remember { ActivityState() }
    val list = rememberLazyListState()
    // 0: every currency of the card; otherwise one currency's account.
    var only by rememberSaveable { mutableLongStateOf(0L) }
    var recolor by remember { mutableStateOf(false) }
    val send = rememberSend(session)
    val name = card.name.ifEmpty { card.bank }

    LaunchedEffect(only) {
        txs.reset(if (only > 0) TxQuery(account = only.toString()) else TxQuery(card = card.id.toString()))
    }
    LaunchedEffect(txs.generation) {
        snapshotFlow { nearEnd(list) }.collect { near ->
            while (near && txs.page < txs.pages && txs.error.isEmpty() && nearEnd(list)) {
                loadNext(session, txs)
                withFrameNanos { }
            }
        }
    }

    val today = session.meta?.today?.let { runCatching { LocalDate.parse(it) }.getOrNull() } ?: LocalDate.now()
    val entrance = remember { Entrance() }
    PullToRefreshBox(false, onRefresh = { txs.reset(txs.query) }, Modifier.fillMaxSize().background(Palette.bg)) {
        CompositionLocalProvider(LocalEntrance provides entrance) {
            LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = screenPadding(false), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                item { BackLink(nav.back) }
                item { TiltCard(card) }
                item {
                    Row(Modifier.fillMaxWidth().padding(top = 14.dp, bottom = 10.dp), verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Column(Modifier.weight(1f)) {
                            Eyebrow(if (card.number.isNotEmpty()) "Card •• ${card.number}" else "Account")
                            Text(name, color = Color.White, fontSize = 24.sp, fontWeight = FontWeight.Bold, maxLines = 1)
                        }
                        GhostButton("Colour", { recolor = true })
                    }
                }
                item {
                    Glass {
                        CardHead("Balances")
                        for (l in card.lines) BalanceRow(l, card.id, selected = only == l.accountId && only > 0) {
                            if (l.accountId > 0) only = if (only == l.accountId) 0 else l.accountId
                        }
                        if (card.lines.count { it.known } > 1) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text("In all", color = Palette.text2, fontSize = 14.sp, modifier = Modifier.weight(1f))
                                AnimatedMoney(card.gel, key = "card-${card.id}-all", fontSize = 16.sp)
                            }
                        }
                    }
                }
                if (card.lines.size > 1 && card.lines.all { it.accountId > 0 }) item {
                    Box(Modifier.padding(top = 14.dp)) {
                        Choices(listOf("0" to "All") + card.lines.map { it.accountId.toString() to it.currency }, only.toString()) { only = it.toLong() }
                    }
                }
                item {
                    val shown = when {
                        txs.page == 0 && txs.loading -> ""
                        else -> plural(txs.total, "transaction") + if (only > 0) " in " + (card.lines.firstOrNull { it.accountId == only }?.currency ?: "") else ""
                    }
                    Text(shown, color = Palette.text3, fontSize = 13.sp, modifier = Modifier.padding(start = 4.dp, top = 12.dp, bottom = 2.dp))
                }
                var lastDay: LocalDate? = null
                for (t in txs.rows.toList()) {
                    val day = dayOf(t.occurredAt)
                    if (day != null && day != lastDay) {
                        lastDay = day
                        item(key = "day-$day") {
                            Text(dayLabel(day, today), color = Palette.text2, fontSize = 13.sp, fontWeight = FontWeight.SemiBold,
                                modifier = Modifier.padding(start = 4.dp, top = 14.dp, bottom = 4.dp))
                        }
                    }
                    item(key = t.id) { TxRow(t) { nav.open(Route.Transaction(t.id)) } }
                }
                item {
                    when {
                        txs.error.isNotEmpty() -> LoadState(txs.error) { txs.reset(txs.query) }
                        txs.loading -> LoadState("", skeleton = false) {}
                        txs.rows.isEmpty() && txs.page > 0 -> Text("No transactions on this card yet.", color = Palette.text2, fontSize = 14.sp,
                            modifier = Modifier.padding(4.dp))
                    }
                }
            }
        }
    }

    if (recolor) {
        FormDialog("Colour of $name", "Done", onConfirm = { recolor = false }, onDismiss = { recolor = false }) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for ((hex, _) in cardColors) Swatch(hex, hex.equals(card.color, true)) {
                    card = card.copy(color = hex)
                    send("/api/v1/accounts/${card.id}/color", listOf("color" to hex)) {}
                }
            }
            GhostButton("The bank's colour", {
                recolor = false
                send("/api/v1/accounts/${card.id}/color", listOf("color" to "default")) {}
                card = card.copy(color = if (card.bank.contains("Georgia")) "#f26722" else if (card.bank.startsWith("TBC")) "#0086c9" else "#3a3a3c")
            })
        }
    }
}

/** The card, full width; it leans toward where it's touched and springs back when let go. */
@Composable
private fun TiltCard(card: BankCard) {
    val rx = remember { Animatable(0f) }
    val ry = remember { Animatable(0f) }
    val scope = rememberCoroutineScope()
    Box(
        Modifier.fillMaxWidth().padding(top = 8.dp)
            .pointerInput(Unit) {
                awaitEachGesture {
                    fun lean(x: Float, y: Float) {
                        scope.launch { rx.animateTo(-(y / size.height - 0.5f) * 14f, Motion.bouncy()) }
                        scope.launch { ry.animateTo((x / size.width - 0.5f) * 18f, Motion.bouncy()) }
                    }
                    val down = awaitFirstDown(requireUnconsumed = false)
                    lean(down.position.x, down.position.y)
                    while (true) {
                        val e = awaitPointerEvent()
                        val c = e.changes.firstOrNull() ?: break
                        if (!c.pressed) break
                        lean(c.position.x, c.position.y)
                    }
                    scope.launch { rx.animateTo(0f, Motion.bouncy()) }
                    scope.launch { ry.animateTo(0f, Motion.bouncy()) }
                }
            }
            .graphicsLayer {
                rotationX = rx.value
                rotationY = ry.value
                cameraDistance = 14f * density
            },
    ) { BankCardView(card, large = true) }
}

/** One currency of the card: its balance, where it came from, and its GEL worth. Tapping shows only its transactions. */
@Composable
private fun BalanceRow(l: CardLine, cardId: Long, selected: Boolean, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().pressable(pressedScale = 0.98f, onClick = onClick).clip(androidx.compose.foundation.shape.RoundedCornerShape(12.dp))
            .background(if (selected) Palette.glass2 else Color.Transparent).padding(vertical = 8.dp, horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Box(Modifier.size(38.dp).clip(CircleShape).background(Palette.glass2), contentAlignment = Alignment.Center) {
            Text(Money.symbol(l.currency), color = Color.White, fontSize = 16.sp, fontWeight = FontWeight.Bold)
        }
        Column(Modifier.weight(1f)) {
            if (l.known) AnimatedMoney(l.balance, l.currency, key = "card-$cardId-line-${l.currency}", fontSize = 17.sp, minFontSize = 12.sp)
            else Text("No balance yet", color = Palette.text2, fontSize = 15.sp)
            val detail = listOfNotNull(
                l.source.ifEmpty { null },
                l.anchorAt.takeIf { it.isNotEmpty() }?.let { "as of " + shortDate(it) },
                if (l.after > 0) "+${plural(l.after, "capture")} since" else null,
            ).joinToString(" · ")
            if (detail.isNotEmpty()) Text(detail, color = Palette.text3, fontSize = 12.sp, maxLines = 1)
        }
        if (l.known && l.currency != "GEL" && l.hasRate) Text("≈ " + Money.format(l.gel), color = Palette.text2, fontSize = 13.sp, maxLines = 1)
    }
}
