package ge.tuxa.finance.ui

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.os.Bundle
import android.util.Log
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.MimeTypeMap
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.addCallback
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.biometric.BiometricManager
import androidx.biometric.BiometricPrompt
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.systemBars
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.core.content.pm.ShortcutInfoCompat
import androidx.core.content.pm.ShortcutManagerCompat
import androidx.core.graphics.drawable.IconCompat
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.lifecycleScope
import ge.tuxa.finance.BuildConfig
import ge.tuxa.finance.R
import ge.tuxa.finance.data.Prefs
import ge.tuxa.finance.net.Api
import ge.tuxa.finance.net.ApiException
import ge.tuxa.finance.net.Keys
import ge.tuxa.finance.net.Signer
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.net.URLEncoder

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

    private var web: WebView? = null
    private var stoppedAt = 0L
    private var autoPrompted = false
    private var challenge = ""
    private lateinit var prompt: BiometricPrompt

    private var fileCallback: ValueCallback<Array<Uri>>? = null
    private val pickFile = registerForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        fileCallback?.onReceiveValue(uri?.let { arrayOf(it) })
        fileCallback = null
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        prefs = Prefs(this)
        prompt = BiometricPrompt(this, ContextCompat.getMainExecutor(this), promptCallback)
        takeIntent(intent)
        refreshScreen()
        publishShortcuts()
        onBackPressedDispatcher.addCallback(this) {
            val w = web
            if (screen == Screen.Dashboard && lock == Lock.Open && w != null && w.canGoBack()) {
                w.goBack()
            } else {
                isEnabled = false
                onBackPressedDispatcher.onBackPressed()
                isEnabled = true
            }
        }
        setContent { FinanceTheme { Root() } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        takeIntent(intent)
        refreshScreen()
    }

    private fun takeIntent(intent: Intent?) {
        PairLink.parse(intent?.data)?.let { pairLink = it }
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
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            AndroidView(
                factory = { webView().also { (it.parent as? ViewGroup)?.removeView(it) } },
                modifier = Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.systemBars.union(WindowInsets.ime)),
            )
            if (lock != Lock.Open) {
                LockScreen(
                    server = prefs.server, lock = lock, revoked = prefs.revoked,
                    onUnlock = { unlock() },
                    onSettings = { startActivity(Intent(this@MainActivity, SettingsActivity::class.java)) },
                    onPairAgain = { pairLink = null; screen = Screen.Setup },
                )
            }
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
                    val ticket = withContext(Dispatchers.IO) { Api(this@MainActivity).login(challenge, signed) }
                    openSession(ticket)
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

    /** The server sets the session cookie itself, as for a browser login, then opens the dashboard. */
    private fun openSession(ticket: String) {
        lock = Lock.Open
        webView().postUrl(prefs.server + "/api/app/session", ("ticket=" + URLEncoder.encode(ticket, "UTF-8")).toByteArray())
    }

    /** Closes the dashboard: its session cookie goes, the page goes blank. */
    private fun lockNow() {
        lock = Lock.Locked
        autoPrompted = false
        web?.apply {
            stopLoading()
            loadUrl("about:blank")
            clearHistory()
        }
        CookieManager.getInstance().removeAllCookies(null)
    }

    // ---------- The dashboard's WebView ----------

    @SuppressLint("SetJavaScriptEnabled")
    private fun webView(): WebView = web ?: WebView(this).also { w ->
        w.setBackgroundColor(android.graphics.Color.BLACK)
        w.settings.javaScriptEnabled = true
        w.settings.domStorageEnabled = true
        w.settings.allowFileAccess = false
        w.settings.allowContentAccess = false
        w.settings.setSupportZoom(false)
        w.settings.userAgentString = w.settings.userAgentString + " " + Api.userAgent.substringBefore(" (")
        w.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean = route(request.url)

            override fun onPageStarted(view: WebView, url: String?, favicon: Bitmap?) {
                if (BuildConfig.DEBUG) Log.d("Finance", "page $url, cookie: ${CookieManager.getInstance().getCookie(prefs.server) != null}")
                // Logged out, or the session ran out: back to the fingerprint.
                if (url != null && isLoginPage(Uri.parse(url))) lockNow()
            }
        }
        w.webChromeClient = object : WebChromeClient() {
            override fun onShowFileChooser(view: WebView, callback: ValueCallback<Array<Uri>>, params: FileChooserParams): Boolean {
                fileCallback?.onReceiveValue(null)
                fileCallback = callback
                return try {
                    pickFile.launch(mimeTypes(params.acceptTypes))
                    true
                } catch (e: ActivityNotFoundException) {
                    fileCallback = null
                    false
                }
            }
        }
        web = w
    }

    /** Pages of the server stay in the app; the app's own links open its screens; the rest go to the browser. */
    private fun route(uri: Uri): Boolean {
        if (uri.scheme == APP_SCHEME) {
            when (uri.host) {
                "settings" -> startActivity(Intent(this, SettingsActivity::class.java))
                "pair" -> { takeIntent(Intent(Intent.ACTION_VIEW, uri)); refreshScreen() }
            }
            return true
        }
        val server = Uri.parse(prefs.server)
        if (uri.scheme == server.scheme && uri.host == server.host && uri.port == server.port) {
            if (isLoginPage(uri)) {
                lockNow()
                return true
            }
            return false
        }
        if (uri.scheme == "about") return false
        try {
            startActivity(Intent(Intent.ACTION_VIEW, uri))
        } catch (_: ActivityNotFoundException) {
        }
        return true
    }

    private fun isLoginPage(uri: Uri): Boolean {
        val server = Uri.parse(prefs.server)
        val path = uri.path.orEmpty()
        return uri.host == server.host && (path == "/login" || path == "/setup")
    }

    private fun mimeTypes(accept: Array<String>): Array<String> {
        val types = accept.flatMap { it.split(',') }.map { it.trim() }.filter { it.isNotEmpty() }.map {
            if (it.startsWith(".")) MimeTypeMap.getSingleton().getMimeTypeFromExtension(it.drop(1)) ?: "*/*" else it
        }.distinct()
        return if (types.isEmpty()) arrayOf("*/*") else types.toTypedArray()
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
