//go:build indicis_backend

package handler

import (
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/store"
)

func TestIdleSurveyMigratedCheckout(t *testing.T) {
	inst, db, root := idleSurveyFixture(t)
	writeSurveyChildren(t, filepath.Join(filepath.Dir(db), "survey"), "old-project")
	c, err := store.CheckoutInfo(db, root)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RegisterCheckout(db, c); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(store.CheckoutDir(db, c), "survey")
	writeSurveyChildren(t, dir, "original")
	if _, err = store.MigrateStorage(t.Context(), db, root, []string{"survey"}, false); err != nil {
		t.Fatal(err)
	}
	if active := store.SurveyDataPath(dir); active != store.DomainSearchPath(dir, "survey") || active == "" {
		t.Fatalf("expected combined survey store, got %q", active)
	}
	checkSurveyChild(t, inst, "original")
	writeSurveyChildren(t, dir, "updated")
	checkSurveyChild(t, inst, "updated")
	if _, err = store.MigrateStorage(t.Context(), db, root, []string{"survey"}, true); err != nil {
		t.Fatal(err)
	}
	checkSurveyChild(t, inst, "updated")
}
