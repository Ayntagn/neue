package shortsearch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
)

// CandidateSnapshot describes one atomic view of the index. Matches may
// contain false positives, which require exact matching.
type CandidateSnapshot struct {
	versions map[string]string
	Matches  map[string]struct{}
}

// Version returns the version of a path at lookup time, or an empty string
// if no version can be used to exclude the path.
func (c CandidateSnapshot) Version(path string) string { return c.versions[path] }

// Reader reuses one read-only connection for concurrent candidate lookups.
type Reader struct {
	db         *sql.DB
	candidates lookupState
}

// OpenReader opens an existing compatible index without a write transaction.
func OpenReader(ctx context.Context, filename string) (*Reader, error) {
	db, err := openDatabase(filename, true)
	if err != nil {
		return nil, err
	}
	var appID int
	var version string
	err = db.QueryRowContext(ctx, schemaIdentity).Scan(&appID, &version)
	if err == nil && (appID != applicationID || version != schemaVersion) {
		err = ErrIncompatible
	}
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("shortsearch: read database: %w", err)
	}
	return &Reader{db: db, candidates: newLookupState()}, nil
}

// Close releases the read-only connection and its prepared lookup.
func (r *Reader) Close() error { return r.db.Close() }

// Lookup returns query postings and indexed versions from one read snapshot.
// On error, the caller must use its regular search path.
func (r *Reader) Lookup(ctx context.Context, query string) (CandidateSnapshot, error) {
	return r.candidates.lookup(ctx, r.db, query)
}

type lookupState struct {
	gate       chan struct{}
	statement  *sql.Stmt
	databaseID int64
	generation int64
	versions   map[string]string
}

func newLookupState() lookupState {
	return lookupState{gate: make(chan struct{}, 1), generation: -1}
}

// All branches use one SQLite read snapshot. Once versions are loaded, the
// change log supplies changed paths and the FTS table supplies query postings.
// The database ID detects a replacement if the connection has reopened.
const lookupSQL = `
WITH snapshot AS MATERIALIZED (
    SELECT database_id, generation,
           ?1 != database_id OR ?2 < 0 OR ?2 > generation OR ?2 < generation - ?3 AS rebuild
    FROM lookup_state
)
SELECT 0, database_id, generation, '', NULL FROM snapshot
UNION ALL
SELECT 1, database_id, generation, documents.path, documents.version FROM snapshot CROSS JOIN documents WHERE rebuild
UNION ALL
SELECT 1, database_id, snapshot.generation, lookup_changes.path, documents.version
FROM snapshot CROSS JOIN lookup_changes LEFT JOIN documents ON documents.path = lookup_changes.path
WHERE NOT rebuild AND lookup_changes.generation > ?2
UNION ALL
SELECT 2, 0, 0, documents.path, NULL FROM grams JOIN documents ON documents.id = grams.rowid WHERE grams MATCH ?4`

func (state *lookupState) lookup(ctx context.Context, db *sql.DB, query string) (CandidateSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return CandidateSnapshot{}, err
	}
	terms := queryTerms(query)
	if terms == "" {
		return CandidateSnapshot{}, ErrUnfilterable
	}
	select {
	case state.gate <- struct{}{}:
		defer func() { <-state.gate }()
	case <-ctx.Done():
		return CandidateSnapshot{}, ctx.Err()
	}
	if state.statement == nil {
		statement, err := db.PrepareContext(ctx, lookupSQL)
		if err != nil {
			return CandidateSnapshot{}, err
		}
		state.statement = statement
	}
	rows, err := state.statement.QueryContext(ctx, state.databaseID, state.generation, lookupChangeHistory, terms)
	if err != nil {
		return CandidateSnapshot{}, err
	}
	defer rows.Close()
	const (
		generationRow = iota
		versionRow
		candidateRow
	)
	var databaseID int64
	generation := int64(-1)
	versions := state.versions
	var matches map[string]struct{}
	var kind int
	var rowDatabaseID, rowGeneration int64
	var path string
	var version sql.NullString
	for rows.Next() {
		if err := rows.Scan(&kind, &rowDatabaseID, &rowGeneration, &path, &version); err != nil {
			return CandidateSnapshot{}, err
		}
		if kind != candidateRow && generation < 0 {
			databaseID, generation = rowDatabaseID, rowGeneration
			if state.databaseID != databaseID || state.generation < 0 || state.generation > generation || state.generation < generation-lookupChangeHistory {
				versions = make(map[string]string)
			} else if state.generation != generation {
				// Earlier callers can still be verifying their snapshot's versions.
				versions = maps.Clone(state.versions)
			}
		}
		switch kind {
		case generationRow:
		case versionRow:
			if version.Valid {
				versions[path] = version.String
			} else {
				delete(versions, path)
			}
		case candidateRow:
			if matches == nil {
				matches = make(map[string]struct{})
			}
			matches[path] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return CandidateSnapshot{}, err
	}
	if generation < 0 {
		return CandidateSnapshot{}, errors.New("shortsearch: missing lookup generation")
	}
	state.databaseID, state.generation, state.versions = databaseID, generation, versions
	return CandidateSnapshot{versions: versions, Matches: matches}, nil
}
