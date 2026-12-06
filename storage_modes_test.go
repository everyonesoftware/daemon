package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var fixtureCredentialModes sync.Map

func TestMain(m *testing.M) {
	if runtime.GOOS != "windows" || os.Getenv("GO_USAGE_RPC_HELPER") == "1" || os.Getenv("GO_CODEX_INFERENCE_HELPER") == "1" {
		os.Exit(m.Run())
	}

	// Windows stat reports DOS attributes as mode bits; it does not report
	// POSIX owner/group/other permissions. Translate only this test run's
	// synthetic credential fixtures. The shipped server does not use this hook.
	root, err := os.MkdirTemp("", "daemon-test-")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"TMP", "TEMP"} {
		if err := os.Setenv(name, root); err != nil {
			_ = os.Remove(root)
			panic(err)
		}
	}
	credentialStorageMode = func(path string, info os.FileInfo) os.FileMode {
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || !info.Mode().IsRegular() {
			return info.Mode()
		}
		if mode, ok := fixtureCredentialModes.Load(path); ok {
			return mode.(os.FileMode)
		}
		return 0600
	}
	code := m.Run()
	if err := os.Remove(root); err != nil {
		// Don't remove unexpected contents; report leaked fixture state.
		println("could not remove empty test scratch directory: " + err.Error())
		code = 1
	}
	os.Exit(code)
}

func markBroadCredentialFixture(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		fixtureCredentialModes.Store(path, os.FileMode(0644))
		t.Cleanup(func() { fixtureCredentialModes.Delete(path) })
	}
}
