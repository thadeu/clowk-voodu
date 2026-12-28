package manifestrefs

import (
	"fmt"
	"regexp"
	"strings"
)

// RemoteNameVar is the read-only variable that holds the name of the remote
// an apply goes to: `preview` for `vd apply -r preview`. It is undefined on
// the default remote, on a local apply and on a GitHub push, so the
// `:-default` of the manifest is what those get.
const RemoteNameVar = "VOODU_REMOTE_NAME"

var (
	remoteNamePattern = regexp.MustCompile(`\$\{` + RemoteNameVar + `(?::-([^}]*))?\}`)

	// usableRemoteName keeps to what is safe inside a label. git accepts more
	// (`team/prod`), and a slash would read as a second part of `scope/name`.
	usableRemoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// UsesRemoteName reports whether raw reads ${VOODU_REMOTE_NAME}.
func UsesRemoteName(raw []byte) bool {
	return remoteNamePattern.Match(raw)
}

// ExpandRemoteName replaces ${VOODU_REMOTE_NAME} in a manifest's raw bytes.
// An empty remoteName means "undefined".
//
// It is a pass of its own, before every other reader of the file, for two
// reasons. The shell and the config buckets feed Interpolate, so a variable
// that is gone by then can not be overridden by them. And the bucket of a
// resource is found by its labels, so the labels must hold their real value
// before anyone looks for the bucket.
func ExpandRemoteName(raw []byte, remoteName string) ([]byte, error) {
	if !UsesRemoteName(raw) {
		return raw, nil
	}

	if remoteName != "" && !usableRemoteName.MatchString(remoteName) {
		return nil, fmt.Errorf("remote %q can not be used as ${%s}: use only letters, numbers, '.', '_' and '-' in its name", remoteName, RemoteNameVar)
	}

	noDefault := false

	out := remoteNamePattern.ReplaceAllStringFunc(string(raw), func(match string) string {
		if remoteName != "" {
			return remoteName
		}

		if !strings.Contains(match, ":-") {
			noDefault = true

			return match
		}

		return remoteNamePattern.FindStringSubmatch(match)[1]
	})

	if noDefault {
		return nil, fmt.Errorf("${%s} is undefined here: only `-r <remote>` with a remote other than the default sets it. Give it a default: ${%s:-web}", RemoteNameVar, RemoteNameVar)
	}

	return []byte(out), nil
}

// RemotesShareScope reports whether the manifest separates remotes by the
// NAME of a resource inside one scope. There, a prune of the scope from one
// remote deletes the resources of the others.
func RemotesShareScope(filename string, raw []byte) bool {
	const probe = "voodu-remote-name-probe"

	expanded, err := ExpandRemoteName(raw, probe)
	if err != nil {
		return false
	}

	for _, ref := range ResourceRefs(filename, expanded) {
		scope, name, _ := strings.Cut(ref, "/")

		if strings.Contains(name, probe) && !strings.Contains(scope, probe) {
			return true
		}
	}

	return false
}
