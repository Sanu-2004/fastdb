package documents

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestPatchNestedOperationsAndReopen(t *testing.T) {
	options := fastdb.Options{Mode: fastdb.LSM, Path: t.TempDir()}
	db, catalog, store := openTest(t, options)
	_, err := catalog.Create("items")
	check(t, err)
	first, err := store.Insert("items", []byte(`{"_id":"one","a/b~c":{"values":[null,2,3]},"huge":9007199254740993}`))
	check(t, err)
	check(t, db.Flush())

	got, err := store.Patch("items", "one", first.Revision, []byte(`[
		{"op":"test","path":"/huge","value":9.007199254740993e15},
		{"op":"replace","path":"/a~1b~0c/values/0","value":0},
		{"op":"add","path":"/a~1b~0c/values/1","value":1},
		{"op":"add","path":"/a~1b~0c/values/-","value":4},
		{"op":"move","from":"/a~1b~0c/values/0","path":"/a~1b~0c/values/3"},
		{"op":"copy","from":"/a~1b~0c","path":"/copied"},
		{"op":"remove","path":"/copied/values/2"},
		{"op":"test","path":"/_id","value":"one"}
	]`))
	check(t, err)
	want := []byte(`{"_id":"one","a/b~c":{"values":[1,2,3,0,4]},"copied":{"values":[1,2,0,4]},"huge":9007199254740993}`)
	if got.Revision <= first.Revision || got.ID != "one" || !bytes.Equal(got.JSON, want) {
		t.Fatalf("patched document = %+v", got)
	}
	check(t, db.Close())

	_, _, store = openTest(t, options)
	reopened, err := store.Get("items", "one")
	check(t, err)
	if reopened.Revision != got.Revision || !bytes.Equal(reopened.JSON, want) {
		t.Fatalf("reopened document = %+v", reopened)
	}
	_, err = store.Patch("items", "one", first.Revision, []byte(`[]`))
	status(t, err, fastdb.Conflict)
}

func TestPatchFailureLeavesDocumentAndRevisionIntact(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	first, err := store.Insert("items", []byte(`{"_id":"one","arr":[1],"obj":{"n":9007199254740993}}`))
	check(t, err)
	for _, tc := range []struct {
		op     string
		status fastdb.Status
	}{
		{`{"op":"test","path":"/obj/n","value":9007199254740992}`, fastdb.Conflict},
		{`{"op":"test","path":"/absent","value":null}`, fastdb.Conflict},
		{`{"op":"replace","path":"/absent","value":null}`, fastdb.InvalidArgument},
		{`{"op":"add","path":"/absent/n","value":null}`, fastdb.InvalidArgument},
		{`{"op":"remove","path":"/arr/01"}`, fastdb.InvalidArgument},
		{`{"op":"remove","path":"/arr/-"}`, fastdb.InvalidArgument},
		{`{"op":"remove","path":"/arr/1"}`, fastdb.InvalidArgument},
		{`{"op":"add","path":"/bad~2","value":1}`, fastdb.InvalidArgument},
		{`{"op":"replace","path":"#/_id","value":"other"}`, fastdb.InvalidArgument},
		{`{"op":"replace","path":"/_id","value":"other"}`, fastdb.InvalidArgument},
		{`{"op":"move","path":"/elsewhere","from":"/_id"}`, fastdb.InvalidArgument},
		{`{"op":"move","path":"/obj/inside","from":"/obj"}`, fastdb.InvalidArgument},
		{`{"op":"add","path":"/_rev","value":5}`, fastdb.InvalidArgument},
		{`{"op":"replace","path":"","value":{"_id":"other"}}`, fastdb.InvalidArgument},
		{`{"op":"remove","path":""}`, fastdb.InvalidArgument},
		{`{"op":"add","path":"/x"}`, fastdb.InvalidArgument},
		{`{"op":"remove","op":"add","path":"/x","value":1}`, fastdb.InvalidArgument},
	} {
		t.Run(tc.op, func(t *testing.T) {
			input := fmt.Appendf(nil, `[{"op":"add","path":"/staged","value":true},%s]`, tc.op)
			_, err := store.Patch("items", "one", first.Revision, input)
			status(t, err, tc.status)
			current, err := store.Get("items", "one")
			check(t, err)
			if current.Revision != first.Revision || !bytes.Equal(current.JSON, first.JSON) {
				t.Fatalf("failed patch changed document = %+v", current)
			}
		})
	}
	_, err = store.Patch("items", "one", first.Revision, []byte(`[{"op":"test","path":"","value":{"obj":{"n":9007199254740993.0},"arr":[1]," _id":"one","_id":"one"}}]`))
	status(t, err, fastdb.Conflict)
	noop, err := store.Patch("items", "one", first.Revision, []byte(`[{"op":"test","path":"","value":{"obj":{"n":9007199254740993.0},"arr":[1.0],"_id":"one"}}]`))
	check(t, err)
	if noop.Revision != first.Revision {
		t.Fatal("test-only patch advanced revision")
	}
	replaced, err := store.Patch("items", "one", first.Revision, []byte(`[{"op":"replace","path":"","value":{"new":null}},{"op":"test","path":"/_id","value":"one"}]`))
	check(t, err)
	if string(replaced.JSON) != `{"_id":"one","new":null}` {
		t.Fatalf("root replacement = %s", replaced.JSON)
	}
}

func TestPatchSchemaEnforcementAndConcurrentCommit(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	policy := SchemaSpec{Mode: Strict, JSON: []byte(`{"required":["stock"],"properties":{"stock":{"type":"integer","minimum":0}}}`)}
	active, _, err := store.SetSchema("items", 0, policy, SchemaChangeOptions{})
	check(t, err)
	first, err := store.Insert("items", []byte(`{"_id":"one","stock":1}`))
	check(t, err)
	bad := []byte(`[{"op":"replace","path":"/stock","value":-1}]`)
	_, err = store.Patch("items", "one", first.Revision, bad)
	if !errors.Is(err, ErrSchemaViolation) {
		t.Fatalf("strict patch error = %v", err)
	}
	policy.Mode = Warn
	_, _, err = store.SetSchema("items", active.Version, policy, SchemaChangeOptions{})
	check(t, err)
	warned, err := store.Patch("items", "one", first.Revision, bad)
	check(t, err)
	if len(warned.Warnings) == 0 || warned.Revision <= first.Revision {
		t.Fatalf("warn patch = %+v", warned)
	}

	const writers = 8
	start := make(chan struct{})
	results := make(chan error, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			<-start
			patch := fmt.Appendf(nil, `[{"op":"test","path":"/stock","value":-1},{"op":"replace","path":"/stock","value":%d}]`, i)
			_, err := store.Patch("items", "one", warned.Revision, patch)
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else {
			status(t, err, fastdb.Conflict)
		}
	}
	if success != 1 {
		t.Fatalf("successful patches = %d", success)
	}
}

func TestPatchLimitsAndStrictJSON(t *testing.T) {
	config, err := fastdb.ResolveOptions(fastdb.Options{})
	check(t, err)
	config.Limits.MaxValueBytes = 8192
	_, catalog, store := openTest(t, fastdb.Options{Config: &config})
	_, err = catalog.Create("items")
	check(t, err)
	first, err := store.Insert("items", fmt.Appendf(nil, `{"_id":"one","body":"%s","nested":%snull%s}`,
		strings.Repeat("x", 4096), strings.Repeat("[", 63), strings.Repeat("]", 63)))
	check(t, err)
	for _, tc := range []struct {
		input  string
		status fastdb.Status
	}{
		{`[` + strings.Repeat(`{"op":"test","path":""},`, 128) + `{}]`, fastdb.InvalidArgument},
		{`[` + strings.Repeat(`{"op":"test","path":"","value":0},`, 128) + `{}]`, fastdb.LimitExceeded},
		{strings.Repeat(" ", 8193), fastdb.LimitExceeded},
		{`[{"op":"copy","from":"/body","path":"/second"}]`, fastdb.LimitExceeded},
		{`[{"op":"copy","from":"/nested","path":"/nested/0/0"}]`, fastdb.LimitExceeded},
		{`[{"op":"add","path":"/x","value":{"y":1,"\u0079":2}}]`, fastdb.InvalidArgument},
		{`[{"op":"add","path":"/x","value":"\uD800"}]`, fastdb.InvalidArgument},
		{`[] []`, fastdb.InvalidArgument},
	} {
		_, err := store.Patch("items", "one", first.Revision, []byte(tc.input))
		status(t, err, tc.status)
	}
	current, err := store.Get("items", "one")
	check(t, err)
	if current.Revision != first.Revision || !bytes.Equal(current.JSON, first.JSON) {
		t.Fatal("limited patch changed document")
	}
}
