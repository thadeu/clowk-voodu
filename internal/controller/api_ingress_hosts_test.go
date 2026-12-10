package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func ingressManifest(t *testing.T, name string, spec map[string]any) *Manifest {
	t.Helper()

	raw, err := json.Marshal(spec)

	if err != nil {
		t.Fatal(err)
	}

	return &Manifest{Kind: KindIngress, Scope: "ws", Name: name, Spec: raw}
}

func TestIngressHostsShareWithDifferentPaths(t *testing.T) {
	api, _ := newTestAPI(t)

	manifests := []*Manifest{
		ingressManifest(t, "api", map[string]any{"host": "52.67.32.220", "service": "api", "port": 8080}),
		ingressManifest(t, "turbo", map[string]any{
			"host": "52.67.32.220", "service": "turbo", "port": 8090,
			"locations": []map[string]any{{"path": "/v3/newCall"}},
		}),
	}

	if err := api.checkIngressHostCollisions(context.Background(), manifests); err != nil {
		t.Fatalf("a catch-all and a location share the host: %v", err)
	}
}

func TestIngressHostsShareWithStoredOwner(t *testing.T) {
	api, store := newTestAPI(t)

	owner := ingressManifest(t, "api", map[string]any{"host": "52.67.32.220"})

	if _, err := store.Put(context.Background(), owner); err != nil {
		t.Fatal(err)
	}

	turbo := ingressManifest(t, "turbo", map[string]any{
		"host": "52.67.32.220", "locations": []map[string]any{{"path": "/v3/newCall"}},
	})

	if err := api.checkIngressHostCollisions(context.Background(), []*Manifest{turbo}); err != nil {
		t.Fatalf("turbo takes a path of the host of api: %v", err)
	}

	other := ingressManifest(t, "other", map[string]any{"host": "52.67.32.220"})

	err := api.checkIngressHostCollisions(context.Background(), []*Manifest{other})

	if err == nil || !strings.Contains(err.Error(), "already owned by ws/api") {
		t.Fatalf("two catch-alls on one host must fail, got %v", err)
	}
}

func TestIngressHostsCollide(t *testing.T) {
	cases := map[string][2]map[string]any{
		"two catch-alls": {
			{"host": "x.com"},
			{"host": "x.com", "locations": []map[string]any{{"path": "/"}}},
		},
		"same path": {
			{"host": "x.com", "locations": []map[string]any{{"path": "/api"}}},
			{"host": "x.com", "locations": []map[string]any{{"path": "/api/"}}},
		},
		"tcp route": {
			{"host": "x.com", "tcp": map[string]any{"listen": 5432}, "tls": map[string]any{"provider": "letsencrypt"}},
			{"host": "x.com", "locations": []map[string]any{{"path": "/api"}}},
		},
		"different tls": {
			{"host": "x.com", "tls": map[string]any{"provider": "letsencrypt", "email": "a@x.com"}},
			{"host": "x.com", "locations": []map[string]any{{"path": "/api"}}},
		},
	}

	for name, specs := range cases {
		t.Run(name, func(t *testing.T) {
			api, _ := newTestAPI(t)

			manifests := []*Manifest{ingressManifest(t, "a", specs[0]), ingressManifest(t, "b", specs[1])}

			err := api.checkIngressHostCollisions(context.Background(), manifests)

			if err == nil || !strings.Contains(err.Error(), "claimed by both ws/a and ws/b") {
				t.Fatalf("want a collision, got %v", err)
			}
		})
	}
}

func TestIngressHostsReapplyIsAnUpdate(t *testing.T) {
	api, store := newTestAPI(t)

	owner := ingressManifest(t, "api", map[string]any{"host": "x.com"})

	if _, err := store.Put(context.Background(), owner); err != nil {
		t.Fatal(err)
	}

	if err := api.checkIngressHostCollisions(context.Background(), []*Manifest{owner}); err != nil {
		t.Fatalf("re-apply of the same ingress: %v", err)
	}
}
