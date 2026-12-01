package bot

import (
	"context"
	"fmt"
	"log"
	"time"

	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// Scheduler sends the weekly and monthly reports, and the few alerts that
// need an answer (subscriptions, repayments) or mean something broke.
type Scheduler struct {
	Core *Core
	Send func(ctx context.Context, text string)
	// SendReply posts a message with buttons (new subscription candidates);
	// without it only the text is sent.
	SendReply func(ctx context.Context, r Reply)
	// LastBackup reports when the nightly backup last succeeded (false:
	// backups aren't set up); a backup older than two days is reported.
	LastBackup func() (time.Time, bool)
	// Ask posts a question whose typed reply means kind (Sunday's cash
	// count); without it the question isn't asked.
	Ask func(ctx context.Context, r Reply, kind string)
}

// backupOverdue is how old the last backup may get before the bot warns.
const backupOverdue = 48 * time.Hour

// stuckAfter is how long a readable message may wait before parsing counts as stalled.
const stuckAfter = time.Hour

// Run checks once a minute until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			log.Printf("bot: schedule: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// once records (kind, key) and reports whether it was new.
func once(ctx context.Context, db *store.DB, kind, key string, now time.Time) (bool, error) {
	res, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO alerts_sent (kind, key, sent_at) VALUES (?, ?, ?)`,
		kind, key, store.FormatTime(now))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Tick sends whatever is due now.
func (s *Scheduler) Tick(ctx context.Context) error {
	now := s.Core.now()
	db := s.Core.DB

	// Sunday 20:00: weekly report + statement reminder.
	if now.Weekday() == time.Sunday && now.Hour() >= 20 {
		y, w := now.ISOWeek()
		if ok, err := once(ctx, db, "weekly", fmt.Sprintf("%d-W%02d", y, w), now); err != nil {
			return err
		} else if ok {
			text, err := s.Core.WeeklyReport(ctx)
			if err != nil {
				return err
			}
			s.Send(ctx, text)
			if s.Ask != nil {
				q, ok, err := s.Core.CashQuestion(ctx)
				if err != nil {
					return err
				}
				if ok {
					s.Ask(ctx, q, "cash")
				}
			}
		}
	}

	// Once an hour: money that came in and surely pays back a share.
	if s.SendReply != nil {
		if ok, err := once(ctx, db, "repay_scan", now.Format("2006-01-02T15"), now); err != nil {
			return err
		} else if ok {
			qs, err := s.Core.RepaymentQuestions(ctx)
			if err != nil {
				return err
			}
			for _, q := range qs {
				s.SendReply(ctx, q)
			}
		}
	}

	// 1st of the month, 09:00: last month's report.
	if now.Day() == 1 && now.Hour() >= 9 {
		prev := store.MonthStart(now).AddDate(0, -1, 0)
		if ok, err := once(ctx, db, "monthly", prev.Format("2006-01"), now); err != nil {
			return err
		} else if ok {
			text, err := s.Core.MonthlyReport(ctx, prev)
			if err != nil {
				return err
			}
			s.Send(ctx, text)
		}
	}

	// Once a day: look for new subscriptions and bills.
	if now.Hour() >= 8 {
		if ok, err := once(ctx, db, "recurring", now.Format("2006-01-02"), now); err != nil {
			return err
		} else if ok {
			r, err := s.Core.DetectSubs(ctx)
			if err != nil {
				return err
			}
			if r.Text != "" {
				if s.SendReply != nil {
					s.SendReply(ctx, r)
				} else {
					s.Send(ctx, r.Text)
				}
			}
		}
	}

	// Goals that reached their target (balances move with imports and captures).
	if ok, err := once(ctx, db, "goal_scan", now.Format("2006-01-02T15"), now); err != nil {
		return err
	} else if ok {
		msgs, err := s.Core.GoalsReached(ctx)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			s.Send(ctx, m)
		}
	}

	// Reminders for confirmed subscriptions due within two days.
	if now.Hour() >= 10 {
		text, err := s.Core.SubReminders(ctx)
		if err != nil {
			return err
		}
		if text != "" {
			s.Send(ctx, text)
		}
	}

	// Messages the processor should have read within a minute are still
	// waiting: parsing has stalled.
	if n, oldest, err := store.StuckMessages(ctx, db, parse.ParserSources(), now.Add(-stuckAfter)); err != nil {
		return err
	} else if n > 0 {
		if ok, err := once(ctx, db, "parse_stalled", now.Format("2006-01-02"), now); err != nil {
			return err
		} else if ok {
			since := oldest
			if t, err := store.ParseTime(oldest); err == nil {
				since = t.Format("02 Jan 15:04")
			}
			s.Send(ctx, fmt.Sprintf("<b>Messages aren't being read</b>\n%d bank messages are still waiting to become transactions, the oldest since %s. Check the server log:\n<code>ssh root@natro-vps journalctl -u finance -n 50</code>",
				n, esc(since)))
		}
	}

	// The nightly backup stopped working.
	if s.LastBackup != nil {
		if at, ok := s.LastBackup(); ok && now.Sub(at) > backupOverdue {
			if ok, err := once(ctx, db, "backup_overdue", now.Format("2006-01-02"), now); err != nil {
				return err
			} else if ok {
				s.Send(ctx, fmt.Sprintf("<b>Backup overdue</b>\nThe last backup was %d days ago (%s). Check it with:\n<code>ssh root@natro-vps journalctl -u finance-backup -n 20</code>",
					int(now.Sub(at).Hours()/24), at.In(store.Tbilisi).Format("02 Jan 15:04")))
			}
		}
	}
	return nil
}

// ParseFailure alerts about a message no parser understood, at most once
// per source per day ("BoG SMS format changed?").
func (s *Scheduler) ParseFailure(ctx context.Context, rawID int64, source string, err error) {
	now := s.Core.now()
	ok, e := once(ctx, s.Core.DB, "parse_failure", source+"|"+now.Format("2006-01-02"), now)
	if e != nil || !ok {
		return
	}
	s.Send(ctx, fmt.Sprintf("<b>Unreadable message</b>\nCouldn't read a %s message (#%d): %s\nDid the bank change its format? It's kept in the raw log and will be re-read after a parser fix.",
		source, rawID, esc(err.Error())))
}
