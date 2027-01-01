package controller

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.voodu.clowk.in/internal/activity"
	"go.voodu.clowk.in/internal/docker"
	"go.voodu.clowk.in/internal/envfile"
	"go.voodu.clowk.in/internal/metrics"
	"go.voodu.clowk.in/internal/paths"
	"go.voodu.clowk.in/internal/plugins"
	"go.voodu.clowk.in/internal/secrets"
	"go.voodu.clowk.in/internal/systemstats"
)

// Config is everything the controller needs to start. All fields have
// working defaults except DataDir, which must point at the etcd state
// directory (normally /opt/voodu/state).
type Config struct {
	DataDir      string
	HTTPAddr     string // 127.0.0.1:8686 — orchestration plane (CLI via SSH)
	EtcdClient   string // http://127.0.0.1:2379
	EtcdPeer     string // http://127.0.0.1:2380
	NodeName     string // voodu-0
	PluginsRoot  string // /opt/voodu/plugins
	Version      string
	Logger       *log.Logger
	QuietEtcd    bool
	ReadyTimeout time.Duration // default 30s

	// PATAddr is the bind address for the PAT-authenticated
	// observability plane (`/api/pat/v1/*`). Defaults to
	// `0.0.0.0:8687` — operator firewalls this port to the WebUI
	// host IP. Empty string disables the plane entirely (no second
	// listener spawned, no PAT routes exposed).
	PATAddr string

	// PATActionRate is the per-PAT refill rate (tokens per second)
	// for action endpoints (today: restart). Default 10/60 = ~0.166
	// tokens/sec = 10 actions/min steady-state. Zero/negative
	// disables rate limiting entirely (escape hatch for dev envs).
	PATActionRate float64

	// PATActionBurst is the per-PAT bucket capacity for action
	// endpoints. Default 3 — operator can quickly chain up to 3
	// restarts before steady-state kicks in.
	PATActionBurst int

	// MetricsDir is where the time-series sampler appends NDJSON.
	// Defaults to `paths.MetricsDir()` when empty. Override useful
	// for tests; production wires the canonical CacheDir path.
	MetricsDir string

	// MetricsInterval is the sampler tick cadence. Default 15s
	// (`metrics.DefaultInterval`). Operator override via
	// `--metrics-interval` / `VOODU_METRICS_INTERVAL`.
	MetricsInterval time.Duration

	// CaddyAccessLog is the host-side path of voodu-caddy's JSON
	// access log. Default: metrics.DefaultCaddyAccessLog
	// (/opt/voodu/caddy/logs/access.log — see voodu-caddy's install
	// script for the bind mount that puts the file there). Empty
	// string OR a path that doesn't exist gracefully disables the
	// ingress sampler (it logs once + emits nothing); the controller
	// keeps serving without HTTP metrics. Override useful for tests
	// that point at a fixture file.
	CaddyAccessLog string

	// MetricsRetention is the file-cleanup window. Default 7 days
	// (`metrics.DefaultRetention`). Operator override via
	// `--metrics-retention` / `VOODU_METRICS_RETENTION`.
	MetricsRetention time.Duration

	// ActivityDir is where the operator-action trail is appended.
	// Defaults to `paths.ActivityDir()` when empty. Override useful
	// for tests; production wires the canonical StateDir path.
	ActivityDir string

	// ActivityRetention is the trail's cleanup window. Default 30
	// days (`activity.DefaultRetention`) — four times the metrics
	// window, because "what changed last month" is a question people
	// ask and "what was the CPU last month" is not. Operator override
	// via `--activity-retention` / `VOODU_ACTIVITY_RETENTION`.
	ActivityRetention time.Duration

	// TrafficDir is where the requests are kept. Defaults to
	// `paths.TrafficDir()` when empty.
	TrafficDir string

	// ImagePruneSchedule is the cron expression (UTC) of the automatic image
	// cleanup. Empty or "off" leaves only the manual runs.
	ImagePruneSchedule string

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

	// BuildRoot is where a deploy unpacks a repository before building it.
	// Empty puts it under DataDir — see buildRoot for why not /tmp. Operators
	// override with --build-root / VOODU_BUILD_ROOT when the data volume is
	// small and a scratch disk is bigger.
	BuildRoot string
}

// buildRoot decides where a deploy unpacks a repository.
//
// The operator's value wins. Otherwise `/opt/voodu/builds` — under the tree
// the platform owns, never /tmp, which a hardened unit (`ProtectSystem=strict`,
// `PrivateTmp=`) or a read-only rootfs makes unwritable. See paths.BuildsDir.
func buildRoot(cfg Config) string {
	if cfg.BuildRoot != "" {
		return cfg.BuildRoot
	}

	return paths.BuildsDir()
}

// Server composes embedded etcd + HTTP API + reconciler into a single
// lifecycle. Start returns once everything is listening; Stop blocks
// until the shutdown is complete.
type Server struct {
	cfg  Config
	etcd *EmbeddedEtcd
	api  *API
	rec  *Reconciler
	http *http.Server

	// httpPAT is the second HTTP listener serving `/api/pat/v1/*`.
	// nil when Config.PATAddr is empty (PAT plane disabled).
	httpPAT *http.Server

	cancelRec context.CancelFunc
	recDone   chan struct{}

	cronSched  *CronScheduler
	cancelCron context.CancelFunc
	cronDone   chan struct{}

	// Autoscaler goroutine — M7 CPU-driven horizontal scaler for
	// deployments with an `autoscale {}` block. On its own goroutine
	// so a slow stats tick can't block the reconciler; shut down
	// independently in teardown.
	autoscaler     *Autoscaler
	cancelScaler   context.CancelFunc
	autoscalerDone chan struct{}

	// Image cleanup on a schedule — see image_prune.go. Stays nil when the
	// schedule is off.
	cancelImagePrune context.CancelFunc
	imagePruneDone   chan struct{}

	// Metrics sampler goroutine — M2.C2. Persists 15s-cadence
	// time-series rows for system + per-pod to NDJSON under
	// MetricsDir, runs cleanup of old files each tick. Same
	// shutdown pattern as autoscaler/cron.
	metricsSampler *metrics.Sampler
	metricsWriter  *metrics.Writer
	cancelMetrics  context.CancelFunc
	metricsDone    chan struct{}

	// Ingress sampler — Phase 1 of HTTP metrics. Tails Caddy's
	// access log, aggregates per-deployment counts/latency/status
	// in 15s windows, writes to the SAME NDJSON store the system
	// + pod sampler appends to (just with source: "ingress").
	// Independent lifecycle so a Caddy-less install (no plugin
	// installed yet) doesn't block boot.
	ingressSampler *metrics.IngressSampler
	cancelIngress  context.CancelFunc
	ingressDone    chan struct{}

	// Host CPU window reader — feeds systemstats' CPU% once per
	// second for /system and the metrics sampler alike.
	cancelSystem context.CancelFunc
	systemDone   chan struct{}

	// Activity trail — the append-only record of what was DONE to
	// this box. No sampler goroutine: the writer is driven by the
	// handlers themselves, so the only background work is the
	// retention pass, on its own ticker.
	activityWriter *activity.Writer
	cancelActivity context.CancelFunc
	activityDone   chan struct{}

	// Traffic: the collector of requests and the timers of the firewall.
	cancelTraffic context.CancelFunc
	trafficDone   sync.WaitGroup
}

func NewServer(cfg Config) *Server {
	if cfg.HTTPAddr == "" {
		// Default narrowed to 127.0.0.1 in C5 of the PAT plan —
		// orchestration plane is localhost-only by default; the
		// observability plane (PATAddr) carries the network-
		// exposable surface.
		cfg.HTTPAddr = "127.0.0.1:8686"
	}

	if cfg.PATActionRate == 0 {
		// 10 actions per minute = 1/6 tokens/sec.
		cfg.PATActionRate = 10.0 / 60.0
	}

	if cfg.PATActionBurst == 0 {
		cfg.PATActionBurst = 3
	}

	if cfg.NodeName == "" {
		cfg.NodeName = "voodu-0"
	}

	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}

	if cfg.ReadyTimeout == 0 {
		cfg.ReadyTimeout = 30 * time.Second
	}

	return &Server{cfg: cfg}
}

// Start boots etcd, wires the API, starts the HTTP listener and
// launches the reconciler goroutine. Returns the first error that
// prevents the server from becoming ready.
func (s *Server) Start(ctx context.Context) error {
	if s.cfg.DataDir == "" {
		return errors.New("controller: DataDir is required")
	}

	etcd, err := StartEmbeddedEtcd(EtcdConfig{
		Name:      s.cfg.NodeName,
		DataDir:   s.cfg.DataDir,
		ClientURL: s.cfg.EtcdClient,
		PeerURL:   s.cfg.EtcdPeer,
		Quiet:     s.cfg.QuietEtcd,
	})
	if err != nil {
		return fmt.Errorf("start etcd: %w", err)
	}

	s.etcd = etcd

	store := NewEtcdStore(etcd.Client)

	// Cross-VM mesh: on a routed voodu0 every container is created pointing
	// at the mesh DNS. nil — and inert — on a host local to itself.
	mesh := detectMeshNetwork(s.cfg.Logger.Printf)
	dockerContainers := DockerContainerManager{DNS: mesh.containerDNS}

	recCtx, cancel := context.WithCancel(context.Background())
	s.cancelRec = cancel

	// Host CPU% is a rate: the collector reads the counters every
	// second into a window as long as the metrics tick, so the chart
	// and GET /system both report the real average of the last tick,
	// whoever asked in between.
	systemCollector := systemstats.NewGopsutilCollector(s.cfg.MetricsInterval)

	systemCtx, cancelSystem := context.WithCancel(context.Background())
	s.cancelSystem = cancelSystem
	s.systemDone = make(chan struct{})

	go func() {
		defer close(s.systemDone)

		systemCollector.Run(systemCtx)
	}()

	// Single invoker shared by /exec and the reconciler's handlers —
	// one env-injection path, one plugin-resolution path.
	invoker := &DirInvoker{
		PluginsRoot: s.cfg.PluginsRoot,
		NodeName:    s.cfg.NodeName,
		EtcdClient:  s.cfg.EtcdClient,
	}

	wire := &Wire{
		Store:    store,
		ConfPath: paths.WirePeersConf(),
		Logf:     s.cfg.Logger.Printf,
		Bridge: func() string {
			if mesh == nil {
				return ""
			}

			return mesh.bridge
		},
	}

	s.api = &API{
		Store:         store,
		Wire:          wire,
		Version:       s.cfg.Version,
		PluginsRoot:   s.cfg.PluginsRoot,
		NodeName:      s.cfg.NodeName,
		EtcdClient:    s.cfg.EtcdClient,
		ControllerURL: deriveControllerURL(s.cfg.HTTPAddr),
		Invoker:       invoker,
		Pods:          DockerPodsLister{},
		// DockerContainerManager satisfies LogStreamer via its Logs
		// method — same instance the deployment/job/cronjob handlers
		// already use, so /pods/{name}/logs and the runners agree on
		// docker access.
		Logs: dockerContainers,

		// Same instance — its Exec method satisfies the Execer seam.
		Execer: dockerContainers,

		// Same instance — its Pull / ImageID methods satisfy the
		// ImagePuller seam `vd apply --force` uses to re-pull
		// registry-mode images. Sharing the instance keeps the pull
		// on the same docker config.json (and therefore the same
		// registry credentials) the container-create path uses.
		Images: dockerContainers,

		// Same instance — its Stop / Start / InspectLabels methods
		// satisfy the PodLifecycler seam used by `vd stop` /
		// `vd start`.
		PodLifecycle: dockerContainers,

		// Stats collector — wires the existing pods lister + a
		// fresh DockerStatsClient + the same Store everything else
		// uses. Single shape powers /stats today; future SDK will
		// re-export the typed result without re-implementing the
		// join.
		Stats: &StatsCollector{
			Pods:  DockerPodsLister{},
			Stats: &docker.DockerStatsClient{},
			Store: store,
		},

		// System snapshot collector — host-level CPU/memory/disk/
		// uptime via gopsutil. Stateful (the CPU window holds the
		// last readings) so it MUST be the long-lived instance the
		// sampler shares; one per request would report 0 CPU.
		System: systemCollector,

		// MetricsDir tells handleMetrics where to read the NDJSON
		// time-series the Sampler appends to. Same path as the
		// sampler's writer — they're two sides of the same store.
		MetricsDir: func() string {
			if s.cfg.MetricsDir != "" {
				return s.cfg.MetricsDir
			}

			return paths.MetricsDir()
		}(),

		// ActivityDir tells the activity read handlers where the
		// trail lives. Same path the writer below appends to.
		ActivityDir: func() string {
			if s.cfg.ActivityDir != "" {
				return s.cfg.ActivityDir
			}

			return paths.ActivityDir()
		}(),

		// Plugin-block expansion: discovers plugins under
		// PluginsRoot at apply time and routes non-core kinds
		// through their `expand` command. M-D2+ kicks in.
		PluginBlocks: &DirPluginRegistry{PluginsRoot: s.cfg.PluginsRoot},

		// Deploy executor's parser. See Config.ParseManifests for why it
		// arrives from outside instead of being imported.
		ParseManifests:  s.cfg.ParseManifests,
		BuildFromSource: s.cfg.BuildFromSource,

		// Under the data directory by default: it is the one path the
		// controller is guaranteed to own and to be able to write, which /tmp
		// is not on a box with a hardened unit or a read-only rootfs.
		BuildRoot: buildRoot(s.cfg),

		// JIT-install plugins missing at apply time. Convention
		// repo is `thadeu/voodu-<kind>`; operators override per
		// block via `_repo` attribute or per-server via env.
		PluginInstaller: &plugins.Installer{Root: s.cfg.PluginsRoot, ControllerURL: deriveControllerURL(s.cfg.HTTPAddr)},

		// Plugin route plane (HP0): resolve a plugin's declared
		// reverse-proxy route by scanning PluginsRoot, and resolve a
		// resource's (scope, name) to its voodu0 container IP so the
		// host-process controller can bridge to an internal-only
		// upstream port.
		PluginRoutes: dirPluginRouteLookup{Root: s.cfg.PluginsRoot},
		ContainerIPs: dockerResourceIPResolver{Pods: DockerPodsLister{}},
	}

	depHandler := &DeploymentHandler{
		Store:        store,
		Log:          s.cfg.Logger,
		PluginBlocks: &DirPluginRegistry{PluginsRoot: s.cfg.PluginsRoot},
		Drain: &replicaDrainer{
			Registry: &DirPluginRegistry{PluginsRoot: s.cfg.PluginsRoot},
			logf:     s.cfg.Logger.Printf,
		},
		WriteEnv: func(app string, pairs []string) (bool, error) {
			envFile := paths.AppEnvFile(app)
			// Load pre-image first so we can diff against the merged
			// result and decide whether to restart the container. A
			// missing file is fine — treat as empty.
			before, _ := envfile.Load(envFile)

			// Replace, not Set — the reconciler's pairs are the
			// COMPLETE merged state (config bucket + spec.env).
			// Set's overlay semantics would leave keys removed
			// from the bucket lingering in the .env file forever.
			after, err := secrets.Replace(app, pairs)
			if err != nil {
				return false, err
			}

			return !stringMapsEqual(before, after), nil
		},
		EnvFilePath: paths.AppEnvFile,
		Containers:  dockerContainers,
		// Probe registry — wires the kubelet-style liveness runners
		// to docker restart + IP resolution + exec. Same docker
		// surface the rest of the handler uses; tests substitute
		// fakes per field.
		Probes: &ProbeRegistry{
			Restart: dockerRestarter{},
			IPs:     dockerIPResolver{},
			Exec:    dockerContainers,
			Log:     s.cfg.Logger,
		},
	}

	assetHandler := &AssetHandler{
		Store: store,
		Log:   s.cfg.Logger,
	}

	// Registry handler owns ~/.docker/config.json on the host: each
	// `registry "name" { … }` manifest becomes one entry under
	// `auths`, regenerated atomically on every Put / Delete watch
	// event. DockerConfigPath stays empty so the handler resolves
	// $HOME/.docker/config.json at reconcile time — production
	// runs the controller as the same user that shells out to
	// `docker pull`, so one HOME == one config file.
	registryHandler := &RegistryHandler{
		Store: store,
		Log:   s.cfg.Logger,
	}

	stsHandler := &StatefulsetHandler{
		Store:        store,
		Log:          s.cfg.Logger,
		PluginBlocks: &DirPluginRegistry{PluginsRoot: s.cfg.PluginsRoot},
		Drain: &replicaDrainer{
			Registry: &DirPluginRegistry{PluginsRoot: s.cfg.PluginsRoot},
			logf:     s.cfg.Logger.Printf,
		},
		WriteEnv: func(app string, pairs []string) (bool, error) {
			envFile := paths.AppEnvFile(app)
			before, _ := envfile.Load(envFile)

			// Replace semantics — see deployment WriteEnv for why.
			after, err := secrets.Replace(app, pairs)
			if err != nil {
				return false, err
			}

			return !stringMapsEqual(before, after), nil
		},
		EnvFilePath: paths.AppEnvFile,
		Containers:  dockerContainers,
		PodIPs:      newVoodu0PodIPAllocator(store),
		Probes: &ProbeRegistry{
			Restart: dockerRestarter{},
			IPs:     dockerIPResolver{},
			Exec:    dockerContainers,
			Log:     s.cfg.Logger,
		},
		// Container-side URL (host.docker.internal-based) — this
		// flows into pod env via BuildPlatformEnv. Different from
		// API.ControllerURL above (which is 127.0.0.1-based for
		// host-process plugin callbacks).
		ControllerURL: deriveContainerControllerURL(s.cfg.HTTPAddr),
	}

	// Recorder back-references complete the M1.2 / M1.3 wiring:
	// every readiness/startup phase transition flows back into
	// the resource's status blob via the handler's
	// RecordReplicaReadiness / ClearReplicaReadiness. Self-
	// reference breaks the construction chicken-and-egg without
	// inverting ownership.
	depHandler.Probes.Recorder = depHandler
	stsHandler.Probes.Recorder = stsHandler

	// API.Readiness is the in-memory lookup `GET /pods/{name}/ready`
	// reads from. Composite over both registries so the same
	// endpoint serves deployment AND statefulset replicas — caddy
	// (and operators) don't have to know which kind owns a given
	// container.
	s.api.Readiness = compositeReadinessLookup{depHandler.Probes, stsHandler.Probes}

	// The mesh DNS is built before the ingress handler: an ingress whose
	// service runs on another host resolves it through the same server
	// the containers ask.
	meshDNS := mesh.server(&meshIndex{Pods: DockerPodsLister{}}, s.cfg.Logger.Printf)

	ingHandler := &IngressHandler{
		Store:      store,
		Invoker:    invoker,
		Log:        s.cfg.Logger,
		Containers: dockerContainers,
		Remote:     meshResolver(meshDNS),
		// PluginName left empty → defaults to "caddy". Operators with a
		// non-Caddy router install their own plugin and set this via a
		// future Config field.
	}

	// Wired here rather than in the literal above because depHandler is
	// built first: the deployment reconcile is what knows the replica set
	// turned over, and this is how it reaches the router.
	depHandler.Ingresses = ingHandler

	jobHandler := &JobHandler{
		Store:      store,
		Log:        s.cfg.Logger,
		Containers: dockerContainers,
		// Jobs read the same env file as their AppID-twinned deployment
		// would (apps/<scope>-<name>/.env), so `voodu config set` lands
		// where job runs read from.
		EnvFilePath: paths.AppEnvFile,
		WriteEnv: func(app string, pairs []string) (bool, error) {
			envFile := paths.AppEnvFile(app)

			before, _ := envfile.Load(envFile)

			// Replace semantics — see deployment WriteEnv for why.
			after, err := secrets.Replace(app, pairs)
			if err != nil {
				return false, err
			}

			return !stringMapsEqual(before, after), nil
		},
	}

	// Expose the job runner to the API so `voodu run job` has a target
	// for /jobs/run. The reconciler still sees jobHandler.Handle for
	// apply / delete events.
	s.api.Jobs = jobHandler

	// Same instance for the imperative restart path.
	s.api.Deployments = depHandler

	// Statefulset surface mirrors deployment for the
	// imperative restart / rollback / prune-volumes paths.
	s.api.Statefulsets = stsHandler

	cronJobHandler := &CronJobHandler{
		Store:       store,
		Log:         s.cfg.Logger,
		Containers:  dockerContainers,
		EnvFilePath: paths.AppEnvFile,
		WriteEnv: func(app string, pairs []string) (bool, error) {
			envFile := paths.AppEnvFile(app)

			before, _ := envfile.Load(envFile)

			// Replace semantics — see deployment WriteEnv for why.
			after, err := secrets.Replace(app, pairs)
			if err != nil {
				return false, err
			}

			return !stringMapsEqual(before, after), nil
		},
	}

	// Expose the cronjob runner to the API so `voodu run cronjob` has
	// a target for /cronjobs/run. The scheduler still sees
	// cronJobHandler directly for scheduled tick dispatches; this is
	// purely the imperative "run now" path.
	s.api.CronJobs = cronJobHandler

	s.rec = &Reconciler{
		Store:  store,
		Logger: s.cfg.Logger,
		Handlers: map[Kind]HandlerFunc{
			KindDeployment:  depHandler.Handle,
			KindStatefulset: stsHandler.Handle,
			KindIngress:     ingHandler.Handle,
			KindJob:         jobHandler.Handle,
			KindCronJob:     cronJobHandler.Handle,
			KindAsset:       assetHandler.Handle,
			KindRegistry:    registryHandler.Handle,
		},
		// Persist reconcile errors on the per-kind status blob so
		// `vd describe` shows WHY a deployment is stuck (and
		// `vd apply`'s post-apply polling can surface it). Only
		// kinds that carry a DeploymentStatus blob participate;
		// for other kinds the call is a no-op.
		OnReconcile: func(ev WatchEvent, reconcileErr error) {
			recordReconcileResult(context.Background(), store, ev, reconcileErr, s.cfg.Logger)
		},
	}

	// A plugin installed again may fix what failed while it was broken;
	// reconcile everything, as a restart would.
	s.api.OnPluginInstalled = func(name string) {
		s.cfg.Logger.Printf("plugin %s installed, resyncing every resource", name)

		s.rec.Resync()

		if err := s.api.Traffic.Resend(context.Background()); err != nil {
			s.cfg.Logger.Printf("traffic: %v", err)
		}
	}

	// Wall-clock dispatcher. Lives on its own goroutine so a slow tick
	// can't block reconciles, and so Stop() can shut it down
	// independently. Interval defaults to 1m (cron resolution); Now and
	// Dispatch take their production defaults — tests inject mocks.
	s.cronSched = &CronScheduler{
		Store:   store,
		Handler: cronJobHandler,
		Logger:  s.cfg.Logger,
	}

	// Up before the reconciler, so the containers its replay creates find
	// their resolver answering.
	mesh.serve(recCtx, meshDNS, s.cfg.Logger.Printf)

	// Bring wg0's peers — and the routes to their containers, which
	// wg-quick does not restore for them — to what etcd says, for a host
	// that rebooted or recreated wg0. Nothing to apply on a host without
	// peers, and a host without wg0 only logs.
	if peers, err := store.ListWirePeers(recCtx); err == nil && len(peers) > 0 {
		if err := wire.Apply(recCtx); err != nil {
			s.cfg.Logger.Printf("wire: %v", err)
		}
	}

	s.recDone = make(chan struct{})

	go func() {
		defer close(s.recDone)

		if err := s.rec.Run(recCtx); err != nil {
			s.cfg.Logger.Printf("reconciler exited: %v", err)
		}
	}()

	cronCtx, cancelCron := context.WithCancel(context.Background())
	s.cancelCron = cancelCron
	s.cronDone = make(chan struct{})

	go func() {
		defer close(s.cronDone)

		s.cronSched.Run(cronCtx)
	}()

	// Autoscaler — reuses the same StatsCollector that powers the
	// /stats API and `vd stats`, so scaler decisions come from the
	// exact same runtime numbers operators see. Writes back to the
	// store via StoreReplicasApplier; the reconciler picks the spec
	// change up through the regular watch path. No separate runtime.
	scalerCtx, cancelScaler := context.WithCancel(context.Background())
	s.cancelScaler = cancelScaler
	s.autoscalerDone = make(chan struct{})

	s.autoscaler = &Autoscaler{
		Store:  store,
		Stats:  s.api.Stats,
		Apply:  StoreReplicasApplier{Store: store},
		Logger: s.cfg.Logger,
	}

	go func() {
		defer close(s.autoscalerDone)

		s.autoscaler.Run(scalerCtx)
	}()

	s.startImagePruner(store)

	// Activity trail — the record of what was DONE to this box.
	//
	// Wired BEFORE the HTTP listeners start, so no action can be served
	// without a trail to write it to. Failure to open is logged and NOT
	// fatal, same as metrics: a box that cannot write its own history
	// still has to be able to operate. api.Activity stays nil in that
	// case and recordActivity no-ops.
	activityDir := s.cfg.ActivityDir
	if activityDir == "" {
		activityDir = paths.ActivityDir()
	}

	if w, err := activity.NewWriter(activityDir, s.cfg.Logger); err != nil {
		s.cfg.Logger.Printf("activity: writer disabled (%v); actions will not be recorded", err)
	} else {
		s.activityWriter = w
		s.api.Activity = w

		activityCtx, cancelActivity := context.WithCancel(context.Background())
		s.cancelActivity = cancelActivity
		s.activityDone = make(chan struct{})

		go func() {
			defer close(s.activityDone)

			s.runActivityCleanup(activityCtx)
		}()
	}

	// Metrics sampler — persists 15s-cadence time-series to NDJSON
	// for chart history. Failure to open the writer is logged but
	// NOT fatal: the controller still serves /system + /pods + the
	// rest; charts just have no history until the operator fixes
	// disk perms / space. Same StatsCollector shared with autoscaler
	// + API — single source of truth for runtime numbers.
	metricsDir := s.cfg.MetricsDir
	if metricsDir == "" {
		metricsDir = paths.MetricsDir()
	}

	if w, err := metrics.NewWriter(metricsDir, s.cfg.Logger); err != nil {
		s.cfg.Logger.Printf("metrics: writer disabled (%v); charts will have no history", err)
	} else {
		s.metricsWriter = w
		s.metricsSampler = &metrics.Sampler{
			Tick:      s.cfg.MetricsInterval,
			Retention: s.cfg.MetricsRetention,
			Writer:    w,
			System:    s.api.System,
			Pods:      NewMetricsPodSource(s.api.Stats),
			Logger:    s.cfg.Logger,
		}

		metricsCtx, cancelMetrics := context.WithCancel(context.Background())
		s.cancelMetrics = cancelMetrics
		s.metricsDone = make(chan struct{})

		go func() {
			defer close(s.metricsDone)

			s.metricsSampler.Run(metricsCtx)
		}()

		// Ingress sampler — same writer (shared NDJSON files), uses
		// the controller's Store to resolve host → (scope, name) via
		// the ingressLister adapter. Disabled when CaddyAccessLog is
		// empty OR the file is missing (sampler silently no-ops if
		// the log file doesn't exist; the install of voodu-caddy
		// creates it, so first-boot before plugin install is
		// gracefully empty until the operator installs Caddy).
		caddyLog := s.cfg.CaddyAccessLog
		if caddyLog == "" {
			caddyLog = metrics.DefaultCaddyAccessLog
		}

		s.ingressSampler = &metrics.IngressSampler{
			LogPath: caddyLog,
			Tick:    s.cfg.MetricsInterval,
			Writer:  w,
			Hosts:   metrics.NewCachedHostResolver(newIngressLister(s.api.Store)),
			Logger:  s.cfg.Logger,
		}

		ingressCtx, cancelIngress := context.WithCancel(context.Background())
		s.cancelIngress = cancelIngress
		s.ingressDone = make(chan struct{})

		go func() {
			defer close(s.ingressDone)

			s.ingressSampler.Run(ingressCtx)
		}()
	}

	s.startTraffic(store, invoker)

	s.http = &http.Server{
		Addr:              s.cfg.HTTPAddr,
		Handler:           s.api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	listener, err := listenOn(s.cfg.HTTPAddr)
	if err != nil {
		s.teardown()
		return fmt.Errorf("listen %s: %w", s.cfg.HTTPAddr, err)
	}

	s.http.Addr = listener.Addr().String()

	s.cfg.Logger.Printf("controller listening on %s (etcd client=%s, data=%s)",
		s.http.Addr, s.cfg.EtcdClient, s.cfg.DataDir)

	go func() {
		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.cfg.Logger.Printf("http server exited: %v", err)
		}
	}()

	// PAT (observability) plane — second listener on a separate
	// port. Network-exposable; gated by PAT auth + rate limit.
	// Empty PATAddr disables the plane entirely (no second
	// listener, no PAT routes).
	if s.cfg.PATAddr != "" {
		patListener, perr := listenOn(s.cfg.PATAddr)
		if perr != nil {
			s.teardown()
			return fmt.Errorf("listen PAT %s: %w", s.cfg.PATAddr, perr)
		}

		s.httpPAT = &http.Server{
			Addr:              patListener.Addr().String(),
			Handler:           s.api.PATHandler(s.cfg.Logger, s.cfg.PATActionRate, s.cfg.PATActionBurst),
			ReadHeaderTimeout: 5 * time.Second,
		}

		s.cfg.Logger.Printf("PAT plane listening on %s (rate=%.3f/sec, burst=%d)",
			s.httpPAT.Addr, s.cfg.PATActionRate, s.cfg.PATActionBurst)

		go func() {
			if err := s.httpPAT.Serve(patListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.cfg.Logger.Printf("PAT http server exited: %v", err)
			}
		}()
	}

	return nil
}

// HTTPAddr returns the actual listen address (useful in tests where the
// caller asked for :0 to pick a free port).
func (s *Server) HTTPAddr() string {
	if s.http == nil {
		return ""
	}

	return s.http.Addr
}

// Store exposes the underlying store so tests can assert contents
// without going through HTTP.
func (s *Server) Store() Store {
	if s.api == nil {
		return nil
	}

	return s.api.Store
}

// Stop shuts down the HTTP listener(s), stops the reconciler, and
// closes etcd. Blocks until all goroutines exit or timeout elapses.
func (s *Server) Stop(timeout time.Duration) error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if s.http != nil {
		_ = s.http.Shutdown(shutdownCtx)
	}

	if s.httpPAT != nil {
		_ = s.httpPAT.Shutdown(shutdownCtx)
	}

	s.teardown()

	return nil
}

// PATAddr returns the actual PAT-plane listen address (useful in
// tests where the caller asked for :0 to pick a free port).
// Empty when the PAT plane is disabled.
func (s *Server) PATAddr() string {
	if s.httpPAT == nil {
		return ""
	}

	return s.httpPAT.Addr
}

// startTraffic runs the collector and the timers of the firewall.
func (s *Server) startTraffic(store Store, invoker PluginInvoker) {
	dir := s.cfg.TrafficDir

	if dir == "" {
		dir = paths.TrafficDir()
	}

	ctx, cancel := context.WithCancel(context.Background())

	s.api.Traffic = NewTraffic(store, invoker, dir, s.cfg.Logger)
	s.cancelTraffic = cancel

	s.trafficDone.Go(func() { s.api.Traffic.Run(ctx) })
	s.trafficDone.Go(func() { s.api.Traffic.Collector.Run(ctx) })
}

func (s *Server) teardown() {
	if s.cancelTraffic != nil {
		s.cancelTraffic()
	}

	s.trafficDone.Wait()

	// Metrics sampler stops first — it owns a writer holding a
	// file fd, and we want the file flushed + closed before the
	// process exits so the tail of the kernel page cache hits disk.
	if s.cancelIngress != nil {
		s.cancelIngress()
	}

	if s.ingressDone != nil {
		<-s.ingressDone
	}

	if s.cancelMetrics != nil {
		s.cancelMetrics()
	}

	if s.metricsDone != nil {
		<-s.metricsDone
	}

	if s.metricsWriter != nil {
		_ = s.metricsWriter.Close()
	}

	if s.cancelSystem != nil {
		s.cancelSystem()
	}

	if s.systemDone != nil {
		<-s.systemDone
	}

	if s.cancelActivity != nil {
		s.cancelActivity()
	}

	if s.activityDone != nil {
		<-s.activityDone
	}

	// Closed LAST among the writers: the HTTP listeners are already down
	// by here, so no handler can still be mid-record.
	if s.activityWriter != nil {
		_ = s.activityWriter.Close()
	}

	if s.cancelImagePrune != nil {
		s.cancelImagePrune()
	}

	if s.imagePruneDone != nil {
		<-s.imagePruneDone
	}

	if s.cancelScaler != nil {
		s.cancelScaler()
	}

	if s.autoscalerDone != nil {
		<-s.autoscalerDone
	}

	if s.cancelCron != nil {
		s.cancelCron()
	}

	if s.cronDone != nil {
		<-s.cronDone
	}

	if s.cancelRec != nil {
		s.cancelRec()
	}

	if s.recDone != nil {
		<-s.recDone
	}

	if s.etcd != nil {
		s.etcd.Close()
		s.etcd = nil
	}
}

// logRequests is the one middleware we keep — a line per HTTP request so
// the systemd journal is actually useful. Everything else belongs in
// handlers.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		lrw := &loggingResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(lrw, r)

		log.Printf("%s %s %d %s", r.Method, r.URL.Path, lrw.status, time.Since(start))
	})
}

type loggingResponseWriter struct {
	http.ResponseWriter
	status int
}

func (l *loggingResponseWriter) WriteHeader(code int) {
	l.status = code
	l.ResponseWriter.WriteHeader(code)
}

// Hijack forwards the http.Hijacker call to the wrapped writer when
// the underlying connection supports it. /pods/{name}/exec relies on
// hijack to take over the conn for bidirectional streaming; without
// this method the embedded ResponseWriter would mask the Hijacker
// interface and the exec path would 500 with "hijack not supported"
// even though net/http natively supports it.
func (l *loggingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := l.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("underlying ResponseWriter does not support Hijack")
	}

	return hijacker.Hijack()
}

// Flush forwards the http.Flusher call. Needed for /pods/{name}/logs
// streaming so chunked transfer pushes lines to the client without
// waiting for the page boundary. Same masking issue as Hijack above.
func (l *loggingResponseWriter) Flush() {
	if flusher, ok := l.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// deriveControllerURL turns an HTTPAddr like ":8686" or
// "0.0.0.0:8686" into the URL HOST-PROCESS plugins use to call
// back into the controller. Plugin processes are forked by the
// controller during dispatch and run on the same host — 127.0.0.1
// always works.
//
// Empty addr → empty URL (plugins won't be able to call back,
// but voodu-redis-style plugins that need state still work
// when invoked through the dispatch endpoint with stdin envelope
// already populated).
//
// For CONTAINER env injection (sentinel pods + future plugins
// that call back from inside docker), use deriveContainerControllerURL
// — that one returns a host.docker.internal-based URL so the call
// crosses the docker bridge correctly.
func deriveControllerURL(httpAddr string) string {
	if httpAddr == "" {
		return ""
	}

	// HTTPAddr can be ":8686" (any iface) or "host:8686" or
	// "1.2.3.4:8686". Plugins run locally — always loopback.
	port := httpAddr
	if idx := strings.LastIndex(httpAddr, ":"); idx >= 0 {
		port = httpAddr[idx:]
	}

	return "http://127.0.0.1" + port
}

// deriveContainerControllerURL is the container-side peer of
// deriveControllerURL. Returns host.docker.internal:<port> so
// in-container scripts (sentinel failover hook, M-S4 preflight,
// future probe-style plugins) reach the controller across the
// docker bridge.
//
// Pairs with the --add-host host.docker.internal:host-gateway
// flag voodu passes on every container in CreateContainer —
// that flag makes the alias resolvable on Linux (Docker Desktop
// already provides it natively on Mac/Win).
//
// IMPORTANT: the controller MUST bind to an address reachable
// from the docker bridge gateway (0.0.0.0:<port> or the bridge
// IP). A controller bound to 127.0.0.1:<port> won't accept the
// connection arriving from the gateway, even though the alias
// resolves correctly. The controller's --http flag default is
// `:8686` which binds all interfaces; setups overriding to
// 127.0.0.1:8686 break in-container callbacks.
//
// Empty addr → empty URL (containers detect and skip the
// callback path; sentinel hook degrades gracefully).
func deriveContainerControllerURL(httpAddr string) string {
	if httpAddr == "" {
		return ""
	}

	port := httpAddr
	if idx := strings.LastIndex(httpAddr, ":"); idx >= 0 {
		port = httpAddr[idx:]
	}

	return "http://host.docker.internal" + port
}

// runActivityCleanup runs the retention + gzip pass on a slow ticker.
//
// Hourly, not per-tick like metrics: the metrics sampler already wakes every
// 15s so cleanup rides along for free, while activity has no other reason to
// wake at all. Retention is measured in days — an hour of slack costs nothing
// and a busy loop would cost a ReadDir every 15 seconds forever.
//
// Runs once at startup so a controller that was down past the cutoff cleans up
// immediately instead of an hour later.
func (s *Server) runActivityCleanup(ctx context.Context) {
	dir := s.cfg.ActivityDir
	if dir == "" {
		dir = paths.ActivityDir()
	}

	retention := s.cfg.ActivityRetention
	if retention <= 0 {
		retention = activity.DefaultRetention
	}

	run := func() {
		if err := activity.Cleanup(dir, time.Now(), retention, s.cfg.Logger); err != nil {
			s.cfg.Logger.Printf("activity: cleanup: %v", err)
		}
	}

	run()

	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

// startImagePruner wires the pruner the API serves, and its schedule when one
// is set. A bad expression logs and leaves the manual path working: a typo in a
// flag must not keep the controller from starting.
func (s *Server) startImagePruner(store Store) {
	s.api.ImagePruner = &ImagePruner{
		Store:  store,
		Images: DockerImageRuntime{},
		Logger: s.cfg.Logger,
		Record: func(rec activity.Record) { s.api.recordActivity(nil, rec) },
	}

	expr := s.cfg.ImagePruneSchedule
	if expr == "" || expr == "off" {
		return
	}

	schedule, err := ParseSchedule(expr, "")
	if err != nil {
		s.cfg.Logger.Printf("image prune: schedule disabled: %v", err)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.cancelImagePrune = cancel
	s.imagePruneDone = make(chan struct{})

	go func() {
		defer close(s.imagePruneDone)

		s.api.ImagePruner.RunSchedule(ctx, schedule)
	}()
}
