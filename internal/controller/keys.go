package controller

import (
	"fmt"
	"strconv"
	"strings"
)

// KV layout in etcd.
//
//	/desired/<kind>s/<scope>/<name>  # scoped kinds (deployment, ingress)
//	/desired/<kind>s/<name>          # unscoped kinds (database)
//	/actual/nodes/<node>/health      # health beacons per node
//	/actual/nodes/<node>/containers/<id>
//	/config/<scope>/_/<KEY>          # scope-level config (shared across resources in scope)
//	/config/<scope>/<name>/<KEY>     # app-level config (overrides scope on conflict)
//	/plugins/<name>/manifest
//	/status/<kind>s/<name>           # plugin-produced status (always keyed by
//	                                 # name; uniqueness of (kind, name) across
//	                                 # scopes is enforced at the /apply layer)
const (
	prefixDesired = "/desired/"
	prefixActual  = "/actual/"
	prefixConfig  = "/config/"
	prefixPlugins = "/plugins/"
	prefixStatus  = "/status/"
	prefixFrozen  = "/frozen/"
	// prefixPATs holds per-PAT records (Personal Access Tokens used
	// by the WebUI observability plane). One key per PAT under
	// `/pats/<id>`. The PAT ID is the 8-char public prefix of the
	// plain token; the value is a JSON-encoded `PAT` record with
	// sha256(plain) as `HashHex` — the plain token is never stored.
	prefixPATs = "/pats/"

	// prefixTriggers holds deploy triggers under `/triggers/<id>`. One record
	// per repository this box will deploy from.
	//
	// In etcd and not on disk, deliberately: a trigger is the operator's
	// statement of trust, and it has to survive whatever the filesystem does
	// as reliably as the manifests it authorises. It is also read on every
	// deploy, which is the same access pattern as everything else here.
	prefixTriggers = "/triggers/"

	// prefixPodIPs holds the fixed voodu0 addresses of statefulset pods,
	// as two keys per reservation:
	//
	//	/podips/addr/<ip>                     → "<scope>/<name>/<ordinal>"
	//	/podips/pod/<scope>/<name>/<ordinal>  → "<ip>"
	//
	// Both directions are one read, and a reservation claims both in the
	// same transaction, so an address is never handed to two pods.
	prefixPodIPs = "/podips/"

	// prefixWirePeers holds the WireGuard peers voodu applies to wg0, one
	// record per peer under `/wire/peers/<address>`. Keyed by the peer's
	// tunnel address: the value an operator sees in `vd wire list` and
	// passes to `vd wire remove`.
	prefixWirePeers = "/wire/peers/"

	// prefixTraffic holds the traffic documents under `/traffic/<name>`:
	// `settings`, `waf` (the rules as the console sent them) and
	// `waf-switch` (`vd waf off`).
	prefixTraffic = "/traffic/"
)

// Kind is the type of a declared resource. New kinds added in later
// milestones (e.g. "certificate") append here.
type Kind string

const (
	KindDeployment  Kind = "deployment"
	KindStatefulset Kind = "statefulset"
	KindIngress     Kind = "ingress"
	KindJob         Kind = "job"
	KindCronJob     Kind = "cronjob"
	KindAsset       Kind = "asset"
	// KindRegistry is the private-registry pull-secret kind. Operators
	// declare one block per registry hostname; the controller persists
	// each spec under /desired/registrys/<name> and (re)generates the
	// host's `~/.docker/config.json` atomically so subsequent
	// `docker pull` calls authenticate transparently — no manual
	// `docker login` on the box.
	//
	// Unscoped: the docker config file is global to the host, so
	// (name → url+auth) pairs are singleton per host. Two scopes
	// declaring the same registry name would clobber each other —
	// the unscoped contract makes the duplicate detection at
	// /apply trivial.
	KindRegistry Kind = "registry"
)

var validKinds = map[Kind]bool{
	KindDeployment:  true,
	KindStatefulset: true,
	KindIngress:     true,
	KindJob:         true,
	KindCronJob:     true,
	KindAsset:       true,
	KindRegistry:    true,
}

// ParseKind returns the canonical Kind for either the singular or plural
// form (deployment / deployments). Unknown kinds return an error.
//
// Singular is tried first so kinds whose name ends in "s" (ingress) are
// not mangled into "ingres" by an unconditional trailing-s strip.
func ParseKind(s string) (Kind, error) {
	k := Kind(strings.ToLower(s))

	if validKinds[k] {
		return k, nil
	}

	if trimmed := Kind(strings.TrimSuffix(string(k), "s")); validKinds[trimmed] {
		return trimmed, nil
	}

	return "", fmt.Errorf("unknown kind %q (valid: deployment, statefulset, ingress, job, cronjob, asset, registry)", s)
}

// DesiredPrefix returns "/desired/<kind>s/" — the prefix covering every
// manifest of a kind across all scopes.
func DesiredPrefix(kind Kind) string {
	return prefixDesired + string(kind) + "s/"
}

// ScopedPrefix returns "/desired/<kind>s/<scope>/" — used to list a
// single (kind, scope) bucket when computing a prune diff.
func ScopedPrefix(kind Kind, scope string) string {
	return DesiredPrefix(kind) + scope + "/"
}

// DesiredKey returns the etcd key for a manifest. Scoped kinds get the
// extra path segment; unscoped kinds keep the original flat layout.
func DesiredKey(kind Kind, scope, name string) string {
	if IsScoped(kind) {
		return ScopedPrefix(kind, scope) + name
	}

	return DesiredPrefix(kind) + name
}

// AllDesiredPrefix returns "/desired/" — the root watch key.
func AllDesiredPrefix() string { return prefixDesired }

// NodeHealthKey returns "/actual/nodes/<node>/health".
func NodeHealthKey(node string) string {
	return prefixActual + "nodes/" + node + "/health"
}

// NodeContainerKey returns "/actual/nodes/<node>/containers/<id>".
func NodeContainerKey(node, id string) string {
	return prefixActual + "nodes/" + node + "/containers/" + id
}

// PluginManifestKey returns "/plugins/<name>/manifest".
func PluginManifestKey(name string) string {
	return prefixPlugins + name + "/manifest"
}

// PluginsPrefix returns "/plugins/" for listing.
func PluginsPrefix() string { return prefixPlugins }

// StatusKey returns "/status/<kind>s/<name>" — where the reconciler stores
// the runtime data a plugin returned (credentials, URLs, container ids).
// Kept separate from /desired/ so re-applying a manifest doesn't clobber
// state the plugin generated.
func StatusKey(kind Kind, name string) string {
	return prefixStatus + string(kind) + "s/" + name
}

// Config keys.
//
// scope-level config (shared across all resources in a scope) lives
// under "/config/<scope>/_/<KEY>" — the literal "_" is reserved as
// the synthetic "all apps" name to keep prefix listing trivial.
// app-level config lives under "/config/<scope>/<name>/<KEY>" and
// overrides scope-level on conflict at injection time.
//
// Why one tree per (scope, name) bucket:
//   - prefix listing is O(N) on the bucket, not on the whole config
//     space, so `vd config list -s clowk-lp -n web` is fast even
//     when there are many other apps
//   - the watch on a single bucket triggers exactly one reconcile per
//     mutated app, no fan-out filtering on the reconciler side
const configScopeAllName = "_"

// ConfigKey returns the etcd key for one config entry. scope is
// required; when name is empty the entry is scope-level (shared
// across resources in scope). KEY is the env-var name uppercased on
// the way in (the resolver case-folds anyway, but we normalise so
// the listing is deterministic).
func ConfigKey(scope, name, key string) string {
	return ConfigPrefix(scope, name) + key
}

// ConfigPrefix returns the prefix that covers every key under one
// (scope, name) bucket. Scope-only configs live under the synthetic
// "_" name segment so the prefix is well-formed even without an app.
func ConfigPrefix(scope, name string) string {
	if name == "" {
		name = configScopeAllName
	}

	return prefixConfig + scope + "/" + name + "/"
}

// ConfigScopeRoot returns "/config/<scope>/" — the prefix covering
// every config bucket inside a scope, used by handlers that want to
// resolve "all config relevant to this resource" (scope-level + the
// resource's own name-level).
func ConfigScopeRoot(scope string) string {
	return prefixConfig + scope + "/"
}

// FrozenKey returns "/frozen/<kind>s/<scope>/<name>" — the etcd key
// holding the JSON-encoded list of frozen ordinals for one
// statefulset. Scoped kinds embed the scope segment; unscoped kinds
// (none today) would skip it.
func FrozenKey(kind Kind, scope, name string) string {
	if scope == "" {
		return prefixFrozen + string(kind) + "s/" + name
	}

	return prefixFrozen + string(kind) + "s/" + scope + "/" + name
}

// FrozenScopeRoot returns "/frozen/<kind>s/<scope>/" — used by the
// scope-wipe path to clear every freeze annotation when a scope is
// nuked, so a re-applied scope doesn't inherit phantom freezes from
// a previous tenant.
func FrozenScopeRoot(scope string) string {
	return prefixFrozen + scope + "/"
}

// PATKey returns "/pats/<id>" — the etcd key for one PAT record.
// IDs are the 8-char public prefix of the plain token; collisions
// are negligible at 40 bits of entropy for realistic PAT counts.
func PATKey(id string) string {
	return prefixPATs + id
}

// TriggerKey returns "/triggers/<id>" — one deploy trigger.
func TriggerKey(id string) string {
	return prefixTriggers + id
}

// TriggersPrefix returns "/triggers/" — the listing prefix.
func TriggersPrefix() string {
	return prefixTriggers
}

// PATsPrefix returns "/pats/" — the listing prefix for enumerating
// every PAT on the host. Used by `vd pat list` and any future
// audit / bulk-revoke tooling.
func PATsPrefix() string { return prefixPATs }

// PodIPAddrKey returns "/podips/addr/<ip>" — who holds an address.
func PodIPAddrKey(ip string) string {
	return prefixPodIPs + "addr/" + ip
}

// PodIPPodPrefix returns "/podips/pod/<scope>/<name>/" — every address
// reserved for one statefulset.
func PodIPPodPrefix(scope, name string) string {
	return prefixPodIPs + "pod/" + scope + "/" + name + "/"
}

// PodIPPodKey returns "/podips/pod/<scope>/<name>/<ordinal>" — one pod's
// address.
func PodIPPodKey(scope, name string, ordinal int) string {
	return PodIPPodPrefix(scope, name) + strconv.Itoa(ordinal)
}

// TrafficKey returns "/traffic/<name>" — one traffic document.
func TrafficKey(name string) string { return prefixTraffic + name }

// WirePeerKey returns "/wire/peers/<address>" — one WireGuard peer.
func WirePeerKey(address string) string {
	return prefixWirePeers + address
}

// WirePeersPrefix returns "/wire/peers/" — the listing prefix.
func WirePeersPrefix() string { return prefixWirePeers }
