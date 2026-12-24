// SPDX-License-Identifier: Apache-2.0

package post

import (
	"reflect"
	"strings"
	"testing"

	"github.com/asterfield-dev/quoto/internal/domain"
)

func photo(author, caption, id string) domain.ContextEntry {
	return domain.ContextEntry{Author: author, Text: domain.CanonicalText("photo", caption, "описание"), Kind: "photo", Caption: caption, FileID: id}
}

func TestQuoteLayout(t *testing.T) {
	entries := []domain.ContextEntry{
		{Author: "A", Text: "раз\nдва"},
		photo("B", "", "1"), photo("B", "", "2"),
		{Text: strings.Repeat("слово ", 100)},
		{Author: "C", Text: "<панч>", IsPrimary: true},
	}
	var album Album
	got := album.Quote(Lines(entries, "ru"), "ru")
	for _, want := range []string{
		"<p><b>A:</b> раз<br>два</p>",
		`<figure><tg-collage><img src="tg://photo?id=m0"/><img src="tg://photo?id=m1"/></tg-collage><figcaption><b>B</b></figcaption></figure>`,
		"<p><b>Аноним:</b> слово слово",
		"слово…</p>",
		"<blockquote>&lt;панч&gt;<cite>C</cite></blockquote>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if strings.Contains(got, "описание") || len(album.Media) != 2 {
		t.Errorf("media %+v, html %q", album.Media, got)
	}
}

// A captioned photo starts a figure of its own, and so does another person's.
func TestQuoteDoesNotMergeCaptions(t *testing.T) {
	var album Album
	got := album.Quote(Lines([]domain.ContextEntry{photo("B", "", "1"), photo("B", "подпись", "2"), photo("C", "", "3")}, "ru"), "ru")
	if strings.Contains(got, "collage") || strings.Count(got, "<figure>") != 3 {
		t.Errorf("html %q", got)
	}
}

// Rows written before the file id was stored show the kind and no description.
func TestLinesFromOldSnapshots(t *testing.T) {
	entries := []domain.ContextEntry{
		{Author: "A", Text: "video: Файл: video, name=film-mobile.mp4, mime=video/mp4"},
		{Author: "B", Text: "глянь\nphoto: Кот.\nЕщё строка описания."},
		{Author: "C", Text: "photo это фото"},
	}
	want := []Line{{Author: "A", Kind: "video"}, {Author: "B", Text: "глянь", Kind: "photo"}, {Author: "C", Text: "photo это фото"}}
	lines := Lines(entries, "ru")
	if !reflect.DeepEqual(lines, want) || Embeds(lines) {
		t.Errorf("lines = %+v", lines)
	}
	if got := Plain("", "video", "ru", 0); got != "🎬 видео" {
		t.Errorf("Plain = %q", got)
	}
	if got := PlainStored(entries[1].Text, "ru"); got != "📷 глянь" {
		t.Errorf("PlainStored = %q", got)
	}
}

func TestTruncateWords(t *testing.T) {
	for in, want := range map[string]string{"один два три": "один два три", "один два три, четыре": "один два три…", strings.Repeat("я", 30): strings.Repeat("я", 13) + "…"} {
		if got := domain.TruncateWords(in, 14); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestLinesCutsPastedLogs(t *testing.T) {
	log := "a\n\nb\nc\nd"
	got := Lines([]domain.ContextEntry{{Author: "A", Text: log}, {Author: "A", Text: log, IsPrimary: true}, {Author: "A", Text: "a\nb"}}, "en")
	if got[0].Text != "a\nb\nc…" || got[1].Text != log || got[2].Text != "a\nb" {
		t.Errorf("%+v", got)
	}
}
