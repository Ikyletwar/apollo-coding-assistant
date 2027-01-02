// Package redact provides small helpers for keeping configured secrets and
// common credential-shaped tokens out of approval previews and diagnostics.
package redact

import (
	"regexp"
	"sort"
	"strings"
)

const masked = "[REDACTED]"

var (
	bearerPattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/\-=]{8,}`)
	keyPattern    = regexp.MustCompile(`\b(?:sk|pk|ghp|gho|ghu|ghs|glpat|xox[baprs])-[A-Za-z0-9_\-]{8,}\b`)
	assignPattern = regexp.MustCompile(`(?i)(\b(?:api[_-]?key|access[_-]?token|auth[_-]?token|secret|password|authorization)\b\s*[:=]\s*["']?)([^\s"']{4,})`)
)

// Text replaces configured secret values and common credential tokens with a
// fixed marker. Longer configured values are replaced first so overlapping
// secrets cannot leave fragments behind.
func Text(text string, secretValues []string) string {
	if text == "" {
		return text
	}
	secrets := make([]string, 0, len(secretValues))
	seen := make(map[string]bool, len(secretValues))
	for _, secret := range secretValues {
		secret = strings.TrimSpace(secret)
		if secret == "" || seen[secret] {
			continue
		}
		seen[secret] = true
		secrets = append(secrets, secret)
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	out := text
	for _, secret := range secrets {
		out = strings.ReplaceAll(out, secret, masked)
	}
	out = bearerPattern.ReplaceAllString(out, "${1}"+masked)
	out = keyPattern.ReplaceAllString(out, masked)
	out = assignPattern.ReplaceAllString(out, "${1}"+masked)
	return out
}

// EnvKey reports whether an environment variable name looks credential-bearing
// and should not be inherited by untrusted child processes.
func EnvKey(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	if upper == "" {
		return false
	}
	for _, marker := range []string{
		"API_KEY", "APIKEY", "SECRET", "TOKEN", "PASSWORD", "PASSWD",
		"CREDENTIAL", "PRIVATE_KEY", "ACCESS_KEY", "AUTH_KEY", "AUTHORIZATION",
	} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return upper == "KEY" || strings.HasSuffix(upper, "_KEY") || strings.HasPrefix(upper, "KEY_")
}
