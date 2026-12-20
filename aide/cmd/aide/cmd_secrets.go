package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jmylchreest/aide/aide/internal/loom"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

func cmdSecrets(dbPath string, args []string) error {
	if len(args) != 1 || args[0] != "audit" {
		return errors.New("usage: aide secrets audit")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	report, err := auditProject(ctx, dbPath)
	if err != nil {
		return err
	}
	err = loom.AuditSecrets(&report)
	for _, issue := range report.Issues {
		fmt.Println(issue)
	}
	fmt.Printf("Scanned %d records, %d flagged\n", report.Scanned, len(report.Issues))
	if err != nil {
		return err
	}
	if len(report.Issues) > 0 {
		return errors.New("possible secrets detected")
	}
	return nil
}

func auditProject(ctx context.Context, path string) (secrets.Report, error) {
	if grpcapi.SocketExistsForDB(path) {
		client, err := grpcapi.NewClientForDB(path)
		if err != nil {
			return secrets.Report{}, err
		}
		defer client.Close()
		r, err := client.Memory.AuditSecrets(ctx, &grpcapi.AuditSecretsRequest{})
		if err != nil {
			return secrets.Report{}, err
		}
		return secrets.Report{Scanned: r.Scanned, Issues: r.Issues}, nil
	}
	db, err := store.NewReadOnlyBoltStore(path)
	if err != nil {
		return secrets.Report{}, err
	}
	defer db.Close()
	return db.AuditSecrets(ctx)
}
