package store

import (
	"context"
	"fmt"
	"os"

	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

// DoctorChecks inspects store files without taking a database lock or
// provisioning an identity for a newly visited checkout.
func DoctorChecks(db, source string) []doctor.Check {
	return []doctor.Check{
		{ID: "memory", Description: "Inspect the shared memory file", Requires: []string{"project"}, Run: func(context.Context, doctor.Inputs) doctor.Result {
			return inspectStoreFile(db, "Start an Aide session to initialize memory.")
		}},
		{ID: "index", Description: "Inspect the checkout code index", Requires: []string{"project", "config"}, Run: func(_ context.Context, in doctor.Inputs) doctor.Result {
			cfg := in["config"].Evidence.(*config.Config)
			if !cfg.Code.StoreEnabled {
				return doctor.Result{Level: doctor.Info, Message: "Code store disabled by configuration"}
			}
			c, err := checkout.Lookup(ProjectRootFromDB(db), source)
			const action = "Run aide code index from this checkout."
			switch {
			case os.IsNotExist(err):
				return doctor.Result{Level: doctor.Warning, Message: "Checkout has no index identity", Action: action}
			case err != nil:
				return doctor.Result{Level: doctor.Error, Message: "Cannot resolve checkout identity", Action: "Check the working tree and checkout metadata."}
			default:
				loc, err := configuredCodeLocation(CheckoutDir(db, c), cfg.Code)
				if err != nil {
					return doctor.Result{Level: doctor.Error, Message: err.Error()}
				}
				if e := loc.validate(); e != nil {
					return doctor.Result{Level: doctor.Error, Message: e.Error()}
				}
				if loc.IsPacked() {
					r := doctor.Result{Fields: map[string]string{"path": loc.Index}, Action: action, Level: doctor.Warning, Message: "Packed code store missing or incomplete"}
					if _, e := os.Stat(loc.Index + ".incomplete"); !os.IsNotExist(e) {
						return r
					}
					if st, e := os.Stat(loc.Index); e == nil && st.IsDir() {
						r.Level, r.Message, r.Action = doctor.OK, "Packed code store present", ""
					}
					return r
				}
				return inspectStoreFile(loc.Index, action)
			}
		}},
	}
}

func inspectStoreFile(path, action string) doctor.Result {
	r := doctor.Result{Fields: map[string]string{"path": path}, Action: action}
	st, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		r.Level, r.Message = doctor.Warning, "Store file missing"
	case err != nil || !st.Mode().IsRegular():
		r.Level, r.Message = doctor.Error, "Store path unavailable: "+path
		r.Action = "Check the path and permissions."
	case st.Size() == 0:
		r.Level, r.Message = doctor.Warning, "Store file is empty"
	default:
		r.Level, r.Message, r.Action = doctor.OK, fmt.Sprintf("Store file present (%d bytes)", st.Size()), ""
	}
	return r
}
