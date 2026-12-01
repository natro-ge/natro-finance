package ge.tuxa.finance.net

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

// The native dashboard's answers from /api/v1 (internal/web/api.go). Amounts
// are minor units; days are YYYY-MM-DD, times RFC 3339.

@Serializable
data class Choice(val value: String, val label: String)

@Serializable
data class Account(
    val id: Long,
    val bank: String,
    val name: String,
    val number: String,
    val currency: String,
    val type: String,
    val color: String,
)

@Serializable
data class Category(
    val id: Long,
    val name: String,
    val kind: String,
    val icon: String,
    val color: String,
    @SerialName("parent_id") val parentId: Long = 0,
)

@Serializable
data class Tag(val id: Long, val name: String)

@Serializable
data class Meta(
    val accounts: List<Account>,
    val categories: List<Category>,
    val tags: List<Tag>,
    val people: List<String>,
    val currencies: List<String>,
    val types: List<Choice>,
    val statuses: List<String>,
    val ranges: List<Choice>,
    @SerialName("first_day") val firstDay: String,
    val today: String,
)

@Serializable
data class Totals(
    @SerialName("spending_minor") val spending: Long,
    @SerialName("income_minor") val income: Long,
    val count: Int,
    val unconverted: Int,
)

@Serializable
data class Range(val value: String, val label: String, val from: String, val to: String)

@Serializable
data class NetWorth(
    @SerialName("total_minor") val total: Long,
    @SerialName("last_month_end_minor") val lastMonthEnd: Long,
    @SerialName("assets_minor") val assets: Long,
    @SerialName("debts_minor") val debts: Long,
    @SerialName("owed_minor") val owed: Long,
    @SerialName("no_rate") val noRate: List<String>,
)

@Serializable
data class BankCard(
    /** Its first account: where the colour is saved. */
    val id: Long = 0,
    val bank: String,
    val name: String,
    val number: String,
    val color: String,
    @SerialName("gel_minor") val gel: Long,
    val lines: List<CardLine>,
)

@Serializable
data class CardLine(
    /** Its account: filters its transactions. 0 from a server before 1 Dec 2026. */
    @SerialName("account_id") val accountId: Long = 0,
    val currency: String,
    val known: Boolean,
    @SerialName("balance_minor") val balance: Long,
    @SerialName("gel_minor") val gel: Long,
    @SerialName("has_rate") val hasRate: Boolean = true,
    /** When the bank last stated the balance, and where. */
    @SerialName("anchor_at") val anchorAt: String = "",
    val source: String = "",
    /** Captures since, not in a statement yet. */
    val after: Int = 0,
)

@Serializable
data class Budget(
    @SerialName("category_id") val categoryId: Long,
    val name: String,
    val icon: String,
    val color: String,
    @SerialName("limit_minor") val limit: Long,
    @SerialName("spent_minor") val spent: Long,
    val percent: Long,
)

@Serializable
data class CategoryTotal(
    @SerialName("category_id") val categoryId: Long,
    val name: String,
    val icon: String,
    val color: String,
    @SerialName("amount_minor") val amount: Long,
    @SerialName("prev_minor") val prev: Long,
    val count: Int,
)

@Serializable
data class Spent(
    val range: Range,
    @SerialName("total_minor") val total: Long,
    @SerialName("compared_with") val comparedWith: String,
    val categories: List<CategoryTotal>,
)

@Serializable
data class FlowPoint(
    val label: String,
    val from: String,
    val to: String,
    @SerialName("income_minor") val income: Long,
    @SerialName("spending_minor") val spending: Long,
)

@Serializable
data class Flow(val range: Range, val points: List<FlowPoint>)

@Serializable
data class MonthNet(
    val month: String,
    @SerialName("income_minor") val income: Long,
    @SerialName("spending_minor") val spending: Long,
) {
    val net: Long get() = income - spending
}

@Serializable
data class Overview(
    val month: String,
    @SerialName("this_month") val thisMonth: Totals,
    @SerialName("last_month") val lastMonth: Totals,
    @SerialName("last_month_so_far") val lastMonthSoFar: Totals,
    @SerialName("year_ago_minor") val yearAgo: Long? = null,
    @SerialName("net_worth") val netWorth: NetWorth,
    val cards: List<BankCard>,
    val budgets: List<Budget>,
    @SerialName("budgets_more") val budgetsMore: Int,
    @SerialName("budget_days_left") val budgetDaysLeft: Int,
    val spent: Spent,
    val flow: Flow,
    val months: List<MonthNet>,
    val latest: List<Tx>,
    val uncategorized: Int,
    @SerialName("has_data") val hasData: Boolean,
)

@Serializable
data class Tx(
    val id: Long,
    @SerialName("occurred_at") val occurredAt: String,
    val payee: String,
    val description: String,
    @SerialName("amount_minor") val amount: Long,
    val currency: String,
    @SerialName("amount_missing") val amountMissing: Boolean,
    @SerialName("gel_minor") val gel: Long? = null,
    @SerialName("original_minor") val original: Long? = null,
    @SerialName("original_currency") val originalCurrency: String = "",
    @SerialName("own_minor") val own: Long? = null,
    @SerialName("account_id") val accountId: Long,
    val account: String,
    val bank: String,
    @SerialName("card_last4") val cardLast4: String = "",
    val type: String,
    val status: String,
    val internal: Boolean,
    @SerialName("category_id") val categoryId: Long,
    val category: String,
    @SerialName("category_origin") val categoryOrigin: String,
    val icon: String,
    val color: String,
    @SerialName("merchant_id") val merchantId: Long,
    val note: String,
    val tags: List<Tag>,
    @SerialName("split_categories") val splitCategories: List<String>,
)

@Serializable
data class TxPage(val rows: List<Tx>, val total: Int, val page: Int, val pages: Int)

@Serializable
data class Split(
    val id: Long,
    @SerialName("category_id") val categoryId: Long,
    val category: String,
    val icon: String,
    val color: String,
    @SerialName("amount_minor") val amount: Long,
)

@Serializable
data class Share(
    val id: Long,
    val person: String,
    @SerialName("amount_minor") val amount: Long,
    val status: String,
)

/** One transaction with its splits and shares: the fields of [Tx] and more. */
@Serializable
data class TxDetail(
    val id: Long,
    @SerialName("occurred_at") val occurredAt: String,
    val payee: String,
    val description: String,
    @SerialName("amount_minor") val amount: Long,
    val currency: String,
    @SerialName("amount_missing") val amountMissing: Boolean,
    @SerialName("gel_minor") val gel: Long? = null,
    @SerialName("original_minor") val original: Long? = null,
    @SerialName("original_currency") val originalCurrency: String = "",
    @SerialName("own_minor") val own: Long? = null,
    val account: String,
    @SerialName("account_id") val accountId: Long = 0,
    @SerialName("card_last4") val cardLast4: String = "",
    val type: String,
    val status: String,
    val internal: Boolean,
    @SerialName("category_id") val categoryId: Long = 0,
    val category: String,
    @SerialName("category_origin") val categoryOrigin: String,
    @SerialName("merchant_id") val merchantId: Long = 0,
    val icon: String,
    val color: String,
    val note: String,
    val tags: List<Tag>,
    @SerialName("split_categories") val splitCategories: List<String>,
    val merchant: String,
    val counterparty: String,
    val sources: String,
    val splits: List<Split>,
    val shares: List<Share>,
)
