package ge.tuxa.finance.net

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.util.UUID

/**
 * Activity's filters, as the dashboard's Transactions page takes them. [label]
 * names a filter that came from elsewhere ("Groceries · This month").
 */
data class TxQuery(
    val q: String = "",
    val from: String = "",
    val to: String = "",
    /** A category id, or "none" for uncategorized. */
    val category: String = "",
    /** Several category ids: a chart's "Other". */
    val cats: String = "",
    /** "yes" or "no": own transfers only, or none. */
    val internal: String = "",
    /** "spending" or "income": only what the totals count as such. */
    val kind: String = "",
    val merchant: String = "",
    val tag: String = "",
    val account: String = "",
    /** Every account of a bank card (an account id of it): all its currencies. */
    val card: String = "",
    val status: String = "",
    val label: String = "",
) {
    fun params(): List<Pair<String, String>> = listOf(
        "q" to q.trim(), "from" to from, "to" to to, "category" to category, "cats" to cats, "internal" to internal, "kind" to kind,
        "merchant" to merchant, "tag" to tag, "account" to account, "card" to card, "status" to status,
    ).filter { it.second.isNotEmpty() }
}

/**
 * The dashboard's API (/api/v1, internal/web/api.go and apiweb.go), with the
 * session token of one fingerprint login. The token lives only as long as
 * this object. Pages come back as their data; forms take the web forms'
 * fields and answer with the message the web would have shown.
 */
class DashboardApi(private val server: String, private val token: String) {
    fun meta(): Meta = page("/api/v1/meta")

    fun overview(spent: String, flow: String): Overview = page("/api/v1/overview", listOf("spent" to spent, "flow" to flow))

    fun transactions(query: TxQuery, page: Int): TxPage = page("/api/v1/transactions", query.params() + ("page" to page.toString()))

    fun transaction(id: Long): TxDetail = page("/api/v1/transactions/$id")

    /** A page of the dashboard: /api/v1 + [path] (e.g. "/budgets"), with its query parameters. */
    inline fun <reified T> page(path: String, params: List<Pair<String, String>> = emptyList()): T {
        val query = params.filter { it.second.isNotEmpty() }.joinToString("&") { (k, v) -> k + "=" + enc(v) }
        return decode(request("GET", if (query.isEmpty()) path else "$path?$query"))
    }

    /** Sends a form; the answer is a page, a transaction, or a [Message]. */
    inline fun <reified T> form(path: String, fields: List<Pair<String, String>> = emptyList()): T =
        decode(request("POST", path, fields.joinToString("&") { (k, v) -> k + "=" + enc(v) }.toByteArray(), "application/x-www-form-urlencoded"))

    /** Sends a form and returns the dashboard's message about it. */
    fun send(path: String, fields: List<Pair<String, String>> = emptyList()): String = form<Message>(path, fields).message

    /** Uploads a file as the web's file field [field], with other fields. */
    inline fun <reified T> upload(path: String, field: String, filename: String, bytes: ByteArray, fields: List<Pair<String, String>> = emptyList()): T {
        val boundary = "finance-" + UUID.randomUUID()
        return decode(request("POST", path, multipart(boundary, field, filename, bytes, fields), "multipart/form-data; boundary=$boundary"))
    }

    @PublishedApi
    internal fun multipart(boundary: String, field: String, filename: String, bytes: ByteArray, fields: List<Pair<String, String>>): ByteArray {
        val body = ByteArrayOutputStream()
        fun line(s: String) = body.write((s + "\r\n").toByteArray())
        for ((k, v) in fields) {
            line("--$boundary"); line("Content-Disposition: form-data; name=\"$k\""); line(""); line(v)
        }
        line("--$boundary")
        line("Content-Disposition: form-data; name=\"$field\"; filename=\"${filename.replace("\"", "")}\"")
        line("Content-Type: application/octet-stream")
        line("")
        body.write(bytes)
        line("")
        line("--$boundary--")
        return body.toByteArray()
    }

    /** Ends the session on the server; the app forgets the token either way. */
    fun logout() {
        request("POST", "/api/v1/logout", ByteArray(0), "application/x-www-form-urlencoded")
    }

    @PublishedApi
    internal fun enc(v: String): String = URLEncoder.encode(v, "UTF-8")

    @PublishedApi
    internal inline fun <reified T> decode(text: String): T = try {
        json.decodeFromString<T>(text)
    } catch (e: IllegalArgumentException) {
        throw ApiException(ApiException.Kind.SERVER, "Unexpected answer from the server: ${e.message}")
    }

    @PublishedApi
    internal fun request(method: String, path: String, body: ByteArray? = null, contentType: String? = null): String {
        val conn = try {
            URL(server.trimEnd('/') + path).openConnection() as HttpURLConnection
        } catch (e: IOException) {
            throw ApiException(ApiException.Kind.NETWORK, e.message ?: "Can't reach the server.")
        }
        try {
            conn.requestMethod = method
            conn.connectTimeout = 15_000
            conn.readTimeout = 60_000
            conn.instanceFollowRedirects = false
            conn.setRequestProperty("Authorization", "Bearer $token")
            conn.setRequestProperty("Accept", "application/json")
            conn.setRequestProperty("User-Agent", Api.userAgent)
            if (body != null) {
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", contentType)
                conn.setFixedLengthStreamingMode(body.size)
                conn.outputStream.use { it.write(body) }
            }
            val status = conn.responseCode
            val text = (if (status < 400) conn.inputStream else conn.errorStream)
                ?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            return when {
                status in 200..299 -> text
                status == 401 -> throw ApiException(ApiException.Kind.SESSION, message(text) ?: "The session ended.")
                status in 500..599 -> throw ApiException(ApiException.Kind.SERVER, message(text) ?: "Server error ($status).")
                status == 404 && message(text) == null -> throw ApiException(ApiException.Kind.REFUSED,
                    "The server doesn't know this yet: update the server.")
                else -> throw ApiException(ApiException.Kind.REFUSED, message(text) ?: "The server answered $status.")
            }
        } catch (e: IOException) {
            throw ApiException(ApiException.Kind.NETWORK, e.message ?: "Can't reach the server.")
        } finally {
            conn.disconnect()
        }
    }

    private fun message(text: String): String? = try {
        json.parseToJsonElement(text).jsonObject["message"]?.jsonPrimitive?.content?.takeIf { it.isNotEmpty() }
    } catch (e: Exception) {
        null
    }

    companion object {
        @PublishedApi
        internal val json = Json { ignoreUnknownKeys = true }
    }
}
