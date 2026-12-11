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
	for i := 0; i < MaxSelectedCareers; i++ {
		if err := db.ToggleCareer(ctx, 123, Career{ID: string(rune('a' + i)), Name: "Career"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.ToggleCareer(ctx, 123, Career{ID: "third", Name: "Career"}); err == nil {
		t.Fatal("expected third career selection to fail")
	}
	if err := db.ToggleCareer(ctx, 123, Career{ID: "a", Name: "Career"}); err != nil {
		t.Fatal(err)
	}
	careers, err := db.SelectedCareers(ctx, 123)
	if err != nil {
		t.Fatal(err)
	}
	if len(careers) != MaxSelectedCareers-1 {
		t.Fatalf("selected careers = %d, want %d", len(careers), MaxSelectedCareers-1)
	}
}

func TestCareerCachePreservesAPIReturnOrder(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.SaveCareers(ctx, []Career{
		{ID: "2", Name: "Zeta"},
		{ID: "1", Name: "Alfa"},
	}); err != nil {
		t.Fatal(err)
	}
	careers, err := db.Careers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(careers) != 2 || careers[0].ID != "2" || careers[1].ID != "1" {
		t.Fatalf("cached career order = %#v; want API order [2, 1]", careers)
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

func TestSaveKeywordsRejectsEntriesWithFewerThanFourLetters(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	const chatID = int64(123)
	if err := db.EnsureUser(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveKeywords(ctx, chatID, []string{"obras"}); err != nil {
		t.Fatal(err)
	}

	if err := db.SaveKeywords(ctx, chatID, []string{"sol", "ingeniero civil"}); err != ErrKeywordTooShort {
		t.Fatalf("SaveKeywords() error = %v; want ErrKeywordTooShort", err)
	}
	keywords, err := db.Keywords(ctx, chatID)
	if err != nil || len(keywords) != 1 || keywords[0] != "obras" {
		t.Fatalf("saved keywords after rejection = %v, %v; want original [obras]", keywords, err)
	}
	if !KeywordHasMinimumLength("añoa") || !KeywordHasMinimumLength("ingeniero civil") || KeywordHasMinimumLength("sol") {
		t.Error("minimum keyword length should count Unicode letters and ignore spaces")
	}
}

func TestNotificationPreferenceControlsUserBatches(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, chatID := range []int64{1, 2, 3} {
		if err := db.EnsureUser(ctx, chatID); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetNotificationsEnabled(ctx, 2, false); err != nil {
		t.Fatal(err)
	}

	for chatID, want := range map[int64]bool{1: true, 2: false, 3: true} {
		got, err := db.NotificationsEnabled(ctx, chatID)
		if err != nil || got != want {
			t.Errorf("NotificationsEnabled(%d) = %t, %v; want %t", chatID, got, err, want)
		}
	}
	firstBatch, err := db.UserIDsBatch(ctx, nil, 2)
	if err != nil || len(firstBatch) != 2 || firstBatch[0] != 1 || firstBatch[1] != 3 {
		t.Fatalf("enabled users batch = %v, %v; want [1 3]", firstBatch, err)
	}

	if err := db.SetNotificationsEnabled(ctx, 2, true); err != nil {
		t.Fatal(err)
	}
	allUsers, err := db.UserIDsBatch(ctx, nil, 3)
	if err != nil || len(allUsers) != 3 {
		t.Fatalf("users after re-enable = %v, %v; want all 3 users", allUsers, err)
	}
}

func TestStopUserClearsFiltersAndDisablesNotifications(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	const chatID = int64(123)
	if err := db.EnsureUser(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if err := db.ToggleCareer(ctx, chatID, Career{ID: "career-1", Name: "Engineering"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveKeywords(ctx, chatID, []string{"roads", "bridges"}); err != nil {
		t.Fatal(err)
	}

	if err := db.StopUser(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	careers, err := db.SelectedCareers(ctx, chatID)
	if err != nil || len(careers) != 0 {
		t.Fatalf("selected careers after stop = %v, %v; want none", careers, err)
	}
	keywords, err := db.Keywords(ctx, chatID)
	if err != nil || len(keywords) != 0 {
		t.Fatalf("keywords after stop = %v, %v; want none", keywords, err)
	}
	if enabled, err := db.NotificationsEnabled(ctx, chatID); err != nil || enabled {
		t.Fatalf("notifications enabled after stop = %t, %v; want false", enabled, err)
	}
}

func TestOpenMigratesExistingUsersAsNotificationsEnabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "older-users.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE users (chat_id INTEGER PRIMARY KEY, created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO users(chat_id) VALUES (123)`); err != nil {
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
	enabled, err := db.NotificationsEnabled(context.Background(), 123)
	if err != nil || !enabled {
		t.Fatalf("existing user's notifications enabled = %t, %v; want true", enabled, err)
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
