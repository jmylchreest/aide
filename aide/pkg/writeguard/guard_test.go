package writeguard

import (
	"errors"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/observe"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
)

type sink struct{ events []*observe.Event }

func (s *sink) AddObserveEvent(e *observe.Event) error {
	s.events = append(s.events, e)
	return errors.New("unavailable")
}
func TestFinalReasons(t *testing.T) {
	s := new(sink)
	RecordScanError(s, MemoryUpdate, nil)
	RecordScanError(s, MemoryUpdate, secrets.ErrTimeout)
	RecordScanError(s, MemoryUpdate, errors.New("unsafe details"))
	err := Check(s, MemoryUpdate, "password="+"blue-otter-42")
	var rejected *secrets.RejectionError
	if !errors.As(err, &rejected) {
		t.Fatal("telemetry failure changed the rejection")
	}
	if len(s.events) != 3 {
		t.Fatalf("got %d events", len(s.events))
	}
	for i, want := range []Reason{Timeout, Failure, Secret} {
		if got := s.events[i]; got.Category != string(want) || got.Name != "memory_update" || got.Error != "" || got.Attrs != nil {
			t.Fatal("unexpected rejection metadata")
		}
	}
}
