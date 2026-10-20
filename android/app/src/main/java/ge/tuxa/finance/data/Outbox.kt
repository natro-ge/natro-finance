package ge.tuxa.finance.data

import android.content.ContentValues
import android.content.Context
import android.database.Cursor
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper

/** One captured message (or a cash expense) waiting for, or done with, its upload. */
data class Event(
    val id: Long = 0,
    /** Stable for the same message, so a retry or a second capture is a duplicate. */
    val clientId: String,
    /** sms, notification, cash or test. */
    val kind: String,
    /** SMS sender, or the notification's app package. */
    val sender: String = "",
    val title: String = "",
    /** SMS body or notification text. */
    val text: String = "",
    val receivedAt: Long,
    /** cash: the JSON body for /api/app/cash. */
    val payload: String = "",
    val status: String = Outbox.QUEUED,
    val attempts: Int = 0,
    val error: String = "",
    val sentAt: Long = 0,
)

/**
 * Every capture is written here first; the upload worker sends what's queued
 * and keeps retrying until the server answers, so nothing is lost offline.
 */
class Outbox private constructor(context: Context) :
    SQLiteOpenHelper(context.applicationContext, "outbox.db", null, 1) {

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL(
            """CREATE TABLE events (
                id          INTEGER PRIMARY KEY,
                client_id   TEXT    NOT NULL UNIQUE,
                kind        TEXT    NOT NULL,
                sender      TEXT    NOT NULL DEFAULT '',
                title       TEXT    NOT NULL DEFAULT '',
                text        TEXT    NOT NULL DEFAULT '',
                received_at INTEGER NOT NULL,
                payload     TEXT    NOT NULL DEFAULT '',
                status      TEXT    NOT NULL DEFAULT 'queued',
                attempts    INTEGER NOT NULL DEFAULT 0,
                error       TEXT    NOT NULL DEFAULT '',
                sent_at     INTEGER NOT NULL DEFAULT 0,
                created_at  INTEGER NOT NULL
            )"""
        )
        db.execSQL("CREATE INDEX events_status ON events (status, id)")
        db.execSQL("CREATE INDEX events_received ON events (received_at)")
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {}

    /** Queues an event; false if one with the same client id is already here. */
    fun add(e: Event): Boolean {
        val v = ContentValues().apply {
            put("client_id", e.clientId); put("kind", e.kind); put("sender", e.sender)
            put("title", e.title); put("text", e.text); put("received_at", e.receivedAt)
            put("payload", e.payload); put("status", QUEUED); put("created_at", System.currentTimeMillis())
        }
        return writableDatabase.insertWithOnConflict("events", null, v, SQLiteDatabase.CONFLICT_IGNORE) != -1L
    }

    fun queued(limit: Int): List<Event> =
        query("SELECT * FROM events WHERE status = ? ORDER BY id LIMIT ?", QUEUED, limit.toString())

    fun recent(limit: Int): List<Event> = query("SELECT * FROM events ORDER BY id DESC LIMIT ?", limit.toString())

    fun queuedCount(): Int = count("SELECT COUNT(*) FROM events WHERE status = ?", QUEUED)

    /** The newest bank message the server accepted (for "last capture"). */
    fun lastSentCapture(): Long = writableDatabase.rawQuery(
        "SELECT COALESCE(MAX(received_at), 0) FROM events WHERE kind IN ('sms', 'notification') AND status IN (?, ?, ?)",
        arrayOf(SENT, DUPLICATE, COPY)
    ).use { if (it.moveToFirst()) it.getLong(0) else 0 }

    /** The server answered: the event is done (or refused for good). */
    fun finish(id: Long, status: String, error: String = "") {
        writableDatabase.update("events", ContentValues().apply {
            put("status", status); put("error", error); put("sent_at", System.currentTimeMillis())
        }, "id = ?", arrayOf(id.toString()))
    }

    /** A try that didn't get through: it stays queued. */
    fun failed(ids: Collection<Long>, error: String) {
        if (ids.isEmpty()) return
        writableDatabase.execSQL(
            "UPDATE events SET attempts = attempts + 1, error = ? WHERE id IN (${ids.joinToString(",")})",
            arrayOf(error)
        )
    }

    /** Puts a refused or failed event back in the queue. */
    fun retry(id: Long) {
        writableDatabase.update("events", ContentValues().apply { put("status", QUEUED); put("error", "") },
            "id = ?", arrayOf(id.toString()))
    }

    /** Whether an SMS like this one was captured around that time (inbox catch-up). */
    fun hasSimilarSms(sender: String, body: String, at: Long, windowMs: Long): Boolean = count(
        "SELECT COUNT(*) FROM events WHERE kind = 'sms' AND sender = ? AND text = ? AND received_at BETWEEN ? AND ?",
        sender, body, (at - windowMs).toString(), (at + windowMs).toString()
    ) > 0

    /** Drops finished events after a month; the server keeps everything. */
    fun prune(now: Long) {
        writableDatabase.delete("events", "status != ? AND created_at < ?",
            arrayOf(QUEUED, (now - 30L * 24 * 3600 * 1000).toString()))
    }

    fun clear() = writableDatabase.delete("events", null, null)

    private fun count(sql: String, vararg args: String): Int =
        writableDatabase.rawQuery(sql, arrayOf(*args)).use { if (it.moveToFirst()) it.getInt(0) else 0 }

    private fun query(sql: String, vararg args: String): List<Event> =
        writableDatabase.rawQuery(sql, arrayOf(*args)).use { c ->
            buildList { while (c.moveToNext()) add(c.toEvent()) }
        }

    private fun Cursor.toEvent() = Event(
        id = getLong(getColumnIndexOrThrow("id")),
        clientId = getString(getColumnIndexOrThrow("client_id")),
        kind = getString(getColumnIndexOrThrow("kind")),
        sender = getString(getColumnIndexOrThrow("sender")),
        title = getString(getColumnIndexOrThrow("title")),
        text = getString(getColumnIndexOrThrow("text")),
        receivedAt = getLong(getColumnIndexOrThrow("received_at")),
        payload = getString(getColumnIndexOrThrow("payload")),
        status = getString(getColumnIndexOrThrow("status")),
        attempts = getInt(getColumnIndexOrThrow("attempts")),
        error = getString(getColumnIndexOrThrow("error")),
        sentAt = getLong(getColumnIndexOrThrow("sent_at")),
    )

    companion object {
        const val QUEUED = "queued"
        /** The server stored it (it becomes a transaction). */
        const val SENT = "sent"
        /** The server already had it from this phone (a retry). */
        const val DUPLICATE = "duplicate"
        /** MacroDroid had sent the same message first. */
        const val COPY = "copy"
        /** Not a bank message, or a one-time code: the server keeps no text. */
        const val IGNORED = "ignored"
        const val TEST = "test"
        /** The server refused it for good (e.g. a cash amount of 0). */
        const val REFUSED = "refused"

        @Volatile private var instance: Outbox? = null
        fun get(context: Context): Outbox =
            instance ?: synchronized(this) { instance ?: Outbox(context).also { instance = it } }
    }
}
