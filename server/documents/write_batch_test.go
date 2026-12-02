package documents

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
)

func TestDocumentWriteBatchMixedAndWALReopen(t *testing.T) {
	for _, mode := range []struct {
		name string
		mode fastdb.Mode
		save func(*fastdb.DB) error
	}{
		{"lsm", fastdb.LSM, (*fastdb.DB).Flush},
		{"checkpoint", fastdb.MemoryPersistent, (*fastdb.DB).Checkpoint},
	} {
		t.Run(mode.name, func(t *testing.T) {
			options := fastdb.Options{Mode: mode.mode, Path: t.TempDir()}
			db, catalog, store := openTest(t, options)
			_, err := catalog.Create("items")
			check(t, err)
			keep, err := store.Insert("items", []byte(`{"_id":"keep","old":true}`))
			check(t, err)
			gone, err := store.Insert("items", []byte(`{"_id":"gone"}`))
			check(t, err)
			check(t, mode.save(db))

			mutations := []DocumentMutation{
				{Kind: MutationInsert, ID: "new", JSON: []byte(`{"n":1}`)},
				{Kind: MutationReplace, ID: "keep", ExpectedRevision: keep.Revision, JSON: []byte(`{"n":2}`)},
				{Kind: MutationDelete, ID: "gone", ExpectedRevision: gone.Revision + 1},
			}
			result, err := store.WriteBatch("items", mutations)
			status(t, err, fastdb.Conflict)
			if result != nil {
				t.Fatalf("failed batch returned results: %+v", result)
			}
			_, err = store.Get("items", "new")
			status(t, err, fastdb.NotFound)
			original, err := store.Get("items", "keep")
			check(t, err)
			if original.Revision != keep.Revision || !bytes.Equal(original.JSON, keep.JSON) {
				t.Fatalf("failed batch replaced existing document = %+v", original)
			}

			mutations[2].ExpectedRevision = gone.Revision
			result, err = store.WriteBatch("items", mutations)
			check(t, err)
			if len(result) != 3 || result[0].Revision <= gone.Revision ||
				result[0].Revision+1 != result[1].Revision || result[1].Revision+1 != result[2].Revision ||
				result[2].ID != "gone" || result[2].JSON != nil {
				t.Fatalf("batch result = %+v", result)
			}
			check(t, db.Close())

			_, _, store = openTest(t, options)
			for index, want := range []string{`{"_id":"new","n":1}`, `{"_id":"keep","n":2}`} {
				got, err := store.Get("items", result[index].ID)
				check(t, err)
				if string(got.JSON) != want || got.Revision != result[index].Revision || !bytes.Equal(got.JSON, result[index].JSON) {
					t.Fatalf("reopened document = %+v, result = %+v", got, result[index])
				}
			}
			_, err = store.Get("items", "gone")
			status(t, err, fastdb.NotFound)
		})
	}
}

func TestDocumentWriteBatchPoliciesAndLimits(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{MaxBatchOperations: 6})
	_, err := catalog.Create("items")
	check(t, err)
	policy := SchemaSpec{Mode: Strict, JSON: []byte(`{"required":["n"]}`)}
	schema, _, err := store.SetSchema("items", 0, policy, SchemaChangeOptions{})
	check(t, err)
	mutations := []DocumentMutation{
		{Kind: MutationInsert, ID: "valid", JSON: []byte(`{"n":1}`)},
		{Kind: MutationInsert, ID: "invalid", JSON: []byte(`{}`)},
	}
	_, err = store.WriteBatch("items", mutations)
	status(t, err, ErrSchemaViolation)
	_, err = store.Get("items", "valid")
	status(t, err, fastdb.NotFound)

	policy.Mode = Warn
	_, _, err = store.SetSchema("items", schema.Version, policy, SchemaChangeOptions{})
	check(t, err)
	got, err := store.WriteBatch("items", mutations)
	check(t, err)
	if len(got) != 2 || len(got[0].Warnings) != 0 || len(got[1].Warnings) == 0 {
		t.Fatalf("warning results = %+v", got)
	}
	for _, tc := range []struct {
		mutations []DocumentMutation
		want      error
	}{
		{nil, fastdb.InvalidArgument},
		{[]DocumentMutation{{Kind: MutationInsert, ID: "fresh", JSON: []byte(`{}`)}, {Kind: MutationInsert, ID: "fresh", JSON: []byte(`{}`)}}, fastdb.InvalidArgument},
		{[]DocumentMutation{{Kind: MutationInsert, ID: "fresh", JSON: []byte(`{"_id":"other"}`)}}, fastdb.InvalidArgument},
		{[]DocumentMutation{{Kind: MutationReplace, ID: "valid", JSON: []byte(`{}`)}}, fastdb.InvalidArgument},
		{[]DocumentMutation{{Kind: MutationDelete, ID: "valid", ExpectedRevision: got[0].Revision, JSON: []byte(`null`)}}, fastdb.InvalidArgument},
		{[]DocumentMutation{{Kind: MutationInsert, ID: "fresh", JSON: []byte(`{}`)}, mutations[0]}, fastdb.Conflict},
		{[]DocumentMutation{
			{Kind: MutationInsert, ID: "fresh", JSON: []byte(`{}`)},
			{Kind: MutationInsert, ID: "extra", JSON: []byte(`{}`)},
			{Kind: MutationDelete, ID: "valid", ExpectedRevision: got[0].Revision},
		}, fastdb.LimitExceeded},
		{[]DocumentMutation{
			{Kind: MutationInsert, ID: "fresh", JSON: []byte(strings.Repeat(" ", maxDocumentBytes/2) + "{}")},
			{Kind: MutationInsert, ID: "extra", JSON: []byte(strings.Repeat(" ", maxDocumentBytes/2) + "{}")},
		}, fastdb.LimitExceeded},
	} {
		_, err := store.WriteBatch("items", tc.mutations)
		status(t, err, tc.want)
		_, err = store.Get("items", "fresh")
		status(t, err, fastdb.NotFound)
	}
	kept, err := store.Get("items", "valid")
	check(t, err)
	if kept.Revision != got[0].Revision {
		t.Fatal("failed batches changed existing revision")
	}
}

func TestDocumentWriteBatchConcurrentConflictIsAtomic(t *testing.T) {
	_, catalog, store := openTest(t, fastdb.Options{})
	_, err := catalog.Create("items")
	check(t, err)
	first, err := store.Insert("items", []byte(`{"_id":"shared"}`))
	check(t, err)

	const writers = 8
	type result struct {
		id  string
		err error
	}
	results := make(chan result, writers)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range writers {
		workers.Go(func() {
			<-start
			id := fmt.Sprintf("item-%d", i)
			_, err := store.WriteBatch("items", []DocumentMutation{
				{Kind: MutationInsert, ID: id, JSON: []byte(`{}`)},
				{Kind: MutationReplace, ID: "shared", ExpectedRevision: first.Revision, JSON: fmt.Appendf(nil, `{"winner":%q}`, id)},
			})
			results <- result{id, err}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	winner := ""
	for result := range results {
		if result.err != nil {
			status(t, result.err, fastdb.Conflict)
			_, err := store.Get("items", result.id)
			status(t, err, fastdb.NotFound)
			continue
		}
		if winner != "" {
			t.Fatal("multiple conflicting batches committed")
		}
		winner = result.id
	}
	shared, err := store.Get("items", "shared")
	check(t, err)
	inserted, err := store.Get("items", winner)
	check(t, err)
	if string(shared.JSON) != fmt.Sprintf(`{"_id":"shared","winner":%q}`, winner) || shared.Revision != inserted.Revision+1 {
		t.Fatalf("winner was not committed atomically: %+v and %+v", shared, inserted)
	}
}
