package buildinfo

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func resetRuntimeVersionCache() {
	runtimeVersionOnce = sync.Once{}
	cachedVersion = ""
}

func TestRuntimeVersionReadsPackagedVersionFile(t *testing.T) {
	originalPath := versionFilePath
	originalVersion := Version
	resetRuntimeVersionCache()
	t.Cleanup(func() {
		versionFilePath = originalPath
		Version = originalVersion
		resetRuntimeVersionCache()
	})

	versionFilePath = filepath.Join(t.TempDir(), "VERSION")
	Version = "fallback"
	if err := os.WriteFile(versionFilePath, []byte("0.4.49\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if actual := RuntimeVersion(); actual != "0.4.49" {
		t.Fatalf("RuntimeVersion() = %q, want %q", actual, "0.4.49")
	}
}

func TestRuntimeVersionFallsBackWhenVersionFileUnavailable(t *testing.T) {
	originalPath := versionFilePath
	originalVersion := Version
	resetRuntimeVersionCache()
	t.Cleanup(func() {
		versionFilePath = originalPath
		Version = originalVersion
		resetRuntimeVersionCache()
	})

	versionFilePath = filepath.Join(t.TempDir(), "missing")
	Version = "fallback"

	if actual := RuntimeVersion(); actual != "fallback" {
		t.Fatalf("RuntimeVersion() = %q, want %q", actual, "fallback")
	}
}
