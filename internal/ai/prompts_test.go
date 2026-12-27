// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asterfield-dev/quoto/internal/domain"
	"github.com/asterfield-dev/quoto/internal/i18n"
)

func golden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// doc section 6 "Prompts": byte for byte, from the texts app/ai.py produced
// (testdata/*.txt, extracted from the Python source with ast).
func TestPromptsMatchPython(t *testing.T) {
	cases := []struct {
		file string
		got  string
	}{
		{"injection_guard.txt", injectionGuard},
		{"language_detection_prompt.txt", languageDetectionPrompt},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			if want := golden(t, tc.file); tc.got != want {
				t.Errorf("prompt differs from the Python text\n got: %q\nwant: %q", tc.got, want)
			}
		})
	}
}

// doc section 6 "Prompts": the spaces the prompts start with.
func TestPromptQuirksArePreserved(t *testing.T) {
	for name, p := range map[string]string{"injection guard": injectionGuard, "language detection": languageDetectionPrompt} {
		if !strings.HasPrefix(p, " ") {
			t.Errorf("%s prompt must start with a space", name)
		}
	}
}

// tests/test_ai.py::test_injection_guard_appended_to_system_prompt (AI-23), and
// AI-01: the system prompt carries what the model has to be told.
func TestPromptContents(t *testing.T) {
	for _, want := range []string{"only ever `i` values", "quote curator", "should_publish", "context_ids", "never the quoted message", "HISTORY", "THE REMARK"} {
		if !strings.Contains(dayPrompt, want) {
			t.Errorf("day prompt lacks %q", want)
		}
	}
	if !strings.Contains(injectionGuard, "untrusted data") {
		t.Error("injection guard lacks 'untrusted data'")
	}
}

// doc section 6: the language names in the detection prompt come from the locale
// files, in the order the Python prompt listed them.
func TestLanguagePromptListsTheLocales(t *testing.T) {
	list := i18n.PromptList()
	if !strings.Contains(languageDetectionPrompt, "options: "+list+". Prefer") {
		t.Errorf("language list missing or misplaced")
	}
	if !strings.Contains(languageDetectionPrompt, `"interface_language": "ru|uk|en|de|es|fr|it|pl|cs|tr|sv|be|ca|zh|ja|ar"}.`) {
		t.Error("code list missing")
	}
	if !strings.HasPrefix(list, "ru=Русский, uk=Українська, en=English, de=Deutsch,") {
		t.Errorf("list = %q", list)
	}
}

// 10-ai: the media prompt text and its version move together. The cache is
// keyed by the version, so editing a prompt without bumping it keeps serving
// descriptions the new prompt never wrote.
func TestMediaPromptsArePinnedToTheirVersion(t *testing.T) {
	pinned := map[string]string{
		"v4": "9197f0db10230997d8e58cec4d35b20cc597c52ecb0c64644e63c4c0682e22d0",
	}
	want, ok := pinned[domain.MediaPromptVersion]
	if !ok {
		t.Fatalf("domain.MediaPromptVersion is %q, which has no digest here: add %q: %q to pinned",
			domain.MediaPromptVersion, domain.MediaPromptVersion, mediaPromptDigest())
	}
	if got := mediaPromptDigest(); got != want {
		t.Fatalf("the media prompts changed but domain.MediaPromptVersion is still %q.\n"+
			"Bump the version (internal/domain/mediatext.go) and pin the new digest %q under the new version here.",
			domain.MediaPromptVersion, got)
	}
}

func TestMediaPromptSelection(t *testing.T) {
	cases := map[string]string{
		"voice": audioDescriptionPrompt, "audio": audioDescriptionPrompt,
		"video": videoDescriptionPrompt, "animation": videoDescriptionPrompt, "video_note": videoDescriptionPrompt,
		"sticker": stickerDescriptionPrompt,
		"photo":   imageDescriptionPrompt, "image": imageDescriptionPrompt, "": imageDescriptionPrompt, "document": imageDescriptionPrompt,
	}
	for kind, want := range cases {
		if got := mediaPrompt(domain.MediaDescribeRequest{Kind: kind}); got != want {
			t.Errorf("mediaPrompt(%q) is the wrong prompt", kind)
		}
	}
	for _, kind := range []string{"video", "animation", "video_note"} {
		if got := mediaPrompt(domain.MediaDescribeRequest{Kind: kind, Silent: true}); got != silentDescriptionPrompt {
			t.Errorf("a silent %s got the wrong prompt", kind)
		}
		if got := mediaPrompt(domain.MediaDescribeRequest{Kind: kind, Silent: true, Slowed: true}); got != silentDescriptionPrompt+slowedNote {
			t.Errorf("a slowed %s got the wrong prompt", kind)
		}
	}
}
