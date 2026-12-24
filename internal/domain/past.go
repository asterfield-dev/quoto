// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"context"
	"time"
)

// PastQuote is a published quote looked back at: what stood in the post, and how
// the chat took it.
type PastQuote struct {
	ID           int64
	Day          time.Time
	AuthorID     int64
	Author       string // empty when core knows no name
	MessageID    int64
	BotMessageID int64
	// Lines is the post's dialogue, never empty: a quote without a stored context
	// is one line. A line's file id is filled in where the evaluation reports
	// still know it.
	Lines []ContextEntry
	// Reactions were on the quoted message when it was picked, PostReactions on
	// the bot's post since. PostReactions is -1 when nobody counted.
	Reactions     int
	PostReactions int
}

// Taste is what a group reacted to and what it passed over, best first and
// newest first. Both are empty for a group the bot has not learned about yet.
type Taste struct {
	Liked   []PastQuote
	Ignored []PastQuote
}

// History reads the published quotes of a group.
type History interface {
	// Taste returns up to liked quotes with the most reactions on the bot's post
	// and up to ignored recent ones with none. Only quotes from since on count,
	// and only those older than a day: the chat needs time to react.
	Taste(ctx context.Context, chatID int64, since time.Time, liked, ignored int) (Taste, error)
	// Published returns every published quote with from <= day < to, oldest first.
	Published(ctx context.Context, chatID int64, from, to time.Time) ([]PastQuote, error)
}

// Recaps is quoto.recaps.
type Recaps interface {
	// RecapExists says the group has a row for the year, whatever became of it.
	RecapExists(ctx context.Context, chatID int64, year int) (bool, error)
	// ClaimRecap creates the group's row for the year. It reports false when there
	// is one already, whatever became of it.
	ClaimRecap(ctx context.Context, chatID int64, year int) (bool, error)
	// ReleaseRecap deletes the row of a recap that was certainly not sent, so that
	// it can be tried again.
	ReleaseRecap(ctx context.Context, chatID int64, year int) error
	// FinishRecap records the outcome: the message id when it was sent, what was
	// in it, and the error text otherwise.
	FinishRecap(ctx context.Context, chatID int64, year int, status string, messageID int64, payload, operationError string) error
}

// Recap statuses are the ones of a quote: publishing, published and
// publish_unknown.
