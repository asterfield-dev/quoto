// SPDX-License-Identifier: Apache-2.0

package domain

import "context"

// RecapRequest is a year of a group's published quotes.
type RecapRequest struct {
	Year   int
	Quotes []PastQuote
	// Picture returns the photo of a line as a JPEG. It is nil when the group's
	// pictures must not leave for a model.
	Picture func(ctx context.Context, line ContextEntry) ([]byte, error)
}

// RecapPick is one quote of the recap: PastQuote.ID, the title of its
// nomination (empty for the quote of the year) and a remark.
type RecapPick struct {
	QuoteID int64  `json:"id"`
	Title   string `json:"title,omitempty"`
	Remark  string `json:"remark,omitempty"`
}

// RecapChoice is what the model made of the year.
type RecapChoice struct {
	Intro       string      `json:"intro,omitempty"`
	Winner      RecapPick   `json:"winner"`
	Nominations []RecapPick `json:"nominations"`
}

// RecapWriter picks the quotes of a year. It asks Claude only: there is no
// second provider and no default choice, a year without an answer has no recap.
type RecapWriter interface {
	Recap(ctx context.Context, req RecapRequest) (RecapChoice, error)
}
