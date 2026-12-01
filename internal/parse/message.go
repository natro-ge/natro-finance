package parse

import (
	"errors"
	"regexp"
	"sort"
	"time"

	"tuxa.ge/finance/internal/textutil"
)

// Message is one SMS or app notification captured on the phone.
type Message struct {
	Source     string // tbc_sms, bog_sms, bog_push, gwallet
	Sender     string // SMS sender or app package
	Body       string // masked text (notification: title + "\n" + text)
	ReceivedAt time.Time
}

// Event is what a message says happened.
type Event struct {
	Source       string
	At           time.Time
	Amount       int64 // signed minor units; 0 when the message has no amount (Google Wallet)
	Currency     string
	Type         string
	Merchant     string
	Counterparty string
	// CounterpartyCard is the other side's card when money came from a card
	// ("Card: ***0847-დან"); if it's one of the owner's cards, it's an own transfer.
	CounterpartyCard string
	CardLast4        string
	CardName         string // the card's name when there are no digits (Google Wallet: "Student Card")
	AccountIBAN      string // masked, if the message names the account
	Balance          *int64 // available balance after the transaction, if stated
	BalanceCcy       string
	Declined         bool
}

var (
	// ErrNotTransaction marks OTP codes, marketing, login alerts…: stored as "ignored".
	ErrNotTransaction = errors.New("not a transaction")
	// ErrNoParser means no parser exists for this source yet: the message stays pending
	// and is parsed when one is added.
	ErrNoParser = errors.New("no parser for this source yet")
)

// MessageParser turns one source's messages into events.
type MessageParser func(m Message) (*Event, error)

var messageParsers = map[string]MessageParser{}

// RegisterMessageParser installs the parser for a source (tbc_sms, bog_sms, …).
// A nil parser removes the source's parser. It returns the previous parser (for tests).
func RegisterMessageParser(source string, p MessageParser) MessageParser {
	prev := messageParsers[source]
	if p == nil {
		delete(messageParsers, source)
	} else {
		messageParsers[source] = p
	}
	return prev
}

// ParserSources lists the sources that have a parser, sorted.
func ParserSources() []string {
	out := make([]string, 0, len(messageParsers))
	for s := range messageParsers {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// MessageParserVersion is bumped whenever a message parser changes, so
// failed messages are retried with the new code.
const MessageParserVersion = 2

// ParseMessage runs the source's parser. OTPs and similar are recognized for
// every source before parsing.
func ParseMessage(m Message) (*Event, error) {
	if IsOTPOrNoise(m.Body) {
		return nil, ErrNotTransaction
	}
	p, ok := messageParsers[m.Source]
	if !ok {
		return nil, ErrNoParser
	}
	ev, err := p(m)
	if err != nil {
		return nil, err
	}
	if ev.Amount == 0 && m.Source != "gwallet" {
		return nil, ErrNotTransaction // "0.00 GEL" notices
	}
	ev.Source = m.Source
	if ev.At.IsZero() {
		ev.At = m.ReceivedAt
	}
	return ev, nil
}

var (
	otpRe = regexp.MustCompile(`(?i)(?:\b(?:code|kodi|otp|password|parol[i]?|verification|3d ?secure)\b|კოდი|კოდს|პაროლი|ერთჯერადი|დადასტურების|დარწმუნდი)`)
	// A 4–8 digit number on its own, typical of one-time codes.
	otpNumberRe = regexp.MustCompile(`(?:^|\D)\d{4,8}(?:\D|$)`)
	noiseRe     = regexp.MustCompile(`(?i)(?:\blog ?in\b|\bsign ?in\b|შესვლა|ავტორიზაცია|აქცია|ფასდაკლება|\bpromo\b|\boffer\b|\bdiscount\b|გილოცავთ|შეთავაზება)`)
	// BoG marketing ends with an opt-out code ("# OFF 12345"); links mean a notice or an ad.
	// TBC's "<date> მდგომარეობით ანგარიშზე … დაფიქსირდა გადახარჯვა" is an overdraft notice.
	marketingRe = regexp.MustCompile(`(?i)#\s*OFF\s*\d{3,6}|https?://|გამარჯობა,|დაფიქსირდა გადახარჯვა|მდგომარეობით`)
)

// IsOTPOrNoise recognizes one-time codes (including 3-D Secure codes that
// mention the amount), login alerts and marketing. They're never stored with
// their text.
func IsOTPOrNoise(body string) bool {
	b := textutil.Fold(body)
	if otpRe.MatchString(b) && otpNumberRe.MatchString(b) {
		return true
	}
	if marketingRe.MatchString(body) && !cardRefRe.MatchString(body) {
		return true
	}
	return noiseRe.MatchString(b) && !amountCcyRe.MatchString(b)
}
