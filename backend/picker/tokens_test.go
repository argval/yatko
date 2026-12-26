package picker

import (
	"slices"
	"testing"
)

func TestClassifyNumbersAreNotCPUs(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []Arch
	}{
		{"kotlin-native-prebuilt-linux-x86_64-2.4.0-M1.tar.gz", []Arch{AMD64}},
		{"kotlin-native-prebuilt-macos-x86_64-2.4.0-M1.tar.gz", []Arch{AMD64}},
		{"ideaIC-2026.1-M2-win.exe", nil},
		{"tool-linux-m10.tar.gz", nil},
		{"app-win32-2.0-M1.zip", []Arch{X86}},
		{"llama-b13865-bin-ubuntu-x64.zip", []Arch{AMD64}},
		{"tool-3861-linux.zip", nil},
		{"tool-linux-386.zip", []Arch{X86}},
		{"tool_linux386.zip", []Arch{X86}},
		{"App-macos-m1.zip", []Arch{ARM64}},
		{"App-M4.dmg", []Arch{ARM64}},
	} {
		if got := Classify(tc.name).Arches; !slices.Equal(got, tc.want) {
			t.Errorf("%s: arches = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestClassifyProductNamesAreNotRoles(t *testing.T) {
	for _, tc := range []struct {
		name              string
		nonNative, source bool
	}{
		{"wasm-pack-v0.13.1-x86_64-unknown-linux-musl.tar.gz", false, false},
		{"wasi-sdk-25.0-arm64-macos.tar.gz", false, false},
		{"wasi-sysroot-25.0.tar.gz", true, false},
		{"tool-wasm32-wasi.tar.gz", true, false},
		{"tool-2.0-M1-wasm.zip", true, false},
		{"src-cli_6.0.0_linux_amd64.tar.gz", false, false},
		{"src_linux_amd64", false, false},
		{"src-1.0.tar.gz", false, true},
		{"source.tar.gz", false, true},
		{"tool-linux-amd64-source.tar.gz", false, true},
		{"src-cli-linux-amd64-src.tar.gz", false, true},
	} {
		if f := Classify(tc.name); f.NonNative != tc.nonNative || f.Source != tc.source {
			t.Errorf("%s: nonNative=%v source=%v, want %v %v", tc.name, f.NonNative, f.Source, tc.nonNative, tc.source)
		}
	}
}
