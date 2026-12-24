// SPDX-License-Identifier: Apache-2.0

//go:build integration

package db

import (
	"context"
	"testing"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
)

// publishQuote stores a published quote of the day with the bot's message id.
func publishQuote(t *testing.T, s *Store, day time.Time, botMessageID int64, edit func(*domain.NewQuote)) domain.Quote {
	t.Helper()
	n := newQuote(day, "line")
	if edit != nil {
		edit(&n)
	}
	q, _, err := s.Create(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPublished(context.Background(), q.ID, botMessageID, ""); err != nil {
		t.Fatal(err)
	}
	return q
}

// Reactions on the bot's posts are kept on the quote, and the taste of the group
// is read from them.
func TestPostReactionsAndTaste(t *testing.T) {
	s := migratedStore(t)
	ensureGroup(t, s)
	for n := range 4 {
		publishQuote(t, s, day0.AddDate(0, 0, n), int64(500+n), nil)
	}
	react := func(id int64, d map[string]int) {
		t.Helper()
		if err := s.ApplyDelta(ctx, group.ID, id, d); err != nil {
			t.Fatal(err)
		}
	}
	react(500, map[string]int{"😂": 1})
	react(500, map[string]int{"😂": 1, "❤": 1})
	react(501, map[string]int{"😂": 1})
	react(501, map[string]int{"😂": -5}) // never below zero
	if err := s.SyncAbsolute(ctx, group.ID, 502, map[string]int{"🔥": 7, "👎": 1}); err != nil {
		t.Fatal(err)
	}
	// 503: posted before reactions were counted.
	if _, err := s.pool.Exec(ctx, `UPDATE quotes SET post_reactions = NULL WHERE bot_message_id = 503`); err != nil {
		t.Fatal(err)
	}
	react(503, map[string]int{"😂": 1})

	since := day0.AddDate(0, 0, -1)
	if got, err := s.Taste(ctx, group.ID, since, 5, 5); err != nil || len(got.Liked)+len(got.Ignored) != 0 {
		t.Fatalf("quotes younger than a day do not count: %+v %v", got, err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE quotes SET created_at = created_at - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	got, err := s.Taste(ctx, group.ID, since, 5, 5)
	if err != nil || len(got.Liked) != 2 || len(got.Ignored) != 1 {
		t.Fatalf("taste %+v %v", got, err)
	}
	if got.Liked[0].PostReactions != 8 || got.Liked[1].PostReactions != 3 || got.Ignored[0].BotMessageID != 501 {
		t.Errorf("order %+v", got)
	}
	if l := got.Liked[0]; l.Author == "" || len(l.Lines) != 2 || !l.Lines[1].IsPrimary {
		t.Errorf("quote %+v", l)
	}
	all, err := s.Published(ctx, group.ID, day0, day0.AddDate(0, 0, 4))
	if err != nil || len(all) != 4 || all[3].PostReactions != -1 || all[0].Day.After(all[3].Day) {
		t.Errorf("published %+v %v", all, err)
	}
}

// A media quote without a stored context is one line with its file, whose id
// comes from the evaluation report.
func TestPublishedFindsFiles(t *testing.T) {
	s := migratedStore(t)
	ensureGroup(t, s)
	publishQuote(t, s, day0, 500, func(n *domain.NewQuote) {
		n.Text, n.ContentType, n.Context = "мой кот\nphoto: Кот.", domain.ContentPhoto, nil
	})
	if _, err := s.pool.Exec(ctx, `
		WITH run AS (INSERT INTO ai_evaluation_runs (group_id, chat_id, quote_day, window_start_at, window_end_at, requested_model,
			actual_model, status, message_count, source_message_count, context_needed, created_at)
			VALUES ($1, $1, $2, now(), now(), 'm', 'm', 'parsed', 1, 1, false, now()) RETURNING id)
		INSERT INTO message_ai_scores (run_id, group_id, chat_id, quote_day, telegram_message_id, author_name_snapshot, text_snapshot,
			content_type, reaction_count, telegram_file_id, ai_score, ai_score_raw, rank, is_selected_primary, is_selected_context, created_at)
		SELECT id, $1, $1, $2, 10, '', '', 'photo', 0, 'FILE', 1, 10, 1, true, false, now() FROM run`, group.ID, day0); err != nil {
		t.Fatal(err)
	}
	all, err := s.Published(ctx, group.ID, day0, day0.AddDate(0, 0, 1))
	if err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	if l := all[0].Lines; len(l) != 1 || l[0].FileID != "FILE" || l[0].Caption != "мой кот" || l[0].Kind != "photo" || !l[0].IsPrimary {
		t.Errorf("lines %+v", l)
	}
}

func TestRecapRow(t *testing.T) {
	s := migratedStore(t)
	ensureGroup(t, s)
	claim := func(want bool) {
		t.Helper()
		if got, err := s.ClaimRecap(ctx, group.ID, 2026); err != nil || got != want {
			t.Fatalf("claim %t %v, want %t", got, err, want)
		}
	}
	exists := func(want bool) {
		t.Helper()
		if got, err := s.RecapExists(ctx, group.ID, 2026); err != nil || got != want {
			t.Fatalf("exists %t %v, want %t", got, err, want)
		}
	}
	exists(false)
	claim(true)
	exists(true)
	claim(false)
	if err := s.ReleaseRecap(ctx, group.ID, 2026); err != nil {
		t.Fatal(err)
	}
	claim(true)
	if err := s.FinishRecap(ctx, group.ID, 2026, domain.StatusPublished, 9, `{"a":1}`, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseRecap(ctx, group.ID, 2026); err != nil { // sent: stays
		t.Fatal(err)
	}
	claim(false)
}
