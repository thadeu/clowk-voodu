package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"go.voodu.clowk.in/internal/controller"
	"go.voodu.clowk.in/internal/manifest"
	"go.voodu.clowk.in/internal/remote"
)

// manifestStreamCmds are the commands whose `-f PATH` arguments reference
// local files. When forwarding over SSH, we parse the files on the dev
// machine (so ${VAR} expands against the developer's env) and hand the
// result to the remote as a JSON array on stdin.
var manifestStreamCmds = map[string]bool{
	"apply":  true,
	"diff":   true,
	"delete": true,
}

// buildModeDep captures the minimum a source-push step needs: which
// scope/name the server stores this deployment under, which directory
// on the dev machine is the build context, and the parsed manifest's
// spec JSON (shipped to receive-pack via --spec so the build sees
// the right BuildArgs / Dockerfile / Context BEFORE Phase 3 has
// persisted the manifest in the controller). Populated from the
// parsed manifest on the client side — that way ${VAR} expansion
// happens before scope/name reach the server.
type buildModeDep struct {
	Scope    string
	Name     string
	Path     string
	SpecJSON json.RawMessage
}

// streamResult is what rewriteForStdinStream returns: the rewritten
// argv, the serialized manifests ready for SSH stdin, and the list of
// build-mode deployments whose source must reach the server before the
// controller reconciles (empty when every deployment in the apply is
// image-mode).
//
// manifests is the parsed list of every -f input — handed back so
// client-side orchestrators (apply, delete) can render plans without
// re-decoding the JSON body. Populated whenever rewriteForStdinStream
// actually parsed files; nil for the as-is path (stdin pipe, no -f).
type streamResult struct {
	args             []string
	stdin            io.Reader
	buildModeDeploys []buildModeDep
	manifests        []controller.Manifest

	// files are the operator's ORIGINAL `-f` arguments, kept because the
	// rewrite below destroys them: the manifests go over stdin and the
	// forwarded argv says `-f -`. Without carrying them, "which file produced
	// this apply" becomes unanswerable the moment the apply leaves the laptop.
	files []string
}

// rewriteForStdinStream inspects argv for a manifest-consuming command;
// if it finds one with file references, it returns a new argv that says
// `-f - --format json` plus a reader carrying the serialized manifests.
//
// A nil stdin means "forward the argv as-is" — no rewrite was needed.
//
// info/identity address the remote controller: when a manifest declares
// `env_from = [...]`, the buckets are fetched from it over SSH so
// `${VAR}` resolves against the source-of-truth bucket even though the
// HCL is parsed here on the dev machine. nil info → offline (shell-only
// interpolation), which is what the path tests exercise.
func rewriteForStdinStream(info *remote.Info, identity string, args []string) (streamResult, error) {
	cmdIdx := findPrimaryCommand(args)
	if cmdIdx < 0 {
		return streamResult{args: args}, nil
	}

	cmdName := args[cmdIdx]

	if !manifestStreamCmds[cmdName] {
		return streamResult{args: args}, nil
	}

	paths, formatSet, rest := splitFileAndFormatFlags(args)

	if len(paths) == 0 {
		// No `-f` at all — let the remote error normally with its own
		// "at least one -f is required" message.
		return streamResult{args: args}, nil
	}

	// If every reference is already `-`, the user is piping their own
	// stream. Respect it: don't consume stdin twice.
	allStdin := true

	for _, p := range paths {
		if p != "-" {
			allStdin = false
			break
		}
	}

	flags := applyFlags{
		files:      paths,
		format:     formatSet,
		remoteName: manifestRemoteName(info),
		applyPrune: cmdName != "delete" && hasPruneFlag(rest),
	}

	if allStdin {
		return forwardPipedManifest(args, cmdName, flags)
	}

	if formatSet == "" {
		flags.format = "hcl"
	}

	// The SSH-forward path runs before cobra parses args (it's the
	// argv rewriter), so there's no cobra command to back an HTTP
	// /config read. Instead we hand loadManifests an sshBucketFetcher:
	// when a manifest declares `env_from = [...]`, each bucket is read
	// from the remote via `voodu config <ref> get -o json` over SSH and
	// layered into the `${VAR}` interpolation context here on the dev
	// machine — operator shell still wins on collision. nil info (no
	// remote) yields a nil fetcher, i.e. shell-only interpolation.
	mans, err := loadManifests(sshBucketFetcher(info, identity), flags)
	if err != nil {
		return streamResult{}, err
	}

	body, err := json.Marshal(mans)
	if err != nil {
		return streamResult{}, fmt.Errorf("marshal manifests: %w", err)
	}

	rest = append(rest, "-f", "-", "--format", "json")

	result := streamResult{
		args:      rest,
		stdin:     bytes.NewReader(body),
		manifests: mans,
		// Captured BEFORE the rewrite replaced them with `-f -`.
		files: paths,
	}

	if cmdName == "apply" {
		result.buildModeDeploys = extractBuildModeDeploys(mans)
	}

	return result, nil
}

// manifestRemoteName is the value of ${VOODU_REMOTE_NAME} for a command that
// goes to info. The default remote counts as "no name", also when the
// operator types it (`-r voodu`): both spellings are the same destination.
func manifestRemoteName(info *remote.Info) string {
	if info == nil || info.RemoteName == remote.DefaultRemote {
		return ""
	}

	return info.RemoteName
}

// hasPruneFlag reads --prune off an argv that cobra has not parsed yet.
func hasPruneFlag(args []string) bool {
	prune := false

	for _, tok := range args {
		name, value, hasValue := strings.Cut(tok, "=")

		if name != "--prune" {
			continue
		}

		on, err := strconv.ParseBool(value)

		prune = !hasValue || (err == nil && on)
	}

	return prune
}

// forwardPipedManifest handles `-f -`. The server parses these bytes, and it
// does not know which remote the command came through: ${VOODU_REMOTE_NAME}
// would take its default there, and `diff -f - -r preview` would compare with
// production. So the name is filled here, and the rest goes as it came.
//
// Only diff gets that far: apply and delete refuse a piped manifest on a
// remote (runApplyForwarded, runDeleteForwarded).
func forwardPipedManifest(args []string, cmdName string, flags applyFlags) (streamResult, error) {
	// JSON was already parsed by whoever made it.
	if cmdName != "diff" || manifest.Format(flags.format) == manifest.FormatJSON {
		return streamResult{args: args}, nil
	}

	raw, err := io.ReadAll(os.Stdin)

	if err != nil {
		return streamResult{}, fmt.Errorf("read stdin: %w", err)
	}

	raw, err = resolveRemoteName(flags, "<stdin>", raw)

	if err != nil {
		return streamResult{}, err
	}

	return streamResult{args: args, stdin: bytes.NewReader(raw)}, nil
}

// extractBuildModeDeploys returns one entry per build-capable manifest
// (deployment OR statefulset) whose Image field is empty — those are
// the manifests that need source on the server before the controller
// can reconcile. The returned Path is already defaulted ("." for
// root), so callers don't repeat the defaulting logic. Path is
// CWD-relative: the build context is whatever directory the operator
// invoked `voodu apply` from, matching the mental model of
// docker/podman (`docker build .` = "here").
//
// Statefulset is included because postgres/redis/etc. operators may
// want to bake extensions (pgvector, RediSearch) into a custom image
// without a separate CI — same build {} block surface as deployment,
// same receive-pack pipeline.
func extractBuildModeDeploys(mans []controller.Manifest) []buildModeDep {
	var out []buildModeDep

	for _, m := range mans {
		var (
			image string
			build *manifest.BuildSpec
		)

		switch m.Kind {
		case controller.KindDeployment:
			var spec manifest.DeploymentSpec

			if err := json.Unmarshal(m.Spec, &spec); err != nil {
				continue
			}

			image = spec.Image
			build = spec.Build

		case controller.KindStatefulset:
			var spec manifest.StatefulsetSpec

			if err := json.Unmarshal(m.Spec, &spec); err != nil {
				continue
			}

			image = spec.Image
			build = spec.Build

		default:
			continue
		}

		if image != "" {
			continue
		}

		// build.context is what the CLI streams as the build tarball
		// root. Falls back to "." when the manifest declared neither
		// `image` nor `build {}` — applyDefaults synthesises that case
		// already, but we belt-and-suspenders here so a malformed
		// manifest sneaking in via stdin doesn't produce a zero-path.
		path := "."
		if build != nil && build.Context != "" {
			path = build.Context
		}

		out = append(out, buildModeDep{
			Scope:    m.Scope,
			Name:     m.Name,
			Path:     path,
			SpecJSON: m.Spec,
		})
	}

	return out
}

// findPrimaryCommand returns the index of the first non-flag token, the
// thing Cobra would dispatch on. Flag values (`-o json`, `--remote foo`)
// are skipped so we land on the actual verb.
func findPrimaryCommand(args []string) int {
	for i := 0; i < len(args); i++ {
		tok := args[i]

		if !strings.HasPrefix(tok, "-") {
			return i
		}

		if strings.Contains(tok, "=") {
			continue
		}

		if takesValue(tok) && i+1 < len(args) {
			i++
		}
	}

	return -1
}

// splitFileAndFormatFlags pulls every -f/--file value and the last
// --format value out of args, returning the collected paths, the format
// string, and the remaining argv. We strip these because the rewrite
// replaces them with a single `-f -` + `--format json`.
func splitFileAndFormatFlags(args []string) (paths []string, format string, rest []string) {
	rest = make([]string, 0, len(args))

	i := 0
	for i < len(args) {
		tok := args[i]

		switch {
		case tok == "-f" || tok == "--file":
			if i+1 < len(args) {
				paths = append(paths, args[i+1])
				i += 2

				continue
			}

			i++

		case strings.HasPrefix(tok, "-f="):
			paths = append(paths, strings.TrimPrefix(tok, "-f="))
			i++

		case strings.HasPrefix(tok, "--file="):
			paths = append(paths, strings.TrimPrefix(tok, "--file="))
			i++

		case tok == "--format":
			if i+1 < len(args) {
				format = args[i+1]
				i += 2

				continue
			}

			i++

		case strings.HasPrefix(tok, "--format="):
			format = strings.TrimPrefix(tok, "--format=")
			i++

		default:
			rest = append(rest, tok)
			i++
		}
	}

	return paths, format, rest
}
