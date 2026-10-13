package categorize

import "strconv"

// mccCategories maps card merchant category codes (ISO 18245) to seed
// categories. It's a fallback after rules and the merchant cache, so a rule
// like "NETFLIX -> Subscriptions" still wins over MCC 4899 (cable/streaming).
var mccCategories = map[string]string{
	// Groceries
	"5411": "Groceries", "5412": "Groceries", "5422": "Groceries", "5441": "Groceries", "5451": "Groceries",
	"5462": "Groceries", "5499": "Groceries", "5921": "Groceries",
	// Restaurants & cafés
	"5811": "Restaurants & Cafés", "5812": "Restaurants & Cafés", "5813": "Restaurants & Cafés", "5814": "Restaurants & Cafés",
	// Transport
	"4121": "Taxi",
	"4111": "Public transport", "4112": "Public transport", "4131": "Public transport", "4784": "Public transport",
	"5541": "Fuel", "5542": "Fuel", "5983": "Fuel",
	// Health
	"5912": "Health & Pharmacy", "5122": "Health & Pharmacy", "8011": "Health & Pharmacy", "8021": "Health & Pharmacy",
	"8031": "Health & Pharmacy", "8041": "Health & Pharmacy", "8042": "Health & Pharmacy", "8043": "Health & Pharmacy",
	"8049": "Health & Pharmacy", "8050": "Health & Pharmacy", "8062": "Health & Pharmacy", "8071": "Health & Pharmacy",
	"8099": "Health & Pharmacy", "5975": "Health & Pharmacy", "5976": "Health & Pharmacy",
	// Bills
	"4812": "Mobile & Internet", "4814": "Mobile & Internet", "4816": "Mobile & Internet", "4899": "Mobile & Internet",
	"4900": "Utilities",
	// Shopping
	"5200": "Shopping", "5211": "Shopping", "5251": "Shopping", "5261": "Shopping", "5310": "Shopping", "5311": "Shopping",
	"5331": "Shopping", "5399": "Shopping", "5611": "Shopping", "5621": "Shopping", "5631": "Shopping", "5641": "Shopping",
	"5651": "Shopping", "5655": "Shopping", "5661": "Shopping", "5691": "Shopping", "5699": "Shopping", "5712": "Shopping",
	"5719": "Shopping", "5722": "Shopping", "5732": "Shopping", "5734": "Shopping", "5941": "Shopping", "5942": "Shopping",
	"5943": "Shopping", "5944": "Shopping", "5945": "Shopping", "5948": "Shopping", "5977": "Shopping", "5995": "Shopping",
	"5999": "Shopping", "5964": "Shopping", "5965": "Shopping", "5969": "Shopping",
	// Digital goods & subscriptions
	"5815": "Subscriptions", "5816": "Entertainment", "5817": "Subscriptions", "5818": "Subscriptions", "7372": "Subscriptions",
	// Entertainment
	"7832": "Entertainment", "7841": "Entertainment", "7922": "Entertainment", "7929": "Entertainment", "7932": "Entertainment",
	"7933": "Entertainment", "7941": "Entertainment", "7991": "Entertainment", "7994": "Entertainment", "7996": "Entertainment",
	"7997": "Entertainment", "7998": "Entertainment", "7999": "Entertainment",
	// Travel
	"4411": "Travel", "4511": "Travel", "4722": "Travel", "7011": "Travel", "7012": "Travel", "7512": "Travel", "7513": "Travel",
	// Education
	"8211": "Education", "8220": "Education", "8241": "Education", "8244": "Education", "8249": "Education", "8299": "Education",
	// Gifts
	"5947": "Gifts", "5992": "Gifts",
	// More shopping and leisure seen in real statements
	"5946": "Shopping", "7394": "Shopping", "7032": "Entertainment", "7911": "Entertainment",
	// Personal care
	"7210": "Personal care", "7211": "Personal care", "7216": "Personal care", "7217": "Personal care",
	"7230": "Personal care", "7297": "Personal care", "7298": "Personal care",
	// Government
	"9211": "Government & fees", "9222": "Government & fees", "9311": "Government & fees",
	"9399": "Government & fees", "9402": "Government & fees", "9405": "Government & fees",
}

// MCCCategory returns the seed category name for an MCC ("" if none).
func MCCCategory(mcc string) string {
	if c, ok := mccCategories[mcc]; ok {
		return c
	}
	// Airline (3000–3350) and hotel (3501–3999) brand codes.
	if n, err := strconv.Atoi(mcc); err == nil && ((n >= 3000 && n <= 3350) || (n >= 3501 && n <= 3999)) {
		return "Travel"
	}
	return ""
}
