// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
)

func yearOf(n int) []domain.PastQuote {
	var out []domain.PastQuote
	for id := int64(1); id <= int64(n); id++ {
		out = append(out, domain.PastQuote{
			ID: id, Day: time.Date(2026, 1, int(id), 0, 0, 0, 0, time.UTC), PostReactions: int(id) - 2,
			Lines: []domain.ContextEntry{{Author: "B", Text: "строка", IsPrimary: true}},
		})
	}
	out[2].Lines[0] = domain.ContextEntry{Author: "B", Text: "photo: Кот.", Kind: domain.ContentPhoto, FileID: "F3", IsPrimary: true}
	return out
}

func TestRecap(t *testing.T) {
	r := newRig(t, fullConfig())
	r.claude.reply = claudeSeq(
		claudeAnswer("claude-opus-5-6", `{"shortlist":[3,7,7,999,1]}`),
		claudeAnswer("claude-opus-5-6", `{"winner":{"id":3,"remark":"«ну да»"},"intro":" Год как год. ","nominations":[`+
			`{"id":3,"title":"Ещё раз","remark":""},{"id":7,"title":"За  выдержку","remark":"ок"},{"id":2,"title":"Не из списка","remark":""},{"id":1,"title":"","remark":""}]}`))
	var asked []string
	got, err := r.s.Recap(context.Background(), domain.RecapRequest{Year: 2026, Quotes: yearOf(31),
		Picture: func(_ context.Context, l domain.ContextEntry) ([]byte, error) {
			asked = append(asked, l.FileID)
			return []byte("JPEG"), nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Winner != (domain.RecapPick{QuoteID: 3, Remark: "ну да"}) || got.Intro != "Год как год." ||
		len(got.Nominations) != 1 || got.Nominations[0] != (domain.RecapPick{QuoteID: 7, Title: "За выдержку", Remark: "ок"}) {
		t.Errorf("choice %+v", got)
	}
	if len(asked) != 1 || asked[0] != "F3" {
		t.Errorf("photos %v", asked)
	}
	first := r.claude.calls[0].Messages[0].Blocks[0]
	raw, _ := json.Marshal(first)
	// Quote 1 was never counted, quote 2 was and got none.
	if !strings.Contains(string(raw), `{\"id\":1,\"day\":\"2026-01-01\",\"lines\"`) || !strings.Contains(string(raw), `{\"id\":2,\"day\":\"2026-01-02\",\"r\":0,`) ||
		!strings.Contains(string(raw), `\"kind\":\"photo\",\"desc\":\"Кот.\"`) {
		t.Errorf("first turn %.400s", raw)
	}
	raw, _ = json.Marshal(r.claude.calls[1].Messages[0].Blocks)
	if strings.Contains(string(raw), `\"id\":2,`) || !strings.Contains(string(raw), "Photo of quote 3:") {
		t.Errorf("second turn %.400s", raw)
	}
}

// A short year needs no shortlist, and a winner nobody sent is no answer.
func TestRecapUnknownWinner(t *testing.T) {
	r := newRig(t, fullConfig())
	bad := claudeAnswer("claude-opus-5-6", `{"winner":{"id":500,"remark":""},"intro":"","nominations":[]}`)
	r.claude.reply = claudeSeq(bad, bad, bad, bad, bad)
	if _, err := r.s.Recap(context.Background(), domain.RecapRequest{Year: 2026, Quotes: yearOf(20)}); err == nil {
		t.Fatal("no error")
	}
	for _, c := range r.claude.calls {
		if !strings.HasPrefix(c.System, "You are writing the year recap") {
			t.Error("a short year was shortlisted")
		}
	}
}

func TestRecapNeedsClaude(t *testing.T) {
	cfg := fullConfig()
	cfg.AnthropicKey = ""
	if _, err := newRig(t, cfg).s.Recap(context.Background(), domain.RecapRequest{Quotes: yearOf(20)}); err == nil {
		t.Fatal("no error")
	}
}
