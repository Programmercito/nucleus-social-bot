package notifier

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"sicoes-telegram-bot/internal/database"
)

type fakeSource struct {
	notices []map[string]any
}

func (source fakeSource) Opportunities(context.Context) ([]map[string]any, error) {
	return source.notices, nil
}

type fakeSender struct {
	texts []string
	err   error
}

func (sender *fakeSender) SendMessage(_ context.Context, _ int64, text string, _ any) error {
	if sender.err != nil {
		return sender.err
	}
	sender.texts = append(sender.texts, text)
	return nil
}

func TestCareerMatchUsesCareerIDs(t *testing.T) {
	notice := map[string]any{"career_id": float64(16), "career_ids": []any{float64(1), float64(16), float64(42)}}
	if !Matches(notice, []database.Career{{ID: "16", Name: "Farmacia"}}, nil) {
		t.Fatal("expected the matching career ID to match")
	}
}

func TestCareerNameInDescriptionDoesNotReplaceIDMatch(t *testing.T) {
	notice := map[string]any{
		"title":       "Compra de insumos",
		"description": "Farmacia",
		"career_ids":  []any{float64(1)},
	}
	if Matches(notice, []database.Career{{ID: "16", Name: "Farmacia"}}, nil) {
		t.Fatal("career filter should match the API career ID, not a name substring")
	}
}

func TestMatchesKeywordAcrossFields(t *testing.T) {
	notice := map[string]any{"entidad": "Gobierno Municipal", "objeto": "Compra de insumos"}
	if !Matches(notice, nil, []string{"municipal"}) {
		t.Fatal("expected keyword to match a notice field")
	}
}

func TestDoesNotMatchWithoutFilters(t *testing.T) {
	if Matches(map[string]any{"titulo": "Obra"}, nil, nil) {
		t.Fatal("notice should not match empty filters")
	}
}

func TestNoticeIDIsStable(t *testing.T) {
	if got := NoticeID(map[string]any{"id": float64(42)}); got != "42" {
		t.Fatalf("NoticeID() = %q, want 42", got)
	}
	first := NoticeID(map[string]any{"name": "A"})
	if second := NoticeID(map[string]any{"name": "A"}); first != second {
		t.Fatalf("content-derived IDs differ: %q and %q", first, second)
	}
}

func TestSendMatchesEvaluatesOnlyNewNotices(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.EnsureUser(ctx, 123); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveKeywords(ctx, 123, []string{"architect"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ObserveOpportunities(ctx, []database.Opportunity{{
		ID: "old", Payload: `{"id":"old","title":"architect"}`,
	}}); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	service := New(db, fakeSource{notices: []map[string]any{
		{"id": "old", "title": "architect — already known"},
		{"id": "new-match", "title": "architect — new"},
		{"id": "new-no-match", "title": "construction"},
	}}, sender, "https://sicoes.example")

	sent, err := service.SendMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sent != 1 || len(sender.texts) != 1 || sender.texts[0] != "📢 architect — new\nConvocatoria: https://sicoes.example/new-match/share" {
		t.Fatalf("sent=%d, texts=%q; want only the new matching notice", sent, sender.texts)
	}
	pending, err := db.PendingOpportunities(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending after successful processing = %d, err=%v; want 0", len(pending), err)
	}
}

func TestFailedDeliveryRemainsPendingForRetry(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := db.EnsureUser(ctx, 123); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveKeywords(ctx, 123, []string{"architect"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ObserveOpportunities(ctx, nil); err != nil {
		t.Fatal(err)
	}
	notice := map[string]any{"id": "new", "title": "architect"}
	source := fakeSource{notices: []map[string]any{notice}}
	sender := &fakeSender{err: errors.New("telegram unavailable")}
	service := New(db, source, sender, "")
	if _, err := service.SendMatches(ctx); err != nil {
		t.Fatal(err)
	}
	pending, err := db.PendingOpportunities(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("failed delivery pending count = %d, err=%v; want 1", len(pending), err)
	}

	sender.err = nil
	if sent, err := service.SendMatches(ctx); err != nil || sent != 1 {
		t.Fatalf("retry sent=%d, err=%v; want 1, nil", sent, err)
	}
	pending, err = db.PendingOpportunities(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending after retry = %d, err=%v; want 0", len(pending), err)
	}
}

func TestFormatNoticeBuildsAdsShareURLFromID(t *testing.T) {
	message := FormatNotice(map[string]any{"id": float64(41870), "title": "Aviso"}, "https://adcitos.com/api/ads")
	if message != "📢 Aviso\nConvocatoria: https://adcitos.com/api/ads/41870/share" {
		t.Fatalf("FormatNotice() = %q", message)
	}
}
