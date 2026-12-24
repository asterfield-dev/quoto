// SPDX-License-Identifier: Apache-2.0

package telegram

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/asterfield-dev/tg"

	"github.com/asterfield-dev/quoto/internal/domain"
)

// maxReuploadBytes is the largest file taken from Telegram to be sent back as a
// video or a photo. Video messages and picture documents are far smaller.
const maxReuploadBytes = 20 << 20

// errNotSent marks a failure that happened before anything was sent, so the
// outcome of the send is known: nothing was delivered.
var errNotSent = errors.New("not sent")

// richUploads are the kinds a rich message does not take by file id. Telegram
// refuses a video message with RICH_MESSAGE_VIDEO_INVALID and a document is no
// photo; both are downloaded and sent again as what they show.
var richUploads = map[string]string{
	domain.ContentVideoNote: "note.mp4",
	domain.ContentImage:     "image",
}

// richType is the InputMedia type of a file in a rich message.
func richType(kind string) (string, bool) {
	switch kind {
	case domain.ContentPhoto, domain.ContentImage:
		return "photo", true
	case domain.ContentVideo, domain.ContentVideoNote:
		return "video", true
	case domain.ContentAnimation:
		return "animation", true
	case domain.ContentVoice:
		return "voice_note", true
	case domain.ContentAudio:
		return "audio", true
	}
	return "", false
}

type richInputMedia struct {
	Type  string `json:"type"`
	Media string `json:"media"`
}

type richMediaItem struct {
	ID    string         `json:"id"`
	Media richInputMedia `json:"media"`
}

type richMessage struct {
	HTML  string          `json:"html"`
	Media []richMediaItem `json:"media,omitempty"`
}

// SendRich implements domain.Sender. It is built on tg.CallMultipart and not on
// tg.SendRich, which cannot send silently.
func (c *Client) SendRich(ctx context.Context, chatID int64, post domain.RichPost) (int64, error) {
	msg := richMessage{HTML: post.HTML}
	files := map[string]string{} // multipart name to path on disk
	var dir string
	defer func() {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}()
	for i, m := range post.Media {
		kind, ok := richType(m.Kind)
		if !ok || m.FileID == "" {
			return 0, fmt.Errorf("%w: rich media %q: kind %q cannot be shown", errNotSent, m.ID, m.Kind)
		}
		ref := m.FileID
		if name, upload := richUploads[m.Kind]; upload {
			if dir == "" {
				var err error
				if dir, err = os.MkdirTemp("", "quoto-rich-"); err != nil {
					return 0, fmt.Errorf("%w: %w", errNotSent, err)
				}
			}
			part := fmt.Sprintf("rich%d", i)
			file, err := c.fetch(ctx, m.FileID, filepath.Join(dir, part+"-"+name))
			if err != nil {
				return 0, fmt.Errorf("%w: rich media %q: %w", errNotSent, m.ID, err)
			}
			files[part] = file
			ref = "attach://" + part
		}
		msg.Media = append(msg.Media, richMediaItem{ID: m.ID, Media: richInputMedia{Type: kind, Media: ref}})
	}

	fields := map[string]any{"chat_id": chatID, "rich_message": msg, "disable_notification": true}
	var id int64
	err := c.withFloodRetry(ctx, func(ctx context.Context) error {
		parts := make(map[string]tg.InputFile, len(files))
		for name, file := range files {
			// Opened per attempt: a reader that has been sent is empty.
			f, err := os.Open(file)
			if err != nil {
				return fmt.Errorf("%w: %w", errNotSent, err)
			}
			defer f.Close()
			parts[name] = tg.InputFileUpload{Filename: filepath.Base(file), Data: f}
		}
		var resp struct {
			OK     bool `json:"ok"`
			Result struct {
				MessageID int64 `json:"message_id"`
			} `json:"result"`
		}
		if err := c.tg.CallMultipart(ctx, "sendRichMessage", fields, parts, &resp); err != nil {
			return err
		}
		if !resp.OK || resp.Result.MessageID == 0 {
			return fmt.Errorf("%w: sendRichMessage carried no message_id", tg.ErrUnexpectedResult)
		}
		id = resp.Result.MessageID
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// fetch downloads a file by its id to dst, giving it the extension it has at
// Telegram, and returns the path.
func (c *Client) fetch(ctx context.Context, fileID, dst string) (string, error) {
	file, err := c.tg.GetFile(ctx, fileID)
	if err != nil {
		return "", fmt.Errorf("get file: %w", err)
	}
	if filepath.Ext(dst) == "" {
		dst += path.Ext(file.FilePath)
	}
	if err := c.tg.DownloadToFile(ctx, file.FilePath, dst, maxReuploadBytes); err != nil {
		return "", fmt.Errorf("download file: %w", err)
	}
	return dst, nil
}

// FileUsable reports whether SendRich can show the file: Telegram still knows
// its id, and a kind that is uploaded again can be downloaded. A doubt, such as a
// network error, counts as usable. A file too big to download is fine by its id.
func (c *Client) FileUsable(ctx context.Context, kind, fileID string) bool {
	_, err := c.tg.GetFile(ctx, fileID)
	var refused *tg.APIError
	if !errors.As(err, &refused) || refused.ErrorCode != 400 {
		return true
	}
	_, upload := richUploads[kind]
	return !upload && strings.Contains(refused.Description, "too big")
}
