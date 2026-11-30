package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestCareerSelectionLimitAndToggle(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.EnsureUser(ctx, 123); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if err := db.ToggleCareer(ctx, 123, Career{ID: string(rune('a' + i)), Name: "Career"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.ToggleCareer(ctx, 123, Career{ID: "fifth", Name: "Career"}); err == nil {
		t.Fatal("expected fifth career selection to fail")
	}
	if err := db.ToggleCareer(ctx, 123, Career{ID: "a", Name: "Career"}); err != nil {
		t.Fatal(err)
	}
	careers, err := db.SelectedCareers(ctx, 123)
	if err != nil {
		t.Fatal(err)
	}
	if len(careers) != 3 {
		t.Fatalf("selected careers = %d, want 3", len(careers))
	}
}

func TestCareerCacheCanRepresentLoadedCache(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if cached, err := db.CareersCached(ctx); err != nil || cached {
		t.Fatalf("initial CareersCached() = %v, %v; want false, nil", cached, err)
	}
	if err := db.SaveCareers(ctx, []Career{{ID: "1", Name: "Medicine"}}); err != nil {
		t.Fatal(err)
	}
	if cached, err := db.CareersCached(ctx); err != nil || !cached {
		t.Fatalf("after save CareersCached() = %v, %v; want true, nil", cached, err)
	}
}

func TestOpportunityStateTracksNewIDs(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	if err := db.ObserveOpportunities(ctx, []Opportunity{
		{ID: "old-1", Payload: `{"id":"old-1"}`},
		{ID: "old-2", Payload: `{"id":"old-2"}`},
	}); err != nil {
		t.Fatal(err)
	}
	pending, err := db.PendingOpportunities(ctx)
	if err != nil || len(pending) != 2 {
		t.Fatalf("initial unseen IDs pending = %d, err=%v; want 2", len(pending), err)
	}
	for _, id := range []string{"old-1", "old-2"} {
		if err := db.CompleteOpportunity(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	if err := db.ObserveOpportunities(ctx, []Opportunity{
		{ID: "old-1", Payload: `{"id":"old-1"}`},
		{ID: "new-1", Payload: `{"id":"new-1"}`},
		{ID: "new-2", Payload: `{"id":"new-2"}`},
	}); err != nil {
		t.Fatal(err)
	}
	pending, err = db.PendingOpportunities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("pending notices = %d, want only 2 new notices", len(pending))
	}
	if err := db.CompleteOpportunity(ctx, "new-1"); err != nil {
		t.Fatal(err)
	}
	pending, err = db.PendingOpportunities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].ID != "new-2" {
		t.Fatalf("pending after completion = %#v, want only new-2", pending)
	}
}

func TestCleanupRemovesInvisibleProcessedAndEventuallyFailedNotices(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.EnsureUser(ctx, 123); err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveOpportunities(ctx, []Opportunity{
		{ID: "visible", Payload: `{"id":"visible"}`},
		{ID: "disappeared", Payload: `{"id":"disappeared"}`},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteOpportunity(ctx, "visible"); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteOpportunity(ctx, "disappeared"); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkSent(ctx, 123, "disappeared"); err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveOpportunities(ctx, []Opportunity{
		{ID: "visible", Payload: `{"id":"visible"}`},
		{ID: "failed", Payload: `{"id":"failed"}`},
	}); err != nil {
		t.Fatal(err)
	}

	removed, err := db.CleanupInvisible(ctx, []string{"visible", "failed"})
	if err != nil || removed != 1 {
		t.Fatalf("first cleanup removed=%d, err=%v; want processed disappeared row only", removed, err)
	}
	if sent, err := db.HasSent(ctx, 123, "disappeared"); err != nil || sent {
		t.Fatalf("orphan delivery history remains: sent=%v, err=%v", sent, err)
	}

	for attempt := 0; attempt < 7; attempt++ {
		if err := db.MarkOpportunityRetry(ctx, "failed"); err != nil {
			t.Fatal(err)
		}
	}
	removed, err = db.CleanupInvisible(ctx, []string{"visible"})
	if err != nil || removed != 1 {
		t.Fatalf("retry cleanup removed=%d, err=%v; want stale failed row", removed, err)
	}
}

func TestOpenMigratesOlderOpportunityTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "older.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`CREATE TABLE opportunities (notice_id TEXT PRIMARY KEY, payload TEXT NOT NULL, first_seen_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP, processed INTEGER NOT NULL DEFAULT 0)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.ObserveOpportunities(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveOpportunities(ctx, []Opportunity{{ID: "new", Payload: `{"id":"new"}`}}); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkOpportunityRetry(ctx, "new"); err != nil {
		t.Fatalf("retry column was not migrated: %v", err)
	}
}

func TestLegacyProcessedVisibleNoticesAreRequeuedOnce(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "legacy.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.EnsureUser(ctx, 123); err != nil {
		t.Fatal(err)
	}
	if err := db.ObserveOpportunities(ctx, []Opportunity{
		{ID: "visible", Payload: `{"id":"visible"}`},
		{ID: "gone", Payload: `{"id":"gone"}`},
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"visible", "gone"} {
		if err := db.CompleteOpportunity(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.MarkSent(ctx, 123, "visible"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.ExecContext(ctx, `INSERT INTO app_state(key, value) VALUES ('opportunities_initialized', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}

	requeued, err := db.RequeueLegacyVisible(ctx, []string{"visible"})
	if err != nil || requeued != 1 {
		t.Fatalf("legacy requeue count=%d, err=%v; want 1", requeued, err)
	}
	pending, err := db.PendingOpportunities(ctx)
	if err != nil || len(pending) != 1 || pending[0].ID != "visible" {
		t.Fatalf("requeued pending=%#v, err=%v; want visible notice", pending, err)
	}
	if sent, err := db.HasSent(ctx, 123, "visible"); err != nil || !sent {
		t.Fatalf("legacy sent receipt lost: sent=%v, err=%v", sent, err)
	}
	if requeued, err := db.RequeueLegacyVisible(ctx, []string{"visible"}); err != nil || requeued != 0 {
		t.Fatalf("second requeue count=%d, err=%v; want 0", requeued, err)
	}
}
