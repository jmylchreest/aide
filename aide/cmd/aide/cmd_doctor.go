package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jmylchreest/aide/aide/internal/version"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

const doctorUsage = `Usage: aide doctor [--json] [--fix]

Diagnose the runtime, project configuration, stores and MCP daemon.
  --json, -j  Emit a single JSON report
  --fix       Create a missing .aide/bin/aide link without replacing files
  --help, -h  Show this help

Checks are read-only by default. Errors exit 1. Warnings alone exit 0.
`

type doctorCheck struct {
	ID      string `json:"id"`
	Level   string `json:"level"`
	Message string `json:"message"`
	Action  string `json:"action,omitempty"`
}

type doctorReport struct {
	Version  string        `json:"version"`
	Project  string        `json:"project"`
	Checks   []doctorCheck `json:"checks"`
	Errors   int           `json:"errors"`
	Warnings int           `json:"warnings"`
}

func (r *doctorReport) add(id, level, msg, action string) {
	r.Checks = append(r.Checks, doctorCheck{id, level, msg, action})
	switch level {
	case "error":
		r.Errors++
	case "warning":
		r.Warnings++
	}
}

func cmdDoctor(project anchorInfo, args []string, out io.Writer) error {
	var asJSON, fix bool
	for _, arg := range args {
		switch arg {
		case "--json", "-j":
			asJSON = true
		case "--fix":
			fix = true
		case "--help", "-h", "help":
			_, err := io.WriteString(out, doctorUsage)
			return err
		default:
			return fmt.Errorf("unknown doctor option %q (see aide doctor --help)", arg)
		}
	}
	var r doctorReport
	if os.Getenv("AIDE_PROJECT_ROOT") != "" && project.Source != "env" {
		// Other commands can fall back to the current project. A diagnostic
		// report or repair targeting the wrong project would be misleading.
		r.Version = version.Short()
		r.Project = os.Getenv("AIDE_PROJECT_ROOT")
		r.add("project", "error", "Invalid project root override", "Check --project-root or unset AIDE_PROJECT_ROOT.")
	} else {
		r = diagnose(project.Root, project.HasMarker, fix)
	}
	if asJSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(out, "Aide %s · %s\n\n", r.Version, r.Project)
		for _, c := range r.Checks {
			fmt.Fprintf(out, "%-8s %-12s %s\n", c.Level, c.ID, c.Message)
			if c.Action != "" {
				fmt.Fprintf(out, "                      → %s\n", c.Action)
			}
		}
		fmt.Fprintf(out, "\n%d errors, %d warnings\n", r.Errors, r.Warnings)
	}
	if r.Errors > 0 {
		return errors.New("aide doctor found errors")
	}
	return nil
}

func diagnose(root string, marked, fix bool) doctorReport {
	r := doctorReport{Version: version.Short(), Project: root}
	if bun, err := exec.LookPath("bun"); err != nil {
		r.add("bun", "warning", "Bun unavailable on PATH", "Install Bun for assistant plugins and hooks.")
	} else {
		r.add("bun", "ok", bun, "")
	}
	db := computeDBPath(root)
	source := store.CheckoutRoot(db)
	r.integrations(source)
	// Do not echo decoder errors: they can include raw environment or config values.
	cfg, err := config.Load(root)
	if err != nil {
		r.add("config", "error", "Cannot load Aide configuration", "Check ~/.aide/config/aide.json, .aide/config/aide.json and AIDE_* overrides.")
	} else {
		r.add("config", "ok", "Aide configuration loaded", "")
	}
	if !marked && (cfg == nil || !cfg.ForceInit) {
		r.add("project", "error", "No project marker found", "Run inside a project or specify --project-root with a marked directory.")
		return r
	}
	r.add("project", "ok", "Project root resolved", "")
	if cfg != nil {
		r.link(fix)
	}
	r.file("memory", db, "Start an Aide session to initialize memory.")
	if cfg != nil && cfg.Code.StoreEnabled {
		// analysisDir and the normal store constructors would initialize a fresh checkout.
		c, err := checkout.Lookup(root, source)
		switch {
		case os.IsNotExist(err):
			r.add("index", "warning", "Checkout has no index identity", "Run aide code index from this checkout.")
		case err != nil:
			r.add("index", "error", "Cannot resolve checkout identity", "Check the working tree and checkout metadata.")
		default:
			r.file("index", filepath.Join(store.CheckoutDir(db, c), "code", "index.db"), "Run aide code index from this checkout.")
		}
	} else if cfg != nil {
		r.add("index", "info", "Code store disabled by configuration", "")
	}
	r.daemon(db)
	return r
}

func (r *doctorReport) file(id, path, action string) {
	st, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		r.add(id, "warning", "Store file missing", action)
	case err != nil || !st.Mode().IsRegular():
		r.add(id, "error", "Store path unavailable: "+path, "Check the path and permissions.")
	case st.Size() == 0:
		r.add(id, "warning", "Store file is empty", action)
	default:
		r.add(id, "ok", fmt.Sprintf("Store file present (%d bytes)", st.Size()), "")
	}
}

func (r *doctorReport) link(fix bool) {
	const link = ".aide/bin/aide"
	path := filepath.Join(r.Project, link)
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		r.add("binary", "error", "Cannot resolve running executable", "Check the Aide installation.")
		return
	}
	st, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		if !fix {
			r.add("binary", "warning", link+" is missing", "Run aide doctor --fix to create the link.")
			return
		}
		// Use a confined, create-only operation. Normal startup may remove an existing file.
		dir, err := os.OpenRoot(r.Project)
		if err == nil {
			defer dir.Close()
			if err = dir.MkdirAll(filepath.Dir(link), 0755); err == nil {
				err = dir.Symlink(self, link)
			}
		}
		if err != nil {
			r.add("binary", "error", "Could not create "+link, "Check directory permissions and symlink support.")
			return
		}
		r.add("binary", "fixed", "Created "+link, "")
	case err != nil || st.Mode()&os.ModeSymlink == 0:
		r.add("binary", "warning", link+" is not an accessible symlink", "Inspect the existing path before changing it.")
	default:
		target, err := filepath.EvalSymlinks(path)
		if err != nil || target != self {
			r.add("binary", "warning", link+" is broken or points to another binary", "Review the link and the version on PATH before replacing it.")
			return
		}
		r.add("binary", "ok", self, "")
	}
}

func (r *doctorReport) daemon(db string) {
	// GetStatus may provision a checkout on the server. Health.Check only reads
	// daemon metadata and does not require a checkout or a store lock.
	socket := grpcapi.SocketPathFromDB(db)
	if _, err := os.Stat(socket); os.IsNotExist(err) {
		r.add("daemon", "info", "No MCP socket detected", "Start an assistant session for live diagnostics.")
		return
	}
	client, err := grpcapi.NewClientWithSocket(socket)
	if errors.Is(err, grpcapi.ErrSandboxDenied) {
		r.add("daemon", "warning", "Sandbox prevents connecting to MCP", "Retry from a shell with socket access.")
		return
	}
	if err == nil {
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if health, err := client.Health.Check(ctx, &grpcapi.HealthCheckRequest{}); err == nil && health.Healthy {
			if health.Version != "" && health.Version != version.Version {
				r.add("daemon", "warning", "MCP is running version "+health.Version, "Restart all MCP sessions for this project to load the current binary.")
			} else {
				r.add("daemon", "ok", "MCP health check passed", "Run aide status for live watcher and index statistics.")
			}
			return
		}
	}
	r.add("daemon", "warning", "MCP socket exists but the health check failed", "Check socket permissions and restart the project’s MCP sessions if needed.")
}
