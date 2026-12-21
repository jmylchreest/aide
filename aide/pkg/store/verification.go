package store

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	bolt "go.etcd.io/bbolt"
)

const integrationPrefix = "swarm:integration:"
const historyPrefix = "swarm:verification:"

var revisionID = regexp.MustCompile("^[0-9a-f]{40}$")

type verification struct {
	Target   string             `json:"target"`
	Workers  json.RawMessage    `json:"workers,omitempty"`
	Attempt  string             `json:"attempt"`
	Previous string             `json:"previous,omitempty"`
	Revision string             `json:"revision"`
	Status   string             `json:"status"`
	Summary  string             `json:"summary,omitempty"`
	Check    *verificationCheck `json:"check,omitempty"`
}

type verificationCheck struct {
	Commit  string `json:"commit"`
	Result  string `json:"result"`
	Summary string `json:"summary"`
}

func readVerification(b *bolt.Bucket, key string) (verification, error) {
	var v verification
	if data := b.Get([]byte(key)); data != nil {
		var st memory.State
		if err := json.Unmarshal(data, &st); err != nil {
			return v, err
		}
		// Legacy boards can contain arbitrary state.
		if err := json.Unmarshal([]byte(st.Value), &v); err != nil && v.Attempt != "" {
			return v, err
		}
	}
	return v, nil
}

// updateVerification runs inside the state write transaction. The store derives
// the dashboard check so an interrupted retry cannot inherit a previous pass.
func updateVerification(b *bolt.Bucket, st *memory.State) error {
	if strings.HasPrefix(st.Key, historyPrefix) {
		return fmt.Errorf("verification history is read-only")
	}
	session, ok := strings.CutPrefix(st.Key, integrationPrefix)
	if !ok || strings.Contains(session, ":") {
		return nil
	}
	old, err := readVerification(b, st.Key)
	if err != nil {
		return err
	}
	var v verification
	err = json.Unmarshal([]byte(st.Value), &v)
	if v.Attempt == "" && old.Attempt == "" {
		return nil
	}
	if err != nil || session == "" || strings.TrimSpace(v.Attempt) == "" || strings.Contains(v.Attempt, ":") || v.Target == "" || !revisionID.MatchString(v.Revision) || st.Agent != "" {
		return fmt.Errorf("invalid verification board for %s", session)
	}
	history := historyPrefix + session + ":" + v.Attempt
	switch v.Status {
	case "pending":
		if v.Previous != old.Attempt || v.Attempt == old.Attempt || b.Get([]byte(history)) != nil {
			return fmt.Errorf("stale or reused verification attempt %q (current %q)", v.Attempt, old.Attempt)
		}
		if v.Workers == nil {
			v.Workers = old.Workers
		}
		v.Check = nil
	case "passed", "failed", "cancelled", "incomplete":
		if old.Status != "pending" || v.Attempt != old.Attempt || v.Target != old.Target || v.Revision != old.Revision {
			return fmt.Errorf("stale verification result %q (current %q %s)", v.Attempt, old.Attempt, old.Status)
		}
		v.Previous, v.Workers = old.Previous, old.Workers
		v.Check = nil
		if v.Status == "passed" || v.Status == "failed" {
			v.Check = &verificationCheck{v.Revision, v.Status, v.Summary}
		}
	default:
		return fmt.Errorf("invalid verification status %q", v.Status)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	st.Value = string(data)
	snapshot := *st
	snapshot.Key = history
	record, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return b.Put([]byte(history), record)
}
