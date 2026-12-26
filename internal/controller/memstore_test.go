package controller

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

// memStore is an in-memory Store implementation used only by tests in
// this package. It lets us exercise API handlers and the reconciler
// without paying the embedded-etcd startup cost.
type memStore struct {
	mu       sync.Mutex
	kv       map[string]*Manifest
	status   map[string][]byte
	config   map[string]map[string]string // bucket → key:value
	frozen   map[string][]string          // FrozenKey(kind, scope, name) → replica IDs
	pats     map[string]*PAT              // ID → PAT (in-memory mirror of /pats/<id>)
	triggers map[string]*Trigger          // ID → Trigger (mirror of /triggers/<id>)
	podIPs   map[string]string            // PodIPAddrKey / PodIPPodKey → value, as in etcd
	wire     map[string]WirePeer          // address → peer
	traffic  map[string][]byte            // name → document
	rev      int64

	watchers []chan WatchEvent
}

func newMemStore() *memStore {
	return &memStore{
		kv:       map[string]*Manifest{},
		status:   map[string][]byte{},
		config:   map[string]map[string]string{},
		frozen:   map[string][]string{},
		pats:     map[string]*PAT{},
		triggers: map[string]*Trigger{},
		podIPs:   map[string]string{},
		wire:     map[string]WirePeer{},
		traffic:  map[string][]byte{},
	}
}

// configBucketKey is the in-memory equivalent of the etcd
// (scope, name) prefix — flat for the test store, since we never
// need prefix scans here.
func configBucketKey(scope, name string) string {
	if name == "" {
		name = "_"
	}

	return scope + "/" + name
}

func (m *memStore) SetConfig(_ context.Context, scope, name string, vars map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	bucket := make(map[string]string, len(vars))
	for k, v := range vars {
		bucket[k] = v
	}

	m.config[configBucketKey(scope, name)] = bucket

	return nil
}

func (m *memStore) PatchConfig(_ context.Context, scope, name string, vars map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := configBucketKey(scope, name)

	bucket, ok := m.config[key]
	if !ok {
		bucket = map[string]string{}
		m.config[key] = bucket
	}

	for k, v := range vars {
		if v == "" {
			delete(bucket, k)
			continue
		}

		bucket[k] = v
	}

	return nil
}

func (m *memStore) GetConfig(_ context.Context, scope, name string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	bucket, ok := m.config[configBucketKey(scope, name)]
	if !ok {
		return map[string]string{}, nil
	}

	out := make(map[string]string, len(bucket))
	for k, v := range bucket {
		out[k] = v
	}

	return out, nil
}

func (m *memStore) ResolveConfig(ctx context.Context, scope, name string) (map[string]string, error) {
	scopeLevel, _ := m.GetConfig(ctx, scope, "")
	appLevel, _ := m.GetConfig(ctx, scope, name)

	merged := make(map[string]string, len(scopeLevel)+len(appLevel))
	for k, v := range scopeLevel {
		merged[k] = v
	}

	for k, v := range appLevel {
		merged[k] = v
	}

	return merged, nil
}

func (m *memStore) DeleteConfigKey(_ context.Context, scope, name, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	bucket, ok := m.config[configBucketKey(scope, name)]
	if !ok {
		return false, nil
	}

	if _, exists := bucket[key]; !exists {
		return false, nil
	}

	delete(bucket, key)

	return true, nil
}

func (m *memStore) DeleteConfig(_ context.Context, scope, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.config, configBucketKey(scope, name))

	return nil
}

func (m *memStore) GetFrozenReplicaIDs(_ context.Context, kind Kind, scope, name string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	stored := m.frozen[FrozenKey(kind, scope, name)]
	if len(stored) == 0 {
		return nil, nil
	}

	out := make([]string, len(stored))
	copy(out, stored)

	return out, nil
}

func (m *memStore) SetFrozenReplicaIDs(_ context.Context, kind Kind, scope, name string, ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(ids) == 0 {
		delete(m.frozen, FrozenKey(kind, scope, name))

		return nil
	}

	cp := make([]string, len(ids))
	copy(cp, ids)
	m.frozen[FrozenKey(kind, scope, name)] = cp

	return nil
}

func (m *memStore) DeleteFrozenReplicaIDs(_ context.Context, kind Kind, scope, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.frozen, FrozenKey(kind, scope, name))

	return nil
}

func (m *memStore) ReservePodIP(_ context.Context, scope, name string, ordinal int, ip string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	addrKey, podKey := PodIPAddrKey(ip), PodIPPodKey(scope, name, ordinal)

	if _, taken := m.podIPs[addrKey]; taken {
		return false, nil
	}

	if _, held := m.podIPs[podKey]; held {
		return false, nil
	}

	m.podIPs[addrKey] = podRef(scope, name, ordinal)
	m.podIPs[podKey] = ip

	return true, nil
}

func (m *memStore) GetPodIP(_ context.Context, scope, name string, ordinal int) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.podIPs[PodIPPodKey(scope, name, ordinal)], nil
}

func (m *memStore) ReleasePodIP(_ context.Context, scope, name string, ordinal int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.releasePodIPLocked(scope, name, ordinal)

	return nil
}

func (m *memStore) ReleasePodIPs(_ context.Context, scope, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	prefix := PodIPPodPrefix(scope, name)

	for key := range m.podIPs {
		if !strings.HasPrefix(key, prefix) {
			continue
		}

		if ordinal, err := strconv.Atoi(key[len(prefix):]); err == nil {
			m.releasePodIPLocked(scope, name, ordinal)
		}
	}

	return nil
}

// releasePodIPLocked mirrors EtcdStore.ReleasePodIP: the address key goes
// only while it still points at this pod.
func (m *memStore) releasePodIPLocked(scope, name string, ordinal int) {
	podKey := PodIPPodKey(scope, name, ordinal)

	ip, held := m.podIPs[podKey]
	if !held {
		return
	}

	delete(m.podIPs, podKey)

	if addrKey := PodIPAddrKey(ip); m.podIPs[addrKey] == podRef(scope, name, ordinal) {
		delete(m.podIPs, addrKey)
	}
}

// PAT methods — mirror the EtcdStore impl in pat_store.go.
// Defensive copies on Put/Get so test code can mutate returned
// values without back-channel effects (the etcd impl is naturally
// immune since values round-trip through JSON marshaling).

func (m *memStore) PutPAT(_ context.Context, p PAT) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p.ID == "" {
		return nil
	}

	cp := p
	m.pats[p.ID] = &cp

	return nil
}

func (m *memStore) GetPAT(_ context.Context, id string) (*PAT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	p, ok := m.pats[id]
	if !ok {
		return nil, nil
	}

	cp := *p

	return &cp, nil
}

func (m *memStore) ListPATs(_ context.Context) ([]PAT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]PAT, 0, len(m.pats))
	for _, p := range m.pats {
		out = append(out, *p)
	}

	return out, nil
}

func (m *memStore) DeletePAT(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.pats[id]; !ok {
		return false, nil
	}

	delete(m.pats, id)

	return true, nil
}

func (m *memStore) TouchPAT(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	p, ok := m.pats[id]
	if !ok {
		return nil
	}

	p.LastUsedAt = at.UTC()

	return nil
}

func (m *memStore) PutStatus(ctx context.Context, kind Kind, name string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cp := make([]byte, len(data))
	copy(cp, data)
	m.status[StatusKey(kind, name)] = cp

	return nil
}

func (m *memStore) GetStatus(ctx context.Context, kind Kind, name string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	v, ok := m.status[StatusKey(kind, name)]
	if !ok {
		return nil, nil
	}

	cp := make([]byte, len(v))
	copy(cp, v)

	return cp, nil
}

func (m *memStore) DeleteStatus(ctx context.Context, kind Kind, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.status, StatusKey(kind, name))

	return nil
}

func (m *memStore) Put(ctx context.Context, man *Manifest) (*Manifest, error) {
	if err := man.Validate(); err != nil {
		return nil, err
	}

	m.mu.Lock()

	m.rev++
	man.Metadata = &Metadata{UpdatedAt: time.Now().UTC(), Revision: m.rev}

	copy := cloneManifest(man)
	m.kv[DesiredKey(man.Kind, man.Scope, man.Name)] = copy

	ev := WatchEvent{Type: WatchPut, Kind: man.Kind, Scope: man.Scope, Name: man.Name, Manifest: copy, Revision: m.rev}
	watchers := append([]chan WatchEvent(nil), m.watchers...)
	m.mu.Unlock()

	for _, w := range watchers {
		select {
		case w <- ev:
		default:
		}
	}

	return cloneManifest(copy), nil
}

func (m *memStore) Get(ctx context.Context, kind Kind, scope, name string) (*Manifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	v, ok := m.kv[DesiredKey(kind, scope, name)]
	if !ok {
		return nil, nil
	}

	return cloneManifest(v), nil
}

func (m *memStore) Delete(ctx context.Context, kind Kind, scope, name string) (bool, error) {
	m.mu.Lock()

	key := DesiredKey(kind, scope, name)
	_, ok := m.kv[key]

	if ok {
		delete(m.kv, key)
		m.rev++
	}

	ev := WatchEvent{Type: WatchDelete, Kind: kind, Scope: scope, Name: name, Revision: m.rev}
	watchers := append([]chan WatchEvent(nil), m.watchers...)
	m.mu.Unlock()

	if ok {
		for _, w := range watchers {
			select {
			case w <- ev:
			default:
			}
		}
	}

	return ok, nil
}

func (m *memStore) List(ctx context.Context, kind Kind) ([]*Manifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	prefix := DesiredPrefix(kind)

	out := []*Manifest{}

	for k, v := range m.kv {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			out = append(out, cloneManifest(v))
		}
	}

	return out, nil
}

func (m *memStore) ListByScope(ctx context.Context, kind Kind, scope string) ([]*Manifest, error) {
	if !IsScoped(kind) {
		return m.List(ctx, kind)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	prefix := ScopedPrefix(kind, scope)

	out := []*Manifest{}

	for k, v := range m.kv {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			out = append(out, cloneManifest(v))
		}
	}

	return out, nil
}

func (m *memStore) ListAll(ctx context.Context) ([]*Manifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := []*Manifest{}
	for _, v := range m.kv {
		out = append(out, cloneManifest(v))
	}

	return out, nil
}

func (m *memStore) Watch(ctx context.Context) <-chan WatchEvent {
	ch := make(chan WatchEvent, 32)

	m.mu.Lock()
	m.watchers = append(m.watchers, ch)
	m.mu.Unlock()

	go func() {
		<-ctx.Done()

		m.mu.Lock()
		defer m.mu.Unlock()

		for i, w := range m.watchers {
			if w == ch {
				m.watchers = append(m.watchers[:i], m.watchers[i+1:]...)
				break
			}
		}

		close(ch)
	}()

	return ch
}

func (m *memStore) Close() error { return nil }

func cloneManifest(m *Manifest) *Manifest {
	if m == nil {
		return nil
	}

	b, _ := json.Marshal(m)

	var c Manifest
	_ = json.Unmarshal(b, &c)

	return &c
}

// Trigger methods — mirror the EtcdStore impl in trigger_store.go. Defensive
// copies on Put/Get for the same reason the PAT ones make them: the etcd
// implementation round-trips through JSON and is naturally immune, so a test
// store that shares pointers would let a test pass where production fails.

func (m *memStore) PutTrigger(_ context.Context, t Trigger) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if t.ID == "" {
		return nil
	}

	cp := t
	m.triggers[t.ID] = &cp

	return nil
}

func (m *memStore) GetTrigger(_ context.Context, id string) (*Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	t, ok := m.triggers[id]
	if !ok {
		return nil, nil
	}

	cp := *t

	return &cp, nil
}

func (m *memStore) PutTraffic(_ context.Context, name string, document []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.traffic[name] = document

	return nil
}

func (m *memStore) GetTraffic(_ context.Context, name string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.traffic[name], nil
}

func (m *memStore) PutWirePeer(_ context.Context, p WirePeer) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.wire[p.Address] = p

	return nil
}

func (m *memStore) ListWirePeers(_ context.Context) ([]WirePeer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]WirePeer, 0, len(m.wire))
	for _, p := range m.wire {
		out = append(out, p)
	}

	return out, nil
}

func (m *memStore) DeleteWirePeer(_ context.Context, address string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.wire[address]; !ok {
		return false, nil
	}

	delete(m.wire, address)

	return true, nil
}

func (m *memStore) ListTriggers(_ context.Context) ([]Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Trigger, 0, len(m.triggers))
	for _, t := range m.triggers {
		out = append(out, *t)
	}

	return out, nil
}

func (m *memStore) DeleteTrigger(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.triggers[id]; !ok {
		return false, nil
	}

	delete(m.triggers, id)

	return true, nil
}
