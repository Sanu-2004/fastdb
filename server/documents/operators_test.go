package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestTypedUpdateOperators(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	doc, err := store.Insert("items", []byte(`{"_id":"fixed","meta":{"old":true},"arr":[1,null],"push":[1],"pull":[2,1,2.0,null],"set":[{"n":9e1}],"sum":9007199254740993.1,"tiny":1e-10000}`))
	check(t, err)
	got, err := store.Update("items", "fixed", doc.Revision, []byte(`{
		"condition":{"/arr/1":{"$exists":true,"$eq":null},"/missing":{"$exists":false},"/sum":{"$gt":9007199254740993}},
		"update":{
			"$set":{"/arr/0":"first","/meta/a~1b~0":null},
			"$unset":{"/arr/1":true,"/meta/old":true,"/missing":true},
			"$inc":{"/sum":0.2,"/tiny":1e-10000,"/new":-2},
			"$push":{"/push":[2,3],"/created":null},
			"$pull":{"/pull":2,"/nothing":null},
			"$addToSet":{"/set":{"n":90.00},"/newSet":4}
		}
	}`))
	check(t, err)
	want := `{"_id":"fixed","arr":["first",null],"created":[null],"meta":{"a/b~":null},"new":-2,"newSet":[4],"pull":[1,null],"push":[1,[2,3]],"set":[{"n":9e1}],"sum":9007199254740993.3,"tiny":2e-10000}`
	if got.Revision <= doc.Revision || string(got.JSON) != want {
		t.Fatalf("updated document = %s (%d)", got.JSON, got.Revision)
	}
	_, err = store.Update("items", "fixed", doc.Revision, []byte(`{"update":{"$inc":{"/sum":1}}}`))
	status(t, err, fastdb.Conflict)
	check(t, store.Delete("items", "fixed", got.Revision))
	_, err = store.Insert("items", []byte(`{"_id":"fixed","sum":10}`))
	check(t, err)
	_, err = store.Update("items", "fixed", got.Revision, []byte(`{"update":{"$inc":{"/sum":1}}}`))
	status(t, err, fastdb.Conflict)
}

func TestTypedUpdateRejectsWithoutMutation(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	doc, err := store.Insert("items", []byte(`{"_id":"fixed","n":null,"arr":[1],"huge":1e10000,"obj":{"x":1},"text":"2"}`))
	check(t, err)
	for _, tc := range []struct {
		request string
		want    error
	}{
		{`{"update":{"$set":{"/a":1},"$inc":{"/n":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$inc":{"/huge":1}}}`, fastdb.LimitExceeded},
		{`{"update":{"$set":{"/none/n":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{"/arr/-":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{"/arr/01":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$push":{"/n":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$pull":{"/obj":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$unset":{"/obj":false}}}`, fastdb.InvalidArgument},
		{`{"update":{"$unset":{"/_id":true}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{"/_rev":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{"":{}}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{"/obj":{},"/obj/x":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{"/x~1y":1},"$inc":{"/x~1y":2}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{"/x":1,"\u002fx":2}}}`, fastdb.InvalidArgument},
		{`{"update":{"$unknown":{"/x":1}}}`, fastdb.InvalidArgument},
		{`{"update":{"$set":{}}}`, fastdb.InvalidArgument},
		{`{"condition":{"/arr":{"$gte":1}},"update":{"$set":{"/a":1}}}`, ErrConditionFailed},
		{`{"condition":{"/text":{"$gte":1}},"update":{"$set":{"/a":1}}}`, ErrConditionFailed},
		{`{"condition":{"/missing":{"$ne":null}},"update":{"$set":{"/a":1}}}`, ErrConditionFailed},
		{`{"condition":{"/n":{"$exists":"false"}},"update":{"$set":{"/a":1}}}`, fastdb.InvalidArgument},
		{`{"condition":{"/n":{"$in":3}},"update":{"$set":{"/a":1}}}`, fastdb.InvalidArgument},
		{`{"condition":null,"update":{"$set":{"/a":1}}}`, fastdb.InvalidArgument},
		{strings.Repeat(" ", maxDocumentBytes+1), fastdb.LimitExceeded},
	} {
		t.Run(tc.request[:min(len(tc.request), 100)], func(t *testing.T) {
			_, err := store.Update("items", "fixed", 0, []byte(tc.request))
			status(t, err, tc.want)
			if errors.Is(tc.want, ErrConditionFailed) {
				status(t, err, fastdb.Conflict)
			}
			got, err := store.Get("items", "fixed")
			check(t, err)
			if got.Revision != doc.Revision || !bytes.Equal(got.JSON, doc.JSON) {
				t.Fatalf("rejected operator changed document: %+v", got)
			}
		})
	}
	fields := make([]string, 129)
	for i := range fields {
		fields[i] = fmt.Sprintf(`"/field%d":1`, i)
	}
	_, err = store.Update("items", "fixed", doc.Revision, []byte(`{"update":{"$set":{`+strings.Join(fields, ",")+`}}}`))
	status(t, err, fastdb.LimitExceeded)
}

func TestTypedUpdateConcurrentStockAndWALReopen(t *testing.T) {
	options := fastdb.Options{Mode: fastdb.MemoryPersistent, Path: t.TempDir()}
	db, catalog, store := openTest(t, options)
	_, err := catalog.Create("items")
	check(t, err)
	spec := SchemaSpec{Mode: Strict, JSON: []byte(`{"required":["stock","reserved"],"properties":{"stock":{"type":"integer","minimum":0},"reserved":{"type":"integer","minimum":0}}}`)}
	policy, _, err := store.SetSchema("items", 0, spec, SchemaChangeOptions{})
	check(t, err)
	const stock, attempts = 9, 24
	first, err := store.Insert("items", fmt.Appendf(nil, `{"_id":"fixed","stock":%d,"reserved":0}`, stock))
	check(t, err)
	check(t, db.Checkpoint())
	_, err = store.Update("items", "fixed", first.Revision, []byte(`{"update":{"$inc":{"/stock":-10,"/reserved":1}}}`))
	status(t, err, ErrSchemaViolation)

	type result struct {
		doc Document
		err error
	}
	start := make(chan struct{})
	results := make(chan result, attempts)
	var group sync.WaitGroup
	for range attempts {
		group.Go(func() {
			<-start
			doc, err := store.Update("items", "fixed", 0, []byte(`{"condition":{"/stock":{"$gte":1}},"update":{"$inc":{"/stock":-1,"/reserved":1}}}`))
			results <- result{doc, err}
		})
	}
	close(start)
	group.Wait()
	close(results)
	revisions := make(map[uint64]bool)
	for result := range results {
		if result.err != nil {
			status(t, result.err, ErrConditionFailed)
			continue
		}
		var counts struct{ Stock, Reserved int }
		check(t, json.Unmarshal(result.doc.JSON, &counts))
		if counts.Stock < 0 || counts.Reserved+counts.Stock != stock || revisions[result.doc.Revision] {
			t.Fatalf("invalid reservation: %+v", result.doc)
		}
		revisions[result.doc.Revision] = true
	}
	if len(revisions) != stock {
		t.Fatalf("%d successful reservations, want %d", len(revisions), stock)
	}
	check(t, db.Close())

	_, _, store = openTest(t, options)
	got, err := store.Get("items", "fixed")
	check(t, err)
	if string(got.JSON) != `{"_id":"fixed","reserved":9,"stock":0}` || !revisions[got.Revision] {
		t.Fatalf("recovered stock = %+v", got)
	}
	spec.Mode = Warn
	_, _, err = store.SetSchema("items", policy.Version, spec, SchemaChangeOptions{})
	check(t, err)
	warned, err := store.Update("items", "fixed", got.Revision, []byte(`{"update":{"$inc":{"/stock":-1}}}`))
	check(t, err)
	if len(warned.Warnings) == 0 {
		t.Fatal("expected warn policy diagnostics")
	}
}

func TestTypedUpdateConcurrentIncrements(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	_, err = store.Insert("items", []byte(`{"_id":"fixed","count":0}`))
	check(t, err)
	const workers = 16
	start := make(chan struct{})
	results := make(chan error, workers)
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			<-start
			_, err := store.Update("items", "fixed", 0, []byte(`{"update":{"$inc":{"/count":0.125}}}`))
			results <- err
		})
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		check(t, err)
	}
	got, err := store.Get("items", "fixed")
	check(t, err)
	if string(got.JSON) != `{"_id":"fixed","count":2}` {
		t.Fatalf("lost increment: %s", got.JSON)
	}
}
