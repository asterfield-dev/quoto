// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
)

type fakeRecaps struct {
	rows   map[int64]string // chat to status
	exists int
}

func (f *fakeRecaps) RecapExists(_ context.Context, chat int64, _ int) (bool, error) {
	f.exists++
	_, ok := f.rows[chat]
	return ok, nil
}

func (f *fakeRecaps) ClaimRecap(_ context.Context, chat int64, _ int) (bool, error) {
	if _, ok := f.rows[chat]; ok {
		return false, nil
	}
	f.rows[chat] = domain.StatusPublishing
	return true, nil
}

func (f *fakeRecaps) ReleaseRecap(_ context.Context, chat int64, _ int) error {
	delete(f.rows, chat)
	return nil
}

func (f *fakeRecaps) FinishRecap(_ context.Context, chat int64, _ int, status string, _ int64, _, _ string) error {
	f.rows[chat] = status
	return nil
}

type fakeRecapWriter struct {
	calls int
	err   error
}

func (f *fakeRecapWriter) Recap(context.Context, domain.RecapRequest) (domain.RecapChoice, error) {
	f.calls++
	return domain.RecapChoice{Intro: "Hello", Winner: domain.RecapPick{QuoteID: 1}, Nominations: []domain.RecapPick{{QuoteID: 2, Title: "T"}}}, f.err
}

type fakeFiles map[string]bool // ids that are gone

func (f fakeFiles) FileUsable(_ context.Context, _, id string) bool { return !f[id] }

// newYear is a harness at 18:05 on 31 December in the default time zone, with a
// group of n quotes; quote 1 has a photo.
func newYear(t *testing.T, n int) (*harness, *fakeRecaps, *fakeRecapWriter) {
	h := newHarness(t)
	g := h.addGroup(chatA)
	h.clock.Set(time.Date(2026, 12, 31, 18, 5, 0, 0, g.Location()))
	history := &fakeHistory{}
	for i := 1; i <= n; i++ {
		history.published = append(history.published, domain.PastQuote{ID: int64(i), BotMessageID: 5, Day: day27, PostReactions: -1,
			Lines: []domain.ContextEntry{{Author: "A", Text: "text", IsPrimary: true}}})
	}
	if n > 0 {
		history.published[0].Lines[0] = domain.ContextEntry{Author: "A", Kind: domain.ContentPhoto, FileID: "F", IsPrimary: true}
	}
	recaps, writer := &fakeRecaps{rows: map[int64]string{}}, &fakeRecapWriter{}
	h.sched.d.History, h.sched.d.Recaps, h.sched.d.RecapWriter = history, recaps, writer
	return h, recaps, writer
}

func TestRecapGoesOutOnce(t *testing.T) {
	h, recaps, writer := newYear(t, 20)
	h.run()
	h.run()
	sent := h.sender.sentTo(chatA)
	if len(sent) != 1 || writer.calls != 1 || recaps.rows[chatA] != domain.StatusPublished || recaps.exists != 1 {
		t.Fatalf("sent %d, model calls %d, rows %v, lookups %d", len(sent), writer.calls, recaps.rows, recaps.exists)
	}
	if !strings.Contains(sent[0].text, "2026") || len(sent[0].media) != 1 {
		t.Errorf("post %s", sent[0].text)
	}
	if len(h.sender.pins) != 1 {
		t.Errorf("pins %v", h.sender.pins)
	}
	// After a restart the row still says it was sent.
	h.sched.groups = map[int64]*groupState{}
	h.run()
	if len(h.sender.sentTo(chatA)) != 1 || writer.calls != 1 {
		t.Error("sent again after a restart")
	}
}

func TestRecapNotSent(t *testing.T) {
	tests := map[string]func(h *harness, r *fakeRecaps){
		"too early": func(h *harness, _ *fakeRecaps) { h.clock.Advance(-10 * time.Minute) },
		"too late":  func(h *harness, _ *fakeRecaps) { h.clock.Advance(18 * time.Hour) },
		"no agreement": func(h *harness, _ *fakeRecaps) {
			h.store.groups[chatA].AgreementVersion = ptr("1.0")
		},
		"few quotes": func(h *harness, _ *fakeRecaps) {
			f := h.sched.d.History.(*fakeHistory)
			f.published = f.published[:19]
		},
		"row exists": func(_ *harness, r *fakeRecaps) { r.rows[chatA] = domain.StatusPublishing },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			h, recaps, writer := newYear(t, 20)
			change(h, recaps)
			h.run()
			if len(h.sender.sentTo(chatA)) != 0 || writer.calls != 0 {
				t.Errorf("sent %v, model calls %d", h.sender.sentTo(chatA), writer.calls)
			}
		})
	}
}

func TestRecapFailures(t *testing.T) {
	t.Run("refused rich goes out plain", func(t *testing.T) {
		h, recaps, _ := newYear(t, 20)
		h.sender.richErr = errors.New("Bad Request: RICH_MESSAGE_INVALID")
		h.run()
		if sent := h.sender.sentTo(chatA); len(sent) != 1 || sent[0].media != nil || recaps.rows[chatA] != domain.StatusPublished {
			t.Errorf("sent %+v rows %v", sent, recaps.rows)
		}
	})
	t.Run("unknown outcome is final", func(t *testing.T) {
		h, recaps, writer := newYear(t, 20)
		h.sender.richErr = errUnknownOutcome
		h.run()
		h.sender.richErr = nil
		h.clock.Advance(time.Hour)
		h.run()
		if len(h.sender.sentTo(chatA)) != 0 || recaps.rows[chatA] != domain.StatusPublishUnknown || writer.calls != 1 {
			t.Errorf("sent %v rows %v", h.sender.sentTo(chatA), recaps.rows)
		}
		if len(h.sender.alertList()) != 1 {
			t.Error("the developers were not told")
		}
	})
	t.Run("a certain failure is tried again without asking the model", func(t *testing.T) {
		h, recaps, writer := newYear(t, 20)
		h.sender.richErr = errors.New("Forbidden")
		h.sender.setErrors(errors.New("Forbidden"), nil, nil, nil)
		h.run()
		if len(recaps.rows) != 0 {
			t.Fatalf("rows %v", recaps.rows)
		}
		h.sender.richErr = nil
		h.sender.setErrors(nil, nil, nil, nil)
		h.run() // too soon
		if len(h.sender.sentTo(chatA)) != 0 {
			t.Error("no wait before the next try")
		}
		h.clock.Advance(recapRetryAfter)
		h.run()
		if len(h.sender.sentTo(chatA)) != 1 || writer.calls != 1 {
			t.Errorf("sent %d, model calls %d", len(h.sender.sentTo(chatA)), writer.calls)
		}
	})
	t.Run("a file that is gone", func(t *testing.T) {
		h, _, _ := newYear(t, 20)
		h.sched.d.Files = fakeFiles{"F": true}
		h.run()
		if sent := h.sender.sentTo(chatA); len(sent) != 1 || len(sent[0].media) != 0 || !strings.Contains(sent[0].text, "📷") {
			t.Errorf("sent %+v", sent)
		}
	})
}

func TestRecapDue(t *testing.T) {
	kyiv, _ := time.LoadLocation("Europe/Kyiv")
	for at, want := range map[string]int{
		"2026-12-31T17:59": 0, "2026-12-31T18:00": 2026, "2027-01-01T11:59": 2026, "2027-01-01T12:00": 0, "2026-12-30T20:00": 0, "2026-01-02T01:00": 0,
	} {
		now, err := time.ParseInLocation("2006-01-02T15:04", at, kyiv)
		if err != nil {
			t.Fatal(err)
		}
		if year, due := recapDue(now.UTC(), kyiv); year != want || due != (want != 0) {
			t.Errorf("%s: %d %t", at, year, due)
		}
	}
}

func TestPreviewRecap(t *testing.T) {
	h, recaps, _ := newYear(t, 3)
	h.clock.Set(t1903)
	if err := h.sched.PreviewRecap(context.Background(), chatA, 77); err != nil {
		t.Fatal(err)
	}
	if len(h.sender.sentTo(77)) != 1 || len(h.sender.sentTo(chatA)) != 0 || len(recaps.rows) != 0 || len(h.sender.pins) != 0 {
		t.Error("a preview touched the group")
	}
	if err := h.sched.PreviewRecap(context.Background(), -404, 77); err == nil {
		t.Error("an unknown group has a recap")
	}
}
