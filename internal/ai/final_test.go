// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/asterfield-dev/quoto/internal/claude"
	"github.com/asterfield-dev/quoto/internal/domain"
)

// photoDay is twenty messages; 12 is a photo that 13 answers and 20 replies to.
func photoDay() []domain.EvalMessage {
	var out []domain.EvalMessage
	for id := int64(1); id <= 20; id++ {
		out = append(out, domain.EvalMessage{ID: id, Author: "A", Text: "line"})
	}
	out[11] = domain.EvalMessage{ID: 12, Author: "B", Kind: domain.ContentPhoto, Caption: "ужин", Desc: "Сковорода."}
	out[12].Text = "вызывай пожарных"
	out[19].ReplyToID = 12
	out[4].Kind = domain.ContentSticker
	return out
}

const firstAnswer = `{"day":{"should_publish":true,"reason_code":"worthy","reason_text":"first remark"},` +
	`"quote":{"primary_id":1,"context_ids":[],"context_needed":false},` +
	`"messages":[{"id":1,"score":8},{"id":20,"score":6},{"id":13,"score":7}]}`

func finalRig(t *testing.T, answers ...any) *rig {
	r := newRig(t, fullConfig())
	r.s.oneStep = false
	r.claude.reply = claudeSeq(answers...)
	return r
}

func TestFinalChoiceReplacesTheFirst(t *testing.T) {
	r := finalRig(t, claudeAnswer("claude-opus-5-6", firstAnswer),
		claudeAnswer("claude-opus-5-6", `{"primary_id":13,"context_ids":[12,13,999],"score":8.5,"should_publish":true,"reason_text":" «Пожарные уже\n накрывают» "}`))
	var asked []int64
	res := r.s.Evaluate(context.Background(), domain.EvalRequest{
		Messages: photoDay(),
		Taste: domain.Taste{
			Liked: []domain.PastQuote{{PostReactions: 9, Lines: []domain.ContextEntry{
				{Author: "B", Text: "гляньте\nphoto: Кот в шапке."}, {Author: "C", Text: "<прошлый> хит", IsPrimary: true}}}},
			Ignored: []domain.PastQuote{{Lines: []domain.ContextEntry{{Author: "C", Text: "мимо", IsPrimary: true}}}},
		},
		Picture: func(_ context.Context, id int64) ([]byte, error) {
			asked = append(asked, id)
			return []byte("JPEGDATA"), nil
		},
	})

	if !res.Final || res.QuoteChoice.PrimaryID != 13 || !reflect.DeepEqual(res.QuoteChoice.ContextIDs, []int64{12, 13}) || !res.QuoteChoice.ContextNeeded {
		t.Fatalf("choice %+v final %t", res.QuoteChoice, res.Final)
	}
	if res.DayVerdict.ReasonText != "Пожарные уже накрывают" || !res.DayVerdict.ShouldPublish || res.DayVerdict.ReasonCode != domain.ReasonWorthy {
		t.Errorf("verdict %+v", res.DayVerdict)
	}
	if got := scoreMap(res.Scores); !near(got[13], 0.85) || !near(got[1], 0.8) {
		t.Errorf("scores %v", got)
	}
	if *res.Usage.TotalTokens != 3000 || !near(*res.Usage.CostUSD, 0.028) { // two calls of 1000 in, 500 out
		t.Errorf("usage %+v", res.Usage)
	}
	if !reflect.DeepEqual(asked, []int64{12}) {
		t.Errorf("photos asked for: %v", asked)
	}

	first, second := r.claude.calls[0], r.claude.calls[1]
	if !strings.HasPrefix(first.Messages[0].Text, `HISTORY`+"\n"+`{"liked":[{"r":9,"lines":[{"a":"B","t":"гляньте","kind":"photo","desc":"Кот в шапке."},{"a":"C","t":"<прошлый> хит","q":true}]}],"ignored":`) ||
		!strings.Contains(first.Messages[0].Text, "\nDAY\n[{") {
		t.Errorf("first turn %.300q", first.Messages[0].Text)
	}
	blocks, _ := json.Marshal(second.Messages[0].Blocks)
	text := string(blocks)
	for _, want := range []string{"HISTORY", `MOMENT 1\n{\"candidate\": 1, \"score\": 8.0`, `MOMENT 2\n{\"candidate\": 13`, `MOMENT 3\n{\"candidate\": 20`, "Photo of message 12:", `"media_type":"image/jpeg"`} {
		if !strings.Contains(text, want) {
			t.Errorf("the second turn lacks %s", want)
		}
	}
	if second.System != finalPrompt+injectionGuard {
		t.Error("the second step has another prompt")
	}

	// The audit log says which step it was and has no photo in it.
	rec := r.audit.record(t, 1)
	if rec["step"] != "final" || strings.Contains(string(r.audit.recs[1]), "SlBFR0RBVEE") || !strings.Contains(string(r.audit.recs[1]), "base64 characters left out") {
		t.Errorf("audit %.300s", r.audit.recs[1])
	}
	if _, ok := r.audit.record(t, 0)["step"]; ok {
		t.Error("the first step carries a step key")
	}
}

// The thread a finalist answers is shown even when it is far up the day.
func TestMoments(t *testing.T) {
	ms := moments(photoDay(), []domain.Score{{ID: 5, Value: 1}, {ID: 20, Value: 0.6}, {ID: 1, Value: 0.7}, {ID: 404, Value: 1}})
	if len(ms) != 2 || ms[0].candidate.ID != 1 || ms[1].candidate.ID != 20 {
		t.Fatalf("moments %+v", ms)
	}
	var ids []int64
	for _, m := range ms[1].around {
		ids = append(ids, m.ID)
	}
	if !reflect.DeepEqual(ids, []int64{12, 14, 15, 16, 17, 18, 19, 20}) {
		t.Errorf("around 20: %v", ids)
	}
}

// Whatever goes wrong in the second step, the first pick stands.
func TestFinalChoiceFailures(t *testing.T) {
	bad := claudeAnswer("claude-opus-5-6", `{"primary_id":5,"context_ids":[],"score":9,"should_publish":true,"reason_text":""}`) // a sticker
	refusal := claudeAnswer("claude-opus-5-6", "")
	refusal.StopReason = "refusal"
	for name, tc := range map[string]struct {
		answers []any
		calls   int
	}{
		"not quotable, twice": {[]any{bad, bad}, 3},
		"refused":             {[]any{refusal}, 2},
		"a final error":       {[]any{&claude.APIError{Status: 400, Message: "no"}}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			r := finalRig(t, append([]any{claudeAnswer("claude-opus-5-6", firstAnswer)}, tc.answers...)...)
			res := r.s.Evaluate(context.Background(), domain.EvalRequest{Messages: photoDay()})
			if res.Status != domain.RunParsed || res.Final || res.QuoteChoice.PrimaryID != 1 || res.DayVerdict.ReasonText != "first remark" {
				t.Errorf("res %+v", res)
			}
			if len(r.claude.calls) != tc.calls || r.router.count() != 0 {
				t.Errorf("claude calls %d", len(r.claude.calls))
			}
		})
	}
	t.Run("a photo that cannot be had", func(t *testing.T) {
		r := finalRig(t, claudeAnswer("claude-opus-5-6", firstAnswer), claudeAnswer("claude-opus-5-6", `{"primary_id":1,"context_ids":[1],"score":3,"should_publish":false,"reason_text":""}`))
		res := r.s.Evaluate(context.Background(), domain.EvalRequest{Messages: photoDay(),
			Picture: func(context.Context, int64) ([]byte, error) { return nil, errors.New("gone") }})
		if !res.Final || res.DayVerdict.ShouldPublish || res.DayVerdict.ReasonCode != domain.ReasonBoringDay || res.QuoteChoice.ContextNeeded {
			t.Errorf("res %+v %+v", res.DayVerdict, res.QuoteChoice)
		}
		if n := len(r.claude.calls[1].Messages[0].Blocks); n != 1 {
			t.Errorf("%d blocks", n)
		}
	})
}

func TestCleanRemark(t *testing.T) {
	for in, want := range map[string]string{
		"  a\n b ": "a b", "«а»": "а", `"x"`: "x", "«а» и «б»": "«а» и «б»", "": "",
	} {
		if got := cleanRemark(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}
