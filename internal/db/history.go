// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/asterfield-dev/quoto/internal/domain"
)

var (
	_ domain.History = (*Store)(nil)
	_ domain.Recaps  = (*Store)(nil)
)

const pastColumns = `SELECT q.id, q.quote_day, q.author_id, p.first_name, p.last_name, p.username, q.text, q.content_type,
		q.message_id, q.bot_message_id, q.reaction_count, q.post_reactions, q.context_snapshot
	FROM quotes q LEFT JOIN core.person p ON p.telegram_user_id = q.author_id
	WHERE q.group_id = $1 AND q.decision_status = '` + domain.StatusPublished + `' AND q.bot_message_id IS NOT NULL `

func (s *Store) pastQuotes(ctx context.Context, query string, args ...any) ([]domain.PastQuote, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.PastQuote, error) {
		var q domain.PastQuote
		var first, last, username, snapshot *string
		var text, contentType string
		var messageID *int64
		var reactions, postReactions *int32
		if err := row.Scan(&q.ID, &q.Day, &q.AuthorID, &first, &last, &username, &text, &contentType,
			&messageID, &q.BotMessageID, &reactions, &postReactions, &snapshot); err != nil {
			return q, err
		}
		q.Day = q.Day.UTC()
		q.Author = displayName(str(first), str(last), str(username))
		q.MessageID, q.Reactions, q.PostReactions = i64(messageID), i(reactions), -1
		if postReactions != nil {
			q.PostReactions = int(*postReactions)
		}
		q.Lines = domain.DecodeContext(str(snapshot))
		if len(q.Lines) == 0 {
			line := domain.ContextEntry{MessageID: q.MessageID, Author: q.Author, Text: text, IsPrimary: true}
			if domain.IsMedia(contentType) {
				line.Caption, _ = domain.SplitCanonical(text)
				line.Kind = contentType
			}
			q.Lines = []domain.ContextEntry{line}
		}
		return q, nil
	})
}

// Taste implements domain.History.
func (s *Store) Taste(ctx context.Context, chatID int64, since time.Time, liked, ignored int) (domain.Taste, error) {
	settled := s.utcNow().Add(-24 * time.Hour)
	const window = `AND q.quote_day >= $2 AND q.created_at < $3 `
	var t domain.Taste
	var err error
	if t.Liked, err = s.pastQuotes(ctx, pastColumns+window+
		`AND q.post_reactions > 0 ORDER BY q.post_reactions DESC, q.quote_day DESC LIMIT $4`, chatID, since, settled, liked); err != nil {
		return domain.Taste{}, err
	}
	if t.Ignored, err = s.pastQuotes(ctx, pastColumns+window+
		`AND q.post_reactions = 0 ORDER BY q.quote_day DESC LIMIT $4`, chatID, since, settled, ignored); err != nil {
		return domain.Taste{}, err
	}
	return t, nil
}

// Published implements domain.History. The file ids of quotes posted before the
// snapshot carried them come from the evaluation reports.
func (s *Store) Published(ctx context.Context, chatID int64, from, to time.Time) ([]domain.PastQuote, error) {
	quotes, err := s.pastQuotes(ctx, pastColumns+`AND q.quote_day >= $2 AND q.quote_day < $3 ORDER BY q.quote_day, q.id`, chatID, from, to)
	if err != nil || len(quotes) == 0 {
		return quotes, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (telegram_message_id) telegram_message_id, telegram_file_id, content_type FROM message_ai_scores
		WHERE group_id = $1 AND quote_day >= $2 AND quote_day < $3 AND telegram_file_id IS NOT NULL
			AND (is_selected_primary OR is_selected_context)
		ORDER BY telegram_message_id, id DESC`, chatID, from, to)
	if err != nil {
		return nil, err
	}
	type file struct{ id, kind string }
	files := map[int64]file{}
	for rows.Next() {
		var messageID int64
		var f file
		if err := rows.Scan(&messageID, &f.id, &f.kind); err != nil {
			rows.Close()
			return nil, err
		}
		files[messageID] = f
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, q := range quotes {
		for n := range q.Lines {
			l := &q.Lines[n]
			f, ok := files[l.MessageID]
			if l.FileID != "" || !ok || !domain.IsMedia(f.kind) {
				continue
			}
			l.Caption, _ = l.Shown()
			l.Kind, l.FileID = f.kind, f.id
		}
	}
	return quotes, nil
}

// RecapExists implements domain.Recaps.
func (s *Store) RecapExists(ctx context.Context, chatID int64, year int) (exists bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM recaps WHERE group_id = $1 AND year = $2)`, chatID, year).Scan(&exists)
	return exists, err
}

// ClaimRecap implements domain.Recaps.
func (s *Store) ClaimRecap(ctx context.Context, chatID int64, year int) (bool, error) {
	return s.exec1(ctx, `INSERT INTO recaps (group_id, year, status, created_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (group_id, year) DO NOTHING`, chatID, year, domain.StatusPublishing, s.utcNow())
}

// ReleaseRecap implements domain.Recaps.
func (s *Store) ReleaseRecap(ctx context.Context, chatID int64, year int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM recaps WHERE group_id = $1 AND year = $2 AND bot_message_id IS NULL`, chatID, year)
	return err
}

// FinishRecap implements domain.Recaps.
func (s *Store) FinishRecap(ctx context.Context, chatID int64, year int, status string, messageID int64, payload, operationError string) error {
	_, err := s.pool.Exec(ctx, `UPDATE recaps SET status = $3, bot_message_id = $4, payload = $5, operation_error = $6
		WHERE group_id = $1 AND year = $2`, chatID, year, status, nullInt64(messageID), nullStr(payload), nullStr(operationError))
	return err
}
