package picker

import (
	"reflect"
	"slices"
	"testing"

	"github.com/argval/yatko/github"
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
		{"App-macos-x8664.dmg", []Arch{AMD64}},
		{"App_Apple_Silicon.dmg", []Arch{ARM64}},
		{"App-Apple-Silicon.dmg", []Arch{ARM64}},
		{"App.Apple.Silicon.dmg", []Arch{ARM64}},
		{"App Apple Silicon.dmg", []Arch{ARM64}},
		{"App_Intel.dmg", []Arch{AMD64}},
		{"Apple-Music-Player.dmg", nil},
		{"apple-silicon-monitor-linux-x64.zip", []Arch{AMD64}},
		{"Apple_Silicon_Monitor_win.exe", nil},
		{"Apple-Silicon-Monitor-x64.dmg", []Arch{AMD64}},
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

// Evidence order is hashed into Jev's cache key, so it must not follow map order.
func TestClassifyIsDeterministic(t *testing.T) {
	for _, name := range []string{"bun-linux-aarch64-android.zip", "tool-x86_64-linux-musl-static.tar.gz", "tool-linux-gnu-static-x64.tar.gz"} {
		want := DescribeAsset(github.Asset{Name: name})
		for range 200 {
			if got := DescribeAsset(github.Asset{Name: name}); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: %+v, then %+v", name, want, got)
			}
		}
	}
	for name, want := range map[string]Libc{"tool-linux-gnu-static-x64.tar.gz": LibcStatic, "tool-linux-musl-static-x64.tar.gz": LibcMusl} {
		if got := Classify(name).Libc; got != want {
			t.Errorf("%s: libc = %q, want %q", name, got, want)
		}
	}
}
