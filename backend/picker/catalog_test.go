package picker

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/argval/yatko/github"
)

func TestCatalogMatchesShared(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	shared := filepath.Join(filepath.Dir(thisFile), "..", "..", "shared", "picker", "catalog.json")
	data, err := os.ReadFile(shared)
	if err != nil {
		t.Fatalf("read %s: %v", shared, err)
	}
	if !bytes.Equal(bytes.TrimSpace(data), bytes.TrimSpace(catalogJSON)) {
		t.Fatal("backend/picker/catalog.json is out of sync with shared/picker/catalog.json — copy the shared file into backend/picker/")
	}
}

func TestResolvePreferUsesCatalog(t *testing.T) {
	if got := ResolvePrefer("app-image"); got != "appimage" {
		t.Fatalf("ResolvePrefer(app-image) = %q", got)
	}
	if got := ResolvePrefer(".DMG"); got != "dmg" {
		t.Fatalf("ResolvePrefer(.DMG) = %q", got)
	}
}

func TestBzip2SourceKeepsItsRole(t *testing.T) {
	if f := FactsForAsset(github.Asset{Name: "tool-1.0-src.tar.bz2"}); f.Role != "source" || f.Extension != "tar.bz2" {
		t.Fatalf("role=%q extension=%q, want source tar.bz2", f.Role, f.Extension)
	}
	if got := ResolvePrefer(".tbz2"); got != "tar.bz2" {
		t.Fatalf("ResolvePrefer(.tbz2) = %q, want tar.bz2", got)
	}
}
