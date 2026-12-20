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
	for _, arg := range []string{"admin:blue-otter-42", `"admin:blue-otter-42 tail789"`} {
		hits, err := s.Scan(t.Context(), []byte("header\ncurl -u "+arg+" https://example.invalid"))
		if err != nil || len(hits) == 0 || hits[0].Line != 2 {
			t.Fatalf("missing source finding: %v", err)
		}
	}
}
