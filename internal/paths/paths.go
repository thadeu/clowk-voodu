// Package paths centralizes every filesystem location Voodu uses on the server.
// The root can be overridden via VOODU_ROOT env var (default: /opt/voodu).
package paths

import (
	"os"
	"path/filepath"
)

const (
	EnvRoot     = "VOODU_ROOT"
	DefaultRoot = "/opt/voodu"
	UserRCFile  = ".voodurc"
	UserCfgDir  = ".voodu"
	ConfigFile  = "config.yml"
	RemoteName  = "voodu"
)

// Root returns the Voodu server root directory. Honors VOODU_ROOT.
func Root() string {
	if v := os.Getenv(EnvRoot); v != "" {
		return v
	}

	return DefaultRoot
}

// DockerConfigDir is the directory voodu points `DOCKER_CONFIG` at for
// every `docker` process it spawns — the controller's pulls, the
// build-mode builds, and plugin lifecycle hooks alike.
//
// It deliberately does NOT live under $HOME. The controller runs as
// root under a systemd unit that sets `ProtectHome=yes`, which makes
// /root inaccessible AND empty for the whole service cgroup — child
// `docker` processes included. A credential written to
// /root/.docker/config.json is therefore invisible to exactly the
// process that needs it, and RegistryHandler's write to that path
// fails outright on a `ProtectSystem=strict` host.
//
// VOODU_ROOT is in the unit's `ReadWritePaths`, so a config here is
// both writable by the controller and readable by the docker CLI it
// forks, with the sandbox left intact.
func DockerConfigDir() string { return filepath.Join(Root(), "docker") }

// DockerConfigFile is the `config.json` inside DockerConfigDir —
// the file RegistryHandler owns and the docker CLI reads.
func DockerConfigFile() string { return filepath.Join(DockerConfigDir(), "config.json") }

func AppsDir() string     { return filepath.Join(Root(), "apps") }
func ServicesDir() string { return filepath.Join(Root(), "services") }
func PluginsDir() string  { return filepath.Join(Root(), "plugins") }
func ScriptsDir() string  { return filepath.Join(Root(), "scripts") }
func StateDir() string    { return filepath.Join(Root(), "state") }
func VolumesDir() string  { return filepath.Join(Root(), "volumes") }
func AssetsDir() string   { return filepath.Join(Root(), "assets") }

// BuildsDir is where a deploy unpacks and buffers, and it is UNDER THE
// PLATFORM ROOT for the same reason everything else here is.
//
// Not the system temp dir. A box running the controller under a hardened unit
// — `ProtectSystem=strict`, `PrivateTmp=`, a read-only rootfs — has no
// writable /tmp, and the failure surfaces as "read-only file system" on a
// deploy that had nothing wrong with it. `/opt/voodu` is the one tree the
// platform is guaranteed to own and to be able to write; scratch that lives
// anywhere else is scratch that depends on somebody else's policy.
//
// Temporary is not a reason to leave the tree. It is a reason to clean up,
// which the callers do.
func BuildsDir() string { return filepath.Join(Root(), "builds") }
func CacheDir() string  { return filepath.Join(Root(), "cache") }

// MetricsDir is where the time-series sampler appends NDJSON files
// (one file per UTC day, `metrics-YYYY-MM-DD.ndjson`). Lives under
// CacheDir because metrics are derived data — if the directory
// disappears, the controller re-creates it on the next sample tick
// and just loses pre-loss history. No manifest survives there.
func MetricsDir() string { return filepath.Join(CacheDir(), "metrics") }

// ActivityDir is where the operator-action trail is appended
// (one file per UTC day, `activity-YYYY-MM-DD.ndjson`).
//
// Under StateDir, NOT CacheDir where metrics live, and the
// difference is deliberate: a metrics file that disappears costs
// you a chart's tail, which the next sample tick starts refilling.
// An activity file that disappears is history that no longer
// exists anywhere — nothing regenerates it.
func ActivityDir() string { return filepath.Join(StateDir(), "activity") }

// TrafficDir holds the requests that reached this host, the country
// database and the visitor salts. See internal/traffic. Only the
// controller reads it, except geo/, which Caddy mounts.
func TrafficDir() string { return filepath.Join(Root(), "traffic") }

// WirePeersConf is the wg-native peers file voodu keeps for wg0, reapplied
// by `wg addconf` on boot (PostUp in wg0.conf) and on controller start.
func WirePeersConf() string { return filepath.Join(Root(), "wire", "peers.conf") }

// AssetDir is the materialised on-disk root for one asset
// manifest. Asset blocks take 1 label (unscoped, scope="") or
// 2 labels (scoped). Each file key in the spec lands as a
// sibling file under this directory:
// `<assets_root>/[<scope>/]<name>/<file_key>`. Resources that
// interpolate `${asset.<scope>.<name>.<file_key>}` (4-seg) or
// `${asset.<name>.<file_key>}` (3-seg, unscoped) resolve to the
// full path of one of those files.
func AssetDir(scope, name string) string {
	return filepath.Join(AssetsDir(), scope, name)
}

// AssetFile returns the materialised path for a single
// (scope, name, key) tuple. Convention is one file per key —
// the key itself is the filename, no extension auto-applied.
// Operators control the in-container filename via the `volumes`
// mount target: `${asset.<scope>.<name>.<key>}:/etc/svc/conf.yaml:ro`
// mounts the host file (whatever name) at `conf.yaml` inside the
// container.
func AssetFile(scope, name, key string) string {
	return filepath.Join(AssetDir(scope, name), key)
}

func AppDir(app string) string         { return filepath.Join(AppsDir(), app) }
func AppReleasesDir(app string) string { return filepath.Join(AppDir(app), "releases") }
func AppRelease(app string) string     { return filepath.Join(AppDir(app), "releases") }
func AppCurrentLink(app string) string { return filepath.Join(AppDir(app), "current") }
func AppSharedDir(app string) string   { return filepath.Join(AppDir(app), "shared") }
func AppEnvFile(app string) string     { return filepath.Join(AppSharedDir(app), ".env") }
func AppVolumeDir(app string) string   { return filepath.Join(VolumesDir(), app) }
func AppContainersDir(app string) string {
	return filepath.Join(AppDir(app), "containers")
}

// UserCfgPath returns ~/.voodu/config.yml (client-side CLI config).
func UserCfgPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, UserCfgDir, ConfigFile)
}

// UserRCPath returns ~/.voodurc (mode flag file).
func UserRCPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, UserRCFile)
}
