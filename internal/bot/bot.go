package bot

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	tg "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

const maxStatementSize = 20 << 20

// Bot connects Core to Telegram using long polling (outbound only, no open
// port). Updates from anyone but the owner are dropped silently.
type Bot struct {
	Core   *Core
	FX     *fx.Client
	UserID int64

	api     *tg.Bot
	mu      sync.Mutex
	replies map[int]pendingReply // bot message id → what a reply to it means
}

type pendingReply struct {
	kind string // "note", "amount" or "cash"
	txID int64
}

// New creates the bot; Start runs it.
func New(token string, userID int64, core *Core) (*Bot, error) {
	if userID == 0 {
		return nil, fmt.Errorf("TELEGRAM_USER_ID is required: the bot only talks to you")
	}
	b := &Bot{Core: core, UserID: userID, replies: map[int]pendingReply{}}
	api, err := tg.New(token,
		tg.WithSkipGetMe(), // don't fail startup when Telegram is briefly unreachable
		tg.WithDefaultHandler(b.handle),
		tg.WithMiddlewares(b.onlyOwner),
		tg.WithErrorsHandler(func(err error) { log.Printf("telegram: %v", err) }),
	)
	if err != nil {
		return nil, err
	}
	b.api = api
	return b, nil
}

// Start polls for updates until ctx ends.
func (b *Bot) Start(ctx context.Context) {
	b.api.SetMyCommands(ctx, &tg.SetMyCommandsParams{Commands: []models.BotCommand{
		{Command: "today", Description: "Spending today"},
		{Command: "week", Description: "Spending this week"},
		{Command: "month", Description: "Spending this month (optionally: /month food)"},
		{Command: "balance", Description: "Balances and net worth"},
		{Command: "budget", Description: "This month's budgets"},
		{Command: "subs", Description: "Subscriptions and bills"},
		{Command: "report", Description: "Last month's report"},
		{Command: "add", Description: "Log cash: /add 15 taxi"},
		{Command: "cash", Description: "Cash wallet; after counting: /cash 80"},
		{Command: "owed", Description: "Who owes you what"},
		{Command: "goals", Description: "Savings goals"},
		{Command: "undo", Description: "Revert the last change"},
		{Command: "help", Description: "What I can do"},
	}})
	b.api.Start(ctx)
}

func (b *Bot) onlyOwner(next tg.HandlerFunc) tg.HandlerFunc {
	return func(ctx context.Context, api *tg.Bot, u *models.Update) {
		var from int64
		switch {
		case u.Message != nil && u.Message.From != nil:
			from = u.Message.From.ID
		case u.CallbackQuery != nil:
			from = u.CallbackQuery.From.ID
		}
		if from != b.UserID {
			return
		}
		next(ctx, api, u)
	}
}

func markup(r Reply) models.ReplyMarkup {
	if r.ForceText {
		return &models.ForceReply{ForceReply: true, InputFieldPlaceholder: "Type your reply"}
	}
	if len(r.Keyboard) == 0 {
		return nil
	}
	rows := make([][]models.InlineKeyboardButton, len(r.Keyboard))
	for i, row := range r.Keyboard {
		for _, btn := range row {
			rows[i] = append(rows[i], models.InlineKeyboardButton{Text: btn.Text, CallbackData: btn.Data})
		}
	}
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// Send posts a message to the owner and returns its id.
func (b *Bot) Send(ctx context.Context, r Reply) (int, error) {
	p := &tg.SendMessageParams{ChatID: b.UserID, Text: r.Text, ParseMode: models.ParseModeHTML}
	if m := markup(r); m != nil {
		p.ReplyMarkup = m
	}
	msg, err := b.api.SendMessage(ctx, p)
	if err != nil {
		return 0, err
	}
	return msg.ID, nil
}

// SendText posts a plain HTML message (alerts, reports).
func (b *Bot) SendText(ctx context.Context, text string) {
	if _, err := b.Send(ctx, Reply{Text: text}); err != nil {
		log.Printf("telegram: send: %v", err)
	}
}

func (b *Bot) edit(ctx context.Context, msgID int, r Reply) {
	p := &tg.EditMessageTextParams{ChatID: b.UserID, MessageID: msgID, Text: r.Text, ParseMode: models.ParseModeHTML}
	if m := markup(r); m != nil {
		p.ReplyMarkup = m
	} else {
		p.ReplyMarkup = &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{}}
	}
	if _, err := b.api.EditMessageText(ctx, p); err != nil && !strings.Contains(err.Error(), "not modified") {
		log.Printf("telegram: edit: %v", err)
	}
}

// Ask sends a question whose typed reply means kind ("cash": a count).
func (b *Bot) Ask(ctx context.Context, r Reply, kind string) {
	id, err := b.Send(ctx, r)
	if err != nil {
		log.Printf("telegram: send: %v", err)
		return
	}
	b.expectReply(id, kind, 0)
}

// NotifyTransaction is the ingest processor's hook: a message for every new
// captured payment.
func (b *Bot) NotifyTransaction(ctx context.Context, txID int64, created bool) {
	if !created {
		return
	}
	r, err := b.Core.TxMessage(ctx, txID)
	if err != nil {
		log.Printf("telegram: tx %d: %v", txID, err)
		return
	}
	id, err := b.Send(ctx, r)
	if err != nil {
		log.Printf("telegram: send: %v", err)
		return
	}
	if r.ForceText {
		b.expectReply(id, "amount", txID)
	}
	alerts, err := b.Core.BudgetAlerts(ctx)
	if err != nil {
		log.Printf("telegram: budgets: %v", err)
	}
	for _, a := range alerts {
		b.SendText(ctx, a)
	}
}

func (b *Bot) expectReply(msgID int, kind string, txID int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.replies) > 200 { // forget the oldest prompts
		for k := range b.replies {
			delete(b.replies, k)
			break
		}
	}
	b.replies[msgID] = pendingReply{kind, txID}
}

func (b *Bot) takeReply(msgID int) (pendingReply, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.replies[msgID]
	delete(b.replies, msgID)
	return p, ok
}

func (b *Bot) handle(ctx context.Context, api *tg.Bot, u *models.Update) {
	switch {
	case u.CallbackQuery != nil:
		b.callback(ctx, u.CallbackQuery)
	case u.Message != nil:
		b.message(ctx, u.Message)
	}
}

func (b *Bot) callback(ctx context.Context, q *models.CallbackQuery) {
	answer := ""
	defer func() {
		b.api.AnswerCallbackQuery(ctx, &tg.AnswerCallbackQueryParams{CallbackQueryID: q.ID, Text: answer})
	}()
	if q.Message.Message == nil {
		return
	}
	msgID := q.Message.Message.ID
	parts := strings.Split(q.Data, ":")
	if len(parts) < 2 {
		return
	}
	txID, _ := strconv.ParseInt(parts[1], 10, 64)
	var r Reply
	var err error
	switch parts[0] {
	case "c":
		r, err = b.Core.CategoryPicker(ctx, txID)
	case "b":
		r, err = b.Core.TxMessage(ctx, txID)
	case "s":
		if len(parts) != 3 {
			return
		}
		catID, _ := strconv.ParseInt(parts[2], 10, 64)
		r, answer, err = b.Core.SetCategory(ctx, txID, catID)
	case "rc", "rd": // subscription candidate: confirm / dismiss
		status := store.RecurringConfirmed
		if parts[0] == "rd" {
			status = store.RecurringDismissed
		}
		r, answer, err = b.Core.SetSubStatus(ctx, txID, status)
	case "i":
		r, err = b.Core.Ignore(ctx, txID)
		answer = "Left out of totals. /undo to revert."
	case "py": // "Paid back?" yes: py:<transaction>:<share ids>
		if len(parts) != 3 {
			return
		}
		r, err = b.Core.ConfirmRepayment(ctx, txID, parts[2])
	case "pn":
		r = Reply{Text: "<b>Not a repayment</b>\nLeft as it was. Its shares stay open on the dashboard's Owed page."}
	case "n":
		id, err := b.Send(ctx, Reply{Text: "Reply to this message with the note.", ForceText: true})
		if err == nil {
			b.expectReply(id, "note", txID)
		}
		return
	default:
		return
	}
	if err != nil {
		answer = "Error: " + err.Error()
		return
	}
	b.edit(ctx, msgID, r)
}

func (b *Bot) message(ctx context.Context, m *models.Message) {
	if m.Document != nil {
		b.SendText(ctx, b.importDocument(ctx, m.Document))
		return
	}
	if m.ReplyToMessage != nil {
		if p, ok := b.takeReply(m.ReplyToMessage.ID); ok {
			var r Reply
			var err error
			switch p.kind {
			case "note":
				r, err = b.Core.SetNote(ctx, p.txID, m.Text)
			case "cash":
				r.Text, err = b.Core.Cash(ctx, m.Text)
			default:
				r, err = b.Core.SetAmount(ctx, p.txID, m.Text)
			}
			if err != nil {
				b.SendText(ctx, esc(err.Error()))
				b.expectReply(m.ReplyToMessage.ID, p.kind, p.txID)
				return
			}
			b.Send(ctx, r)
			return
		}
	}
	cmd, args, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
	cmd = strings.ToLower(strings.Split(cmd, "@")[0]) // "/today@my_bot" in groups
	var text string
	var err error
	switch cmd {
	case "/start", "/help":
		text = Help
	case "/today":
		text, err = b.Core.Today(ctx)
	case "/week":
		text, err = b.Core.Week(ctx)
	case "/month":
		text, err = b.Core.Month(ctx, strings.TrimSpace(args))
	case "/balance":
		text, err = b.Core.Balances(ctx)
	case "/add":
		text, err = b.Core.AddCash(ctx, args)
	case "/cash":
		text, err = b.Core.Cash(ctx, args)
	case "/owed":
		text, err = b.Core.Owed(ctx)
	case "/goals":
		text, err = b.Core.Goals(ctx)
	case "/undo":
		text, err = b.Core.Undo(ctx)
	case "/budget":
		text, err = b.Core.Budget(ctx)
	case "/report":
		text, err = b.Core.MonthlyReport(ctx, store.MonthStart(b.Core.now()).AddDate(0, -1, 0))
	case "/subs":
		r, err := b.Core.Subs(ctx)
		if err != nil {
			b.SendText(ctx, errText(err))
			return
		}
		b.Send(ctx, r)
		return
	default:
		text = "I didn't get that.\n\n" + Help
	}
	if err != nil {
		text = errText(err)
	}
	b.SendText(ctx, text)
}

// importDocument imports a statement sent to the chat.
func (b *Bot) importDocument(ctx context.Context, d *models.Document) string {
	if !strings.EqualFold(filepath.Ext(d.FileName), ".xlsx") {
		return "Send a bank statement as .xlsx to import it."
	}
	if d.FileSize > maxStatementSize {
		return "That file is too big."
	}
	f, err := b.api.GetFile(ctx, &tg.GetFileParams{FileID: d.FileID})
	if err != nil {
		return "<b>Error:</b> couldn't get the file: " + esc(err.Error())
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, b.api.FileDownloadLink(f), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "<b>Error:</b> the download failed." // the error would contain the bot token in the URL
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxStatementSize))
	if err != nil || resp.StatusCode != http.StatusOK {
		return "<b>Error:</b> the download failed."
	}
	return b.Core.ImportStatement(ctx, b.FX, bytes.NewReader(data), d.FileName)
}

// ImportStatement parses and imports a statement file and describes the result.
func (c *Core) ImportStatement(ctx context.Context, fxc *fx.Client, r io.Reader, name string) string {
	st, err := parse.ParseXLSX(r, filepath.Base(name), "auto")
	if err != nil {
		return errText(err)
	}
	res, err := ledger.Import(ctx, c.DB, st)
	if err != nil {
		return "<b>Import failed:</b> " + esc(err.Error())
	}
	if fxc != nil {
		fxc.FillMissing(ctx)
	}
	text := fmt.Sprintf("<b>%s statement imported</b>\n%s – %s\n\n%d new · %d confirmed · %d already imported",
		res.Bank, res.PeriodFrom.Format("02 Jan 2006"), res.PeriodTo.Format("02 Jan 2006"), res.New, res.Matched, res.Duplicates)
	if res.Balances > 0 {
		text += fmt.Sprintf("\n%d daily balances (for net worth history)", res.Balances)
	}
	if res.Uncategorized > 0 {
		text += fmt.Sprintf("\n%d need a category: dashboard, Rules page", res.Uncategorized)
	}
	if res.StalePending > 0 {
		text += fmt.Sprintf("\n%d card holds never posted (left out of totals)", res.StalePending)
	}
	if res.Failed > 0 {
		text += fmt.Sprintf("\n\n<b>%d rows couldn't be read</b>", res.Failed)
		for _, r := range parse.SummarizeErrors(st.Errors, 3) {
			text += "\n• " + esc(r)
		}
		text += "\nThey're listed on the dashboard's Health page."
	}
	return text
}
