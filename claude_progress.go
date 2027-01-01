package main

import (
	"io"
	"sync"
	"time"
)

// claudeDownload is what clients show while the server fetches Claude Code.
type claudeDownload struct {
	ReceivedBytes  int64 `json:"received_bytes"`
	TotalBytes     int64 `json:"total_bytes"`
	BytesPerSecond int64 `json:"bytes_per_second"`
	SecondsLeft    int64 `json:"seconds_left"`
}

// claudeProgress has its own lock because the download holds claudeRuntime.mu
// for as long as it runs. All methods accept a nil receiver.
type claudeProgress struct {
	mu              sync.Mutex
	received, total int64
	// Where and when the current request began; a resumed part doesn't count
	// toward the speed.
	base    int64
	started time.Time
	now     func() time.Time
}

func (p *claudeProgress) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// begin records a new request that continues from offset.
func (p *claudeProgress) begin(offset, total int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.received, p.base, p.total, p.started = offset, offset, max(total, 0), p.clock()
}

func (p *claudeProgress) add(count int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.received += int64(count)
}

func (p *claudeProgress) reset() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.received, p.total, p.base, p.started = 0, 0, 0, time.Time{}
}

// snapshot is nil when nothing is downloading. Speed and time left are zero
// until there is enough to estimate them.
func (p *claudeProgress) snapshot() *claudeDownload {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.total <= 0 {
		return nil
	}
	view := &claudeDownload{ReceivedBytes: min(p.received, p.total), TotalBytes: p.total}
	elapsed := p.clock().Sub(p.started).Seconds()
	if elapsed >= 1 && p.received > p.base {
		view.BytesPerSecond = int64(float64(p.received-p.base) / elapsed)
	}
	if left := view.TotalBytes - view.ReceivedBytes; left > 0 && view.BytesPerSecond > 0 {
		view.SecondsLeft = (left + view.BytesPerSecond - 1) / view.BytesPerSecond
	}
	return view
}

type claudeProgressReader struct {
	source   io.Reader
	progress *claudeProgress
}

func (r claudeProgressReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	r.progress.add(n)
	return n, err
}
