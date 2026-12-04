package notifier

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"sicoes-telegram-bot/internal/database"
)

type fakeSource struct {
	notices []map[string]any
}

func (source fakeSource) Opportunities(context.Context) ([]map[string]any, error) {
	return source.notices, nil
}

type fakeSender struct {
	texts   []string
	markups []any
	chatIDs []int64
	err     error
}

func (sender *fakeSender) SendSilentMessage(_ context.Context, chatID int64, text string, markup any) error {
	if sender.err != nil {
		return sender.err
	}
	sender.chatIDs = append(sender.chatIDs, chatID)
	sender.texts = append(sender.texts, text)
	sender.markups = append(sender.markups, markup)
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
	tests := []struct {
		name    string
		notice  map[string]any
		keyword string
	}{
		{
			name:    "entity",
			notice:  map[string]any{"entidad": "Gobierno Municipal", "description": "Texto general"},
			keyword: "municipal",
		},
		{
			name:    "object beside description",
			notice:  map[string]any{"objeto": "Compra de luminarias", "description": "Texto general"},
			keyword: "luminarias",
		},
		{
			name:    "long description ignoring accents",
			notice:  map[string]any{"description": "Objeto: adquisición de medicamentos"},
			keyword: "adquisicion",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if !Matches(test.notice, nil, []string{test.keyword}) {
				t.Fatalf("expected keyword %q to match notice", test.keyword)
			}
		})
	}
}

func TestKeywordMatchingIgnoresCaseAndAccentMarksButKeepsEnyeDistinct(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		keyword string
		want    bool
	}{
		{
			name:    "unaccented lowercase keyword matches accented uppercase description",
			text:    "ADQUISICIÓN DE EQUIPOS",
			keyword: "adquisicion",
			want:    true,
		},
		{
			name:    "accented uppercase keyword matches unaccented lowercase title",
			text:    "adquisicion de equipos",
			keyword: "ADQUISICIÓN",
			want:    true,
		},
		{
			name:    "enye is not treated as n",
			text:    "ano",
			keyword: "año",
			want:    false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := Matches(map[string]any{"title": test.text}, nil, []string{test.keyword})
			if got != test.want {
				t.Errorf("Matches(%q, %q) = %t; want %t", test.text, test.keyword, got, test.want)
			}
		})
	}
}

func TestDoesNotMatchWithoutFilters(t *testing.T) {
	if Matches(map[string]any{"titulo": "Obra"}, nil, nil) {
		t.Fatal("notice should not match empty filters")
	}
}

func TestMatchesIgnoresLegacyKeywordsShorterThanFourLetters(t *testing.T) {
	if Matches(map[string]any{"title": "sol para una escuela"}, nil, []string{"sol"}) {
		t.Fatal("keyword shorter than four letters should not match")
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
	if err := db.ObserveOpportunities(ctx, []database.Opportunity{{
		ID: "old", Payload: `{"id":"old","title":"architect"}`,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteOpportunity(ctx, "old"); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	service := New(db, fakeSource{notices: []map[string]any{
		{"id": "old", "title": "architect — already known"},
		{"id": "new-match", "title": "architect — new", "web": "https://www.sicoes.gob.bo"},
		{"id": "new-no-match", "title": "construction"},
	}}, sender, "https://sicoes.example", 0, 0)

	sent, err := service.SendMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sent != 1 || len(sender.texts) != 1 || sender.texts[0] != "🔔 Nueva convocatoria\n\n📌 architect — new" {
		t.Fatalf("sent=%d, texts=%q; want only the new matching notice", sent, sender.texts)
	}
	assertShareButtons(t, sender.markups[0], "https://sicoes.example", "https://sicoes.example/new-match/share")
	pending, err := db.PendingOpportunities(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending after successful processing = %d, err=%v; want 0", len(pending), err)
	}
}

func TestSendMatchesSkipsUsersWithNotificationsDisabled(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, chatID := range []int64{123, 456} {
		if err := db.EnsureUser(ctx, chatID); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveKeywords(ctx, chatID, []string{"architect"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetNotificationsEnabled(ctx, 123, false); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	service := New(db, fakeSource{notices: []map[string]any{{"id": "new", "title": "architect"}}}, sender, "", 0, 0)
	sent, err := service.SendMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sent != 1 || len(sender.chatIDs) != 1 || sender.chatIDs[0] != 456 {
		t.Fatalf("sent=%d to chats %v; want only enabled chat 456", sent, sender.chatIDs)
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
	if err := db.ObserveOpportunities(ctx, nil); err != nil {
		t.Fatal(err)
	}
	notice := map[string]any{"id": "new", "title": "architect"}
	source := fakeSource{notices: []map[string]any{notice}}
	sender := &fakeSender{err: errors.New("telegram unavailable")}
	service := New(db, source, sender, "", 0, 0)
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

func TestSendMatchesLoadsUsersInBatchesOfTwenty(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for chatID := int64(1000); chatID < 1021; chatID++ {
		if err := db.EnsureUser(ctx, chatID); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveKeywords(ctx, chatID, []string{"architect"}); err != nil {
			t.Fatal(err)
		}
	}
	sender := &fakeSender{}
	service := New(db, fakeSource{notices: []map[string]any{{"id": "new", "title": "architect"}}}, sender, "", 0, 0)

	sent, err := service.SendMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sent != 21 || len(sender.texts) != 21 {
		t.Fatalf("sent=%d, telegram messages=%d; want 21", sent, len(sender.texts))
	}
}

func TestFormatNoticeBuildsAdsShareURLFromID(t *testing.T) {
	notice := map[string]any{
		"id":          float64(41870),
		"title":       "Aviso",
		"description": "Entidad: Gobierno Municipal\nObjeto: Aviso\nCUCE: 26-123\nTipo: Bienes\nFecha límite de presentación: 04/12/2026",
	}
	message := FormatNotice(notice)
	want := "🔔 Nueva convocatoria\n\n📌 Aviso\n\n🏢 Entidad: Gobierno Municipal\n📦 Tipo: Bienes\n⏰ Fecha límite de presentación: 04/12/2026"
	if message != want {
		t.Fatalf("FormatNotice() = %q", message)
	}
	assertShareButtons(t, NoticeButtons(notice, "https://adcitos.com/api/ads"), "https://adcitos.com", "https://adcitos.com/api/ads/41870/share")
}

func TestMessagePacerAppliesGlobalAndPerChatIntervals(t *testing.T) {
	pacer := &messagePacer{
		globalDelay: 25 * time.Millisecond,
		chatDelay:   60 * time.Millisecond,
		nextChat:    make(map[int64]time.Time),
	}
	ctx := context.Background()
	if err := pacer.Wait(ctx, 1); err != nil {
		t.Fatal(err)
	}
	globalStart := time.Now()
	if err := pacer.Wait(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(globalStart); elapsed < 20*time.Millisecond {
		t.Fatalf("global spacing = %s, want at least 20ms", elapsed)
	}
	chatStart := time.Now()
	if err := pacer.Wait(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(chatStart); elapsed < 25*time.Millisecond {
		t.Fatalf("same-chat spacing = %s, want at least 25ms", elapsed)
	}
}

func assertShareButtons(t *testing.T, markup any, homeURL, shareURL string) {
	t.Helper()
	keyboard, ok := markup.(map[string]any)["inline_keyboard"].([][]map[string]string)
	if !ok || len(keyboard) != 2 || keyboard[1][0]["url"] != shareURL {
		t.Fatalf("inline keyboard = %#v; want anuncio share button %q", markup, shareURL)
	}
	if keyboard[0][0]["text"] != "🌐 ADCitos.com" || keyboard[0][0]["url"] != homeURL || keyboard[1][0]["text"] != "📣 Ver anuncio" {
		t.Fatalf("button labels = %#v", keyboard)
	}
}
