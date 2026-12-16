package grpcapi

import (
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/internal/version"
	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

func TestDoctorPrimaryVersion(t *testing.T) {
	for _, tc := range []struct {
		primary, cli, commit string
		want                 doctor.Level
		message              string
	}{
		{"0.2.5", "0.0.0", "unknown", doctor.Info, "unavailable"},
		{"0.0.0", "0.2.5", "abc12345", doctor.Info, "matches"},
		{"0.0.0", "0.0.0", "def12345", doctor.Info, "different commits"},
		{"0.2.5", "0.2.5", "unknown", doctor.OK, "0.2.5"},
		{"0.2.5", "0.2.6", "unknown", doctor.Warning, "differs"},
	} {
		got := primaryHealth(&HealthCheckResponse{Version: tc.primary, Commit: "abc12345"}, version.Info{Version: tc.cli, Commit: tc.commit})
		if got.Level != tc.want || !strings.Contains(got.Message, tc.message) {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}
