package ge.tuxa.finance.ui

import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.security.keystore.KeyPermanentlyInvalidatedException
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.biometric.BiometricManager
import androidx.biometric.BiometricPrompt
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.ContextCompat
import androidx.core.content.IntentCompat
import androidx.core.content.pm.ShortcutInfoCompat
import androidx.core.content.pm.ShortcutManagerCompat
import androidx.core.graphics.drawable.IconCompat
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.lifecycleScope
import ge.tuxa.finance.R
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.net.Api
import ge.tuxa.finance.net.ApiException
import ge.tuxa.finance.net.DashboardApi
import ge.tuxa.finance.net.Keys
import ge.tuxa.finance.net.Signer
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** Where the main screen is: pairing, the checklist after it, or the dashboard. */
enum class Screen { Setup, Checklist, Dashboard }

/** The dashboard's lock: it opens with a fingerprint, and closes when the app sits in the background. */
sealed interface Lock {
    data object Locked : Lock
    data object Unlocking : Lock
    data object Open : Lock
    data class Failed(val message: String, val repair: Boolean = false) : Lock
}

class MainActivity : FragmentActivity() {
    private lateinit var prefs: Prefs
    private var screen by mutableStateOf(Screen.Setup)
    private var lock by mutableStateOf<Lock>(Lock.Locked)
    private var pairLink by mutableStateOf<PairLink?>(null)

    /** The dashboard while it's unlocked; null when locked. */
    private var session by mutableStateOf<DashboardSession?>(null)
    /** A statement shared to the app, waiting for the dashboard to open Import with it. */
    private var sharedFile by mutableStateOf<Uri?>(null)
    /** A screen a natrofinance:// link asked for, waiting for the dashboard (so for the unlock). */
    private var linked by mutableStateOf<Linked?>(null)

    private var stoppedAt = 0L
    private var autoPrompted = false
    private var challenge = ""
    private lateinit var prompt: BiometricPrompt

    override fun onCreate(savedInstanceState: Bundle?) {
        // Always dark, so the system bar icons are always light.
        enableEdgeToEdge(SystemBarStyle.dark(android.graphics.Color.TRANSPARENT), SystemBarStyle.dark(android.graphics.Color.TRANSPARENT))
        super.onCreate(savedInstanceState)
        prefs = Prefs(this)
        prompt = BiometricPrompt(this, ContextCompat.getMainExecutor(this), promptCallback)
        takeIntent(intent)
        refreshScreen()
        publishShortcuts()
        setContent { FinanceTheme { Root() } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        takeIntent(intent)
        refreshScreen()
    }

    private fun takeIntent(intent: Intent?) {
        PairLink.parse(intent?.data)?.let { pairLink = it }
        Linked.parse(intent?.data)?.let { linked = it }
        if (intent?.action == Intent.ACTION_SEND) {
            IntentCompat.getParcelableExtra(intent, Intent.EXTRA_STREAM, Uri::class.java)?.let { sharedFile = it }
        }
    }

    private fun refreshScreen() {
        screen = when {
            !prefs.paired || pairLink != null -> Screen.Setup
            !prefs.setupDone -> Screen.Checklist
            else -> Screen.Dashboard
        }
    }

    override fun onResume() {
        super.onResume()
        refreshScreen()
        if (screen == Screen.Dashboard && lock == Lock.Locked && !autoPrompted && !prefs.revoked) {
            autoPrompted = true
            unlock()
        }
    }

    override fun onStart() {
        super.onStart()
        if (lock == Lock.Open && stoppedAt > 0 && System.currentTimeMillis() - stoppedAt > RELOCK_AFTER) lockNow()
    }

    override fun onStop() {
        super.onStop()
        stoppedAt = System.currentTimeMillis()
    }

    @Composable
    private fun Root() {
        when (screen) {
            Screen.Setup -> SetupScreen(
                link = pairLink,
                pairedWith = if (prefs.paired) prefs.server else null,
                onPaired = {
                    pairLink = null
                    lockNow()
                    refreshScreen()
                },
                onCancel = if (prefs.paired) ({ pairLink = null; refreshScreen() }) else null,
            )
            Screen.Checklist -> SettingsScreen(firstRun = true, onDone = {
                prefs.setupDone = true
                refreshScreen()
                autoPrompted = true
                unlock()
            }, onUnpaired = { refreshScreen() })
            Screen.Dashboard -> Dashboard()
        }
    }

    @Composable
    private fun Dashboard() {
        val s = session
        if (lock == Lock.Open && s != null) {
            NativeDashboard(
                s,
                importFile = sharedFile,
                onImportTaken = { sharedFile = null },
                linked = linked,
                onLinkTaken = { linked = null },
                onCaptureSettings = { startActivity(Intent(this@MainActivity, SettingsActivity::class.java)) },
                onLock = { lockNow() },
            )
        } else {
            LockScreen(
                server = prefs.server, lock = lock, revoked = prefs.revoked,
                onUnlock = { unlock() },
                onSettings = { startActivity(Intent(this@MainActivity, SettingsActivity::class.java)) },
                onPairAgain = { pairLink = null; screen = Screen.Setup },
            )
        }
    }

    // ---------- Fingerprint login ----------

    private fun unlock() {
        if (lock == Lock.Unlocking || lock == Lock.Open) return
        if (prefs.revoked) return
        val can = BiometricManager.from(this).canAuthenticate(BiometricManager.Authenticators.BIOMETRIC_STRONG)
        if (can != BiometricManager.BIOMETRIC_SUCCESS) {
            lock = Lock.Failed("Set up a fingerprint in the phone's settings first: the dashboard opens with it.")
            return
        }
        lock = Lock.Unlocking
        lifecycleScope.launch {
            challenge = try {
                withContext(Dispatchers.IO) { Api(this@MainActivity).challenge() }
            } catch (e: ApiException) {
                lock = Lock.Failed(e.message.orEmpty(), repair = e.kind == ApiException.Kind.REVOKED)
                return@launch
            } catch (e: Exception) {
                lock = Lock.Failed("Unexpected answer from the server: ${e.message}")
                return@launch
            }
            val signature = try {
                Keys.loginSignature()
            } catch (e: KeyPermanentlyInvalidatedException) {
                lock = Lock.Failed(
                    "Fingerprints on this phone changed, so its login key stopped working. " +
                        "Pair the phone again (Devices on the dashboard, from a browser).", repair = true
                )
                return@launch
            } catch (e: Exception) {
                lock = Lock.Failed("The login key can't be used: ${e.message}", repair = true)
                return@launch
            }
            val info = BiometricPrompt.PromptInfo.Builder()
                .setTitle("Open Finance")
                .setSubtitle(Uri.parse(prefs.server).host ?: prefs.server)
                .setNegativeButtonText("Cancel")
                .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG)
                .build()
            prompt.authenticate(info, BiometricPrompt.CryptoObject(signature))
        }
    }

    private val promptCallback = object : BiometricPrompt.AuthenticationCallback() {
        override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult) {
            val sig = result.cryptoObject?.signature
            val signed = try {
                sig!!.update(Signer.loginText(prefs.deviceId, challenge).toByteArray(Charsets.UTF_8))
                Signer.b64(sig.sign())
            } catch (e: Exception) {
                lock = Lock.Failed("Signing in failed: ${e.message}")
                return
            }
            lifecycleScope.launch {
                try {
                    val token = withContext(Dispatchers.IO) { Api(this@MainActivity).loginToken(challenge, signed) }
                    session = DashboardSession(DashboardApi(prefs.server, token), onEnded = ::sessionEnded)
                    lock = Lock.Open
                } catch (e: ApiException) {
                    lock = Lock.Failed(e.message.orEmpty(), repair = e.kind == ApiException.Kind.REVOKED)
                } catch (e: Exception) {
                    lock = Lock.Failed("Unexpected answer from the server: ${e.message}")
                }
            }
        }

        override fun onAuthenticationError(errorCode: Int, errString: CharSequence) {
            lock = when (errorCode) {
                BiometricPrompt.ERROR_USER_CANCELED, BiometricPrompt.ERROR_NEGATIVE_BUTTON, BiometricPrompt.ERROR_CANCELED -> Lock.Locked
                else -> Lock.Failed(errString.toString())
            }
        }
    }

    /** Closes the dashboard: what the screens loaded goes, and the session ends on the server. */
    private fun lockNow() {
        lock = Lock.Locked
        autoPrompted = false
        session?.let { s ->
            session = null
            lifecycleScope.launch(Dispatchers.IO) { runCatching { s.api.logout() } }
        }
    }

    /** The session ran out (or was ended): ask for the fingerprint again. */
    private fun sessionEnded() {
        lockNow()
        unlock()
    }

    private fun publishShortcuts() {
        val cash = ShortcutInfoCompat.Builder(this, "cash")
            .setShortLabel("Log cash")
            .setIcon(IconCompat.createWithResource(this, R.drawable.ic_cash))
            .setIntent(Intent(this, QuickAddActivity::class.java).setAction(Intent.ACTION_VIEW))
            .build()
        val settings = ShortcutInfoCompat.Builder(this, "settings")
            .setShortLabel("Capture settings")
            .setIcon(IconCompat.createWithResource(this, R.drawable.ic_stat))
            .setIntent(Intent(this, SettingsActivity::class.java).setAction(Intent.ACTION_VIEW))
            .build()
        ShortcutManagerCompat.setDynamicShortcuts(this, listOf(cash, settings))
    }

    companion object {
        const val APP_SCHEME = "ge.tuxa.finance"
        /** How long the app can sit in the background before the dashboard locks again. */
        const val RELOCK_AFTER = 2 * 60_000L
    }
}
