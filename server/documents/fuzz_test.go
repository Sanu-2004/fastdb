package documents

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

func FuzzDocumentInputs(f *testing.F) {
	corpus := []string{
		`{}`, `{"key":{"children":[null,true,9007199254740993]},"😀":"\ud83d\ude00"}`,
		`{"name":"one","\u006eame":"two"}`, `{"value":"\ud800"}`, `{"value":1e10001}`,
		`{"nested":` + strings.Repeat("[", maxDepth+1) + `null` + strings.Repeat("]", maxDepth+1) + `}`,
		`{"filter":{"count":{"$gte":3}},"limit":5,"sort":[{"field":"count","direction":"desc"}]}`,
		`[{"op":"add","path":"/items/-","value":{"foo":null}}]`,
		`[{"op":"move","from":"/a~1b","path":"/items/0"}]`,
		`[{"op":"test","path":"/a~2b","value":true}]`, `[]`,
	}
	random := rand.New(rand.NewPCG(0x818f042a, 0x52e06cdd))
	for _, entry := range corpus {
		f.Add([]byte(entry))
		for i := 0; i < 12; i++ {
			mutated := []byte(entry)
			position := random.IntN(len(mutated))
			if i%3 == 0 {
				mutated = mutated[:position]
			} else {
				mutated[position] ^= 1 << random.IntN(8)
			}
			f.Add(mutated)
		}
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 4096 {
			return
		}
		if object, err := decodeObject(input); err == nil {
			encoded, err := json.Marshal(object)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeObject(encoded)
			if err != nil || !reflect.DeepEqual(object, decoded) {
				t.Fatalf("valid document changed after round-trip: %v", err)
			}
		}
		if query, err := parseCollectionQuery(input); err == nil && (query.limit < 1 || query.limit > maxQueryLimit) {
			t.Fatalf("accepted query limit %d", query.limit)
		}
		if patch, err := decodePatch(input); err == nil && len(patch) > maxPatchOperations {
			t.Fatalf("accepted %d patch operations", len(patch))
		}
	})
}
