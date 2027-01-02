package redact

import (
	"strings"
	"testing"
)

func TestTextRedactsConfiguredSecretsAndCredentialShapes(t *testing.T) {
	secret := "exact-secret-value-123"
	input := "configured=" + secret +
		" bearer=Bearer abcdefghijklmnop" +
		" key=sk-1234567890abcdef" +
		" api_key=supersecretvalue"
	out := Text(input, []string{secret})
	for _, leaked := range []string{secret, "abcdefghijklmnop", "sk-1234567890abcdef", "supersecretvalue"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("redaction leaked %q in %q", leaked, out)
		}
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("expected redaction marker: %q", out)
	}
	if got := Text("plain message", nil); got != "plain message" {
		t.Fatalf("plain text changed: %q", got)
	}
}

func TestEnvKey(t *testing.T) {
	for _, key := range []string{"OPENAI_API_KEY", "GITHUB_TOKEN", "DB_PASSWORD", "SIGNING_SECRET", "AWS_ACCESS_KEY", "KEY"} {
		if !EnvKey(key) {
			t.Fatalf("expected %q to be credential-like", key)
		}
	}
	for _, key := range []string{"HOME", "PATH", "LANG", "KEYRING_MODE"} {
		if EnvKey(key) {
			t.Fatalf("unexpected credential classification for %q", key)
		}
	}
}
