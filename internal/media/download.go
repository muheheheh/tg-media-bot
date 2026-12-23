package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// ErrFileTooLarge indicates a remote file exceeded the configured download limit.
var ErrFileTooLarge = errors.New("file exceeds maximum allowed size")

// DownloadOptions configures headers and byte limits for media downloads.
type DownloadOptions struct {
	Headers  map[string]string
	MaxBytes int64
}

// MsToSeconds converts milliseconds to whole seconds, ensuring sub-second
// non-zero clips (such as Live Photos) report at least 1s.
func MsToSeconds(ms int) int {
	if ms <= 0 {
		return 0
	}
	if ms < 1000 {
		return 1
	}
	return (ms + 500) / 1000
}

// DownloadFile tries each candidate URL in order and saves the file into destDir,
// enforcing opts.MaxBytes via both Content-Length pre-check and io.LimitReader.
func DownloadFile(ctx context.Context, client *http.Client, urls []string, destDir, baseName string, opts DownloadOptions) (string, string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if len(urls) == 0 {
		return "", "", errors.New("no download urls provided")
	}

	var lastErr error
	for _, rawURL := range urls {
		path, mimeType, err := downloadSingle(ctx, client, rawURL, destDir, baseName, opts)
		if err == nil {
			return path, mimeType, nil
		}
		if errors.Is(err, ErrFileTooLarge) {
			return "", "", err
		}
		lastErr = err
	}
	return "", "", lastErr
}

func downloadSingle(ctx context.Context, client *http.Client, rawURL, destDir, baseName string, opts DownloadOptions) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	for k, v := range opts.Headers {
		if strings.TrimSpace(k) != "" && v != "" {
			req.Header.Set(k, v)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return "", "", fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if opts.MaxBytes > 0 && resp.ContentLength > opts.MaxBytes {
		return "", "", ErrFileTooLarge
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", "", err
	}

	tmpPath := filepath.Join(destDir, baseName+".part")
	f, err := os.Create(tmpPath)
	if err != nil {
		return "", "", err
	}

	var reader io.Reader = resp.Body
	if opts.MaxBytes > 0 {
		reader = io.LimitReader(resp.Body, opts.MaxBytes+1)
	}

	written, copyErr := io.Copy(f, reader)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", "", closeErr
	}
	if opts.MaxBytes > 0 && written > opts.MaxBytes {
		_ = os.Remove(tmpPath)
		return "", "", ErrFileTooLarge
	}
	if written == 0 {
		_ = os.Remove(tmpPath)
		return "", "", errors.New("empty response body")
	}

	mimeType := detectMimeFromFile(tmpPath, resp.Header.Get("Content-Type"))
	ext := extFromMime(mimeType, rawURL)
	finalPath := filepath.Join(destDir, baseName+ext)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", err
	}
	return finalPath, mimeType, nil
}

func detectMimeFromFile(path, headerCT string) string {
	header := readHeader(path, 512)
	if imgFmt := detectImageFormat(header); imgFmt != "unknown" {
		return mimeFromImageFormat(imgFmt)
	}
	if len(header) >= 12 && string(header[4:8]) == "ftyp" {
		return "video/mp4"
	}
	if len(header) >= 3 && string(header[0:3]) == "ID3" {
		return "audio/mpeg"
	}
	if len(header) >= 2 && header[0] == 0xFF && (header[1]&0xE0) == 0xE0 {
		return "audio/mpeg"
	}
	if ct := strings.TrimSpace(strings.Split(headerCT, ";")[0]); ct != "" && ct != "application/octet-stream" {
		return ct
	}
	if len(header) > 0 {
		return http.DetectContentType(header)
	}
	return "application/octet-stream"
}

func extFromMime(mimeType, rawURL string) string {
	switch strings.ToLower(mimeType) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/heic":
		return ".heic"
	case "image/avif":
		return ".avif"
	case "video/mp4":
		return ".mp4"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return ".m4a"
	case "audio/aac":
		return ".aac"
	case "audio/ogg":
		return ".ogg"
	}
	if idx := strings.IndexAny(rawURL, "?#"); idx >= 0 {
		rawURL = rawURL[:idx]
	}
	if ext := strings.ToLower(filepath.Ext(rawURL)); len(ext) >= 2 && len(ext) <= 5 {
		return ext
	}
	return ".bin"
}
