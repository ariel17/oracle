//go:build live

package eval

import (
	"bufio"
	"context"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/adapters/anthropic"
	"github.com/ariel17/oracle/backend/internal/core"
)

// TestIntentAccuracy runs the labeled set (#25) through the real detector:
// accuracy must be at least 95% and median latency under 200 ms.
func TestIntentAccuracy(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("ANTHROPIC_API_KEY not set")
	}
	llm, err := anthropic.New(anthropic.Config{APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	d := core.NewIntentDetector(llm, nil, "")

	f, err := os.Open("../core/testdata/intents.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var total, correct int
	var lat []time.Duration
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		wantKind, wantTarget := core.IntentKind(cols[1]), ""
		if len(cols) > 2 {
			wantTarget = cols[2]
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		start := time.Now()
		got := d.Detect(ctx, cols[0])
		lat = append(lat, time.Since(start))
		cancel()

		total++
		ok := got.Intent.Kind == wantKind
		if ok && wantKind == core.IntentNavigate {
			ok = strings.Contains(strings.ToLower(got.Intent.Target), strings.ToLower(wantTarget))
		}
		if ok {
			correct++
		} else {
			t.Logf("miss: %q → %s %q (labeled %s %q) err=%v", cols[0], got.Intent.Kind, got.Intent.Target, wantKind, wantTarget, got.Err)
		}
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	acc := float64(correct) / float64(total)
	p50, p95 := lat[len(lat)/2], lat[len(lat)*95/100]
	t.Logf("accuracy %.1f%% (%d/%d), latency p50 %v, p95 %v", acc*100, correct, total, p50, p95)
	if acc < 0.95 {
		t.Errorf("accuracy %.1f%% below 95%%", acc*100)
	}
	if p50 > 200*time.Millisecond {
		t.Errorf("p50 latency %v above 200 ms", p50)
	}
}
