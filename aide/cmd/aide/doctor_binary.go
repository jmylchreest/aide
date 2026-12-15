package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jmylchreest/aide/aide/pkg/doctor"
)

func projectBinaryPath(platform string) string {
	name := "aide"
	if platform == "windows" {
		name += ".exe"
	}
	return filepath.Join(".aide", "bin", name)
}

func binaryCheck(root string) doctor.Check {
	link := projectBinaryPath(runtime.GOOS)
	return doctor.Check{ID: "binary", Description: "Compare the project link and invoking executable", Requires: []string{"project"}, Run: func(context.Context, doctor.Inputs) doctor.Result {
		return inspectLink(root, link)
	}, Fix: &doctor.Fix{Description: "Create a missing " + link + " and parent directories", Apply: func(_ context.Context, _ doctor.Inputs, before doctor.Result) error {
		// Root confines parent traversal. Symlink fails if another session
		// creates anything at the destination between the check and this call.
		dir, err := os.OpenRoot(root)
		if err != nil {
			return errors.New("cannot open the selected project")
		}
		defer dir.Close()
		if dir.MkdirAll(filepath.Dir(link), 0755) != nil || dir.Symlink(before.Evidence.(string), link) != nil {
			return errors.New("cannot create " + link + " without replacing an existing entry or leaving the project")
		}
		return nil
	}}}
}

func inspectLink(root, link string) doctor.Result {
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		return doctor.Result{Level: doctor.Error, Message: "Cannot resolve running executable", Action: "Check the Aide installation."}
	}
	path := filepath.Join(root, link)
	fields := map[string]string{"path": path, "cli": self}
	st, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		return doctor.Result{Level: doctor.Warning, Message: link + " is missing", Fields: fields, Action: "Run aide doctor --fix to create the link.", Evidence: self, Repairable: true}
	case err != nil || st.Mode()&os.ModeSymlink == 0:
		return doctor.Result{Level: doctor.Warning, Message: link + " is not an accessible symlink", Fields: fields, Action: "Inspect the existing path before changing it."}
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return doctor.Result{Level: doctor.Warning, Message: link + " is broken", Fields: fields, Action: "Inspect the existing link before replacing it."}
	}
	fields["target"] = target
	if target != self {
		return doctor.Result{Level: doctor.Warning, Message: link + " points to " + target, Fields: fields, Action: "Compare harness installations with the invoking CLI at " + self + " before replacing the link."}
	}
	return doctor.Result{Level: doctor.OK, Message: link + " points to " + self, Fields: fields}
}
