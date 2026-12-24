// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"testing"

	"github.com/asterfield-dev/quoto/internal/domain"
)

func TestPicture(t *testing.T) {
	r := newRig(t)
	r.files.payload["big"] = jpegBytes(2560, 1280)
	src := domain.MediaSource{Kind: domain.ContentPhoto, FileID: "big", MimeType: "image/jpeg"}

	got, err := r.p.Picture(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(got))
	if err != nil || cfg.Width != 1280 || cfg.Height != 640 {
		t.Errorf("%+v %v", cfg, err)
	}
	if left, _ := os.ReadDir(r.p.cfg.TempDir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}

	src.Kind = domain.ContentVideo
	if _, err := r.p.Picture(context.Background(), src); err == nil {
		t.Error("a video must not be loaded: videos do not go to Claude")
	}
	src.Kind = domain.ContentPhoto
	r.p.cfg.AnalysisEnabled = false
	if _, err := r.p.Picture(context.Background(), src); err == nil {
		t.Error("media analysis is off")
	}
}
