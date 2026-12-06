package provider

import (
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

func TestNormalizeTag(t *testing.T) {
	for in, want := range map[string]string{" Red Umbrella ": "red_umbrella", "1girl": "1girl", "傘": "傘", "smile!": "smile!"} {
		if got, err := NormalizeTag(in); err != nil || got != want {
			t.Errorf("%q -> %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "rating:explicit", "-tag", "~or", "https://x", "a/b", `a\b`, "a*", strings.Repeat("a", 49), "a\x00b", "<b>"} {
		if _, err := NormalizeTag(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestImageValidate(t *testing.T) {
	d := []byte("img")
	im := Image{MediaType: MediaJPEG, Data: d, SHA256: sha256.Sum256(d), Width: 1536, Height: 900}
	if err := im.Validate(DefaultMaxLongSide, DefaultMaxImageBytes); err != nil {
		t.Fatal(err)
	}
	big := im
	big.Width = 1537
	if err := big.Validate(DefaultMaxLongSide, DefaultMaxImageBytes); err == nil {
		t.Fatal("long side bound not enforced")
	}
	gif := im
	gif.MediaType = "image/gif"
	if err := gif.Validate(DefaultMaxLongSide, DefaultMaxImageBytes); err == nil {
		t.Fatal("gif accepted")
	}
	bad := im
	bad.SHA256[0] ^= 1
	if err := bad.Validate(DefaultMaxLongSide, DefaultMaxImageBytes); !errors.Is(err, jobs.ErrInputMismatch) {
		t.Fatal(err)
	}
}

func TestClassificationAndCaption(t *testing.T) {
	ok := Classification{Domain: "mixed", Medium: "3d", Subjects: []string{"character", "text"}, Composition: "manga"}
	if err := ValidateClassification(ok); err != nil {
		t.Fatal(err)
	}
	for _, c := range []Classification{
		{Domain: "anime", Medium: "3d", Composition: "manga"},
		{Domain: "acg", Medium: "3d", Composition: "manga", Subjects: []string{"character", "character"}},
		{Domain: "acg", Medium: "3d", Composition: "manga", Subjects: []string{"person"}},
	} {
		if ValidateClassification(c) == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	if _, err := ValidateCaption("line\x07bell"); err == nil {
		t.Fatal("control char accepted")
	}
	if s, err := ValidateCaption("  ok  "); err != nil || s != "ok" {
		t.Fatal(s, err)
	}
	if (EmbedItem{}).Modality() != "empty" || (EmbedItem{Text: "x", Image: &Image{}}).Modality() != "mixed" {
		t.Fatal("modality")
	}
}
