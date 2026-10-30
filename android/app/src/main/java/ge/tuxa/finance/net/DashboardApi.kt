package ge.tuxa.finance.net

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder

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
    val label: String = "",
) {
    fun params(): List<Pair<String, String>> = listOf(
        "q" to q.trim(), "from" to from, "to" to to, "category" to category, "cats" to cats, "internal" to internal, "kind" to kind,
    ).filter { it.second.isNotEmpty() }
}

/**
 * The native dashboard's API (/api/v1, internal/web/api.go), with the session
 * token of one fingerprint login. The token lives only as long as this object.
 */
class DashboardApi(private val server: String, private val token: String) {
    fun meta(): Meta = get("/api/v1/meta")

    fun overview(spent: String, flow: String): Overview = get("/api/v1/overview", listOf("spent" to spent, "flow" to flow))

    fun transactions(query: TxQuery, page: Int): TxPage = get("/api/v1/transactions", query.params() + ("page" to page.toString()))

    fun transaction(id: Long): TxDetail = get("/api/v1/transactions/$id")

    /** Ends the session on the server; the app forgets the token either way. */
    fun logout() {
        request("POST", "/api/v1/logout")
    }

    private inline fun <reified T> get(path: String, params: List<Pair<String, String>> = emptyList()): T {
        val query = params.joinToString("&") { (k, v) -> k + "=" + URLEncoder.encode(v, "UTF-8") }
        val text = request("GET", if (query.isEmpty()) path else "$path?$query")
        return try {
            json.decodeFromString<T>(text)
        } catch (e: IllegalArgumentException) {
            throw ApiException(ApiException.Kind.SERVER, "Unexpected answer from the server: ${e.message}")
        }
    }

    private fun request(method: String, path: String): String {
        val conn = try {
            URL(server.trimEnd('/') + path).openConnection() as HttpURLConnection
        } catch (e: IOException) {
            throw ApiException(ApiException.Kind.NETWORK, e.message ?: "Can't reach the server.")
        }
        try {
            conn.requestMethod = method
            conn.connectTimeout = 15_000
            conn.readTimeout = 30_000
            conn.instanceFollowRedirects = false
            conn.setRequestProperty("Authorization", "Bearer $token")
            conn.setRequestProperty("Accept", "application/json")
            conn.setRequestProperty("User-Agent", Api.userAgent)
            if (method == "POST") {
                conn.doOutput = true
                conn.setFixedLengthStreamingMode(0)
                conn.outputStream.close()
            }
            val status = conn.responseCode
            val text = (if (status < 400) conn.inputStream else conn.errorStream)
                ?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            return when {
                status in 200..299 -> text
                status == 401 -> throw ApiException(ApiException.Kind.SESSION, message(text) ?: "The session ended.")
                status in 500..599 -> throw ApiException(ApiException.Kind.SERVER, message(text) ?: "Server error ($status).")
                status == 404 && message(text) == null -> throw ApiException(ApiException.Kind.REFUSED,
                    "The server doesn't have the native dashboard yet: update it, or turn the native dashboard off in App settings.")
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
        private val json = Json { ignoreUnknownKeys = true }
    }
}
