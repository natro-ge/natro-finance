package ge.tuxa.finance.ui

import android.os.SystemClock
import androidx.compose.animation.AnimatedVisibilityScope
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.animation.SharedTransitionScope
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.ui.graphics.Shape
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.TextAutoSize
import androidx.compose.material3.ripple
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Money
import kotlinx.coroutines.delay
import kotlin.math.min
import kotlin.math.roundToLong

// One feel for the whole app: springs for what moves under the finger or in
// answer to a touch, a long ease-out for what draws itself in (charts,
// numbers, cards as a page appears). Android's "remove animations" setting
// turns all of it off.

object Motion {
    /** Fast out, long settle: things arriving. */
    val decelerate = CubicBezierEasing(0.05f, 0.7f, 0.1f, 1f)
    val emphasized = CubicBezierEasing(0.2f, 0f, 0f, 1f)
    /** How long a chart or a number takes to draw in. */
    const val DRAW_MS = 950
    fun <T> screen() = spring<T>(dampingRatio = 0.9f, stiffness = 420f)
    fun <T> bouncy() = spring<T>(dampingRatio = 0.62f, stiffness = 520f)
}

// ---------- Touch ----------

/**
 * A click that answers the finger: the element sinks a little while pressed
 * and springs back. [pressedScale] closer to 1 for wide rows.
 */
@OptIn(ExperimentalFoundationApi::class)
fun Modifier.pressable(
    enabled: Boolean = true,
    pressedScale: Float = 0.96f,
    // false: only the press scale, no ripple (where a ripple would show the
    // item's bare rectangle, as in the tab bar).
    ripple: Boolean = true,
    onLongClick: (() -> Unit)? = null,
    onClick: () -> Unit,
): Modifier = composed {
    val source = remember { MutableInteractionSource() }
    val pressed by source.collectIsPressedAsState()
    val scale by animateFloatAsState(
        if (pressed) pressedScale else 1f,
        if (pressed) spring(stiffness = Spring.StiffnessHigh) else spring(dampingRatio = 0.45f, stiffness = 520f),
        label = "press",
    )
    this
        .graphicsLayer { scaleX = scale; scaleY = scale }
        .combinedClickable(source, if (ripple) ripple(color = Color.White) else null, enabled = enabled, onLongClick = onLongClick, onClick = onClick)
}

// ---------- A page appearing ----------

/**
 * When a page's content appeared. Cards composed within a moment of it ease
 * in one after another, top to bottom; later ones (scrolled to) just appear.
 */
class Entrance {
    val start = SystemClock.uptimeMillis()
    private var next = 0
    fun take(): Int = next++
}

val LocalEntrance = staticCompositionLocalOf<Entrance?> { null }

/** Eases a card in as its page appears (see [Entrance]). */
fun Modifier.entrance(): Modifier = composed {
    val e = LocalEntrance.current ?: return@composed this
    val index = remember { e.take() }
    val animate = remember { SystemClock.uptimeMillis() - e.start < 450 }
    if (!animate) return@composed this
    val p = remember { Animatable(0f) }
    LaunchedEffect(Unit) {
        delay(min(index, 7) * 55L)
        p.animateTo(1f, tween(620, easing = Motion.decelerate))
    }
    graphicsLayer {
        alpha = p.value
        translationY = (1f - p.value) * 26.dp.toPx()
        val s = 0.97f + 0.03f * p.value
        scaleX = s
        scaleY = s
    }
}

// ---------- Charts ----------

/** 0 → 1 over [Motion.DRAW_MS] whenever [key] changes: read it inside a Canvas so only drawing repeats. */
@Composable
fun rememberDraw(key: Any?): Animatable<Float, *> {
    val a = remember(key) { Animatable(0f) }
    LaunchedEffect(key) { a.animateTo(1f, tween(Motion.DRAW_MS, easing = Motion.decelerate)) }
    return a
}

/** Bar [i] of [n]'s share of the overall progress [p]: they rise one after another. */
fun stagger(p: Float, i: Int, n: Int, spread: Float = 0.45f): Float {
    if (n <= 1) return p
    val start = spread * i / (n - 1)
    return ((p - start) / (1f - spread)).coerceIn(0f, 1f)
}

/**
 * Taps and horizontal drags across a chart report the slot under the finger;
 * a drag ticks as it moves from one slot to the next.
 */
fun Modifier.chartScrub(n: Int, onPick: ((Int) -> Unit)?): Modifier = composed {
    if (onPick == null || n == 0) return@composed this
    val haptics = LocalHapticFeedback.current
    val last = remember { mutableIntStateOf(-1) }
    fun pick(x: Float, width: Int) {
        val i = (x / (width.toFloat() / n)).toInt().coerceIn(0, n - 1)
        if (i != last.intValue) {
            last.intValue = i
            haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
            onPick(i)
        }
    }
    pointerInput(n) { detectTapGestures { pick(it.x, size.width); last.intValue = -1 } }
        .pointerInput(n) {
            detectHorizontalDragGestures(onDragEnd = { last.intValue = -1 }) { change, _ -> pick(change.position.x, size.width) }
        }
}

// ---------- Numbers ----------

/** Numbers already counted up once this session (by key): they only move when they change. */
private val counted = HashSet<String>()

/**
 * An amount that counts to its value: from 0 the first time [key] shows in
 * this session, then from what it showed before.
 */
@Composable
fun AnimatedMoney(
    minor: Long,
    currency: String = "GEL",
    key: String? = null,
    color: Color = Color.White,
    fontSize: TextUnit = 15.sp,
    fontWeight: FontWeight = FontWeight.Bold,
    modifier: Modifier = Modifier,
    short: Boolean = false,
    minFontSize: TextUnit? = null,
) {
    val first = key != null && counted.add(key)
    val from = remember { longArrayOf(if (first) 0L else minor) }
    val target = remember { longArrayOf(if (first) 0L else minor) }
    val p = remember { Animatable(1f) }
    LaunchedEffect(minor) {
        if (minor == target[0] && p.value == 1f) return@LaunchedEffect
        from[0] = from[0] + ((target[0] - from[0]) * p.value.toDouble()).roundToLong()
        target[0] = minor
        p.snapTo(0f)
        p.animateTo(1f, tween(Motion.DRAW_MS, easing = Motion.decelerate))
    }
    val shown = from[0] + ((target[0] - from[0]) * p.value.toDouble()).roundToLong()
    val text = if (short) Money.formatShort(shown, currency) else Money.format(shown, currency)
    FitText(text, color, fontSize, fontWeight, modifier, minFontSize ?: fontSize)
}

/** One line that shrinks (down to [minFontSize]) rather than overflow its box. */
@Composable
fun FitText(
    text: String,
    color: Color,
    fontSize: TextUnit,
    fontWeight: FontWeight = FontWeight.Normal,
    modifier: Modifier = Modifier,
    minFontSize: TextUnit = fontSize,
) {
    val style = TextStyle(color = color, fontSize = fontSize, fontWeight = fontWeight)
    if (minFontSize == fontSize) {
        BasicText(text, modifier, style, maxLines = 1, overflow = TextOverflow.Ellipsis)
    } else {
        BasicText(text, modifier, style, maxLines = 1, overflow = TextOverflow.Ellipsis,
            autoSize = TextAutoSize.StepBased(minFontSize = minFontSize, maxFontSize = fontSize, stepSize = 0.5.sp))
    }
}

// ---------- Shared elements between screens ----------

@OptIn(ExperimentalSharedTransitionApi::class)
val LocalShared = compositionLocalOf<SharedTransitionScope?> { null }

/** The screen transition the current screen is part of. */
val LocalNavScope = compositionLocalOf<AnimatedVisibilityScope?> { null }

/**
 * The same thing on two screens ([key]): when one opens the other, it flies
 * from where it was to where it lands, growing or shrinking on the way.
 */
@OptIn(ExperimentalSharedTransitionApi::class)
@Composable
fun Modifier.sharedThing(key: String, shape: Shape): Modifier {
    val shared = LocalShared.current ?: return this
    val scope = LocalNavScope.current ?: return this
    return with(shared) {
        this@sharedThing.sharedBounds(
            rememberSharedContentState(key), scope,
            enter = fadeIn(tween(260)), exit = fadeOut(tween(260)),
            boundsTransform = { _, _ -> spring(dampingRatio = 0.84f, stiffness = 320f) },
            resizeMode = SharedTransitionScope.ResizeMode.scaleToBounds(),
            clipInOverlayDuringTransition = OverlayClip(shape),
        )
    }
}
