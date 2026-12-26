package jev

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/argval/yatko/cache"
	"github.com/argval/yatko/picker"
)

// A release too big to describe goes to the rules at once: no call, no failure
// for the shared breaker, so other repos keep Jev.
func TestHugeReleaseSkipsJevWithoutTrippingBreaker(t *testing.T) {
	names := []string{"tool-linux-amd64.tar.gz"}
	for i := range maxDescribed {
		names = append(names, fmt.Sprintf("tool-plugin%03d-windows-amd64.zip", i))
	}
	huge := assetsNamed(names...)
	c, fs := fakeJev(t, picks("", 0.95))
	p := &Primary{Client: c, Cache: cache.New()}
	for range breakerFails + 1 {
		p.Warm(context.Background(), "o/huge", "", huge)
		if _, ok := p.Decide(context.Background(), "o/huge", huge, picker.Linux, picker.AMD64, picker.PickOpts{}); ok {
			t.Fatal("huge release must fall back to the rules")
		}
	}
	if fs.calls() != 0 || p.fails.Load() != 0 || time.Now().UnixNano() < p.openUntil.Load() {
		t.Fatalf("calls=%d fails=%d openUntil=%d, want none", fs.calls(), p.fails.Load(), p.openUntil.Load())
	}
	if _, ok := p.Decide(context.Background(), "o/tool", linuxPair, picker.Linux, picker.AMD64, picker.PickOpts{}); !ok {
		t.Fatal("another repo lost Jev")
	}
	if _, ok := p.Decide(context.Background(), "o/huge", huge[:maxDescribed], picker.Linux, picker.AMD64, picker.PickOpts{}); !ok {
		t.Fatal("a release at the limit must still use Jev")
	}
}

// Probabilities are rounded to 2 decimals, so their sum may be off by 0.005 per option.
func TestValidChoiceAllowsRoundingPerOption(t *testing.T) {
	build := func(n int, sum float64) (answer, []string) {
		a := answer{Type: "choice", Choice: "file0", Confidence: 0.5, Probabilities: map[string]float64{}}
		var options []string
		for i := range n {
			o := fmt.Sprintf("file%d", i)
			options = append(options, o)
			a.Probabilities[o] = 0.01
		}
		a.Probabilities["file0"] = math.Round(100*(sum-0.01*float64(n-1))) / 100
		return a, options
	}
	for _, tc := range []struct {
		n     int
		sum   float64
		valid bool
	}{{40, 0.85, true}, {40, 1.15, true}, {40, 0.75, false}, {4, 0.99, true}, {4, 0.9, false}} {
		a, options := build(tc.n, tc.sum)
		if err := validChoice(a, options); (err == nil) != tc.valid {
			t.Errorf("%d options summing to %.2f: err=%v, want valid=%v", tc.n, tc.sum, err, tc.valid)
		}
	}
	// Options at zero cannot have been rounded up, so they excuse no excess.
	a, options := build(100, 1)
	for _, o := range options {
		a.Probabilities[o] = 0
	}
	a.Probabilities["file0"], a.Probabilities["file1"] = 0.75, 0.75
	if validChoice(a, options) == nil {
		t.Error("two options at 0.75 were accepted")
	}
}
