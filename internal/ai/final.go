// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/asterfield-dev/quoto/internal/claude"
	"github.com/asterfield-dev/quoto/internal/domain"
)

const (
	// aroundBefore and aroundAfter are how much of the chat the second step sees
	// around a finalist, and maxThread how far up a reply thread it goes.
	aroundBefore = 6
	aroundAfter  = 4
	maxThread    = 4
	// maxPictures bounds the photos of one question. A normalized photo is 100 to
	// 400 KB, so all of them stay within a few megabytes.
	maxPictures = 12
	// maxTasteDesc cuts the description of a file in the HISTORY block.
	maxTasteDesc = 300
)

// moment is a finalist with the chat around it.
type moment struct {
	candidate domain.EvalMessage
	score     float64 // 0..10
	around    []domain.EvalMessage
}

// moments builds the finalists from the scores of the first step, best first.
func moments(msgs []domain.EvalMessage, scores []domain.Score) []moment {
	at := make(map[int64]int, len(msgs))
	for i, m := range msgs {
		at[m.ID] = i
	}
	ranked := slices.Clone(scores)
	slices.SortStableFunc(ranked, func(a, b domain.Score) int {
		switch {
		case a.Value > b.Value:
			return -1
		case a.Value < b.Value:
			return 1
		}
		return 0
	})
	var out []moment
	for _, s := range ranked {
		i, ok := at[s.ID]
		if !ok || msgs[i].Kind == domain.ContentSticker {
			continue
		}
		show := map[int]bool{}
		for j := max(0, i-aroundBefore); j <= min(len(msgs)-1, i+aroundAfter); j++ {
			show[j] = true
		}
		for j, n := i, 0; n < maxThread; n++ {
			parent, ok := at[msgs[j].ReplyToID]
			if msgs[j].ReplyToID == 0 || !ok {
				break
			}
			show[parent] = true
			j = parent
		}
		m := moment{candidate: msgs[i], score: s.Value * 10}
		for j := range msgs {
			if show[j] {
				m.around = append(m.around, msgs[j])
			}
		}
		out = append(out, m)
	}
	return out
}

func isPicture(m domain.EvalMessage) bool {
	return m.Kind == domain.ContentPhoto || m.Kind == domain.ContentImage
}

// pictureIDs are the photos worth showing: each finalist's own first, then the
// ones around them, best finalist first.
func pictureIDs(ms []moment) []int64 {
	var ids []int64
	add := func(m domain.EvalMessage) {
		if isPicture(m) && len(ids) < maxPictures && !slices.Contains(ids, m.ID) {
			ids = append(ids, m.ID)
		}
	}
	for _, m := range ms {
		add(m.candidate)
	}
	for _, m := range ms {
		for _, a := range m.around {
			add(a)
		}
	}
	return ids
}

// final asks Claude to choose among the best moments of a day it has already
// scored. It returns res with the new pick; when anything goes wrong res stays
// as it was, because the first step's pick is a good one too.
func (s *Service) final(ctx context.Context, req domain.EvalRequest, res domain.EvalResult) domain.EvalResult {
	ms := moments(req.Messages, res.Scores)
	if len(ms) == 0 || s.claude == nil {
		return res
	}
	var text strings.Builder
	text.WriteString(historyBlock(req.Taste))
	for i, m := range ms {
		fmt.Fprintf(&text, "MOMENT %d\n{\"candidate\": %d, \"score\": %s, \"around\": %s}\n\n",
			i+1, m.candidate.ID, strconv.FormatFloat(m.score, 'f', 1, 64), userPayload(m.around))
	}
	blocks := []claude.Block{claude.TextBlock(text.String())}
	if req.Picture != nil {
		blocks = append(blocks, s.pictures(ctx, pictureIDs(ms), req.Picture)...)
	}

	var pick finalPick
	model, usage, err := s.ask(ctx, askSpec{
		step: "final", requestID: res.RequestID, system: finalPrompt + injectionGuard, blocks: blocks,
		schema: json.RawMessage(finalSchemaJSON), count: len(ms),
	}, func(content string) (err error) {
		pick, err = parseFinal(content, ms)
		return err
	})
	if res.Usage != nil {
		usage = addUsage(*res.Usage, usage)
	}
	res.Usage = &usage
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("the final choice failed, keeping the first one", "err", s.redact(err.Error()))
		}
		return res
	}

	code := domain.ReasonBoringDay
	if pick.publish {
		code = domain.ReasonWorthy
	}
	if res.QuoteChoice == nil || res.QuoteChoice.PrimaryID != pick.primary {
		s.log.Info("the final choice is another moment")
	}
	res.ActualModel = model
	res.Final = true
	res.DayVerdict = &domain.DayVerdict{ShouldPublish: pick.publish, ReasonCode: code, ReasonText: pick.remark}
	res.QuoteChoice = &domain.QuoteChoice{PrimaryID: pick.primary, ContextIDs: pick.context, ContextNeeded: len(pick.context) > 1}
	res.Scores = slices.Clone(res.Scores)
	if i := slices.IndexFunc(res.Scores, func(sc domain.Score) bool { return sc.ID == pick.primary }); i >= 0 {
		res.Scores[i].Value = pick.score
	} else {
		res.Scores = append(res.Scores, domain.Score{ID: pick.primary, Value: pick.score})
	}
	return res
}

// pictures loads the photos as blocks, each after a line that says whose it is.
// One that cannot be had is left out: its description is in the text.
func (s *Service) pictures(ctx context.Context, ids []int64, load func(context.Context, int64) ([]byte, error)) []claude.Block {
	var blocks []claude.Block
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		jpeg, err := load(ctx, id)
		if err != nil || len(jpeg) == 0 || int64(len(jpeg)) > claudeMediaMaxBytes {
			if err != nil && ctx.Err() == nil {
				s.log.Debug("photo not shown to the model", "id", id, "err", s.redact(err.Error()))
			}
			continue
		}
		blocks = append(blocks, claude.TextBlock("Photo of message "+strconv.FormatInt(id, 10)+":"), claude.ImageBlock("image/jpeg", jpeg))
	}
	return blocks
}

type finalPick struct {
	primary int64
	context []int64
	score   float64 // 0..1
	publish bool
	remark  string
}

// parseFinal reads the second step's answer. The quoted message must be one the
// model was shown and may quote.
func parseFinal(content string, ms []moment) (finalPick, error) {
	var a struct {
		PrimaryID     int64   `json:"primary_id"`
		ContextIDs    []int64 `json:"context_ids"`
		Score         float64 `json:"score"`
		ShouldPublish bool    `json:"should_publish"`
		ReasonText    string  `json:"reason_text"`
	}
	doc, err := extractJSON(content)
	if err != nil {
		return finalPick{}, err
	}
	if err := json.Unmarshal(doc, &a); err != nil {
		return finalPick{}, parseErrorf("final choice: %v", err)
	}
	shown := map[int64]string{}
	for _, m := range ms {
		for _, x := range m.around {
			shown[x.ID] = x.Kind
		}
	}
	if kind, ok := shown[a.PrimaryID]; !ok || kind == domain.ContentSticker {
		return finalPick{}, parseErrorf("final choice: %d cannot be the quote", a.PrimaryID)
	}
	p := finalPick{primary: a.PrimaryID, publish: a.ShouldPublish, score: math.Max(0, math.Min(10, a.Score)) / 10, remark: cleanRemark(a.ReasonText)}
	for _, id := range a.ContextIDs {
		if _, ok := shown[id]; ok {
			p.context = append(p.context, id)
		}
	}
	if len(p.context) == 1 && p.context[0] == p.primary {
		p.context = nil
	}
	return p, nil
}

// cleanRemark is a remark as it is stored: one line, without the quotation marks
// models like to put around it.
func cleanRemark(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	for _, q := range [][2]string{{"«", "»"}, {`"`, `"`}, {"“", "”"}} {
		if inner, ok := strings.CutPrefix(s, q[0]); ok {
			if inner, ok = strings.CutSuffix(inner, q[1]); ok && !strings.Contains(inner, q[0]) {
				s = inner
			}
		}
	}
	return clip(s, maxReasonText)
}

// historyBlock is the HISTORY part of the user turn, empty for a group whose
// taste is not known yet.
func historyBlock(t domain.Taste) string {
	if len(t.Liked) == 0 {
		return "" // misses alone say nothing: maybe nobody ever reacts here
	}
	type past struct {
		Reactions int        `json:"r"`
		Lines     []pastLine `json:"lines"`
	}
	convert := func(quotes []domain.PastQuote) []past {
		out := make([]past, 0, len(quotes))
		for _, q := range quotes {
			out = append(out, past{q.PostReactions, pastLines(q)})
		}
		return out
	}
	var b bytes.Buffer
	b.WriteString("HISTORY\n")
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(struct {
		Liked   []past `json:"liked"`
		Ignored []past `json:"ignored"`
	}{convert(t.Liked), convert(t.Ignored)})
	b.WriteString("\n")
	return b.String()
}

// pastLine is one message of an earlier quote as the model sees it.
type pastLine struct {
	Author string `json:"a"`
	Text   string `json:"t,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Desc   string `json:"desc,omitempty"`
	Quoted bool   `json:"q,omitempty"`
}

func pastLines(q domain.PastQuote) []pastLine {
	out := make([]pastLine, 0, len(q.Lines))
	for _, l := range q.Lines {
		text, kind := l.Shown()
		out = append(out, pastLine{
			Author: clip(l.Author, maxAuthorName), Text: clip(text, 500), Kind: kind,
			Desc: clip(describedAs(l.Text, kind), maxTasteDesc), Quoted: l.IsPrimary,
		})
	}
	return out
}

// describedAs is the description of the file in a stored canonical text.
func describedAs(stored, kind string) string {
	if kind == "" {
		return ""
	}
	if i := strings.Index("\n"+stored, "\n"+kind+": "); i >= 0 {
		return stored[i+len(kind)+2:]
	}
	return ""
}
