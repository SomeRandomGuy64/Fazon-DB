package main

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	old := dbPath
	t.Cleanup(func() { dbPath = old })
	dbPath = filepath.Join(t.TempDir(), "test.db")
	db, err := openDB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// The sync writes notes with an UPSERT. SQLite lets an outer UPSERT override a
// trigger's own conflict clause, so the old `INSERT OR IGNORE` in the staleness
// triggers failed with "UNIQUE constraint failed: tagset_stale_decks.deck_id"
// whenever the deck was already marked stale.
func TestNoteUpsertWithDeckAlreadyStale(t *testing.T) {
	db := openTestDB(t)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO decks(id, name, is_pool) VALUES(7, 'Database::x', 1)`)
	mustExec(`INSERT INTO notes(id, deck_id, sentence, n_unknown) VALUES(1, 7, 'a', 1)`)
	mustExec(`INSERT INTO tagset_stale_decks VALUES(7)`)
	for _, s := range []string{"b", "c"} {
		mustExec(`INSERT INTO notes(id, deck_id, sentence, n_unknown) VALUES(1, 7, ?, 1)
			ON CONFLICT(id) DO UPDATE SET sentence = excluded.sentence`, s)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM tagset_stale_decks WHERE deck_id = 7`).Scan(&n)
	if n != 1 {
		t.Fatalf("stale marks for deck 7 = %d, want 1", n)
	}
}

func TestSyncHealth(t *testing.T) {
	db := openTestDB(t)
	recordSyncResult(db, errors.New("boom"))
	recordSyncResult(db, errors.New("boom again"))
	if h := getSyncHealth(db); !h.Failing || h.Fails != 2 || h.Error != "boom again" || h.Since == "" {
		t.Fatalf("after 2 failures: %+v", h)
	}
	// Anki being closed is not a sync failure and doesn't reset the count
	recordSyncResult(db, errors.New("AnkiConnect unreachable (is Anki open?): x"))
	if h := getSyncHealth(db); h.Fails != 2 || !h.AnkiClosed {
		t.Fatalf("after Anki closed: %+v", h)
	}
	recordSyncResult(db, nil)
	if h := getSyncHealth(db); h.Failing || h.Fails != 0 || h.Error != "" || h.OkAt == "" || h.AnkiClosed {
		t.Fatalf("after success: %+v", h)
	}
}
