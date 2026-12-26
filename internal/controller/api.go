package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.voodu.clowk.in/internal/activity"
	"go.voodu.clowk.in/internal/containers"
	"go.voodu.clowk.in/internal/github"
	"go.voodu.clowk.in/internal/paths"
	"go.voodu.clowk.in/internal/plugins"
	"go.voodu.clowk.in/internal/secrets"
	"go.voodu.clowk.in/internal/systemstats"
	"go.voodu.clowk.in/pkg/plugin"
)

// errScopeNotFound is returned by resolveScope when no manifest matches
// (kind, name) in any scope. applyDelete maps it to 404; ambiguous
// matches get a different error and map to 400.
var errScopeNotFound = errors.New("not found in any scope")

// API is the HTTP surface of the controller. Handlers are thin: decode,
// call into Store or a subsystem, encode. Business logic lives in the
// packages the handlers delegate to.
type API struct {
	Store Store

	// Wire manages wg0's peers for `vd wire`. nil on a host without wg0,
	// where the routes answer 503.
	Wire *Wire
	// Version is reported by /health.
	Version string

	// PluginsRoot is the filesystem directory where plugins live. When
	// empty, /exec and /plugins endpoints return "no plugin system"
	// errors — used by unit tests that don't care about plugins.
	PluginsRoot string

	// In-flight plugin installs. Built lazily so every existing
	// construction of API — every test in this package — keeps working
	// without a constructor. Safe as a field because API is only ever
	// used through a pointer (&API{} at the call sites, pointer receivers
	// on every method); a value copy would copy the Once with it.
	pluginJobsOnce sync.Once
	pluginJobsReg  *pluginJobs

	// NodeName and EtcdClient are passed to plugins via environment so
	// plugin authors can reach back into the cluster if they need to.
	NodeName   string
	EtcdClient string

	// ControllerURL is the HTTP base URL plugins use to call back
	// into the controller (GET /describe, GET /config, etc.) when
	// they need platform state. Set by the server wiring from the
	// configured HTTPAddr — typically http://127.0.0.1:8686 since
	// plugins run on the same host as the controller. Empty when
	// not configured (tests, or when plugins don't need callback).
	ControllerURL string

	// Invoker is the shared plugin-execution seam — the reconciler uses
	// the same interface for its handlers, so /exec and reconcile-time
	// calls go through one code path (env injection, plugin resolution,
	// envelope parsing). Nil means /exec falls back to loading plugins
	// directly from PluginsRoot; production wires DirInvoker.
	Invoker PluginInvoker

	// Pods is the source of /pods listings. Nil means the endpoint
	// falls back to a default DockerPodsLister; tests inject a fake
	// to avoid shelling out to docker.
	Pods PodsLister

	// Jobs powers /jobs/run — the imperative entry point for executing
	// a declared job. Nil means the endpoint returns 503 ("job runner
	// not configured"); production wires JobHandler. Kept as an
	// interface so tests can stub the runner without spinning up
	// docker.
	Jobs JobRunner

	// CronJobs powers /cronjobs/run — the imperative "trigger this
	// cronjob NOW, don't wait for the schedule" entry point. Nil
	// means the endpoint returns 503; production wires CronJobHandler.
	// Same shape as JobRunner so tests can re-use a single fake.
	CronJobs CronJobRunner

	// Execer powers /pods/{name}/exec — the kubectl-exec-style "run a
	// command inside a running container" path. Nil → 503. Production
	// wires DockerContainerManager (which satisfies the interface via
	// its Exec method); tests substitute a fake to avoid spinning up
	// a real docker daemon.
	Execer Execer

	// ParseManifests turns a manifest file into manifests, for the deploy
	// executor. Supplied by main.go rather than constructed here, because
	// internal/manifest imports this package and the dependency cannot run
	// both ways. Nil leaves the deploy run endpoint answering 503.
	ParseManifests ManifestParser

	// BuildFromSource builds a workload from a repository's source, for
	// build-mode deploys. Supplied by main.go for the same reason
	// ParseManifests is. Nil leaves the executor refusing build mode with
	// that reason rather than applying a workload whose image was never
	// built.
	BuildFromSource SourceBuilder

	// BuildRoot is where a deploy extracts a repository before building it.
	//
	// Empty falls back to the system temp dir, which is what this used to do
	// unconditionally — and what breaks on a controller running under a
	// hardened unit, where /tmp is read-only. Production points it at a
	// directory the controller already owns.
	BuildRoot string

	// GitHub is the read-only client the deploy plane reads repositories
	// through. A field so tests can point it at a local server — never so a
	// token can be stashed on it; every call carries its own.
	GitHub *github.Client

	// Deployments powers `POST /restart?kind=deployment&...` — the
	// imperative rolling-restart entry point. Nil → 503. Production
	// wires *DeploymentHandler (its Restart method matches the
	// signature). Tests substitute a fake to avoid spinning up
	// reconciler machinery.
	Deployments DeploymentRestarter

	// Statefulsets powers `POST /restart?kind=statefulset&...` and
	// `POST /rollback?kind=statefulset&...`. Nil → 503 for those
	// kinds. Production wires *StatefulsetHandler.
	Statefulsets StatefulsetRestarter

	// Logs powers /logs streaming. Nil means the endpoint returns 503
	// ("log streaming not configured"); production wires the
	// ContainerManager (which satisfies LogStreamer through its Logs
	// method). Kept as a single-method interface so tests don't need
	// to implement the whole ContainerManager just to assert the
	// streamer is wired correctly.
	Logs LogStreamer

	// PodLifecycle powers `POST /pods/{name}/stop` and
	// `POST /pods/{name}/start` — the imperative pod-lifecycle entry
	// points used by `vd stop` / `vd start`. Nil → 503. Production
	// wires DockerContainerManager (which already has Stop/Start +
	// InspectLabels methods).
	PodLifecycle PodLifecycler

	// Stats powers `GET /stats` — the live CPU/memory join used by
	// `vd stats`. Nil → 503. Production wires a StatsCollector
	// bound to Pods + docker.DockerStatsClient + Store. Single
	// shape across CLI + future SDK.
	Stats *StatsCollector

	// ImagePruner powers `POST /images/prune`, on both planes. Nil → 503.
	ImagePruner *ImagePruner

	// System powers `GET /system` — the host-level CPU/memory/disk/
	// network/uptime snapshot used by the WebUI's overview header
	// (and a future `vd system` CLI). Nil → 503. Production wires
	// systemstats.GopsutilCollector, which carries rate state
	// (lastSampled, lastCounters) so disk-I/O and net throughput
	// rates are computed across consecutive calls without forcing
	// callers to maintain that bookkeeping.
	System systemstats.Collector

	// MetricsDir is where the sampler appends NDJSON time-series.
	// handleMetrics reads from here for chart queries. Empty string
	// → 503 (controller not wired with metrics support). Production
	// wires `paths.MetricsDir()`; same dir the Sampler writes to.
	MetricsDir string

	// ActivityDir is where the operator-action trail is appended.
	// The activity read handlers query from here. Empty string →
	// 503. Production wires `paths.ActivityDir()`; same dir Activity
	// writes to — two sides of one store, exactly like MetricsDir.
	ActivityDir string

	// Activity records what was DONE to this box (apply, restart,
	// delete, rollback, config), so the timeline can answer "what
	// happened here, and who did it" — a question no other subsystem
	// can answer today.
	//
	// Nil is a supported state, not a bug: every call site goes
	// through recordActivity, which no-ops on nil. Test setups and a
	// box whose disk refused the writer keep operating without a
	// trail. Recording history must never be the reason an action
	// fails.
	Activity *activity.Writer

	// Readiness powers `GET /pods/{name}/ready` — the per-replica
	// readiness gate caddy (or any ingress) reads to decide
	// whether to route to a given upstream. Nil → 503 / 404. The
	// in-memory ProbeRegistry implements this in production; the
	// fast path (no etcd hop) is important because caddy active
	// health checks fire at high frequency.
	Readiness ReadinessLookup

	// PluginBlocks resolves plugin-block kinds (`postgres { … }`,
	// `redis { … }`) to the on-disk plugin that expands them into
	// core kinds. Nil → no plugin support; non-core kinds 400 with
	// a "no plugin registered" error. Production wires
	// *DirPluginRegistry pointed at PluginsRoot.
	PluginBlocks PluginBlockRegistry

	// PluginInstaller is the JIT-install seam: when a manifest
	// references a plugin block kind that has no matching plugin
	// under PluginsRoot, the apply path attempts to install it
	// from the convention repo `thadeu/voodu-<kind>` (or an
	// override via VOODU_PLUGIN_REPO_<KIND> env / block
	// `_repo` attribute) before failing the apply. Nil disables
	// JIT install — operators must pre-install plugins in that
	// case via `vd plugins:install <name>`.
	PluginInstaller *plugins.Installer

	// Traffic is the collection of requests and the firewall. Nil answers
	// 503.
	Traffic *Traffic

	// OnPluginInstalled runs after a plugin installs cleanly. The server
	// wires it to a full resync: resources that failed while the plugin
	// was broken (ingress apply exiting 127 with no binary) are not
	// retried on their own, and kept their error on the status until a
	// controller restart.
	OnPluginInstalled func(name string)

	// PluginRoutes resolves a PAT-plane URL prefix to a plugin's
	// declared reverse-proxy route (HP0). Nil disables the plugin
	// route plane entirely — the PAT mux serves only its core
	// routes. Production wires dirPluginRouteLookup over PluginsRoot.
	PluginRoutes PluginRouteLookup

	// ContainerIPs resolves a resource's (scope, name) to its voodu0
	// container IP, used by the plugin route proxy to reach an
	// internal-only port from the host-process controller. Nil
	// disables the plugin route plane (see PluginRoutes). Production
	// wires dockerResourceIPResolver.
	ContainerIPs ResourceIPResolver

	// Images is the force-pull seam `POST /apply?force=true` uses to
	// refresh registry-mode images before the manifests land in the
	// store. Production wires DockerContainerManager; nil (tests, and
	// any host without a runtime) makes --force a no-op for registry
	// images without failing the apply.
	Images ImagePuller
}

// LogStreamer is the seam /logs dispatches through. The production
// implementation is ContainerManager (its Logs method matches the
// signature exactly); tests substitute a fake reader.
type LogStreamer interface {
	Logs(name string, opts LogsOptions) (io.ReadCloser, error)
}

// JobRunner is the seam /jobs/run dispatches through. JobHandler is
// the production implementation; tests substitute a fake to avoid
// docker.
type JobRunner interface {
	RunOnce(ctx context.Context, scope, name string) (JobRun, error)
}

// CronJobRunner is the seam /cronjobs/run dispatches through.
// CronJobHandler.Tick implements this — same shape as the scheduler
// uses when a tick fires, but called imperatively from the CLI to
// force a run "now". Distinct from JobRunner because the underlying
// store key + handler differ (KindCronJob vs KindJob), even though
// the user-facing semantics are nearly identical.
type CronJobRunner interface {
	Tick(ctx context.Context, scope, name string) (JobRun, error)
}

// Execer is the seam /pods/{name}/exec dispatches through. Production:
// DockerContainerManager.Exec. Tests: a fake that captures the
// command + opts. Stream wiring is intentionally on the value (not
// the interface method) so a single Exec call can attach to the
// hijacked HTTP connection without buffering.
type Execer interface {
	Exec(name string, command []string, opts ExecOptions) (int, error)
}

// ReadinessLookup is the seam `GET /pods/{name}/ready` reads from
// to answer caddy / operator queries about per-replica readiness.
// Production wires *ProbeRegistry — the in-memory map is the
// fast path (sub-ms per query) so a high-frequency active health
// check from caddy doesn't hit etcd for every probe.
//
// Returns (zero, false) for unknown containers; the handler turns
// "not found" into a 404 (vs. a 503 with a known-but-unready
// status).
type ReadinessLookup interface {
	LookupReadiness(containerName string) (ReplicaReadinessStatus, bool)
}

// PodLifecycler is the seam `POST /pods/{name}/stop` and
// `POST /pods/{name}/start` dispatch through. DockerContainerManager
// satisfies this via its Stop/Start/Remove methods; tests substitute
// a fake to record calls without touching docker.
//
// Remove is on the surface because `vd start` does NOT just call
// `docker start` on the existing container — that would skip a
// re-read of `--env-file`, leaving the container with stale env
// vars from its original `docker run` (REDIS_MASTER_ORDINAL=0 from
// before a failover, etc.). Instead the start handler removes the
// stopped container and re-fires the reconciler, which spawns a
// fresh container with current env. The Remove call is the
// "destroy old container so reconciler sees a missing slot" half
// of that dance.
//
// InspectLabels is part of the surface because the freeze
// annotation keys off the container's voodu.* labels — the API
// needs to recover (kind, scope, name, replica_id) before it can
// persist the freeze. Bundling all four here keeps the seam
// coherent: one fake fits everything.
type PodLifecycler interface {
	Stop(name string) error
	Start(name string) error
	Remove(name string) error
	InspectLabels(name string) (map[string]string, error)
}

// DeploymentRestarter is the seam `POST /restart?kind=deployment&...`
// dispatches through. *DeploymentHandler.Restart implements this in
// production; tests stub it to avoid touching docker.
//
// Release / Rollback live on the same surface so a single field on
// API covers all three M-5/M-6 verbs against deployments. Release
// takes an output writer so the HTTP handler can stream container
// logs live to the response body — operators (and CI) see migration
// output flow in real-time.
type DeploymentRestarter interface {
	Restart(ctx context.Context, scope, name string) error
	Release(ctx context.Context, scope, name string, output io.Writer) error
	Rollback(ctx context.Context, scope, name, targetID string) (newID string, err error)
}

// StatefulsetRestarter is the statefulset twin — same Restart and
// Rollback semantics, but NO Release method (statefulset workloads
// are databases / queues / caches, not apps with migration steps).
// The API dispatch picks this surface when `kind=statefulset` lands
// on /restart or /rollback.
//
// Volumes is the read-side seam used by handleDescribe to surface
// per-(claim, ordinal) docker volume names alongside the pod
// listing. Returns the volume names matching this statefulset;
// empty slice on lister failure or unconfigured Containers.
type StatefulsetRestarter interface {
	Restart(ctx context.Context, scope, name string) error
	Rollback(ctx context.Context, scope, name, targetID string) (newID string, err error)
	PruneVolumes(scope, name string) ([]string, error)
	Volumes(scope, name string) ([]string, error)

	// RebootstrapPod is the per-ordinal teardown invoked by
	// `DELETE /resource?...&ordinal=N`. Force-removes that pod's
	// container, optionally wipes its volumes (when prune=true),
	// and re-fires reconcile so the missing ordinal comes back
	// from spec. Statefulset-only — deployment replicas don't
	// have stable per-pod identities to target.
	RebootstrapPod(ctx context.Context, scope, name string, ordinal int, prune bool) (RebootstrapPodSummary, error)
}

// ExecOptions mirrors docker.ExecOptions field-for-field but lives
// in the controller package so callers (handlers, CLI when running
// in-process) don't need to import internal/docker just to pass
// options through. The handler converts to docker.ExecOptions
// before invoking the runtime — that's the only translation point.
type ExecOptions struct {
	TTY         bool
	Interactive bool
	WorkingDir  string
	User        string
	Env         []string

	// Cols/Rows describe the operator's terminal size. Forwarded to
	// pty.Setsize on the docker side when TTY=true; ignored otherwise.
	Cols uint16
	Rows uint16

	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Handler returns an http.Handler with all endpoints registered.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/health", a.handleHealth)
	mux.HandleFunc("/apply", a.handleApply)
	mux.HandleFunc("/describe", a.handleDescribe)
	mux.HandleFunc("/pods", a.handlePods)
	mux.HandleFunc("GET /pods/{name}", a.handlePodDescribe)
	mux.HandleFunc("GET /pods/{name}/ready", a.handlePodReady)
	mux.HandleFunc("GET /stats", a.handleStats)
	mux.HandleFunc("GET /system", a.handleSystem)
	mux.HandleFunc("GET /metrics", a.handleMetrics)
	mux.HandleFunc("GET /metrics/dump", a.handleMetricsDump)

	// Operator-action trail. On the internal plane too, not only the PAT
	// one, so `vd activity` can read it on the box without a token.
	mux.HandleFunc("GET /activity", a.handleActivity)
	mux.HandleFunc("GET /activity/dump", a.handleActivityDump)
	mux.HandleFunc("POST /plugins/exec", a.handleExec)
	mux.HandleFunc("POST /pods/{name}/exec", a.handlePodExec)
	mux.HandleFunc("GET /pods/{name}/logs", a.handlePodLogs)
	mux.HandleFunc("GET /logs", a.handleLogsMulti)
	mux.HandleFunc("POST /pods/{name}/stop", a.handlePodStop)
	mux.HandleFunc("POST /pods/{name}/start", a.handlePodStart)
	mux.HandleFunc("/plugins", a.handlePlugins)
	mux.HandleFunc("POST /plugins/install", a.handlePluginInstall)
	mux.HandleFunc("DELETE /plugins/{name}", a.handlePluginRemove)
	mux.HandleFunc("POST /plugin/{name}/{command}", a.handlePluginCommand)
	mux.HandleFunc("POST /jobs/run", a.handleJobRun)
	mux.HandleFunc("POST /cronjobs/run", a.handleCronJobRun)
	mux.HandleFunc("/config", a.handleConfig)
	mux.HandleFunc("POST /images/prune", a.handleImagePrune)
	mux.HandleFunc("POST /restart", a.handleRestart)
	mux.HandleFunc("POST /releases/run", a.handleReleaseRun)
	mux.HandleFunc("POST /rollback", a.handleRollback)
	mux.HandleFunc("DELETE /scope", a.handleScopeWipe)
	mux.HandleFunc("DELETE /resource", a.handleResourceDelete)

	// The deploy subtree. Reached over the PAT plane in production (see
	// handlers_pat_proxy.go, which gates every one of these on ScopeDeploy);
	// registered here so the orchestration plane and the CLI hit the same
	// handlers rather than a second implementation.
	mux.HandleFunc("/deploy/triggers", a.handleDeployTriggers)
	mux.HandleFunc("/deploy/triggers/{id}", a.handleDeployTrigger)
	mux.HandleFunc("GET /deploy/manifests", a.handleDeployManifests)
	mux.HandleFunc("GET /deploy/preflight", a.handleDeployPreflight)
	mux.HandleFunc("POST /deploy/triggers/{id}/run", a.handleDeployRun)

	// PAT lifecycle — orchestration plane only (localhost). The
	// WebUI plane (`/api/pat/v1/*`) consumes PATs but never
	// creates/lists/revokes them; that responsibility stays with
	// the CLI over SSH (same trust posture as /apply).
	mux.HandleFunc("POST /pats", a.handlePATCreate)
	mux.HandleFunc("GET /pats", a.handlePATList)
	mux.HandleFunc("DELETE /pats/{id}", a.handlePATRevoke)

	mux.HandleFunc("GET /traffic", a.withTraffic(a.handleTrafficStatus))
	mux.HandleFunc("POST /traffic/enable", a.handleTrafficCollect(true))
	mux.HandleFunc("POST /traffic/disable", a.handleTrafficCollect(false))
	mux.HandleFunc("POST /traffic/waf/on", a.handleWAFSwitch(true))
	mux.HandleFunc("POST /traffic/waf/off", a.handleWAFSwitch(false))
	mux.HandleFunc("GET /wire", a.handleWireStatus)
	mux.HandleFunc("GET /wire/ufw", a.handleWireUFW)
	mux.HandleFunc("POST /wire/peers", a.handleWirePeerAdd)
	mux.HandleFunc("DELETE /wire/peers/{address}", a.handleWirePeerRemove)

	return logRequests(mux)
}

// envelope is the response shape used for /exec and /plugins. Matches
// the plugin JSON protocol so the CLI can render any of them uniformly.
type envelope struct {
	Status string `json:"status"`
	Data   any    `json:"data,omitempty"`
	Error  string `json:"error,omitempty"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)

	// SetEscapeHTML(false): keep `<`, `>`, `&` literal in the JSON
	// output. Default Go encoder escapes them to `<`, `>`,
	// `&` for HTML-embed safety — we never embed in HTML, and
	// the escapes show up verbatim when the CLI prints an error
	// like `need at least <plugin> <command>`. The literal angle
	// brackets are far more readable for the operator.
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, envelope{Status: "error", Error: err.Error()})
}

func (a *API) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": a.Version,
	})
}

// handleApply accepts POST (upsert) / GET (list) / DELETE (remove).
// POST body is either a single manifest or a JSON array of manifests.
// DELETE takes ?kind=<k>&name=<n>.
func (a *API) handleApply(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		a.applyPost(w, r)
	case http.MethodGet:
		a.applyGet(w, r)
	case http.MethodDelete:
		a.applyDelete(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))
	}
}

func (a *API) applyPost(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	manifests, err := decodeManifests(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	if len(manifests) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("no manifests in body"))
		return
	}

	// Two ingresses pointing at the same Host produce duplicate caddy
	// automation policies, which caddy rejects at /load with an opaque
	// error. Refuse here so the operator sees a clean "host already in
	// use" message instead of a reconcile-time cascade.
	if err := a.checkIngressHostCollisions(r.Context(), manifests); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	// dry_run=true makes this a plan-only call: `voodu diff` uses it to
	// ask "what would happen if I applied this?" without touching the
	// store. We still run every validation (host collisions already
	// ran above) and fetch each input's current on-disk manifest so
	// the CLI can render a proper field-by-field diff client-side.
	dryRun := r.URL.Query().Get("dry_run") == "true"

	// Default upsert-only: existing siblings in the same (scope, kind)
	// that aren't declared in this apply are LEFT ALONE. Operator
	// passes `?prune=true` (CLI: `vd apply --prune`) to opt into
	// the source-of-truth cleanup that removes them.
	//
	// Default-off matches the realistic operator workflow — refactoring
	// HCL across files, splitting a stack into smaller files, partial
	// applies during incremental migration. Default-on is too easy to
	// trigger accidentally ("I forgot --no-prune and it deleted my
	// production job"). The footgun is real; the destructive default
	// is the CVE-grade variety where operator's typo or misremembering
	// can take down a service.
	//
	// Explicit `prune=true` keeps the source-of-truth semantic for
	// operators who want it (mono-repo + CI-driven applies that DO
	// own the entire scope).
	prune := r.URL.Query().Get("prune") == "true"

	// force=true (CLI: `vd apply --force`) skips the "the tag on the
	// host is already the right bytes" assumption. Build-mode gets its
	// force at receive-pack time (rebuild on a tarball-hash hit);
	// registry-mode gets it here, as a `docker pull` of every image the
	// batch names. Without it a mutable tag — `:latest`, `:main`, the
	// ECR tag CI overwrites on every push — never moves on the host,
	// so the reconciler sees no drift and the old container keeps
	// running the old digest.
	force := r.URL.Query().Get("force") == "true"

	// Activity: record the apply, EXCEPT on dry_run.
	//
	// `vd diff` is a read — it touches nothing and answers "what would
	// happen". Recording it would fill the trail with rows that changed
	// nothing, and the whole value of the trail is that every row it holds
	// is something that actually happened to this box.
	//
	// Paired (started + finished): apply is the one action here that can
	// run long enough for "in flight" to be a state worth seeing.
	var act *activityTracker

	if !dryRun {
		w, act = a.beginActivity(w, r, true, activity.Record{
			Action:    activity.ActionApply,
			Prune:     prune,
			Resources: manifestResources(manifests),
		})

		defer act.Finish()
	}

	// Plugin-block expansion: any manifest whose Kind is not a
	// core kind gets expanded by an installed plugin into one or
	// more core-kind manifests. Operator wrote `postgres "data"
	// "main" { … }` → expand to `statefulset "data" "main" { … }`.
	// Failure modes:
	//
	//   - No plugin installed for that kind: JIT install attempts
	//     `thadeu/voodu-<kind>` (or block-level _repo override),
	//     fails 400 if even that doesn't resolve.
	//   - Plugin's expand command failed: 400 with the plugin's
	//     stderr / envelope error verbatim — operator sees the
	//     real cause without spelunking.
	//
	// Done before the dry-run branch so `vd diff` shows the
	// EXPANDED manifests (the operator wants to see the
	// statefulset that will materialise, not the postgres macro).
	expandedManifests, expansions, installs, err := a.expandPluginBlocks(r.Context(), manifests)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	manifests = expandedManifests

	// A host port docker is free to move gets a warning, not a rejection:
	// the batch still applies. Collected after expansion, because a plugin
	// block's `ports` only exists once it is a statefulset. Carried in the
	// response AND on the trail — a deploy triggered from GitHub discards
	// the response, and the trail is the only trace it leaves.
	warnings := emptyHostPortWarnings(manifests)

	if act != nil {
		act.Record.Warnings = warnings
	}

	// Asset-digest stamping. Walks the post-expand batch, hashes
	// every asset's bytes, and embeds the resulting digests under
	// `_asset_digests` on each consumer's spec (deployment,
	// statefulset, job, cronjob). The hash function later reads
	// from there instead of doing a /status side-channel lookup,
	// so:
	//
	//   - The diff is honest: when an asset's bytes change, the
	//     consumer's stamped digest changes, and the consumer's
	//     /desired blob therefore textually differs.
	//   - Restart triggers via the normal watch path: /desired
	//     changed → handler runs → spec hash drift → rolling
	//     restart. No fan-out from asset → consumer needed.
	//   - Cross-batch refs work: a consumer in this apply can
	//     reference an asset already in /status from a previous
	//     apply, and stamping pulls the prior digest.
	//
	// Estrita on unresolved refs: if a consumer references an
	// asset that's neither in the batch nor in /status, the apply
	// rejects with the formatted ref in the error. Catches typos
	// and missing-asset cases at apply time instead of at
	// container-start-time.
	if err := StampAssetDigests(r.Context(), a.Store, nil, nil, manifests); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("asset stamping: %w", err))
		return
	}

	// Force-pull runs BEFORE the first Store.Put on purpose. Landing
	// the new image first means the Put's watch event finds the tag
	// already re-pointed, so the deployment handler's image-id drift
	// check fires on the very same reconcile and rolls the replicas.
	// Pull-after-Put would need a second apply to take effect.
	//
	// Skipped on dry-run: `vd diff` must not mutate the host, and
	// pulling gigabytes to render a plan would be a surprising cost.
	var imagePulls []ImagePullResult

	if force && !dryRun {
		pulls, err := a.forcePullImages(r.Context(), manifests)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}

		imagePulls = pulls
	}

	var (
		applied = make([]*Manifest, 0, len(manifests))
		current = make([]*Manifest, 0, len(manifests))
	)

	for _, m := range manifests {
		// Capture the existing on-disk manifest BEFORE we overwrite it,
		// so diff can compare "was vs. will be". Nil slot = a create.
		// Unscoped kinds use empty scope; Store.Get handles that.
		before, err := a.Store.Get(r.Context(), m.Kind, m.Scope, m.Name)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("read current: %w", err))
			return
		}

		current = append(current, before)

		if dryRun {
			applied = append(applied, m)
			continue
		}

		stored, err := a.Store.Put(r.Context(), m)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}

		applied = append(applied, stored)
	}

	var pruned []pruneTarget

	if prune {
		targets, err := a.computePruneTargets(r.Context(), manifests)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("prune plan: %w", err))
			return
		}

		pruned = targets

		if !dryRun {
			if err := a.applyPrune(r.Context(), pruned); err != nil {
				writeErr(w, http.StatusInternalServerError, fmt.Errorf("prune: %w", err))
				return
			}
		}
	}

	prunedRefs := make([]string, 0, len(pruned))
	for _, t := range pruned {
		prunedRefs = append(prunedRefs, t.String())
	}

	// Re-state the resources from the POST-expansion batch: a `postgres`
	// block the operator wrote becomes a statefulset, and the trail should
	// show what was actually stored, not the macro that produced it.
	if act != nil {
		act.Record.Resources = manifestResources(applied)

		// Scope is set whenever the whole batch shares one, not only for a
		// single manifest. An apply of five resources that all live in `runa`
		// IS an action on `runa`, and leaving the column empty would hide it
		// from a scope filter that every one of its resources matches — which
		// is the normal shape of an apply, one file describing one scope.
		//
		// Kind and Name stay single-manifest-only: five resources have no one
		// name, and picking one would be a lie rather than a summary. The
		// batch is described by Resources.
		act.Record.Scope = commonScope(applied)

		if len(applied) == 1 {
			act.Record.Kind = string(applied[0].Kind)
			act.Record.Name = applied[0].Name
		}
	}

	data := map[string]any{
		"applied": applied,
		"pruned":  prunedRefs,
	}

	// Plugin-expansion bookkeeping — surfaced for the CLI to log
	// `installed plugin X v0.2.0 from <repo>` and `expanded
	// postgres/data/main → statefulset/data/main` so operators
	// see exactly what the macro layer did. Empty arrays are
	// omitted at JSON encoding time (omitempty on the slice
	// types, falsy on nil).
	if len(installs) > 0 {
		data["plugin_installs"] = installs
	}

	if len(expansions) > 0 {
		data["plugin_expansions"] = expansions
	}

	// Force-pull bookkeeping — the CLI turns each entry into a
	// `pulled <image>` / `<image> already up to date` line so the
	// operator can tell "the registry had something new" from "the
	// apply was a genuine no-op".
	if len(imagePulls) > 0 {
		data["image_pulls"] = imagePulls
	}

	if len(warnings) > 0 {
		data["warnings"] = warnings
	}

	// `current` is only meaningful for dry-run — it's the "before"
	// side of the diff. Regular apply callers don't need it and the
	// CLI's apply-output doesn't render it, so skip the payload bulk.
	if dryRun {
		data["current"] = current
		data["dry_run"] = true
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   data,
	})
}

// checkIngressHostCollisions rejects any apply that would leave two
// ingresses fighting over the same requests. Several ingresses can share
// one host when each owns different paths (the versioned-API and the app
// fan-out shapes): an ingress with no location owns "/" (the rest of the
// host), and the router serves the longest path first. Two ingresses
// collide when they share a host and a path, when one of them is a TCP
// route (SNI picks one upstream per host), or when their tls blocks
// differ (Caddy keeps one automation policy per host).
//
// The check covers both intra-request duplicates (two ingresses in the
// same body) and cross-request ones (the body's hosts against what's
// already in etcd, minus any ingress being re-applied under the same
// (scope, name) — that's an update, not a collision).
func (a *API) checkIngressHostCollisions(ctx context.Context, manifests []*Manifest) error {
	var incoming []ingressClaim

	replacing := map[string]struct{}{}

	for _, m := range manifests {
		if m.Kind != KindIngress {
			continue
		}

		claim, err := claimOf(m)

		if err != nil {
			return err
		}

		replacing[claim.ref] = struct{}{}

		if claim.host == "" {
			continue
		}

		for _, prev := range incoming {
			if err := prev.collides(claim, "claimed by both %s and %s in this apply"); err != nil {
				return err
			}
		}

		incoming = append(incoming, claim)
	}

	existing, err := a.Store.List(ctx, KindIngress)

	if err != nil {
		return err
	}

	for _, e := range existing {
		if _, updating := replacing[e.Scope+"/"+e.Name]; updating {
			continue
		}

		owner, err := claimOf(e)

		if err != nil {
			return err
		}

		if owner.host == "" {
			continue
		}

		for _, claim := range incoming {
			if err := owner.collides(claim, "already owned by %s — delete it or rename %s"); err != nil {
				return err
			}
		}
	}

	return nil
}

// ingressHost pulls the `host` field out of the ingress spec JSON. Kept
// local to the validator so the API layer doesn't depend on the typed
// manifest package just for a single field read.
func ingressHost(m *Manifest) (string, error) {
	if len(m.Spec) == 0 {
		return "", nil
	}

	var spec struct {
		Host string `json:"host"`
	}

	if err := json.Unmarshal(m.Spec, &spec); err != nil {
		return "", fmt.Errorf("ingress/%s: decode spec: %w", m.Name, err)
	}

	return spec.Host, nil
}

// ingressClaim is what one ingress asks of its host: the paths it
// serves, whether it is a TCP route, and its tls block.
type ingressClaim struct {
	ref   string
	host  string
	paths []string
	tcp   bool
	tls   string
}

// collides returns an error when a and b can not share their host.
// format takes a's ref, then b's ref.
func (a ingressClaim) collides(b ingressClaim, format string) error {
	if a.host != b.host {
		return nil
	}

	prefix := fmt.Sprintf("ingress host %q ", a.host) + fmt.Sprintf(format, a.ref, b.ref)

	if a.tcp || b.tcp {
		return fmt.Errorf("%s (a tcp route can not share its host)", prefix)
	}

	if a.tls != b.tls {
		return fmt.Errorf("%s (to share the host, both need the same tls block)", prefix)
	}

	for _, p := range a.paths {
		for _, q := range b.paths {
			if p == q {
				return fmt.Errorf("%s (both serve path %q: give each one its own location)", prefix, p)
			}
		}
	}

	return nil
}

// claimOf reads the host, the locations, the tcp block and the tls block
// out of the ingress spec JSON. No location, or a location "/" or "", is
// the catch-all path "/". A trailing slash does not make a new path.
func claimOf(m *Manifest) (ingressClaim, error) {
	claim := ingressClaim{ref: m.Scope + "/" + m.Name}

	if len(m.Spec) == 0 {
		return claim, nil
	}

	var spec struct {
		Host      string `json:"host"`
		Locations []struct {
			Path string `json:"path"`
		} `json:"locations"`
		TCP json.RawMessage `json:"tcp"`
		TLS json.RawMessage `json:"tls"`
	}

	if err := json.Unmarshal(m.Spec, &spec); err != nil {
		return claim, fmt.Errorf("ingress/%s: decode spec: %w", m.Name, err)
	}

	claim.host = spec.Host
	claim.tcp = len(spec.TCP) > 0 && string(spec.TCP) != "null"

	if string(spec.TLS) != "null" {
		claim.tls = string(spec.TLS)
	}

	for _, loc := range spec.Locations {
		path := strings.TrimRight(loc.Path, "/")

		if path == "" {
			path = "/"
		}

		claim.paths = append(claim.paths, path)
	}

	if len(claim.paths) == 0 {
		claim.paths = []string{"/"}
	}

	return claim, nil
}

// pruneTarget names one resource that would be (or has been) pruned.
// Kept as a struct so diff can surface structured info; the string form
// `kind/scope/name` matches what the store keys on disk.
type pruneTarget struct {
	Kind  Kind
	Scope string
	Name  string
}

func (p pruneTarget) String() string {
	return fmt.Sprintf("%s/%s/%s", p.Kind, p.Scope, p.Name)
}

// computePruneTargets is the pure half of prune: it figures out what
// *would* be deleted without touching the store. Splitting this from
// applyPrune lets `/apply?dry_run=true` answer "what would change" for
// `voodu diff`, while the real apply path runs both halves.
//
// The per-(scope, kind) granularity is deliberate: an apply of
// `deployments.hcl` won't touch ingresses in the same scope, so callers
// can decompose by kind without losing the pair they didn't include.
func (a *API) computePruneTargets(ctx context.Context, manifests []*Manifest) ([]pruneTarget, error) {
	keep := map[string]map[string]struct{}{}

	for _, m := range manifests {
		if !IsScoped(m.Kind) {
			continue
		}

		bucket := string(m.Kind) + "/" + m.Scope

		if _, ok := keep[bucket]; !ok {
			keep[bucket] = map[string]struct{}{}
		}

		keep[bucket][m.Name] = struct{}{}
	}

	var targets []pruneTarget

	for bucket, names := range keep {
		i := strings.Index(bucket, "/")
		kind := Kind(bucket[:i])
		scope := bucket[i+1:]

		existing, err := a.Store.ListByScope(ctx, kind, scope)
		if err != nil {
			return nil, err
		}

		for _, e := range existing {
			if _, kept := names[e.Name]; kept {
				continue
			}

			targets = append(targets, pruneTarget{Kind: e.Kind, Scope: e.Scope, Name: e.Name})
		}
	}

	return targets, nil
}

// applyPrune is the side-effect half: given a plan from
// computePruneTargets, delete each target from the store.
func (a *API) applyPrune(ctx context.Context, targets []pruneTarget) error {
	for _, t := range targets {
		if _, err := a.Store.Delete(ctx, t.Kind, t.Scope, t.Name); err != nil {
			return err
		}
	}

	return nil
}

func (a *API) applyGet(w http.ResponseWriter, r *http.Request) {
	kindStr := r.URL.Query().Get("kind")

	if kindStr == "" {
		list, err := a.Store.ListAll(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}

		writeJSON(w, http.StatusOK, envelope{Status: "ok", Data: list})
		return
	}

	kind, err := ParseKind(kindStr)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	list, err := a.Store.List(r.Context(), kind)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, envelope{Status: "ok", Data: list})
}

func (a *API) applyDelete(w http.ResponseWriter, r *http.Request) {
	kindStr := r.URL.Query().Get("kind")
	name := r.URL.Query().Get("name")
	scope := r.URL.Query().Get("scope")

	if kindStr == "" || name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("kind and name are required"))
		return
	}

	kind, err := ParseKind(kindStr)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	// Activity: a delete is instantaneous, so one `done` line, not a pair.
	// Scope is filled in below once resolved — the tracker's Record is
	// enriched in place and only read when Finish runs.
	w, act := a.beginActivity(w, r, false, activity.Record{
		Action: activity.ActionDelete,
		Kind:   string(kind),
		Name:   name,
		Scope:  scope,
	})

	defer act.Finish()

	if IsScoped(kind) && scope == "" {
		// For scoped kinds the CLI must provide scope. Scan and return a
		// clear error if there's a single match, or ask for disambiguation.
		resolved, err := resolveScope(r.Context(), a.Store, kind, name)
		if err != nil {
			if errors.Is(err, errScopeNotFound) {
				writeErr(w, http.StatusNotFound, err)
				return
			}

			writeErr(w, http.StatusBadRequest, err)
			return
		}

		scope = resolved
		act.Record.Scope = scope
	}

	deleted, err := a.Store.Delete(r.Context(), kind, scope, name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	if !deleted {
		writeErr(w, http.StatusNotFound, fmt.Errorf("%s/%s not found", kind, name))
		return
	}

	prune := r.URL.Query().Get("prune") == "true"

	act.Record.Prune = prune

	pruned := pruneSummary{}

	if prune {
		// Prune happens AFTER the manifest delete fires its watch
		// event so the reconciler's handler.remove() has already
		// torn down containers + cleared status. Then we go after
		// the long-lived state the soft-delete deliberately keeps:
		// app-level config in etcd, on-disk env file / releases /
		// volumes. Best-effort — failures are logged into the
		// response so the operator can finish manually but don't
		// fail the whole DELETE.
		pruned = pruneResource(r.Context(), a.Store, kind, scope, name)

		// Statefulset-only: remove the per-pod docker volumes the
		// handler created. Soft-delete leaves them so an operator
		// can re-apply and recover the data; --prune is the
		// explicit opt-in to wipe. Best-effort: errors append to
		// the summary but don't fail the delete.
		if kind == KindStatefulset && a.Statefulsets != nil {
			vols, err := a.Statefulsets.PruneVolumes(scope, name)
			if err != nil {
				pruned.Errors = append(pruned.Errors, fmt.Sprintf("prune volumes: %v", err))
			} else {
				pruned.VolumesRemoved = vols
			}
		}
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"pruned": pruned,
		},
	})
}

// pruneSummary captures the destructive cleanup outcome so the
// CLI can surface "config wiped, /opt/voodu/apps/X removed, 1
// volume left intact" to the operator. Fields stay populated even
// on partial failure so the human knows which steps need a manual
// follow-up.
type pruneSummary struct {
	ConfigWiped   bool   `json:"config_wiped,omitempty"`
	AppDirRemoved string `json:"app_dir_removed,omitempty"`
	VolumeRemoved string `json:"volume_removed,omitempty"`

	// VolumesRemoved is the list of docker named volumes wiped
	// by `vd delete statefulset/... --prune`. Populated only for
	// the statefulset kind — other kinds don't own per-pod
	// docker volumes. Empty slice is normal (no claims declared).
	VolumesRemoved []string `json:"volumes_removed,omitempty"`

	Errors []string `json:"errors,omitempty"`
}

// handleScopeWipe is the nuclear option: wipe every manifest in
// `scope` across every scoped kind, plus the scope-level config
// bucket, plus per-app filesystem state for each app inside.
//
//	DELETE /scope?scope=clowk-lp&prune=true
//
// `prune=true` is required — there's no useful "soft scope wipe"
// (you'd just be removing the scope label which doesn't exist as
// its own resource). The query gate enforces "operator typed
// --prune explicitly", same belt the CLI applies.
//
// Per-resource teardown reuses pruneResource so the per-app
// behaviour matches a `vd delete -f one.hcl --prune` of every
// resource in the file. Scope-level config is wiped after the
// per-resource passes so a half-failed wipe leaves consistent
// state (apps gone, scope-level config still there) instead of
// orphan apps with no scope-level config.
func (a *API) handleScopeWipe(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if scope == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("scope is required"))
		return
	}

	// Two modes:
	//   default (no prune):  SOFT wipe — delete every manifest in scope
	//                        + scope-level config bucket. Containers
	//                        tear down via watch. Per-app config and
	//                        volumes are preserved (operator can
	//                        re-apply later and reattach to data).
	//   prune=true:          HARD wipe — also call pruneResource per
	//                        resource (config + filesystem) and
	//                        PruneVolumes for statefulsets.
	//
	// Earlier this endpoint required prune=true because soft mode
	// was undocumented. Operators frequently want "nuke the manifests
	// but keep my data volumes" for dev/test reset cycles, so we
	// promote it to the default and keep --prune as the explicit
	// destructive opt-in.
	prune := r.URL.Query().Get("prune") == "true"

	ctx := r.Context()

	type wipedResource struct {
		Kind   Kind         `json:"kind"`
		Name   string       `json:"name"`
		Pruned pruneSummary `json:"pruned"`
	}

	var wiped []wipedResource

	scopedErrors := []string{}

	for kind := range ScopedKinds {
		mans, err := a.Store.ListByScope(ctx, kind, scope)
		if err != nil {
			scopedErrors = append(scopedErrors, fmt.Sprintf("list %s: %v", kind, err))
			continue
		}

		for _, m := range mans {
			if _, err := a.Store.Delete(ctx, kind, scope, m.Name); err != nil {
				scopedErrors = append(scopedErrors, fmt.Sprintf("delete %s/%s/%s: %v", kind, scope, m.Name, err))
				continue
			}

			sum := pruneSummary{}

			if prune {
				sum = pruneResource(ctx, a.Store, kind, scope, m.Name)

				if kind == KindStatefulset && a.Statefulsets != nil {
					vols, err := a.Statefulsets.PruneVolumes(scope, m.Name)
					if err != nil {
						sum.Errors = append(sum.Errors, fmt.Sprintf("prune volumes: %v", err))
					} else {
						sum.VolumesRemoved = vols
					}
				}
			}

			wiped = append(wiped, wipedResource{Kind: kind, Name: m.Name, Pruned: sum})
		}
	}

	// Scope-level config bucket: ALWAYS wiped (regardless of
	// prune) because the config bucket IS the scope's identity in
	// etcd; soft-keeping a scope's config without any resources
	// would orphan it. The per-app config buckets are what the
	// `prune` flag gates.
	scopeConfigErr := a.Store.DeleteConfig(ctx, scope, "")

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"scope":              scope,
			"resources_wiped":    wiped,
			"scope_config_wiped": scopeConfigErr == nil,
			"errors":             scopedErrors,
		},
	})
}

// handleResourceDelete is the kind-agnostic + per-pod delete
// dispatcher. Two shapes:
//
//	DELETE /resource?scope=&name=                 kind-agnostic delete
//	DELETE /resource?scope=&name=&ordinal=N       per-pod (statefulset)
//
// Kind-agnostic: scans every scoped kind for a (scope, name) match
// and deletes each one. Most resources match exactly one kind; the
// `app` authoring sugar emits both deployment + ingress so a single
// `vd delete clowk-lp/web` cleans both halves atomically.
//
// Per-pod (ordinal set): the operation is "wipe this pod's container
// (+ optionally its volumes) and let the reconciler bring it back
// from spec." Useful for DR — `vd delete clowk-lp/db.1 --prune`
// rebootstraps a single standby without touching the rest of the
// cluster. Statefulset-only since deployment replicas are
// interchangeable (no stable ordinal identity to target).
//
// `prune=true` opts into the destructive cleanup (config bucket +
// filesystem state for kind-agnostic; volume removal for per-pod).
// Default is soft: manifests + containers gone, data preserved.
func (a *API) handleResourceDelete(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	ordinalStr := strings.TrimSpace(r.URL.Query().Get("ordinal"))
	prune := r.URL.Query().Get("prune") == "true"

	if scope == "" || name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("scope and name are required"))
		return
	}

	ctx := r.Context()

	// Per-pod path — only valid for statefulsets, ordinal targets
	// a single pod's container + volumes.
	if ordinalStr != "" {
		ordinal, err := strconv.Atoi(ordinalStr)
		if err != nil || ordinal < 0 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("ordinal must be a non-negative integer, got %q", ordinalStr))
			return
		}

		m, err := a.Store.Get(ctx, KindStatefulset, scope, name)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}

		if m == nil {
			writeErr(w, http.StatusNotFound, fmt.Errorf("statefulset/%s/%s not found (per-pod delete is statefulset-only)", scope, name))
			return
		}

		if a.Statefulsets == nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("statefulset handler not wired"))
			return
		}

		summary, err := a.Statefulsets.RebootstrapPod(ctx, scope, name, ordinal, prune)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("rebootstrap pod: %w", err))
			return
		}

		writeJSON(w, http.StatusOK, envelope{
			Status: "ok",
			Data: map[string]any{
				"scope":   scope,
				"name":    name,
				"ordinal": ordinal,
				"action":  "rebootstrap",
				"summary": summary,
			},
		})

		return
	}

	// Kind-agnostic scan: iterate every scoped kind and delete
	// matches. `app` blocks emit both deployment + ingress with
	// the same (scope, name) so we may delete two manifests in
	// one call — that's intentional, mirrors the apply path's
	// app→deployment+ingress 1:N expansion.
	type wipedResource struct {
		Kind   Kind         `json:"kind"`
		Pruned pruneSummary `json:"pruned,omitempty"`
	}

	var wiped []wipedResource

	errs := []string{}

	for kind := range ScopedKinds {
		m, err := a.Store.Get(ctx, kind, scope, name)
		if err != nil {
			errs = append(errs, fmt.Sprintf("get %s: %v", kind, err))
			continue
		}

		if m == nil {
			continue
		}

		if _, err := a.Store.Delete(ctx, kind, scope, name); err != nil {
			errs = append(errs, fmt.Sprintf("delete %s/%s/%s: %v", kind, scope, name, err))
			continue
		}

		sum := pruneSummary{}

		if prune {
			sum = pruneResource(ctx, a.Store, kind, scope, name)

			if kind == KindStatefulset && a.Statefulsets != nil {
				vols, err := a.Statefulsets.PruneVolumes(scope, name)
				if err != nil {
					sum.Errors = append(sum.Errors, fmt.Sprintf("prune volumes: %v", err))
				} else {
					sum.VolumesRemoved = vols
				}
			}
		}

		wiped = append(wiped, wipedResource{Kind: kind, Pruned: sum})
	}

	if len(wiped) == 0 && len(errs) == 0 {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no resource found at %s/%s across any kind", scope, name))
		return
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"scope":           scope,
			"name":            name,
			"resources_wiped": wiped,
			"errors":          errs,
		},
	})
}

// pruneResource is the per-resource destructive cleanup. Wipes the
// app-level config bucket and (for kinds that own filesystem state)
// removes the app dir + volume dir from /opt/voodu. Scope-level
// config is NOT touched here — that's the scope-wipe path's job.
//
// All operations are best-effort: we want a partial wipe to still
// progress as far as possible (filesystem remove can fail mid-way,
// config delete can fail on etcd hiccup, etc.) and report what
// landed in the summary.
func pruneResource(ctx context.Context, store Store, kind Kind, scope, name string) pruneSummary {
	var sum pruneSummary

	if err := store.DeleteConfig(ctx, scope, name); err != nil {
		sum.Errors = append(sum.Errors, fmt.Sprintf("delete config: %v", err))
	} else {
		sum.ConfigWiped = true
	}

	// Filesystem cleanup only makes sense for kinds that have a
	// per-app on-disk footprint. Today: deployments (env file,
	// release dirs, volumes); jobs/cronjobs share the same layout
	// because they shell out through the same paths helpers;
	// statefulset has the env file too (write_env writes to
	// AppEnvFile under AppDir) so it joins the family. Other
	// kinds (ingress) don't own any filesystem of their own —
	// their state lives in plugins / etcd.
	if kind == KindDeployment || kind == KindStatefulset || kind == KindJob || kind == KindCronJob {
		app := AppID(scope, name)

		appDir := paths.AppDir(app)
		if err := os.RemoveAll(appDir); err != nil {
			sum.Errors = append(sum.Errors, fmt.Sprintf("remove %s: %v", appDir, err))
		} else {
			sum.AppDirRemoved = appDir
		}

		volDir := paths.AppVolumeDir(app)
		if err := os.RemoveAll(volDir); err != nil {
			sum.Errors = append(sum.Errors, fmt.Sprintf("remove %s: %v", volDir, err))
		} else {
			sum.VolumeRemoved = volDir
		}
	}

	return sum
}

// resolveScope finds the single scope that owns (kind, name) when the
// caller didn't provide one. Used by DELETE/GET convenience paths so
// `voodu scale -a web` keeps working without forcing the operator to
// remember which scope `web` lives in. Ambiguous matches return an
// error listing the candidates — there's no safe default to pick.
func resolveScope(ctx context.Context, store Store, kind Kind, name string) (string, error) {
	all, err := store.List(ctx, kind)
	if err != nil {
		return "", err
	}

	var matches []string

	for _, m := range all {
		if m.Name == name {
			matches = append(matches, m.Scope)
		}
	}

	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%s/%s: %w", kind, name, errScopeNotFound)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("%s/%s is ambiguous across scopes %v — pass ?scope=...", kind, name, matches)
	}
}

// handleDescribe returns the full picture for a single declared
// resource: the source manifest, its persisted status blob, and any
// voodu-managed containers matching the (kind, scope, name) identity.
//
// GET /describe?kind=<k>&name=<n>[&scope=<s>]
//
// Scoped kinds without an explicit scope are auto-resolved when
// unambiguous (single match across scopes); ambiguous matches return
// 400 with the candidate scopes named so the operator can re-issue
// with ?scope=. Missing manifest → 404.
//
// Pod listing failures are tolerated: docker-side issues shouldn't
// black-hole the whole describe — the manifest+status part is still
// useful. The CLI renders an empty pods section in that case.
func (a *API) handleDescribe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))

		return
	}

	kindStr := strings.TrimSpace(r.URL.Query().Get("kind"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))

	if kindStr == "" || name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("kind and name are required"))
		return
	}

	kind, err := ParseKind(kindStr)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	if IsScoped(kind) && scope == "" {
		resolved, err := resolveScope(r.Context(), a.Store, kind, name)
		if err != nil {
			if errors.Is(err, errScopeNotFound) {
				writeErr(w, http.StatusNotFound, err)
				return
			}

			writeErr(w, http.StatusBadRequest, err)

			return
		}

		scope = resolved
	}

	manifest, err := a.Store.Get(r.Context(), kind, scope, name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	if manifest == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("%s/%s/%s not found", kind, scope, name))
		return
	}

	// Status blob is keyed by AppID(scope,name) for scoped kinds and by
	// the bare name for unscoped ones — AppID returns the right shape
	// either way (empty scope → bare name).
	appID := AppID(scope, name)

	statusBlob, err := a.Store.GetStatus(r.Context(), kind, appID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	var status json.RawMessage
	if len(statusBlob) > 0 {
		status = statusBlob
	}

	// Pod listing: filter the host's voodu-labeled containers down to
	// those matching this resource. Pod failures are intentionally
	// non-fatal here — the manifest + status carry most of the value
	// of describe, and an operator with a broken docker daemon already
	// knows to look at `voodu get pods` for runtime issues.
	pods := a.matchingPods(kind, scope, name)

	data := map[string]any{
		"manifest": manifest,
		"status":   status,
		"pods":     pods,
	}

	// Statefulset-only: surface per-pod volume names so the operator
	// can see which docker volumes carry the persistent data. Failure
	// listing volumes is best-effort (same posture as pod listing) —
	// the manifest+pods rendering still works.
	if kind == KindStatefulset {
		data["volumes"] = a.matchingStatefulsetVolumes(scope, name)
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   data,
	})
}

// matchingStatefulsetVolumes enumerates the docker named volumes a
// statefulset owns — one per (claim, ordinal). Delegates to the
// Statefulsets seam (which reaches the labelled-volume listing
// inside its ContainerManager). Returns nil on missing seam or
// lister failure so the describe payload stays well-formed.
func (a *API) matchingStatefulsetVolumes(scope, name string) []string {
	if a.Statefulsets == nil {
		return nil
	}

	vols, err := a.Statefulsets.Volumes(scope, name)
	if err != nil {
		return nil
	}

	return vols
}

// matchingPods filters the host's voodu-labeled containers to the
// (kind, scope, name) identity. Returns an empty slice on lister
// failure so handleDescribe stays useful when docker is degraded.
func (a *API) matchingPods(kind Kind, scope, name string) []Pod {
	lister := a.Pods
	if lister == nil {
		lister = DockerPodsLister{}
	}

	all, err := lister.ListPods()
	if err != nil {
		return nil
	}

	out := make([]Pod, 0)

	for _, p := range all {
		if string(kind) != p.Kind {
			continue
		}

		if p.ResourceName != name {
			continue
		}

		if IsScoped(kind) && scope != p.Scope {
			continue
		}

		out = append(out, p)
	}

	return out
}

// handlePods returns every voodu-managed container on the host with
// its structured identity (kind, scope, name, replica id) plus the
// runtime status fields the CLI needs to render `voodu get pods`.
//
// Optional ?kind=<deployment|job|cronjob> filters the result on the
// label vocabulary. ?scope=<scope> narrows further. Both filters apply
// post-listing so the docker call stays a single shot — pod counts on
// a single host are tiny by k8s standards (tens, not thousands).
func (a *API) handlePods(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))

		return
	}

	lister := a.Pods
	if lister == nil {
		lister = DockerPodsLister{}
	}

	pods, err := lister.ListPods()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	wantKind := strings.TrimSpace(r.URL.Query().Get("kind"))
	wantScope := strings.TrimSpace(r.URL.Query().Get("scope"))
	wantName := strings.TrimSpace(r.URL.Query().Get("name"))

	if wantKind != "" || wantScope != "" || wantName != "" {
		filtered := pods[:0]

		for _, p := range pods {
			if wantKind != "" && p.Kind != wantKind {
				continue
			}

			if wantScope != "" && p.Scope != wantScope {
				continue
			}

			if wantName != "" && p.ResourceName != wantName {
				continue
			}

			filtered = append(filtered, p)
		}

		pods = filtered
	}

	// Enumerate degraded resources (pod-bearing kinds with a
	// persisted LastReconcileError) so operators see "deployment
	// exists in etcd but didn't come up" alongside the normal
	// running pods. Honours the same filters as the pods list so
	// `vd get pods -s fsw` scopes both halves of the response.
	degraded := a.collectDegradedResources(r.Context(), pods, wantKind, wantScope, wantName)

	// spec=true joins each pod's declared manifest from etcd onto its
	// Spec field. Used by the WebUI snapshot-sync job (state warehouse
	// pattern) to render probes / env / resources / lifecycle hooks
	// from the source of truth in a single request. Orthogonal to
	// detail=true — they compose:
	//
	//   ?spec=true              → compact list + spec
	//   ?detail=true            → rich inspect, no spec
	//   ?detail=true&spec=true  → rich inspect + spec (the full
	//                              picture the WebUI uses)
	wantSpec := r.URL.Query().Get("spec") == "true"

	// detail=true enriches each pod with the full inspect view (env,
	// labels, networks, ports, state, etc.) — same shape /pods/{name}
	// returns, but in bulk. The CLI's `vd describe pod` used to
	// fan-out one /pods/{name} per match client-side; with this flag
	// it asks once and the server pays the inspect cost in parallel.
	//
	// Enables the WebUI and any future Go consumer (plugins) to share
	// the same rich list without duplicating fan-out logic. Compact
	// shape stays the default — `vd get pods` and the dashboard's
	// header still pay only the cheap list cost.
	if r.URL.Query().Get("detail") == "true" {
		describer, _ := lister.(PodDescriber)
		if describer == nil {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("pod describer not configured (server not wired with docker-backed lister)"))
			return
		}

		// stats=false skips the docker stats batch — the single
		// most expensive thing this endpoint does (daemon samples
		// cgroup files twice per container to compute CPU%).
		// Polling consumers like the WebUI's state-sync job
		// (every 30s) opt out: they have a dedicated metrics
		// pipeline (NDJSON warehouse, server-side sampler) and
		// don't need stats joined per call. CLI consumers (`vd
		// get pods -o wide`) and one-off operator pulls still
		// get stats by default for the rich snapshot.
		statsSource := a.Stats
		if r.URL.Query().Get("stats") == "false" {
			statsSource = nil
		}

		enriched := enrichPods(pods, describer, statsSource)

		if wantSpec {
			for i := range enriched {
				attachSpec(r.Context(), a.Store, &enriched[i].Pod)
			}
		}

		writeJSON(w, http.StatusOK, envelope{
			Status: "ok",
			Data:   map[string]any{"pods": enriched, "degraded": degraded},
		})
		return
	}

	if wantSpec {
		for i := range pods {
			attachSpec(r.Context(), a.Store, &pods[i])
		}
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   map[string]any{"pods": pods, "degraded": degraded},
	})
}

// collectDegradedResources walks the store for kinds whose status
// blob carries LastReconcileError (deployment, statefulset today)
// and returns those with a non-empty error. The pods list is passed
// in so the caller can correlate running replicas to degraded
// resources — used by the CLI renderer to show "1/3 replicas
// running, reconcile error: ..." rather than the binary
// "running OR degraded" view.
//
// Filters mirror handlePods's so `vd get pods -k deployment -s fsw`
// narrows both lists consistently. wantKind == "" matches all
// pod-bearing kinds.
//
// Best-effort: store enumeration / status read failures log to the
// global logger but don't fail the /pods response — the pods list
// is the primary deliverable; degraded is supplemental.
func (a *API) collectDegradedResources(ctx context.Context, pods []Pod, wantKind, wantScope, wantName string) []DegradedResource {
	// Ingress is here even though it has no pods: a stuck ingress
	// (route never applied because its deployment wasn't ready) is
	// exactly the "why is nothing happening" case operators can't see
	// otherwise. Its status blob shares the LastReconcileError /
	// LastReconcileAt json tags with DeploymentStatus, so the decode
	// below reads it the same way (plugin/data fields are ignored).
	kinds := []Kind{KindDeployment, KindStatefulset, KindIngress}

	// Honor the kind filter if set — skip kinds that don't match.
	if wantKind != "" {
		filtered := kinds[:0]

		for _, k := range kinds {
			if string(k) == wantKind {
				filtered = append(filtered, k)
			}
		}

		kinds = filtered
	}

	var out []DegradedResource

	for _, kind := range kinds {
		// ListByScope("") returns nothing because the etcd prefix
		// has a trailing slash that requires a non-empty scope
		// segment. Cross-scope enumeration uses List(kind) instead,
		// then we filter post-hoc when wantScope is set.
		var (
			mans []*Manifest
			err  error
		)

		if wantScope == "" {
			mans, err = a.Store.List(ctx, kind)
		} else {
			mans, err = a.Store.ListByScope(ctx, kind, wantScope)
		}

		if err != nil {
			log.Printf("collectDegradedResources: list %s scope=%q: %v", kind, wantScope, err)
			continue
		}

		for _, m := range mans {
			if wantName != "" && m.Name != wantName {
				continue
			}

			app := AppID(m.Scope, m.Name)

			raw, err := a.Store.GetStatus(ctx, kind, app)
			if err != nil || raw == nil {
				continue
			}

			var st DeploymentStatus

			if err := json.Unmarshal(raw, &st); err != nil {
				continue
			}

			if st.LastReconcileError == "" {
				continue
			}

			out = append(out, DegradedResource{
				Kind:       string(kind),
				Scope:      m.Scope,
				Name:       m.Name,
				Reason:     st.LastReconcileError,
				At:         st.LastReconcileAt.UTC().Format(time.RFC3339),
				ReplicaIDs: collectReplicaIDsForResource(pods, string(kind), m.Scope, m.Name),
			})
		}
	}

	// Sort for stable output regardless of store iteration order —
	// the renderer's row alignment looks janky otherwise across
	// consecutive `vd get pods` calls.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}

		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}

		return out[i].Name < out[j].Name
	})

	return out
}

// collectReplicaIDsForResource scans the pods list for any
// containers belonging to (kind, scope, name) and returns their
// ReplicaIDs. Used in DegradedResource so the operator sees
// "1/3 replicas running with reconcile error" (the running 1 may
// still be on an old release that doesn't know about the bad
// reconcile).
func collectReplicaIDsForResource(pods []Pod, kind, scope, name string) []string {
	var ids []string

	for _, p := range pods {
		if p.Kind == kind && p.Scope == scope && p.ResourceName == name && p.ReplicaID != "" {
			ids = append(ids, p.ReplicaID)
		}
	}

	return ids
}

// handlePodDescribe returns the rich `docker inspect` view of one
// container, scoped to the per-pod detail the CLI's `voodu describe
// pod <name>` renders.
//
// GET /pods/{name}
//
// {name} is the docker container name as it appears in `voodu get
// pods` (e.g. "test-web.a3f9"). Pods don't share the kind/scope/name
// shape because more than one replica can match the same identity —
// the operator points at a specific container.
//
// Returns 404 when the container doesn't exist on this host, 503 when
// the API was wired without a PodDescriber (test setups), 500 on any
// other inspect failure.
func (a *API) handlePodDescribe(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("pod name is required"))
		return
	}

	// Hostile names — slashes, leading dots — would either confuse
	// docker or escape into adjacent paths. Guard at the surface so a
	// typo doesn't turn into a strange daemon error.
	if strings.ContainsAny(name, "/ \t\n") || strings.HasPrefix(name, ".") {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid pod name: %q", name))
		return
	}

	// PodDescriber is a separate interface from PodsLister so tests
	// that only wire one or the other don't have to satisfy both.
	// Production's DockerPodsLister satisfies both — fall back to it
	// when neither field is set.
	describer, ok := a.Pods.(PodDescriber)
	if !ok {
		if a.Pods == nil {
			describer = DockerPodsLister{}
		} else {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("pod describer not configured"))
			return
		}
	}

	detail, err := describer.GetPod(name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	if detail == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("pod %q not found", name))
		return
	}

	// Join the live CPU/Memory snapshot the same way /pods?detail=true
	// does. Without this the single-pod endpoint would always ship
	// `stats: null`, leaving the WebUI's pod show page rendering 0%
	// CPU / 0 MB while the table list shows real numbers — confusing
	// drift between two views of the same pod. Reuses the same
	// helpers enrichPods uses so the wire shape stays identical.
	if a.Stats != nil {
		attachStats(detail, collectStatsByName(a.Stats))
	}

	// spec=true mirrors /pods?spec=true — attach the declared manifest
	// from etcd. Lets the WebUI pod-show page render probes / env /
	// resources directly from the source of truth without a second
	// GET /apply roundtrip.
	if r.URL.Query().Get("spec") == "true" {
		attachSpec(r.Context(), a.Store, &detail.Pod)
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   map[string]any{"pod": detail},
	})
}

// handlePodReady answers the per-replica readiness query.
//
//	GET /pods/{name}/ready
//
// {name} is the docker container name (matches /pods/{name}).
// Response shapes:
//
//	200 OK  — the replica is ready (startup probe passed AND
//	          readiness probe healthy, or no probes declared)
//	  body: ReplicaReadinessStatus JSON
//	503 Service Unavailable — replica exists but is not ready
//	  body: ReplicaReadinessStatus JSON (Reason field carries the
//	        last probe's failure text so caddy / operator can
//	        surface "why")
//	404 Not Found — no live runner for this container name
//	  (either no probes were declared, or the replica was Stopped)
//	400 Bad Request — hostile or empty {name}
//	503 — no ReadinessLookup wired (test setup with no probes)
//
// Designed for high-frequency calls: caddy active health checks
// can hit this 10× / second per upstream without breaking a
// sweat. The lookup is in-memory; no etcd hop, no JSON decode of
// the status blob, no docker daemon contact.
func (a *API) handlePodReady(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("pod name is required"))
		return
	}

	if strings.ContainsAny(name, "/ \t\n") || strings.HasPrefix(name, ".") {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid pod name: %q", name))
		return
	}

	if a.Readiness == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("readiness lookup not configured"))
		return
	}

	status, ok := a.Readiness.LookupReadiness(name)
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no readiness state for pod %q", name))
		return
	}

	code := http.StatusOK
	if !status.Ready {
		code = http.StatusServiceUnavailable
	}

	writeJSON(w, code, envelope{
		Status: "ok",
		Data:   map[string]any{"readiness": status},
	})
}

// handleStats returns runtime CPU/memory usage joined with the
// manifest's configured limits for every matching running pod.
//
// GET /stats?kind=&scope=&name=&orphans=
//
// Filter shape mirrors /pods (kind/scope/name) so the same query
// vocabulary works across both endpoints. ?orphans=true surfaces
// containers that can't be joined to a manifest (legacy / leaked) —
// off by default so the steady-state response is clean.
//
// 503 when StatsCollector wasn't wired (test setups). Otherwise the
// shape is `{"status":"ok","data":{"pods":[...]}}`, with each pod
// carrying identity + usage + limits + orphan flag — see PodStats.
func (a *API) handleStats(w http.ResponseWriter, r *http.Request) {
	if a.Stats == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("stats collector not configured"))
		return
	}

	q := r.URL.Query()

	filter := StatsFilter{
		Kind:    strings.TrimSpace(q.Get("kind")),
		Scope:   strings.TrimSpace(q.Get("scope")),
		Name:    strings.TrimSpace(q.Get("name")),
		Orphans: q.Get("orphans") == "true" || q.Get("orphans") == "1",
	}

	// Try the in-memory snapshot first (refreshed every ~15s by the
	// metrics sampler). Avoids a fresh `docker stats` shellout on
	// every /stats request — which the WebUI was hammering. Fall
	// back to a live Collect only when the snapshot hasn't been
	// populated yet (first-boot, before the sampler has ticked).
	var (
		pods        []PodStats
		sampledAt   time.Time
		fromSnap    bool
		snapshotAge time.Duration
	)

	if rows, ts, ok := a.Stats.SnapshotPods(filter); ok {
		pods = rows
		sampledAt = ts
		fromSnap = true
		snapshotAge = time.Since(ts)
	} else {
		live, err := a.Stats.Collect(r.Context(), filter)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}

		pods = live
	}

	if fromSnap {
		w.Header().Set("X-Voodu-Snapshot-Age", strconv.FormatFloat(snapshotAge.Seconds(), 'f', 1, 64))
	}

	data := map[string]any{
		"pods":     pods,
		"snapshot": fromSnap,
	}

	if fromSnap {
		data["sampled_at"] = sampledAt.Format(time.RFC3339)
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   data,
	})
}

// handleSystem returns the host-level snapshot (CPU%, memory, disk
// usage, disk I/O rate, network rate, uptime, kernel) for the VM
// the controller runs on.
//
// GET /system
//
// Why a separate endpoint instead of widening /stats?
//
//   - /stats is per-pod by identity (kind/scope/name/replica) — its
//     cost scales with pod count. /system is fixed-cost and totally
//     orthogonal. Mixing them under one path muddies the cache
//     story (TTLs / invalidation cadences differ) and the
//     authorization story (a future read-only-system role is easier
//     when it's one URL).
//   - The WebUI's overview header reads /system once per page load.
//     The CLI can get a `vd system` command pointing at the same
//     URL with zero shared state with `vd stats`.
//
// 503 when the collector isn't wired (test setups that didn't ask
// for system stats). Otherwise the response envelope is:
//
//	{"status":"ok","data": <systemstats.Snapshot> }
//
// See internal/systemstats for the Snapshot field documentation.
// The Rails WebUI's Voodu::Client#system reads `data.host`,
// `data.cpu`, `data.mem`, `data.disk`, `data.io`, `data.net`,
// AND `data.voodu.version` (controller build version, used by the
// Settings page subtitle).
//
// IO + Net rates are deltas between consecutive calls — the first
// request after process start returns 0 for those fields (no
// baseline to diff against). Subsequent calls populate them.
// pluginSummary is the compact installed-plugin shape carried in the
// /system payload — just enough for a client to gate plugin-specific
// features on locally-synced data (name + aliases identity, version for
// display). The full Manifest (commands/env/routes) stays on /plugins.
type pluginSummary struct {
	Name    string   `json:"name"`
	Version string   `json:"version,omitempty"`
	Aliases []string `json:"aliases,omitempty"`

	// InstallError is set when the plugin's install hook failed: it is on
	// disk but not working, and feature gates (the WebUI's plugin pages)
	// must not treat it as installed.
	InstallError string `json:"install_error,omitempty"`
}

// pluginSummaries returns the installed plugins as compact summaries.
// Empty when no plugins root is configured. Load errors are swallowed:
// a single broken plugin must not blank the whole system view, and the
// CLI's /plugins endpoint already surfaces them.
func (a *API) pluginSummaries() []pluginSummary {
	if a.PluginsRoot == "" {
		return nil
	}

	loaded, _ := plugins.LoadAll(a.PluginsRoot)

	out := make([]pluginSummary, 0, len(loaded))
	for _, p := range loaded {
		out = append(out, pluginSummary{
			Name:         p.Manifest.Name,
			Version:      p.Manifest.Version,
			Aliases:      p.Manifest.Aliases,
			InstallError: p.InstallError(),
		})
	}

	return out
}

func (a *API) handleSystem(w http.ResponseWriter, r *http.Request) {
	if a.System == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("system collector not configured"))
		return
	}

	snap, err := a.System.Snapshot(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// Embed Snapshot so existing host/cpu/mem/disk JSON layout is
	// preserved verbatim, then tack on a "voodu" sub-object. Same
	// pattern any future top-level addition can follow without
	// touching the systemstats package.
	//
	// `plugins` rides along so clients (the WebUI) can gate
	// plugin-specific features on the locally-synced /system row
	// instead of a separate call — the list is small and changes
	// rarely, so folding it into the 10s sync is cheaper than a
	// dedicated endpoint + poller.
	resp := struct {
		systemstats.Snapshot
		Voodu struct {
			Version string `json:"version"`
		} `json:"voodu"`
		Plugins []pluginSummary `json:"plugins"`
	}{Snapshot: snap}
	resp.Voodu.Version = a.Version
	resp.Plugins = a.pluginSummaries()

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   resp,
	})
}

// handleExec dispatches unknown CLI commands to a plugin. Body is
// {"args": ["<plugin>", "<cmd>", ...]} plus optional env. The CLI's
// colon rewriter already split "postgres:create" into two args.
//
// Response is the plugin JSON envelope when the plugin emitted one,
// or a synthetic envelope wrapping plain-text stdout so the CLI can
// render with -o text|json|yaml uniformly.
func (a *API) handleExec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))

		return
	}

	var req struct {
		Args []string          `json:"args"`
		Env  map[string]string `json:"env,omitempty"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("decode body: %w", err))
		return
	}

	if len(req.Args) < 2 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("need at least <plugin> <command>"))
		return
	}

	if a.PluginsRoot == "" {
		writeErr(w, http.StatusNotFound, fmt.Errorf(
			"no builtin and no plugin registered for %q",
			strings.Join(req.Args, " "),
		))

		return
	}

	pluginName, cmd, cmdArgs := req.Args[0], req.Args[1], req.Args[2:]

	res, err := a.invoker().Invoke(r.Context(), pluginName, cmd, cmdArgs, req.Env)
	if err != nil {
		// LoadFromDir failure maps to 404 — everything else is 500.
		// A dedicated error type would be cleaner, but string matching
		// on the DirInvoker's wrapped error is good enough for one site.
		if strings.Contains(err.Error(), "plugin ") && strings.Contains(err.Error(), pluginName) {
			writeErr(w, http.StatusNotFound, fmt.Errorf("plugin %q not installed", pluginName))
			return
		}

		writeErr(w, http.StatusInternalServerError, err)

		return
	}

	if res.Envelope != nil {
		writeJSON(w, pluginExitToHTTP(res.ExitCode), res.Envelope)
		return
	}

	// Plain-text plugins: wrap stdout in an envelope so downstream
	// formatters have a consistent shape. Exit != 0 becomes error.
	if res.ExitCode != 0 {
		writeErr(w, pluginExitToHTTP(res.ExitCode), fmt.Errorf("%s", strings.TrimSpace(res.CombinedOutput())))
		return
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   map[string]string{"stdout": string(res.Raw)},
	})
}

// invoker returns the configured PluginInvoker, falling back to a
// DirInvoker built from the API's plugins root. Lazy so callers that
// explicitly wire Invoker don't pay for the DirInvoker allocation.
func (a *API) invoker() PluginInvoker {
	if a.Invoker != nil {
		return a.Invoker
	}

	return &DirInvoker{
		PluginsRoot: a.PluginsRoot,
		NodeName:    a.NodeName,
		EtcdClient:  a.EtcdClient,
	}
}

// pluginExitToHTTP maps a plugin exit code to an HTTP status. Zero is
// 200, anything else is 500 — plugins should use the envelope's Error
// field for structured failure, not HTTP semantics.
func pluginExitToHTTP(code int) int {
	if code == 0 {
		return http.StatusOK
	}

	return http.StatusInternalServerError
}

// handlePodLogs streams stdout+stderr of one voodu-managed container
// back to the caller, addressed by docker container name.
//
// GET /pods/{name}/logs?follow=&tail=&since=&timestamps=
//
// {name} is the docker container name as it appears in `voodu get pods`
// (e.g. "clowk-lp-web.a3f9"). The kind-aware /logs endpoint that used
// to do scope/name/run resolution server-side is gone — the CLI now
// resolves to a list of container names client-side via /pods?...,
// then opens one stream per match. Centralising fan-out on the client
// keeps the server's job stupid (one container, one stream) and makes
// multi-replica `vd logs <scope>/<name>` natural.
//
// `follow=true` keeps the stream open until the container exits or
// the caller disconnects (chunked transfer with periodic Flush so the
// CLI sees lines as they arrive).
//
// Response body is the raw log stream (text/plain). Errors from
// lookup / open land on a JSON envelope BEFORE any byte of the stream
// is written so the CLI's JSON path stays usable.
func (a *API) handlePodLogs(w http.ResponseWriter, r *http.Request) {
	if a.Logs == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("log streaming not configured"))
		return
	}

	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("pod name is required"))
		return
	}

	if strings.ContainsAny(name, "/ \t\n") || strings.HasPrefix(name, ".") {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid pod name: %q", name))
		return
	}

	q := r.URL.Query()
	follow := q.Get("follow") == "true"

	// tail sentinel: -1 means "no ?tail param was sent" → docker
	// daemon default ("all", full history). A literal `?tail=0`
	// parses to 0 → only new lines from this moment forward,
	// no backfill. Distinct semantics worth carrying through.
	tail := -1
	if t := strings.TrimSpace(q.Get("tail")); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("tail must be a non-negative integer"))
			return
		}

		tail = n
	}

	// since: passed verbatim to docker logs --since. Same semantics
	// as handleLogsMulti — see that handler's comment for accepted
	// formats. WebUI polling consumers use this to fetch only new
	// lines since the last poll.
	since := strings.TrimSpace(q.Get("since"))

	// timestamps: opt-in `docker logs --timestamps` prefix. Off by
	// default so the existing CLI rendering stays clean; the off-host
	// poller turns it on to anchor its watermark to docker's clock.
	timestamps := q.Get("timestamps") == "true"

	stream, err := a.Logs.Logs(name, LogsOptions{Follow: follow, Tail: tail, Since: since, Timestamps: timestamps})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("open log stream: %w", err))
		return
	}

	defer stream.Close()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Voodu-Container", name)

	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)

	// Single mutex around the response writer because the heartbeat
	// goroutine and the main read loop both write to it. Without it,
	// a heartbeat byte could splice into a log line mid-flight.
	var writeMu sync.Mutex
	writeAndFlush := func(b []byte) bool {
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, werr := w.Write(b); werr != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}

		return true
	}

	// Keep-alive heartbeat — writes a single newline every
	// keepaliveInterval. The WebUI's log stream parser drops empty
	// lines (log_stream_controller.js: `if (line.length > 0)`),
	// so the heartbeat is invisible in the UI. Purpose is purely
	// network: under idle containers (no log lines for >30s), the
	// TCP socket would otherwise be killed by NAT timeouts, the
	// Rails-side Net::HTTP read timeout, or proxy keep-alive
	// expiry — surfacing as `Net::ReadTimeout with TCPSocket:(closed)`
	// inline in the operator's log feed. The heartbeat keeps the
	// channel warm so the read never times out while the container
	// is just quiet.
	hbCtx, hbCancel := context.WithCancel(r.Context())
	defer hbCancel()

	go runLogKeepalive(hbCtx, writeAndFlush)

	// Small buffer + Flush after every read keeps `voodu logs -f` lines
	// from sitting in the chunked-transfer buffer until the next page
	// boundary. Non-follow reads still benefit (faster TTFB) without
	// extra cost.
	buf := make([]byte, 4096)

	for {
		n, readErr := stream.Read(buf)
		if n > 0 {
			if !writeAndFlush(buf[:n]) {
				return
			}
		}

		if readErr != nil {
			return
		}
	}
}

// keepaliveInterval is the cadence for the empty-line heartbeat that
// keeps an idle log stream's TCP socket alive. 25s sits comfortably
// under the most common close-the-idle-socket cutoffs:
//
//   - Default Linux net.ipv4.tcp_keepalive_time is 7200s (2h), but
//     intermediate gear (corporate NAT, cloud load balancers, AWS
//     ALB defaults) reaps idle at 60s or 30s.
//   - Faraday's default open_timeout is 60s; if the Ruby Net::HTTP
//     read times out from the upstream side first, we hit
//     Net::ReadTimeout. 25s gives two chances per minute.
const keepaliveInterval = 25 * time.Second

// runLogKeepalive emits a single newline byte every keepaliveInterval
// until the context fires or write fails. Pulled out because both
// the single-pod (handlePodLogs) and multi-pod (streamMultiplexedLogs)
// paths share the same heartbeat strategy.
func runLogKeepalive(ctx context.Context, write func([]byte) bool) {
	t := time.NewTicker(keepaliveInterval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !write([]byte{'\n'}) {
				return
			}
		}
	}
}

// handlePodStop stops one container by docker name. When the
// `?freeze=true` query param is set (default in the CLI), the
// pod's ordinal is also added to the persistent frozen-ordinals
// list so the reconciler skips it on every subsequent
// ensureOrdinalsUp / rolling-restart pass — extended downtime
// without docker-shell access. Without freeze, the stop is
// transient: any next env-change or spec-drift event will
// recreate the container.
//
//	POST /pods/{name}/stop?freeze=true|false
//
// Today supported only for statefulset pods (deployment replica
// IDs are non-stable across spawns; freeze can't survive scale
// events). Containers without a recognised voodu identity
// (legacy / hand-spawned) error with 400 — the operator can
// still `docker stop` them directly.
func (a *API) handlePodStop(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("pod name is required"))
		return
	}

	if strings.ContainsAny(name, "/ \t\n") || strings.HasPrefix(name, ".") {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid pod name: %q", name))
		return
	}

	if a.PodLifecycle == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("pod lifecycle manager not configured"))
		return
	}

	freeze := r.URL.Query().Get("freeze") != "false"

	// Recover identity from the container's labels so we know
	// what (kind, scope, name, replica_id) to add to the frozen
	// list. Skipped when freeze=false — that path doesn't touch
	// the store, so the identity lookup is wasted work.
	var (
		ident containers.Identity
		hasID bool
	)

	if freeze {
		labels, err := a.PodLifecycle.InspectLabels(name)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("inspect %s: %w", name, err))
			return
		}

		ident, hasID = containers.ParseLabels(labels)

		if !hasID {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("pod %q has no voodu identity (was it created by `vd apply`?); cannot persist freeze", name))
			return
		}

		// Both statefulset (ordinal-as-string) and deployment
		// (hex) replica IDs flow through the same annotation
		// list — buildFrozenSet's lookup is map[string]bool, so
		// "0" and "a3f9" coexist without type juggling.
		if ident.ReplicaID == "" {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("pod %q has no replica_id label", name))
			return
		}
	}

	if err := a.PodLifecycle.Stop(name); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("stop %s: %w", name, err))
		return
	}

	if freeze {
		current, _ := a.Store.GetFrozenReplicaIDs(r.Context(), Kind(ident.Kind), ident.Scope, ident.Name)

		updated := addReplicaID(current, ident.ReplicaID)

		if err := a.Store.SetFrozenReplicaIDs(r.Context(), Kind(ident.Kind), ident.Scope, ident.Name, updated); err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("persist frozen replicas: %w", err))
			return
		}
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"name":   name,
			"freeze": freeze,
		},
	})
}

// handlePodStart brings a parked pod back online and clears its
// freeze annotation (if any). The implementation is recreate-via-
// reconcile, NOT plain `docker start` — see the long comment
// below for why.
//
//	POST /pods/{name}/start
//
// # Why recreate, not start
//
// docker reads `--env-file` only at `docker run` (container
// creation time). After that the file's contents live in the
// container's namespace, immutable until the container is
// destroyed. `docker start` re-runs the container's CMD with
// THOSE baked-in env vars, ignoring any updates written to the
// env file in the meantime.
//
// That breaks the failover flow:
//
//  1. operator: `vd stop redis.0`            (pod-0 frozen, master)
//  2. operator: `vd redis:failover --replica 1`   (env file: REDIS_MASTER_ORDINAL=1)
//  3. operator: `vd start redis.0`           (pod-0 starts)
//  4. wrapper script reads MASTER_ORDINAL... but pod-0's
//     container has the OLD env from step 1's `docker run`,
//     so it sees MASTER_ORDINAL=0 → boots as master AGAIN.
//  5. cluster has TWO masters; subsequent failovers can lose
//     writes via async-replication's "old master came back as
//     master" data-loss path.
//
// Fix: on `vd start`, remove the stopped container and re-fire
// the manifest's reconcile event. The handler's apply path sees
// a missing slot, spawns a fresh container — at THAT `docker
// run`, the env file is re-read, the wrapper picks up the
// current MASTER_ORDINAL, and the role decision is correct.
//
// Trade-off: the original container is destroyed, so any logs
// it accumulated before the stop are lost. Operators who need
// pre-stop logs should pull them via `vd logs --tail` BEFORE
// running `vd start`. The volume (statefulset) stays put;
// deployments are stateless so there's no data to preserve.
//
// Containers without a recognised voodu identity (legacy /
// hand-spawned) fall back to plain `docker start` — we have no
// manifest to re-fire, so the pre-baked env is the only env
// available. Operators should re-`vd apply` to refresh
// non-managed containers.
func (a *API) handlePodStart(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("pod name is required"))
		return
	}

	if strings.ContainsAny(name, "/ \t\n") || strings.HasPrefix(name, ".") {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid pod name: %q", name))
		return
	}

	if a.PodLifecycle == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("pod lifecycle manager not configured"))
		return
	}

	// Recover voodu identity from labels. Drives the "is this a
	// managed pod we can reconcile?" branch.
	labels, _ := a.PodLifecycle.InspectLabels(name)

	ident, hasID := containers.ParseLabels(labels)

	// Clear the freeze annotation first so the upcoming
	// reconcile doesn't immediately re-skip the slot.
	cleared := false

	if hasID && ident.ReplicaID != "" {
		current, _ := a.Store.GetFrozenReplicaIDs(r.Context(), Kind(ident.Kind), ident.Scope, ident.Name)

		updated := removeReplicaID(current, ident.ReplicaID)

		if len(updated) != len(current) {
			if err := a.Store.SetFrozenReplicaIDs(r.Context(), Kind(ident.Kind), ident.Scope, ident.Name, updated); err != nil {
				writeErr(w, http.StatusInternalServerError, fmt.Errorf("clear frozen replica: %w", err))
				return
			}

			cleared = true
		}
	}

	// Recreate-via-reconcile path for managed pods. Plain
	// docker-start fallback for orphans / legacy.
	if !hasID {
		if err := a.PodLifecycle.Start(name); err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("start %s: %w", name, err))
			return
		}

		writeJSON(w, http.StatusOK, envelope{
			Status: "ok",
			Data: map[string]any{
				"name":      name,
				"recreated": false,
				"unfroze":   cleared,
			},
		})

		return
	}

	// Remove the stopped container so the reconciler sees an
	// empty slot. Idempotent against running / missing containers
	// at the docker layer (docker.RemoveContainer's `force=true`
	// stops + removes in one shot).
	if err := a.PodLifecycle.Remove(name); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("remove stale container %s: %w", name, err))
		return
	}

	// Re-fire the manifest's reconcile by re-Putting it. Same
	// content, new revision → watch event fires → handler runs
	// the apply path → ensureOrdinalsUp / ensureReplicaCount
	// detects the missing slot → spawns a fresh container with
	// current env. (We can't avoid the round-trip via etcd here:
	// the watcher is the only source of reconcile events.)
	manifest, err := a.Store.Get(r.Context(), Kind(ident.Kind), ident.Scope, ident.Name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("read manifest %s/%s/%s: %w", ident.Kind, ident.Scope, ident.Name, err))
		return
	}

	if manifest == nil {
		// Pod was managed but its manifest is gone — operator
		// must have run `vd delete` between freeze and start.
		// The slot is removed, no spawn target exists. Surface
		// it; operator decides whether to re-apply.
		writeErr(w, http.StatusGone, fmt.Errorf("manifest %s/%s/%s no longer exists; container removed but no spawn target — `vd apply` first", ident.Kind, ident.Scope, ident.Name))
		return
	}

	if _, err := a.Store.Put(r.Context(), manifest); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("re-fire reconcile: %w", err))
		return
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"name":      name,
			"recreated": true,
			"unfroze":   cleared,
		},
	})
}

// addReplicaID returns the frozen list with `id` added, deduped
// and sorted. Sort is for deterministic etcd writes — same set
// of replicas always serialises identically.
func addReplicaID(existing []string, id string) []string {
	for _, e := range existing {
		if e == id {
			// Already in list — return a deterministic copy
			// instead of mutating the caller's slice.
			out := append([]string(nil), existing...)
			sort.Strings(out)

			return out
		}
	}

	out := append([]string(nil), existing...)
	out = append(out, id)
	sort.Strings(out)

	return out
}

// removeReplicaID returns the frozen list with every occurrence
// of `id` removed. Length comparison vs the input lets callers
// detect the no-op cheaply.
func removeReplicaID(existing []string, id string) []string {
	out := make([]string, 0, len(existing))
	for _, e := range existing {
		if e == id {
			continue
		}

		out = append(out, e)
	}

	return out
}

// handlePlugins lists plugins currently installed under PluginsRoot.
// Plugins that fail to load are reported as errors alongside the list —
// the controller does not hide a broken plugin from the operator.
func (a *API) handlePlugins(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))

		return
	}

	if a.PluginsRoot == "" {
		writeJSON(w, http.StatusOK, envelope{Status: "ok", Data: []any{}})
		return
	}

	loaded, loadErrs := plugins.LoadAll(a.PluginsRoot)

	manifests := make([]plugin.Manifest, 0, len(loaded))
	for _, p := range loaded {
		m := p.Manifest
		m.InstallError = p.InstallError()

		manifests = append(manifests, m)
	}

	errs := make([]string, 0, len(loadErrs))
	for _, e := range loadErrs {
		errs = append(errs, e.Error())
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"plugins": manifests,
			"errors":  errs,
		},
	})
}

// handlePluginInstall materialises a plugin from the given source (local
// path or git URL). Body: {"source": "owner/repo"} or {"source": "/path"}.
func (a *API) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	if a.PluginsRoot == "" {
		writeErr(w, http.StatusNotFound, fmt.Errorf("plugin system not configured"))
		return
	}

	var req struct {
		Source  string `json:"source"`
		Version string `json:"version,omitempty"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("decode body: %w", err))
		return
	}

	if strings.TrimSpace(req.Source) == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("source is required"))
		return
	}

	inst := a.pluginInstaller()

	loaded, err := inst.Install(r.Context(), req.Source, req.Version)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	if a.OnPluginInstalled != nil {
		a.OnPluginInstalled(loaded.Manifest.Name)
	}

	writeJSON(w, http.StatusOK, envelope{Status: "ok", Data: loaded.Manifest})
}

// pluginInstaller builds the Installer every install/remove path shares,
// so each hook gets the same environment — VOODU_CONTROLLER_URL included,
// which a builtin plugin's hook needs to apply its own resource.
func (a *API) pluginInstaller() *plugins.Installer {
	return &plugins.Installer{Root: a.PluginsRoot, ControllerURL: a.ControllerURL}
}

// handlePluginRemove deletes the plugin directory. 404 if the plugin
// isn't installed; the DELETE is otherwise idempotent.
func (a *API) handlePluginRemove(w http.ResponseWriter, r *http.Request) {
	if a.PluginsRoot == "" {
		writeErr(w, http.StatusNotFound, fmt.Errorf("plugin system not configured"))
		return
	}

	name := r.PathValue("name")
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("plugin name is required"))
		return
	}

	inst := a.pluginInstaller()

	ok, err := inst.Remove(r.Context(), name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("plugin %q not installed", name))
		return
	}

	writeJSON(w, http.StatusOK, envelope{Status: "ok"})
}

// handleJobRun executes a previously-applied job synchronously and
// returns the run record (run id, exit code, duration). Two query
// parameters drive it:
//
//	?scope=<scope>&name=<name>
//
// `scope` may be omitted when only one job in the store carries the
// requested name; we resolve it via resolveScope, the same disambiguator
// the delete path uses. Body is unused — the spec to run comes from
// the persisted manifest, not the request — so the call is a plain
// POST with no payload.
//
// Synchronous on purpose (M3): the connection stays open until the job
// completes. Long-running jobs benefit from a kick-off + poll shape
// (M5+) but the migration / one-shot script use cases this kind
// targets fit in a single round-trip.
func (a *API) handleJobRun(w http.ResponseWriter, r *http.Request) {
	if a.Jobs == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("job runner not configured"))
		return
	}

	name := strings.TrimSpace(r.URL.Query().Get("name"))
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))

	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("name is required"))
		return
	}

	if scope == "" {
		resolved, err := resolveScope(r.Context(), a.Store, KindJob, name)
		if err != nil {
			if errors.Is(err, errScopeNotFound) {
				writeErr(w, http.StatusNotFound, err)
				return
			}

			writeErr(w, http.StatusBadRequest, err)
			return
		}

		scope = resolved
	}

	run, err := a.Jobs.RunOnce(r.Context(), scope, name)
	if err != nil {
		// The runner already wrote the failure into status. Return the
		// run record alongside the error so the CLI can render exit
		// code + duration even when the response is a 500.
		writeJSON(w, http.StatusInternalServerError, envelope{
			Status: "error",
			Error:  err.Error(),
			Data:   run,
		})

		return
	}

	writeJSON(w, http.StatusOK, envelope{Status: "ok", Data: run})
}

// handlePodExec runs a command inside a running container —
// kubectl-exec-style streaming. Uses HTTP hijack to take over the
// raw connection because the chunked-transfer model behind a normal
// http.ResponseWriter doesn't carry stdin (data only flows server →
// client). Hijack gives us the underlying TCP/TLS conn, and we can
// run a bidirectional stream over it.
//
//	POST /pods/{name}/exec?tty=&interactive=&user=&workdir=
//
// Body: JSON `{"command": ["/bin/sh", "-c", "ls"]}` — the command
// to exec. Empty/missing command → 400.
//
// Wire protocol: after the handshake (HTTP 101 Switching Protocols),
// the connection becomes a raw bidi stream. Client → server payload
// is the child's stdin; server → client is multiplexed
// stdout+stderr (TTY mode merges them, non-TTY keeps stdout only —
// stderr is dropped to keep the wire simple, since 99% of exec
// targets are interactive shells where the distinction doesn't
// matter).
//
// Exit code is communicated via the connection close: clean close
// = 0, otherwise the child's exit code is logged server-side and
// the close happens after stdout drains. The CLI can probe by
// observing the close, or rely on the underlying shell exit.
func (a *API) handlePodExec(w http.ResponseWriter, r *http.Request) {
	if a.Execer == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("exec not configured"))
		return
	}

	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("pod name is required"))
		return
	}

	if strings.ContainsAny(name, "/ \t\n") || strings.HasPrefix(name, ".") {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("invalid pod name: %q", name))
		return
	}

	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	var req struct {
		Command []string `json:"command"`
		Env     []string `json:"env,omitempty"`
	}

	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("decode body: %w", err))
		return
	}

	if len(req.Command) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("command is required"))
		return
	}

	q := r.URL.Query()
	tty := q.Get("tty") == "true"
	interactive := q.Get("interactive") == "true"
	workdir := strings.TrimSpace(q.Get("workdir"))
	user := strings.TrimSpace(q.Get("user"))

	// Window size for PTY allocation. Best-effort: malformed values
	// just default to zero, in which case the kernel picks the pty's
	// default (24x80). Cols/Rows are uint16 in the kernel; clamp on
	// parse to avoid surprising overflows.
	cols := parseUint16Query(q.Get("cols"))
	rows := parseUint16Query(q.Get("rows"))

	// Hijack the connection so we can stream stdin/stdout bidirectionally.
	// Without hijack the response writer can only push bytes one-way; the
	// client's stdin would be stuck in the request body which Go's HTTP
	// stack closes once the handler returns.
	//
	// Hijack BEFORE writing headers — that's the canonical pattern. Go's
	// net/http buffers the response writer in a way that interleaves
	// awkwardly with raw conn writes; hijacking first gives us full
	// ownership and we craft the response status line manually.
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("hijack not supported"))
		return
	}

	conn, brw, err := hijacker.Hijack()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("hijack: %w", err))
		return
	}

	defer conn.Close()

	// Manually write the HTTP/1.1 response head. Connection: close so
	// the client knows the body is close-delimited; X-Voodu-Container
	// echoes back the resolved target for the operator to confirm.
	statusLine := "HTTP/1.1 200 OK\r\n" +
		"Content-Type: application/octet-stream\r\n" +
		"X-Voodu-Container: " + name + "\r\n" +
		"Connection: close\r\n" +
		"\r\n"

	if _, err := brw.Writer.WriteString(statusLine); err != nil {
		return
	}

	if err := brw.Writer.Flush(); err != nil {
		return
	}

	opts := ExecOptions{
		TTY:         tty,
		Interactive: interactive,
		WorkingDir:  workdir,
		User:        user,
		Env:         req.Env,
		Cols:        cols,
		Rows:        rows,
		Stdin:       conn,
		Stdout:      conn,
		Stderr:      conn,
	}

	// Block until docker exec exits; the connection close signals
	// completion to the client. Exit code is logged but not propagated
	// over the wire today — the CLI relies on the spawned shell's own
	// exit semantics. A future protocol version could prefix a status
	// frame, but for `vd exec -- bash` the current shape is enough.
	_, _ = a.Execer.Exec(name, req.Command, opts)
}

// handleConfig is the multi-method dispatcher for /config — the
// CRUD surface for env vars stored in etcd. Replaces the old
// filesystem-based secrets.* path so an operator can `vd config
// set FOO=bar` from their dev Mac without SSHing into the server.
//
// GET    /config?scope=&name=               list keys (merged scope+app)
// GET    /config?scope=&name=&key=KEY        single value
// POST   /config?scope=&name=                patch keys (body: {KEY: VAL, ...})
// DELETE /config?scope=&name=&key=KEY        unset one key
//
// Scope is required for all operations. name is optional — when
// omitted, ops target the scope-level bucket (shared env across
// resources in scope). On GET/list with name set, the response is
// the MERGED config (scope-level + app-level overrides), since
// that's what the operator usually wants to inspect ("what env
// will my container see?"). Set ?merge=false to get only the
// app-specific bucket.
//
// Auto-restart: a successful POST or DELETE re-emits Apply events
// for every resource the change affects, which the reconciler
// picks up and restarts (Recreate). Operators can opt out with
// ?restart=false on the request.
func (a *API) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.configGet(w, r)
	case http.MethodPost:
		a.configPost(w, r)
	case http.MethodDelete:
		a.configDelete(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s not allowed", r.Method))
	}
}

func (a *API) configGet(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	key := strings.TrimSpace(r.URL.Query().Get("key"))

	if scope == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("scope is required"))
		return
	}

	merge := r.URL.Query().Get("merge") != "false"

	var (
		vars map[string]string
		err  error
	)

	if name != "" && merge {
		vars, err = a.Store.ResolveConfig(r.Context(), scope, name)
	} else {
		vars, err = a.Store.GetConfig(r.Context(), scope, name)
	}

	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// ?values=false — the values never leave this box.
	//
	// A MODE OF THE ENDPOINT, not a mode of a screen. A console that fetched
	// the values and merely declined to draw them would have already carried
	// them across the internet and into a browser's network panel; the value
	// would be exposed and the masking would be decoration. Answered here,
	// there is nothing to expose.
	//
	// Applies to a single-key read too. `?key=X&values=false` is a strange
	// request, and answering it with the value would make "values=false" a
	// suggestion.
	if r.URL.Query().Get("values") == "false" {
		writeRedactedConfig(w, vars, key)

		return
	}

	if key != "" {
		v, ok := vars[key]
		if !ok {
			writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not set", key))
			return
		}

		writeJSON(w, http.StatusOK, envelope{
			Status: "ok",
			Data:   map[string]string{key: v},
		})

		return
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   map[string]any{"vars": vars},
	})
}

// writeRedactedConfig answers a `?values=false` read.
//
// A DIFFERENT SHAPE, not the same shape with the values blanked, and that is
// the safety property rather than a style choice. A caller that reads a
// redacted response and writes it back — the obvious edit-then-save round trip
// — would set every variable to the empty string and wipe the bucket. `vars`
// is absent, so that code cannot be written by accident.
//
// The digest is the same one the activity trail records. It answers the only
// question a value would that the key does not: did staging and production
// drift, or is it the same string in both. Six bytes is enough to notice a
// difference and not enough to attack a value with.
func writeRedactedConfig(w http.ResponseWriter, vars map[string]string, key string) {
	if key != "" {
		v, ok := vars[key]
		if !ok {
			writeErr(w, http.StatusNotFound, fmt.Errorf("key %q not set", key))

			return
		}

		writeJSON(w, http.StatusOK, envelope{
			Status: "ok",
			Data: map[string]any{
				"redacted": true,
				"keys":     []redactedKey{{Key: key, ValueDigest: activity.DigestValue(v)}},
			},
		})

		return
	}

	names := make([]string, 0, len(vars))
	for k := range vars {
		names = append(names, k)
	}

	// Sorted, because a map iterates at random and a screen whose rows
	// reshuffle on every refresh is a screen nobody can read down.
	sort.Strings(names)

	keys := make([]redactedKey, 0, len(names))
	for _, k := range names {
		keys = append(keys, redactedKey{Key: k, ValueDigest: activity.DigestValue(vars[k])})
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data:   map[string]any{"redacted": true, "keys": keys},
	})
}

// redactedKey is one variable, named and fingerprinted, never valued.
type redactedKey struct {
	Key         string `json:"key"`
	ValueDigest string `json:"value_digest"`
}

func (a *API) configPost(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))

	if scope == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("scope is required"))
		return
	}

	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	var payload map[string]string
	if err := json.Unmarshal(body, &payload); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("decode body: %w", err))
		return
	}

	if len(payload) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("body must be a non-empty {KEY: VALUE} object"))
		return
	}

	if err := a.Store.PatchConfig(r.Context(), scope, name, payload); err != nil {
		a.recordConfigChange(r, activity.ActionConfigSet, scope, name, payload, err)

		writeErr(w, http.StatusInternalServerError, err)

		return
	}

	// Recorded only from here down, where the store write actually happened.
	// The 400s above rejected the request before touching config, and a row
	// saying a key changed when nothing did would be worse than no row.
	a.recordConfigChange(r, activity.ActionConfigSet, scope, name, payload, nil)

	// Materialize the bucket as a .env file on disk so resources
	// referencing it via `env_from = ["<scope>/<name>"]` find a
	// file at the canonical path. Without this step, virtual buckets
	// created exclusively via `vd config set` (no companion
	// deployment / statefulset / job apply ever touching the same
	// (scope, name) pair) would live ONLY in etcd — and the
	// env_from resolver's os.Stat would fail.
	a.materializeBucketEnvFile(r.Context(), scope, name)

	a.maybeRestartAffected(r, scope, name)

	writeJSON(w, http.StatusOK, envelope{Status: "ok"})
}

func (a *API) configDelete(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if scope == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("scope is required"))
		return
	}

	// `keys` (comma-separated) or `key` (one).
	//
	// Both, and not just the plural, because of version skew: a new CLI
	// unsetting one key keeps using `key` and works against any controller.
	// Only a MULTI-key unset sends `keys`, which an older controller rejects
	// with "key is required" — loud, and the operator updates. The alternative
	// (repeating `key=`) would have an old controller silently delete the
	// first and drop the rest, which is the failure mode worth paying to
	// avoid.
	keys := configDeleteKeys(r)

	if len(keys) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("key is required for DELETE"))
		return
	}

	// One line for the whole command, not one per key: `vd config unset A B C`
	// is a single thing the operator did.
	touched := make(map[string]string, len(keys))

	for _, key := range keys {
		touched[key] = ""

		if _, err := a.Store.DeleteConfigKey(r.Context(), scope, name, key); err != nil {
			a.recordConfigChange(r, activity.ActionConfigDelete, scope, name, touched, err)

			writeErr(w, http.StatusInternalServerError, err)

			return
		}
	}

	a.recordConfigChange(r, activity.ActionConfigDelete, scope, name, touched, nil)

	// Re-materialize after the delete so the on-disk .env mirrors
	// the etcd bucket state (the deleted key is now absent). Without
	// this, env_from'd containers would still read the stale value
	// from a never-updated file.
	a.materializeBucketEnvFile(r.Context(), scope, name)

	a.maybeRestartAffected(r, scope, name)

	writeJSON(w, http.StatusOK, envelope{Status: "ok"})
}

// materializeBucketEnvFile writes the current state of the
// (scope, name) config bucket to /opt/voodu/apps/<scope-name>/shared/.env
// using the same secrets.Replace path the deployment / statefulset /
// job handlers use during reconcile. Idempotent: if the file's
// content already matches the bucket, secrets.Replace is a no-op on
// disk (it diffs before writing).
//
// Called from configPost / configDelete so the .env mirror stays in
// sync with the etcd source of truth even when no companion manifest
// of the same (scope, name) has been applied — the "virtual bucket"
// pattern shared-config-style: `vd config aws/cli set ...` then
// `env_from = ["aws/cli"]` from any deployment.
//
// name == "" is a scope-level config (merge base across all apps in
// the scope). Those have no single .env target on disk, so we skip;
// the per-resource WriteEnv path picks up scope merges at apply time.
//
// Best-effort: a write failure is logged but does NOT fail the HTTP
// request — the etcd write already succeeded; the .env mirror is a
// derived artifact. Next configPost / configDelete or any apply of a
// companion deployment will retry the materialization.
func (a *API) materializeBucketEnvFile(ctx context.Context, scope, name string) {
	if name == "" {
		return
	}

	vars, err := a.Store.GetConfig(ctx, scope, name)
	if err != nil {
		log.Printf("config: read bucket %s/%s failed (env file NOT materialized): %v", scope, name, err)
		return
	}

	// Convert map → sorted pairs for deterministic on-disk content.
	// secrets.Replace's atomic-write semantics + identical sorted
	// input mean the file's content hash is stable across writes —
	// inotify-style watchers downstream don't see spurious churn.
	pairs := make([]string, 0, len(vars))

	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		pairs = append(pairs, k+"="+vars[k])
	}

	app := AppID(scope, name)

	if _, err := secrets.Replace(app, pairs); err != nil {
		log.Printf("config: materialize env file for %s/%s failed: %v", scope, name, err)
	}
}

// maybeRestartAffected re-emits Apply events for every container-
// producing manifest the config change touches. When name is set,
// only that resource. When name is empty (scope-level), every
// deployment / statefulset / job / cronjob in the scope. The
// reconciler's existing change detection handles the "no actual env
// changed → no-op" case so it's safe to over-trigger.
//
// Statefulset is in the list because plugins (voodu-redis at
// minimum) emit `config_set` actions that must propagate into the
// running pods — REDIS_PASSWORD on first apply, REDIS_MASTER_ORDINAL
// on `vd redis:failover`. Leaving statefulset out of this fan-out
// means failover writes the bucket but never restarts the pods,
// stranding the cluster on the old role assignment until the
// operator runs a manual `vd restart`.
//
// The ?restart=false query param turns this off — useful when the
// operator wants to batch multiple set/unset calls and only restart
// once at the end.
func (a *API) maybeRestartAffected(r *http.Request, scope, name string) {
	if r.URL.Query().Get("restart") == "false" {
		return
	}

	if a.Store == nil {
		return
	}

	ctx := r.Context()

	kinds := []Kind{KindDeployment, KindStatefulset, KindJob, KindCronJob}

	for _, kind := range kinds {
		mans, err := a.Store.ListByScope(ctx, kind, scope)
		if err != nil {
			continue
		}

		for _, m := range mans {
			if name != "" && m.Name != name {
				continue
			}

			// Re-Put the manifest unchanged to fire a watch event.
			// The reconciler will see PUT, fetch fresh config, and
			// Recreate when env actually differs.
			_, _ = a.Store.Put(ctx, m)
		}
	}
}

// parseUint16Query is a forgiving uint16 parser for query params:
// blank or malformed values return 0 (which the pty path treats as
// "use the kernel default"), valid integers clamp to uint16's range
// before returning. Wider values (negative, >65535) silently fall
// to zero — callers that care about validation should do their own.
func parseUint16Query(s string) uint16 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}

	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 65535 {
		return 0
	}

	return uint16(n)
}

// handleRestart triggers a rolling restart of a deployment's
// replicas without requiring a manifest edit. Common after running
// migrations / config rotation / image rebuild — the spec didn't
// drift, but the operator wants the running processes refreshed.
//
//	POST /restart?kind=deployment&scope=<scope>&name=<name>
//
// Only `kind=deployment` is supported today: jobs and cronjobs are
// transient by design (you re-trigger them via /jobs/run /
// /cronjobs/run), and databases / ingress are plugin-managed in a
// way that doesn't fit the rolling-replace model.
//
// Synchronous: the call blocks until every replica has been
// replaced (slotRolloutPause between, ~2s default). Returns the
// per-replica progress in the response data so a future CLI render
// can show "1/3 replaced, 2/3...". For now the body is just a
// status envelope.
func (a *API) handleRestart(w http.ResponseWriter, r *http.Request) {
	kindStr := strings.TrimSpace(r.URL.Query().Get("kind"))
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))

	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("name is required"))
		return
	}

	// Auto-detect kind when not specified — operator types
	// `vd restart clowk-lp/redis` and shouldn't have to know
	// whether redis is backed by a deployment or a statefulset.
	// Probe both restartable kinds at (scope, name); exactly one
	// match advances, zero matches 404, more than one (rare:
	// deployment + statefulset under same scope/name, or scope
	// omitted with name appearing in multiple scopes) demands
	// disambiguation via -k or scope/name.
	//
	// Skipped when operator explicitly passed kind — they own the
	// dispatch and we trust their input verbatim.
	var (
		kind Kind
		err  error
	)

	if kindStr == "" {
		var resolvedScope string

		kind, resolvedScope, err = autoDetectRestartable(r.Context(), a.Store, scope, name)
		if err != nil {
			writeErr(w, restartLookupStatus(err), err)
			return
		}

		// autoDetect resolves both kind AND scope as part of
		// finding the unique match — short-circuit the later
		// resolveScope call.
		scope = resolvedScope
	} else {
		kind, err = ParseKind(kindStr)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}

	type restartFn func(ctx context.Context, scope, name string) error

	var fn restartFn

	switch kind {
	case KindDeployment:
		if a.Deployments == nil {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("deployment restart not configured"))
			return
		}

		fn = a.Deployments.Restart

	case KindStatefulset:
		if a.Statefulsets == nil {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("statefulset restart not configured"))
			return
		}

		fn = a.Statefulsets.Restart

	default:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("restart not supported for kind %q (deployment, statefulset)", kind))
		return
	}

	if scope == "" {
		resolved, err := resolveScope(r.Context(), a.Store, kind, name)
		if err != nil {
			if errors.Is(err, errScopeNotFound) {
				writeErr(w, http.StatusNotFound, err)
				return
			}

			writeErr(w, http.StatusBadRequest, err)
			return
		}

		scope = resolved
	}

	// Activity: paired, like apply. A rolling restart of a multi-replica
	// deployment is the other action long enough for "in flight" to be a
	// state an operator wants to see on the screen.
	//
	// Placed after scope resolution so the `started` line already names the
	// right resource — a started row pointing at an unresolved scope would
	// be the row nobody can filter for.
	w, act := a.beginActivity(w, r, true, activity.Record{
		Action: activity.ActionRestart,
		Kind:   string(kind),
		Scope:  scope,
		Name:   name,
	})

	defer act.Finish()

	// `vd restart` is the operator's explicit "rebuild everything
	// in this resource" command. Frozen replicas (parked via
	// `vd stop --freeze`) are cleared so the rolling-restart that
	// follows recreates them too — otherwise the operator's
	// natural recovery path ("just restart it") leaves the frozen
	// pod behind, surprising them.
	//
	// Internal reconcile triggers (config_set fan-out, env-change,
	// failover) still respect the freeze: they go through
	// Store.Put without touching this annotation. The split keeps
	// "operator says restart" loud and "platform says reconcile"
	// quiet — frozen pods stay parked unless the operator
	// explicitly asks for them back.
	cleared, _ := a.Store.GetFrozenReplicaIDs(r.Context(), kind, scope, name)

	if len(cleared) > 0 {
		if err := a.Store.DeleteFrozenReplicaIDs(r.Context(), kind, scope, name); err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("clear frozen replicas: %w", err))
			return
		}
	}

	if err := fn(r.Context(), scope, name); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"scope":   scope,
			"name":    name,
			"kind":    string(kind),
			"unfroze": cleared,
		},
	})
}

// errRestartAmbiguous is returned by autoDetectRestartable when
// the (scope, name) ref matches more than one restartable
// resource — typically a deployment AND a statefulset under the
// same scope+name, or the same name appearing in multiple
// scopes when scope was omitted. Distinct from errScopeNotFound
// so the HTTP layer can return 400 (operator must disambiguate)
// vs 404 (operator typo'd).
var errRestartAmbiguous = errors.New("ambiguous restart target — pass -k <kind> or use full scope/name")

// autoDetectRestartable resolves (kind, scope) for `vd restart
// <ref>` when one or both are unspecified. Probes the two
// restartable kinds (deployment, statefulset) and looks for
// exactly one (kind, scope) match where m.Name == name.
//
// Operator-provided scope narrows the search: only that scope
// is checked. Empty scope scans all scopes — useful when the
// CLI gets a bare name like `vd restart redis` and the
// platform should figure out where it lives.
//
// Errors:
//
//   - errScopeNotFound when no kind has a manifest matching the
//     ref. Maps to 404.
//   - errRestartAmbiguous when multiple matches found. Maps to
//     400 — operator must add -k or qualify the scope.
//   - any underlying store error bubbles up as 500.
//
// On success, returns the unique match's kind and scope —
// callers can skip the legacy resolveScope step that handles
// scope-only resolution for a known kind.
func autoDetectRestartable(ctx context.Context, store Store, scope, name string) (Kind, string, error) {
	candidates := []Kind{KindDeployment, KindStatefulset}

	type match struct {
		kind  Kind
		scope string
	}

	var matches []match

	for _, k := range candidates {
		if scope != "" {
			m, err := store.Get(ctx, k, scope, name)
			if err != nil {
				return "", "", fmt.Errorf("lookup %s/%s/%s: %w", k, scope, name, err)
			}

			if m != nil {
				matches = append(matches, match{k, scope})
			}

			continue
		}

		// scope unknown — scan every manifest of this kind for
		// a name match. Fan-out is bounded by the kind's
		// manifest count, which is small even on large clusters.
		list, err := store.List(ctx, k)
		if err != nil {
			return "", "", fmt.Errorf("list %s: %w", k, err)
		}

		for _, m := range list {
			if m == nil || m.Name != name {
				continue
			}

			matches = append(matches, match{k, m.Scope})
		}
	}

	switch len(matches) {
	case 0:
		// Reuse errScopeNotFound's sentinel so the existing
		// 404-mapping shared with the explicit-kind path stays
		// consistent. The wrapped message names the ref the
		// operator typed so they see what didn't match.
		return "", "", fmt.Errorf("%w: no deployment or statefulset for %s", errScopeNotFound, formatRestartRef(scope, name))

	case 1:
		return matches[0].kind, matches[0].scope, nil

	default:
		// Build a one-line summary of every match so the
		// disambiguation message is actionable. "ambiguous: X,
		// Y, Z" beats "ambiguous: 3 candidates" by every UX
		// measure.
		summary := make([]string, 0, len(matches))
		for _, m := range matches {
			summary = append(summary, fmt.Sprintf("%s/%s/%s", m.kind, m.scope, name))
		}

		return "", "", fmt.Errorf("%w: matches %s", errRestartAmbiguous, strings.Join(summary, ", "))
	}
}

// formatRestartRef renders the operator-typed reference for
// error messages. Bare names show as "name"; scoped refs show
// as "scope/name".
func formatRestartRef(scope, name string) string {
	if scope == "" {
		return name
	}

	return scope + "/" + name
}

// restartLookupStatus picks the right HTTP code for an error
// returned by autoDetectRestartable. 404 for "not found", 400
// for "ambiguous", 500 for unexpected store failures. Keeping
// the mapping in one place stops the handler body from
// branching on three errors.is checks inline.
func restartLookupStatus(err error) int {
	switch {
	case errors.Is(err, errScopeNotFound):
		return http.StatusNotFound
	case errors.Is(err, errRestartAmbiguous):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

// handleReleaseRun manually triggers the release-phase command(s)
// for a deployment. Same flow as the apply-time auto-trigger but
// invoked imperatively so the operator can re-run a fix without
// editing the manifest.
//
//	POST /releases/run?scope=&name=
//
// Response: text/plain streamed in real-time. The release
// container's stdout+stderr flows through the response body as
// the migration runs, with marker lines (-----> Release X: command,
// -----> Release X failed in command, etc.) bracketing each phase.
// CI runners see the migration logs flow live; operator running
// interactively sees them too. Markers share the `----->` prefix the
// rest of the apply pipeline uses so the CLI's stream filter can
// render them as spinner steps.
//
// Always 200 — failure is communicated via the trailing marker
// line ("-----> Release X failed in command (exit 42)") so the CLI
// can read the body verbatim and decide on exit code at the end.
func (a *API) handleReleaseRun(w http.ResponseWriter, r *http.Request) {
	// Release-phase commands are deployment-only — statefulsets
	// don't carry a release block. resolveScope walks the
	// deployments tree to find an unambiguous bare-name target.
	scope, name, err := a.releaseTarget(r, KindDeployment)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	if a.Deployments == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("release runner not configured"))
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Voodu-Scope", scope)
	w.Header().Set("X-Voodu-Name", name)
	w.WriteHeader(http.StatusOK)

	// Wrap the response writer in a flusher so each line reaches
	// the client immediately rather than sitting in the chunked-
	// transfer buffer. Without this, CI would see the entire
	// migration output in one burst at the end.
	flushed := newFlushingWriter(w)

	if err := a.Deployments.Release(r.Context(), scope, name, flushed); err != nil {
		// Trailing line so the CLI can detect failure even though
		// status is already 200 by now. The Release method's
		// internal output already wrote a "-----> Release X failed"
		// marker; this is a fallback for errors that happen
		// outside the release runner (manifest read failure, etc.).
		// The "failed" keyword is what the CLI greps for to set
		// its exit code.
		fmt.Fprintf(flushed, "-----> Release failed: %v\n", err)
	}
}

// flushingWriter wraps an http.ResponseWriter so every Write
// triggers an immediate Flush — needed for real-time log streaming
// over chunked transfer encoding. Without this, Go's net/http
// buffers writes until the response handler returns, defeating the
// streaming UX entirely.
type flushingWriter struct {
	w http.ResponseWriter
	f http.Flusher
}

func newFlushingWriter(w http.ResponseWriter) *flushingWriter {
	flusher, _ := w.(http.Flusher)

	return &flushingWriter{w: w, f: flusher}
}

func (fw *flushingWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)

	if fw.f != nil {
		fw.f.Flush()
	}

	return n, err
}

// handleRollback re-applies a specific past release's spec to the
// deployment. Heroku-style: operator picks the release ID
// (`vd rollback web 1ksdtcj7e`) and voodu re-Puts that snapshot
// into etcd, triggering a normal recreate flow. Migration doesn't
// re-run because the target's hash already has a Succeeded record.
//
//	POST /rollback?scope=&name=&release_id=
//
// release_id="" (or omitted): rollback to the release immediately
// before the current. Otherwise: exact target. Errors when the
// target doesn't exist or isn't a Succeeded release.
//
// Top-level /rollback (not /releases/rollback) because rollback
// is its own verb conceptually — the release is the snapshot;
// rollback is "go back to that snapshot". Different concerns.
func (a *API) handleRollback(w http.ResponseWriter, r *http.Request) {
	kindStr := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kindStr == "" {
		kindStr = string(KindDeployment)
	}

	kind, err := ParseKind(kindStr)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	scope, name, err := a.releaseTarget(r, kind)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	type rollbackFn func(ctx context.Context, scope, name, targetID string) (string, error)

	var fn rollbackFn

	switch kind {
	case KindDeployment:
		if a.Deployments == nil {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("deployment rollback not configured"))
			return
		}

		fn = a.Deployments.Rollback

	case KindStatefulset:
		if a.Statefulsets == nil {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("statefulset rollback not configured"))
			return
		}

		fn = a.Statefulsets.Rollback

	default:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("rollback not supported for kind %q", kind))
		return
	}

	targetID := strings.TrimSpace(r.URL.Query().Get("release_id"))

	// Activity: a rollback reports as instantaneous (one `done`). It does
	// real work, but the handler is synchronous and the operator is not
	// watching an "in flight" state — the call returns when it is over.
	//
	// ReleaseID is the NEW release the rollback produced, which is the row
	// that joins this line to the ReleaseRecord history. The release it was
	// rolled back TO is in the response, not in the trail: the trail records
	// what happened, and what happened is that a new release was created.
	w, act := a.beginActivity(w, r, false, activity.Record{
		Action: activity.ActionRollback,
		Kind:   string(kind),
		Scope:  scope,
		Name:   name,
	})

	defer act.Finish()

	newID, err := fn(r.Context(), scope, name, targetID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	act.Record.ReleaseID = newID

	writeJSON(w, http.StatusOK, envelope{
		Status: "ok",
		Data: map[string]any{
			"scope":          scope,
			"name":           name,
			"kind":           string(kind),
			"rolled_back_to": targetID,
			"new_release":    newID,
		},
	})
}

// releaseTarget pulls and validates scope/name from query params,
// resolving an unambiguous bare name when scope is omitted. Shared
// helper because /releases/run and /rollback both need the same
// shape — kind selects which manifest tree resolveScope walks.
func (a *API) releaseTarget(r *http.Request, kind Kind) (string, string, error) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))

	if name == "" {
		return "", "", fmt.Errorf("name is required")
	}

	if scope == "" {
		resolved, err := resolveScope(r.Context(), a.Store, kind, name)
		if err != nil {
			return "", "", err
		}

		scope = resolved
	}

	return scope, name, nil
}

// handleCronJobRun forces an immediate execution of a previously-
// applied cronjob, bypassing the scheduler. Mirror shape of
// handleJobRun: synchronous, returns the run record alongside any
// error so the CLI can render exit code + duration.
//
//	POST /cronjobs/run?scope=<scope>&name=<name>
//
// Use case: an operator just shipped a fix to a cronjob and wants to
// verify it works before waiting for the next scheduled tick. The
// scheduler's normal cadence is unaffected — this just triggers one
// extra run synchronously.
func (a *API) handleCronJobRun(w http.ResponseWriter, r *http.Request) {
	if a.CronJobs == nil {
		writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("cronjob runner not configured"))
		return
	}

	name := strings.TrimSpace(r.URL.Query().Get("name"))
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))

	if name == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("name is required"))
		return
	}

	if scope == "" {
		resolved, err := resolveScope(r.Context(), a.Store, KindCronJob, name)
		if err != nil {
			if errors.Is(err, errScopeNotFound) {
				writeErr(w, http.StatusNotFound, err)
				return
			}

			writeErr(w, http.StatusBadRequest, err)
			return
		}

		scope = resolved
	}

	run, err := a.CronJobs.Tick(r.Context(), scope, name)
	if err != nil {
		// Same as job run: status carries the failure already, return
		// the run record alongside the error so the CLI's --output
		// can render exit code + duration.
		writeJSON(w, http.StatusInternalServerError, envelope{
			Status: "error",
			Error:  err.Error(),
			Data:   run,
		})

		return
	}

	writeJSON(w, http.StatusOK, envelope{Status: "ok", Data: run})
}

// decodeManifests accepts either a single-object or array-of-objects body.
func decodeManifests(body []byte) ([]*Manifest, error) {
	trimmed := strings.TrimSpace(string(body))

	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty body")
	}

	if trimmed[0] == '[' {
		var list []*Manifest
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, fmt.Errorf("decode manifest array: %w", err)
		}

		return list, nil
	}

	var single Manifest
	if err := json.Unmarshal(body, &single); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}

	return []*Manifest{&single}, nil
}

func readBody(r *http.Request) ([]byte, error) {
	const maxBody = 1 << 20

	return io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBody))
}
