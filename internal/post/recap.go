// SPDX-License-Identifier: Apache-2.0

package post

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asterfield-dev/quoto/internal/domain"
	"github.com/asterfield-dev/quoto/internal/i18n"
)

const (
	// maxMedia is how many files one rich message takes.
	maxMedia = 50
	// The slideshow at the end of a recap is worth it from galleryMin files on.
	galleryMin = 3
	galleryMax = 10
	// maxMessage is Telegram's limit for an ordinary message, counted without tags.
	maxMessage = 4096
	// recapLimit cuts a quote of the recap in its plain form.
	recapLimit = 220
)

// Recap is a year of quotes ready to be drawn.
type Recap struct {
	Year   int
	Lang   string
	ChatID int64
	Quotes []domain.PastQuote // the whole year
	Choice domain.RecapChoice
}

// MessageLink is the link to a message of a group. Supergroup ids carry a -100
// prefix that t.me/c/ links leave out; any other id is used as it is.
func MessageLink(chatID, messageID int64) string {
	return "https://t.me/c/" + strings.TrimPrefix(strconv.FormatInt(chatID, 10), "-100") + "/" + strconv.FormatInt(messageID, 10)
}

// Picks are the quotes the recap names, the quote of the year first.
func (r Recap) Picks() []domain.PastQuote {
	var out []domain.PastQuote
	for _, p := range append([]domain.RecapPick{r.Choice.Winner}, r.Choice.Nominations...) {
		if q, ok := r.quote(p.QuoteID); ok {
			out = append(out, q)
		}
	}
	return out
}

func (r Recap) quote(id int64) (domain.PastQuote, bool) {
	i := slices.IndexFunc(r.Quotes, func(q domain.PastQuote) bool { return q.ID == id })
	if i < 0 {
		return domain.PastQuote{}, false
	}
	return r.Quotes[i], true
}

// Gallery are photos and videos of quotes the recap does not name, for the
// slideshow: the ones the chat reacted to most, in the order of the year.
func (r Recap) Gallery() []domain.ContextEntry {
	type shot struct {
		entry     domain.ContextEntry
		reactions int
		day       time.Time
	}
	picks := r.Picks()
	var shots []shot
	for _, q := range r.Quotes {
		if slices.ContainsFunc(picks, func(p domain.PastQuote) bool { return p.ID == q.ID }) {
			continue
		}
		for _, l := range q.Lines {
			// Video messages would have to be uploaded again, one by one.
			if _, kind := l.Shown(); l.FileID != "" && visual(kind) && kind != domain.ContentVideoNote && kind != domain.ContentImage {
				shots = append(shots, shot{l, max(q.Reactions, q.PostReactions), q.Day})
				break
			}
		}
	}
	slices.SortStableFunc(shots, func(a, b shot) int { return b.reactions - a.reactions })
	shots = shots[:min(len(shots), galleryMax)]
	slices.SortStableFunc(shots, func(a, b shot) int { return a.day.Compare(b.day) })
	out := make([]domain.ContextEntry, len(shots))
	for i, s := range shots {
		out[i] = s.entry
	}
	return out
}

// Rich is the recap as a rich message with the files in place. gallery is what
// Gallery returned, without the files that are gone.
func (r Recap) Rich(gallery []domain.ContextEntry) domain.RichPost {
	var album Album
	var b strings.Builder
	b.WriteString("<h2>" + Heading(i18n.T(r.Lang, "recap.title", "year", strconv.Itoa(r.Year))) + "</h2>")
	if r.Choice.Intro != "" {
		b.WriteString("<p>" + domain.EscapeHTML(r.Choice.Intro) + "</p>")
	}
	b.WriteString("<p>" + strings.Join(r.numbers(), "<br>") + "</p>")
	section := func(title string, p domain.RecapPick) {
		q, ok := r.quote(p.QuoteID)
		if !ok {
			return
		}
		b.WriteString("<hr/><h3>" + title + "</h3>" + album.Quote(Lines(q.Lines, r.Lang), r.Lang))
		if p.Remark != "" {
			b.WriteString("<p>💬 <i>" + domain.EscapeHTML(p.Remark) + "</i></p>")
		}
		b.WriteString("<footer>" + r.source(q) + "</footer>")
	}
	section(Heading(i18n.T(r.Lang, "recap.winner")), r.Choice.Winner)
	for _, n := range r.Choice.Nominations {
		section(domain.EscapeHTML(n.Title), n)
	}
	gallery = gallery[:min(len(gallery), max(0, maxMedia-len(album.Media)))]
	if len(gallery) >= galleryMin {
		b.WriteString("<hr/><h3>" + Heading(i18n.T(r.Lang, "recap.gallery")) + "</h3><tg-slideshow>")
		for _, l := range gallery {
			_, kind := l.Shown()
			b.WriteString(album.Add(kind, l.FileID))
		}
		b.WriteString("</tg-slideshow>")
	}
	b.WriteString("<footer>#quoto</footer>")
	return domain.RichPost{HTML: b.String(), Media: album.Media}
}

// Plain is the recap as an ordinary message: only the quoted lines, files by
// name. Nominations that do not fit are left out.
func (r Recap) Plain() string {
	head := i18n.T(r.Lang, "recap.title", "year", strconv.Itoa(r.Year))
	if r.Choice.Intro != "" {
		head += "\n\n" + domain.EscapeHTML(r.Choice.Intro)
	}
	parts := []string{head, strings.Join(r.numbers(), "\n")}
	add := func(title string, p domain.RecapPick) {
		q, ok := r.quote(p.QuoteID)
		if !ok {
			return
		}
		text := "<b>" + title + "</b>\n<blockquote>" + r.plainQuote(q) + "</blockquote>"
		if p.Remark != "" {
			text += "\n💬 <i>" + domain.EscapeHTML(p.Remark) + "</i>"
		}
		text += "\n" + r.source(q)
		if visibleLen(strings.Join(parts, "\n\n")+text)+len("\n\n\n\n#quoto") <= maxMessage {
			parts = append(parts, text)
		}
	}
	add(Heading(i18n.T(r.Lang, "recap.winner")), r.Choice.Winner)
	for _, n := range r.Choice.Nominations {
		add(domain.EscapeHTML(n.Title), n)
	}
	return strings.Join(append(parts, "#quoto"), "\n\n")
}

func (r Recap) plainQuote(q domain.PastQuote) string {
	lines := Lines(q.Lines, r.Lang)
	if len(lines) == 0 {
		return ""
	}
	l := lines[len(lines)-1]
	if i := slices.IndexFunc(lines, func(l Line) bool { return l.Primary }); i >= 0 {
		l = lines[i]
	}
	return domain.EscapeHTML(Plain(l.Text, l.Kind, r.Lang, recapLimit)) + "\n— <b>" + domain.EscapeHTML(l.Author) + "</b>"
}

// numbers are the lines "Quotes of the day: 264" and who was quoted most.
func (r Recap) numbers() []string {
	out := []string{i18n.T(r.Lang, "recap.count", "count", strconv.Itoa(len(r.Quotes)))}
	count := map[int64]int{}
	var best domain.PastQuote
	for _, q := range r.Quotes {
		if q.AuthorID == 0 || q.Author == "" {
			continue
		}
		// >= takes the latest name of whoever leads; a tie goes to the later one.
		if count[q.AuthorID]++; count[q.AuthorID] >= count[best.AuthorID] {
			best = q
		}
	}
	if n := count[best.AuthorID]; n > 1 {
		out = append(out, i18n.T(r.Lang, "recap.author", "name", domain.EscapeHTML(best.Author), "count", strconv.Itoa(n)))
	}
	return out
}

// source is "7 ❤️ · 21 March · Original".
func (r Recap) source(q domain.PastQuote) string {
	text := i18n.FormatDate(r.Lang, q.Day, false)
	if q.PostReactions > 0 {
		text = strconv.Itoa(q.PostReactions) + " ❤️ · " + text
	}
	id := q.MessageID
	if id == 0 {
		id = q.BotMessageID
	}
	return text + " · <a href='" + MessageLink(r.ChatID, id) + "'>" + i18n.T(r.Lang, "common.original") + "</a>"
}

var anyTag = regexp.MustCompile(`<[^>]*>`)

func visibleLen(html string) int { return domain.RuneLen(anyTag.ReplaceAllString(html, "")) }
