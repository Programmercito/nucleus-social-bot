package notifier

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"sicoes-telegram-bot/internal/database"
)

type OpportunitiesSource interface {
	Opportunities(context.Context) ([]map[string]any, error)
}

type Sender interface {
	SendMessage(context.Context, int64, string, any) error
}

type Service struct {
	db           *database.Database
	source       OpportunitiesSource
	sender       Sender
	shareURLBase string
}

func New(db *database.Database, source OpportunitiesSource, sender Sender, shareURLBase string) *Service {
	return &Service{db: db, source: source, sender: sender, shareURLBase: shareURLBase}
}

func (service *Service) CacheCareersIfNeeded(ctx context.Context, fetch func(context.Context) ([]database.Career, error)) error {
	cached, err := service.db.CareersCached(ctx)
	if err != nil {
		return err
	}
	if cached {
		log.Print("using careers cached in SQLite")
		return nil
	}
	careers, err := fetch(ctx)
	if err != nil {
		return fmt.Errorf("fetch careers for initial cache: %w", err)
	}
	if err := service.db.SaveCareers(ctx, careers); err != nil {
		return err
	}
	log.Printf("cached %d careers in SQLite", len(careers))
	return nil
}

func (service *Service) SendMatches(ctx context.Context) (int, error) {
	notices, err := service.source.Opportunities(ctx)
	if err != nil {
		return 0, err
	}
	newCandidates := make([]database.Opportunity, 0, len(notices))
	activeIDs := make([]string, 0, len(notices))
	for _, notice := range notices {
		payload, err := json.Marshal(notice)
		if err != nil {
			return 0, fmt.Errorf("encode SICOES notice: %w", err)
		}
		id := NoticeID(notice)
		activeIDs = append(activeIDs, id)
		newCandidates = append(newCandidates, database.Opportunity{ID: id, Payload: string(payload)})
	}
	baselineCreated, err := service.db.ObserveOpportunities(ctx, newCandidates)
	if err != nil {
		return 0, err
	}
	if baselineCreated {
		log.Printf("initialized SICOES baseline with %d active notices", len(newCandidates))
	}
	pending, err := service.db.PendingOpportunities(ctx)
	if err != nil {
		return 0, err
	}
	if len(pending) == 0 {
		removed, err := service.db.CleanupInvisible(ctx, activeIDs)
		if err != nil {
			return 0, err
		}
		log.Printf("SICOES scan: %d active notices, 0 pending notices, removed %d invisible records", len(notices), removed)
		return 0, nil
	}

	chatIDs, err := service.db.UserIDs(ctx)
	if err != nil {
		return 0, err
	}
	type userFilters struct {
		chatID    int64
		careerIDs []string
		terms     []string
	}
	users := make([]userFilters, 0, len(chatIDs))
	for _, chatID := range chatIDs {
		careers, err := service.db.SelectedCareers(ctx, chatID)
		if err != nil {
			return 0, err
		}
		keywords, err := service.db.Keywords(ctx, chatID)
		if err != nil {
			return 0, err
		}
		careerIDs := make([]string, 0, len(careers))
		for _, career := range careers {
			careerIDs = append(careerIDs, career.ID)
		}
		terms := make([]string, 0, len(keywords))
		for _, keyword := range keywords {
			if term := Normalize(keyword); term != "" {
				terms = append(terms, term)
			}
		}
		if len(careerIDs) > 0 || len(terms) > 0 {
			users = append(users, userFilters{chatID: chatID, careerIDs: careerIDs, terms: terms})
		}
	}

	sentCount := 0
	for _, item := range pending {
		var notice map[string]any
		if err := json.Unmarshal([]byte(item.Payload), &notice); err != nil {
			return sentCount, fmt.Errorf("decode pending SICOES notice %s: %w", item.ID, err)
		}
		content := Normalize(noticeSearchContent(notice))
		deliveryFailed := false
		for _, user := range users {
			if !matchesNoticeFilters(notice, content, user.careerIDs, user.terms) {
				continue
			}
			alreadySent, err := service.db.HasSent(ctx, user.chatID, item.ID)
			if err != nil {
				return sentCount, err
			}
			if alreadySent {
				continue
			}
			if err := service.sender.SendMessage(ctx, user.chatID, FormatNotice(notice, service.shareURLBase), nil); err != nil {
				log.Printf("send SICOES notice %s to chat %d: %v", item.ID, user.chatID, err)
				deliveryFailed = true
				if ctx.Err() != nil {
					return sentCount, ctx.Err()
				}
				continue
			}
			if err := service.db.MarkSent(ctx, user.chatID, item.ID); err != nil {
				return sentCount, err
			}
			sentCount++
		}
		if !deliveryFailed {
			if err := service.db.CompleteOpportunity(ctx, item.ID); err != nil {
				return sentCount, err
			}
		} else if err := service.db.MarkOpportunityRetry(ctx, item.ID); err != nil {
			return sentCount, err
		}
	}
	removed, err := service.db.CleanupInvisible(ctx, activeIDs)
	if err != nil {
		return sentCount, err
	}
	log.Printf("SICOES scan: %d active notices, %d new/pending notices, %d delivered, %d invisible records removed", len(notices), len(pending), sentCount, removed)
	return sentCount, nil
}

func Matches(notice map[string]any, careers []database.Career, keywords []string) bool {
	careerIDs := make([]string, 0, len(careers))
	for _, career := range careers {
		careerIDs = append(careerIDs, career.ID)
	}
	terms := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		if term := Normalize(keyword); term != "" {
			terms = append(terms, term)
		}
	}
	content := Normalize(noticeSearchContent(notice))
	return matchesNoticeFilters(notice, content, careerIDs, terms)
}

func matchesNoticeFilters(notice map[string]any, normalizedContent string, careerIDs, keywordTerms []string) bool {
	if len(careerIDs) > 0 {
		wanted := make(map[string]struct{}, len(careerIDs))
		for _, id := range careerIDs {
			wanted[id] = struct{}{}
		}
		for _, id := range noticeCareerIDs(notice) {
			if _, ok := wanted[id]; ok {
				return true
			}
		}
	}
	return matchesNormalizedContent(normalizedContent, keywordTerms)
}

func noticeCareerIDs(notice map[string]any) []string {
	var ids []string
	appendID := func(value any) {
		if value == nil {
			return
		}
		id := strings.TrimSpace(fmt.Sprint(value))
		if id != "" && id != "<nil>" {
			ids = append(ids, id)
		}
	}
	appendID(notice["career_id"])
	switch values := notice["career_ids"].(type) {
	case []any:
		for _, value := range values {
			appendID(value)
		}
	case []string:
		for _, value := range values {
			appendID(value)
		}
	}
	if careers, ok := notice["careers"].([]any); ok {
		for _, value := range careers {
			if career, ok := value.(map[string]any); ok {
				appendID(career["id"])
			}
		}
	}
	return ids
}

func noticeSearchContent(notice map[string]any) string {
	parts := []string{
		firstValue(notice, "title", "titulo"),
		firstValue(notice, "description", "descripcion", "objeto"),
		firstValue(notice, "entity", "entidad", "institution", "institucion"),
	}
	if category, ok := notice["category"].(map[string]any); ok {
		parts = append(parts, firstValue(category, "name", "nombre"))
	}
	return strings.Join(parts, " ")
}

func matchesNormalizedContent(content string, normalizedTerms []string) bool {
	for _, term := range normalizedTerms {
		if strings.Contains(content, term) {
			return true
		}
	}
	return false
}

func Normalize(value string) string {
	decomposed := norm.NFD.String(strings.ToLower(value))
	var result strings.Builder
	for _, char := range decomposed {
		if !unicode.Is(unicode.Mn, char) {
			result.WriteRune(char)
		}
	}
	return strings.Join(strings.Fields(result.String()), " ")
}

func NoticeID(notice map[string]any) string {
	if value := firstValue(notice, "id", "uuid", "codigo", "code", "numero", "nro"); value != "" {
		return value
	}
	encoded, _ := json.Marshal(notice)
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:])
}

func FormatNotice(notice map[string]any, shareURLBase string) string {
	title := firstValue(notice, "title", "titulo", "nombre", "objeto")
	if title == "" {
		title = "Convocatoria SICOES"
	}
	lines := []string{"📢 " + title}
	if description := firstValue(notice, "description", "descripcion"); description != "" {
		lines = append(lines, description)
	}
	if link := noticeShareURL(notice, shareURLBase); link != "" {
		lines = append(lines, "Convocatoria: "+link)
	}
	return strings.Join(lines, "\n")
}

func noticeShareURL(notice map[string]any, shareURLBase string) string {
	if explicit := firstValue(notice, "share_url", "shareUrl", "url_share"); explicit != "" {
		return explicit
	}
	id := firstValue(notice, "id")
	if id == "" || shareURLBase == "" {
		return ""
	}
	return strings.TrimRight(shareURLBase, "/") + "/" + url.PathEscape(id) + "/share"
}

func firstValue(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := object[key]; ok && value != nil {
			text := strings.TrimSpace(fmt.Sprint(value))
			if text != "" && text != "<nil>" {
				return text
			}
		}
	}
	return ""
}
