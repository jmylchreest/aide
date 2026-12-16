package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/jmylchreest/aide/aide/internal/harness"
	"github.com/jmylchreest/aide/aide/internal/version"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/doctor"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

const doctorUsage = `Usage: aide doctor [--json] [--list] [--check ID | --harness NAME] [--fix]

  --list          List checks, dependencies and supported fixes
  --check ID      Select one check and its prerequisites
  --harness NAME  Include shared checks and one of claude, codex, opencode or all
  --json, -j      Print a versioned JSON report
  --fix           Create and verify a missing project binary link

Checks are read-only by default. Errors exit 1. Warnings alone exit 0.
`

type doctorReport struct {
	Schema   int              `json:"schema_version"`
	Version  string           `json:"version"`
	Project  string           `json:"project"`
	Checkout string           `json:"checkout,omitempty"`
	Checks   []doctor.Finding `json:"checks"`
	Errors   int              `json:"errors"`
	Warnings int              `json:"warnings"`
}

func cmdDoctor(project anchorInfo, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var asJSON, fix, list bool
	fs.BoolVar(&asJSON, "json", false, "")
	fs.BoolVar(&asJSON, "j", false, "")
	fs.BoolVar(&fix, "fix", false, "")
	fs.BoolVar(&list, "list", false, "")
	var id string
	fs.Func("check", "", func(v string) error {
		if id != "" || v == "" {
			return errors.New("specify a single non-empty check ID")
		}
		id = v
		return nil
	})
	host := fs.String("harness", "all", "")
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) || len(args) == 1 && args[0] == "help" {
		_, err = io.WriteString(out, doctorUsage)
		return err
	}
	if err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unknown doctor argument %q", fs.Arg(0))
	}
	if list && (fix || id != "") {
		return errors.New("--list cannot be combined with --fix or --check")
	}
	if *host != "all" && id != "" {
		return errors.New("select either --check or --harness")
	}
	opts := doctor.Options{}
	if id != "" {
		opts.Only = []string{id}
	}
	if fix {
		opts.Apply = []string{"binary"}
	}
	if !list && (project.Source == "invalid" || os.Getenv("AIDE_PROJECT_ROOT") != "" && project.Source != "env") {
		invalid := doctor.Finding{ID: "project", Result: doctor.Result{
			Level: doctor.Error, Message: "Invalid project root override",
			Action: "Check --project-root or unset AIDE_PROJECT_ROOT.",
		}}
		return printDoctor(out, asJSON, doctorReport{
			Schema: 1, Version: version.Short(), Project: os.Getenv("AIDE_PROJECT_ROOT"),
			Checks: []doctor.Finding{invalid},
		})
	}
	var db, source string
	if !list {
		db = computeDBPath(project.Root)
		source = store.CheckoutRoot(db)
	}
	registry, err := doctorRegistry(project, db, source, *host)
	if err != nil {
		return err
	}
	if list {
		entries := registry.List()
		if asJSON {
			return json.NewEncoder(out).Encode(map[string]any{"schema_version": 1, "checks": entries})
		}
		for _, e := range entries {
			fmt.Fprintf(out, "%-24s %s", e.ID, e.Description)
			if len(e.Requires) > 0 {
				fmt.Fprint(out, " (requires ", strings.Join(e.Requires, ", "), ")")
			}
			if e.Fix != "" {
				fmt.Fprint(out, " [fix: ", e.Fix, "]")
			}
			fmt.Fprintln(out)
		}
		return nil
	}
	checks, err := registry.Run(context.Background(), opts)
	if err != nil {
		return err
	}
	return printDoctor(out, asJSON, doctorReport{Schema: 1, Version: version.Short(), Project: project.Root, Checkout: source, Checks: checks})
}

func doctorRegistry(project anchorInfo, db, source, host string) (*doctor.Registry, error) {
	checks := []doctor.Check{
		{ID: "bun", Description: "Find Bun on PATH", Run: func(context.Context, doctor.Inputs) doctor.Result {
			if bun, err := exec.LookPath("bun"); err == nil {
				return doctor.Result{Level: doctor.OK, Message: bun}
			}
			return doctor.Result{Level: doctor.Warning, Message: "Bun unavailable on PATH", Action: "Install Bun for assistant plugins and hooks."}
		}},
		config.DoctorCheck(project.Root),
		{ID: "project", Description: "Validate the selected project", Requires: []string{"config"}, Run: func(_ context.Context, in doctor.Inputs) doctor.Result {
			if !project.HasMarker && !in["config"].Evidence.(*config.Config).ForceInit {
				return doctor.Result{Level: doctor.Error, Message: "No project marker found", Action: "Run inside a project or specify --project-root with a marked directory."}
			}
			return doctor.Result{Level: doctor.OK, Message: "Project root resolved"}
		}},
		binaryCheck(project.Root),
	}
	checks = append(checks, store.DoctorChecks(db, source)...)
	checks = append(checks, grpcapi.DoctorCheck(db))
	integrations, err := harness.Checks(source, host)
	if err != nil {
		return nil, err
	}
	return doctor.New(append(checks, integrations...)...)
}

func printDoctor(out io.Writer, asJSON bool, r doctorReport) error {
	for _, c := range r.Checks {
		if c.Level == doctor.Error {
			r.Errors++
		}
		if c.Level == doctor.Warning {
			r.Warnings++
		}
	}
	if asJSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(out, "Aide %s · %s\n", r.Version, r.Project)
		if r.Checkout != "" && !sameLocation(r.Checkout, r.Project) {
			fmt.Fprintln(out, "Checkout:", r.Checkout)
		}
		for _, c := range r.Checks {
			fmt.Fprintf(out, "%-8s %-24s %s\n", c.Level, c.ID, c.Message)
			if c.Action != "" {
				fmt.Fprintf(out, "          → %s\n", c.Action)
			}
		}
		fmt.Fprintf(out, "\n%d errors, %d warnings\n", r.Errors, r.Warnings)
	}
	if r.Errors > 0 {
		return errors.New("aide doctor found errors")
	}
	return nil
}
