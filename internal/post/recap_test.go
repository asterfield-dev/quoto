// SPDX-License-Identifier: Apache-2.0

package post

import (
	"strings"
	"testing"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
)

func testRecap() Recap {
	r := Recap{Year: 2026, Lang: "en", ChatID: -1005}
	for i := int64(1); i <= 20; i++ {
		q := domain.PastQuote{
			ID: i, Day: time.Date(2026, time.March, int(i), 0, 0, 0, 0, time.UTC), AuthorID: i % 3, Author: "A<" + string(rune('a'+i%3)),
			MessageID: 100 + i, BotMessageID: 200 + i, PostReactions: int(i),
			Lines: []domain.ContextEntry{{MessageID: 100 + i, Author: "Ann", Text: "words & more", IsPrimary: true}},
		}
		if i%2 == 0 {
			q.Lines[0] = domain.ContextEntry{Author: "Ann", Text: "cap\nphoto: A cat.", Caption: "cap", Kind: domain.ContentPhoto, FileID: "F", IsPrimary: true}
		}
		r.Quotes = append(r.Quotes, q)
	}
	r.Choice = domain.RecapChoice{Intro: "What a <year>.", Winner: domain.RecapPick{QuoteID: 2, Remark: "yes & no"},
		Nominations: []domain.RecapPick{{QuoteID: 1, Title: "For <calm>"}, {QuoteID: 404, Title: "Gone"}}}
	return r
}

func TestRecapRich(t *testing.T) {
	r := testRecap()
	gallery := r.Gallery()
	if len(gallery) != 9 { // ten photos, one of them is the quote of the year
		t.Fatalf("gallery %d", len(gallery))
	}
	p := r.Rich(gallery)
	for _, want := range []string{
		"<h2>🎄 The Best of 2026</h2><p>What a &lt;year&gt;.</p>", "Quotes of the day this year: <b>20</b>", "Quoted most: <b>A&lt;c</b> (7)",
		"<h3>🏆 Quote of the Year</h3><figure><img", "<p>💬 <i>yes &amp; no</i></p>", "2 ❤️ · 2 March · <a href='https://t.me/c/5/102'>",
		"<h3>For &lt;calm&gt;</h3><blockquote>words &amp; more", "<tg-slideshow><img",
	} {
		if !strings.Contains(p.HTML, want) {
			t.Errorf("no %q in\n%s", want, p.HTML)
		}
	}
	if strings.Contains(p.HTML, "A cat") || strings.Contains(p.HTML, "Gone") || len(p.Media) != 10 {
		t.Errorf("media %d, html %s", len(p.Media), p.HTML)
	}
	if html := r.Rich(gallery[:2]).HTML; strings.Contains(html, "slideshow") {
		t.Error("a slideshow of two")
	}
}

func TestRecapPlainFits(t *testing.T) {
	r := testRecap()
	if text := r.Plain(); !strings.Contains(text, "📷 cap\n— <b>Ann</b>") || !strings.Contains(text, "<b>For &lt;calm&gt;</b>") {
		t.Errorf("plain %s", text)
	}
	for i := range r.Quotes {
		r.Quotes[i].Lines[0].Text = strings.Repeat("слово ", 300)
		r.Quotes[i].Lines[0].Kind, r.Quotes[i].Lines[0].FileID = "", ""
	}
	r.Choice.Nominations = nil
	for i := int64(3); i <= 20; i++ {
		r.Choice.Nominations = append(r.Choice.Nominations, domain.RecapPick{QuoteID: i, Title: "T", Remark: strings.Repeat("р", 200)})
	}
	if n := visibleLen(r.Plain()); n > maxMessage || n < maxMessage/2 {
		t.Errorf("length %d", n)
	}
}
