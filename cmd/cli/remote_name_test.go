package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.voodu.clowk.in/internal/controller"
	"go.voodu.clowk.in/internal/remote"
)

const twoVersions = `deployment "shop" "${VOODU_REMOTE_NAME:-web}" {
  image = "nginx:1"
}

ingress "shop" "${VOODU_REMOTE_NAME:-web}" {
  host    = "${APP_HOST:-shop.dev}"
  service = "${VOODU_REMOTE_NAME:-web}"
  port    = 3000
}
`

func writeManifest(t *testing.T, src string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "web.voodu")

	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	return path
}

// refsOf reads back what goes over SSH, the only thing the server sees.
func refsOf(t *testing.T, stream streamResult) string {
	t.Helper()

	var mans []controller.Manifest

	if err := json.NewDecoder(stream.stdin).Decode(&mans); err != nil {
		t.Fatal(err)
	}

	refs := make([]string, 0, len(mans))

	for _, m := range mans {
		refs = append(refs, string(m.Kind)+"/"+m.Scope+"/"+m.Name)
	}

	return strings.Join(refs, " ")
}

// fakeSSHBuckets puts an `ssh` on PATH that answers every bucket read with
// body, so these tests take the real forward path and reach no server.
func fakeSSHBuckets(t *testing.T, body string) {
	t.Helper()

	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s' '" + body + "'\n"

	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// pipeStdin makes src the standard input of the test.
func pipeStdin(t *testing.T, src string) {
	t.Helper()

	in, err := os.Open(writeManifest(t, src))

	if err != nil {
		t.Fatal(err)
	}

	old := os.Stdin
	os.Stdin = in

	t.Cleanup(func() {
		os.Stdin = old

		_ = in.Close()
	})
}

func TestManifestRemoteName(t *testing.T) {
	cases := []struct {
		info *remote.Info
		want string
	}{
		{nil, ""},
		{&remote.Info{RemoteName: "voodu"}, ""},
		{&remote.Info{RemoteName: "preview"}, "preview"},
		{&remote.Info{RemoteName: "prod"}, "prod"},
	}

	for _, tc := range cases {
		if got := manifestRemoteName(tc.info); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.info, got, tc.want)
		}
	}
}

// apply, diff and delete must agree on the target: a delete that resolves
// another name than the apply deletes the wrong version.
func TestRemoteNamePicksTheResourceOnEveryCommand(t *testing.T) {
	fakeSSHBuckets(t, `{}`)

	// The variable is read-only: the shell does not get a say.
	t.Setenv("VOODU_REMOTE_NAME", "from-shell")

	path := writeManifest(t, twoVersions)

	for remoteName, want := range map[string]string{
		"preview": "deployment/shop/preview ingress/shop/preview",
		"voodu":   "deployment/shop/web ingress/shop/web",
	} {
		for _, cmd := range []string{"apply", "diff", "delete"} {
			for _, target := range []string{path, filepath.Dir(path)} {
				info := &remote.Info{RemoteName: remoteName, Host: "u@h"}

				stream, err := rewriteForStdinStream(info, "", []string{cmd, "-f", target})

				if err != nil {
					t.Fatalf("%s -r %s: %v", cmd, remoteName, err)
				}

				if got := refsOf(t, stream); got != want {
					t.Errorf("%s -r %s: got %q, want %q", cmd, remoteName, got, want)
				}
			}
		}
	}
}

func TestRemoteNameReadsTheBucketOfItsOwnResource(t *testing.T) {
	buckets := map[string]map[string]string{
		"shop/preview": {"APP_HOST": "preview.shop.dev", "VOODU_REMOTE_NAME": "from-bucket"},
		"shop/web":     {"APP_HOST": "www.shop.dev"},
	}

	fetch := func(ref string) (map[string]string, error) { return buckets[ref], nil }

	path := writeManifest(t, twoVersions)

	for remoteName, want := range map[string]string{"preview": "preview.shop.dev", "": "www.shop.dev"} {
		mans, err := loadManifests(fetch, applyFlags{files: []string{path}, remoteName: remoteName})

		if err != nil {
			t.Fatal(err)
		}

		var spec struct{ Host, Service string }

		if err := json.Unmarshal(mans[1].Spec, &spec); err != nil {
			t.Fatal(err)
		}

		if spec.Host != want {
			t.Errorf("%q: host = %q, want %q", remoteName, spec.Host, want)
		}

		if spec.Service != mans[0].Name {
			t.Errorf("%q: ingress points at %q, the deployment is %q", remoteName, spec.Service, mans[0].Name)
		}
	}
}

func TestPruneIsRefusedWhenRemotesShareAScope(t *testing.T) {
	fakeSSHBuckets(t, `{}`)

	shared := writeManifest(t, twoVersions)
	ownScope := writeManifest(t, `deployment "shop-${VOODU_REMOTE_NAME:-prod}" "web" { image = "nginx:1" }`)

	cases := []struct {
		name    string
		remote  string
		args    []string
		refused bool
	}{
		{"apply from a named remote", "preview", []string{"apply", "-f", shared, "--prune"}, true},
		{"apply from the default remote", "voodu", []string{"apply", "-f", shared, "--prune"}, true},
		{"--prune=true", "preview", []string{"apply", "-f", shared, "--prune=true"}, true},
		{"diff", "preview", []string{"diff", "-f", shared, "--prune"}, true},
		{"no prune", "preview", []string{"apply", "-f", shared}, false},
		{"--prune=false", "preview", []string{"apply", "-f", shared, "--prune=false"}, false},
		{"each remote has its scope", "preview", []string{"apply", "-f", ownScope, "--prune"}, false},
		{"on delete it means another thing", "preview", []string{"delete", "-f", shared, "--prune"}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rewriteForStdinStream(&remote.Info{RemoteName: tc.remote, Host: "u@h"}, "", tc.args)

			if refused := err != nil && strings.Contains(err.Error(), "--prune is not safe"); refused != tc.refused {
				t.Errorf("refused = %v (err %v), want %v", refused, err, tc.refused)
			}
		})
	}

	if _, err := loadManifests(nil, applyFlags{files: []string{shared}, applyPrune: true}); err == nil {
		t.Error("a local apply must refuse it too")
	}
}

func TestRemoteNameIsFilledInAPipedDiff(t *testing.T) {
	pipeStdin(t, twoVersions)

	args := []string{"diff", "-f", "-", "--format", "hcl"}

	stream, err := rewriteForStdinStream(&remote.Info{RemoteName: "preview"}, "", args)

	if err != nil {
		t.Fatal(err)
	}

	raw, err := io.ReadAll(stream.stdin)

	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(raw), `deployment "shop" "preview"`) {
		t.Errorf("the server would parse the default:\n%s", raw)
	}

	if !strings.Contains(string(raw), "${APP_HOST:-shop.dev}") {
		t.Errorf("the other variables belong to the server on this path:\n%s", raw)
	}
}

// The server reads app.json and does not know the remote, so the default
// would send a preview to production.
func TestProcfileRefusesTheRemoteName(t *testing.T) {
	var src bytes.Buffer

	gz := gzip.NewWriter(&src)
	tw := tar.NewWriter(gz)

	for name, body := range map[string]string{
		"Procfile":        "web: ./run\n",
		".voodu/app.json": `{"ingress":{"web":{"host":"${VOODU_REMOTE_NAME:-www}.shop.dev"}}}`,
	} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}

		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}

	_ = tw.Close()
	_ = gz.Close()

	err := runProcfileReceive(nil, "shop", &src, false)

	if err == nil || !strings.Contains(err.Error(), "VOODU_REMOTE_NAME") {
		t.Fatalf("err = %v, want a refusal that names the variable", err)
	}
}
