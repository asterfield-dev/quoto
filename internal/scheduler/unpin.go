// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
	"github.com/asterfield-dev/quoto/internal/window"
)

var (
	// unpinPause is the wait between two unpinChatMessage calls in one group, so
	// that a backlog of months of pinned quotes does not run into a flood wait.
	unpinPause = time.Second
	// unpinAfterPublish caps the sweep that follows a new pin. It runs inside the
	// commit context of the publish, which has publishTimeout in all; a larger
	// backlog is left to the hourly sweep.
	unpinAfterPublish = 10
)

// unpinPage is how many quotes one read of the backlog returns.
const unpinPage = 50

// SweepPins unpins the group's quotes that are older than the days it keeps
// pinned. The bot calls it in a goroutine after an admin changed the number of
// days, so a smaller number takes effect at once.
func (s *Scheduler) SweepPins(ctx context.Context, chatID int64) {
	g, ok, err := s.d.Groups.Get(ctx, chatID)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("pin sweep: load group", "chat_id", chatID, "error", err)
		}
		return
	}
	if !ok || !g.IsActive {
		return
	}
	s.sweepGroup(ctx, g, latestQuoteDay(s.now(), g), 0)
}

// sweepAllPins is the hourly sweep over every active group. A group whose
// earlier sweep is still running is skipped.
func (s *Scheduler) sweepAllPins(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	groups, err := s.d.Groups.ListActive(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("pin sweep: list active groups", "error", err)
		}
		return
	}
	now := s.now()
	for _, g := range groups {
		if ctx.Err() != nil {
			return
		}
		s.sweepGroup(ctx, g, latestQuoteDay(now, g), 0)
	}
}

// latestQuoteDay is the day of the last cutoff that has passed for the group.
// The days kept pinned are counted back from it, so before today's cutoff
// yesterday's quote is still the newest of them.
func latestQuoteDay(now time.Time, g domain.GroupSettings) time.Time {
	hour, minute := g.QuoteTime()
	w, _ := window.LastClosed(now, g.Location(), hour, minute)
	return w.QuoteDay
}

// sweepGroup unpins the group's published quotes from before the days it keeps,
// latest included, oldest first, and at most limit of them (0 is no limit).
// Groups with pinning off are left alone: their admins may pin quotes by hand.
//
// A quote whose message is not there to unpin is marked as done. Any other
// failure (no rights, a flood wait, Telegram down) stops the group's sweep
// until the next one; nothing is marked, so nothing is lost.
func (s *Scheduler) sweepGroup(ctx context.Context, g domain.GroupSettings, latest time.Time, limit int) {
	if !g.PinEnabled() || !s.beginSweep(g.ChatID) {
		return
	}
	defer s.endSweep(g.ChatID)

	keep := g.PinDaysEffective()
	before := latest.AddDate(0, 0, -(keep - 1))
	log := s.log.With("chat_id", g.ChatID, "pin_days", keep, "unpin_before", before.Format(time.DateOnly))

	done, calls := 0, 0
	for {
		page := unpinPage
		if limit > 0 && limit-done < page {
			page = limit - done
		}
		if page <= 0 {
			break
		}
		pinned, err := s.d.Quotes.StillPinned(ctx, g.ChatID, before, page)
		if err != nil {
			if ctx.Err() == nil {
				log.Error("pin sweep: list pinned quotes", "error", err)
			}
			break
		}
		for _, q := range pinned {
			if calls > 0 && !sleep(ctx, unpinPause) {
				return
			}
			calls++
			if err := s.d.Sender.Unpin(ctx, g.ChatID, q.BotMessageID); err != nil && !s.d.Sender.NothingToUnpin(err) {
				if ctx.Err() == nil {
					log.Warn("pin sweep stopped", "quote_id", q.ID, "bot_message_id", q.BotMessageID, "error", err)
				}
				s.logSwept(log, done)
				return
			}
			if err := s.d.Quotes.MarkUnpinned(ctx, q.ID); err != nil {
				// The message is unpinned all the same; the next sweep asks
				// Telegram once more and marks it then.
				if ctx.Err() == nil {
					log.Error("pin sweep: mark unpinned", "quote_id", q.ID, "error", err)
				}
				s.logSwept(log, done)
				return
			}
			done++
		}
		if len(pinned) < page {
			break
		}
	}
	s.logSwept(log, done)
}

func (s *Scheduler) logSwept(log *slog.Logger, n int) {
	if n > 0 {
		log.Info("old quotes unpinned", "count", n)
	}
}

// beginSweep claims the group for one sweep; false means one is running.
func (s *Scheduler) beginSweep(chatID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stateLocked(chatID)
	if st.sweeping {
		return false
	}
	st.sweeping = true
	return true
}

func (s *Scheduler) endSweep(chatID int64) {
	s.mu.Lock()
	s.stateLocked(chatID).sweeping = false
	s.mu.Unlock()
}

// sleep waits d, or less if ctx ends first, and reports whether it waited out.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
