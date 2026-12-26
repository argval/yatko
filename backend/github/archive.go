package github

import (
	"archive/zip"
	"strings"
)

const archiveTailLimit = 128 << 10

// zipFileNames lists regular entries, skipping directories and __MACOSX forks.
func zipFileNames(r *zip.Reader) []string {
	var names []string
	for _, f := range r.File {
		if !strings.HasPrefix(f.Name, "__MACOSX/") && !f.FileInfo().IsDir() {
			names = append(names, f.Name)
		}
	}
	return names
}

// macAppBundle returns the first bundle path ("dir/App.app") that has both an
// Info.plist and an executable under Contents/MacOS. __MACOSX resource forks
// by themselves are not evidence of a Mac app.
func macAppBundle(names []string) string {
	info, executable := map[string]bool{}, map[string]bool{}
	for _, name := range names {
		if strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		bundle, rest, ok := strings.Cut(name, ".app/Contents/")
		if !ok {
			continue
		}
		if rest == "Info.plist" {
			info[bundle] = true
		}
		if strings.HasPrefix(rest, "MacOS/") && len(strings.TrimPrefix(rest, "MacOS/")) > 0 {
			executable[bundle] = true
		}
		if info[bundle] && executable[bundle] {
			return bundle + ".app"
		}
	}
	return ""
}
