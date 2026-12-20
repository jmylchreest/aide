package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/observe"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	bolt "go.etcd.io/bbolt"
)

func TestGuardPersistence(t *testing.T) {
	s, err := NewCombinedStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bad := "password=" + "blue-otter-42"
	blocked := func(err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), "otter") {
			t.Fatalf("expected safe rejection, got %v", err)
		}
	}
	m := &memory.Memory{Content: "ghp_" + strings.Repeat("aB12cD", 6)}
	blocked(s.AddMemory(m))
	m.Content = "safe"
	if err := s.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	m.Tags = []string{bad}
	blocked(s.UpdateMemory(m))
	got, err := s.GetMemory(m.ID)
	if err != nil || len(got.Tags) != 0 {
		t.Fatal("changed stored memory")
	}
	blocked(s.SetDecision(&memory.Decision{Topic: "guard", Decision: "safe", References: []string{bad}}))
	ds, err := s.ListDecisions()
	if err != nil || len(ds) != 0 {
		t.Fatal("stored unsafe revision")
	}
}

func TestSecretAuditHistory(t *testing.T) {
	s, err := NewBoltStore(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.db.Update(func(tx *bolt.Tx) error {
		for i := range 60 {
			m := memory.Memory{Content: "ok", Tags: []string{"forget"}}
			if i == 59 {
				m.Content = "password=" + "blue-otter-42"
			}
			data, err := json.Marshal(m)
			if err != nil {
				return err
			}
			if err := tx.Bucket(BucketMemories).Put([]byte(fmt.Sprint(i)), data); err != nil {
				return err
			}
		}
		for i, text := range []string{"password=" + "blue-otter-42", "ok"} {
			data, err := json.Marshal(memory.Decision{Topic: "topic", Details: text})
			if err != nil {
				return err
			}
			if err := tx.Bucket(BucketDecisions).Put([]byte(fmt.Sprintf("topic:%d", i)), data); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	report, err := s.AuditSecrets(t.Context())
	if err != nil || report.Scanned != 62 || len(report.Issues) != 2 || strings.Contains(fmt.Sprint(report), "otter") {
		t.Fatalf("unexpected audit: %+v %v", report, err)
	}
}

func TestRejectionsAreCountedAndLoggedWithoutInput(t *testing.T) {
	t.Setenv("AIDE_DEBUG", "")
	dir := filepath.Join(t.TempDir(), ".aide")
	if err := os.MkdirAll(filepath.Join(dir, "memory"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := NewBoltStore(filepath.Join(dir, "memory", "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bad := "password=" + "blue-otter-42"
	if err := s.AddMemory(&memory.Memory{Content: "safe", Tags: []string{bad}}); err == nil {
		t.Fatal("accepted unsafe memory")
	}
	logPath := filepath.Join(dir, "_logs", "debug.log")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("debug logging enabled by default")
	}
	if err := os.WriteFile(filepath.Join(dir, ".debug"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDecision(&memory.Decision{Topic: bad, Decision: "safe"}); err == nil {
		t.Fatal("accepted unsafe topic")
	}
	if _, err := s.AuditSecrets(t.Context()); err != nil {
		t.Fatal(err)
	}
	events, err := s.ListObserveEvents(ObserveFilter{Kind: observe.KindRejection})
	if err != nil || len(events) != 2 {
		t.Fatalf("expected two rejections: %d, %v", len(events), err)
	}
	for _, e := range events {
		data, err := json.Marshal(e)
		if err != nil || strings.Contains(string(data), "otter") || e.Category != "secret_detected" {
			t.Fatal("invalid rejection event")
		}
	}
	if err := s.AddObserveEvent(&observe.Event{Kind: observe.KindRejection, Name: bad, Category: "secret_detected"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil || strings.Contains(string(data), "otter") || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), "operation=decision_set reason=secret_detected") {
		t.Fatal("missing or unsafe debug entry")
	}
}

func TestRedactBeforePersistenceAndIndex(t *testing.T) {
	s, err := NewCombinedStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const raw = "password=ottercanary42"
	const masked = "password=[REDACTED-SECRET]"
	m := &memory.Memory{Category: memory.CategorySession, Content: "Staging " + raw}
	if err := s.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	if m.Content != "Staging "+masked {
		t.Fatal("returned raw memory")
	}
	got, err := s.GetMemory(m.ID)
	if err != nil || got.Content != m.Content {
		t.Fatal("stored memory differs")
	}
	hits, err := s.SearchMemories("ottercanary42", 10)
	if err != nil || len(hits) != 0 {
		t.Fatal("credential in search")
	}
	m.Content = "Updated " + raw
	if err := s.UpdateMemory(m); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetMemory(m.ID)
	if err != nil || got.Content != "Updated "+masked {
		t.Fatal("unsafe update")
	}
	d := &memory.Decision{Topic: "safe", Decision: "Use " + raw, Rationale: raw, Details: "Details " + raw}
	if err := s.SetDecision(d); err != nil {
		t.Fatal(err)
	}
	history, err := s.GetDecisionHistory("safe")
	if err != nil || len(history) != 1 || history[0].Decision != "Use "+masked || history[0].Details != "Details "+masked || history[0].Rationale != masked {
		t.Fatal("unsafe history")
	}
	events, err := s.ListObserveEvents(ObserveFilter{Kind: observe.KindRedaction})
	if err != nil || len(events) != 3 {
		t.Fatal("expected one redaction per record")
	}
	report, err := s.AuditSecrets(t.Context())
	if err != nil || report.Scanned != 2 || len(report.Issues) != 0 {
		t.Fatal("sanitized records failed audit")
	}
}

func TestSecretCopiesAndAmbiguousBoundaries(t *testing.T) {
	db, err := NewCombinedStore(filepath.Join(t.TempDir(), "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const value = "ottercanary42"
	const marker = "[REDACTED-SECRET]"
	m := &memory.Memory{Content: "password=" + value + " (repeat " + value + ")", Category: memory.CategoryLearning}
	if err := db.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	for _, unsafe := range []string{"DB_PASSWORD=blue,tail789", "DB_PASSWORD=blue;tail789", "Use --password=blue\\ tail789"} {
		m.Content = unsafe
		if err := db.UpdateMemory(m); err == nil {
			t.Fatal("accepted ambiguous credential")
		}
	}
	got, err := db.GetMemory(m.ID)
	if err != nil || got.Content != "password="+marker+" (repeat "+marker+")" {
		t.Fatal("unexpected stored memory")
	}
	for _, word := range []string{value, "tail789"} {
		hits, err := db.SearchMemories(word, 10)
		if err != nil || len(hits) > 0 {
			t.Fatal("credential material indexed")
		}
	}
	d := &memory.Decision{Topic: "example", Decision: "Use " + value, Rationale: "Also " + value, Details: "https://example.invalid/?token=" + value + "&mode=readonly"}
	if err := db.SetDecision(d); err != nil {
		t.Fatal(err)
	}
	saved, err := db.GetDecision(d.Topic)
	if err != nil || saved.Decision != "Use "+marker || saved.Rationale != "Also "+marker || saved.Details != "https://example.invalid/?token="+marker+"&mode=readonly" {
		t.Fatal("unexpected stored decision")
	}
	d = &memory.Decision{Topic: "punctuation", Decision: "Use " + value, Details: "password=" + value + "."}
	if err := db.SetDecision(d); err != nil {
		t.Fatal(err)
	}
	saved, err = db.GetDecision(d.Topic)
	if err != nil || saved.Decision != "Use "+marker || strings.Contains(saved.Details, value) {
		t.Fatal("punctuated credential survived")
	}
}

func TestDeleteLegacySecretTopic(t *testing.T) {
	db, err := NewBoltStore(filepath.Join(t.TempDir(), "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const topic = "password=ottercanary42"
	if err := db.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketDecisions).Put([]byte(topic+":1"), []byte("{}"))
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := db.DeleteDecision(topic); err != nil || n != 1 {
		t.Fatal("failed local cleanup")
	}
	if all, err := db.ListTombstones(); err != nil || len(all) != 0 {
		t.Fatal("copied unsafe topic into deletion marker")
	}
}

func TestAuditLegacyTombstone(t *testing.T) {
	db, err := NewBoltStore(filepath.Join(t.TempDir(), "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	marker := &memory.Tombstone{Kind: memory.TombstoneKindDecisionTopic, ID: "password=ottercanary42", DeletedAt: time.Now()}
	if err := db.AddTombstone(marker); err == nil {
		t.Error("accepted unsafe marker")
	}
	data, err := json.Marshal(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketTombstones).Put(tombstoneKey(marker.Kind, marker.ID), data)
	}); err != nil {
		t.Fatal(err)
	}
	report, err := db.AuditSecrets(t.Context())
	if err != nil || report.Scanned != 1 || len(report.Issues) != 1 || strings.Contains(fmt.Sprint(report), "ottercanary42") {
		t.Fatal("unsafe or incomplete tombstone audit")
	}
}

func TestStoredCredentialCorpus(t *testing.T) {
	db, err := NewCombinedStore(filepath.Join(t.TempDir(), "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const mask = "[REDACTED-SECRET]"
	// An empty expectation means the boundaries are ambiguous. Verify the
	// original content is unchanged and no record was added.
	for _, tc := range []struct{ name, input, want string }{
		{"yaml spaces", "password: blue otter 42", ""},
		{"yaml continuation", "password: blue-otter-42\n  second-half-987", ""},
		{"yaml blank continuation", "  password: blue-otter-42\r\n\r\n    second-half-987", ""},
		{"yaml quoted", "password: \"blue otter 42\"", "password: \"" + mask + "\""},
		{"yaml sibling", "  password: blue-otter-42\n  mode: readonly", "  password: " + mask + "\n  mode: readonly"},
		{"yaml comment", "password: blue-otter-42 # rotated", "password: " + mask + " # rotated"},
		{"exact", "Use password=red with redirection and credentials. Repeat red.", "Use password=" + mask + " with redirection and credentials. Repeat " + mask + "."},
		{"quoted short", "Use password=\"red\" for redirection and credentials", "Use password=\"" + mask + "\" for redirection and credentials"},
		{"decoded short", "https://example.invalid/?token=%72ed with redirection and credentials. Repeat red.", "https://example.invalid/?token=" + mask + " with redirection and credentials. Repeat " + mask + "."},
		{"yaml plain", "password:\n  blue-otter-42", ""},
		{"yaml tagged", "password: !!str >-\n  blue-otter-42", ""},
		{"yaml custom tag", "password: !private |\n  blue-otter-42", ""},
		{"yaml CRLF", "DB_PASSWORD:\r\n  blue-otter-42", ""},
		{"json newline", "{\"password\":\n \"blue-otter-42\"}", ""},
		{"invalid escape", `password="blue\u00xzotter"`, ""},
		{"invalid query", "https://example.invalid/?token=blue%XXotter", ""},
		{"only spaces", "https://example.invalid/?token=%20 repeat", ""},
		{"tagged image", "docker run --rm curlimages/curl:latest -u admin:blue-otter-42", "docker run --rm curlimages/curl:latest -u admin:" + mask},
		{"comment independent", "curl -u a:blue-otter-42 # curl -U b:other-987", "curl -u a:" + mask + " # curl -U b:" + mask},
		{"proxy malformed", "curl --proxy-user 'admin:blue-otter-42", ""},
		{"empty attached option", "curl --user= -U proxy:blue-otter-42", "curl --user= -U proxy:" + mask},
		{"expanded attached option", "curl -u$USER -U proxy:blue-otter-42", "curl -u$USER -U proxy:" + mask},
		{"inline quoted command", "Use `'curl' -U proxy:blue-otter-42`", "Use `'curl' -U proxy:" + mask + "`"},
		{"header split JSON", "{\"Authorization\":\n  \"Basic YWRtaW46Ymx1ZS1vdHRlci00Mg==\"}", "{\"Authorization\":\n  \"Basic " + mask + "\"}"},
		{"header masked", "Authorization: ****", "Authorization: ****"},
		{"header folded", "headers:\n  Authorization: >-\n    Token blue-otter-42", ""},
		{"header block", "Authorization: |\n  Basic YWRtaW46Ymx1ZS1vdHRlci00Mg==", ""},
		{"header tagged", "Authorization: !!str Token blue-otter-42", ""},
		{"header split scheme", "Authorization: Token\n  blue-otter-42", ""},
		{"empty value", `{"accessToken":""}`, `{"accessToken":""}`},
		{"nullable field", `{"accessToken":"blue-otter-42","refreshToken":null}`, `{"accessToken":"` + mask + `","refreshToken":null}`},
		{"numeric field", `{"accessToken":123456}`, ""},
		{"incomplete token", `{"Authorization":"Token blue otter-42"}`, ""},
		{"header reference", `{"Authorization":"Token $ACCESS_TOKEN"}`, `{"Authorization":"Token $ACCESS_TOKEN"}`},
		{"non credential", `{"tokenCount":42,"compass":"north","isTokenized":true}`, `{"tokenCount":42,"compass":"north","isTokenized":true}`},
		{"docker override", "docker run --entrypoint app curlimages/curl --user 1000:1000", "docker run --entrypoint app curlimages/curl --user 1000:1000"},
		{"docker exec", "docker exec toolbox curl -u admin:blue-otter-42", "docker exec toolbox curl -u admin:" + mask},
		{"docker curl image", "docker run --rm curlimages/curl -u admin:blue-otter-42", "docker run --rm curlimages/curl -u admin:" + mask},
		{"podman nested", "podman run --name curl --user 1000:1000 app curl --user admin:blue-otter-42", "podman run --name curl --user 1000:1000 app curl --user admin:" + mask},
		{"kubectl exec", "kubectl exec toolbox -- curl -U proxy:blue-otter-42", "kubectl exec toolbox -- curl -U proxy:" + mask},
		{"quoted long option", "curl \"--user\" admin:blue-otter-42", "curl \"--user\" admin:" + mask},
		{"quoted short option", "curl https://example.invalid && curl \"-u\" admin:blue-otter-42", "curl https://example.invalid && curl \"-u\" admin:" + mask},
		{"quoted executable and attached option", "\"curl\" \"--proxy-user=proxy:blue-otter-42\"", "\"curl\" \"--proxy-user=proxy:" + mask + "\""},
		{"quoted prefix", "curl '--user'=admin:blue-otter-42", "curl '--user'=admin:" + mask},
		{"proxy long", "curl --proxy-user proxy:blue-otter-42", "curl --proxy-user proxy:" + mask},
		{"proxy cluster", "curl -sUproxy:blue-otter-42", "curl -sUproxy:" + mask},
		{"trailing example", "curl https://example.invalid # curl -u admin:blue-otter-42", "curl https://example.invalid # curl -u admin:" + mask},
		{"two examples", "curl -u a:blue-otter-42 # curl -U b:blue-otter-42", "curl -u a:" + mask + " # curl -U b:" + mask},
		{"container named curl", "docker exec curl --user 1000:1000 app", "docker exec curl --user 1000:1000 app"},
		{"git remote named curl", "git push curl -u example:repo", "git push curl -u example:repo"},
		{"curl spaced user", `curl -u "Jane Doe:blue-otter-42" https://example.invalid`, `curl -u "Jane Doe:` + mask + `" https://example.invalid`},
		{"curl continued", "curl -u \\\n  admin:blue-otter-42 https://example.invalid", "curl -u \\\n  admin:" + mask + " https://example.invalid"},
		{"curl cluster", "curl -su admin:blue-otter-42 https://example.invalid", "curl -su admin:" + mask + " https://example.invalid"},
		{"curl cluster attached", "curl -fsSuadmin:blue-otter-42 https://example.invalid", "curl -fsSuadmin:" + mask + " https://example.invalid"},
		{"curl path", "sudo /usr/bin/curl -su admin:blue-otter-42", "sudo /usr/bin/curl -su admin:" + mask},
		{"curl multiple", "curl -su a:blue-otter-42 && curl -u b:second-987", "curl -su a:" + mask + " && curl -u b:" + mask},
		{"curl invalid", "curl -su 'Jane Doe:blue-otter-42", ""},
		{"git remote", "git push -u git@example.invalid:team/project.git main", "git push -u git@example.invalid:team/project.git main"},
		{"git https", "git push -u https://example.invalid/team/repo.git main", "git push -u https://example.invalid/team/repo.git main"},
		{"docker named curl", "docker run --name curl --user 1000:1000 app", "docker run --name curl --user 1000:1000 app"},
		{"curl after docker", "docker run --user 1000:1000 app && sudo curl -su a:blue-otter-42", "docker run --user 1000:1000 app && sudo curl -su a:" + mask},
		{"curl wrapper", "sudo -u root curl -su a:blue-otter-42", "sudo -u root curl -su a:" + mask},
		{"curl comment", "# curl -su admin:blue-otter-42", "# curl -su admin:" + mask},
		{"curl sentence", "Please run curl -u admin:blue-otter-42 now", "Please run curl -u admin:" + mask + " now"},
		{"curl prose", "Run curl -su admin:blue-otter-42 now", "Run curl -su admin:" + mask + " now"},
		{"curl end options", "curl -- -u admin:example", "curl -- -u admin:example"},
		{"curl data", "curl -duser:example https://example.invalid", "curl -duser:example https://example.invalid"},
		{"curl attached quoted", `curl -su"Jane Doe:blue-otter-42"`, `curl -su"Jane Doe:` + mask + `"`},
		{"docker user", "docker run --user 1000:1000 app", "docker run --user 1000:1000 app"},
		{"command boundary", "curl https://example.invalid && docker run --user nobody:nogroup app", "curl https://example.invalid && docker run --user nobody:nogroup app"},
		{"curl attached", "curl -uadmin:blue-otter-42 https://example.invalid", "curl -uadmin:" + mask + " https://example.invalid"},
		{"curl empty user", "curl --user :blue-otter-42 https://example.invalid", "curl --user :" + mask + " https://example.invalid"},
		{"curl quoted password", `curl -u admin:"blue-otter-42" https://example.invalid`, `curl -u admin:"` + mask + `" https://example.invalid`},
		{"curl single quoted password", `curl --user=admin:'blue-otter-42' repeat blue-otter-42`, `curl --user=admin:'` + mask + `' repeat ` + mask},
		{"curl joined password", `curl -u admin:"blue"tail789 https://example.invalid`, ""},
		{"curl password whitespace", `curl -u admin:"blue otter" https://example.invalid`, ""},
		{"safe reference", "Use password: $DB_PASSWORD for testing", "Use password: $DB_PASSWORD for testing"},
		{"safe placeholder", "Use password: [REDACTED-SECRET] for testing", "Use password: [REDACTED-SECRET] for testing"},
		{"curl quoted space", `curl -u "admin:blue-otter-42 tail789" https://example.invalid`, ""},
		{"curl single quotes", `curl --user 'admin:blue-otter-42 tail789' https://example.invalid`, ""},
		{"curl escaped space", `curl -u admin:blue-otter-42\ tail789 https://example.invalid`, ""},
		{"curl leading space", `curl -u "admin: tail789" https://example.invalid`, ""},
		{"curl equals", `curl --user=admin:blue-otter-42 https://example.invalid`, "curl --user=admin:" + mask + " https://example.invalid"},
		{"curl short prefix", `curl -u "admin:ab tail789" https://example.invalid`, ""},
		{"curl joined", `curl -u "admin:blue-otter-42"tail789 https://example.invalid`, ""},
		{"curl repeated", "curl -u admin:blue-otter-42 https://example.invalid repeat blue-otter-42", "curl -u admin:" + mask + " https://example.invalid repeat " + mask},
		{"markdown curl", "Use `curl -u admin:blue-otter-42` now", "Use `curl -u admin:" + mask + "` now"},
		{"markdown env", "Use `DB_PASSWORD=blue-otter-42` in tests", "Use `DB_PASSWORD=" + mask + "` in tests"},
		{"markdown flag", "Use `--password=blue-otter-42` in tests", "Use `--password=" + mask + "` in tests"},
		{"shell joined", "--password 'blue'\"otter42\"", ""},
		{"shell quoted", "--password 'blue otter' repeat blue otter", "--password '" + mask + "' repeat " + mask},
		{"markdown", "Use `password=blue-otter-42` repeat blue-otter-42", "Use `password=" + mask + "` repeat " + mask},
		{"query", "https://example.invalid/?token=blue+otter&mode=readonly repeat blue otter", "https://example.invalid/?token=" + mask + "&mode=readonly repeat " + mask},
		{"inferred", "Use password=red! with redirection and credentials. Repeat red.", "Use password=" + mask + " with redirection and credentials. Repeat " + mask + "."},
		{"unicode", "password=red! éred red界 _red red2 red", "password=" + mask + " éred red界 _red red2 " + mask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &memory.Memory{ID: tc.name, Content: tc.input, Category: memory.CategoryLearning}
			err := db.AddMemory(m)
			saved, getErr := db.GetMemory(m.ID)
			if tc.want == "" {
				if err == nil || m.Content != tc.input || getErr != ErrNotFound {
					t.Fatalf("expected unchanged rejection, add=%v get=%v", err, getErr)
				}
				return
			}
			if err != nil || getErr != nil || saved.Content != tc.want {
				t.Fatalf("unexpected persisted text, add=%v get=%v", err, getErr)
			}
		})
	}
	for _, tc := range []struct{ name, details, plain, want string }{
		{"curl", `curl --user "admin:blue-otter-42" https://example.invalid`, "blue-otter-42", `curl --user "admin:` + mask + `" https://example.invalid`},
		{"basic", "Authorization: Basic YWRtaW46Ymx1ZS1vdHRlci00Mg==", "blue-otter-42", "Authorization: Basic " + mask},
		{"basic unpadded", "authorization: basic YWRtaW46Ymx1ZS1vdHRlci00Mg", "blue-otter-42", "authorization: basic " + mask},
		{"encoded punctuation", "Use https://example.invalid/?token=blue%2Dotter%2D42.", "blue-otter-42", "Use https://example.invalid/?token=" + mask},
		{"encoded closing", "Use https://example.invalid/?token=blue%2Dotter%2D42%29.", "blue-otter-42", "Use https://example.invalid/?token=" + mask},
		{"uri", "postgres://me:blue%2Dotter%2D42@example.invalid/db", "blue-otter-42", "postgres://me:" + mask + "@example.invalid/db"},
		{"json", `{"password":"blue\u002dotter\u002d42"}`, "blue-otter-42", `{"password":"` + mask + `"}`},
		{"escaped", `password="blue\"otter42"`, `blue"otter42`, `password="` + mask + `"`},
		{"query", "https://example.invalid/?token=blue%20otter&mode=readonly", "blue otter", "https://example.invalid/?token=" + mask + "&mode=readonly"},
	} {
		t.Run("decision "+tc.name, func(t *testing.T) {
			d := &memory.Decision{Topic: tc.name, Decision: "Use " + tc.plain, Details: tc.details}
			if err := db.SetDecision(d); err != nil {
				t.Fatal(err)
			}
			saved, err := db.GetDecision(d.Topic)
			if err != nil || saved.Decision != "Use "+mask || saved.Details != tc.want {
				t.Fatal("unexpected stored decision")
			}
		})
	}
}
