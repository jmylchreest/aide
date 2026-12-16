package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/jmylchreest/aide/aide/internal/version"
	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

// DoctorCheck contacts only the shared primary. GetStatus would also
// provision a checkout, so use Health even for a connected client.
func DoctorCheck(db string) doctor.Check {
	return doctor.Check{ID: "daemon", Description: "Identify the shared MCP primary", Requires: []string{"project"}, Run: func(ctx context.Context, _ doctor.Inputs) doctor.Result {
		socket := SocketPathFromDB(db)
		if _, err := os.Stat(socket); os.IsNotExist(err) {
			return doctor.Result{Level: doctor.Info, Message: "No MCP socket detected", Action: "Start an assistant session for live diagnostics."}
		}
		client, err := NewClientWithSocket(socket)
		if errors.Is(err, ErrSandboxDenied) {
			return doctor.Result{Level: doctor.Warning, Message: "Sandbox prevents connecting to MCP", Action: "Retry from a shell with socket access."}
		}
		if err == nil {
			defer client.Close()
			ctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			if health, err := client.Health.Check(ctx, &HealthCheckRequest{}); err == nil && health.Healthy {
				r := primaryHealth(health, version.GetInfo())
				if health.DbPath != "" && health.DbPath != db {
					expected, err := os.Stat(db)
					actual, otherErr := os.Stat(health.DbPath)
					if err != nil || otherErr != nil || !os.SameFile(expected, actual) {
						r.Level = doctor.Warning
						r.Message += " reports a different database path"
						r.Action = "Check the selected project and legacy memory store before restarting sessions."
					}
				}
				return r
			}
		}
		return doctor.Result{Level: doctor.Warning, Message: "MCP health check failed", Action: "Check the socket and permissions before restarting any sessions."}
	}}
}

func primaryHealth(h *HealthCheckResponse, cli version.Info) doctor.Result {
	fields := map[string]string{"version": h.Version, "commit": h.Commit, "pid": strconv.FormatInt(h.Pid, 10)}
	if h.StartedAtUnix > 0 {
		fields["started_at"] = time.Unix(h.StartedAtUnix, 0).UTC().Format(time.RFC3339)
	}
	r := doctor.Result{Level: doctor.OK, Message: fmt.Sprintf("Shared MCP primary %s (PID %d)", h.Version, h.Pid), Fields: fields}
	switch {
	case !knownVersion(h.Version) || !knownVersion(cli.Version):
		r.Level = doctor.Info
		if knownCommit(h.Commit) && knownCommit(cli.Commit) {
			if h.Commit == cli.Commit {
				r.Message += " matches the CLI commit"
			} else {
				r.Message += " and CLI have different commits"
			}
		} else {
			r.Message += " (release comparison unavailable)"
		}
	case h.Version != cli.Version:
		r.Level = doctor.Warning
		r.Message += " differs from CLI " + cli.Version
		r.Action = "Compare each harness launcher and pin before restarting sessions. The first session can become primary."
	}
	return r
}

func knownVersion(v string) bool { return v != "" && v != "0.0.0" && v != "unknown" }
func knownCommit(c string) bool  { return c != "" && c != "unknown" }
