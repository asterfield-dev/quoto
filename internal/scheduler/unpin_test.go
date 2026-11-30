// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
)

func init() { unpinPause = 0 }

// addPublished stores published quotes of the chat for the days before day27,
// the newest first: days[0] back is day27 minus one. The bot's message id of the
// quote n days back is 1000+n.
func (h *harness) addPublished(chat int64, daysBack ...int) map[int]*domain.Quote {
	out := map[int]*domain.Quote{}
	for _, n := range daysBack {
		out[n] = h.store.addQuote(domain.Quote{
			GroupID: chat, QuoteDay: day27.AddDate(0, 0, -n), DecisionStatus: domain.StatusPublished,
			BotMessageID: int64(1000 + n),
		})
	}
	return out
}

func messageIDs(daysBack ...int) []int64 {
	var out []int64
	for _, n := range daysBack {
		out = append(out, int64(1000+n))
	}
	return out
}

func TestPublishUnpinsOutsideKeptDays(t *testing.T) {
	h := newHarness(t)
	h.addGroup(chatA)
	h.fill(chatA, 10)
	old := h.addPublished(chatA, 1, 2, 3, 4)

	h.run()

	// Default three days: today's new quote, yesterday's and the day before.
	if got, want := h.sender.unpinList(), messageIDs(4, 3); !reflect.DeepEqual(got, want) {
		t.Errorf("unpinned %v, want %v", got, want)
	}
	for n, q := range old {
		if want := n >= 3; h.store.isUnpinned(q.ID) != want {
			t.Errorf("quote %d days back: unpinned %t, want %t", n, !want, want)
		}
	}
}

func TestPublishSweepIsCapped(t *testing.T) {
	h := newHarness(t)
	h.addGroup(chatA)
	h.fill(chatA, 10)
	var back []int
	for n := 1; n <= 40; n++ {
		back = append(back, n)
	}
	h.addPublished(chatA, back...)

	h.run()

	if got := len(h.sender.unpinList()); got != unpinAfterPublish {
		t.Fatalf("unpinned %d after the publish, want %d", got, unpinAfterPublish)
	}
	// Oldest first, so the backlog drains from the far end.
	if got := h.sender.unpinList()[0]; got != 1040 {
		t.Errorf("first unpin %d, want 1040", got)
	}

	// The hourly sweep takes the rest, across more than one page.
	h.sched.sweepAllPins(context.Background())
	if got := len(h.sender.unpinList()); got != 38 {
		t.Errorf("unpinned %d in all, want 38 (days 3 to 40 back)", got)
	}
}

func TestSweepPinDays(t *testing.T) {
	tests := []struct {
		name string
		days *int
		want []int64
	}{
		{"one day keeps only the newest", ptr(1), messageIDs(3, 2, 1)},
		{"out of range is clamped to the lowest", ptr(0), messageIDs(3, 2, 1)},
		{"five days keep everything here", ptr(5), nil},
		{"unset is three", nil, messageIDs(3)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			// 19:03 UTC is past the 21:00 Kyiv cutoff, so day27 is the newest
			// day; it has a quote of its own.
			h.addGroup(chatA, func(g *domain.GroupSettings) { g.PinDays = tt.days })
			h.addPublished(chatA, 0, 1, 2, 3)

			h.sched.SweepPins(context.Background(), chatA)

			if got := h.sender.unpinList(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("unpinned %v, want %v", got, tt.want)
			}
		})
	}
}

// Before today's cutoff the newest day is yesterday, and the days are counted
// back from it.
func TestSweepBeforeCutoffCountsFromYesterday(t *testing.T) {
	h := newHarness(t)
	h.clock.Set(time.Date(2026, 3, 27, 12, 0, 0, 0, time.UTC)) // 14:00 in Kyiv
	h.addGroup(chatA)
	h.addPublished(chatA, 1, 2, 3, 4)

	h.sched.SweepPins(context.Background(), chatA)

	if got, want := h.sender.unpinList(), messageIDs(4); !reflect.DeepEqual(got, want) {
		t.Errorf("unpinned %v, want %v", got, want)
	}
}

func TestSweepLeavesGroupsWithPinningOff(t *testing.T) {
	h := newHarness(t)
	h.addGroup(chatA, func(g *domain.GroupSettings) { g.Pin = ptr(false) })
	h.addPublished(chatA, 5, 6, 7)

	h.sched.sweepAllPins(context.Background())

	if got := h.sender.unpinList(); len(got) != 0 {
		t.Errorf("unpinned %v in a group with pinning off", got)
	}
}

func TestSweepSkipsWhatIsNotPublishedOrAlreadyUnpinned(t *testing.T) {
	h := newHarness(t)
	h.addGroup(chatA)
	q := h.addPublished(chatA, 5, 6)
	h.store.addQuote(domain.Quote{GroupID: chatA, QuoteDay: day27.AddDate(0, 0, -7), DecisionStatus: domain.StatusSkippedBoring, NoticeMessageID: 1007})
	h.store.addQuote(domain.Quote{GroupID: chatA, QuoteDay: day27.AddDate(0, 0, -8), DecisionStatus: domain.StatusPublishUnknown})
	if err := h.store.MarkUnpinned(context.Background(), q[6].ID); err != nil {
		t.Fatal(err)
	}

	h.sched.SweepPins(context.Background(), chatA)

	if got, want := h.sender.unpinList(), messageIDs(5); !reflect.DeepEqual(got, want) {
		t.Errorf("unpinned %v, want %v", got, want)
	}
}

func TestSweepFailures(t *testing.T) {
	t.Run("a message that is gone is marked and the sweep goes on", func(t *testing.T) {
		h := newHarness(t)
		h.addGroup(chatA)
		q := h.addPublished(chatA, 5, 6, 7)
		h.sender.failUnpin(1006, errNotPinned)

		h.sched.SweepPins(context.Background(), chatA)

		if got, want := h.sender.unpinList(), messageIDs(7, 5); !reflect.DeepEqual(got, want) {
			t.Errorf("unpinned %v, want %v", got, want)
		}
		for n, qq := range q {
			if !h.store.isUnpinned(qq.ID) {
				t.Errorf("quote %d days back is not marked", n)
			}
		}
	})

	t.Run("missing rights stop the sweep and mark nothing more", func(t *testing.T) {
		h := newHarness(t)
		h.addGroup(chatA)
		q := h.addPublished(chatA, 5, 6, 7)
		h.sender.failUnpin(1006, errNoRights)

		h.sched.SweepPins(context.Background(), chatA)

		if got, want := h.sender.unpinList(), messageIDs(7); !reflect.DeepEqual(got, want) {
			t.Errorf("unpinned %v, want %v", got, want)
		}
		if h.store.isUnpinned(q[6].ID) || h.store.isUnpinned(q[5].ID) {
			t.Error("a quote the sweep did not unpin was marked")
		}

		// Rights come back: the next sweep finishes the job.
		h.sender.failUnpin(1006, nil)
		h.sched.SweepPins(context.Background(), chatA)
		if got, want := h.sender.unpinList(), messageIDs(7, 6, 5); !reflect.DeepEqual(got, want) {
			t.Errorf("unpinned %v, want %v", got, want)
		}
	})

	t.Run("a store failure stops the sweep", func(t *testing.T) {
		h := newHarness(t)
		h.addGroup(chatA)
		h.addPublished(chatA, 5, 6)
		h.store.fail("MarkUnpinned", errors.New("db down"))

		h.sched.SweepPins(context.Background(), chatA)

		if got := h.sender.unpinList(); len(got) != 1 {
			t.Errorf("unpinned %v, want one call before the stop", got)
		}
	})
}

// A second sweep of the same group while one runs does nothing.
func TestSweepOnePerGroup(t *testing.T) {
	h := newHarness(t)
	h.addGroup(chatA)
	h.addPublished(chatA, 5)
	if !h.sched.beginSweep(chatA) {
		t.Fatal("first claim refused")
	}
	h.sched.SweepPins(context.Background(), chatA)
	if got := h.sender.unpinList(); len(got) != 0 {
		t.Errorf("a concurrent sweep unpinned %v", got)
	}
	h.sched.endSweep(chatA)
	h.sched.SweepPins(context.Background(), chatA)
	if got := h.sender.unpinList(); len(got) != 1 {
		t.Errorf("unpinned %v after the first sweep ended", got)
	}
}
