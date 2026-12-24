// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/asterfield-dev/quoto/internal/claude"
	"github.com/asterfield-dev/quoto/internal/domain"
)

// askSpec is one question to Claude that is not the day itself: the final
// choice, or a step of the year recap. There is no OpenRouter behind it, because
// each of them has an answer to fall back on.
type askSpec struct {
	step      string // names the question in the audit log
	requestID string
	system    string
	blocks    []claude.Block
	schema    json.RawMessage
	count     int // messages or quotes in the question, for the audit log
}

var errRefused = errors.New("the model declined to answer")

// ask sends the question, at most claudeAttempts times, and gives the text to
// parse, whose error makes the answer unusable. Every attempt is in the audit
// log. The usage is the total of the attempts that answered.
func (s *Service) ask(ctx context.Context, spec askSpec, parse func(content string) error) (string, domain.TokenUsage, error) {
	model := s.cfg.AnthropicEvalModel
	req := claude.Request{
		Model: model, MaxTokens: claudeEvalMaxTokens, System: spec.system,
		Messages: []claude.Message{{Role: "user", Blocks: spec.blocks}},
		Effort:   s.cfg.AnthropicEvalEffort, Schema: spec.schema,
	}
	body, err := req.AuditBody()
	if err != nil {
		return model, domain.TokenUsage{}, err
	}
	var total domain.TokenUsage
	for attempt := range claudeAttempts {
		rec := claudeRecord{
			RequestID: spec.requestID, Attempt: attempt + 1, Provider: providerAnthropic, Step: spec.step,
			MessageCount: spec.count, Request: requestRec{URL: claude.MessagesURL, Body: body},
		}
		resp, callErr := s.claude.Message(ctx, req)
		if callErr != nil {
			if ctx.Err() != nil {
				return model, total, ctx.Err()
			}
			rec.Error = s.claudeError(callErr)
			s.writeAudit(rec)
			err = callErr
			if !claude.IsRetryable(callErr) {
				return model, total, err
			}
			if attempt < claudeAttempts-1 && s.sleep(ctx, s.backoff(attempt)) != nil {
				return model, total, ctx.Err()
			}
			continue
		}

		usage := claudeTokenUsage(model, resp.Usage)
		total = addUsage(total, usage)
		actual := resp.Model
		if actual == "" {
			actual = model
		}
		content := strings.TrimSpace(resp.Text)
		rec.Usage = usageOf(usage)
		rec.Response = &claudeResponseRec{StatusCode: 200, ID: resp.ID, Model: actual, StopReason: resp.StopReason, Content: content}
		if d := resp.StopDetails; d != nil {
			rec.Response.StopDetails = &stopDetailsRec{Category: d.Category, Explanation: d.Explanation}
		}
		switch {
		case resp.StopReason == "refusal":
			err = errRefused
			rec.Error = errorRec{Type: "Refusal", Message: err.Error()}
			s.writeAudit(rec)
			return actual, total, err // it would be refused again
		case resp.StopReason == claude.StopSchemaFailed:
			err = errors.New(errSchemaFailed)
		case content == "":
			err = errors.New(errEmptyResponse)
		default:
			err = parse(content)
		}
		if err == nil {
			s.writeAudit(rec)
			return actual, total, nil
		}
		rec.Error = errorRec{Type: "ParseError", Message: err.Error()}
		s.writeAudit(rec)
	}
	return model, total, fmt.Errorf("%s: %w", spec.step, err)
}

// addUsage sums what two calls cost. A number one of them did not report is
// taken from the other.
func addUsage(a, b domain.TokenUsage) domain.TokenUsage {
	return domain.TokenUsage{
		PromptTokens:     addPtr(a.PromptTokens, b.PromptTokens),
		CompletionTokens: addPtr(a.CompletionTokens, b.CompletionTokens),
		ReasoningTokens:  addPtr(a.ReasoningTokens, b.ReasoningTokens),
		TotalTokens:      addPtr(a.TotalTokens, b.TotalTokens),
		CostUSD:          addPtr(a.CostUSD, b.CostUSD),
	}
}

func addPtr[T int | float64](a, b *T) *T {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	sum := *a + *b
	return &sum
}
