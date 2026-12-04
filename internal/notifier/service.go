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
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"sicoes-telegram-bot/internal/database"
)

type OpportunitiesSource interface {
	Opportunities(context.Context) ([]map[string]any, error)
}

type Sender interface {
	SendSilentMessage(context.Context, int64, string, any) error
}

type Service struct {
	db           *database.Database
	source       OpportunitiesSource
	sender       Sender
	shareURLBase string
	pacer        *messagePacer
}

func New(db *database.Database, source OpportunitiesSource, sender Sender, shareURLBase string, globalDelay, chatDelay time.Duration) *Service {
	return &Service{
		db: db, source: source, sender: sender, shareURLBase: shareURLBase,
		pacer: &messagePacer{globalDelay: globalDelay, chatDelay: chatDelay, nextChat: make(map[int64]time.Time)},
	}
}

type messagePacer struct {
	mu          sync.Mutex
	globalDelay time.Duration
	chatDelay   time.Duration
	nextGlobal  time.Time
	nextChat    map[int64]time.Time
}

func (pacer *messagePacer) Wait(ctx context.Context, chatID int64) error {
	for {
		pacer.mu.Lock()
		next := pacer.nextGlobal
		if chatTime := pacer.nextChat[chatID]; chatTime.After(next) {
			next = chatTime
		}
		now := time.Now()
		if !next.After(now) {
			pacer.nextGlobal = now.Add(pacer.globalDelay)
			pacer.nextChat[chatID] = now.Add(pacer.chatDelay)
			pacer.mu.Unlock()
			return nil
		}
		wait := time.Until(next)
		pacer.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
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
	requeued, err := service.db.RequeueLegacyVisible(ctx, activeIDs)
	if err != nil {
		return 0, err
	}
	if requeued > 0 {
		log.Printf("requeued %d currently visible notices from the previous processor version", requeued)
	}
	if err := service.db.ObserveOpportunities(ctx, newCandidates); err != nil {
		return 0, err
	}
	pending, err := service.db.PendingOpportunities(ctx)
	if err != nil {
		return 0, err
	}
	type pendingNotice struct {
		id      string
		notice  map[string]any
		content string
	}
	queued := make([]pendingNotice, 0, len(pending))
	for _, item := range pending {
		var notice map[string]any
		if err := json.Unmarshal([]byte(item.Payload), &notice); err != nil {
			return 0, fmt.Errorf("decode pending SICOES notice %s: %w", item.ID, err)
		}
		queued = append(queued, pendingNotice{id: item.ID, notice: notice, content: Normalize(noticeSearchContent(notice))})
	}

	sentCount := 0
	failedNotices := make(map[string]bool)
	const userBatchSize = 20
	var after *int64
	for {
		chatIDs, err := service.db.UserIDsBatch(ctx, after, userBatchSize)
		if err != nil {
			return sentCount, err
		}
		if len(chatIDs) == 0 {
			break
		}
		for _, chatID := range chatIDs {
			cursor := chatID
			after = &cursor
			careers, err := service.db.SelectedCareers(ctx, chatID)
			if err != nil {
				return sentCount, err
			}
			keywords, err := service.db.Keywords(ctx, chatID)
			if err != nil {
				return sentCount, err
			}
			careerIDs := make(map[string]struct{}, len(careers))
			for _, career := range careers {
				careerIDs[career.ID] = struct{}{}
			}
			terms := make([]string, 0, len(keywords))
			for _, keyword := range keywords {
				if !database.KeywordHasMinimumLength(keyword) {
					continue
				}
				if term := Normalize(keyword); term != "" {
					terms = append(terms, term)
				}
			}

			// Evaluate all new notices for one user's filters before loading the next user.
			for _, item := range queued {
				if !hasCareerMatch(item.notice, careerIDs) && !matchesNormalizedContent(item.content, terms) {
					continue
				}
				alreadySent, err := service.db.HasSent(ctx, chatID, item.id)
				if err != nil {
					return sentCount, err
				}
				if alreadySent {
					continue
				}
				if err := service.pacer.Wait(ctx, chatID); err != nil {
					return sentCount, err
				}
				if err := service.sender.SendSilentMessage(ctx, chatID, FormatNotice(item.notice), NoticeButtons(item.notice, service.shareURLBase)); err != nil {
					log.Printf("send SICOES notice %s to chat %d: %v", item.id, chatID, err)
					failedNotices[item.id] = true
					if ctx.Err() != nil {
						return sentCount, ctx.Err()
					}
					continue
				}
				if err := service.db.MarkSent(ctx, chatID, item.id); err != nil {
					return sentCount, err
				}
				sentCount++
			}
		}
		if len(chatIDs) < userBatchSize {
			break
		}
	}

	for _, item := range queued {
		if failedNotices[item.id] {
			if err := service.db.MarkOpportunityRetry(ctx, item.id); err != nil {
				return sentCount, err
			}
			continue
		}
		if err := service.db.CompleteOpportunity(ctx, item.id); err != nil {
			return sentCount, err
		}
	}
	removed, err := service.db.CleanupInvisible(ctx, activeIDs)
	if err != nil {
		return sentCount, err
	}
	log.Printf("SICOES scan: %d active notices, %d pending notices, %d delivered, %d invisible records removed", len(notices), len(queued), sentCount, removed)
	return sentCount, nil
}

func Matches(notice map[string]any, careers []database.Career, keywords []string) bool {
	careerIDs := make([]string, 0, len(careers))
	for _, career := range careers {
		careerIDs = append(careerIDs, career.ID)
	}
	terms := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		if !database.KeywordHasMinimumLength(keyword) {
			continue
		}
		if term := Normalize(keyword); term != "" {
			terms = append(terms, term)
		}
	}
	content := Normalize(noticeSearchContent(notice))
	return matchesNoticeFilters(notice, content, careerIDs, terms)
}

func matchesNoticeFilters(notice map[string]any, normalizedContent string, careerIDs, keywordTerms []string) bool {
	wanted := make(map[string]struct{}, len(careerIDs))
	for _, id := range careerIDs {
		wanted[id] = struct{}{}
	}
	return hasCareerMatch(notice, wanted) || matchesNormalizedContent(normalizedContent, keywordTerms)
}

func hasCareerMatch(notice map[string]any, wanted map[string]struct{}) bool {
	if len(wanted) == 0 {
		return false
	}
	for _, id := range noticeCareerIDs(notice) {
		if _, ok := wanted[id]; ok {
			return true
		}
	}
	return false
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
	parts := make([]string, 0, 8)
	for _, key := range []string{
		"title", "titulo", "description", "descripcion", "object", "objeto",
		"entity", "entidad", "institution", "institucion",
	} {
		if value, ok := notice[key].(string); ok && strings.TrimSpace(value) != "" {
			parts = append(parts, value)
		}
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
	decomposed := []rune(norm.NFD.String(strings.ToLower(value)))
	var result strings.Builder
	for index, char := range decomposed {
		if char == 'n' && index+1 < len(decomposed) && decomposed[index+1] == '\u0303' {
			result.WriteRune('ñ')
			continue
		}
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

func FormatNotice(notice map[string]any) string {
	title := firstValue(notice, "title", "titulo", "nombre", "objeto")
	if title == "" {
		title = "Convocatoria SICOES"
	}
	message := "🔔 Nueva convocatoria\n\n📌 " + title
	if description := formatDescription(firstValue(notice, "description", "descripcion")); description != "" {
		message += "\n\n" + description
	}
	return message
}

func formatDescription(description string) string {
	var lines []string
	for _, raw := range strings.Split(description, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "objeto:") || strings.HasPrefix(lower, "cuce:"):
			continue
		case strings.HasPrefix(lower, "entidad:"):
			line = "🏢 " + line
		case strings.HasPrefix(lower, "tipo:"):
			line = "📦 " + line
		case strings.HasPrefix(lower, "modalidad:"):
			line = "📋 " + line
		case strings.HasPrefix(lower, "subasta:"):
			line = "🔨 " + line
		case strings.HasPrefix(lower, "estado:"):
			line = "✅ " + line
		case strings.HasPrefix(lower, "fecha de publicación:"):
			line = "🗓 " + line
		case strings.HasPrefix(lower, "fecha límite de presentación:"):
			line = "⏰ " + line
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func NoticeButtons(notice map[string]any, shareURLBase string) map[string]any {
	rows := make([][]map[string]string, 0, 2)
	if homeURL := noticeSiteURL(shareURLBase); homeURL != "" {
		rows = append(rows, []map[string]string{{"text": "🌐 ADCitos.com", "url": homeURL}})
	}
	shareURL := noticeShareURL(notice, shareURLBase)
	if shareURL != "" {
		rows = append(rows, []map[string]string{{"text": "📣 Ver anuncio", "url": shareURL}})
	}
	if len(rows) == 0 {
		return nil
	}
	return map[string]any{"inline_keyboard": rows}
}

func noticeSiteURL(shareURLBase string) string {
	parsed, err := url.Parse(strings.TrimSpace(shareURLBase))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "https://adcitos.com"
	}
	return parsed.Scheme + "://" + parsed.Host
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
