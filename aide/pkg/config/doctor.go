package config

import (
	"context"

	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

// DoctorCheck loads the same layered settings as normal startup. Keep values
// and decoder errors private because either can include credentials.
func DoctorCheck(root string) doctor.Check {
	return doctor.Check{ID: "config", Description: "Load global, project and environment settings", Run: func(context.Context, doctor.Inputs) doctor.Result {
		settings, err := Resolve(root)
		cfg := new(Config)
		if err != nil || settings.Unmarshal("", cfg) != nil {
			return doctor.Result{Level: doctor.Error, Message: "Cannot load Aide configuration", Action: "Check ~/.aide/config/aide.json, .aide/config/aide.json and AIDE_* overrides."}
		}
		return doctor.Result{Level: doctor.OK, Message: "Aide configuration loaded", Evidence: cfg}
	}}
}
