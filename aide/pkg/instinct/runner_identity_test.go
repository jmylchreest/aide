package instinct

import "testing"

func TestRejectedKeySurvivesChangedCounts(t *testing.T) {
	r := NewRunner(Repetition{})
	events := bashEvents("cat guide", "cat guide", "cat guide", "cat guide", "cat guide")
	first := r.Run("one", events[:4], nil, nil, RunOpts{})
	if len(first) != 1 {
		t.Fatal(first)
	}
	first[0].Status = StatusRejected
	if again := r.Run("one", events, nil, first, RunOpts{}); len(again) != 0 {
		t.Fatalf("rejected subject re-emitted: %d", len(again))
	}
}
