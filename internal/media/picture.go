// SPDX-License-Identifier: Apache-2.0

package media

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/asterfield-dev/quoto/internal/domain"
)

// errPictureOff is returned when media analysis is switched off for the bot.
var errPictureOff = errors.New("media analysis is off")

// Picture downloads a photo or a picture document and returns it as the JPEG
// the pipeline would describe: at most 1280 px on the long side. The caller has
// checked that the group lets its media be analysed.
func (p *Pipeline) Picture(ctx context.Context, src domain.MediaSource) ([]byte, error) {
	if !p.cfg.AnalysisEnabled {
		return nil, errPictureOff
	}
	if src.Kind != domain.ContentPhoto && src.Kind != domain.ContentImage {
		return nil, fmt.Errorf("a %s is not a picture", src.Kind)
	}
	ctx, cancel := context.WithTimeout(ctx, pictureTimeout)
	defer cancel()
	dir, err := os.MkdirTemp(p.cfg.TempDir, "quoto-picture-")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(dir)
	raw, err := p.download(ctx, src, dir)
	if err != nil {
		return nil, err
	}
	norm, err := p.normalizeImage(ctx, raw, dir)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(norm.Path)
}
