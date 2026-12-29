package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/secrets"
	"github.com/jmylchreest/aide/aide/pkg/writeguard"

	"github.com/jmylchreest/aide/aide/pkg/memory"

	"github.com/jmylchreest/aide/aide/pkg/instinct"
	"github.com/oklog/ulid/v2"
	bolt "go.etcd.io/bbolt"
)

// InstinctFilter narrows ListInstinctProposals results. Zero-value fields
// match anything.
type InstinctFilter struct {
	Status    instinct.Status
	Shape     string
	SessionID string
	Since     time.Time
	Until     time.Time
	Limit     int
}

func (s *BoltStore) AddInstinctProposal(p *instinct.Proposal) error {
	if p.ID == "" {
		p.ID = ulid.Make().String()
	}
	if p.ProposedAt.IsZero() {
		p.ProposedAt = time.Now()
	}
	if p.Status == "" {
		p.Status = instinct.StatusOpen
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketInstinctProposals)
		// Resolve against current records inside the write transaction. Two hosts
		// can detect the same subject before either sees the other proposal.
		if key := p.SubjectKey(); key != "" && p.Status == instinct.StatusOpen {
			cursor := b.Cursor()
			for _, v := cursor.Last(); v != nil; _, v = cursor.Prev() {
				var prior instinct.Proposal
				if err := json.Unmarshal(v, &prior); err != nil {
					return err
				}
				if prior.Status == instinct.StatusExpired || prior.SubjectKey() != key {
					continue
				}
				if prior.Status == instinct.StatusOpen {
					prior.Reinforce(*p)
				}
				*p = prior
				break
			}
		}
		data, err := json.Marshal(p)
		if err != nil {
			return err
		}
		return b.Put([]byte(p.ID), data)
	})
}

func (s *BoltStore) GetInstinctProposal(id string) (*instinct.Proposal, error) {
	var p *instinct.Proposal
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketInstinctProposals)
		data := b.Get([]byte(id))
		if data == nil {
			return nil
		}
		p = new(instinct.Proposal)
		return json.Unmarshal(data, p)
	})
	return p, err
}

// ListInstinctProposals returns proposals newest-first. A non-positive Limit
// returns all matches.
func (s *BoltStore) ListInstinctProposals(f InstinctFilter) ([]*instinct.Proposal, error) {
	var out []*instinct.Proposal
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketInstinctProposals)
		c := b.Cursor()
		for k, v := c.Last(); k != nil; k, v = c.Prev() {
			var p instinct.Proposal
			if err := json.Unmarshal(v, &p); err != nil {
				continue
			}
			if !f.Since.IsZero() && p.ProposedAt.Before(f.Since) {
				break
			}
			if !f.Until.IsZero() && p.ProposedAt.After(f.Until) {
				continue
			}
			if f.Status != "" && p.Status != f.Status {
				continue
			}
			if f.Shape != "" && p.Shape != f.Shape {
				continue
			}
			if f.SessionID != "" && p.SessionID != f.SessionID && !slices.Contains(p.Evidence.CrossSessionIDs, f.SessionID) {
				continue
			}
			out = append(out, &p)
			if f.Limit > 0 && len(out) >= f.Limit {
				break
			}
		}
		return nil
	})
	return out, err
}

// UpdateInstinctProposalStatus changes a proposal's status and sets the
// fields that go with the transition. Returns the updated record.
func (s *BoltStore) UpdateInstinctProposalStatus(id string, status instinct.Status, reason string, acceptedMemoryID string) (*instinct.Proposal, error) {
	var updated *instinct.Proposal
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketInstinctProposals)
		data := b.Get([]byte(id))
		if data == nil {
			return nil
		}
		var p instinct.Proposal
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		if p.Status == instinct.StatusAccepted {
			if status == p.Status && acceptedMemoryID == p.AcceptedMemoryID {
				updated = &p
				return nil
			}
			return fmt.Errorf("proposal already accepted")
		}
		p.Status = status
		switch status {
		case instinct.StatusAccepted:
			p.AcceptedMemoryID = acceptedMemoryID
		case instinct.StatusRejected:
			p.RejectionCount++
			p.RejectionReason = reason
			p.LastReproposalAt = time.Now()
		default:
			// StatusOpen / StatusExpired carry no extra fields — p.Status
			// was already set above.
		}
		out, err := json.Marshal(&p)
		if err != nil {
			return err
		}
		updated = &p
		return b.Put([]byte(id), out)
	})
	return updated, err
}

// CleanupInstinctProposals expires open proposals past their ExpiresAt and
// deletes rejected proposals older than rejectedTTL. Returns (expired, deleted).
func (s *BoltStore) CleanupInstinctProposals(rejectedTTL time.Duration) (int, int, error) {
	now := time.Now()
	rejectCutoff := now.Add(-rejectedTTL)
	type op struct {
		key    []byte
		action string
		p      instinct.Proposal
	}
	var ops []op
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketInstinctProposals)
		return b.ForEach(func(k, v []byte) error {
			var p instinct.Proposal
			if err := json.Unmarshal(v, &p); err != nil {
				return nil
			}
			switch {
			case p.Status == instinct.StatusOpen && !p.ExpiresAt.IsZero() && now.After(p.ExpiresAt):
				ops = append(ops, op{key: append([]byte{}, k...), action: "expire", p: p})
			case p.Status == instinct.StatusRejected && !p.LastReproposalAt.IsZero() && p.LastReproposalAt.Before(rejectCutoff):
				ops = append(ops, op{key: append([]byte{}, k...), action: "delete"})
			}
			return nil
		})
	})
	if err != nil {
		return 0, 0, err
	}
	expired, deleted := 0, 0
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketInstinctProposals)
		for _, o := range ops {
			// Cleanup candidates were read before this write transaction.
			var current instinct.Proposal
			if err := json.Unmarshal(b.Get(o.key), &current); err != nil || current.Status != o.p.Status || !current.LastReproposalAt.Equal(o.p.LastReproposalAt) {
				continue
			}
			switch o.action {
			case "expire":
				current.Status = instinct.StatusExpired
				out, mErr := json.Marshal(&current)
				if mErr != nil {
					continue
				}
				if pErr := b.Put(o.key, out); pErr == nil {
					expired++
				}
			case "delete":
				if dErr := b.Delete(o.key); dErr == nil {
					deleted++
				}
			}
		}
		return nil
	})
	return expired, deleted, err
}

// AcceptInstinctProposal commits the reviewed text, predecessor links and
// acceptance receipt together. A retry reads the original receipt.
func (s *BoltStore) AcceptInstinctProposal(id, content string, manual []string) (*memory.Memory, error) {
	var m memory.Memory
	var scanErr error
	var redacted bool
	err := s.db.Update(func(tx *bolt.Tx) error {
		proposals := tx.Bucket(BucketInstinctProposals)
		memories := tx.Bucket(BucketMemories)
		raw := proposals.Get([]byte(id))
		if raw == nil {
			return ErrNotFound
		}
		var p instinct.Proposal
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		if p.Status == instinct.StatusAccepted {
			m.ID = p.AcceptedMemoryID
			if m.ID == "" {
				return fmt.Errorf("accepted proposal %s has no memory ID", id)
			}
			if v := memories.Get([]byte(m.ID)); v != nil {
				return json.Unmarshal(v, &m)
			}
			return nil // The user may have explicitly deleted the promoted memory.
		}
		if p.Status != instinct.StatusOpen {
			return fmt.Errorf("proposal %s is %s", id, p.Status)
		}
		draft := p.ProposedInstinct
		text := strings.TrimSpace(content)
		if content == "" {
			text = strings.TrimSpace(draft.Content)
		}
		if text == "" || strings.HasPrefix(text, "[DRAFT") || (memory.HasTag(draft.Tags, "draft") && text == strings.TrimSpace(draft.Content)) {
			return fmt.Errorf("review and rewrite the proposed memory before accepting")
		}
		m = memory.Memory{ID: ulid.Make().String(), CreatedAt: time.Now(), Category: memory.Category(draft.Category), Content: text, Priority: draft.Priority, Tags: slices.DeleteFunc(slices.Clone(draft.Tags), func(tag string) bool { return tag == "draft" })}
		prior := map[string]bool{}
		for _, id := range manual {
			if memories.Get([]byte(id)) != nil {
				prior[id] = true
			}
		}
		for _, tag := range m.Tags {
			if !strings.HasPrefix(tag, "instinct_key:") {
				continue
			}
			err := memories.ForEach(func(k, v []byte) error {
				var old memory.Memory
				if err := json.Unmarshal(v, &old); err != nil {
					return err
				}
				if old.Category == memory.CategoryInstinct && memory.HasTag(old.Tags, tag) && !memory.HasTag(old.Tags, "superseded") {
					prior[string(k)] = true
				}
				return nil
			})
			if err != nil {
				return err
			}
			break
		}
		ids := make([]string, 0, len(prior))
		for id := range prior {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			var old memory.Memory
			if err := json.Unmarshal(memories.Get([]byte(id)), &old); err != nil {
				return err
			}
			if !memory.HasTag(old.Tags, "superseded") {
				old.Tags = append(old.Tags, "superseded")
			}
			old.Tags = append(old.Tags, "superseded_by:"+m.ID)
			if err := putPromotionMemory(memories, id, &old, &scanErr, &redacted); err != nil {
				return err
			}
		}
		if len(ids) > 0 {
			m.Tags = append(m.Tags, "supersedes:"+strings.Join(ids, ","))
		}
		if err := putPromotionMemory(memories, m.ID, &m, &scanErr, &redacted); err != nil {
			return err
		}
		p.Status = instinct.StatusAccepted
		p.AcceptedMemoryID = m.ID
		if err := markSearchPending(tx, BucketMeta); err != nil {
			return err
		}
		return putPromotionRecord(proposals, id, &p)
	})
	writeguard.RecordScanError(s, writeguard.Promote, scanErr)
	if err != nil {
		return nil, err
	}
	if redacted {
		writeguard.Redacted(s, writeguard.Promote)
	}
	return &m, nil
}

// Return scan failures separately so we can count them after rollback.
func putPromotionMemory(bucket *bolt.Bucket, id string, m *memory.Memory, scanErr *error, redacted *bool) error {
	changed, err := secrets.Sanitize(m, &m.Content)
	*redacted = *redacted || changed
	if err != nil {
		*scanErr = err
		return err
	}
	return putPromotionRecord(bucket, id, m)
}

func putPromotionRecord(bucket *bolt.Bucket, id string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return bucket.Put([]byte(id), data)
}
