package store

import (
	"context"
	"database/sql"
	"strconv"
)

// Category names the code refers to directly.
const (
	CatGroceries     = "Groceries"
	CatCash          = "Cash withdrawals"
	CatFees          = "Fees & Interest"
	CatInternal      = "Transfers (internal)"
	CatSalary        = "Income: Salary"
	CatIncomeOther   = "Income: Other"
	CatSubscriptions = "Subscriptions"
	CatTransfersOut  = "Transfers to people"
	CatRepayments    = "Repayments"
)

// icon is a key into the dashboard's icon set (internal/web/icons.go).
type seedCategory struct {
	name, icon, kind string
}

var seedCategories = []seedCategory{
	{"Groceries", "cart", "expense"},
	{"Restaurants & Cafés", "utensils", "expense"},
	{"Food delivery", "scooter", "expense"},
	{"Taxi", "car", "expense"},
	{"Fuel", "fuel", "expense"},
	{"Public transport", "bus", "expense"},
	{"Utilities", "bulb", "expense"},
	{"Mobile & Internet", "wifi", "expense"},
	{"Rent", "home", "expense"},
	{"Health & Pharmacy", "pill", "expense"},
	{"Shopping", "bag", "expense"},
	{"Entertainment", "film", "expense"},
	{"Subscriptions", "repeat", "expense"},
	{"Travel", "plane", "expense"},
	{"Education", "cap", "expense"},
	{"Gifts", "gift", "expense"},
	{"Fees & Interest", "percent", "expense"},
	{"Cash withdrawals", "banknote", "expense"},
	{"Transfers (internal)", "arrows", "transfer"},
	{"Income: Salary", "briefcase", "income"},
	{"Income: Other", "coins", "income"},
}

// seedRules maps a category to merchant patterns ("contains", matched on
// whole words of the normalized merchant name).
var seedRules = []struct {
	category string
	patterns []string
}{
	{"Food delivery", []string{"GLOVO", "WOLT"}},
	{"Taxi", []string{"BOLT", "YANDEX", "MAXIM", "UBER"}},
	{"Groceries", []string{"NIKORA", "CARREFOUR", "SPAR", "FRESCO", "AGROHUB", "GOODWILL", "ORI NABIJI", "NABIJI",
		"EUROPRODUCT", "MAGNITI", "LIBRE", "SMART SUPERMARKET", "ნიკორა", "ორი ნაბიჯი", "ფრესკო", "სპარი"}},
	{"Health & Pharmacy", []string{"AVERSI", "PSP", "GPC", "PHARMADEPOT", "PHARMACY", "CLINIC", "DENTAL", "HOSPITAL", "ავერსი"}},
	{"Mobile & Internet", []string{"MAGTI", "SILKNET", "CELLFIE", "MAGTICOM", "მაგთი", "სილქნეტი"}},
	{"Utilities", []string{"TELASI", "GWP", "TBILISI ENERGY", "ENERGO-PRO", "ENERGO PRO", "თელასი"}},
	{"Fuel", []string{"GULF", "ROMPETROL", "SOCAR", "LUKOIL", "WISSOL", "ვისოლი"}},
	{"Subscriptions", []string{"NETFLIX", "SPOTIFY", "APPLE.COM", "GOOGLE", "YOUTUBE", "OPENAI", "CHATGPT", "ANTHROPIC", "CLAUDE.AI"}},
	{"Public transport", []string{"METROMONEY", "TBILISI TRANSPORT", "TRANSPORT COMPANY"}},
	{"Restaurants & Cafés", []string{"MCDONALDS", "MCDONALD'S", "KFC", "WENDYS", "DUNKIN", "STARBUCKS", "ENTREE", "COFFEE", "CAFE", "RESTAURANT"}},
	{"Entertainment", []string{"CINEMA", "CAVEA", "AMIRANI", "STEAM", "PLAYSTATION"}},
	{"Travel", []string{"BOOKING.COM", "AIRBNB", "WIZZ", "WIZZAIR", "RYANAIR", "PEGASUS", "TURKISH AIRLINES", "GEORGIAN AIRWAYS", "HOTEL"}},
	{"Shopping", []string{"ZARA", "LC WAIKIKI", "ALIEXPRESS", "AMAZON", "TEMU", "IKEA", "ZOOMMER", "ELIT ELECTRONICS", "EAST POINT"}},
}

// seedRulesV2 came from the first real statements (Oct 2026).
var seedRulesV2 = []struct {
	category string
	patterns []string
}{
	{"Taxi", []string{"BOLTTAXI", "BOLT TAXI"}},
	{"Public transport", []string{"ავტობუსი", "მეტრო", "მიკროავტობუსი", "საბაგირო", "METRO", "TTC"}},
	{"Entertainment", []string{"TKT.GE", "BILETEBI", "BILLIARDS", "ბილიარდი"}},
	{"Shopping", []string{"FIX PRICE", "SWOOP"}},
	{"Food delivery", []string{"WOLT GEORGIA"}},
	{"Mobile & Internet", []string{"მაგთიკომი", "სილქნეტი", "სელფი", "ჯეოსელი"}},
}

// seedCategoriesV3 fill gaps seen in real statements.
var seedCategoriesV3 = []seedCategory{
	{CatTransfersOut, "users", "expense"},
	{"Personal care", "scissors", "expense"},
	{"Government & fees", "landmark", "expense"},
}

// seedCategoriesV4 came with shared payments: money people pay back is
// neither income nor spending.
var seedCategoriesV4 = []seedCategory{
	{CatRepayments, "return", "transfer"},
}

var seedRulesV3 = []struct {
	category string
	patterns []string
}{
	{"Shopping", []string{"GLOBALBLUE", "GLOBAL BLUE"}}, // tax-free VAT refunds on shopping
	{"Government & fees", []string{"SA.GOV", "SAMKHARAULI", "SAMKHARAULIS", "PSH.GOV", "MY.GOV", "სახელმწიფო სერვისების"}},
}

// seedVersion is bumped when seed data changes; each version's additions run
// once, so rules the user deleted don't come back on every start.
const seedVersion = 4

func (db *DB) seed(ctx context.Context) error {
	cur, err := Setting(ctx, db, "seed_version")
	if err != nil {
		return err
	}
	have, _ := strconv.Atoi(cur)
	if have >= seedVersion {
		return nil
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if have < 1 {
			if err := insertSeedCategories(ctx, tx, seedCategories); err != nil {
				return err
			}
			if err := insertSeedRules(ctx, tx, seedRules); err != nil {
				return err
			}
		}
		if have < 2 {
			if err := insertSeedRules(ctx, tx, seedRulesV2); err != nil {
				return err
			}
		}
		if have < 3 {
			if err := insertSeedCategories(ctx, tx, seedCategoriesV3); err != nil {
				return err
			}
			if err := insertSeedRules(ctx, tx, seedRulesV3); err != nil {
				return err
			}
		}
		if have < 4 {
			if err := insertSeedCategories(ctx, tx, seedCategoriesV4); err != nil {
				return err
			}
		}
		return SetSetting(ctx, tx, "seed_version", strconv.Itoa(seedVersion))
	})
}

// insertSeedCategories adds built-in categories, unless one of that name or
// identity is already there.
func insertSeedCategories(ctx context.Context, tx *sql.Tx, cats []seedCategory) error {
	for _, c := range cats {
		if _, err := tx.ExecContext(ctx, `INSERT INTO categories (name, icon, kind, builtin)
			SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM categories WHERE name = ? OR builtin = ?)`,
			c.name, c.icon, c.kind, c.name, c.name, c.name); err != nil {
			return err
		}
	}
	return nil
}

func insertSeedRules(ctx context.Context, tx *sql.Tx, rules []struct {
	category string
	patterns []string
}) error {
	for _, r := range rules {
		var catID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM categories WHERE builtin = ?`, r.category).Scan(&catID); err != nil {
			if err == sql.ErrNoRows {
				continue // the user removed that category
			}
			return err
		}
		for _, p := range r.patterns {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO rules (field, match_type, pattern, category_id, origin)
				VALUES ('merchant', 'contains', ?, ?, 'seed')`, p, catID); err != nil {
				return err
			}
		}
	}
	return nil
}
