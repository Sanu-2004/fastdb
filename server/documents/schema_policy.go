package documents

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	fastdb "github.com/Sanu-2004/fastdb/bindings/go"
	"github.com/Sanu-2004/fastdb/server/collections"
	"github.com/Sanu-2004/fastdb/server/namespace"
)

// SchemaMode selects how a collection handles schema mismatches.
type SchemaMode uint8

const (
	Schemaless SchemaMode = iota
	Strict
	Warn
)

// SchemaSpec is a proposed collection validation policy.
type SchemaSpec struct {
	Mode SchemaMode
	JSON json.RawMessage
}

// SchemaVersion is an immutable policy version for one collection incarnation.
// Version zero is the implicit schemaless policy.
type SchemaVersion struct {
	SchemaSpec
	Version uint64
}

// SchemaChangeOptions controls compatibility and optional review preconditions.
type SchemaChangeOptions struct {
	AllowIncompatible  bool
	ExpectedCollection *namespace.CollectionID
	ExpectedSnapshot   *uint64
}

var (
	ErrSchemaViolation    = errors.New("document violates its collection schema")
	ErrIncompatibleSchema = errors.New("schema is incompatible with existing documents")
)

// SchemaViolationError describes a rejected strict write.
type SchemaViolationError struct {
	Validation Validation
}

func (*SchemaViolationError) Error() string { return ErrSchemaViolation.Error() }

func (*SchemaViolationError) Unwrap() error { return ErrSchemaViolation }

const (
	schemaRecordFormat = 1
	schemaHeaderSize   = 10
)

type schemaPolicy struct {
	SchemaVersion
	key      []byte
	revision uint64
}

func compilePolicy(spec SchemaSpec) (*Schema, error) {
	switch spec.Mode {
	case Schemaless:
		if len(spec.JSON) != 0 {
			return nil, fastdb.InvalidArgument
		}
		return nil, nil
	case Strict, Warn:
		return CompileSchema(spec.JSON)
	default:
		return nil, fastdb.InvalidArgument
	}
}

func (s *Store) schemaKey(entry collections.Entry, version uint64) ([]byte, error) {
	space, err := namespace.Collection(namespace.Schemas, entry.ID)
	if err != nil {
		return nil, err
	}
	if version == 0 {
		return space.EncodeKey([]byte{'a'}, s.keyBytes)
	}
	var key [9]byte
	key[0] = 'v'
	binary.BigEndian.PutUint64(key[1:], version)
	return space.EncodeKey(key[:], s.keyBytes)
}

func encodeSchema(version SchemaVersion) []byte {
	data := make([]byte, schemaHeaderSize+len(version.JSON))
	data[0], data[1] = schemaRecordFormat, byte(version.Mode)
	binary.BigEndian.PutUint64(data[2:], version.Version)
	copy(data[schemaHeaderSize:], version.JSON)
	return data
}

func decodeSchema(data []byte) (SchemaVersion, error) {
	if len(data) < schemaHeaderSize || len(data) > schemaHeaderSize+maxSchemaSize || data[0] != schemaRecordFormat {
		return SchemaVersion{}, fastdb.Corruption
	}
	mode := SchemaMode(data[1])
	version := binary.BigEndian.Uint64(data[2:])
	body := data[schemaHeaderSize:]
	if version == 0 || mode > Warn || (mode == Schemaless) != (len(body) == 0) {
		return SchemaVersion{}, fastdb.Corruption
	}
	return SchemaVersion{SchemaSpec: SchemaSpec{Mode: mode, JSON: body}, Version: version}, nil
}

func (s *Store) loadPolicy(entry collections.Entry) (schemaPolicy, error) {
	key, err := s.schemaKey(entry, 0)
	if err != nil {
		return schemaPolicy{}, err
	}
	data, revision, err := s.db.Get(key)
	if errors.Is(err, fastdb.NotFound) {
		return schemaPolicy{key: key}, nil
	}
	if err != nil {
		return schemaPolicy{}, err
	}
	version, err := decodeSchema(data)
	return schemaPolicy{SchemaVersion: version, key: key, revision: revision}, err
}

// GetSchema returns the current policy or the implicit schemaless version.
func (s *Store) GetSchema(collection string) (SchemaVersion, error) {
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return SchemaVersion{}, err
	}
	policy, err := s.loadPolicy(entry)
	if err != nil {
		return SchemaVersion{}, err
	}
	if err = s.checkCollection(entry); err != nil {
		return SchemaVersion{}, err
	}
	return policy.SchemaVersion, nil
}

// SchemaAt returns a previously published version of the current incarnation.
func (s *Store) SchemaAt(collection string, version uint64) (SchemaVersion, error) {
	if version == 0 {
		return SchemaVersion{}, fastdb.InvalidArgument
	}
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return SchemaVersion{}, err
	}
	key, err := s.schemaKey(entry, version)
	if err != nil {
		return SchemaVersion{}, err
	}
	data, _, err := s.db.Get(key)
	if err != nil {
		return SchemaVersion{}, err
	}
	history, err := decodeSchema(data)
	if err != nil || history.Version != version {
		return SchemaVersion{}, fastdb.Corruption
	}
	if err = s.checkCollection(entry); err != nil {
		return SchemaVersion{}, err
	}
	return history, nil
}

// ValidateSchema dry-runs the active policy on a supplied JSON object.
func (s *Store) ValidateSchema(collection string, input []byte) (Validation, error) {
	spec, err := s.GetSchema(collection)
	if err != nil {
		return Validation{}, err
	}
	object, err := s.parseInput(input)
	if err != nil {
		return Validation{}, err
	}
	return validatePolicy(spec.SchemaSpec, object)
}

func validatePolicy(spec SchemaSpec, object map[string]any) (Validation, error) {
	compiled, err := compileStoredPolicy(spec)
	if err != nil {
		return Validation{}, err
	}
	return validateCompiledPolicy(compiled, object)
}

func compileStoredPolicy(spec SchemaSpec) (*Schema, error) {
	compiled, err := compilePolicy(spec)
	if err != nil {
		return nil, fmt.Errorf("%w: compile stored schema: %v", fastdb.Corruption, err)
	}
	return compiled, nil
}

func validateCompiledPolicy(compiled *Schema, object map[string]any) (Validation, error) {
	if compiled == nil {
		return Validation{Valid: true}, nil
	}
	return compiled.validateObject(object)
}

func validateDocumentWrite(mode SchemaMode, compiled *Schema, object map[string]any) (Validation, error) {
	validation, err := validateCompiledPolicy(compiled, object)
	if err == nil && !validation.Valid && mode == Strict {
		return Validation{}, &SchemaViolationError{Validation: validation}
	}
	return validation, err
}

// SetSchema reviews one stable collection view and publishes a successor
// policy if the expected version and the reviewed database revision still match.
func (s *Store) SetSchema(collection string, expectedVersion uint64, spec SchemaSpec, options SchemaChangeOptions) (SchemaVersion, Compatibility, error) {
	compiled, err := compilePolicy(spec)
	if err != nil {
		return SchemaVersion{}, Compatibility{}, err
	}
	spec.JSON = bytes.Clone(spec.JSON)
	entry, err := s.catalog.Get(collection)
	if err != nil {
		return SchemaVersion{}, Compatibility{}, err
	}
	if options.ExpectedCollection != nil && entry.ID != *options.ExpectedCollection {
		return SchemaVersion{}, Compatibility{}, fastdb.Conflict
	}
	active, err := s.loadPolicy(entry)
	if err != nil {
		return SchemaVersion{}, Compatibility{}, err
	}
	if active.Version != expectedVersion {
		return SchemaVersion{}, Compatibility{}, fastdb.Conflict
	}
	report, err := s.reviewSchema(entry, compiled)
	if err != nil {
		return SchemaVersion{}, Compatibility{}, err
	}
	if options.ExpectedSnapshot != nil && report.SnapshotRevision != *options.ExpectedSnapshot {
		return SchemaVersion{}, Compatibility{}, fastdb.Conflict
	}
	if report.Invalid != 0 && !options.AllowIncompatible {
		return SchemaVersion{}, report, ErrIncompatibleSchema
	}
	version, err := s.publishSchema(entry, expectedVersion, spec, report.SnapshotRevision)
	return version, report, err
}

func (s *Store) publishSchema(entry collections.Entry, expectedVersion uint64, spec SchemaSpec, snapshotRevision uint64) (SchemaVersion, error) {
	active, err := s.loadPolicy(entry)
	if err != nil {
		return SchemaVersion{}, err
	}
	if active.Version != expectedVersion {
		return SchemaVersion{}, fastdb.Conflict
	}
	if expectedVersion == math.MaxUint64 {
		return SchemaVersion{}, fastdb.LimitExceeded
	}
	version := SchemaVersion{SchemaSpec: spec, Version: expectedVersion + 1}
	history, err := s.schemaKey(entry, version.Version)
	if err != nil {
		return SchemaVersion{}, err
	}
	batch, err := s.db.NewBatch()
	if err != nil {
		return SchemaVersion{}, err
	}
	defer batch.Close()
	if err := s.catalog.Guard(batch, entry); err != nil {
		return SchemaVersion{}, err
	}
	if err := batch.ExpectDatabaseRevision(snapshotRevision); err != nil {
		return SchemaVersion{}, err
	}
	if err := batch.Expect(history, fastdb.ExpectAbsent); err != nil {
		return SchemaVersion{}, err
	}
	data := encodeSchema(version)
	if err := batch.Put(history, data); err != nil {
		return SchemaVersion{}, err
	}
	if err := batch.Put(active.key, data); err != nil {
		return SchemaVersion{}, err
	}
	if err := batch.Commit(); err != nil {
		return SchemaVersion{}, err
	}
	return version, nil
}
