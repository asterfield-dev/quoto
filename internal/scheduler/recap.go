// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
	"github.com/asterfield-dev/quoto/internal/i18n"
	"github.com/asterfield-dev/quoto/internal/post"
	"github.com/asterfield-dev/quoto/internal/window"
)

const (
	// recapHour is when the recap goes out on 31 December, and recapUntil how late
	// on 1 January one that failed may still be sent, both by the group's clock.
	recapHour  = 18
	recapUntil = 12
	// recapMinQuotes is how many quotes make a year worth a recap.
	recapMinQuotes = 20
	// recapRetryAfter is the wait after a failed try.
	recapRetryAfter = 30 * time.Minute
)

// errFewQuotes is a preview of a year with nothing to choose from.
var errFewQuotes = errors.New("too few published quotes for a recap")

// recapDue is the year whose recap is to be sent at now.
func recapDue(now time.Time, loc *time.Location) (year int, due bool) {
	t := now.In(loc)
	switch {
	case t.Month() == time.December && t.Day() == 31 && t.Hour() >= recapHour:
		return t.Year(), true
	case t.Month() == time.January && t.Day() == 1 && t.Hour() < recapUntil:
		return t.Year() - 1, true
	}
	return 0, false
}

// tickRecaps starts the recap of every group it is due for. It shares the
// group's lock with the daily quote, which the tick has started first.
func (s *Scheduler) tickRecaps(ctx context.Context, groups []domain.GroupSettings, now time.Time) {
	if s.d.Recaps == nil || s.d.RecapWriter == nil || s.d.History == nil {
		return
	}
	for _, g := range groups {
		year, due := recapDue(now, g.Location())
		if !due || !g.AgreementAccepted() {
			continue
		}
		st := s.state(g.ChatID)
		s.mu.Lock()
		skip := st.recapped >= year || now.Before(st.recapAfter)
		s.mu.Unlock()
		if skip {
			continue
		}
		select {
		case st.lock <- struct{}{}:
		default:
			continue // the daily quote first
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { <-st.lock }()
			select {
			case s.sem <- struct{}{}:
				defer func() { <-s.sem }()
			case <-ctx.Done():
				return
			}
			s.runRecap(ctx, g, year, st)
		}()
	}
}

// runRecap runs one group's recap and settles the outcome in memory.
func (s *Scheduler) runRecap(ctx context.Context, g domain.GroupSettings, year int, st *groupState) {
	done, err := s.sendRecap(ctx, g, year, st)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.log.Error("year recap failed", "chat_id", g.ChatID, "year", year, "error", err)
		s.d.Sender.Alert(ctx, fmt.Sprintf("recap:%d:%d", g.ChatID, year),
			fmt.Sprintf("Year recap failed for chat %d: %v", g.ChatID, err))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if done {
		st.recapped, st.recap = year, nil
		return
	}
	st.recapAfter = s.now().Add(recapRetryAfter)
}

// sendRecap posts the recap of a group's year unless it has a row already. The
// rule is that of the daily quote: a send that may have been delivered is never
// repeated, one that certainly was not frees the row. done says nothing is left
// to do for the year.
func (s *Scheduler) sendRecap(ctx context.Context, g domain.GroupSettings, year int, st *groupState) (done bool, err error) {
	exists, err := s.d.Recaps.RecapExists(ctx, g.ChatID, year)
	if err != nil || exists {
		return exists, err
	}
	s.mu.Lock()
	kept := st.recap
	s.mu.Unlock()
	if kept == nil || kept.Year != year {
		r, err := s.writeRecap(ctx, g, year, recapMinQuotes)
		if errors.Is(err, errFewQuotes) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		kept = &r
		s.mu.Lock()
		st.recap = kept
		s.mu.Unlock()
	}
	rich := kept.Rich(s.usableFiles(ctx, kept))
	if err := ctx.Err(); err != nil {
		return false, err
	}

	cctx, cancel := commitContext(ctx)
	defer cancel()
	claimed, err := s.d.Recaps.ClaimRecap(cctx, g.ChatID, year)
	if err != nil || !claimed {
		return !claimed && err == nil, err
	}
	sentID, note, err := s.deliverRecap(cctx, g.ChatID, rich, kept.Plain())
	if err != nil {
		if s.d.Sender.OutcomeUnknown(err) {
			ferr := s.d.Recaps.FinishRecap(cctx, g.ChatID, year, domain.StatusPublishUnknown, 0, "", cutRunes(err.Error(), 250))
			return true, errors.Join(err, ferr)
		}
		return false, errors.Join(err, s.d.Recaps.ReleaseRecap(cctx, g.ChatID, year))
	}
	if g.PinEnabled() {
		if err := s.d.Sender.Pin(cctx, g.ChatID, sentID); err != nil {
			s.log.Warn("pinning the year recap failed", "chat_id", g.ChatID, "error", err)
		}
	}
	payload, _ := json.Marshal(kept.Choice)
	s.log.Info("year recap published", "chat_id", g.ChatID, "year", year, "bot_message_id", sentID)
	return true, s.d.Recaps.FinishRecap(cctx, g.ChatID, year, domain.StatusPublished, sentID, string(payload), note)
}

// deliverRecap sends the rich form, or the plain one when Telegram refuses it.
// note says why the plain one was used.
func (s *Scheduler) deliverRecap(ctx context.Context, chatID int64, rich domain.RichPost, plain string) (id int64, note string, err error) {
	id, err = s.d.Sender.SendRich(ctx, chatID, rich)
	if err == nil || s.d.Sender.OutcomeUnknown(err) {
		return id, "", err
	}
	s.log.Warn("rich recap refused, sending the plain form", "chat_id", chatID, "error", err)
	note = "Rich post failed, text fallback used: " + cutRunes(err.Error(), 200)
	id, err = s.d.Sender.SendHTML(ctx, chatID, plain)
	return id, note, err
}

// writeRecap asks the model for the recap of a year with at least atLeast
// published quotes.
func (s *Scheduler) writeRecap(ctx context.Context, g domain.GroupSettings, year, atLeast int) (post.Recap, error) {
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	quotes, err := s.d.History.Published(ctx, g.ChatID, from, from.AddDate(1, 0, 0))
	if err != nil {
		return post.Recap{}, fmt.Errorf("load the year's quotes: %w", err)
	}
	if len(quotes) < max(1, atLeast) {
		return post.Recap{}, errFewQuotes
	}
	req := domain.RecapRequest{Year: year, Quotes: quotes}
	if s.d.Pictures != nil && g.MediaAnalysisEnabled() {
		req.Picture = func(ctx context.Context, l domain.ContextEntry) ([]byte, error) {
			return s.d.Pictures.Picture(ctx, domain.MediaSource{Kind: l.Kind, FileID: l.FileID})
		}
	}
	choice, err := s.d.RecapWriter.Recap(ctx, req)
	if err != nil {
		return post.Recap{}, fmt.Errorf("write the recap: %w", err)
	}
	return post.Recap{Year: year, Lang: i18n.OrDefault(g.Language), ChatID: g.ChatID, Quotes: quotes, Choice: choice}, nil
}

// usableFiles takes the files Telegram has forgotten out of the recap, because a
// single one would make it refuse the whole message, and returns the gallery. A
// quote that lost its file names it instead.
func (s *Scheduler) usableFiles(ctx context.Context, r *post.Recap) []domain.ContextEntry {
	gallery := r.Gallery()
	if s.d.Files == nil {
		return gallery
	}
	for _, q := range r.Picks() {
		for i := range q.Lines { // shared with r.Quotes
			if l := &q.Lines[i]; l.FileID != "" && !s.d.Files.FileUsable(ctx, l.Kind, l.FileID) {
				l.FileID = ""
			}
		}
	}
	var out []domain.ContextEntry
	for _, l := range gallery {
		if s.d.Files.FileUsable(ctx, l.Kind, l.FileID) {
			out = append(out, l)
		}
	}
	return out
}

// PreviewRecap writes the recap of a group's current year and sends it to
// another chat. It records nothing, so the group still gets its own.
func (s *Scheduler) PreviewRecap(ctx context.Context, chatID, to int64) error {
	g, ok, err := s.d.Groups.Get(ctx, chatID)
	if err != nil {
		return err
	}
	if !ok || !g.AgreementAccepted() {
		return fmt.Errorf("chat %d is unknown or has not accepted the agreement", chatID)
	}
	r, err := s.writeRecap(ctx, g, window.Date(s.now(), g.Location()).Year(), 1)
	if err != nil {
		return err
	}
	_, note, err := s.deliverRecap(ctx, to, r.Rich(s.usableFiles(ctx, &r)), r.Plain())
	if note != "" {
		s.log.Warn(note)
	}
	return err
}
