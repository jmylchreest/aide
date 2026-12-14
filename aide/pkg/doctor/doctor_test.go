package doctor_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

func ExampleRegistry_Run() {
	ready := false
	cache := doctor.Check{
		ID: "cache", Description: "Check local cache",
		Run: func(context.Context, doctor.Inputs) doctor.Result {
			if !ready {
				return doctor.Result{Level: doctor.Warning, Message: "Missing cache", Repairable: true}
			}
			return doctor.Result{Level: doctor.OK, Message: "Cache ready"}
		},
		Fix: &doctor.Fix{Description: "Create cache", Apply: func(context.Context, doctor.Inputs, doctor.Result) error {
			ready = true
			return nil
		}},
	}
	registry, err := doctor.New(cache)
	if err != nil {
		panic(err)
	}
	for _, options := range []doctor.Options{{}, {Apply: []string{"cache"}}, {}} {
		report, err := registry.Run(context.Background(), options)
		if err != nil {
			panic(err)
		}
		fmt.Println(report[0].Level, report[0].Message)
	}
	// Output:
	// warning Missing cache
	// fixed Cache ready
	// ok Cache ready
}

func TestGraph(t *testing.T) {
	calls := 0
	probe := doctor.Check{ID: "probe", Run: func(context.Context, doctor.Inputs) doctor.Result {
		calls++
		return doctor.Result{Level: doctor.OK, Evidence: "private"}
	}}
	dependent := func(id string) doctor.Check {
		return doctor.Check{ID: id, Requires: []string{"probe"}, Run: func(_ context.Context, in doctor.Inputs) doctor.Result {
			if len(in) != 1 || in["probe"].Evidence != "private" {
				t.Fatal(in)
			}
			return doctor.Result{Level: doctor.OK}
		}}
	}
	r, err := doctor.New(dependent("a"), dependent("b"), probe, dependent("unused"))
	if err != nil {
		t.Fatal(err)
	}
	list := r.List()
	list[1].Requires[0] = "tamper"
	for i := 1; i <= 2; i++ {
		report, err := r.Run(context.Background(), doctor.Options{Only: []string{"b", "a"}})
		if err != nil || len(report) != 3 || report[0].ID != "probe" || report[1].ID != "a" || calls != i {
			t.Fatal(report, err, calls)
		}
		data, err := json.Marshal(report)
		if err != nil || strings.Contains(string(data), "private") {
			t.Fatal(string(data), err)
		}
	}
	for _, checks := range [][]doctor.Check{{{}}, {probe, probe}, {dependent("x")}, {dependent("probe")}, {{ID: "x", Run: probe.Run, Fix: &doctor.Fix{}}}} {
		if _, err := doctor.New(checks...); err == nil {
			t.Fatal("accepted invalid registry")
		}
	}
}

func TestRepair(t *testing.T) {
	for _, mode := range []string{"success", "failed", "noop", "ineligible", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			checks, writes := 0, 0
			r, err := doctor.New(doctor.Check{ID: "a", Run: func(context.Context, doctor.Inputs) doctor.Result {
				checks++
				if writes > 0 && mode == "success" {
					return doctor.Result{Level: doctor.OK, Evidence: "verified"}
				}
				if mode == "cancel" {
					cancel()
				}
				return doctor.Result{Level: doctor.Error, Repairable: mode != "ineligible"}
			}, Fix: &doctor.Fix{Description: "repair", Apply: func(context.Context, doctor.Inputs, doctor.Result) error {
				writes++
				if mode == "failed" {
					return errors.New("refused")
				}
				return nil
			}}}, doctor.Check{ID: "b", Requires: []string{"a"}, Run: func(_ context.Context, in doctor.Inputs) doctor.Result {
				if in["a"].Evidence != "verified" {
					t.Fatal(in)
				}
				return doctor.Result{Level: doctor.OK}
			}})
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range []doctor.Options{{Only: []string{"bad"}}, {Apply: []string{"a", "bad"}}, {Only: []string{"b"}, Apply: []string{"a"}}} {
				if _, err := r.Run(ctx, o); err == nil || checks != 0 {
					t.Fatal("did not validate selection first")
				}
			}
			if r.List()[0].Fix != "repair" {
				t.Fatal(r.List())
			}
			report, err := r.Run(ctx, doctor.Options{Apply: []string{"a"}})
			if mode == "cancel" {
				if !errors.Is(err, context.Canceled) || writes != 0 {
					t.Fatal(report, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "success" {
				if checks != 2 || writes != 1 || report[0].Level != doctor.Fixed || report[1].Level != doctor.OK {
					t.Fatal(report)
				}
			} else if report[0].Level != doctor.Error || report[1].Level != doctor.Skipped || (mode == "ineligible") != (writes == 0) {
				t.Fatal(report, writes)
			}
		})
	}
}

// A callback can share the caller's options slice. Changing it after
// validation must never redirect an authorized repair to another resource.
func TestApplySelectionIsFrozen(t *testing.T) {
	opts := doctor.Options{Apply: []string{"first"}}
	var writes []string
	check := func(id string) doctor.Check {
		ready := false
		return doctor.Check{
			ID: id,
			Run: func(context.Context, doctor.Inputs) doctor.Result {
				opts.Apply[0] = "second"
				if ready {
					return doctor.Result{Level: doctor.OK}
				}
				return doctor.Result{Level: doctor.Warning, Repairable: true}
			},
			Fix: &doctor.Fix{
				Description: "create " + id,
				Apply: func(context.Context, doctor.Inputs, doctor.Result) error {
					writes = append(writes, id)
					ready = true
					return nil
				},
			},
		}
	}
	r, err := doctor.New(check("first"), check("second"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := r.Run(context.Background(), opts)
	if err != nil || len(writes) != 1 || writes[0] != "first" || report[1].Level != doctor.Warning {
		t.Fatalf("writes %v, report %+v, error %v", writes, report, err)
	}
}

func TestCancellationAfterApply(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := doctor.New(doctor.Check{
		ID: "test",
		Run: func(context.Context, doctor.Inputs) doctor.Result {
			return doctor.Result{Level: doctor.Warning, Message: "missing", Repairable: true}
		},
		Fix: &doctor.Fix{Description: "create", Apply: func(context.Context, doctor.Inputs, doctor.Result) error {
			cancel()
			return nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	report, err := r.Run(ctx, doctor.Options{Apply: []string{"test"}})
	if !errors.Is(err, context.Canceled) || len(report) != 1 || report[0].Level != doctor.Error || report[0].Fix != "" || report[0].Message == "missing" {
		t.Fatalf("expected unverified repair, got %+v, %v", report, err)
	}
}

func TestCheckCannotDeclareItselfFixed(t *testing.T) {
	r, err := doctor.New(doctor.Check{ID: "test", Run: func(context.Context, doctor.Inputs) doctor.Result {
		return doctor.Result{Level: doctor.Fixed}
	}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := r.Run(context.Background(), doctor.Options{})
	if err != nil || report[0].Level != doctor.Error {
		t.Fatal(report, err)
	}
}
