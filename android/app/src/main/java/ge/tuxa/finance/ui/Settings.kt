package ge.tuxa.finance.ui

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings
import android.text.format.DateUtils
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.InputChip
import androidx.compose.material3.InputChipDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import ge.tuxa.finance.BuildConfig
import ge.tuxa.finance.capture.InboxScanner
import ge.tuxa.finance.capture.NotificationCapture
import ge.tuxa.finance.data.Event
import ge.tuxa.finance.data.Outbox
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.net.ApiException
import ge.tuxa.finance.net.Keys
import ge.tuxa.finance.work.Sync
import ge.tuxa.finance.work.Updater
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** The capture settings, from the dashboard's "App settings" link or the app shortcut. */
class SettingsActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        // Always dark, so the system bar icons are always light.
        enableEdgeToEdge(SystemBarStyle.dark(android.graphics.Color.TRANSPARENT), SystemBarStyle.dark(android.graphics.Color.TRANSPARENT))
        super.onCreate(savedInstanceState)
        setContent {
            FinanceTheme {
                SettingsScreen(firstRun = false, onDone = { finish() }, onUnpaired = {
                    startActivity(Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
                    finish()
                })
            }
        }
    }
}

private data class Checks(
    val sms: Boolean,
    val listener: Boolean,
    val battery: Boolean,
    val alerts: Boolean,
)

private fun checks(context: Context) = Checks(
    sms = context.checkSelfPermission(Manifest.permission.RECEIVE_SMS) == PackageManager.PERMISSION_GRANTED &&
        context.checkSelfPermission(Manifest.permission.READ_SMS) == PackageManager.PERMISSION_GRANTED,
    listener = NotificationCapture.enabled(context),
    battery = context.getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(context.packageName),
    alerts = context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED,
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SettingsScreen(firstRun: Boolean, onDone: () -> Unit, onUnpaired: () -> Unit) {
    val context = LocalContext.current
    val prefs = remember { Prefs(context) }
    val outbox = remember { Outbox.get(context) }
    val scope = rememberCoroutineScope()

    var tick by remember { mutableIntStateOf(0) }
    var check by remember { mutableStateOf(checks(context)) }
    var recent by remember { mutableStateOf(emptyList<Event>()) }
    var queued by remember { mutableIntStateOf(0) }
    var note by remember { mutableStateOf("") }
    var senders by remember { mutableStateOf(prefs.senders) }
    var apps by remember { mutableStateOf(prefs.apps) }
    var captureSms by remember { mutableStateOf(prefs.captureSms) }
    var captureNotifications by remember { mutableStateOf(prefs.captureNotifications) }
    var pickApp by remember { mutableStateOf(false) }
    var confirmUnpair by remember { mutableStateOf(false) }

    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) {
        check = checks(context)
        tick++
    }
    LaunchedEffect(tick) {
        while (true) {
            val (r, q) = withContext(Dispatchers.IO) { outbox.recent(40) to outbox.queuedCount() }
            recent = r
            queued = q
            delay(2000)
        }
    }

    val smsPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        check = checks(context)
        if (check.sms) scope.launch(Dispatchers.IO) { InboxScanner.scan(context) }
    }
    val alertPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { check = checks(context) }

    LazyColumn(
        Modifier.fillMaxSize().background(Palette.bg).windowInsetsPadding(WindowInsets.safeDrawing),
        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 20.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        item {
            Column(Modifier.padding(horizontal = 4.dp)) {
                Eyebrow(if (firstRun) "Paired · ${prefs.deviceName}" else "Finance app")
                Text(if (firstRun) "Let it capture" else "Capture settings", color = Color.White, fontSize = 28.sp, fontWeight = FontWeight.Bold)
                if (firstRun) Text("Allow these, so bank messages reach the dashboard even when the app is closed.",
                    color = Palette.text2, fontSize = 14.sp)
            }
        }

        item {
            Glass {
                Eyebrow("Permissions")
                CheckRow("Bank SMS", if (check.sms) "Reads SMS from the senders below" else "Needed to send bank SMS", check.sms) {
                    smsPermission.launch(arrayOf(Manifest.permission.RECEIVE_SMS, Manifest.permission.READ_SMS))
                }
                CheckRow("Bank app notifications",
                    if (check.listener) "Reads notifications from the apps below" else "Turn on “Finance: bank notifications”. If it's greyed out: App info → ⋮ → Allow restricted settings",
                    check.listener) {
                    val i = Intent(Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS)
                        .putExtra(Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME, NotificationCapture.component(context).flattenToString())
                    try { context.startActivity(i) } catch (e: Exception) { context.startActivity(Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)) }
                }
                CheckRow("Not stopped to save battery", if (check.battery) "Android won't put the app to sleep" else "Otherwise uploads can wait for hours", check.battery) {
                    @SuppressLint("BatteryLife")
                    val i = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:${context.packageName}"))
                    context.startActivity(i)
                }
                CheckRow("Problem alerts", if (check.alerts) "Tells you if capturing stops" else "Optional", check.alerts, required = false) {
                    alertPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
                }
                if (!check.listener) {
                    GhostButton("Open App info", {
                        context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}")))
                    }, color = Palette.text2)
                }
            }
        }

        if (firstRun) {
            item { PrimaryButton("Open the dashboard", onDone, Modifier.fillMaxWidth()) }
        }

        item {
            Glass {
                Eyebrow("Uploads")
                val last = prefs.lastUploadAt
                InfoRow(
                    if (queued == 0) "Nothing waiting" else "$queued waiting",
                    when {
                        prefs.lastUploadError.isNotEmpty() -> prefs.lastUploadError
                        last > 0 -> "Last sent " + DateUtils.getRelativeTimeSpanString(last, System.currentTimeMillis(), DateUtils.MINUTE_IN_MILLIS)
                        else -> "Nothing sent yet"
                    },
                    leading = { StatusDot(if (prefs.lastUploadError.isEmpty()) Palette.green else Palette.orange) },
                )
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    GhostButton("Send now", { Sync.uploadNow(context); note = "Sending…" })
                    GhostButton("Test capture", {
                        val now = System.currentTimeMillis()
                        outbox.add(Event(clientId = "test:$now", kind = "test", text = "Test capture", receivedAt = now))
                        Sync.uploadNow(context)
                        note = "Sent a test: it shows as “Server OK” below once the server answers."
                    })
                    GhostButton("Check SMS inbox", {
                        scope.launch {
                            val n = withContext(Dispatchers.IO) { InboxScanner.scan(context) }
                            note = if (n == 0) "No bank SMS were missed." else "Found $n bank SMS the app hadn't sent."
                        }
                    }, enabled = check.sms)
                }
                if (note.isNotEmpty()) Text(note, color = Palette.text2, fontSize = 13.sp)
            }
        }

        item {
            Glass {
                Eyebrow("What to send")
                InfoRow("Bank SMS", "From these senders. Numbers must match exactly; names match in part.", trailing = {
                    Switch(captureSms, { captureSms = it; prefs.captureSms = it }, colors = switchColors())
                })
                Chips(senders, onRemove = { s -> senders = senders - s; prefs.senders = senders }, label = { it })
                AddField("Add sender") { s -> senders = senders + s; prefs.senders = senders }
                Spacer(Modifier.height(4.dp))
                InfoRow("App notifications", "From these apps", trailing = {
                    Switch(captureNotifications, { captureNotifications = it; prefs.captureNotifications = it }, colors = switchColors())
                })
                Chips(apps, onRemove = { a -> apps = apps - a; prefs.apps = apps }, label = { appLabel(context, it) })
                GhostButton("Add app", { pickApp = true })
                Text("Personal SMS and one-time codes never leave the phone.", color = Palette.text3, fontSize = 12.sp)
            }
        }

        item { Eyebrow("Latest", Modifier.padding(start = 4.dp, top = 6.dp)) }
        if (recent.isEmpty()) {
            item { Text("Nothing captured yet.", color = Palette.text2, fontSize = 14.sp, modifier = Modifier.padding(start = 4.dp)) }
        }
        items(recent, key = { it.id }) { e -> EventRow(context, e) { outbox.retry(e.id); Sync.uploadNow(context) } }

        if (Updater.enabled) item { UpdateCard() }

        item {
            Glass {
                Eyebrow("This phone")
                InfoRow(prefs.deviceName.ifEmpty { "Not paired" }, prefs.server)
                GhostButton("Unpair", { confirmUnpair = true }, color = Palette.red)
            }
        }
        if (!firstRun) item { GhostButton("Close", onDone, Modifier.fillMaxWidth()) }
    }

    if (pickApp) AppPicker(context, onDismiss = { pickApp = false }) { pkg ->
        apps = apps + pkg
        prefs.apps = apps
        pickApp = false
    }
    if (confirmUnpair) {
        AlertDialog(
            onDismissRequest = { confirmUnpair = false },
            title = { Text("Unpair this phone?") },
            text = { Text("Its keys are deleted and nothing more is sent. Remove it on the dashboard's Devices page too.") },
            confirmButton = {
                TextButton({
                    confirmUnpair = false
                    Sync.cancelAll(context)
                    Keys.delete()
                    outbox.clear()
                    prefs.clearPairing()
                    onUnpaired()
                }) { Text("Unpair", color = Palette.red) }
            },
            dismissButton = { TextButton({ confirmUnpair = false }) { Text("Keep") } },
        )
    }
}

/** The app's version, and updates from the server (work/Updater.kt). */
@Composable
private fun UpdateCard() {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var release by remember { mutableStateOf<Updater.Release?>(null) }
    var busy by remember { mutableStateOf(false) }
    var progress by remember { mutableStateOf(-1f) }
    var note by remember { mutableStateOf(Updater.lastError(context)) }
    var canInstall by remember { mutableStateOf(Updater.canInstall(context)) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) {
        canInstall = Updater.canInstall(context)
        val err = Updater.lastError(context)
        if (err.isNotEmpty()) note = err
    }
    fun check() {
        busy = true
        note = ""
        scope.launch {
            try {
                release = withContext(Dispatchers.IO) { Updater.check(context) }
                if (release == null) note = "This is the latest version."
            } catch (e: ApiException) {
                note = e.message.orEmpty()
            }
            busy = false
        }
    }
    LaunchedEffect(Unit) { check() }

    Glass {
        Eyebrow("App version")
        val r = release
        InfoRow("Finance ${BuildConfig.VERSION_NAME}",
            if (r != null) "Version ${r.name} is on your server" else "Updates come from your server",
            leading = { StatusDot(if (r != null) Palette.orange else Palette.green) })
        when {
            progress >= 0f -> Text(if (progress < 1f) "Downloading… ${(progress * 100).toInt()}%" else "Installing…",
                color = Palette.text2, fontSize = 13.sp)
            r != null && !canInstall -> {
                Text("Android asks once: allow Finance to install apps, then come back.", color = Palette.text2, fontSize = 13.sp)
                PrimaryButton("Allow updates", { context.startActivity(Updater.allowIntent(context)) }, Modifier.fillMaxWidth())
            }
            r != null -> PrimaryButton("Update to ${r.name}", {
                progress = 0f
                note = ""
                Updater.setError(context, "")
                scope.launch {
                    try {
                        withContext(Dispatchers.IO) { Updater.install(context, r) { p -> progress = p.coerceIn(0f, 1f) } }
                        progress = 1f
                    } catch (e: Exception) {
                        progress = -1f
                        note = e.message ?: "The update failed."
                    }
                }
            }, Modifier.fillMaxWidth())
            else -> GhostButton(if (busy) "Checking…" else "Check for updates", { check() }, enabled = !busy)
        }
        if (note.isNotEmpty()) Text(note, color = Palette.text2, fontSize = 13.sp)
    }
}

@Composable
private fun CheckRow(title: String, detail: String, ok: Boolean, required: Boolean = true, fix: () -> Unit) {
    InfoRow(title, detail,
        leading = { StatusDot(if (ok) Palette.green else if (required) Palette.red else Palette.text3) },
        trailing = { if (!ok) GhostButton("Allow", fix) })
}

@Composable
private fun switchColors() = SwitchDefaults.colors(
    checkedThumbColor = Color.Black, checkedTrackColor = Color.White,
    uncheckedThumbColor = Palette.text2, uncheckedTrackColor = Palette.glass2, uncheckedBorderColor = Color(0x33FFFFFF),
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Chips(values: List<String>, onRemove: (String) -> Unit, label: (String) -> String) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        for (v in values) {
            InputChip(
                selected = false, onClick = { onRemove(v) },
                label = { Text(label(v)) },
                trailingIcon = { Text("×", fontSize = 16.sp, color = Palette.text2) },
                shape = CircleShape,
                colors = InputChipDefaults.inputChipColors(containerColor = Palette.glass, labelColor = Color.White),
                border = InputChipDefaults.inputChipBorder(enabled = true, selected = false, borderColor = Color(0x33FFFFFF)),
            )
        }
    }
}

@Composable
private fun AddField(label: String, onAdd: (String) -> Unit) {
    var text by remember { mutableStateOf("") }
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedTextField(text, { text = it }, label = { Text(label) }, singleLine = true,
            modifier = Modifier.weight(1f), colors = fieldColors())
        GhostButton("Add", {
            if (text.isNotBlank()) onAdd(text.trim())
            text = ""
        }, enabled = text.isNotBlank())
    }
}

@Composable
private fun EventRow(context: Context, e: Event, onRetry: () -> Unit) {
    val (status, color) = when (e.status) {
        Outbox.QUEUED -> (if (e.error.isNotEmpty()) "Waiting · ${e.error}" else "Waiting") to Palette.orange
        Outbox.SENT -> (if (e.kind == "cash") e.error.ifEmpty { "Logged" } else "Sent") to Palette.green
        Outbox.COPY -> "MacroDroid sent it first" to Palette.green
        Outbox.DUPLICATE -> "Already on the server" to Palette.green
        Outbox.IGNORED -> "Not a payment (kept without text)" to Palette.text3
        Outbox.TEST -> "Server OK" to Palette.green
        Outbox.REFUSED -> "Refused · ${e.error}" to Palette.red
        else -> e.status to Palette.text3
    }
    val title = when (e.kind) {
        "sms" -> e.sender
        "notification" -> appLabel(context, e.sender)
        "cash" -> "Cash"
        else -> "Test"
    }
    val text = listOf(e.title, e.text).filter { it.isNotBlank() }.joinToString(" · ").replace('\n', ' ')
    Glass(
        Modifier.clickable(enabled = e.status == Outbox.QUEUED || e.status == Outbox.REFUSED, onClick = onRetry),
        padding = 14.dp,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            StatusDot(color)
            Text(title, color = Color.White, fontSize = 14.sp, fontWeight = FontWeight.Medium, modifier = Modifier.weight(1f),
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(DateUtils.formatDateTime(context, e.receivedAt, DateUtils.FORMAT_SHOW_TIME or DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_ABBREV_MONTH),
                color = Palette.text3, fontSize = 12.sp)
        }
        if (text.isNotEmpty() && e.kind != "test") Text(text, color = Palette.text2, fontSize = 13.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(status, color = color, fontSize = 12.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
    }
}

private fun appLabel(context: Context, pkg: String): String = try {
    val pm = context.packageManager
    pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString()
} catch (e: PackageManager.NameNotFoundException) {
    pkg
}

@Composable
private fun AppPicker(context: Context, onDismiss: () -> Unit, onPick: (String) -> Unit) {
    var filter by remember { mutableStateOf("") }
    val all = remember {
        val pm = context.packageManager
        pm.queryIntentActivities(Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0)
            .map { it.activityInfo.packageName to it.loadLabel(pm).toString() }
            .distinctBy { it.first }
            .sortedBy { it.second.lowercase() }
    }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Capture notifications from") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(filter, { filter = it }, label = { Text("Search") }, singleLine = true,
                    modifier = Modifier.fillMaxWidth(), colors = fieldColors())
                LazyColumn(Modifier.heightIn(max = 380.dp)) {
                    items(all.filter { filter.isBlank() || it.second.contains(filter, true) || it.first.contains(filter, true) }) { (pkg, label) ->
                        Column(Modifier.fillMaxWidth().clip(CircleShape).clickable { onPick(pkg) }.padding(vertical = 10.dp, horizontal = 8.dp)) {
                            Text(label, color = Color.White, fontSize = 15.sp)
                            Text(pkg, color = Palette.text3, fontSize = 12.sp)
                        }
                    }
                }
            }
        },
        confirmButton = { TextButton(onDismiss) { Text("Close") } },
    )
}
