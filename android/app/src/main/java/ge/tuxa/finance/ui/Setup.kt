package ge.tuxa.finance.ui

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.biometric.BiometricManager
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.codescanner.GmsBarcodeScannerOptions
import com.google.mlkit.vision.codescanner.GmsBarcodeScanning
import ge.tuxa.finance.BuildConfig
import ge.tuxa.finance.capture.InboxScanner
import ge.tuxa.finance.data.Outbox
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.net.Api
import ge.tuxa.finance.net.ApiException
import ge.tuxa.finance.net.Keys
import ge.tuxa.finance.work.Sync
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** What a pairing QR code holds: ge.tuxa.finance://pair?server=…&code=… */
data class PairLink(val server: String, val code: String) {
    companion object {
        fun parse(uri: Uri?): PairLink? {
            if (uri == null || uri.scheme != MainActivity.APP_SCHEME || uri.host != "pair") return null
            val server = uri.getQueryParameter("server")?.trim()?.trimEnd('/') ?: return null
            val code = uri.getQueryParameter("code")?.trim() ?: return null
            if (!serverAllowed(server) || code.isEmpty()) return null
            return PairLink(server, code)
        }

        /** HTTPS only; debug builds may use a local server over plain HTTP. */
        fun serverAllowed(s: String): Boolean =
            s.startsWith("https://") || (BuildConfig.DEBUG && s.startsWith("http://"))
    }
}

/** How the phone is called on the dashboard's Devices page. */
fun deviceName(context: Context): String =
    Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)?.takeIf { it.isNotBlank() }
        ?: "${Build.MANUFACTURER} ${Build.MODEL}"

@Composable
fun SetupScreen(link: PairLink?, pairedWith: String?, onPaired: () -> Unit, onCancel: (() -> Unit)?) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var manual by remember { mutableStateOf(false) }
    var server by remember(link) { mutableStateOf(link?.server ?: Prefs(context).server.ifEmpty { BuildConfig.DEFAULT_SERVER }) }
    var code by remember(link) { mutableStateOf(link?.code ?: "") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var needFingerprint by remember { mutableStateOf(false) }

    fun pair(server: String, code: String) {
        val s = server.trim().trimEnd('/')
        if (!PairLink.serverAllowed(s)) {
            error = "The server address must start with https://"
            return
        }
        if (BiometricManager.from(context).canAuthenticate(BiometricManager.Authenticators.BIOMETRIC_STRONG) ==
            BiometricManager.BIOMETRIC_ERROR_NONE_ENROLLED
        ) {
            error = "Add a fingerprint to the phone first (Settings → Security). The dashboard opens with it, and the app's login key needs it."
            needFingerprint = true
            return
        }
        needFingerprint = false
        busy = true
        error = ""
        scope.launch {
            try {
                withContext(Dispatchers.IO) {
                    Keys.create()
                    val (id, name) = Api(context).pair(s, code.trim(), deviceName(context))
                    val prefs = Prefs(context)
                    prefs.server = s
                    prefs.deviceId = id
                    prefs.deviceName = name
                    prefs.revoked = false
                    prefs.setupDone = false
                    // Catch up on the last day of bank SMS, not the whole inbox.
                    prefs.lastInboxScan = System.currentTimeMillis() - 23 * 3600_000L
                    Outbox.get(context)
                    Sync.schedulePeriodic(context)
                    InboxScanner.scan(context)
                }
                onPaired()
            } catch (e: ApiException) {
                error = e.message.orEmpty()
            } catch (e: Exception) {
                error = "Pairing failed: ${e.message}"
            } finally {
                busy = false
            }
        }
    }

    fun scan() {
        error = ""
        val options = GmsBarcodeScannerOptions.Builder().setBarcodeFormats(Barcode.FORMAT_QR_CODE).build()
        GmsBarcodeScanning.getClient(context, options).startScan()
            .addOnSuccessListener { b ->
                val l = PairLink.parse(b.rawValue?.let(Uri::parse))
                if (l == null) error = "That isn't a Finance pairing code." else pair(l.server, l.code)
            }
            .addOnFailureListener { e -> error = "The scanner didn't start: ${e.message}" }
    }

    Column(
        Modifier.fillMaxSize().background(Palette.bg).safeDrawingPadding().verticalScroll(rememberScrollState())
            .padding(horizontal = 20.dp, vertical = 24.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Spacer(Modifier.height(24.dp))
        AppMark(56.dp)
        Text("Pair with your dashboard", color = Color.White, fontSize = 28.sp, fontWeight = FontWeight.Bold)
        if (pairedWith != null) {
            Text("This phone is paired with $pairedWith. Pairing again makes new keys; remove the old entry on the Devices page afterwards.",
                color = Palette.orange, fontSize = 14.sp)
        }
        if (link != null) {
            Glass {
                Text("Pair this phone with", color = Palette.text2, fontSize = 14.sp)
                Text(Uri.parse(link.server).host ?: link.server, color = Color.White, fontSize = 20.sp, fontWeight = FontWeight.SemiBold)
                Text("Only pair with your own server. The phone makes two keys that never leave it.", color = Palette.text2, fontSize = 13.sp)
                PrimaryButton(if (busy) "Pairing…" else "Pair", { pair(link.server, link.code) }, Modifier.fillMaxWidth(), enabled = !busy)
            }
        } else {
            Glass {
                Text("1. On the dashboard, open Devices and tap Pair a phone.", color = Palette.text, fontSize = 15.sp)
                Text("2. Scan the code it shows.", color = Palette.text, fontSize = 15.sp)
                PrimaryButton("Scan pairing code", { scan() }, Modifier.fillMaxWidth(), enabled = !busy)
                GhostButton(if (manual) "Hide" else "Type the code instead", { manual = !manual }, Modifier.fillMaxWidth())
            }
            if (manual) {
                Glass {
                    OutlinedTextField(
                        server, { server = it }, label = { Text("Server") }, singleLine = true,
                        modifier = Modifier.fillMaxWidth(), colors = fieldColors(),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
                    )
                    OutlinedTextField(
                        code, { code = it.uppercase() }, label = { Text("Code, e.g. ABCDE-FGHJK") }, singleLine = true,
                        modifier = Modifier.fillMaxWidth(), colors = fieldColors(),
                        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Characters, keyboardType = KeyboardType.Ascii),
                    )
                    PrimaryButton(if (busy) "Pairing…" else "Pair", { pair(server, code) }, Modifier.fillMaxWidth(),
                        enabled = !busy && code.isNotBlank() && server.isNotBlank())
                }
            }
        }
        if (busy) CircularProgressIndicator(Modifier.size(28.dp).align(Alignment.CenterHorizontally), color = Color.White, strokeWidth = 2.dp)
        if (error.isNotEmpty()) Text(error, color = Palette.red, fontSize = 14.sp)
        if (needFingerprint) GhostButton("Add a fingerprint", {
            val enroll = Intent(Settings.ACTION_BIOMETRIC_ENROLL)
                .putExtra(Settings.EXTRA_BIOMETRIC_AUTHENTICATORS_ALLOWED, BiometricManager.Authenticators.BIOMETRIC_STRONG)
            try { context.startActivity(enroll) } catch (e: Exception) { context.startActivity(Intent(Settings.ACTION_SECURITY_SETTINGS)) }
        }, Modifier.fillMaxWidth())
        onCancel?.let { GhostButton("Cancel", it, Modifier.fillMaxWidth()) }
    }
}

@Composable
fun LockScreen(server: String, lock: Lock, revoked: Boolean, onUnlock: () -> Unit, onSettings: () -> Unit, onPairAgain: () -> Unit) {
    Column(
        Modifier.fillMaxSize().background(Palette.bg).safeDrawingPadding().padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        AppMark(72.dp)
        Spacer(Modifier.height(20.dp))
        Text("Natro Finance", color = Color.White, fontSize = 26.sp, fontWeight = FontWeight.Bold)
        Text(Uri.parse(server).host ?: server, color = Palette.text2, fontSize = 14.sp)
        Spacer(Modifier.height(28.dp))
        val failed = lock as? Lock.Failed
        when {
            revoked -> {
                Text("This phone was removed on the dashboard, so it no longer sends bank messages.",
                    color = Palette.orange, fontSize = 14.sp, textAlign = TextAlign.Center)
                Spacer(Modifier.height(16.dp))
                PrimaryButton("Pair again", onPairAgain)
            }
            lock == Lock.Unlocking -> CircularProgressIndicator(Modifier.size(28.dp), color = Color.White, strokeWidth = 2.dp)
            else -> {
                PrimaryButton("Unlock with fingerprint", onUnlock)
                if (failed != null) {
                    Spacer(Modifier.height(14.dp))
                    Text(failed.message, color = Palette.red, fontSize = 14.sp, textAlign = TextAlign.Center)
                    if (failed.repair) {
                        Spacer(Modifier.height(10.dp))
                        GhostButton("Pair again", onPairAgain)
                    }
                }
            }
        }
        Spacer(Modifier.height(32.dp))
        GhostButton("Capture settings", onSettings, color = Palette.text2)
    }
}
