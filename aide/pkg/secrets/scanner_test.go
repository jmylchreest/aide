package secrets

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/praetorian-inc/titus"
)

func TestGuard(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		"ghp_" + strings.Repeat("aB12cD", 6),
		"password=Y9x4T8Pz7nW3B6q2",
		"api_key=Y9x4T8Pz7nW3B6q2",
		"token=Y9x4T8Pz7nW3B6q2",
		"password=blue-otter-42",
		"DB_PASSWORD=blue-otter-42",
		"--password=blue-otter-42",
		"--api-key blue-otter-42",
		"Authorization: Bearer blue-otter-42",
		"Authorization: Basic Zm9vOmJhcg==",
		"postgres://user:blue-otter-42@localhost/db",
		"The password is blue-otter-42",
		"-----BEGIN OPENSSH PRIVATE KEY-----",
		"password=\"blue-otter-42\"",
		"token: blue-otter-42",
	} {
		t.Run(value[:3], func(t *testing.T) {
			t.Parallel()
			var rejected *RejectionError
			err := Check(struct {
				Content    string
				References []string
			}{"safe", []string{value}})
			if !errors.As(err, &rejected) || rejected.Field != "References" || strings.Contains(err.Error(), value) {
				t.Errorf("expected safe References rejection, got %v", err)
			}
		})
	}
}

func TestGitHubActionsIDTokenPermission(t *testing.T) {
	for _, details := range []string{
		"permissions:\n  id-token: write\n  contents: read",
		"Release jobs: contents: write, id-token: write (OIDC for Sigstore/cloud auth), packages: write. Use OIDC with id-token: write for AWS/GCP/Azure auth instead of stored access keys.",
		"Grant `id-token: write` only to the publishing job.",
		"Use a job with `permissions: id-token: write` and no API token.",
		"Publish with job permissions: id-token: write: run NuGet/login@v1.",
	} {
		if err := Check(struct{ Details string }{details}); err != nil {
			t.Errorf("%q: %v", details, err)
		}
	}
	for _, input := range []string{
		"token: write", "client-id-token: write", "id-token=write",
		"id-token: write-secret", "id-token: write\n  continued-secret",
		"Use id-token: write\n  continued-secret", "- id-token: write secret",
		"id-token: write:secret", "id-token: write&secret",
		"id-token: write, token: blue-otter-42",
	} {
		var rejected *RejectionError
		if err := Check(input); !errors.As(err, &rejected) {
			t.Errorf("expected rejection for %q, got %v", input, err)
		}
	}
}

func TestReferences(t *testing.T) {
	for _, s := range []string{
		"password=$DB_PASSWORD",
		"password=\"$" + "{DB_PASSWORD}\"",
		"password=process.env.DB_PASSWORD",
		"password=<redacted>",
		"token: [REDACTED]",
		"token=$TOKEN",
		"password=op://vault/item/password",
		"the token is stored in a vault",
		"password is required",
		"blue-otter-42",
	} {
		if err := Check(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestCancelledScan(t *testing.T) {
	s, err := New(false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Scan(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func BenchmarkCheck(b *testing.B) {
	if err := Check("warmup"); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if err := Check("Use environment variable $DB_PASSWORD when opening the database."); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCold(b *testing.B) {
	for b.Loop() {
		s, err := New(false)
		if err != nil {
			b.Fatal(err)
		}
		_ = s.Close()
	}
}

func TestIncompleteScanDiscardsMatcher(t *testing.T) {
	var g guardScanner
	if _, err := g.scan([]byte("safe")); err != nil {
		t.Fatal(err)
	}
	g.warned.Store(true)
	previous := g.engine
	if _, err := g.scan([]byte("safe")); err != nil || g.engine == previous {
		t.Fatal("expected fresh scan after warning")
	}
	g.warned.Store(true)
	if hits, err := g.scan([]byte("password=" + "blue-otter-42")); !errors.Is(err, errIncomplete) || len(hits) == 0 || g.engine != nil {
		t.Fatal("detection should fail closed without retry")
	}
}

func TestDeclaredSecretIsSeparateFromProviderMask(t *testing.T) {
	const source = "account=alice key=blue-otter-42"
	rule := &titus.Rule{ID: "test.provider", SecretGroup: "key"}
	raw := &titus.Match{RuleID: rule.ID, NamedGroups: map[string][]byte{"account": []byte("alice"), "key": []byte("blue-otter-42")}}
	raw.Location.Offset.End = int64(len(source))
	hits := safeMatches([]*titus.Match{raw}, []byte(source), secretGroups([]*titus.Rule{rule}))
	if len(hits) != 1 || hits[0].start != 0 || hits[0].end != len(source) {
		t.Fatal("unexpected provider mask")
	}
	values := make(credentialValues)
	if !values.collect(source, hits) || redact("alice uses blue-otter-42", nil, values) != "alice uses "+RedactedSecret {
		t.Fatal("failed to select the declared credential")
	}
}

func TestUserPasswordFinding(t *testing.T) {
	s, err := New(false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, arg := range []string{"-u admin:blue-otter-42", `-u "admin:blue-otter-42 tail789"`, "-uadmin:blue-otter-42", "--user :blue-otter-42", `-u admin:"blue-otter-42"`} {
		hits, err := s.Scan(t.Context(), []byte("header\ncurl "+arg+" https://example.invalid"))
		if err != nil || len(hits) == 0 || hits[0].Line != 2 {
			t.Fatalf("missing source finding: %v", err)
		}
	}
}

func TestAuthorizationAndReferenceFindings(t *testing.T) {
	s, err := New(false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const source = "Use password: $DB_PASSWORD for testing\nUse `password: [REDACTED-SECRET]` for testing\nAuthorization: Basic YWRtaW46Ymx1ZS1vdHRlci00Mg==\n"
	data := []byte(source)
	hits, err := s.Scan(t.Context(), data)
	if err != nil || len(hits) == 0 || string(data) != source {
		t.Fatalf("unexpected scan: %v", err)
	}
	for _, h := range hits {
		if h.Line != 3 {
			t.Fatalf("false positive on line %d", h.Line)
		}
	}
}

func TestCommandSpecificUserOptions(t *testing.T) {
	s, err := New(false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const source = "git push -u git@example.invalid:team/repo.git main\ndocker run --user 1000:1000 app\ncurl -su user:blue-otter-42\ncurl -u \\\n  user:blue-otter-42\n"
	data := []byte(source)
	hits, err := s.Scan(t.Context(), data)
	if err != nil || len(hits) != 2 || hits[0].Line != 3 || hits[1].Line != 5 || string(data) != source {
		t.Fatalf("unexpected command findings: %v, %v", hits, err)
	}
}

func TestCurlSourceLocations(t *testing.T) {
	s, err := New(false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const source = `header
docker exec toolbox curl "--user" admin:blue-otter-42
curl https://example.invalid # curl -U proxy:blue-otter-42
"curl" "--proxy-user=admin:blue-otter-42"
`
	data := []byte(source)
	hits, err := s.Scan(t.Context(), data)
	if err != nil || len(hits) != 3 || string(data) != source {
		t.Fatalf("expected three read-only findings, got %d, %v", len(hits), err)
	}
	for i, h := range hits {
		if h.Line != i+2 || h.start < 0 || source[h.start:h.end] != "blue-otter-42" || h.Column != h.start-strings.LastIndexByte(source[:h.start], '\n') {
			t.Errorf("wrong position at %d:%d", h.Line, h.Column)
		}
	}
}
