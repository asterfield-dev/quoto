// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/quoto/internal/claude"
	"github.com/asterfield-dev/quoto/internal/domain"
)

var _ domain.RecapWriter = (*Service)(nil)

const (
	// recapShortlist is how many quotes of the year go to the second step.
	recapShortlist = 30
	// recapNominations bounds the nominations besides the quote of the year.
	recapNominations = 6
	recapPictures    = 24
	maxRecapTitle    = 60
	maxRecapIntro    = 400
)

const recapInputRules = "Each quote is an object: `id`, `day`, `r` the number of reactions the chat gave to the post of the quote " +
	"(absent when nobody counted) and `lines`, the messages of the post. In a line `a` is the author, `t` the text, `kind` the " +
	"type of a file, `desc` a description of the file written by another model, `q` marks the quoted line."

const recapShortlistPrompt = `You are preparing the year recap of a Telegram group of friends. The user turn has every quote of the day the bot posted this year, oldest first. ` + recapInputRules + `

Choose the ` + "`shortlist`" + `: the 30 funniest quotes of the year, best first, fewer if there are fewer good ones. The best of them becomes the quote of the year, the others go into nominations.

` + funnyRules + `

Reactions here are the chat's own vote, so a quote with many of them needs a very good reason to be left out; but the chat was not equally busy all year and early posts may have none. Keep the list varied: different people, different months, different kinds of humour, and every photo, video or voice message that is really funny. Of several quotes with the same joke keep the best one.

Only the JSON object of the schema.`

var recapFinalPrompt = `You are writing the year recap of a Telegram group of friends. The bot posts it to the chat on the last evening of the year. The user turn has the funniest quotes of the day of the year. ` + recapInputRules + ` The photos follow as images, each after a line with the id of its quote.

` + "`winner`" + ` is the quote of the year: the one the whole chat will agree on. Compare the best ones with each other, look at the real photos, and take the one that is the funniest a year later, to somebody who has forgotten the day.
` + "`nominations`" + ` are five or six other quotes, each with a ` + "`title`" + ` of its own, up to 40 characters. A title is an award invented for exactly this quote and is funny together with it; it is not a category such as "Best photo" or "Joke of the year". Take different people and different kinds of moments, and at least two with a photo or a video if there are good ones. Every quote appears once.
` + "`intro`" + ` opens the recap: one or two short sentences to the chat about its year, with a joke made from what is in the quotes. No greeting formula, no list, no "this year was full of".

` + "`remark`" + ` goes under a quote. ` + remarkRulesShort + `

Write everything in the main language of the chat.
Only the JSON object of the schema.`

// remarkRulesShort is remarkRules without its field name and heading.
var remarkRulesShort = strings.TrimPrefix(remarkRules, "THE REMARK\n`reason_text` is a remark people read under the quote. ")

const recapShortlistSchema = `{"type":"object","additionalProperties":false,"properties":{` +
	`"shortlist":{"type":"array","items":{"type":"integer"}}},"required":["shortlist"]}`

const recapFinalSchema = `{"type":"object","additionalProperties":false,"properties":{` +
	`"winner":{"type":"object","additionalProperties":false,"properties":{"id":{"type":"integer"},"remark":{"type":"string"}},"required":["id","remark"]},` +
	`"nominations":{"type":"array","items":{"type":"object","additionalProperties":false,"properties":{` +
	`"id":{"type":"integer"},"title":{"type":"string"},"remark":{"type":"string"}},"required":["id","title","remark"]}},` +
	`"intro":{"type":"string"}},"required":["winner","nominations","intro"]}`

// Recap implements domain.RecapWriter: one call shortlists the year, a second
// one sees the shortlist with its photos and writes the recap.
func (s *Service) Recap(ctx context.Context, req domain.RecapRequest) (domain.RecapChoice, error) {
	if s.claude == nil || s.cfg.AnthropicEvalModel == "" {
		return domain.RecapChoice{}, errors.New("the year recap needs Claude, which is not configured")
	}
	byID := make(map[int64]domain.PastQuote, len(req.Quotes))
	for _, q := range req.Quotes {
		byID[q.ID] = q
	}
	requestID := s.newID()

	short := req.Quotes
	if len(req.Quotes) > recapShortlist {
		short = nil
		_, _, err := s.ask(ctx, askSpec{
			step: "recap_shortlist", requestID: requestID, system: recapShortlistPrompt + injectionGuard,
			blocks: []claude.Block{claude.TextBlock(recapPayload(req.Quotes))}, schema: json.RawMessage(recapShortlistSchema), count: len(req.Quotes),
		}, func(content string) error {
			var a struct {
				Shortlist []int64 `json:"shortlist"`
			}
			if err := decodeAnswer(content, &a); err != nil {
				return err
			}
			short = nil
			seen := map[int64]bool{}
			for _, id := range a.Shortlist {
				if q, ok := byID[id]; ok && !seen[id] && len(short) < recapShortlist {
					seen[id] = true
					short = append(short, q)
				}
			}
			if len(short) == 0 {
				return parseErrorf("the shortlist has no known quote")
			}
			return nil
		})
		if err != nil {
			return domain.RecapChoice{}, err
		}
	}

	blocks := []claude.Block{claude.TextBlock(recapPayload(short))}
	if req.Picture != nil {
		blocks = append(blocks, s.recapPictures(ctx, short, req.Picture)...)
	}
	var choice domain.RecapChoice
	_, _, err := s.ask(ctx, askSpec{
		step: "recap", requestID: requestID, system: recapFinalPrompt + injectionGuard, blocks: blocks,
		schema: json.RawMessage(recapFinalSchema), count: len(short),
	}, func(content string) (err error) {
		choice, err = parseRecap(content, short)
		return err
	})
	return choice, err
}

func (s *Service) recapPictures(ctx context.Context, quotes []domain.PastQuote, load func(context.Context, domain.ContextEntry) ([]byte, error)) []claude.Block {
	var blocks []claude.Block
	shown := 0
	for _, q := range quotes {
		for _, l := range q.Lines {
			if l.Kind != domain.ContentPhoto && l.Kind != domain.ContentImage || l.FileID == "" || shown == recapPictures || ctx.Err() != nil {
				continue
			}
			jpeg, err := load(ctx, l)
			if err != nil || len(jpeg) == 0 || int64(len(jpeg)) > claudeMediaMaxBytes {
				continue // its description is in the text
			}
			shown++
			blocks = append(blocks, claude.TextBlock("Photo of quote "+strconv.FormatInt(q.ID, 10)+":"), claude.ImageBlock("image/jpeg", jpeg))
		}
	}
	return blocks
}

// recapPayload is the quotes as JSON, one to a line.
func recapPayload(quotes []domain.PastQuote) string {
	type quote struct {
		ID        int64      `json:"id"`
		Day       string     `json:"day"`
		Reactions *int       `json:"r,omitempty"`
		Lines     []pastLine `json:"lines"`
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, q := range quotes {
		x := quote{ID: q.ID, Day: q.Day.Format(time.DateOnly), Lines: pastLines(q)}
		if q.PostReactions >= 0 {
			x.Reactions = &q.PostReactions
		}
		_ = enc.Encode(x)
	}
	return b.String()
}

func parseRecap(content string, short []domain.PastQuote) (domain.RecapChoice, error) {
	var c domain.RecapChoice
	if err := decodeAnswer(content, &c); err != nil {
		return c, err
	}
	known := func(id int64) bool {
		return slices.ContainsFunc(short, func(q domain.PastQuote) bool { return q.ID == id })
	}
	if !known(c.Winner.QuoteID) {
		return c, parseErrorf("the quote of the year %d is not one of the quotes", c.Winner.QuoteID)
	}
	c.Intro = clip(strings.TrimSpace(c.Intro), maxRecapIntro)
	c.Winner.Title, c.Winner.Remark = "", cleanRemark(c.Winner.Remark)
	used := map[int64]bool{c.Winner.QuoteID: true}
	var kept []domain.RecapPick
	for _, n := range c.Nominations {
		n.Title, n.Remark = clip(cleanRemark(n.Title), maxRecapTitle), cleanRemark(n.Remark)
		if !known(n.QuoteID) || used[n.QuoteID] || n.Title == "" || len(kept) == recapNominations {
			continue
		}
		used[n.QuoteID] = true
		kept = append(kept, n)
	}
	c.Nominations = kept
	return c, nil
}

// decodeAnswer reads a structured answer into v.
func decodeAnswer(content string, v any) error {
	doc, err := extractJSON(content)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(doc, v); err != nil {
		return parseErrorf("the answer does not fit the schema: %v", err)
	}
	return nil
}
