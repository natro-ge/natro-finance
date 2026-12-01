package ge.tuxa.finance.net

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

// The dashboard's pages as /api/v1 answers them (internal/web/apipages.go).
// Defaults keep a screen working when the server adds or leaves out a field.

@Serializable
data class Bar(
    val label: String,
    val title: String,
    @SerialName("amount_minor") val amount: Long,
    val from: String,
    val to: String,
)

@Serializable
data class Bars(val unit: String = "day", val bars: List<Bar> = emptyList(), @SerialName("avg_minor") val avg: Long = 0)

@Serializable
data class MerchantTotal(
    @SerialName("merchant_id") val merchantId: Long,
    val name: String,
    @SerialName("amount_minor") val amount: Long,
    val count: Int,
)

/** A form's answer: what the dashboard would have flashed. */
@Serializable
data class Message(val message: String = "")

// ---------- Budgets ----------

@Serializable
data class BudgetLine(
    @SerialName("category_id") val categoryId: Long,
    val name: String,
    val icon: String,
    val color: String,
    @SerialName("limit_minor") val limit: Long,
    @SerialName("spent_minor") val spent: Long,
    @SerialName("last_month_minor") val lastMonth: Long,
    @SerialName("average_minor") val average: Long,
    val percent: Long,
)

@Serializable
data class BudgetHistory(
    @SerialName("category_id") val categoryId: Long,
    val name: String,
    val icon: String,
    val color: String,
    @SerialName("limit_minor") val limit: Long,
    val values: List<Long>,
)

@Serializable
data class BudgetsPage(
    val month: String,
    @SerialName("limit_minor") val limit: Long,
    @SerialName("spent_minor") val spent: Long,
    @SerialName("pace_minor") val pace: Long,
    @SerialName("days_left") val daysLeft: Int,
    @SerialName("average_months") val averageMonths: Int,
    val lines: List<BudgetLine>,
    @SerialName("history_months") val historyMonths: List<String> = emptyList(),
    val history: List<BudgetHistory> = emptyList(),
)

// ---------- Net worth ----------

@Serializable
data class Point(val day: String, @SerialName("total_minor") val total: Long)

@Serializable
data class Item(
    val id: Long,
    val name: String,
    val kind: String,
    val currency: String,
    @SerialName("value_minor") val value: Long,
    val date: String,
    @SerialName("gel_minor") val gel: Long,
    @SerialName("has_rate") val hasRate: Boolean,
    val values: List<Point> = emptyList(),
)

@Serializable
data class NetWorthPage(
    @SerialName("total_minor") val total: Long,
    @SerialName("assets_minor") val assets: Long,
    @SerialName("debts_minor") val debts: Long,
    @SerialName("owed_minor") val owed: Long,
    @SerialName("month_start_minor") val monthStart: Long,
    @SerialName("month_label") val monthLabel: String,
    @SerialName("no_rate") val noRate: List<String> = emptyList(),
    val range: Range,
    val chart: List<Point> = emptyList(),
    @SerialName("month_ends") val monthEnds: List<Point> = emptyList(),
    val cards: List<BankCard> = emptyList(),
    val items: List<Item> = emptyList(),
    @SerialName("cash_on") val cashOn: Boolean = false,
    @SerialName("cash_cards") val cashCards: List<BankCard> = emptyList(),
    val currencies: List<String> = listOf("GEL"),
    val today: String = "",
)

// ---------- Subscriptions ----------

@Serializable
data class Recurring(
    val id: Long,
    val name: String,
    @SerialName("merchant_id") val merchantId: Long = 0,
    @SerialName("category_id") val categoryId: Long = 0,
    val category: String = "",
    val icon: String,
    val color: String,
    @SerialName("amount_minor") val amount: Long,
    val currency: String,
    @SerialName("amount_gel_minor") val amountGel: Long,
    val varies: Boolean,
    val period: String,
    val charges: Int,
    @SerialName("first_seen") val firstSeen: String,
    @SerialName("last_seen") val lastSeen: String,
    @SerialName("next_expected") val nextExpected: String,
    @SerialName("days_until") val daysUntil: Int,
    @SerialName("monthly_gel_minor") val monthlyGel: Long,
    val status: String,
)

@Serializable
data class SubscriptionsPage(
    val confirmed: List<Recurring>,
    val candidates: List<Recurring>,
    val dismissed: List<Recurring>,
    @SerialName("monthly_minor") val monthly: Long,
    @SerialName("next_id") val nextId: Long,
)

// ---------- Owed to you ----------

@Serializable
data class OwedShare(
    val id: Long,
    @SerialName("transaction_id") val transactionId: Long,
    val person: String,
    @SerialName("amount_minor") val amount: Long,
    val currency: String,
    val status: String,
    @SerialName("occurred_at") val occurredAt: String,
    val payee: String,
    @SerialName("payment_minor") val payment: Long,
    @SerialName("gel_minor") val gel: Long,
    @SerialName("in_cash") val inCash: Boolean,
    @SerialName("settled_at") val settledAt: String = "",
)

/** A payment that looks like someone paying you back: a [Tx] and what it covers. */
@Serializable
data class Candidate(
    val id: Long,
    @SerialName("occurred_at") val occurredAt: String,
    val payee: String,
    @SerialName("amount_minor") val amount: Long,
    val currency: String,
    val account: String,
    @SerialName("name_match") val nameMatch: Boolean,
    val covers: List<Long> = emptyList(),
)

@Serializable
data class OwedPerson(
    val person: String,
    @SerialName("gel_minor") val gel: Long,
    val shares: List<OwedShare>,
    val candidates: List<Candidate> = emptyList(),
)

@Serializable
data class OwedPage(
    val people: List<OwedPerson>,
    @SerialName("total_minor") val total: Long,
    val settled: List<OwedShare> = emptyList(),
    @SerialName("wallet_on") val walletOn: Boolean = false,
)

// ---------- Goals ----------

@Serializable
data class GoalLink(val value: String, val label: String, val currency: String)

@Serializable
data class GoalChart(
    val labels: List<String> = emptyList(),
    val values: List<Long?> = emptyList(),
    val plan: List<Long?> = emptyList(),
    @SerialName("target_minor") val target: Long = 0,
)

@Serializable
data class Goal(
    val id: Long,
    val name: String,
    @SerialName("target_minor") val target: Long,
    val currency: String,
    @SerialName("target_date") val targetDate: String,
    @SerialName("start_date") val startDate: String,
    val archived: Boolean,
    val links: List<String>,
    @SerialName("current_minor") val current: Long,
    @SerialName("start_minor") val start: Long,
    @SerialName("saved_minor") val saved: Long,
    @SerialName("left_minor") val left: Long,
    val percent: Int,
    val reached: Boolean,
    @SerialName("no_rate") val noRate: Boolean,
    @SerialName("days_left") val daysLeft: Int,
    @SerialName("per_month_minor") val perMonth: Long,
    @SerialName("expected_minor") val expected: Long,
    @SerialName("pace_minor") val pace: Long,
    val eta: String,
    val status: String,
    val chart: GoalChart = GoalChart(),
)

@Serializable
data class GoalsPage(
    val goals: List<Goal>,
    val archived: List<Goal>,
    val links: List<GoalLink>,
    val currencies: List<String>,
    val today: String,
)

// ---------- Monthly report ----------

@Serializable
data class ReportCategory(
    @SerialName("category_id") val categoryId: Long,
    val name: String,
    val icon: String,
    val color: String,
    @SerialName("amount_minor") val amount: Long,
    @SerialName("prev_minor") val prev: Long,
    val count: Int,
    @SerialName("has_prev") val hasPrev: Boolean = false,
    val share: Long = 0,
)

@Serializable
data class ReportDay(val day: Int, @SerialName("amount_minor") val amount: Long, val weekend: Boolean, val from: String)

@Serializable
data class ReportGoal(
    val name: String,
    val currency: String,
    @SerialName("current_minor") val current: Long,
    @SerialName("target_minor") val target: Long,
    @SerialName("saved_minor") val saved: Long,
    val percent: Int,
    val status: String,
)

@Serializable
data class PersonOwed(val person: String, @SerialName("gel_minor") val gel: Long)

@Serializable
data class ReportPage(
    val month: String,
    val prev: String,
    val next: String,
    val partial: Boolean,
    val totals: Totals,
    @SerialName("prev_totals") val prevTotals: Totals,
    @SerialName("prev_label") val prevLabel: String,
    @SerialName("year_ago_minor") val yearAgo: Long? = null,
    @SerialName("avg_minor") val avg: Long,
    @SerialName("avg_months") val avgMonths: Int,
    @SerialName("saved_minor") val saved: Long,
    @SerialName("saved_pct") val savedPct: Long,
    @SerialName("has_income") val hasIncome: Boolean,
    val categories: List<ReportCategory>,
    val income: List<ReportCategory>,
    val merchants: List<MerchantTotal>,
    val largest: List<Tx>,
    val days: List<ReportDay>,
    @SerialName("max_day_minor") val maxDay: Long,
    val budgets: List<Budget>,
    @SerialName("budgets_kept") val budgetsKept: Int,
    val subscriptions: List<Recurring>,
    @SerialName("subs_monthly_minor") val subsMonthly: Long,
    @SerialName("has_net_worth") val hasNetWorth: Boolean,
    @SerialName("net_worth_start_minor") val netWorthStart: Long,
    @SerialName("net_worth_end_minor") val netWorthEnd: Long,
    val goals: List<ReportGoal>,
    val owed: List<PersonOwed>,
    @SerialName("owed_total_minor") val owedTotal: Long,
)

// ---------- Import ----------

@Serializable
data class ImportRecord(
    val id: Long,
    val filename: String,
    val bank: String,
    @SerialName("imported_at") val importedAt: String,
    @SerialName("period_from") val periodFrom: String,
    @SerialName("period_to") val periodTo: String,
    val total: Int,
    val new: Int,
    val matched: Int,
    val dupe: Int,
    val failed: Int,
)

@Serializable
data class PreviewRow(
    val date: String,
    @SerialName("amount_minor") val amount: Long,
    val currency: String,
    val description: String,
    val payee: String,
    val category: String,
    val duplicate: Boolean,
    val matches: Boolean,
)

@Serializable
data class StatementInfo(
    val bank: String,
    val filename: String,
    @SerialName("period_from") val periodFrom: String,
    @SerialName("period_to") val periodTo: String,
    val rows: Int,
    val errors: Int,
    val warnings: List<String> = emptyList(),
)

@Serializable
data class ImportCounts(val new: Int = 0, val duplicate: Int = 0, val matches: Int = 0, val uncategorized: Int = 0)

@Serializable
data class ImportResult(
    val bank: String,
    val total: Int,
    val new: Int,
    val matched: Int,
    val duplicates: Int,
    val failed: Int,
    val uncategorized: Int,
    @SerialName("internal_marked") val internalMarked: Int,
    @SerialName("period_from") val periodFrom: String,
    @SerialName("period_to") val periodTo: String,
)

@Serializable
data class ImportPage(
    val recent: List<ImportRecord> = emptyList(),
    val error: String = "",
    val token: String = "",
    val statement: StatementInfo? = null,
    val preview: List<PreviewRow> = emptyList(),
    val counts: ImportCounts = ImportCounts(),
    val result: ImportResult? = null,
    @SerialName("fx_note") val fxNote: String = "",
)

// ---------- Health ----------

@Serializable
data class SourceHealth(
    val source: String,
    val name: String,
    val last: String,
    val parsed: Int,
    val failed: Int,
    val pending: Int,
    val ignored: Int,
)

@Serializable
data class FailedEvent(
    val id: Long,
    @SerialName("received_at") val receivedAt: String,
    val source: String,
    val error: String,
    val body: String,
)

@Serializable
data class CaptureCompare(
    val source: String,
    val name: String,
    val both: Int,
    @SerialName("token_only") val tokenOnly: Int,
    @SerialName("app_only") val appOnly: Int,
)

@Serializable
data class HealthPage(
    @SerialName("ingest_on") val ingestOn: Boolean,
    @SerialName("token_on") val tokenOn: Boolean,
    @SerialName("bot_on") val botOn: Boolean,
    val sources: List<SourceHealth>,
    val failed: List<FailedEvent>,
    val missing: List<Tx>,
    @SerialName("old_pending") val oldPending: List<Tx>,
    @SerialName("last_imports") val lastImports: Map<String, String> = emptyMap(),
    @SerialName("backup_on") val backupOn: Boolean,
    @SerialName("last_backup") val lastBackup: String,
    @SerialName("backup_late") val backupLate: Boolean,
    val compare: List<CaptureCompare> = emptyList(),
    /** Bank messages still unread after an hour: parsing has stalled. */
    @SerialName("stuck_count") val stuckCount: Int = 0,
    @SerialName("stuck_since") val stuckSince: String = "",
)

// ---------- Rules ----------

@Serializable
data class Rule(
    val id: Long,
    val field: String,
    val match: String,
    val pattern: String,
    @SerialName("category_id") val categoryId: Long,
    val category: String,
    val icon: String,
    val color: String,
    val origin: String,
)

@Serializable
data class Suggestion(
    @SerialName("merchant_id") val merchantId: Long,
    val merchant: String,
    @SerialName("category_id") val categoryId: Long,
    val category: String,
    val icon: String,
    val color: String,
    val count: Int,
)

@Serializable
data class ReviewMerchant(val id: Long, val name: String, val category: String, val count: Int, val uncategorized: Int)

@Serializable
data class Coverage(
    val total: Int,
    val categorized: Int,
    @SerialName("by_user") val byUser: Int,
    val uncategorized: Int,
    val internal: Int,
    val unconverted: Int,
    val percent: Int,
)

@Serializable
data class RulesPage(val rules: List<Rule>, val ai: List<Suggestion>, val review: List<ReviewMerchant>, val coverage: Coverage)

// ---------- Categories ----------

@Serializable
data class CategoryRow(
    val id: Long,
    val name: String,
    val kind: String,
    @SerialName("icon_key") val iconKey: String,
    @SerialName("picked_color") val pickedColor: String,
    val color: String,
    val builtin: Boolean,
    val protected: Boolean,
    val transactions: Int,
    val splits: Int,
    val rules: Int,
    val budget: Boolean,
    val targets: List<Long>,
)

@Serializable
data class CategoryGroup(val title: String, val kind: String, val rows: List<CategoryRow>)

@Serializable
data class CategoriesPage(val groups: List<CategoryGroup>, val icons: List<Choice>, val palette: List<Choice>)

// ---------- Tags ----------

@Serializable
data class TagStat(
    val id: Long,
    val name: String,
    val count: Int,
    @SerialName("spent_minor") val spent: Long,
    val first: String,
    val last: String,
)

@Serializable
data class TagsPage(val tags: List<TagStat>)

@Serializable
data class TagPage(
    val tag: Tag,
    val range: Range,
    val totals: Totals,
    val days: Int,
    val spent: Spent,
    val chart: Bars,
    val merchants: List<MerchantTotal>,
    val rows: List<Tx>,
    val total: Int,
)

// ---------- Trends ----------

@Serializable
data class Series(
    val label: String,
    val color: String,
    val category: String = "",
    val cats: String = "",
    val values: List<Long>,
)

@Serializable
data class Monthly(
    val range: Range,
    val months: List<String>,
    val ranges: List<List<String>> = emptyList(),
    val series: List<Series>,
    val totals: List<Long>,
)

@Serializable
data class YoYMonth(
    val label: String,
    @SerialName("this_minor") val thisYear: Long,
    @SerialName("last_minor") val lastYear: Long? = null,
    @SerialName("this_from") val thisFrom: String,
    @SerialName("this_to") val thisTo: String,
    @SerialName("last_from") val lastFrom: String,
    @SerialName("last_to") val lastTo: String,
)

@Serializable
data class YoYItem(
    val id: Long,
    val name: String,
    val icon: String,
    val color: String,
    @SerialName("this_minor") val thisYear: Long,
    @SerialName("last_minor") val lastYear: Long,
)

@Serializable
data class YoY(
    val names: List<String>,
    val months: List<YoYMonth>,
    @SerialName("this_minor") val thisYear: Long,
    @SerialName("last_minor") val lastYear: Long,
    val compared: Int,
    val from: String = "",
    @SerialName("prev_from") val prevFrom: String = "",
    @SerialName("prev_to") val prevTo: String = "",
    val items: List<YoYItem> = emptyList(),
)

@Serializable
data class MerchantRow(
    @SerialName("merchant_id") val merchantId: Long,
    val name: String,
    @SerialName("amount_minor") val amount: Long,
    val count: Int,
    val last: String,
    val category: String,
    val icon: String,
    val color: String,
)

@Serializable
data class TrendsPage(
    val view: String,
    @SerialName("category_id") val categoryId: Long = 0,
    val category: String = "",
    @SerialName("tag_id") val tagId: Long = 0,
    val tag: String = "",
    @SerialName("summary_range") val summaryRange: Range? = null,
    val totals: Totals? = null,
    @SerialName("per_day_minor") val perDay: Long = 0,
    val spent: Spent? = null,
    @SerialName("in_category") val inCategory: List<MerchantTotal> = emptyList(),
    @SerialName("daily_range") val dailyRange: Range? = null,
    val daily: Bars? = null,
    @SerialName("daily_total_minor") val dailyTotal: Long = 0,
    @SerialName("peak_label") val peakLabel: String = "",
    @SerialName("peak_minor") val peak: Long = 0,
    @SerialName("quiet_days") val quietDays: Int = 0,
    val monthly: Monthly? = null,
    @SerialName("top_range") val topRange: Range? = null,
    @SerialName("top_merchants") val topMerchants: List<MerchantTotal> = emptyList(),
    val yoy: YoY? = null,
    @SerialName("list_range") val listRange: Range? = null,
    val search: String = "",
    val merchants: List<MerchantRow> = emptyList(),
    @SerialName("merchants_full") val merchantsFull: Boolean = false,
)

@Serializable
data class MerchantStats(
    @SerialName("spent_minor") val spent: Long,
    val payments: Int,
    @SerialName("refunds_minor") val refunds: Long,
    @SerialName("largest_minor") val largest: Long,
    val first: String,
    val last: String,
    val months: Int,
)

@Serializable
data class MerchantPage(
    val id: Long,
    val name: String,
    @SerialName("category_id") val categoryId: Long,
    val category: String,
    val icon: String,
    val color: String,
    val range: Range,
    val stats: MerchantStats,
    val chart: Bars,
    val rows: List<Tx>,
    val total: Int,
)

// ---------- Devices and settings ----------

@Serializable
data class Device(
    val id: Long,
    val name: String,
    @SerialName("created_at") val createdAt: String,
    @SerialName("last_seen") val lastSeen: String,
    @SerialName("revoked_at") val revokedAt: String,
)

@Serializable
data class Pairing(val code: String, val server: String, val qr: String, val expires: String)

@Serializable
data class DevicesPage(val devices: List<Device>, val pairing: Pairing? = null)

@Serializable
data class SettingsAccount(
    val id: Long,
    val bank: String,
    val name: String,
    val number: String,
    val currency: String,
    val type: String,
    val color: String,
    @SerialName("iban_masked") val ibanMasked: String,
    val label: String,
)

@Serializable
data class Inflow(
    val iban: String,
    val bank: String,
    val count: Int,
    @SerialName("total_minor") val total: Long,
    val last: String,
    val salary: Boolean,
)

@Serializable
data class SettingsPage(
    @SerialName("owner_names") val ownerNames: String,
    val accounts: List<SettingsAccount>,
    val types: List<String>,
    val inflows: List<Inflow>,
    @SerialName("auth_on") val authOn: Boolean,
    @SerialName("recovery_left") val recoveryLeft: Int,
)

@Serializable
data class RecoveryCodes(val codes: List<String>)
