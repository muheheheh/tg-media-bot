package media

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMsToSeconds(t *testing.T) {
	tests := []struct {
		in   int
		want int
	}{
		{0, 0},
		{-100, 0},
		{1, 1},
		{500, 1},
		{999, 1},
		{1000, 1},
		{1499, 1},
		{1500, 2},
		{15400, 15},
	}
	for _, tc := range tests {
		if got := MsToSeconds(tc.in); got != tc.want {
			t.Errorf("MsToSeconds(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestShouldSendAsDocument(t *testing.T) {
	constraints := ImageConstraints{
		MaxDimensionSum: 10000,
		MaxAspectRatio:  20.0,
		MaxSizeBytes:    10 * 1024 * 1024,
		DocumentFormats: []string{"heic", "avif"},
	}

	if !ShouldSendAsDocument(6000, 5000, 1024, "jpeg", constraints) {
		t.Error("expected width+height > 10000 to be document")
	}
	if !ShouldSendAsDocument(400, 9000, 1024, "jpeg", constraints) {
		t.Error("expected aspect ratio > 20 to be document")
	}
	if !ShouldSendAsDocument(1080, 1920, 10*1024*1024, "jpeg", constraints) {
		t.Error("expected >=10MB to be document")
	}
	if !ShouldSendAsDocument(1080, 1920, 1024, "heic", constraints) {
		t.Error("expected heic to be document")
	}
	if !ShouldSendAsDocument(1080, 1920, 1024, "avif", constraints) {
		t.Error("expected avif to be document")
	}
	if ShouldSendAsDocument(1080, 1920, 2*1024*1024, "jpeg", constraints) {
		t.Error("normal 1080x1920 jpeg should be photo")
	}
}

func TestProcessImageWebPConversionAndFallback(t *testing.T) {
	dir := t.TempDir()
	constraints := ImageConstraints{
		MaxDimensionSum:   10000,
		MaxAspectRatio:    20.0,
		MaxSizeBytes:      10 * 1024 * 1024,
		JPEGQuality:       92,
		ConvertWebPToJPEG: true,
		DocumentFormats:   []string{"heic", "avif"},
	}

	// Valid minimal lossless 1x1 WebP (VP8L) bytes.
	validWebP := []byte{
		0x52, 0x49, 0x46, 0x46, 0x1a, 0x00, 0x00, 0x00,
		0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x4c,
		0x0d, 0x00, 0x00, 0x00, 0x2f, 0x00, 0x00, 0x00,
		0x10, 0x07, 0x10, 0x11, 0x11, 0x88, 0x88, 0xfe,
		0x07, 0x00,
	}
	webpPath := filepath.Join(dir, "sample.webp")
	if err := os.WriteFile(webpPath, validWebP, 0o600); err != nil {
		t.Fatalf("write webp: %v", err)
	}

	res, err := ProcessImage(webpPath, dir, constraints)
	if err != nil {
		t.Fatalf("ProcessImage valid webp failed: %v", err)
	}
	if !res.Converted || res.MimeType != "image/jpeg" || !strings.HasSuffix(res.Path, ".jpg") {
		t.Errorf("expected webp->jpeg conversion, got %+v", res)
	}

	// Corrupt WebP should gracefully fall back to original file.
	corruptWebP := []byte("RIFF\x10\x00\x00\x00WEBPVP8 badpayload")
	corruptPath := filepath.Join(dir, "corrupt.webp")
	if err := os.WriteFile(corruptPath, corruptWebP, 0o600); err != nil {
		t.Fatalf("write corrupt webp: %v", err)
	}
	res2, err := ProcessImage(corruptPath, dir, constraints)
	if err != nil {
		t.Fatalf("ProcessImage corrupt webp failed: %v", err)
	}
	if res2.Converted || res2.Path != corruptPath {
		t.Errorf("expected fallback to original file, got %+v", res2)
	}
}

func TestEncodeThumbnailResize(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "big.png")
	img := image.NewRGBA(image.Rect(0, 0, 800, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 800; x++ {
			img.Set(x, y, color.RGBA{R: 100, G: 150, B: 200, A: 255})
		}
	}
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	constraints := ThumbConstraints{
		MaxSide:      320,
		MaxSizeBytes: 200 * 1024,
	}
	dst := filepath.Join(dir, "thumb.jpg")
	out, err := EncodeThumbnailFromFile(src, dst, constraints)
	if err != nil {
		t.Fatalf("EncodeThumbnailFromFile failed: %v", err)
	}
	tf, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer tf.Close()
	cfg, _, err := image.DecodeConfig(tf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width > constraints.MaxSide || cfg.Height > constraints.MaxSide {
		t.Errorf("thumbnail dimensions %dx%d exceed %d", cfg.Width, cfg.Height, constraints.MaxSide)
	}
	info, _ := os.Stat(out)
	if info.Size() > constraints.MaxSizeBytes {
		t.Errorf("thumbnail size %d exceeds %d", info.Size(), constraints.MaxSizeBytes)
	}
}

func TestDownloadFileSizeLimitAndCustomHeaders(t *testing.T) {
	var gotUA, gotRef string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotRef = r.Header.Get("Referer")
		if r.URL.Path == "/big" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, 2048))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10})
	}))
	defer srv.Close()

	headers := map[string]string{
		"User-Agent": "CustomUA/1.0",
		"Referer":    "https://example.org/",
	}

	path, mimeType, err := DownloadFile(context.Background(), srv.Client(), []string{srv.URL + "/ok"}, t.TempDir(), "img", DownloadOptions{
		Headers:  headers,
		MaxBytes: 1024,
	})
	if err != nil {
		t.Fatalf("DownloadFile ok failed: %v", err)
	}
	if mimeType != "image/jpeg" || !strings.HasSuffix(path, ".jpg") {
		t.Errorf("unexpected result: path=%q mime=%q", path, mimeType)
	}
	if gotUA != "CustomUA/1.0" || gotRef != "https://example.org/" {
		t.Errorf("headers not propagated: ua=%q ref=%q", gotUA, gotRef)
	}

	_, _, err = DownloadFile(context.Background(), srv.Client(), []string{srv.URL + "/big"}, t.TempDir(), "big", DownloadOptions{
		MaxBytes: 1024,
	})
	if !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}
}
