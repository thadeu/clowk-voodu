// stats.go uses the official Docker Go SDK (github.com/moby/moby/client)
// to collect per-container runtime utilisation.
//
// Each container is read ONCE per call (`one-shot`). Asking docker for
// the CPU% costs about 2s a container, because the daemon waits between
// two samples: with 20 containers that is 40s, longer than the tick that
// needs the answer. One read costs about 10ms. The CPU% comes from the
// counters of the read before, which the client keeps, so it is the
// average since then (about 15s, the tick of the sampler).
//
// We deliberately do NOT talk to /sys/fs/cgroup directly because the
// path differs between cgroup v1 and v2 and across distros — the daemon
// already handles that diversity, so we let it.

package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// ContainerStats is the typed view of one container's runtime
// utilisation, normalised to numeric fields the caller can render or
// alert on.
//
// "Limit" fields reflect the docker daemon's view (cgroup memory
// limit, --cpus quota). When no limit was set at `docker run`, docker
// reports the host's total memory as the limit — semantically "no
// effective cap." Callers comparing usage to a *configured* manifest
// limit should pull that from the resource spec separately; this
// struct stays purely runtime-shaped.
type ContainerStats struct {
	// Name is the docker container name (without leading slash).
	// Same identifier used by ListContainers and InspectLabels — the
	// caller joins on this to recover voodu's structured identity.
	Name string `json:"name"`

	// ID is the short container id (12-char prefix).
	ID string `json:"id,omitempty"`

	// CPUPercent is the percentage of available CPU resources the
	// container is using, relative to the host's CPU count (matches
	// `docker stats` default semantics). 100% means one full core; on
	// a 4-core host the theoretical max is 400%.
	CPUPercent float64 `json:"cpu_percent"`

	// CPUPending is true on the first read of a container: there is no
	// read before it to compare with, so CPUPercent is not known yet. It
	// is not the same as an idle container, which has a real 0.
	CPUPending bool `json:"cpu_pending,omitempty"`

	// MemUsageBytes is the resident set size docker reports for the
	// container's cgroup. Excludes page cache; this is the "memory in
	// use" number that triggers OOM kills.
	MemUsageBytes uint64 `json:"mem_usage_bytes"`

	// MemLimitBytes is the cgroup memory limit. When no limit was
	// declared, docker reports the host's total memory here. Callers
	// comparing usage to a manifest cap should not trust this field
	// at face value.
	MemLimitBytes uint64 `json:"mem_limit_bytes"`

	// MemPercent is MemUsageBytes / MemLimitBytes × 100. Convenience
	// — keeps callers free of unit math.
	MemPercent float64 `json:"mem_percent"`

	// NetRxBytes / NetTxBytes are CUMULATIVE network counters since
	// container start, summed across all interfaces. Same value
	// `docker stats` shows in its NET I/O column.
	NetRxBytes uint64 `json:"net_rx_bytes,omitempty"`
	NetTxBytes uint64 `json:"net_tx_bytes,omitempty"`

	// BlockReadBytes / BlockWriteBytes are CUMULATIVE block-device
	// I/O counters since container start — `docker stats` "BLOCK I/O"
	// column. Sourced from cgroup blkio stats (cgroup v1) or the
	// `io_service_bytes_recursive` slice (cgroup v2).
	BlockReadBytes  uint64 `json:"block_read_bytes,omitempty"`
	BlockWriteBytes uint64 `json:"block_write_bytes,omitempty"`

	// PIDs is the current number of processes in the container's
	// cgroup. Useful for spotting fork-bomb regressions or process-
	// pool misconfiguration. Sourced from cgroup pids.current.
	PIDs uint64 `json:"pids,omitempty"`
}

// StatsClient is the seam controller-side collectors dispatch through.
// Production wires DockerStatsClient (uses the SDK); tests substitute
// a fake to assert join behaviour without docker on the box.
type StatsClient interface {
	ContainerStats(names []string) ([]ContainerStats, error)
}

// DockerStatsClient is the production StatsClient. Keep ONE for the
// process: it remembers the counters of the last read of each container,
// and a new one knows no CPU% until its second read. The zero value is
// ready to use, and it is safe for concurrent callers.
type DockerStatsClient struct {
	mu   sync.Mutex
	last map[string]cpuReading

	// read and now are seams for the tests. Nil means the docker SDK and
	// the clock.
	read func(ctx context.Context, name string) (container.StatsResponse, error)
	now  func() time.Time
}

// cpuReading is what the next read of a container compares with.
type cpuReading struct {
	stats   container.CPUStats
	at      time.Time
	percent float64
	known   bool
}

const (
	// StatsTimeout caps one batch. It has to stay under the tick of the
	// sampler (15s), or a slow daemon makes the ticks pile up.
	StatsTimeout = 10 * time.Second

	// containerTimeout caps one container, so one that hangs loses only
	// its own row.
	containerTimeout = 2 * time.Second

	// minCPUWindow is the shortest time that gives a CPU% worth showing.
	// A read that comes sooner repeats the last value.
	minCPUWindow = time.Second

	// forgetAfter drops the counters of a container that went away.
	forgetAfter = 5 * time.Minute
)

// dockerClient is the package-level singleton SDK client. Lazy-init on
// first use; subsequent calls reuse the connection. Safe to share
// across goroutines (the underlying HTTP client is concurrency-safe).
var (
	dockerClient     *client.Client
	dockerClientErr  error
	dockerClientOnce sync.Once
)

func getDockerClient() (*client.Client, error) {
	dockerClientOnce.Do(func() {
		// `FromEnv` honours DOCKER_HOST + DOCKER_API_VERSION etc.
		// `WithAPIVersionNegotiation` lets the SDK auto-pick the
		// highest version both sides support — avoids the
		// "client version newer than daemon" error on older hosts.
		// API-version negotiation is now the default per moby v28 SDK,
		// so we don't need WithAPIVersionNegotiation explicitly. FromEnv
		// still honours DOCKER_HOST + DOCKER_TLS_VERIFY etc.
		dockerClient, dockerClientErr = client.New(client.FromEnv)
	})

	return dockerClient, dockerClientErr
}

// ContainerStats reads each named container once and returns the typed
// results, in the order of the names.
//
//   - a container that is gone is left out: it vanished between the list
//     and the read
//   - one that fails or hangs is left out too, and the others still come
//   - when none could be read the error comes back, so that the caller
//     does not take "docker does not answer" for "nothing runs"
//
// Empty names slice returns empty slice (no "all running" shortcut here;
// if needed, caller passes the names from ListContainers).
func (c *DockerStatsClient) ContainerStats(names []string) ([]ContainerStats, error) {
	if len(names) == 0 {
		return nil, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), StatsTimeout)
	defer cancel()

	out := make([]ContainerStats, 0, len(names))

	var failure error

	for _, name := range names {
		if ctx.Err() != nil {
			failure = ctx.Err()
			break
		}

		raw, err := c.readOne(ctx, name)

		if cerrdefs.IsNotFound(err) {
			continue
		}

		if err != nil {
			failure = err
			continue
		}

		stats := convertStats(raw, name)
		stats.CPUPercent, stats.CPUPending = c.cpuSince(raw, name)

		out = append(out, stats)
	}

	c.forget()

	if len(out) == 0 && failure != nil {
		return nil, failure
	}

	return out, nil
}

func (c *DockerStatsClient) readOne(ctx context.Context, name string) (container.StatsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, containerTimeout)
	defer cancel()

	if c.read != nil {
		return c.read(ctx, name)
	}

	return readDocker(ctx, name)
}

// readDocker fetches the counters of one container via the SDK, without
// the second sample that makes the daemon wait.
func readDocker(ctx context.Context, name string) (container.StatsResponse, error) {
	var raw container.StatsResponse

	cli, err := getDockerClient()

	if err != nil {
		return raw, fmt.Errorf("docker client init: %w", err)
	}

	result, err := cli.ContainerStats(ctx, name, client.ContainerStatsOptions{
		Stream:                false,
		IncludePreviousSample: false,
	})

	if err != nil {
		return raw, fmt.Errorf("container stats %s: %w", name, err)
	}

	defer result.Body.Close()

	if err := json.NewDecoder(result.Body).Decode(&raw); err != nil {
		return raw, fmt.Errorf("decode stats %s: %w", name, err)
	}

	return raw, nil
}

// cpuSince gives the CPU% since the read before, and true when it is not
// known yet. The key is the container id: a statefulset gives the same
// name to a new container, with counters that start again.
func (c *DockerStatsClient) cpuSince(raw container.StatsResponse, name string) (float64, bool) {
	key := raw.ID

	if key == "" {
		key = name
	}

	now := c.clock()

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.last == nil {
		c.last = make(map[string]cpuReading)
	}

	prev, seen := c.last[key]

	if seen && now.Sub(prev.at) < minCPUWindow {
		return prev.percent, !prev.known
	}

	next := cpuReading{stats: raw.CPUStats, at: now}

	// A counter that went back is a restart of the same container.
	restarted := raw.CPUStats.CPUUsage.TotalUsage < prev.stats.CPUUsage.TotalUsage

	if seen && !restarted && raw.CPUStats.SystemUsage > prev.stats.SystemUsage {
		next.percent = calcCPUPercent(raw.CPUStats, prev.stats)
		next.known = true
	}

	c.last[key] = next

	return next.percent, !next.known
}

func (c *DockerStatsClient) forget() {
	now := c.clock()

	c.mu.Lock()
	defer c.mu.Unlock()

	for key, reading := range c.last {
		if now.Sub(reading.at) > forgetAfter {
			delete(c.last, key)
		}
	}
}

func (c *DockerStatsClient) clock() time.Time {
	if c.now != nil {
		return c.now()
	}

	return time.Now()
}

// convertStats turns the SDK's StatsResponse into our internal
// ContainerStats shape, all but the CPU%, which needs the read before
// (see cpuSince).
func convertStats(raw container.StatsResponse, fallbackName string) ContainerStats {
	name := raw.Name
	if name == "" {
		name = fallbackName
	}

	// Docker prefixes names with "/" (e.g. "/fsw-controller.8879");
	// strip it so the value lines up with what `docker ps` shows in
	// the NAMES column (and what voodu uses everywhere else as the
	// natural key).
	name = strings.TrimPrefix(name, "/")

	id := raw.ID
	if len(id) > 12 {
		id = id[:12]
	}

	memUsage := raw.MemoryStats.Usage
	// Subtract page cache so the number matches `docker stats` (which
	// surfaces RSS, not Usage). Cache lives in MemoryStats.Stats — key
	// is "cache" on cgroup v1, "file" on cgroup v2.
	if cache, ok := raw.MemoryStats.Stats["cache"]; ok {
		memUsage = subSat(memUsage, cache)
	} else if file, ok := raw.MemoryStats.Stats["file"]; ok {
		memUsage = subSat(memUsage, file)
	}

	memLimit := raw.MemoryStats.Limit

	var memPercent float64
	if memLimit > 0 {
		memPercent = float64(memUsage) / float64(memLimit) * 100
	}

	var rx, tx uint64
	for _, n := range raw.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}

	var blkRead, blkWrite uint64
	for _, e := range raw.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(e.Op) {
		case "read":
			blkRead += e.Value
		case "write":
			blkWrite += e.Value
		}
	}

	return ContainerStats{
		Name:            name,
		ID:              id,
		MemUsageBytes:   memUsage,
		MemLimitBytes:   memLimit,
		MemPercent:      memPercent,
		NetRxBytes:      rx,
		NetTxBytes:      tx,
		BlockReadBytes:  blkRead,
		BlockWriteBytes: blkWrite,
		PIDs:            raw.PidsStats.Current,
	}
}

// calcCPUPercent — same formula `docker stats` uses internally
// (see daemon/stats/collector_unix.go: calculateCPUPercentUnix).
//
//	cpuDelta    = current.TotalUsage - pre.TotalUsage
//	systemDelta = current.SystemUsage - pre.SystemUsage
//	percent     = (cpuDelta / systemDelta) × onlineCPUs × 100
//
// Returns 0 when systemDelta is 0 (cold-start, or pre sample missing).
// OnlineCPUs falls back to len(PercpuUsage) for older daemons that
// don't populate the field directly.
func calcCPUPercent(cur, pre container.CPUStats) float64 {
	cpuDelta := float64(cur.CPUUsage.TotalUsage) - float64(pre.CPUUsage.TotalUsage)
	systemDelta := float64(cur.SystemUsage) - float64(pre.SystemUsage)
	if systemDelta <= 0 || cpuDelta < 0 {
		return 0
	}

	onlineCPUs := float64(cur.OnlineCPUs)
	if onlineCPUs == 0 {
		onlineCPUs = float64(len(cur.CPUUsage.PercpuUsage))
	}

	if onlineCPUs == 0 {
		onlineCPUs = 1
	}

	return (cpuDelta / systemDelta) * onlineCPUs * 100
}

// subSat — saturating subtraction (no underflow). Page cache CAN
// exceed Usage in rare daemon races; clamp to 0 instead of wrapping.
func subSat(a, b uint64) uint64 {
	if b >= a {
		return 0
	}

	return a - b
}
