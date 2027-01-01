// Tests for the docker stats SDK conversion layer. We don't talk to a
// real docker daemon in unit tests (that's an integration concern) —
// each case feeds a typed container.StatsResponse fixture into
// convertStats and asserts the resulting ContainerStats fields.
//
// The earlier CLI-text parsing tests (parseStatsLine, parseDualBytes,
// etc.) were retired alongside the CLI shim: the SDK path operates on
// typed structs end-to-end, so there's no string parsing left to pin.

package docker

import (
	"context"
	"errors"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
)

// TestConvertStats_HappyPath pins the canonical Linux-cgroup-v2 sample
// shape — every field the rest of the codebase reads should land in
// the expected ContainerStats slot.
func TestConvertStats_HappyPath(t *testing.T) {
	raw := container.StatsResponse{
		ID:   "abc123def456ghi789", // long ID — should be truncated to 12
		Name: "/fsw-rabbitmq.0",    // leading slash — should be stripped
		Read: time.Now(),

		MemoryStats: container.MemoryStats{
			Usage: 200 * 1024 * 1024,  // 200 MiB
			Limit: 1024 * 1024 * 1024, // 1 GiB
			Stats: map[string]uint64{
				"cache": 50 * 1024 * 1024, // 50 MiB page cache to subtract
			},
		},

		Networks: map[string]container.NetworkStats{
			"eth0": {RxBytes: 1_000_000, TxBytes: 500_000},
			"eth1": {RxBytes: 200_000, TxBytes: 100_000},
		},

		BlkioStats: container.BlkioStats{
			IoServiceBytesRecursive: []container.BlkioStatEntry{
				{Op: "Read", Value: 8_000_000},
				{Op: "Write", Value: 4_000_000},
				{Op: "Read", Value: 1_000_000}, // second read entry — summed
			},
		},

		PidsStats: container.PidsStats{Current: 19},
	}

	got := convertStats(raw, "fallback-name")

	if got.Name != "fsw-rabbitmq.0" {
		t.Errorf("Name = %q, want fsw-rabbitmq.0 (leading slash stripped)", got.Name)
	}

	if got.ID != "abc123def456" {
		t.Errorf("ID = %q, want abc123def456 (truncated to 12 chars)", got.ID)
	}

	// MemUsage: 200 MiB raw - 50 MiB cache = 150 MiB
	wantMem := uint64(150 * 1024 * 1024)
	if got.MemUsageBytes != wantMem {
		t.Errorf("MemUsageBytes = %d, want %d (raw minus page cache)", got.MemUsageBytes, wantMem)
	}

	if got.MemLimitBytes != 1024*1024*1024 {
		t.Errorf("MemLimitBytes = %d, want 1GiB", got.MemLimitBytes)
	}

	// 150 MiB / 1 GiB = ~14.6%
	if got.MemPercent < 14.0 || got.MemPercent > 15.0 {
		t.Errorf("MemPercent = %v, want ~14.65", got.MemPercent)
	}

	if got.NetRxBytes != 1_200_000 {
		t.Errorf("NetRxBytes = %d, want 1200000 (summed across ifaces)", got.NetRxBytes)
	}

	if got.NetTxBytes != 600_000 {
		t.Errorf("NetTxBytes = %d, want 600000 (summed)", got.NetTxBytes)
	}

	if got.BlockReadBytes != 9_000_000 {
		t.Errorf("BlockReadBytes = %d, want 9000000 (summed Reads)", got.BlockReadBytes)
	}

	if got.BlockWriteBytes != 4_000_000 {
		t.Errorf("BlockWriteBytes = %d, want 4000000", got.BlockWriteBytes)
	}

	if got.PIDs != 19 {
		t.Errorf("PIDs = %d, want 19", got.PIDs)
	}
}

// TestConvertStats_NameFallback covers the case where the daemon's
// response omits the Name field — sampleOne always passes the caller-
// supplied name as fallback so the result never ends up unnamed.
func TestConvertStats_NameFallback(t *testing.T) {
	raw := container.StatsResponse{} // empty — no Name, no nothing
	got := convertStats(raw, "caller-name")

	if got.Name != "caller-name" {
		t.Errorf("Name = %q, want caller-name (fallback when Name empty)", got.Name)
	}
}

// TestConvertStats_Cgroupv2PageCache — cgroup v2 uses "file" instead
// of "cache" in MemoryStats.Stats. convertStats should subtract either.
func TestConvertStats_Cgroupv2PageCache(t *testing.T) {
	raw := container.StatsResponse{
		MemoryStats: container.MemoryStats{
			Usage: 300 * 1024 * 1024, // 300 MiB
			Limit: 1024 * 1024 * 1024,
			Stats: map[string]uint64{
				"file": 100 * 1024 * 1024, // cgroup v2 page cache key
			},
		},
	}
	got := convertStats(raw, "test")

	want := uint64(200 * 1024 * 1024)
	if got.MemUsageBytes != want {
		t.Errorf("MemUsageBytes = %d, want %d (cgroup v2 'file' as cache)", got.MemUsageBytes, want)
	}
}

// TestSubSat — saturating subtraction never underflows. Page cache
// can in theory exceed Usage in daemon races; we want 0, not 18EiB.
func TestSubSat(t *testing.T) {
	if got := subSat(100, 50); got != 50 {
		t.Errorf("subSat(100, 50) = %d, want 50", got)
	}

	if got := subSat(50, 100); got != 0 {
		t.Errorf("subSat(50, 100) = %d, want 0 (saturating, no underflow)", got)
	}

	if got := subSat(0, 100); got != 0 {
		t.Errorf("subSat(0, 100) = %d, want 0", got)
	}
}

// fakeDaemon answers with the counters that the test sets, and moves the
// clock by hand.
type fakeDaemon struct {
	at       time.Time
	counters map[string]container.StatsResponse
	errs     map[string]error
}

func (d *fakeDaemon) client() *DockerStatsClient {
	return &DockerStatsClient{
		now: func() time.Time { return d.at },
		read: func(_ context.Context, name string) (container.StatsResponse, error) {
			return d.counters[name], d.errs[name]
		},
	}
}

func counters(id string, cpu, system uint64) container.StatsResponse {
	return container.StatsResponse{
		ID: id,
		CPUStats: container.CPUStats{
			CPUUsage:    container.CPUUsage{TotalUsage: cpu},
			SystemUsage: system,
			OnlineCPUs:  4,
		},
	}
}

func readOnly(t *testing.T, c *DockerStatsClient, name string) ContainerStats {
	t.Helper()

	got, err := c.ContainerStats([]string{name})

	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}

	return got[0]
}

func TestContainerStats_CPUComesFromTheReadBefore(t *testing.T) {
	daemon := &fakeDaemon{at: time.Now(), counters: map[string]container.StatsResponse{"web": counters("a", 1_000, 10_000)}}
	c := daemon.client()

	if first := readOnly(t, c, "web"); !first.CPUPending || first.CPUPercent != 0 {
		t.Errorf("the first read knows a CPU: %+v", first)
	}

	// (100 / 1000) x 4 CPUs = 40%
	daemon.at = daemon.at.Add(15 * time.Second)
	daemon.counters["web"] = counters("a", 1_100, 11_000)

	if second := readOnly(t, c, "web"); second.CPUPending || second.CPUPercent != 40 {
		t.Errorf("want 40%%, got %+v", second)
	}

	// Too soon to measure: the last value again, and the base stays.
	daemon.at = daemon.at.Add(100 * time.Millisecond)
	daemon.counters["web"] = counters("a", 1_190, 11_100)

	if soon := readOnly(t, c, "web"); soon.CPUPending || soon.CPUPercent != 40 {
		t.Errorf("want the last value, got %+v", soon)
	}

	daemon.at = daemon.at.Add(15 * time.Second)
	daemon.counters["web"] = counters("a", 1_100, 12_000)

	if idle := readOnly(t, c, "web"); idle.CPUPending || idle.CPUPercent != 0 {
		t.Errorf("an idle container has a real 0, got %+v", idle)
	}
}

func TestContainerStats_StartsAgainWithTheCounters(t *testing.T) {
	cases := map[string]container.StatsResponse{
		"the same container restarted":     counters("a", 50, 11_000),
		"a new container of the same name": counters("b", 9_000, 11_000),
	}

	for name, next := range cases {
		t.Run(name, func(t *testing.T) {
			daemon := &fakeDaemon{at: time.Now(), counters: map[string]container.StatsResponse{"pg.0": counters("a", 1_000, 10_000)}}
			c := daemon.client()

			readOnly(t, c, "pg.0")

			daemon.at = daemon.at.Add(15 * time.Second)
			daemon.counters["pg.0"] = next

			if got := readOnly(t, c, "pg.0"); !got.CPUPending {
				t.Errorf("want no CPU yet, got %+v", got)
			}
		})
	}
}

func TestContainerStats_OneBadContainerLosesOnlyItsRow(t *testing.T) {
	daemon := &fakeDaemon{
		counters: map[string]container.StatsResponse{"a": counters("a", 1, 1), "d": counters("d", 1, 1)},
		errs:     map[string]error{"b": errors.New("it hangs"), "c": cerrdefs.ErrNotFound},
	}

	got, err := daemon.client().ContainerStats([]string{"a", "b", "c", "d"})

	if err != nil || len(got) != 2 || got[0].Name != "a" || got[1].Name != "d" {
		t.Errorf("want a and d, got %+v, %v", got, err)
	}
}

func TestContainerStats_SaysWhenDockerDoesNotAnswer(t *testing.T) {
	daemon := &fakeDaemon{errs: map[string]error{"a": errors.New("no daemon"), "gone": cerrdefs.ErrNotFound}}
	c := daemon.client()

	if _, err := c.ContainerStats([]string{"a"}); err == nil {
		t.Error("want an error when nothing could be read")
	}

	if got, err := c.ContainerStats([]string{"gone"}); err != nil || len(got) != 0 {
		t.Errorf("a container that is gone is no error: %+v, %v", got, err)
	}
}

// A hung container has to give up by itself, and leave time for the rest.
func TestContainerStats_GivesEachContainerALimit(t *testing.T) {
	c := &DockerStatsClient{read: func(ctx context.Context, _ string) (container.StatsResponse, error) {
		limit, ok := ctx.Deadline()

		if !ok || time.Until(limit) > containerTimeout {
			t.Errorf("no limit for the container: %v", limit)
		}

		return counters("a", 1, 1), nil
	}}

	readOnly(t, c, "a")
}

func TestContainerStats_ForgetsContainersThatWentAway(t *testing.T) {
	daemon := &fakeDaemon{at: time.Now(), counters: map[string]container.StatsResponse{"old": counters("old", 1, 1), "new": counters("new", 1, 1)}}
	c := daemon.client()

	readOnly(t, c, "old")
	daemon.at = daemon.at.Add(forgetAfter + time.Second)
	readOnly(t, c, "new")

	if _, kept := c.last["old"]; kept || len(c.last) != 1 {
		t.Errorf("want only new, got %v", c.last)
	}
}
