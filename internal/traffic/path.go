package traffic

import (
	"regexp"
	"strings"
	"unicode"
)

const maxPath = 200

var (
	digits = regexp.MustCompile(`^[0-9]+$`)
	uuid   = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	hexID  = regexp.MustCompile(`(?i)^[0-9a-f]{12,}$`)
)

// cleanPath cuts the query string, which can carry a token, and keeps the
// path short.
func cleanPath(uri string) string {
	path, _, _ := strings.Cut(uri, "?")
	path, _, _ = strings.Cut(path, "#")

	if path == "" {
		return "/"
	}

	if len(path) > maxPath {
		return strings.ToValidUTF8(path[:maxPath], "") + "…"
	}

	return path
}

// groupPath replaces the ids of a path, so that /users/1 and /users/2 are
// one row. It also keeps tokens out of the files: a password reset link
// has its secret in the path.
func groupPath(path string) string {
	segments := strings.Split(path, "/")

	for i, segment := range segments {
		if isID(segment) {
			segments[i] = ":id"
		}
	}

	return strings.Join(segments, "/")
}

func isID(segment string) bool {
	if digits.MatchString(segment) || uuid.MatchString(segment) || hexID.MatchString(segment) {
		return true
	}

	return strings.Contains(segment, "@") || isToken(segment)
}

// isToken tells a random string from a file name, which has a dot, and
// from the title of an article, which has hyphens and one case.
func isToken(segment string) bool {
	if len(segment) < 16 || strings.Contains(segment, ".") {
		return false
	}

	digit := strings.ContainsFunc(segment, unicode.IsDigit)
	upper := strings.ContainsFunc(segment, unicode.IsUpper)
	lower := strings.ContainsFunc(segment, unicode.IsLower)

	mixed := digit && upper && lower

	return mixed || digit && len(segment) >= 32 && !strings.Contains(segment, "-")
}

// healthPaths are what monitors and load balancers ask for.
var healthPaths = map[string]bool{
	"/up": true, "/health": true, "/healthz": true, "/health_check": true,
	"/healthcheck": true, "/livez": true, "/readyz": true, "/ping": true,
}

func isHealthCheck(path string) bool { return healthPaths[path] }
