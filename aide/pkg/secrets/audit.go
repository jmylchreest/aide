package secrets

import (
	"crypto/sha256"
	"errors"
	"fmt"
)

// Report identifies a record by a digest because topics, paths and imported IDs
// are themselves user input. Only the first match per record is reported.
type Report struct {
	Scanned uint64
	Issues  []string
}

func (r *Report) Inspect(kind, id string, record any) error {
	err := Check(record)
	if err != nil {
		var rejection *RejectionError
		if !errors.As(err, &rejection) {
			return err
		}
		digest := sha256.Sum256([]byte(id))
		r.Issues = append(r.Issues, fmt.Sprintf("%s %x %s %s", kind, digest[:8], rejection.Field, rejection.Rule))
	}
	r.Scanned++
	return nil
}
