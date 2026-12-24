package search

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestSkippedWorkIsNotSuccessOrPendingThisPass(t *testing.T) {
	t.Setenv("KESTRAY_FFMPEG", "disabled")
	x, root := tempIndex(t)
	ctx := t.Context()
	write := func(name, body string) {
		check(t, os.WriteFile(filepath.Join(root, name), []byte(body), 0600))
	}
	write("note.md", "some text")
	write("blank.md", "\n")
	write("clip.wav", "not a WAV file")
	_, err := scan(ctx, x)
	check(t, err)
	voice := testSpeech(func(context.Context, string, func(int64, int64, string) error) error {
		return errors.New("decode failed")
	})
	model := new(fakeModel)
	_, err = x.IndexMedia(ctx, voice, nil)
	check(t, err)
	p, err := x.Encode(ctx, model, nil)
	check(t, err)
	totals, err := x.Totals(ctx)
	check(t, err)
	if p.Failed != 1 || p.Updated != 1 || totals.Encoded != 1 || totals.Eligible != 3 ||
		totals.SkippedVectors != 2 || totals.VectorWorkPending() || totals.SkippedSpeech != 1 ||
		totals.PendingSpeech != 1 || totals.Spoken != 0 {
		t.Fatal(p, totals)
	}
	matches(t, x, "blank.md", "", 1)
	p, err = x.Encode(ctx, model, nil)
	check(t, err)
	if p.Processed != 0 {
		t.Fatal("retried deferred files in the same pass", p)
	}

	// A replacement gets a new file ID. The old failure cannot complete it.
	write("blank.md", "now has text")
	_, err = scan(ctx, x)
	check(t, err)
	totals, err = x.Totals(ctx)
	check(t, err)
	if totals.SkippedVectors != 1 || !totals.VectorWorkPending() {
		t.Fatal(totals)
	}
	_, err = x.Encode(ctx, model, nil)
	check(t, err)
	check(t, x.SetRoots(ctx, []string{root}))
	totals, err = x.Totals(ctx)
	check(t, err)
	pending, err := x.PendingSpeech(ctx)
	check(t, err)
	if !pending || totals.SkippedSpeech != 0 || totals.SkippedVectors != 0 ||
		totals.Encoded != 2 || !totals.VectorWorkPending() {
		t.Fatal("refresh must retry only unfinished files", totals)
	}
}

func TestSkippedRefinementPreservesCoverage(t *testing.T) {
	x, root := tempIndex(t)
	model := new(batchFakeModel)
	sampleCatalog(t, x, root, model)
	model.failName = "a-long.md"
	p, err := x.Encode(t.Context(), model, nil)
	check(t, err)
	totals, err := x.Totals(t.Context())
	check(t, err)
	if p.Failed != 1 || totals.Encoded != 2 || totals.SkippedVectors != 0 ||
		totals.SkippedRefining != 1 || totals.VectorWorkPending() {
		t.Fatal(p, totals)
	}
}

func TestPictureConvertsWebPForLocalModel(t *testing.T) {
	// A solid 160 x 128 lossless WebP.
	data := []byte{
		0x52, 0x49, 0x46, 0x46, 0x24, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50,
		0x56, 0x50, 0x38, 0x4c, 0x17, 0x00, 0x00, 0x00, 0x2f, 0x9f, 0xc0, 0x1f,
		0x00, 0x07, 0x50, 0xb8, 0x82, 0x54, 0xb5, 0xff, 0x01, 0x00, 0x45, 0xfa,
		0xff, 0x5f, 0x22, 0xfa, 0x9f, 0xfa, 0x07, 0x00,
	}
	path := filepath.Join(t.TempDir(), "test.webp")
	check(t, os.WriteFile(path, data, 0600))
	input, err := picture(path)
	check(t, err)
	img, err := jpeg.Decode(bytes.NewReader(input))
	check(t, err)
	original, err := os.ReadFile(path)
	check(t, err)
	if img.Bounds().Dx() != 160 || img.Bounds().Dy() != 128 || !bytes.Equal(original, data) {
		t.Fatal("unexpected model input size or modified original")
	}
}
