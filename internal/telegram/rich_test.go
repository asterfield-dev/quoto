// SPDX-License-Identifier: Apache-2.0

package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/quoto/internal/domain"
)

func richClient(c *tg.Client) *Client { return New(c, Config{}, nil) }

// Files that rich messages take by id keep the request JSON, and the message
// goes out silently.
func TestSendRichByFileID(t *testing.T) {
	c, api := newAPI(t, map[string][]reply{"sendRichMessage": {okResult(`{"message_id":77}`)}})
	id, err := richClient(c).SendRich(context.Background(), -5, domain.RichPost{
		HTML: `<img src="tg://photo?id=m0"/><video src="tg://video?id=m1"></video>`,
		Media: []domain.RichMedia{
			{ID: "m0", Kind: domain.ContentPhoto, FileID: "P"},
			{ID: "m1", Kind: domain.ContentAnimation, FileID: "A"},
			{ID: "m2", Kind: domain.ContentVoice, FileID: "V"},
		},
	})
	if err != nil || id != 77 {
		t.Fatalf("id %d err %v", id, err)
	}
	body := api.named("sendRichMessage")[0].Body
	want := map[string]any{
		"chat_id": float64(-5), "disable_notification": true,
		"rich_message": map[string]any{
			"html": `<img src="tg://photo?id=m0"/><video src="tg://video?id=m1"></video>`,
			"media": []any{
				map[string]any{"id": "m0", "media": map[string]any{"type": "photo", "media": "P"}},
				map[string]any{"id": "m1", "media": map[string]any{"type": "animation", "media": "A"}},
				map[string]any{"id": "m2", "media": map[string]any{"type": "voice_note", "media": "V"}},
			},
		},
	}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("body = %v", body)
	}
}

// Telegram refuses a video message by id, so it is downloaded and uploaded as a
// video.
func TestSendRichUploadsVideoNotes(t *testing.T) {
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_id":"N","file_unique_id":"u","file_path":"video_notes/1.mp4","file_size":5}}`)
		case strings.Contains(r.URL.Path, "video_notes"):
			_, _ = io.WriteString(w, "BYTES")
		default:
			raw, _ := io.ReadAll(r.Body)
			sent = string(raw)
			_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":8}}`)
		}
	}))
	defer srv.Close()
	id, err := richClient(tg.New(testToken, tg.WithAPIBase(srv.URL))).SendRich(context.Background(), -5, domain.RichPost{
		HTML: "x", Media: []domain.RichMedia{{ID: "m0", Kind: domain.ContentVideoNote, FileID: "N"}},
	})
	if err != nil || id != 8 {
		t.Fatalf("id %d err %v", id, err)
	}
	if !strings.Contains(sent, "BYTES") || !strings.Contains(sent, `"media":"attach://rich0"`) || !strings.Contains(sent, `"type":"video"`) {
		t.Errorf("request = %q", sent)
	}
}

// What fails before the send has a known outcome: the caller may post the quote
// another way.
func TestSendRichFailures(t *testing.T) {
	c, api := newAPI(t, map[string][]reply{
		"getFile":         {failure(400, "Bad Request: wrong file_id")},
		"sendRichMessage": {failure(400, "Bad Request: RICH_MESSAGE_VIDEO_INVALID"), failure(502, "Bad Gateway")},
	})
	a := richClient(c)
	send := func(kind string) error {
		_, err := a.SendRich(context.Background(), -5, domain.RichPost{
			HTML: "x", Media: []domain.RichMedia{{ID: "m0", Kind: kind, FileID: "N"}}})
		return err
	}
	for _, kind := range []string{domain.ContentVideoNote, domain.ContentSticker} {
		if err := send(kind); err == nil || a.OutcomeUnknown(err) {
			t.Errorf("%s: err %v, unknown %v", kind, err, a.OutcomeUnknown(err))
		}
	}
	if len(api.named("sendRichMessage")) != 0 {
		t.Error("something was sent")
	}
	if err := send(domain.ContentVideo); err == nil || a.OutcomeUnknown(err) {
		t.Errorf("a refusal is a known outcome: %v", err)
	}
	if err := send(domain.ContentVideo); err == nil || !a.OutcomeUnknown(err) {
		t.Errorf("a 502 is not: %v", err)
	}
}

func TestFileUsable(t *testing.T) {
	tests := []struct {
		kind string
		r    reply
		want bool
	}{
		{domain.ContentPhoto, okResult(`{"file_id":"F","file_unique_id":"u","file_path":"a.jpg"}`), true},
		{domain.ContentPhoto, failure(400, "Bad Request: wrong file_id or the file is temporarily unavailable"), false},
		{domain.ContentVideo, failure(400, "Bad Request: file is too big"), true},
		{domain.ContentVideoNote, failure(400, "Bad Request: file is too big"), false},
		{domain.ContentPhoto, failure(500, "Internal Server Error"), true},
	}
	for _, tt := range tests {
		c, _ := newAPI(t, map[string][]reply{"getFile": {tt.r}})
		if got := richClient(c).FileUsable(context.Background(), tt.kind, "F"); got != tt.want {
			t.Errorf("%s %+v: %t", tt.kind, tt.r, got)
		}
	}
}
