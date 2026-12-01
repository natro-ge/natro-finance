package ge.tuxa.finance.ui

import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.PageSize
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import ge.tuxa.finance.net.BankCard
import kotlin.math.absoluteValue

/**
 * The bank cards as a row you swipe through: the next card peeks in at the
 * edge, a swipe settles on one card at a time (with a tick), the cards
 * beside the current one sit a little smaller and dimmer, and dots below say
 * where you are. One card alone fills the row.
 */
@Composable
fun CardCarousel(cards: List<BankCard>, onOpen: (BankCard) -> Unit) {
    if (cards.size == 1) {
        BankCardView(cards[0], fill = true) { onOpen(cards[0]) }
        return
    }
    val pager = rememberPagerState { cards.size }
    val haptics = LocalHapticFeedback.current
    val first = remember { intArrayOf(pager.settledPage) }
    LaunchedEffect(pager.settledPage) {
        if (pager.settledPage != first[0]) haptics.performHapticFeedback(HapticFeedbackType.SegmentTick)
        first[0] = pager.settledPage
    }
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        HorizontalPager(
            pager, Modifier.fillMaxWidth(), pageSize = Peek, pageSpacing = 10.dp,
            beyondViewportPageCount = 1, key = { cards[it].id },
        ) { i ->
            val away = ((pager.currentPage - i) + pager.currentPageOffsetFraction).absoluteValue.coerceIn(0f, 1f)
            BankCardView(
                cards[i],
                Modifier.graphicsLayer {
                    val s = 1f - 0.07f * away
                    scaleX = s
                    scaleY = s
                    alpha = 1f - 0.4f * away
                },
                fill = true,
            ) { onOpen(cards[i]) }
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
            for (i in cards.indices) {
                val on = i == pager.currentPage
                val w by animateDpAsState(if (on) 18.dp else 6.dp, spring(dampingRatio = 0.7f, stiffness = 500f), label = "dot")
                Box(Modifier.width(w).height(6.dp).clip(CircleShape).background(if (on) Color.White else Color(0x40FFFFFF)))
            }
        }
    }
}

/** A card is 82% of the row: the next one shows at the edge. */
private object Peek : PageSize {
    override fun Density.calculateMainAxisPageSize(availableSpace: Int, pageSpacing: Int): Int = (availableSpace * 0.82f).toInt()
}
