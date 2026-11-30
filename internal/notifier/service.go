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
	db            *database.Database
	source        OpportunitiesSource
	sender        Sender
	noticeBaseURL string
}

func New(db *database.Database, source OpportunitiesSource, sender Sender, noticeBaseURL string) *Service {
	return &Service{db: db, source: source, sender: sender, noticeBaseURL: noticeBaseURL}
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
	for _, notice := range notices {
		payload, err := json.Marshal(notice)
		if err != nil {
			return 0, fmt.Errorf("encode SICOES notice: %w", err)
		}
		newCandidates = append(newCandidates, database.Opportunity{ID: NoticeID(notice), Payload: string(payload)})
	}
	baselineCreated, err := service.db.ObserveOpportunities(ctx, newCandidates)
	if err != nil {
		return 0, err
	}
	if baselineCreated {
		log.Printf("initialized SICOES baseline with %d active notices; no initial notifications sent", len(newCandidates))
		return 0, nil
	}
	pending, err := service.db.PendingOpportunities(ctx)
	if err != nil {
		return 0, err
	}
	if len(pending) == 0 {
		log.Printf("SICOES scan: %d active notices, 0 new notices", len(notices))
		return 0, nil
	}

	chatIDs, err := service.db.UserIDs(ctx)
	if err != nil {
		return 0, err
	}
	type userFilters struct {
		chatID int64
		terms  []string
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
		terms := make([]string, 0, len(careers)+len(keywords))
		for _, career := range careers {
			if term := Normalize(career.Name); term != "" {
				terms = append(terms, term)
			}
		}
		for _, keyword := range keywords {
			if term := Normalize(keyword); term != "" {
				terms = append(terms, term)
			}
		}
		if len(terms) > 0 {
			users = append(users, userFilters{chatID: chatID, terms: terms})
		}
	}

	sentCount := 0
	for _, item := range pending {
		var notice map[string]any
		if err := json.Unmarshal([]byte(item.Payload), &notice); err != nil {
			return sentCount, fmt.Errorf("decode pending SICOES notice %s: %w", item.ID, err)
		}
		content := Normalize(item.Payload)
		deliveryFailed := false
		for _, user := range users {
			if !matchesNormalizedContent(content, user.terms) {
				continue
			}
			alreadySent, err := service.db.HasSent(ctx, user.chatID, item.ID)
			if err != nil {
				return sentCount, err
			}
			if alreadySent {
				continue
			}
			if err := service.sender.SendMessage(ctx, user.chatID, FormatNotice(notice, service.noticeBaseURL), nil); err != nil {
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
		}
	}
	log.Printf("SICOES scan: %d active notices, %d new/pending notices, %d delivered", len(notices), len(pending), sentCount)
	return sentCount, nil
}

// InitializeOpportunityBaseline records the current active set once, at bot
// startup. Future scans can then distinguish new notices from existing ones.
func (service *Service) InitializeOpportunityBaseline(ctx context.Context) error {
	initialized, err := service.db.OpportunityBaselineInitialized(ctx)
	if err != nil || initialized {
		return err
	}
	notices, err := service.source.Opportunities(ctx)
	if err != nil {
		return err
	}
	items := make([]database.Opportunity, 0, len(notices))
	for _, notice := range notices {
		payload, err := json.Marshal(notice)
		if err != nil {
			return fmt.Errorf("encode SICOES notice: %w", err)
		}
		items = append(items, database.Opportunity{ID: NoticeID(notice), Payload: string(payload)})
	}
	created, err := service.db.ObserveOpportunities(ctx, items)
	if err != nil {
		return err
	}
	if created {
		log.Printf("initialized SICOES baseline with %d active notices", len(items))
	}
	return nil
}

func Matches(notice map[string]any, careers []database.Career, keywords []string) bool {
	encoded, _ := json.Marshal(notice)
	content := Normalize(string(encoded))
	terms := make([]string, 0, len(careers)+len(keywords))
	for _, career := range careers {
		if term := Normalize(career.Name); term != "" {
			terms = append(terms, term)
		}
	}
	for _, keyword := range keywords {
		if term := Normalize(keyword); term != "" {
			terms = append(terms, term)
		}
	}
	return matchesNormalizedContent(content, terms)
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

func FormatNotice(notice map[string]any, baseURL string) string {
	title := firstValue(notice, "title", "titulo", "nombre", "objeto", "descripcion", "description")
	if title == "" {
		title = "Convocatoria SICOES"
	}
	lines := []string{"📢 " + title}
	if value := firstValue(notice, "codigo", "code", "numero", "id"); value != "" {
		lines = append(lines, "Código: "+value)
	}
	if value := firstValue(notice, "entidad", "institution", "institucion", "convocante"); value != "" {
		lines = append(lines, "Entidad: "+value)
	}
	if value := firstValue(notice, "fecha_limite", "fechaLimite", "deadline", "fecha_cierre"); value != "" {
		lines = append(lines, "Fecha límite: "+value)
	}
	if value := firstValue(notice,
		"url", "link", "enlace", "url_convocatoria", "urlConvocatoria",
		"link_convocatoria", "enlace_convocatoria", "enlaceConvocatoria", "url_detalle", "urlDetalle",
		"url_edictos", "urlEdictos", "link_edicto", "enlace_edictos", "urlAviso",
	); value != "" {
		lines = append(lines, "Enlace: "+resolveLink(value, baseURL))
	}
	return strings.Join(lines, "\n")
}

func resolveLink(raw, baseURL string) string {
	link, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || link.IsAbs() || baseURL == "" {
		return raw
	}
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return raw
	}
	return base.ResolveReference(link).String()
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
