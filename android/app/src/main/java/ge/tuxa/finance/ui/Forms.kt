package ge.tuxa.finance.ui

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
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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

/** A dialog with a form in it; [confirm] sends it. */
@Composable
fun FormDialog(title: String, confirm: String, onConfirm: () -> Unit, onDismiss: () -> Unit, enabled: Boolean = true, content: @Composable () -> Unit) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) { content() }
        },
        confirmButton = { TextButton(onConfirm, enabled = enabled) { Text(confirm, color = if (enabled) Color.White else Palette.text3) } },
        dismissButton = { TextButton(onDismiss) { Text("Cancel", color = Palette.text2) } },
        containerColor = Color(0xFF1C1C1E),
    )
}

/** Asks before something that can't be undone. */
@Composable
fun ConfirmDialog(title: String, text: String, confirm: String, onConfirm: () -> Unit, onDismiss: () -> Unit, danger: Boolean = true) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = { Text(text) },
        confirmButton = { TextButton({ onDismiss(); onConfirm() }) { Text(confirm, color = if (danger) Palette.red else Color.White) } },
        dismissButton = { TextButton(onDismiss) { Text("Cancel", color = Palette.text2) } },
        containerColor = Color(0xFF1C1C1E),
    )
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
