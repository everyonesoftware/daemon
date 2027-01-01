package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Claude Code is not shipped in the image. It is downloaded from Anthropic the
// first time someone connects, pinned to one release. The checksums come from
// that release's manifest.json, whose signature was verified against key
// 31DD DE24 DDFA B679 F42D 7BD2 BAA9 29FF 1A7E CACE when the pin was made.
const claudeVersion = "2.1.352"

var claudePlatforms = map[string]struct{ name, sha256 string }{
	"amd64": {"linux-x64", "8bc94a846d365351c589c3e249b3c15de0f4fa7b17e32b903ad137d9cfdfa2fa"},
	"arm64": {"linux-arm64", "c8cb45c2b0d99c8ff8c8d5c82bee3164a367da500de74635afb656278edf8588"},
}

var errClaudeRuntime = errors.New("Claude Code could not be prepared")

type claudeRuntime struct {
	dir      string
	mu       sync.Mutex
	progress claudeProgress
}

func claudeSupported() bool {
	_, ok := claudePlatforms[runtime.GOARCH]
	return ok && runtime.GOOS == "linux"
}

func (r *claudeRuntime) path() string { return filepath.Join(r.dir, "claude-"+claudeVersion) }

// installed returns the verified executable without ever downloading it.
func (r *claudeRuntime) installed() (string, error) {
	if info, err := os.Lstat(r.path()); err != nil || !info.Mode().IsRegular() {
		return "", errClaudeRuntime
	}
	return r.path(), nil
}

// ensure downloads the pinned release if needed. The file only appears at path
// after its checksum matches.
func (r *claudeRuntime) ensure(ctx context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if path, err := r.installed(); err == nil {
		return path, nil
	}
	platform, ok := claudePlatforms[runtime.GOARCH]
	if !ok || runtime.GOOS != "linux" {
		return "", errClaudeRuntime
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return "", errClaudeRuntime
	}
	url := "https://downloads.claude.ai/claude-code-releases/" + claudeVersion + "/" + platform.name + "/claude"
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer r.progress.reset()
	err := downloadVerified(ctx, client, url, platform.sha256, r.path(), &r.progress)
	if err != nil {
		return "", err
	}
	return r.path(), nil
}

// downloadVerified resumes an interrupted download and installs the file
// atomically once its SHA-256 matches.
func downloadVerified(
	ctx context.Context, client *http.Client, url, checksum, target string,
	progress *claudeProgress,
) error {
	partial := target + ".partial"
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		if err = resumeDownload(ctx, client, url, partial, progress); err == nil || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(attempt+1) * 500 * time.Millisecond):
		}
	}
	if err != nil {
		return errClaudeRuntime
	}
	file, err := os.Open(partial)
	if err != nil {
		return errClaudeRuntime
	}
	sum := sha256.New()
	_, err = io.Copy(sum, file)
	file.Close()
	if err != nil {
		return errClaudeRuntime
	}
	if hex.EncodeToString(sum.Sum(nil)) != checksum {
		_ = os.Remove(partial)
		return errClaudeRuntime
	}
	if os.Chmod(partial, 0o700) != nil || os.Rename(partial, target) != nil {
		return errClaudeRuntime
	}
	return nil
}

func resumeDownload(
	ctx context.Context, client *http.Client, url, partial string, progress *claudeProgress,
) error {
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	// Not O_APPEND: Windows cannot truncate an append-only handle.
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if info.Size() > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", info.Size()))
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	// Where this response starts in the file.
	offset := info.Size()
	switch {
	case response.StatusCode == http.StatusRequestedRangeNotSatisfiable && info.Size() > 0:
		return nil // already complete; the checksum decides
	case response.StatusCode == http.StatusOK:
		offset = 0
		if err := file.Truncate(0); err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
	case response.StatusCode != http.StatusPartialContent || info.Size() == 0:
		return errClaudeRuntime
	}
	// A release is about 320 MB; refuse anything far larger.
	total := int64(0)
	if response.ContentLength > 0 {
		total = offset + response.ContentLength
	}
	progress.begin(offset, total)
	body := claudeProgressReader{io.LimitReader(response.Body, 1<<30), progress}
	_, err = io.Copy(file, body)
	return err
}
