package database

import (
	"context"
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

func TestOpportunityBaselineAndIncrementalDiscovery(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	baselineCreated, err := db.ObserveOpportunities(ctx, []Opportunity{
		{ID: "old-1", Payload: `{"id":"old-1"}`},
		{ID: "old-2", Payload: `{"id":"old-2"}`},
	})
	if err != nil || !baselineCreated {
		t.Fatalf("initial observation = %v, %v; want baseline, nil", baselineCreated, err)
	}
	pending, err := db.PendingOpportunities(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("initial baseline left %d pending notices, err=%v; want 0", len(pending), err)
	}

	baselineCreated, err = db.ObserveOpportunities(ctx, []Opportunity{
		{ID: "old-1", Payload: `{"id":"old-1"}`},
		{ID: "new-1", Payload: `{"id":"new-1"}`},
		{ID: "new-2", Payload: `{"id":"new-2"}`},
	})
	if err != nil || baselineCreated {
		t.Fatalf("incremental observation = %v, %v; want regular scan, nil", baselineCreated, err)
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
