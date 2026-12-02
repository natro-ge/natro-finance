package ge.tuxa.finance.net

import android.content.Context
import android.os.Build
import ge.tuxa.finance.BuildConfig
import ge.tuxa.finance.data.Event
import ge.tuxa.finance.data.Prefs
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

class ApiException(val kind: Kind, message: String) : Exception(message) {
    enum class Kind {
        /** No connection, timeout: try again later. */
        NETWORK,
        /** The phone was removed on the dashboard. */
        REVOKED,
        /** The server refused the request (bad code, signature, clock). */
        REFUSED,
        /** Something broke on the server. */
        SERVER,
        /** The native dashboard's session ended: unlock again. */
        SESSION,
    }
}


/** The server's app API (internal/web/devices.go) and /ingest/batch. */
class Api(context: Context) {
    private val prefs = Prefs(context)

    /** Registers this phone's keys with a code from the dashboard's Devices page. */
    fun pair(server: String, code: String, name: String): Pair<Long, String> {
        val body = JSONObject()
            .put("code", code).put("name", name)
            .put("upload_key", Keys.uploadPublicKey()).put("login_key", Keys.loginPublicKey())
        val (status, text) = post(server, "/api/app/pair", body.toString(), signed = false)
        val json = parse(text)
        if (status != 200) throw ApiException(ApiException.Kind.REFUSED,
            json?.optString("message")?.takeIf { it.isNotEmpty() } ?: "The server refused pairing ($status).")
        return json!!.getLong("device_id") to json.optString("name")
    }

    /** Sends captured messages; returns each event's answer by client id. */
    fun upload(events: List<Event>): Map<String, String> {
        val list = JSONArray()
        for (e in events) {
            val o = JSONObject().put("client_event_id", e.clientId).put("type", e.kind)
                .put("received_at", e.receivedAt.toString()) // Unix ms: no time zone to get wrong
            when (e.kind) {
                "sms" -> o.put("sender", e.sender).put("body", e.text)
                "notification" -> o.put("package", e.sender).put("title", e.title).put("text", e.text)
            }
            list.put(o)
        }
        val json = ok(signedPost("/ingest/batch", JSONObject().put("events", list).toString()))
        val results = json.getJSONArray("results")
        return buildMap {
            for (i in 0 until results.length()) {
                val r = results.getJSONObject(i)
                put(r.optString("client_event_id"), r.optString("status"))
            }
        }
    }

    fun challenge(): String = ok(signedPost("/api/app/challenge", "{}")).getString("challenge")

    /** The fingerprint login: the session token the dashboard's [DashboardApi] works with. */
    fun loginToken(challenge: String, signature: String): String =
        ok(signedPost("/api/app/login", JSONObject().put("challenge", challenge).put("signature", signature)
            .put("session", "token").toString()))
            .optString("token").ifEmpty {
                // A server from before the native dashboard answers with a WebView ticket.
                throw ApiException(ApiException.Kind.REFUSED, "The server is older than this app: update the server.")
            }

    fun summary(): JSONObject = ok(signedPost("/api/app/summary", "{}"))

    /** Logs a cash expense; the answer has status (stored/duplicate) and a message. */
    fun cash(payload: String): JSONObject {
        val (status, text) = signedPost("/api/app/cash", payload)
        val json = parse(text)
        if (status == 400 && json != null) return json.put("status", "refused")
        return ok(status to text)
    }

    /** The app version the server publishes (version_code 0 = none). */
    fun latestRelease(): JSONObject = ok(signedPost("/api/app/update", "{}"))

    /** Downloads the published APK into [to]; [progress] gets bytes so far. */
    fun downloadApk(to: File, progress: (Long) -> Unit) {
        if (!prefs.paired) throw ApiException(ApiException.Kind.REFUSED, "This phone isn't paired.")
        val url = URL(prefs.server.trimEnd('/') + "/api/app/update/apk")
        val bytes = "{}".toByteArray(Charsets.UTF_8)
        val conn = try {
            url.openConnection() as HttpURLConnection
        } catch (e: IOException) {
            throw ApiException(ApiException.Kind.NETWORK, e.message ?: "Can't reach the server.")
        }
        try {
            prepare(conn, url, bytes, signed = true)
            conn.readTimeout = 60_000
            conn.outputStream.use { it.write(bytes) }
            val status = conn.responseCode
            if (status != 200) {
                val text = conn.errorStream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
                ok(status to text) // throws the right kind
                throw ApiException(ApiException.Kind.SERVER, "Download failed ($status).")
            }
            conn.inputStream.use { input ->
                to.outputStream().use { out ->
                    val buf = ByteArray(64 * 1024)
                    var total = 0L
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        total += n
                        progress(total)
                    }
                }
            }
        } catch (e: IOException) {
            throw ApiException(ApiException.Kind.NETWORK, e.message ?: "Download interrupted.")
        } finally {
            conn.disconnect()
        }
    }

    private fun ok(res: Pair<Int, String>): JSONObject {
        val (status, text) = res
        val json = parse(text)
        return when {
            status == 200 && json != null -> json
            status == 404 -> throw ApiException(ApiException.Kind.REFUSED,
                "The server didn't accept this phone's signature. Check the phone's date and time, or pair it again.")
            status in 500..599 -> throw ApiException(ApiException.Kind.SERVER, "Server error ($status).")
            else -> throw ApiException(ApiException.Kind.REFUSED,
                json?.optString("message")?.takeIf { it.isNotEmpty() } ?: "The server answered $status.")
        }
    }

    private fun signedPost(path: String, body: String): Pair<Int, String> {
        if (!prefs.paired) throw ApiException(ApiException.Kind.REFUSED, "This phone isn't paired.")
        return post(prefs.server, path, body, signed = true)
    }

    private fun post(server: String, path: String, body: String, signed: Boolean): Pair<Int, String> {
        val url = URL(server.trimEnd('/') + path)
        val bytes = body.toByteArray(Charsets.UTF_8)
        val conn = try {
            url.openConnection() as HttpURLConnection
        } catch (e: IOException) {
            throw ApiException(ApiException.Kind.NETWORK, e.message ?: "Can't reach the server.")
        }
        try {
            prepare(conn, url, bytes, signed)
            conn.outputStream.use { it.write(bytes) }
            val status = conn.responseCode
            val text = (if (status < 400) conn.inputStream else conn.errorStream)
                ?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            if (status == 403 && parse(text)?.optString("error") == "revoked") {
                prefs.revoked = true
                throw ApiException(ApiException.Kind.REVOKED, "This phone was removed on the dashboard. Pair it again.")
            }
            return status to text
        } catch (e: IOException) {
            throw ApiException(ApiException.Kind.NETWORK, e.message ?: "Can't reach the server.")
        } finally {
            conn.disconnect()
        }
    }

    private fun prepare(conn: HttpURLConnection, url: URL, bytes: ByteArray, signed: Boolean) {
        conn.requestMethod = "POST"
        conn.connectTimeout = 15_000
        conn.readTimeout = 30_000
        conn.instanceFollowRedirects = false
        conn.doOutput = true
        conn.setFixedLengthStreamingMode(bytes.size)
        conn.setRequestProperty("Content-Type", "application/json")
        conn.setRequestProperty("User-Agent", userAgent)
        if (signed) {
            val ts = System.currentTimeMillis().toString()
            val nonce = Signer.nonce()
            val text = Signer.canonical("POST", url.path, ts, nonce, bytes)
            conn.setRequestProperty("X-Device", prefs.deviceId.toString())
            conn.setRequestProperty("X-Timestamp", ts)
            conn.setRequestProperty("X-Nonce", nonce)
            conn.setRequestProperty("X-Signature", Signer.b64(Keys.signUpload(text.toByteArray(Charsets.UTF_8))))
        }
    }

    private fun parse(text: String): JSONObject? = try {
        JSONObject(text)
    } catch (e: Exception) {
        null
    }

    companion object {
        /** How the app names itself to the server (its logs, the Devices page). */
        val userAgent = "FinanceApp/${BuildConfig.VERSION_NAME} (Android ${Build.VERSION.RELEASE})"
    }
}
