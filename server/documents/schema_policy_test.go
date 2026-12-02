package documents

import (
	"bytes"
	"errors"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

var requiredName = []byte(`{"type":"object","required":["_id","name"],"properties":{"name":{"type":"string"}}}`)

func TestSchemaModesAndVersionsAcrossReopen(t *testing.T) {
	opt := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	db, catalog, store := openTest(t, opt)
	entry, err := catalog.Create("items")
	check(t, err)
	initial, err := store.GetSchema("items")
	check(t, err)
	if initial.Version != 0 || initial.Mode != Schemaless {
		t.Fatalf("initial schema = %+v", initial)
	}
	strict, report, err := store.SetSchema("items", 0, SchemaSpec{Mode: Strict, JSON: requiredName}, SchemaChangeOptions{})
	check(t, err)
	if strict.Version != 1 || strict.Mode != Strict || report.Checked != 0 || report.Invalid != 0 {
		t.Fatalf("created schema = %+v, report = %+v", strict, report)
	}
	_, err = store.Insert("items", []byte(`{"_id":"reject"}`))
	status(t, err, ErrSchemaViolation)
	var violation *SchemaViolationError
	if !errors.As(err, &violation) || len(violation.Validation.Issues) == 0 {
		t.Fatalf("strict error is missing diagnostics: %v", err)
	}
	_, err = store.Get("items", "reject")
	status(t, err, fastdb.NotFound)
	doc, err := store.Insert("items", []byte(`{"name":"valid"}`))
	check(t, err)
	if len(doc.Warnings) != 0 {
		t.Fatalf("valid insert warned: %+v", doc)
	}
	_, err = store.Replace("items", doc.ID, doc.Revision, []byte(`{"name":42}`))
	status(t, err, ErrSchemaViolation)
	got, err := store.Get("items", doc.ID)
	check(t, err)
	if got.Revision != doc.Revision || !bytes.Equal(got.JSON, doc.JSON) {
		t.Fatal("rejected replacement changed the document")
	}
	check(t, db.Flush())
	warn, report, err := store.SetSchema("items", 1, SchemaSpec{Mode: Warn, JSON: requiredName}, SchemaChangeOptions{})
	check(t, err)
	if warn.Version != 2 || report.Checked != 1 || report.Invalid != 0 {
		t.Fatalf("warn transition = %+v, report = %+v", warn, report)
	}
	check(t, db.Close())

	_, catalog, store = openTest(t, opt)
	active, err := store.GetSchema("items")
	check(t, err)
	if active.Version != 2 || active.Mode != Warn || !bytes.Equal(active.JSON, requiredName) {
		t.Fatalf("recovered schema = %+v", active)
	}
	history, err := store.SchemaAt("items", 1)
	check(t, err)
	if history.Mode != Strict || !bytes.Equal(history.JSON, requiredName) {
		t.Fatalf("recovered history = %+v", history)
	}
	written, err := store.Insert("items", []byte(`{"_id":"warn"}`))
	check(t, err)
	if len(written.Warnings) == 0 {
		t.Fatal("warn insert did not return diagnostics")
	}
	replaced, err := store.Replace("items", doc.ID, doc.Revision, []byte(`{"name":42}`))
	check(t, err)
	if len(replaced.Warnings) == 0 {
		t.Fatal("warn replacement did not return diagnostics")
	}
	trial, err := store.ValidateSchema("items", []byte(`{"_id":"dry"}`))
	check(t, err)
	if trial.Valid || len(trial.Issues) == 0 {
		t.Fatalf("active dry run = %+v", trial)
	}
	_, _, err = store.SetSchema("items", 1, SchemaSpec{Mode: Schemaless}, SchemaChangeOptions{})
	status(t, err, fastdb.Conflict)
	disabled, _, err := store.SetSchema("items", 2, SchemaSpec{Mode: Schemaless}, SchemaChangeOptions{})
	check(t, err)
	if disabled.Mode != Schemaless || disabled.Version != 3 {
		t.Fatalf("disabled schema = %+v", disabled)
	}
	written, err = store.Insert("items", []byte(`{"_id":"no-check"}`))
	check(t, err)
	if len(written.Warnings) != 0 {
		t.Fatal("schemaless insert returned warnings")
	}
	check(t, catalog.Drop("items", entry.ID))
	_, err = catalog.Create("items")
	check(t, err)
	_, err = store.SchemaAt("items", 1)
	status(t, err, fastdb.NotFound)
	active, err = store.GetSchema("items")
	check(t, err)
	if active.Mode != Schemaless || active.Version != 0 {
		t.Fatalf("new collection inherited %+v", active)
	}
}

func TestSchemaCompatibilityAndExplicitOverride(t *testing.T) {
	config, err := fastdb.ResolveOptions(fastdb.Options{})
	check(t, err)
	config.Limits.MaxScanRecords = 1
	_, catalog, store := openTest(t, fastdb.Options{Config: &config})
	_, err = catalog.Create("items")
	check(t, err)
	_, err = catalog.Create("other")
	check(t, err)
	_, err = store.Insert("items", []byte(`{"_id":"old"}`))
	check(t, err)
	_, err = store.Insert("items", []byte(`{"_id":"ok","name":"person"}`))
	check(t, err)
	_, err = store.Insert("other", []byte(`{"_id":"separate"}`))
	check(t, err)
	spec := SchemaSpec{Mode: Strict, JSON: requiredName}
	report, err := store.CheckCompatibility("items", spec)
	check(t, err)
	if report.Checked != 2 || report.Invalid != 1 || len(report.Examples) != 1 ||
		report.Examples[0].ID != "old" || report.SnapshotRevision == 0 {
		t.Fatalf("compatibility = %+v", report)
	}
	_, report, err = store.SetSchema("items", 0, spec, SchemaChangeOptions{})
	status(t, err, ErrIncompatibleSchema)
	if report.Invalid != 1 {
		t.Fatalf("rejection report = %+v", report)
	}
	active, err := store.GetSchema("items")
	check(t, err)
	if active.Version != 0 {
		t.Fatal("incompatible schema was published")
	}
	active, report, err = store.SetSchema("items", 0, spec, SchemaChangeOptions{AllowIncompatible: true})
	check(t, err)
	if active.Version != 1 || report.Invalid != 1 {
		t.Fatalf("override = %+v, report = %+v", active, report)
	}
	old, err := store.Get("items", "old")
	check(t, err)
	if string(old.JSON) != `{"_id":"old"}` {
		t.Fatalf("override rewrote existing data: %s", old.JSON)
	}
}

func TestSchemaPublicationRejectsWritesAfterReview(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	entry, err := catalog.Create("items")
	check(t, err)
	spec := SchemaSpec{Mode: Strict, JSON: requiredName}
	report, err := store.CheckCompatibility("items", spec)
	check(t, err)
	_, err = store.Insert("items", []byte(`{"_id":"after"}`))
	check(t, err)
	_, err = store.publishSchema(entry, 0, spec, report.SnapshotRevision)
	status(t, err, fastdb.Conflict)
	active, err := store.GetSchema("items")
	check(t, err)
	if active.Version != 0 {
		t.Fatal("schema changed despite a new write after review")
	}
}

func TestSchemaChangeInvalidatesPreviouslyValidatedWrite(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	entry, err := catalog.Create("items")
	check(t, err)
	policy, err := store.loadPolicy(entry)
	check(t, err)
	key, err := store.documentKey(entry, "stale")
	check(t, err)
	_, _, err = store.SetSchema("items", 0, SchemaSpec{Mode: Strict, JSON: requiredName}, SchemaChangeOptions{})
	check(t, err)
	_, err = store.commitDocument(entry, key, fastdb.ExpectAbsent, []byte(`{"_id":"stale"}`), &policy)
	status(t, err, fastdb.Conflict)
	_, err = store.Get("items", "stale")
	status(t, err, fastdb.NotFound)
}
