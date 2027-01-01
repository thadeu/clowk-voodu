package metrics

import (
	"fmt"
	"testing"
	"time"
)

// dayFile writes 15 hours of samples of 20 pods, one every 15 s each,
// about the file of one busy day on a node.
func dayFile(b *testing.B) (string, time.Time) {
	b.Helper()

	dir := b.TempDir()

	w, err := NewWriter(dir, nil)
	if err != nil {
		b.Fatal(err)
	}

	start := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	end := start.Add(15 * time.Hour)

	for ts := start; ts.Before(end); ts = ts.Add(15 * time.Second) {
		for p := range 20 {
			name := fmt.Sprintf("pod-%02d", p)
			sample := PodSample{Ts: ts, Container: "voodu-ndb-" + name + ".0", Kind: "statefulset", Scope: "ndb", Name: name, CPUPercent: percent(1.5), MemUsageBytes: 1 << 20, MemLimitBytes: 1 << 28}

			if err := w.WritePod(sample); err != nil {
				b.Fatal(err)
			}
		}
	}

	_ = w.Close()

	return dir, end
}

// BenchmarkQueryShortRangeOfOnePod is the memory alarm of Ndb Cloud: the
// last 5 minutes of one pod, in the file of today.
func BenchmarkQueryShortRangeOfOnePod(b *testing.B) {
	dir, now := dayFile(b)

	b.ResetTimer()

	for range b.N {
		res, err := Query(QueryOpts{Dir: dir, Source: SourcePod, Metric: "mem_usage_bytes", Scope: "ndb", Name: "pod-07", Start: now.Add(-5 * time.Minute), End: now, Interval: 15 * time.Second})

		if err != nil || res.Latest == nil {
			b.Fatalf("query: %v, latest %v", err, res.Latest)
		}
	}
}

// BenchmarkQueryDayOfOnePod is the Monitoring tab: 24 hours of one pod.
func BenchmarkQueryDayOfOnePod(b *testing.B) {
	dir, now := dayFile(b)

	b.ResetTimer()

	for range b.N {
		res, err := Query(QueryOpts{Dir: dir, Source: SourcePod, Metric: "mem_usage_bytes", Scope: "ndb", Name: "pod-07", Start: now.Add(-24 * time.Hour), End: now, Interval: 5 * time.Minute})

		if err != nil || res.Latest == nil {
			b.Fatalf("query: %v, latest %v", err, res.Latest)
		}
	}
}
