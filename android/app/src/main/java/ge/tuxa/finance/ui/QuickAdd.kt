package ge.tuxa.finance.ui

import android.app.PendingIntent
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ge.tuxa.finance.data.Event
import ge.tuxa.finance.data.Money
import ge.tuxa.finance.data.Outbox
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.work.Sync
import org.json.JSONObject
import java.util.UUID

/** A category a cash expense can go to (from the widget's data). */
private data class Category(val id: Long, val name: String)

/**
 * Log a cash expense: from the Quick Settings tile or the app shortcut. It's
 * queued like a captured message, so it works offline too.
 */
class QuickAddActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        // Always dark, so the system bar icons are always light.
        enableEdgeToEdge(SystemBarStyle.dark(android.graphics.Color.TRANSPARENT), SystemBarStyle.dark(android.graphics.Color.TRANSPARENT))
        super.onCreate(savedInstanceState)
        val prefs = Prefs(this)
        if (!prefs.paired) {
            Toast.makeText(this, "Pair the Finance app with the dashboard first.", Toast.LENGTH_LONG).show()
            finish()
            return
        }
        val summary = runCatching { JSONObject(prefs.summaryJson) }.getOrNull()
        val categories = buildList {
            val arr = summary?.optJSONArray("categories")
            if (arr != null) for (i in 0 until arr.length()) {
                val c = arr.getJSONObject(i)
                add(Category(c.getLong("id"), c.getString("name")))
            }
        }
        val currencies = summary?.optJSONArray("currencies")?.let { a -> List(a.length()) { a.getString(it) } } ?: listOf("GEL", "USD", "EUR")
        if (summary == null) Sync.refreshSummary(this)
        setContent { FinanceTheme { Sheet(categories, currencies) } }
    }

    private fun save(amountMinor: Long, currency: String, categoryId: Long, note: String) {
        val id = "cash:" + UUID.randomUUID()
        val now = System.currentTimeMillis()
        val payload = JSONObject()
            .put("client_event_id", id).put("amount_minor", amountMinor).put("currency", currency)
            .put("category_id", categoryId).put("note", note).put("at", now)
        Outbox.get(this).add(Event(clientId = id, kind = "cash", text = note.ifEmpty { "Cash" }, receivedAt = now, payload = payload.toString()))
        Sync.uploadNow(this)
        Toast.makeText(this, "Logged ${Money.format(amountMinor, currency)} cash.", Toast.LENGTH_SHORT).show()
        finish()
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun Sheet(categories: List<Category>, currencies: List<String>) {
        var amount by remember { mutableStateOf("") }
        var currency by remember { mutableStateOf(currencies.firstOrNull() ?: "GEL") }
        var category by remember { mutableLongStateOf(0L) }
        var note by remember { mutableStateOf("") }
        val focus = remember { FocusRequester() }
        LaunchedEffect(Unit) { focus.requestFocus() }
        val minor = Money.parse(amount)

        Box(
            Modifier.fillMaxSize().background(Color(0x99000000))
                .clickable(remember { MutableInteractionSource() }, indication = null) { finish() },
            contentAlignment = Alignment.BottomCenter,
        ) {
            Column(
                Modifier.fillMaxWidth()
                    .background(Color(0xFF111113), RoundedCornerShape(topStart = 24.dp, topEnd = 24.dp))
                    .clickable(remember { MutableInteractionSource() }, indication = null) {}
                    .windowInsetsPadding(WindowInsets.navigationBars.union(WindowInsets.ime))
                    .padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                Text("Log cash", color = Color.White, fontSize = 22.sp, fontWeight = FontWeight.Bold)
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        amount, { amount = it }, label = { Text("Amount") }, singleLine = true,
                        modifier = Modifier.weight(1f).focusRequester(focus), colors = fieldColors(),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                    )
                    for (c in currencies) Choice(Money.symbol(c), currency == c) { currency = c }
                }
                OutlinedTextField(note, { note = it }, label = { Text("What for (e.g. taxi)") }, singleLine = true,
                    modifier = Modifier.fillMaxWidth(), colors = fieldColors())
                if (categories.isNotEmpty()) {
                    Eyebrow("Category")
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Choice("From the note", category == 0L) { category = 0L }
                        for (c in categories) Choice(c.name, category == c.id) { category = c.id }
                    }
                }
                PrimaryButton(
                    if (minor != null && minor > 0) "Log ${Money.format(minor, currency)}" else "Log",
                    { if (minor != null && minor > 0) save(minor, currency, category, note.trim()) },
                    Modifier.fillMaxWidth(), enabled = minor != null && minor > 0,
                )
            }
        }
    }

    @Composable
    private fun Choice(label: String, selected: Boolean, onClick: () -> Unit) {
        FilterChip(
            selected = selected, onClick = onClick, label = { Text(label) }, shape = CircleShape,
            colors = FilterChipDefaults.filterChipColors(
                containerColor = Palette.glass, labelColor = Color.White,
                selectedContainerColor = Color.White, selectedLabelColor = Color.Black,
            ),
            border = FilterChipDefaults.filterChipBorder(enabled = true, selected = selected, borderColor = Color(0x33FFFFFF)),
        )
    }
}

/** Quick Settings tile: "Log cash". */
class CashTileService : TileService() {
    override fun onStartListening() {
        qsTile?.apply {
            state = Tile.STATE_INACTIVE
            updateTile()
        }
    }

    override fun onClick() {
        val intent = Intent(this, QuickAddActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        if (Build.VERSION.SDK_INT >= 34) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
        } else {
            @Suppress("DEPRECATION")
            startActivityAndCollapse(intent)
        }
    }
}
