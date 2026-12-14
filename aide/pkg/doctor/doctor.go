// Package doctor runs dependency-ordered diagnostics and explicit, verified
// repairs. It has no global registry, filesystem policy or presentation layer.
package doctor

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Level describes the outcome of one check. An error or skipped prerequisite
// blocks its dependents. Warnings still provide usable evidence.
type Level string

const (
	OK      Level = "ok"
	Info    Level = "info"
	Warning Level = "warning"
	Error   Level = "error"
	Skipped Level = "skipped"
	Fixed   Level = "fixed"
)

// Result is a check's observation. Keep sensitive input in Evidence only.
// Fields, Message and Action are public. Action can describe a manual fix.
type Result struct {
	Level    Level             `json:"level"`
	Message  string            `json:"message"`
	Action   string            `json:"action,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
	Evidence any               `json:"-"`
	// Repairable opts this particular warning or error into the declared fix.
	Repairable bool `json:"-"`
}

// Inputs contains only the direct prerequisites. Treat their evidence as immutable.
type Inputs map[string]Result

// Check belongs to the component that understands the invariant. Run must
// be read-only. A check can return Skipped when it does not apply.
type Check struct {
	ID          string
	Description string
	Requires    []string
	Run         func(context.Context, Inputs) Result
	Fix         *Fix
}

// Fix describes an optional operation. Apply must revalidate its preconditions
// at the point of mutation. Return only errors suitable for public reporting.
type Fix struct {
	Description string
	Apply       func(context.Context, Inputs, Result) error
}

// Entry is a serializable description of a registered check.
type Entry struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Requires    []string `json:"requires,omitempty"`
	Fix         string   `json:"fix,omitempty"`
}

// Finding contains a result and the available repair, if any.
type Finding struct {
	ID string `json:"id"`
	Result
	Fix string `json:"fix,omitempty"`
}

// Registry holds a validated graph. Independent runs have separate evidence.
// Concurrent use requires the supplied callbacks to be concurrency-safe.
type Registry struct {
	checks map[string]Check
	order  []string
}

// New validates the entire graph before any callbacks run. Independent checks
// retain declaration order. Prerequisites may be declared after their consumers.
func New(checks ...Check) (*Registry, error) {
	r := &Registry{checks: make(map[string]Check, len(checks))}
	for _, c := range checks {
		if strings.TrimSpace(c.ID) == "" || c.Run == nil {
			return nil, fmt.Errorf("invalid check %q", c.ID)
		}
		if _, exists := r.checks[c.ID]; exists {
			return nil, fmt.Errorf("duplicate check %q", c.ID)
		}
		c.Requires = slices.Clone(c.Requires)
		if c.Fix != nil {
			f := *c.Fix
			if f.Apply == nil || strings.TrimSpace(f.Description) == "" {
				return nil, fmt.Errorf("invalid fix for %q", c.ID)
			}
			c.Fix = &f
		}
		r.checks[c.ID] = c
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("dependency cycle at %q", id)
		case 2:
			return nil
		}
		c, ok := r.checks[id]
		if !ok {
			return fmt.Errorf("unknown check %q", id)
		}
		state[id] = 1
		for _, dep := range c.Requires {
			if err := visit(dep); err != nil {
				return fmt.Errorf("%s: %w", id, err)
			}
		}
		state[id] = 2
		r.order = append(r.order, id)
		return nil
	}
	for _, c := range checks {
		if err := visit(c.ID); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// List returns the execution order, dependencies and supported fixes.
func (r *Registry) List() []Entry {
	entries := make([]Entry, 0, len(r.order))
	for _, id := range r.order {
		c := r.checks[id]
		e := Entry{ID: id, Description: c.Description, Requires: slices.Clone(c.Requires)}
		if c.Fix != nil {
			e.Fix = c.Fix.Description
		}
		entries = append(entries, e)
	}
	return entries
}

// Options defaults to running every check read-only. Only includes prerequisites
// in the report. Apply explicitly names checks allowed to mutate state.
type Options struct {
	Only  []string
	Apply []string
}

func (r *Registry) selectChecks(opts Options) (map[string]bool, error) {
	selected := map[string]bool{}
	roots := opts.Only
	if len(roots) == 0 {
		roots = r.order
	}
	for _, id := range roots {
		if _, ok := r.checks[id]; !ok {
			return nil, fmt.Errorf("unknown check %q", id)
		}
		selected[id] = true
	}
	for _, id := range opts.Apply {
		if !selected[id] || r.checks[id].Fix == nil {
			return nil, fmt.Errorf("no selected fix for %q", id)
		}
	}
	for i := len(r.order) - 1; i >= 0; i-- {
		id := r.order[i]
		if selected[id] {
			for _, dep := range r.checks[id].Requires {
				selected[dep] = true
			}
		}
	}
	return selected, nil
}

// Run evaluates each selected check once, plus a verification after each
// successful Apply. Downstream checks see verified results. Invalid options
// and cancellation return an error. Diagnostic failures are reported in-band.
// Repairs are sequential and are not rolled back on later failures.
func (r *Registry) Run(ctx context.Context, opts Options) ([]Finding, error) {
	// Do not consult a caller-owned slice after validating repair permissions.
	opts.Apply = slices.Clone(opts.Apply)
	selected, err := r.selectChecks(opts)
	if err != nil {
		return nil, err
	}
	results := make(Inputs, len(selected))
	report := make([]Finding, 0, len(selected))
	for _, id := range r.order {
		if !selected[id] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return report, err
		}
		c := r.checks[id]
		f := evaluate(ctx, c, results, slices.Contains(opts.Apply, id))
		report = append(report, f)
		results[id] = f.Result
	}
	return report, ctx.Err()
}

func evaluate(ctx context.Context, c Check, results Inputs, apply bool) Finding {
	inputs := Inputs{}
	for _, id := range c.Requires {
		dep := results[id]
		if dep.Level == Error || dep.Level == Skipped {
			return Finding{ID: c.ID, Result: Result{Level: Skipped, Message: "Blocked by " + id}}
		}
		inputs[id] = dep
	}
	f := Finding{ID: c.ID, Result: c.Run(ctx, inputs)}
	switch f.Level {
	case OK, Info, Skipped:
		return f
	case Warning, Error:
	default:
		return Finding{ID: c.ID, Result: Result{Level: Error, Message: "Invalid check outcome"}}
	}
	if !f.Repairable || c.Fix == nil {
		return f
	}
	f.Fix = c.Fix.Description
	if !apply || ctx.Err() != nil {
		return f
	}
	if err := c.Fix.Apply(ctx, inputs, f.Result); err != nil {
		f.Level = Error
		f.Message = "Repair failed: " + err.Error()
		return f
	}
	if ctx.Err() != nil {
		return Finding{ID: c.ID, Result: Result{
			Level: Error, Message: "Repair applied but verification canceled",
			Action: "Run the check again before retrying the repair.",
		}}
	}
	after := c.Run(ctx, inputs)
	if after.Level != OK {
		after.Level = Error
		after.Message = "Repair verification failed: " + after.Message
	} else {
		after.Level = Fixed
	}
	return Finding{ID: c.ID, Result: after}
}
