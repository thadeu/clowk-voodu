package manifestrefs

import (
	"strings"
	"testing"
)

func TestExpandRemoteName(t *testing.T) {
	cases := []struct {
		name, src, remote, want, wantErr string
	}{
		{"named remote wins over the default", `"${VOODU_REMOTE_NAME:-web}"`, "preview", `"preview"`, ""},
		{"no name takes the default", `"${VOODU_REMOTE_NAME:-web}"`, "", `"web"`, ""},
		{"no name takes an empty default", `"a${VOODU_REMOTE_NAME:-}"`, "", `"a"`, ""},
		{"no default with a name", `"go-${VOODU_REMOTE_NAME}"`, "staging", `"go-staging"`, ""},
		{"no default and no name", `"${VOODU_REMOTE_NAME}"`, "", "", "undefined here"},
		{"every occurrence", `${VOODU_REMOTE_NAME:-a} ${VOODU_REMOTE_NAME:-b}`, "", `a b`, ""},
		{"other variables stay", `${APP_HOST:-x} ${VOODU_REMOTE_NAME_X:-y}`, "preview", `${APP_HOST:-x} ${VOODU_REMOTE_NAME_X:-y}`, ""},
		{"a slash can not be in a label", `"${VOODU_REMOTE_NAME:-web}"`, "team/prod", "", `remote "team/prod"`},
		{"a strange remote is fine when nothing reads it", `"web"`, "team/prod", `"web"`, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExpandRemoteName([]byte(tc.src), tc.remote)

			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if string(got) != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRemotesShareScope(t *testing.T) {
	cases := []struct {
		name, src string
		want      bool
	}{
		{"in the name", `deployment "shop" "${VOODU_REMOTE_NAME:-web}" {}`, true},
		{"in part of the name", `ingress "shop" "go-${VOODU_REMOTE_NAME:-web}" {}`, true},
		{"in the scope", `deployment "shop-${VOODU_REMOTE_NAME:-prod}" "web" {}`, false},
		{"in both", `deployment "${VOODU_REMOTE_NAME:-shop}" "${VOODU_REMOTE_NAME:-web}" {}`, false},
		{"only in a value", `deployment "shop" "web" { image = "x:${VOODU_REMOTE_NAME:-latest}" }`, false},
		{"not used", `deployment "shop" "web" {}`, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RemotesShareScope("web.voodu", []byte(tc.src)); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
