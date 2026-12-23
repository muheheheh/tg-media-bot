package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	defaultJPEGQuality      = 92
	defaultThumbMaxDownload = 5 * 1024 * 1024
)

// ImageConstraints defines caller-supplied limits for photo processing and document fallback.
type ImageConstraints struct {
	MaxDimensionSum   int
	MaxAspectRatio    float64
	MaxSizeBytes      int64
	JPEGQuality       int
	ConvertWebPToJPEG bool
	DocumentFormats   []string
}

// ThumbConstraints defines caller-supplied dimension and byte limits for JPEG thumbnails.
type ThumbConstraints struct {
	MaxSide      int
	MaxSizeBytes int64
	MaxDownload  int64
}

// ProcessedImage describes an image prepared according to caller constraints.
type ProcessedImage struct {
	Path       string
	Filename   string
	MimeType   string
	Width      int
	Height     int
	Size       int64
	AsDocument bool
	Converted  bool
}

// ProcessImage inspects a downloaded image file, optionally converts WebP to JPEG,
// and marks AsDocument when the image violates any configured ImageConstraints.
func ProcessImage(srcPath, destDir string, constraints ImageConstraints) (*ProcessedImage, error) {
	info, err := os.Stat(srcPath)
	if err != nil {
		return nil, err
	}

	header := readHeader(srcPath, 512)
	format := detectImageFormat(header)

	outPath := srcPath
	converted := false
	mimeType := mimeFromImageFormat(format)

	if constraints.ConvertWebPToJPEG && format == "webp" {
		quality := constraints.JPEGQuality
		if quality <= 0 {
			quality = defaultJPEGQuality
		}
		if jpgPath, ok := convertWebPToJPEG(srcPath, destDir, quality); ok {
			outPath = jpgPath
			format = "jpeg"
			mimeType = "image/jpeg"
			converted = true
			if newInfo, err := os.Stat(outPath); err == nil {
				info = newInfo
			}
		}
	}

	res := &ProcessedImage{
		Path:      outPath,
		Filename:  filepath.Base(outPath),
		MimeType:  mimeType,
		Size:      info.Size(),
		Converted: converted,
	}

	if ShouldSendAsDocument(0, 0, res.Size, format, constraints) {
		res.AsDocument = true
	}

	if f, err := os.Open(outPath); err == nil {
		defer f.Close()
		if cfg, _, err := image.DecodeConfig(f); err == nil {
			res.Width = cfg.Width
			res.Height = cfg.Height
			if ShouldSendAsDocument(cfg.Width, cfg.Height, res.Size, format, constraints) {
				res.AsDocument = true
			}
		} else if format == "webp" {
			if _, err := f.Seek(0, io.SeekStart); err == nil {
				if cfg, err := webp.DecodeConfig(f); err == nil {
					res.Width = cfg.Width
					res.Height = cfg.Height
					if ShouldSendAsDocument(cfg.Width, cfg.Height, res.Size, format, constraints) {
						res.AsDocument = true
					}
				}
			}
		}
	}

	return res, nil
}

// ShouldSendAsDocument reports whether an image should be delivered as a document
// based on the provided ImageConstraints.
func ShouldSendAsDocument(width, height int, sizeBytes int64, format string, constraints ImageConstraints) bool {
	if isDocumentFormat(format, constraints.DocumentFormats) {
		return true
	}
	if constraints.MaxSizeBytes > 0 && sizeBytes >= constraints.MaxSizeBytes {
		return true
	}
	if width <= 0 || height <= 0 {
		return false
	}
	if constraints.MaxDimensionSum > 0 && width+height > constraints.MaxDimensionSum {
		return true
	}
	if constraints.MaxAspectRatio > 0 {
		w, h := float64(width), float64(height)
		if w/h > constraints.MaxAspectRatio || h/w > constraints.MaxAspectRatio {
			return true
		}
	}
	return false
}

func isDocumentFormat(format string, docFormats []string) bool {
	if format == "" {
		return false
	}
	for _, f := range docFormats {
		if strings.EqualFold(format, f) {
			return true
		}
	}
	return false
}

func convertWebPToJPEG(srcPath, destDir string, quality int) (string, bool) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", false
	}
	defer f.Close()

	img, err := webp.Decode(f)
	if err != nil {
		return "", false
	}

	base := strings.TrimSuffix(filepath.Base(srcPath), filepath.Ext(srcPath))
	dstPath := filepath.Join(destDir, base+".jpg")
	out, err := os.Create(dstPath)
	if err != nil {
		return "", false
	}
	if err := jpeg.Encode(out, img, &jpeg.Options{Quality: quality}); err != nil {
		_ = out.Close()
		_ = os.Remove(dstPath)
		return "", false
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dstPath)
		return "", false
	}
	return dstPath, true
}

// PrepareThumbnail downloads a cover image and encodes a JPEG thumbnail
// conforming to constraints.
func PrepareThumbnail(
	ctx context.Context,
	client *http.Client,
	coverURLs []string,
	headers map[string]string,
	destDir string,
	baseName string,
	constraints ThumbConstraints,
) (string, error) {
	if len(coverURLs) == 0 {
		return "", errors.New("no cover urls")
	}
	maxDL := constraints.MaxDownload
	if maxDL <= 0 {
		maxDL = defaultThumbMaxDownload
	}
	rawPath, _, err := DownloadFile(ctx, client, coverURLs, destDir, baseName+"_raw", DownloadOptions{
		Headers:  headers,
		MaxBytes: maxDL,
	})
	if err != nil {
		return "", err
	}
	defer os.Remove(rawPath)

	return EncodeThumbnailFromFile(rawPath, filepath.Join(destDir, baseName+"_thumb.jpg"), constraints)
}

// EncodeThumbnailFromFile decodes an image file (JPEG/PNG/GIF/WebP), scales it
// within constraints.MaxSide, and encodes as JPEG within constraints.MaxSizeBytes.
func EncodeThumbnailFromFile(srcPath, dstPath string, constraints ThumbConstraints) (string, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	header := readHeader(srcPath, 32)
	var img image.Image
	if detectImageFormat(header) == "webp" {
		img, err = webp.Decode(f)
	} else {
		img, _, err = image.Decode(f)
	}
	if err != nil {
		return "", fmt.Errorf("decode thumbnail: %w", err)
	}

	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return "", errors.New("invalid thumbnail dimensions")
	}

	dstW, dstH := w, h
	if constraints.MaxSide > 0 && (w > constraints.MaxSide || h > constraints.MaxSide) {
		if w >= h {
			dstW = constraints.MaxSide
			dstH = max(1, h*constraints.MaxSide/w)
		} else {
			dstH = constraints.MaxSide
			dstW = max(1, w*constraints.MaxSide/h)
		}
	}

	var resized image.Image = img
	if dstW != w || dstH != h {
		dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Over, nil)
		resized = dst
	}

	var buf bytes.Buffer
	qualities := []int{85, 70, 55, 40}
	if constraints.MaxSizeBytes <= 0 {
		qualities = []int{85}
	}
	for _, q := range qualities {
		buf.Reset()
		if err := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: q}); err != nil {
			return "", err
		}
		if constraints.MaxSizeBytes <= 0 || int64(buf.Len()) <= constraints.MaxSizeBytes {
			break
		}
	}
	if constraints.MaxSizeBytes > 0 && int64(buf.Len()) > constraints.MaxSizeBytes {
		return "", fmt.Errorf("thumbnail exceeds %d bytes after compression", constraints.MaxSizeBytes)
	}
	if err := os.WriteFile(dstPath, buf.Bytes(), 0o600); err != nil {
		return "", err
	}
	return dstPath, nil
}

func readHeader(path string, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	readN, _ := io.ReadFull(f, buf)
	return buf[:readN]
}

func detectImageFormat(header []byte) string {
	if len(header) >= 12 && string(header[0:4]) == "RIFF" && string(header[8:12]) == "WEBP" {
		return "webp"
	}
	if len(header) >= 12 && string(header[4:8]) == "ftyp" {
		brand := strings.ToLower(string(header[8:12]))
		switch brand {
		case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
			return "heic"
		case "avif", "avis":
			return "avif"
		}
	}
	if len(header) >= 3 && header[0] == 0xFF && header[1] == 0xD8 && header[2] == 0xFF {
		return "jpeg"
	}
	if len(header) >= 8 && string(header[0:8]) == "\x89PNG\r\n\x1a\n" {
		return "png"
	}
	if len(header) >= 6 && (string(header[0:6]) == "GIF87a" || string(header[0:6]) == "GIF89a") {
		return "gif"
	}
	return "unknown"
}

func mimeFromImageFormat(format string) string {
	switch format {
	case "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "heic":
		return "image/heic"
	case "avif":
		return "image/avif"
	default:
		return "application/octet-stream"
	}
}
