package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"cairn/internal/store"
)

func TestQueryHorizonFiltersAndDynamicallyRanks(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(tmpDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	raw := "Alpha distributed consensus raft election leader quorum.\n---\n" +
		"Beta consensus log replication state machine safety.\n---\n" +
		"Gamma storage engine write ahead log compaction."
	ids, err := st.CleaveAndWrite(raw, "")
	if err != nil {
		t.Fatalf("CleaveAndWrite: %v", err)
	}
	if _, err := st.SyncIndex(true); err != nil {
		t.Fatalf("SyncIndex: %v", err)
	}

	eng := New(st)

	// 1. Filtering in Drop View (no stackedIDs): non-matching stones must be filtered out
	compactionHits := eng.QueryHorizon("compaction storage", nil, 8)
	if len(compactionHits) != 1 || compactionHits[0].Note.ID != ids[2] {
		t.Fatalf("expected only Gamma stone (%s) for 'compaction storage', got %+v", ids[2], compactionHits)
	}

	// 2. Dynamic ranking shift as more words are typed
	hits1 := eng.QueryHorizon("consensus election quorum", nil, 8)
	if len(hits1) < 2 || hits1[0].Note.ID != ids[0] {
		t.Fatalf("expected Alpha (%s) ranked #1 for 'consensus election quorum', got %+v", ids[0], hits1)
	}

	hits2 := eng.QueryHorizon("consensus replication state machine", nil, 8)
	if len(hits2) < 2 || hits2[0].Note.ID != ids[1] {
		t.Fatalf("expected Beta (%s) ranked #1 for 'consensus replication state machine', got %+v", ids[1], hits2)
	}

	// 3. Stacked stone exclusion in Cairn View
	stackedIDs := []string{ids[0]}
	cairnHits := eng.QueryHorizon("consensus", stackedIDs, 8)
	for _, h := range cairnHits {
		if h.Note.ID == ids[0] {
			t.Fatalf("expected stacked stone %s to be excluded from Horizon, but it was returned", ids[0])
		}
	}
}

func TestQueryHorizonNoDecayAndFlatRecencyFallback(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(tmpDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Create an older monolith and a newer raw quarry stone
	monoPath := filepath.Join(tmpDir, "monoliths", "older-monolith.md")
	if err := os.WriteFile(monoPath, []byte("# Older Monolith\n\nShared lexical keyword anchor."), 0o644); err != nil {
		t.Fatalf("write monolith: %v", err)
	}
	oldTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(monoPath, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes monolith: %v", err)
	}

	ids, err := st.CleaveAndWrite("Newer raw stone with shared lexical keyword anchor and extra keyword match.", "")
	if err != nil {
		t.Fatalf("CleaveAndWrite: %v", err)
	}
	if _, err := st.SyncIndex(true); err != nil {
		t.Fatalf("SyncIndex: %v", err)
	}

	eng := New(st)

	// Empty query must order strictly by recency (newest raw stone first, older monolith second)
	recencyHits := eng.QueryHorizon("", nil, 8)
	if len(recencyHits) != 2 {
		t.Fatalf("expected 2 recency hits, got %d", len(recencyHits))
	}
	if recencyHits[0].Note.ID != ids[0] {
		t.Fatalf("expected newer raw stone %s ranked #1 on empty query without monolith boost, got %s", ids[0], recencyHits[0].Note.ID)
	}

	// Lexical query must rank purely by FTS5 BM25 without artificial monolith multiplier
	lexicalHits := eng.QueryHorizon("keyword", nil, 8)
	if len(lexicalHits) != 2 || lexicalHits[0].Note.ID != ids[0] {
		t.Fatalf("expected stone with higher keyword frequency (%s) ranked #1 without monolith multiplier, got %+v", ids[0], lexicalHits)
	}
}
