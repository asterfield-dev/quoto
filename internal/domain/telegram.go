// SPDX-License-Identifier: Apache-2.0

package domain

import "context"

// Sender is how the scheduler talks to Telegram; internal/telegram implements
// it. Everything it sends is HTML, silent (no notification sound) and without
// link previews, except Alert.
type Sender interface {
	// SendHTML posts text to the chat. A flood wait is waited out and retried:
	// three attempts, min(retry_after, 60)+1 seconds between them. Any other
	// error is returned at once.
	SendHTML(ctx context.Context, chatID int64, html string) (messageID int64, err error)
	// CopyWithCaption copies message messageID of the same chat as a new message
	// with the given HTML caption. Same retry rule as SendHTML.
	CopyWithCaption(ctx context.Context, chatID, messageID int64, captionHTML string) (newMessageID int64, err error)
	// SendRich posts a rich message: HTML with the files it shows in place. Same
	// retry rule as SendHTML. A file that could not be fetched for a re-upload is
	// a failure that did not deliver.
	SendRich(ctx context.Context, chatID int64, post RichPost) (messageID int64, err error)
	// Pin pins a message without notifying. No retry.
	Pin(ctx context.Context, chatID, messageID int64) error
	// Unpin takes one message out of the chat's pinned list. No retry.
	Unpin(ctx context.Context, chatID, messageID int64) error
	// SendAgreementReminder posts the "agreement not accepted" notice in lang
	// with the read-and-accept keyboard; outdated selects the "agreement
	// changed" wording. No retry.
	SendAgreementReminder(ctx context.Context, chatID int64, lang string, outdated bool) error
	// Alert sends a plain text message to every developer id, with sound.
	// Secrets are scrubbed first and the same key alerts at most once per ten
	// minutes. It never fails the caller.
	Alert(ctx context.Context, key, text string)

	// OutcomeUnknown reports whether a failed send may nevertheless have been
	// delivered: a timeout, a network error or a server error. The scheduler
	// then records publish_unknown instead of publish_failed and never retries.
	OutcomeUnknown(err error) bool
	// NothingToUnpin reports an Unpin refused because the message is not there
	// to unpin: deleted, never pinned, or already unpinned by a person. Missing
	// rights, a missing chat or a flood wait are not this; they may pass.
	NothingToUnpin(err error) bool
	// ChatNotFound reports Telegram's "chat not found" answer; the scheduler
	// then marks the group inactive.
	ChatNotFound(err error) bool
}

// RichMedia is one file of a rich message. The HTML refers to it by ID:
// <img src="tg://photo?id=ID"/>, tg://video or tg://audio.
type RichMedia struct {
	ID     string // 1 to 64 characters of A-Z, a-z, 0-9, _ and -
	Kind   string // content type; see RichTag
	FileID string
}

// RichPost is a message in Telegram's rich HTML with the files it shows.
type RichPost struct {
	HTML  string
	Media []RichMedia
}

// RichTag is the element that shows a file of this kind in rich HTML and the
// host of its tg:// link; ok is false for a kind a rich message cannot show.
func RichTag(kind string) (tag, host string, ok bool) {
	switch kind {
	case ContentPhoto, ContentImage:
		return "img", "photo", true
	case ContentVideo, ContentAnimation, ContentVideoNote:
		return "video", "video", true
	case ContentVoice, ContentAudio:
		return "audio", "audio", true
	}
	return "", "", false
}
