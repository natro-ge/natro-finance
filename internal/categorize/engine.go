package categorize

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// Input is what the engine looks at for one transaction.
type Input struct {
	Merchant           string // normalized merchant name
	Description        string // full bank text
	Counterparty       string
	Type               string
	Amount             int64
	MerchantCategoryID int64  // merchant cache (0 = unknown)
	MCC                string // card merchant category code, if any
	AICategoryID       int64  // unconfirmed AI suggestion for the merchant (0 = none)
	// The merchant and the charge as a subscription prices it (store.ChargeOf):
	// at a merchant with a confirmed subscription, only the plan's charges go
	// under Subscriptions; anything else bought there is categorized as if
	// the subscription weren't there.
	MerchantID     int64
	ChargeAmount   int64
	ChargeCurrency string
}

// Result is the chosen category (CategoryID 0 = uncategorized).
type Result struct {
	CategoryID int64
	Origin     string // store category_origin value
	RuleID     int64
}

type compiledRule struct {
	store.Rule
	folded string
	re     *regexp.Regexp
}

// Engine holds the rules and category lookups. Build a new one after rules change.
type Engine struct {
	rules     []compiledRule
	catByName map[string]int64            // built-in categories by their seeded name
	plans     map[int64][]store.Recurring // confirmed subscriptions and bills by merchant
}

var originRank = map[string]int{"user": 0, "bot": 1, "ai": 2, "seed": 3}

// Load builds an engine from the database.
func Load(ctx context.Context, q store.Querier) (*Engine, error) {
	rules, err := store.Rules(ctx, q)
	if err != nil {
		return nil, err
	}
	cats, err := store.Categories(ctx, q)
	if err != nil {
		return nil, err
	}
	plans, err := store.ConfirmedPlans(ctx, q)
	if err != nil {
		return nil, err
	}
	e := &Engine{catByName: map[string]int64{}, plans: plans}
	for _, c := range cats {
		if c.Builtin != "" {
			e.catByName[c.Builtin] = c.ID
		}
	}
	for _, r := range rules {
		cr := compiledRule{Rule: r, folded: textutil.Fold(strings.TrimSpace(r.Pattern))}
		if r.MatchType == "regex" {
			re, err := regexp.Compile("(?i)" + r.Pattern)
			if err != nil {
				return nil, fmt.Errorf("rule %d: bad regex %q: %w", r.ID, r.Pattern, err)
			}
			cr.re = re
		}
		e.rules = append(e.rules, cr)
	}
	sort.SliceStable(e.rules, func(i, j int) bool {
		a, b := e.rules[i], e.rules[j]
		if originRank[a.Origin] != originRank[b.Origin] {
			return originRank[a.Origin] < originRank[b.Origin]
		}
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if len(a.folded) != len(b.folded) {
			return len(a.folded) > len(b.folded) // more specific first
		}
		return a.ID < b.ID
	})
	return e, nil
}

// CategoryID looks a built-in category up by the name it was seeded with,
// which renaming doesn't change (0 if it was removed).
func (e *Engine) CategoryID(name string) int64 { return e.catByName[name] }

// typeCategory gives categories implied by the transaction type alone.
var typeCategory = map[string]string{
	store.TypeATM:      store.CatCash,
	store.TypeFee:      store.CatFees,
	store.TypeInterest: store.CatFees,
	store.TypeSalary:   store.CatSalary,
	store.TypeFX:       store.CatInternal,
}

// notThePlan reports whether the charge is at a merchant with a confirmed
// subscription but isn't one of its charges (another service, a one-off
// purchase), so it mustn't be put under Subscriptions on the merchant's name.
func (e *Engine) notThePlan(in Input) bool {
	plans := e.plans[in.MerchantID]
	if in.MerchantID == 0 || len(plans) == 0 || in.ChargeCurrency == "" {
		return false
	}
	for _, p := range plans {
		if p.Covers(in.ChargeAmount, in.ChargeCurrency) {
			return false
		}
	}
	return true
}

// Categorize runs the pipeline: user rules, type defaults, other rules,
// merchant cache, then type fallbacks.
func (e *Engine) Categorize(in Input) Result {
	// Every step below that would say Subscriptions is passed over for a
	// charge that isn't the merchant's plan.
	skip := func(id int64) bool { return false }
	if subs := e.catByName[store.CatSubscriptions]; subs != 0 && e.notThePlan(in) {
		skip = func(id int64) bool { return id == subs }
	}
	for _, r := range e.rules {
		if r.Origin != "user" {
			break // rules are sorted with user rules first
		}
		if !skip(r.CategoryID) && e.matches(r, in) {
			return Result{CategoryID: r.CategoryID, Origin: "rule", RuleID: r.ID}
		}
	}
	if name, ok := typeCategory[in.Type]; ok {
		if in.Type == store.TypeInterest && in.Amount > 0 {
			name = store.CatIncomeOther // interest earned on savings
		}
		if id := e.catByName[name]; id != 0 {
			return Result{CategoryID: id, Origin: "type"}
		}
	}
	for _, r := range e.rules {
		if r.Origin == "user" {
			continue
		}
		if !skip(r.CategoryID) && e.matches(r, in) {
			return Result{CategoryID: r.CategoryID, Origin: "rule", RuleID: r.ID}
		}
	}
	if in.MerchantCategoryID != 0 && !skip(in.MerchantCategoryID) {
		return Result{CategoryID: in.MerchantCategoryID, Origin: "merchant"}
	}
	if name := MCCCategory(in.MCC); name != "" && in.Type != store.TypeTransferIn && in.Type != store.TypeTransferOut {
		if id := e.catByName[name]; id != 0 && !skip(id) {
			return Result{CategoryID: id, Origin: "rule"}
		}
	}
	if in.AICategoryID != 0 && !skip(in.AICategoryID) && in.Type != store.TypeTransferIn && in.Type != store.TypeTransferOut {
		return Result{CategoryID: in.AICategoryID, Origin: "ai"}
	}
	switch in.Type {
	case store.TypeTransferIn:
		if id := e.catByName[store.CatIncomeOther]; id != 0 {
			return Result{CategoryID: id, Origin: "type"}
		}
	case store.TypeTransferOut:
		if id := e.catByName[store.CatTransfersOut]; id != 0 {
			return Result{CategoryID: id, Origin: "type"}
		}
	}
	return Result{Origin: "none"}
}

func (e *Engine) matches(r compiledRule, in Input) bool {
	var target string
	switch r.Field {
	case "merchant":
		target = in.Merchant
		if target == "" {
			target = in.Description
		}
	case "description":
		target = in.Description
	case "counterparty":
		target = in.Counterparty
	}
	if target == "" {
		return false
	}
	switch r.MatchType {
	case "equals":
		return textutil.Fold(textutil.CollapseSpaces(target)) == r.folded
	case "regex":
		return r.re.MatchString(target)
	default:
		return ContainsWord(textutil.Fold(target), r.folded)
	}
}

// ContainsWord reports whether needle occurs in haystack starting and ending
// on word boundaries, so "SPAR" matches "SPAR MARKET" but not "SPARK".
func ContainsWord(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	for start := 0; ; {
		i := strings.Index(haystack[start:], needle)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(needle)
		if boundaryBefore(haystack, i) && boundaryAfter(haystack, end) {
			return true
		}
		start = i + 1
		if start >= len(haystack) {
			return false
		}
	}
}

func boundaryBefore(s string, i int) bool {
	if i == 0 {
		return true
	}
	r := lastRune(s[:i])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func boundaryAfter(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	r := []rune(s[i:])[0]
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func lastRune(s string) rune {
	r := []rune(s)
	return r[len(r)-1]
}
