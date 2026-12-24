// SPDX-License-Identifier: Apache-2.0

package domain

import "strings"

// mediaKinds are the content types whose stored text may carry a description
// written by the media pipeline.
var mediaKinds = []string{
	ContentPhoto, ContentImage, ContentVideo, ContentAnimation, ContentVideoNote,
	ContentVoice, ContentAudio, ContentSticker, ContentDocument,
}

// IsMedia says a content type is a file and not plain text.
func IsMedia(kind string) bool {
	for _, k := range mediaKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// SplitCanonical takes a stored text apart again: what the person wrote, and
// the kind of the file whose description CanonicalText put after it. kind is
// empty for a text without one. The description is written for the model and is
// never shown to people, so everything that prints a stored text goes through
// here.
func SplitCanonical(text string) (caption, kind string) {
	rest := text
	offset := 0
	for {
		line, _, more := strings.Cut(rest, "\n")
		for _, k := range mediaKinds {
			if strings.HasPrefix(line, k+": ") {
				return PyStrip(text[:offset]), k
			}
		}
		if !more {
			return PyStrip(text), ""
		}
		offset += len(line) + 1
		rest = text[offset:]
	}
}

// Shown is what a context entry says to a reader: the person's own words and
// the kind of file that came with them, empty for plain text. Entries stored
// before the kind was kept have it in their text.
func (e ContextEntry) Shown() (caption, kind string) {
	if IsMedia(e.Kind) {
		return PyStrip(e.Caption), e.Kind
	}
	return SplitCanonical(e.Text)
}

// TruncateWords is Truncate that prefers to cut at a space: it goes back to the
// last one when that loses at most a fifth of the limit.
func TruncateWords(s string, limit int) string {
	s = PyStrip(s)
	runes := []rune(s)
	if limit <= 0 {
		return ""
	}
	if len(runes) <= limit {
		return s
	}
	cut := limit - 1
	for i := cut; i > cut-max(1, limit/5) && i > 0; i-- {
		if isPySpace(runes[i]) {
			cut = i
			break
		}
	}
	return strings.TrimRight(PyRStrip(string(runes[:cut])), ",;:-–—") + "…"
}
