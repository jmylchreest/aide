package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"text/tabwriter"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

const storageUsage = `Usage:
  aide storage status   [--domain NAME] [--json]
  aide storage migrate  [--domain NAME] [--plan | --apply] [--json]
  aide storage rollback [--domain NAME] [--plan | --apply] [--json]

Choose memory, findings, survey, code or all (the default) with --domain.
The global --store flag selects a project in the anchor chain.

Project memory keeps its Bolt records and moves search to Indicis.
Code, findings and survey move both records and search to Indicis for
the selected checkout.

Status and plans are read-only. Both migrate and rollback preview changes
by default. Stop the AIDE daemon and any MCP store owner before --apply.
Use an Indicis-enabled build to migrate and to roll back before downgrading.
After verification AIDE removes the old code and survey Bolt files and
obsolete Bleve indexes. It keeps memory.db and a findings recovery snapshot.
Rollback rebuilds the previous layout from current records.

Set storage.auto_migrate=true or AIDE_STORAGE_AUTO_MIGRATE=1 to opt in to
automatic migration on first use. Explicit storage commands ignore this setting.
`

func cmdStorage(project anchorInfo, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := io.WriteString(out, storageUsage)
		return err
	}
	sub := args[0]
	if sub != "status" && sub != "migrate" && sub != "rollback" {
		return fmt.Errorf("unknown storage command %q (try status, migrate or rollback)", sub)
	}

	fs := flag.NewFlagSet("storage "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var asJSON, plan, apply bool
	fs.BoolVar(&asJSON, "json", false, "")
	if sub != "status" {
		fs.BoolVar(&plan, "plan", false, "")
		fs.BoolVar(&apply, "apply", false, "")
	}
	var domain string
	fs.Func("domain", "", func(v string) error {
		if domain != "" {
			return errors.New("select one domain")
		}
		switch v {
		case "memory", "findings", "survey", "code", "all":
			domain = v
			return nil
		default:
			return errors.New("choose memory, findings, survey, code or all")
		}
	})
	if err := fs.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		_, err = io.WriteString(out, storageUsage)
		return err
	} else if err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unknown storage argument %q", fs.Arg(0))
	}
	if plan && apply {
		return errors.New("--plan and --apply are mutually exclusive")
	}
	var domains []string
	if domain != "" && domain != "all" {
		domains = []string{domain}
	}

	// An invalid explicit root must never redirect a migration to the fallback
	// project discovered from the current working directory.
	if project.Source == "invalid" || os.Getenv("AIDE_PROJECT_ROOT") != "" && project.Source != "env" {
		return errors.New("invalid project root override, check --project-root or AIDE_PROJECT_ROOT")
	}
	settings, err := config.Resolve(project.Root)
	var cfg config.Config
	if err != nil || settings.Unmarshal("", &cfg) != nil {
		return errors.New("cannot load configuration, check aide.json and AIDE_* settings")
	}
	if !project.HasMarker && !cfg.ForceInit {
		return errors.New("no project marker found, run inside a project or specify --project-root")
	}
	// Opening a store during rollback must not select the forward migration.
	cfg.Storage.AutoMigrate = false
	defer config.Set(config.Get())
	config.Set(&cfg)
	dbPath := computeDBPath(project.Root)
	root := store.CheckoutRoot(dbPath)
	if root == "" {
		return errors.New("cannot determine the checkout for storage operations")
	}
	var rows []store.StoragePlan
	rollback := sub == "rollback"
	if apply {
		if grpcapi.SocketExistsForDB(dbPath) {
			return errors.New("stop the AIDE daemon and any MCP store owner before applying storage changes")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		rows, err = store.MigrateStorage(ctx, dbPath, root, domains, rollback)
	} else {
		rows, err = store.PlanStorage(dbPath, root, domains, rollback)
	}
	// Domains commit independently. Report completed steps even if a later
	// domain failed so a caller knows what has already changed.
	if err != nil && len(rows) == 0 {
		return err
	}
	if asJSON {
		if rows == nil {
			rows = []store.StoragePlan{}
		}
		return errors.Join(err, json.NewEncoder(out).Encode(rows))
	}
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "Domain\tCurrent\tTarget\tAction\tBytes\tPath")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n", r.Domain, r.Current, r.Target, r.Action, r.Bytes, r.Path)
	}
	if !apply && sub != "status" {
		fmt.Fprintln(w, "\nPreview only. Stop the daemon and rerun with --apply to make changes.")
	}
	return errors.Join(err, w.Flush())
}
