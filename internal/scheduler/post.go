// SPDX-License-Identifier: Apache-2.0

package scheduler

import (
	"strconv"
	"strings"

	"github.com/asterfield-dev/quoto/internal/domain"
	"github.com/asterfield-dev/quoto/internal/i18n"
	"github.com/asterfield-dev/quoto/internal/post"
)

// mediaCaptionLimit is Telegram's caption limit. It is counted in code points
// over the whole HTML text, tags included, which is stricter than Telegram's
// own count and what the Python version did.
const mediaCaptionLimit = 1024

// captionBodyLimits are the quote lengths tried, longest first, when a media
// caption is over the limit. The context is dropped on the first of them.
var captionBodyLimits = [...]int{320, 220, 140, 80}

const (
	// mediaCaptionQuoteLimit cuts the quote of a media caption before the
	// caption as a whole is measured.
	mediaCaptionQuoteLimit = 520
	// mediaCaptionContextLimit cuts each line of the context in a media caption.
	mediaCaptionContextLimit = 140
)

// mediaCopyTypes are the content types the bot publishes by copying the
// original message under the caption instead of posting text.
var mediaCopyTypes = map[string]bool{
	domain.ContentPhoto:     true,
	domain.ContentImage:     true,
	domain.ContentVideo:     true,
	domain.ContentAnimation: true,
	domain.ContentVoice:     true,
	domain.ContentAudio:     true,
}

// canCopyMedia says the quote is published as a copy of the original message. A
// video message has no caption, so a copy of one would lose the whole post but
// the video.
func canCopyMedia(q domain.Quote) bool {
	return mediaCopyTypes[contentType(q)] && q.MessageID != 0
}

func contentType(q domain.Quote) string {
	if q.ContentType == "" {
		return domain.ContentText
	}
	return q.ContentType
}

// postView is what a quote post is built from.
type postView struct {
	Lang  string
	Quote domain.Quote
	// Author is the name of the quoted person, already localised when unknown.
	Author string
	// ReactionCount and the day make the info line.
	ReactionCount int
	MsgLink       string
	DetailsLink   string
	// Note is a line of interface text under the info line, not escaped. The
	// caption of a media post never carries it.
	Note string
}

// contextLines is the quote's stored context when it is a dialogue: at least two
// lines with something to show. A single one is the quote itself.
func contextLines(q domain.Quote, lang string) []post.Line {
	if lines := post.Lines(q.Context, lang); len(lines) > 1 {
		return lines
	}
	return nil
}

// richPost is the quote as a rich message that shows the files of the dialogue
// where they stood in the chat. ok is false when the ordinary post does as well:
// a dialogue without files, or a lone file, which a copy of its message shows
// natively. A lone video message is the exception, because Telegram gives those
// no caption.
func richPost(v postView) (domain.RichPost, bool) {
	lines := post.Lines(v.Quote.Context, v.Lang)
	if !post.Embeds(lines) || len(lines) == 1 && lines[0].Kind != domain.ContentVideoNote {
		return domain.RichPost{}, false
	}
	var album post.Album
	html := "<h3>" + post.Heading(quoteTitle(v.Lang, contentType(v.Quote))) + "</h3>" + album.Quote(lines, v.Lang)
	if v.Note != "" {
		html += "<p><i>" + v.Note + "</i></p>"
	}
	html += "<footer>" + infoLine(v) + " · " + footer(v) + "</footer>"
	return domain.RichPost{HTML: html, Media: album.Media}, true
}

func footer(v postView) string {
	return "<a href='" + v.MsgLink + "'>" + i18n.T(v.Lang, "common.original") + "</a> · " +
		"<a href='" + v.DetailsLink + "'>" + i18n.T(v.Lang, "common.details") + "</a> · #quoto"
}

// postText builds the quote post: title, the quote in a blockquote, the info
// line, an optional note and the footer with the two links, separated by blank
// lines. With mediaCaption it builds the caption of a copied media message and
// shortens it until it fits.
func postText(v postView, mediaCaption bool) string {
	q := v.Quote
	safeAuthor := domain.EscapeHTML(v.Author)
	lines := contextLines(q, v.Lang)

	info := infoLine(v)
	words, fileKind := domain.SplitCanonical(q.Text)
	if mediaCaption {
		fileKind = "" // the file is right above the caption
	}

	compose := func(body string) string {
		parts := []string{quoteTitle(v.Lang, contentType(q)), "<blockquote>" + body + "</blockquote>", info}
		if v.Note != "" && !mediaCaption {
			parts = append(parts, "<i>"+v.Note+"</i>")
		}
		parts = append(parts, footer(v))
		return strings.Join(parts, "\n\n")
	}

	limit := post.QuoteLimit
	if mediaCaption {
		limit = mediaCaptionQuoteLimit
	}
	body := quoteBody(post.Plain(words, fileKind, v.Lang, limit), safeAuthor)
	if len(lines) > 0 {
		body = contextBody(lines, v.Lang, mediaCaption)
	}

	text := compose(body)
	if !mediaCaption || domain.RuneLen(text) <= mediaCaptionLimit {
		return text
	}
	for _, limit := range captionBodyLimits {
		text = compose(quoteBody(domain.Truncate(words, limit), safeAuthor))
		if domain.RuneLen(text) <= mediaCaptionLimit {
			return text
		}
	}
	return compose(quoteBody("", safeAuthor))
}

// quoteBody is one line signed by its author. A file without a caption leaves
// only the signature.
func quoteBody(text, safeAuthor string) string {
	signature := "— <b>" + safeAuthor + "</b>"
	if text == "" {
		return signature
	}
	return "<i>«" + domain.EscapeHTML(text) + "»</i>\n" + signature
}

// contextBody prints the context as a dialogue: the quoted line in italics
// inside guillemets, the others as they are, a file by its name.
func contextBody(lines []post.Line, lang string, mediaCaption bool) string {
	rendered := make([]string, 0, len(lines))
	for _, l := range lines {
		limit := post.ContextLimit
		switch {
		case mediaCaption:
			limit = mediaCaptionContextLimit
		case l.Primary:
			limit = post.QuoteLimit
		}
		author := domain.EscapeHTML(l.Author)
		text := domain.EscapeHTML(post.Plain(l.Text, l.Kind, lang, limit))
		if l.Primary {
			rendered = append(rendered, "<b>"+author+":</b> <i>«"+text+"»</i>")
		} else {
			rendered = append(rendered, "<b>"+author+":</b> "+text)
		}
	}
	return strings.Join(rendered, "\n")
}

// infoLine is "3 ❤️ · 21 March": the number of reactions of any emoji when there
// are some, and the day of the window's closing cutoff. The model's score is on
// the details card; as stars it said four for nearly every quote.
func infoLine(v postView) string {
	date := i18n.FormatDate(v.Lang, v.Quote.QuoteDay, false)
	if v.ReactionCount > 0 {
		return strconv.Itoa(v.ReactionCount) + " ❤️ · " + date
	}
	return date
}

// quoteTitle is the heading by content type: photos and images, the three video
// kinds, voice and audio have their own; everything else, stickers included,
// is a quote.
func quoteTitle(lang, contentType string) string {
	switch contentType {
	case domain.ContentPhoto, domain.ContentImage:
		return i18n.T(lang, "quote_post.titles.photo")
	case domain.ContentVideo, domain.ContentAnimation, domain.ContentVideoNote:
		return i18n.T(lang, "quote_post.titles.video")
	case domain.ContentVoice:
		return i18n.T(lang, "quote_post.titles.voice")
	case domain.ContentAudio:
		return i18n.T(lang, "quote_post.titles.audio")
	}
	return i18n.T(lang, "quote_post.titles.text")
}

// boringText is the notice that replaces the quote on a day with nothing worth
// quoting. The model's reason, when it gave one, goes in a blockquote.
func boringText(lang, detailsLink, reason string) string {
	var b strings.Builder
	b.WriteString(i18n.T(lang, "boring.title"))
	b.WriteString("\n\n<i>")
	b.WriteString(i18n.T(lang, "boring.body"))
	b.WriteString("</i>")
	if reason != "" {
		b.WriteString("\n\n<blockquote><i>")
		b.WriteString(domain.EscapeHTML(reason))
		b.WriteString("</i></blockquote>")
	}
	b.WriteString("\n\n<a href='")
	b.WriteString(detailsLink)
	b.WriteString("'>")
	b.WriteString(i18n.T(lang, "common.details"))
	b.WriteString("</a> · #quoto")
	return b.String()
}

// messageLink is the link to the original message. Supergroup ids carry a -100
// prefix that t.me/c/ links leave out; any other id is used as it is.
func messageLink(chatID, messageID int64) string {
	id := strconv.FormatInt(chatID, 10)
	id = strings.TrimPrefix(id, "-100")
	return "https://t.me/c/" + id + "/" + strconv.FormatInt(messageID, 10)
}
