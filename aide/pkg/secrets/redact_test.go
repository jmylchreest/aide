package secrets

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestRedaction(t *testing.T) {
	marker := RedactedSecret
	token := "ghp_" + strings.Repeat("aB12cD", 6)
	for _, tc := range []struct{ input, want string }{
		{`{"password":"blue-otter-42","field":"ok"}`, `{"password":"` + marker + `","field":"ok"}`},
		{"Use `password=blue-otter-42` repeat blue-otter-42", "Use `password=" + marker + "` repeat " + marker},
		{"https://example.invalid/?token=&password=blue-otter-42&mode=readonly", "https://example.invalid/?token=&password=" + marker + "&mode=readonly"},
		{"password=blue-otter-42 (repeat blue-otter-42)", "password=" + marker + " (repeat " + marker + ")"},
		{"Use https://example.invalid/?token=blue-otter-42&mode=readonly#help", "Use https://example.invalid/?token=" + marker + "&mode=readonly#help"},
		{"https://example.invalid/?v=1&api_key=blue%20otter&token=other-987#help", "https://example.invalid/?v=1&api_key=" + marker + "&token=" + marker + "#help"},
		{"password=\"a,b;c\"", "password=\"" + marker + "\""},
		{"Deploy with " + token + " tomorrow", "Deploy with " + marker + " tomorrow"},
		{"écran DB_PASSWORD=blue-otter-42", "écran DB_PASSWORD=" + marker},
		{"password=\"blue otter 42\"", "password=\"" + marker + "\""},
		{"--password 'blue otter 42'", "--password '" + marker + "'"},
		{"Authorization: Bearer blue-otter-42", "Authorization: Bearer " + marker},
		{"postgres://admin:blue-otter-42@db:5432/app", "postgres://admin:" + marker + "@db:5432/app"},
		{"postgres://user:blue-otter-42@localhost/db", "postgres://user:" + marker + "@localhost/db"},
		{"https://admin:blue-otter-42@localhost/", "https://admin:" + marker + "@localhost/"},
		{"one password=\"blue-otter-42\" token=second-456", "one password=\"" + marker + "\" token=" + marker},
		{"token=" + token + " password=other-9", "token=" + marker + " password=" + marker},
		{"key:\n-----BEGIN PRIVATE KEY-----\nnot-real\n-----END PRIVATE KEY-----\nend", "key:\n" + marker + "\nend"},
	} {
		s := tc.input
		changed, err := Sanitize(&s, &s)
		if err != nil || !changed || s != tc.want {
			t.Errorf("%q => %q, want %q: %v", tc.input, s, tc.want, err)
			continue
		}
		if changed, err := Sanitize(&s, &s); changed || err != nil || s != tc.want {
			t.Errorf("not idempotent: %v", err)
		}
	}
}

func TestEmptyQueryCredentials(t *testing.T) {
	for _, s := range []string{"https://example.invalid/?token=&mode=readonly", "https://example.invalid/?token=#help"} {
		original := s
		if changed, err := Sanitize(&s, &s); changed || err != nil || s != original {
			t.Errorf("unexpected empty query edit %q: %v", s, err)
		}
	}
}

func TestIncompleteCredentials(t *testing.T) {
	for _, input := range []string{
		"password: |\n  blue-otter-42",
		"DB_PASSWORD: >-\r\n  blue-otter-42",
		"password: |2+ # comment\n  blue-otter-42",
		"DB_PASSWORD=\"blue-otter-42\"tail789",
		"Use --password 'blue-otter'\"tail789\"",
		"password=\"[REDACTED-SECRET]\"tail789",
		"password=&tail789",
		"password: $DB_PASSWORD\n  tail789",
		"Authorization: Basic invalid!",
		"password: $DB_PASSWORD,tail789",
		"password: [REDACTED-SECRET]tail789\\ more",
		"password=\"\"tail789",
		"password=\"blue-otter-42\",tail789",
		"DB_PASSWORD=\"blue-otter-42\",\"tail789\"",
		"Use --password \"blue-otter-42\",\"tail789\"",
	} {
		s := input
		if changed, err := Sanitize(&s, &s); changed || err == nil || s != input {
			t.Errorf("expected rejection for %q", input)
		}
	}
}

func TestSafePlaceholders(t *testing.T) {
	for _, marker := range []string{"[REDACTED]", RedactedSecret} {
		for _, s := range []string{"password=\"" + marker + "\"", "Authorization: Bearer " + marker, "postgres://admin:" + marker + "@db/app"} {
			if err := Check(s); err != nil {
				t.Errorf("%s: %v", s, err)
			}
		}
	}
}

func TestUnsafeRedactionLeavesOriginalIntact(t *testing.T) {
	record := struct {
		Content string
		Tag     string
	}{"staging password=blue-otter-42", "token=unsafe-value"}
	before := record
	if changed, err := Sanitize(&record, &record.Content); changed || err == nil || record != before {
		t.Fatal("partial edit escaped")
	}
	for _, s := range []string{
		"DB_PASSWORD=blue-otter-42,tail789",
		"DB_PASSWORD=blue-otter-42;tail789",
		"DB_PASSWORD=blue-otter-42#tail789",
		"password=[REDACTED-SECRET],tail789",
		"Use --password=blue\\ tail789",
		"password=pa'ssW01",
		"password=\"unterminated\nmore text",
		"-----BEGIN PRIVATE KEY-----\nremaining material",
		"ghp_" + strings.Repeat("aB12cD", 6),
	} {
		if changed, err := Sanitize(&s, &s); changed || err == nil {
			t.Fatal("expected unsafe or empty redaction to fail")
		}
	}
}

func TestRepeatedSecretInMetadataRejectsWholeWrite(t *testing.T) {
	r := struct {
		Content string
		Tags    []string
	}{"password=blue-otter-42", []string{"blue-otter-42"}}
	original := r.Content
	if changed, err := Sanitize(&r, &r.Content); changed || err == nil || r.Content != original {
		t.Fatal("unlabelled copy in immutable field survived")
	}
}

func TestCredentialVariantsInMetadata(t *testing.T) {
	for _, tc := range []struct{ content, tag string }{
		{"password=red!", "red"},
		{"Authorization: Basic YWRtaW46Ymx1ZS1vdHRlci00Mg==", "blue-otter-42"},
		{"https://example.invalid/?token=blue%2Dotter%2D42.", "blue-otter-42"},
		{"https://example.invalid/?token=blue%20otter", "blue otter"},
		{`{"password":"blue\u002dotter"}`, "blue-otter"},
	} {
		r := struct{ Content, Tag string }{tc.content, tc.tag}
		before := r
		if changed, err := Sanitize(&r, &r.Content); changed || err == nil || r != before {
			t.Fatal("expected atomic rejection for metadata copy")
		}
	}
}

func TestDirectSpanDoesNotNeedWordBoundaries(t *testing.T) {
	// Only the first embedded occurrence was reported by the detector.
	const text = "xredy red redirection xredy"
	got := redact(text, []interval{{1, 4}}, credentialValues{"red": {}})
	if got != "x"+RedactedSecret+"y "+RedactedSecret+" redirection xredy" {
		t.Fatalf("unexpected span mask %q", got)
	}
}

func TestCrossFieldDetectionRejectsWrite(t *testing.T) {
	r := struct{ Content, Details string }{"key: -----BEGIN PRIVATE KEY-----", "material\n-----END PRIVATE KEY-----"}
	before := r
	if changed, err := Sanitize(&r, &r.Content, &r.Details); changed || err == nil || r != before {
		t.Fatal("split key was not rejected atomically")
	}
}

func TestIndependentFieldContext(t *testing.T) {
	for _, details := range []string{"  safe text", "\n    indented text", "  repeat blue-otter-42"} {
		r := struct{ Decision, Details string }{"password: blue-otter-42", details}
		if changed, err := Sanitize(&r, &r.Decision, &r.Details); err != nil || !changed || r.Decision != "password: "+RedactedSecret || r.Details != strings.ReplaceAll(details, "blue-otter-42", RedactedSecret) {
			t.Errorf("unexpected cross-field context: %v", err)
		}
	}
}

func TestCredentialArgumentInMetadata(t *testing.T) {
	r := struct{ Content, Tag string }{"curl -u admin:blue-otter-42 https://example.invalid", "blue-otter-42"}
	before := r
	if changed, err := Sanitize(&r, &r.Content); err == nil || changed || r != before {
		t.Fatal("credential copy in metadata escaped")
	}
}

func TestBasicPasswordCopies(t *testing.T) {
	const password = "blue:otter-42"
	header := base64.StdEncoding.EncodeToString([]byte("name:" + password))
	for _, tc := range []struct{ scheme, want string }{
		{"Basic", RedactedSecret}, {"Bearer", password},
	} {
		text := "Authorization: " + tc.scheme + " " + header + " repeat " + password
		changed, err := Sanitize(&text, &text)
		if err != nil || !changed || text != "Authorization: "+tc.scheme+" "+RedactedSecret+" repeat "+tc.want {
			t.Errorf("unexpected %s redaction: %v", tc.scheme, err)
		}
	}
}
