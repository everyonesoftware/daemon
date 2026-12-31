package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Pinned from the 2.1.352 release manifest (signature checked by hand, linux-x64).
const (
	claudeVersion = "2.1.352"
	claudeSHA256  = "8bc94a846d365351c589c3e249b3c15de0f4fa7b17e32b903ad137d9cfdfa2fa"
	claudeURL     = "https://downloads.claude.ai/claude-code-releases/" + claudeVersion + "/linux-x64/claude"
	claudePath    = "/data/bin/claude-" + claudeVersion
)

var fetchMu sync.Mutex

// ensureClaude downloads Claude Code the first time someone connects. The file
// only appears at claudePath after its checksum matches.
func ensureClaude() error {
	fetchMu.Lock()
	defer fetchMu.Unlock()
	if _, err := os.Stat(claudePath); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o700); err != nil {
		return err
	}
	partial := claudePath + ".partial"
	var err error
	for attempt := 1; attempt <= 8; attempt++ {
		if err = resume(partial); err == nil {
			break
		}
		log.Printf("download attempt %d: %v", attempt, err)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		return err
	}
	f, err := os.Open(partial)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != claudeSHA256 {
		os.Remove(partial)
		return errors.New("downloaded Claude Code failed its checksum")
	}
	if err := os.Chmod(partial, 0o700); err != nil {
		return err
	}
	return os.Rename(partial, claudePath)
}

// resume appends whatever is still missing from the partial file.
func resume(partial string) error {
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodGet, claudeURL, nil)
	if err != nil {
		return err
	}
	if info.Size() > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", info.Size()))
	}
	res, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		return nil // already complete; the checksum decides
	case res.StatusCode == http.StatusOK && info.Size() > 0:
		if err := f.Truncate(0); err != nil {
			return err
		}
	case res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent:
		return errors.New("download failed: " + res.Status)
	}
	_, err = io.Copy(f, res.Body)
	return err
}
