package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
)

// Run identical examples through source analysis, the legacy audit and
// both persistence paths. A clean audit alone cannot detect a shared miss.
func TestCredentialMatrix(t *testing.T) {
	const password = "blue-otter-42"
	const basic = "YWRtaW46Ymx1ZS1vdHRlci00Mg=="
	lines := make([]string, 0, 82)
	for _, key := range []string{"accessToken", "refreshToken", "idToken", "IDToken", "OAuthToken", "dbPassword", "access_token", "refresh-token", "apiKey", "clientSecret"} {
		for _, form := range []string{`{"%s":"%s"}`, "%s: %s", "%s=%s"} {
			lines = append(lines, fmt.Sprintf(form, key, password))
		}
	}
	for _, scheme := range []string{"Basic", "Bearer", "Token", "ApiKey"} {
		value := password
		if scheme == "Basic" {
			value = basic
		}
		for _, form := range []string{`{"Authorization":"%s %s"}`, `'authorization': '%s %s'`, `Authorization: %s %s`, `Authorization = "%s %s"`, `{"Authorization": "  %s %s"}`} {
			lines = append(lines, fmt.Sprintf(form, scheme, value))
		}
	}
	for _, command := range []string{"curl", "docker exec toolbox curl", "docker run --rm --entrypoint curl myimage", "docker run --env-file config.env --entrypoint curl myimage", "podman run --entrypoint=/usr/bin/curl app", "docker run --rm curlimages/curl", "kubectl exec toolbox -c pod -- curl", "kubectl -n test exec -it toolbox -- curl"} {
		for _, option := range []string{"-u", "--user", "-U", `"--proxy-user"`} {
			lines = append(lines, command+" "+option+" admin:"+password)
		}
	}
	root := t.TempDir()
	path := filepath.Join(root, "samples.txt")
	source := strings.Join(lines, "\n")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	hits, _, err := findings.AnalyzeSecrets(findings.SecretsConfig{ProjectRoot: root, Paths: []string{root}, SkipValidation: true})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	for _, hit := range hits {
		seen[hit.Line] = true
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != source {
		t.Fatal("source modified")
	}
	db, err := NewBoltStore(filepath.Join(t.TempDir(), "matrix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	label := strings.NewReplacer(password, "VALUE", basic, "BASIC")
	mask := strings.NewReplacer(password, secrets.RedactedSecret, basic, secrets.RedactedSecret)
	for i, line := range lines {
		id := fmt.Sprintf("sample-%d", i)
		t.Run(label.Replace(line), func(t *testing.T) {
			if !seen[i+1] {
				t.Error("missing source finding")
			}
			m := &memory.Memory{ID: id, Content: line, Category: memory.CategoryLearning}
			var legacy secrets.Report
			if err := legacy.Inspect("memory", id, m); err != nil || len(legacy.Issues) != 1 {
				t.Error("missing legacy audit issue")
			}
			want := mask.Replace(line)
			if err := db.AddMemory(m); err != nil {
				t.Error(err)
			}
			if got, err := db.GetMemory(id); err != nil || got.Content != want {
				t.Error("incorrect memory redaction")
			}
			d := &memory.Decision{Topic: id, Decision: "Use " + password, Details: line}
			if err := db.SetDecision(d); err != nil {
				t.Error(err)
			}
			if got, err := db.GetDecision(id); err != nil || got.Details != want || got.Decision != "Use "+secrets.RedactedSecret {
				t.Error("incorrect decision or repeated password redaction")
			}
		})
	}
	if report, err := db.AuditSecrets(t.Context()); err != nil || len(report.Issues) != 0 || report.Scanned != uint64(2*len(lines)) {
		t.Error("unexpected post-write audit")
	}
}
