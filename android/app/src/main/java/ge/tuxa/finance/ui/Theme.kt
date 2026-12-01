package ge.tuxa.finance.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextFieldColors
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.R

/**
 * The dashboard's look (internal/web/static/app.css): black, frosted-glass
 * cards, white and grey text, solid white primary buttons. Colour is kept for
 * status and data.
 */
object Palette {
    val bg = Color(0xFF000000)
    val glass = Color(0x12FFFFFF)
    val glass2 = Color(0x1FFFFFFF)
    val edge = Color(0x24FFFFFF)
    val text = Color.White
    val text2 = Color(0xFFA1A1A6)
    val text3 = Color(0xFF6E6E73)
    val blue = Color(0xFF0A84FF)
    val green = Color(0xFF30D158)
    val red = Color(0xFFFF453A)
    val orange = Color(0xFFFF9F0A)
    val yellow = Color(0xFFFFD60A)
    /**
     * Floating bars over content (the tab bar). Nearly solid: without a blur
     * behind it, text scrolling under a thinner bar reads through the labels.
     */
    val barGlass = Color(0xF01C1C1E)
    /** Sheets and dialogs. */
    val sheet = Color(0xFF1C1C1E)
}

@Composable
fun FinanceTheme(content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = darkColorScheme(
            primary = Color.White, onPrimary = Color.Black,
            secondary = Palette.blue, onSecondary = Color.White,
            background = Palette.bg, onBackground = Color.White,
            surface = Color(0xFF151517), onSurface = Color.White,
            surfaceVariant = Color(0xFF1C1C1E), onSurfaceVariant = Palette.text2,
            surfaceContainer = Color(0xFF1C1C1E), surfaceContainerHigh = Color(0xFF232325),
            surfaceContainerHighest = Color(0xFF2C2C2E),
            outline = Color(0x33FFFFFF), outlineVariant = Color(0x1FFFFFFF),
            error = Palette.red,
        ),
        content = content,
    )
}

private val cardShape = RoundedCornerShape(20.dp)

/** A frosted-glass card. */
@Composable
fun Glass(modifier: Modifier = Modifier, padding: Dp = 16.dp, content: @Composable ColumnScope.() -> Unit) {
    Column(
        modifier
            .entrance()
            .fillMaxWidth()
            .clip(cardShape)
            .background(Palette.glass)
            .border(1.dp, Palette.edge, cardShape)
            .padding(padding),
        verticalArrangement = Arrangement.spacedBy(10.dp),
        content = content,
    )
}

@Composable
fun PrimaryButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true) {
    Button(
        onClick = onClick, enabled = enabled, shape = CircleShape,
        modifier = modifier.heightIn(min = 48.dp),
        contentPadding = PaddingValues(horizontal = 22.dp, vertical = 12.dp),
        colors = ButtonDefaults.buttonColors(
            containerColor = Color.White, contentColor = Color.Black,
            disabledContainerColor = Palette.glass2, disabledContentColor = Palette.text3,
        ),
    ) { Text(text, fontWeight = FontWeight.SemiBold, fontSize = 15.sp) }
}

@Composable
fun GhostButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, color: Color = Color.White, enabled: Boolean = true) {
    OutlinedButton(
        onClick = onClick, enabled = enabled, shape = CircleShape, modifier = modifier,
        border = BorderStroke(1.dp, Color(0x33FFFFFF)),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
        colors = ButtonDefaults.outlinedButtonColors(contentColor = color, disabledContentColor = Palette.text3),
    ) { Text(text, fontSize = 14.sp) }
}

@Composable
fun Eyebrow(text: String, modifier: Modifier = Modifier) {
    Text(
        text.uppercase(), modifier = modifier, color = Palette.text3,
        fontSize = 12.sp, fontWeight = FontWeight.Medium, letterSpacing = 0.08.em,
    )
}

@Composable
fun StatusDot(color: Color) {
    Box(Modifier.size(8.dp).clip(CircleShape).background(color))
}

/** The app's mark: the dashboard's three bars on a black tile. */
@Composable
fun AppMark(size: Dp = 64.dp) {
    Box(
        Modifier.size(size).clip(RoundedCornerShape(size * 0.22f)).background(Color.Black)
            .border(1.dp, Palette.edge, RoundedCornerShape(size * 0.22f)),
        contentAlignment = Alignment.Center,
    ) {
        Image(painterResource(R.drawable.ic_launcher_bars), null, Modifier.size(size * 1.5f),
            colorFilter = ColorFilter.tint(Color.White))
    }
}

/** A labelled row in a card: title, grey detail, and something on the right. */
@Composable
fun InfoRow(title: String, detail: String, modifier: Modifier = Modifier, leading: @Composable (() -> Unit)? = null, trailing: @Composable (() -> Unit)? = null) {
    Row(modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        leading?.invoke()
        Column(Modifier.weight(1f)) {
            Text(title, color = Palette.text, fontSize = 15.sp, fontWeight = FontWeight.Medium)
            if (detail.isNotEmpty()) Text(detail, color = Palette.text2, fontSize = 13.sp)
        }
        trailing?.invoke()
    }
}

@Composable
fun fieldColors(): TextFieldColors = OutlinedTextFieldDefaults.colors(
    focusedBorderColor = Color.White, unfocusedBorderColor = Color(0x33FFFFFF),
    focusedLabelColor = Color.White, unfocusedLabelColor = Palette.text2, cursorColor = Color.White,
    focusedContainerColor = Palette.glass, unfocusedContainerColor = Palette.glass,
)
