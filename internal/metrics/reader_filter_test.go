package metrics

import (
	"encoding/json"
	"testing"
	"time"
)

func TestLineFilter_SkipsWithoutDecoding(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	opts := QueryOpts{Source: SourcePod, Scope: "ndb", Name: "a&b", Start: now.Add(-5 * time.Minute), End: now}
	filter := newLineFilter(opts)

	line := func(s PodSample) []byte {
		s.Source = SourcePod
		s.Scope = "ndb"
		s.Kind = "statefulset"

		b, err := json.Marshal(s)

		if err != nil {
			t.Fatal(err)
		}

		return b
	}

	cases := []struct {
		name string
		line []byte
		skip bool
	}{
		{"in the window, the wanted pod", line(PodSample{Ts: now.Add(-time.Minute), Name: "a&b"}), false},
		{"before the window", line(PodSample{Ts: now.Add(-time.Hour), Name: "a&b"}), true},
		{"at the end of the window", line(PodSample{Ts: now, Name: "a&b"}), true},
		{"another pod", line(PodSample{Ts: now.Add(-time.Minute), Name: "web"}), true},
		{"a system row", []byte(`{"ts":"2026-12-04T11:59:00Z","source":"system","cpu_percent":1}`), true},
		{"keys in another order: the decode decides", []byte(`{"source":"pod","scope":"ndb","name":"a\u0026b","ts":"2026-12-04T11:00:00Z"}`), false},
		{"a broken ts: the decode decides", []byte(`{"ts":"yesterday","source":"pod","scope":"ndb","name":"a\u0026b"}`), false},
	}

	for _, tc := range cases {
		if got := filter.skip(tc.line); got != tc.skip {
			t.Errorf("%s: skip = %v, want %v (%s)", tc.name, got, tc.skip, tc.line)
		}
	}
}
