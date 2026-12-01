package ge.tuxa.finance.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.MutableTransitionState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import kotlinx.coroutines.launch
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.net.Category

// Form controls in the dashboard's look.

@Composable
fun TextInput(
    value: String,
    onChange: (String) -> Unit,
    label: String,
    modifier: Modifier = Modifier,
    number: Boolean = false,
    singleLine: Boolean = true,
    placeholder: String = "",
) {
    OutlinedTextField(value, onChange, modifier.fillMaxWidth(), label = { Text(label) }, singleLine = singleLine,
        placeholder = if (placeholder.isEmpty()) null else ({ Text(placeholder) }),
        keyboardOptions = if (number) KeyboardOptions(keyboardType = KeyboardType.Decimal) else KeyboardOptions.Default,
        shape = RoundedCornerShape(14.dp), colors = fieldColors())
}

@Composable
fun SwitchRow(title: String, detail: String, checked: Boolean, onChange: (Boolean) -> Unit) {
    InfoRow(title, detail, trailing = {
        Switch(checked, onChange, colors = SwitchDefaults.colors(
            checkedThumbColor = Color.Black, checkedTrackColor = Color.White,
            uncheckedThumbColor = Palette.text2, uncheckedTrackColor = Palette.glass2, uncheckedBorderColor = Color(0x33FFFFFF),
        ))
    })
}

/** A field that opens a list to pick from. */
@Composable
fun <T> Picker(
    label: String,
    options: List<T>,
    selected: T?,
    text: (T) -> String,
    onPick: (T) -> Unit,
    modifier: Modifier = Modifier,
    leading: (@Composable (T) -> Unit)? = null,
) {
    var open by remember { mutableStateOf(false) }
    Box(modifier.fillMaxWidth()) {
        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(Palette.glass)
            .border(1.dp, Color(0x33FFFFFF), RoundedCornerShape(14.dp)).clickable { open = true }.padding(horizontal = 14.dp, vertical = 8.dp)) {
            Text(label, color = Palette.text2, fontSize = 12.sp)
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (selected != null) leading?.invoke(selected)
                Text(selected?.let(text) ?: "Choose…", color = if (selected == null) Palette.text3 else Color.White, fontSize = 15.sp,
                    modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                Glyph(Glyphs.chevronDown, tint = Palette.text2, size = 16.dp)
            }
        }
        DropdownMenu(open, { open = false }, Modifier.heightIn(max = 420.dp)) {
            for (o in options) {
                DropdownMenuItem(
                    text = { Text(text(o), fontWeight = if (o == selected) FontWeight.Bold else FontWeight.Normal) },
                    onClick = { open = false; onPick(o) },
                    leadingIcon = leading?.let { l -> { l(o) } },
                )
            }
        }
    }
}

/** Picks a category, with its icon; [none] adds "Uncategorized" (id 0). */
@Composable
fun CategoryPicker(categories: List<Category>, selectedId: Long, onPick: (Long) -> Unit, label: String = "Category", none: Boolean = false, kind: String? = null) {
    val uncategorized = Category(0, "Uncategorized", "", "none", "#6f737b")
    val options = (if (none) listOf(uncategorized) else emptyList()) + categories.filter { kind == null || it.kind == kind }
    Picker(label, options, options.firstOrNull { it.id == selectedId }, { it.name }, { onPick(it.id) },
        leading = { CategoryBadge(it.icon, it.color, 24.dp) })
}

/** One of a few choices, as chips. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun Choices(options: List<Pair<String, String>>, selected: String, onPick: (String) -> Unit) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for ((value, label) in options) {
            val on = value == selected
            Box(Modifier.clip(CircleShape).background(if (on) Color.White else Palette.glass).border(1.dp, if (on) Color.White else Palette.edge, CircleShape)
                .clickable { onPick(value) }.padding(horizontal = 14.dp, vertical = 8.dp)) {
                Text(label, color = if (on) Color.Black else Color.White, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            }
        }
    }
}

/** A form as a sheet from the bottom; [confirm] sends it. Drag it down or tap outside to close. */
@Composable
fun FormDialog(title: String, confirm: String, onConfirm: () -> Unit, onDismiss: () -> Unit, enabled: Boolean = true, content: @Composable () -> Unit) {
    MotionDialog(onDismiss, sheet = true) { close ->
        SheetCard(title, onDragClose = { close(onDismiss) }) {
            Column(Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) { content() }
            Row(Modifier.fillMaxWidth().padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                GhostButton("Cancel", { close(onDismiss) }, Modifier.weight(1f).heightIn(min = 48.dp), color = Palette.text2)
                PrimaryButton(confirm, { close(onConfirm) }, Modifier.weight(1f), enabled = enabled)
            }
        }
    }
}

/** Asks before something that can't be undone. */
@Composable
fun ConfirmDialog(title: String, text: String, confirm: String, onConfirm: () -> Unit, onDismiss: () -> Unit, danger: Boolean = true) {
    MotionDialog(onDismiss, sheet = false) { close ->
        Column(
            Modifier.padding(32.dp).widthIn(max = 360.dp).fillMaxWidth().clip(RoundedCornerShape(26.dp)).background(Palette.sheet)
                .border(1.dp, Palette.edge, RoundedCornerShape(26.dp)).padding(22.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(title, color = Color.White, fontSize = 19.sp, fontWeight = FontWeight.SemiBold)
            Text(text, color = Palette.text2, fontSize = 14.sp)
            Row(Modifier.fillMaxWidth().padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                GhostButton("Cancel", { close(onDismiss) }, Modifier.weight(1f).heightIn(min = 48.dp), color = Palette.text2)
                Box(Modifier.weight(1f).heightIn(min = 48.dp).clip(CircleShape).background(if (danger) Palette.red else Color.White)
                    .pressable { close { onDismiss(); onConfirm() } }, contentAlignment = Alignment.Center) {
                    Text(confirm, color = if (danger) Color.White else Color.Black, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
                }
            }
        }
    }
}

/** A sheet's frame: a handle and the title to drag it down by, then [content]. */
@Composable
fun SheetCard(title: String, onDragClose: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    val drag = remember { Animatable(0f) }
    val scope = rememberCoroutineScope()
    val limit = with(LocalDensity.current) { 110.dp.toPx() }
    val shape = RoundedCornerShape(topStart = 30.dp, topEnd = 30.dp)
    Column(
        Modifier.widthIn(max = 620.dp).fillMaxWidth().heightIn(max = LocalConfiguration.current.screenHeightDp.dp * 0.9f)
            .graphicsLayer { translationY = drag.value }
            .clip(shape).background(Palette.sheet).border(1.dp, Palette.edge, shape)
            .windowInsetsPadding(WindowInsets.navigationBars).imePadding()
            .padding(start = 20.dp, end = 20.dp, bottom = 16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().draggable(
                rememberDraggableState { d -> scope.launch { drag.snapTo((drag.value + d).coerceAtLeast(0f)) } },
                Orientation.Vertical,
                onDragStopped = { v ->
                    if (drag.value > limit || v > 1400f) onDragClose()
                    else drag.animateTo(0f, Motion.bouncy())
                },
            ).padding(top = 10.dp, bottom = 2.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Box(Modifier.size(width = 38.dp, height = 5.dp).clip(CircleShape).background(Color(0x4DFFFFFF)))
            Text(title, color = Color.White, fontSize = 20.sp, fontWeight = FontWeight.SemiBold,
                modifier = Modifier.fillMaxWidth().padding(top = 14.dp))
        }
        content()
    }
}

/**
 * A dialog that animates in and out: the scrim fades, a sheet rises from the
 * bottom or a card scales in. [content] gets close(then): it animates out,
 * then runs then (which drops the dialog).
 */
@Composable
fun MotionDialog(onDismiss: () -> Unit, sheet: Boolean, content: @Composable (close: (() -> Unit) -> Unit) -> Unit) {
    val shown = remember { MutableTransitionState(false) }
    var then by remember { mutableStateOf<(() -> Unit)?>(null) }
    LaunchedEffect(Unit) { shown.targetState = true }
    val close: (() -> Unit) -> Unit = { action ->
        if (then == null) {
            then = action
            shown.targetState = false
        }
    }
    LaunchedEffect(shown.isIdle, shown.currentState) {
        if (shown.isIdle && !shown.currentState) then?.let { then = null; it() }
    }
    Dialog({ close(onDismiss) }, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        val window = (LocalView.current.parent as? DialogWindowProvider)?.window
        SideEffect {
            window?.setWindowAnimations(0)
            window?.setDimAmount(0f)
        }
        Box(Modifier.fillMaxSize()) {
            AnimatedVisibility(shown, enter = fadeIn(tween(240)), exit = fadeOut(tween(220))) {
                Box(Modifier.fillMaxSize().background(Color(0xA6000000))
                    .clickable(interactionSource = null, indication = null) { close(onDismiss) })
            }
            AnimatedVisibility(
                shown, Modifier.align(if (sheet) Alignment.BottomCenter else Alignment.Center),
                enter = if (sheet) slideInVertically(Motion.screen()) { it } + fadeIn(tween(180))
                else scaleIn(Motion.bouncy(), initialScale = 0.86f) + fadeIn(tween(160)),
                exit = if (sheet) slideOutVertically(tween(240, easing = Motion.emphasized)) { it } + fadeOut(tween(240))
                else scaleOut(tween(170), targetScale = 0.92f) + fadeOut(tween(170)),
            ) { content(close) }
        }
    }
}

/** The row of buttons under a card's content. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ButtonRow(content: @Composable () -> Unit) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { content() }
}

/** A colour to pick: the swatch, ringed when chosen. */
@Composable
fun Swatch(hex: String, on: Boolean, onClick: () -> Unit) {
    Box(Modifier.size(34.dp).clip(CircleShape).border(if (on) 3.dp else 1.dp, if (on) Color.White else Palette.edge, CircleShape)
        .padding(4.dp).clip(CircleShape).background(hexColor(hex)).clickable(onClick = onClick))
}

/** The currencies the dashboard takes, as chips. */
@Composable
fun CurrencyChoice(currencies: List<String>, selected: String, onPick: (String) -> Unit) {
    Choices(currencies.map { it to it }, selected, onPick)
}

/** An amount as the server's forms read it (internal/money): "1234.50", no symbol. */
fun formAmount(minor: Long): String = "%d.%02d".format(minor / 100, kotlin.math.abs(minor % 100))
