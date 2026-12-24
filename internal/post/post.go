// SPDX-License-Identifier: Apache-2.0

// Package post draws quotes: the lines of a dialogue with the files that were in
// it, as rich HTML that shows the files in place and as plain HTML that names
// them. The daily post, the year recap and the details card share it, so a photo
// is never replaced by the description written for the model.
package post

import (
	"strconv"
	"strings"

	"github.com/asterfield-dev/quoto/internal/domain"
	"github.com/asterfield-dev/quoto/internal/i18n"
)

const (
	// ContextLimit cuts a line that only leads up to the quote: a forwarded
	// article must not bury the reply to it.
	ContextLimit = 200
	// contextRows cuts it by height: a pasted log is short rows, and many.
	contextRows = 3
	// QuoteLimit cuts the quoted line itself.
	QuoteLimit = 900
)

// Line is one message of a quote as it is shown.
type Line struct {
	Author  string // never empty
	Text    string // the person's own words, trimmed; may be empty with a Kind
	Kind    string // kind of the file, empty for plain text
	FileID  string
	Primary bool
}

// embeddable says a rich message can show the line's file.
func (l Line) embeddable() bool {
	_, _, ok := domain.RichTag(l.Kind)
	return ok && l.FileID != ""
}

// Lines reads a stored context. A line without an author is "Anonymous" in lang,
// one with neither words nor a file is left out, and one that only leads up to
// the quote keeps its first rows.
func Lines(entries []domain.ContextEntry, lang string) []Line {
	var lines []Line
	for _, e := range entries {
		text, kind := e.Shown()
		if text == "" && kind == "" {
			continue
		}
		if !e.IsPrimary {
			text = firstRows(text, contextRows)
		}
		author := e.Author
		if author == "" {
			author = i18n.T(lang, "common.anonymous")
		}
		lines = append(lines, Line{Author: author, Text: text, Kind: kind, FileID: e.FileID, Primary: e.IsPrimary})
	}
	return lines
}

// firstRows keeps the first n rows of a text that are not blank. A text without
// blank rows and short enough comes back as it is.
func firstRows(s string, n int) string {
	var rows []string
	for row := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(row) == "" {
			continue
		}
		if len(rows) == n {
			return strings.Join(rows, "\n") + "…"
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}

// Embeds says a rich message would show at least one file of the lines.
func Embeds(lines []Line) bool {
	for _, l := range lines {
		if l.embeddable() {
			return true
		}
	}
	return false
}

var icons = map[string]string{
	domain.ContentPhoto: "📷", domain.ContentImage: "📷", domain.ContentVideo: "🎬", domain.ContentAnimation: "🎞",
	domain.ContentVideoNote: "📹", domain.ContentVoice: "🎤", domain.ContentAudio: "🎵", domain.ContentSticker: "🖼",
	domain.ContentDocument: "📎",
}

// Plain is a line's words where its file cannot be shown: "📷 caption", or
// "📷 photo" in lang when there is no caption. limit cuts the words; 0 does not.
func Plain(text, kind, lang string, limit int) string {
	if limit > 0 {
		text = domain.TruncateWords(text, limit)
	}
	icon := icons[kind]
	if icon == "" {
		return text
	}
	if text == "" {
		text = i18n.T(lang, "media."+kind)
	}
	return icon + " " + text
}

// PlainStored is Plain for a text column that may hold a description.
func PlainStored(stored, lang string) string {
	text, kind := domain.SplitCanonical(stored)
	return Plain(text, kind, lang, 0)
}

// Album collects the files of one rich message while its HTML is written.
type Album struct{ Media []domain.RichMedia }

// Add puts a file into the album and returns the element that shows it, empty
// when a rich message cannot show the kind.
func (a *Album) Add(kind, fileID string) string {
	tag, host, ok := domain.RichTag(kind)
	if !ok || fileID == "" {
		return ""
	}
	id := "m" + strconv.Itoa(len(a.Media))
	a.Media = append(a.Media, domain.RichMedia{ID: id, Kind: kind, FileID: fileID})
	src := `<` + tag + ` src="tg://` + host + `?id=` + id + `"`
	if tag == "img" {
		return src + "/>"
	}
	return src + "></" + tag + ">"
}

// visual says a file can stand in a collage.
func visual(kind string) bool {
	tag, _, _ := domain.RichTag(kind)
	return tag == "img" || tag == "video"
}

// Quote writes the lines as rich blocks. A line that leads up to the quote is a
// paragraph, the quoted line a block quote signed by its author, and a file
// stands where it was in the chat with its author and caption under it. Files
// one person sent in a row become one collage.
func (a *Album) Quote(lines []Line, lang string) string {
	var b strings.Builder
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if !l.embeddable() {
			writeText(&b, l, lang, len(lines) == 1)
			continue
		}
		run := lines[i : i+1]
		for j := i + 1; j < len(lines) && visual(l.Kind) && visual(lines[j].Kind) && lines[j].embeddable() &&
			lines[j].Author == l.Author && lines[j].Text == ""; j++ {
			run = lines[i : j+1]
		}
		b.WriteString("<figure>")
		if len(run) > 1 {
			b.WriteString("<tg-collage>")
		}
		for _, f := range run {
			b.WriteString(a.Add(f.Kind, f.FileID))
		}
		if len(run) > 1 {
			b.WriteString("</tg-collage>")
		}
		b.WriteString("<figcaption><b>" + domain.EscapeHTML(l.Author))
		if l.Text != "" {
			b.WriteString(":</b> " + richText(l.Text, limitOf(l)))
		} else {
			b.WriteString("</b>")
		}
		b.WriteString("</figcaption></figure>")
		i += len(run) - 1
	}
	return b.String()
}

func writeText(b *strings.Builder, l Line, lang string, alone bool) {
	text := breaks(domain.EscapeHTML(Plain(l.Text, l.Kind, lang, limitOf(l))))
	author := domain.EscapeHTML(l.Author)
	if l.Primary || alone {
		b.WriteString("<blockquote>" + text + "<cite>" + author + "</cite></blockquote>")
		return
	}
	b.WriteString("<p><b>" + author + ":</b> " + text + "</p>")
}

func limitOf(l Line) int {
	if l.Primary {
		return QuoteLimit
	}
	return ContextLimit
}

func richText(s string, limit int) string {
	return breaks(domain.EscapeHTML(domain.TruncateWords(s, limit)))
}

// breaks keeps the line breaks of a text: rich HTML folds a bare newline.
func breaks(s string) string { return strings.ReplaceAll(s, "\n", "<br>") }

// Heading turns an interface title, which is bold HTML, into the text of a rich
// heading.
func Heading(title string) string {
	return strings.NewReplacer("<b>", "", "</b>", "").Replace(title)
}
