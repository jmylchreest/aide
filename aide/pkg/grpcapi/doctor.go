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
				r := primaryHealth(health)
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

func primaryHealth(h *HealthCheckResponse) doctor.Result {
	fields := map[string]string{"version": h.Version, "commit": h.Commit, "pid": strconv.FormatInt(h.Pid, 10)}
	if h.StartedAtUnix > 0 {
		fields["started_at"] = time.Unix(h.StartedAtUnix, 0).UTC().Format(time.RFC3339)
	}
	r := doctor.Result{Level: doctor.OK, Message: fmt.Sprintf("Shared MCP primary %s (PID %d)", h.Version, h.Pid), Fields: fields}
	if h.Version != "" && h.Version != version.Version {
		r.Level = doctor.Warning
		r.Message += " differs from CLI " + version.Version
		r.Action = "Compare each harness launcher and pin before restarting sessions. The first session can become primary."
	}
	return r
}
