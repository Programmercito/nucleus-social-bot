package telegram

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"

	"sicoes-telegram-bot/internal/database"
	"sicoes-telegram-bot/internal/notifier"
)

const careersPerPage = 8

type Bot struct {
	client        *Client
	db            *database.Database
	service       *notifier.Service
	awaitingWords map[int64]bool
}

func NewBot(client *Client, db *database.Database, service *notifier.Service) *Bot {
	return &Bot{client: client, db: db, service: service, awaitingWords: make(map[int64]bool)}
}

func (bot *Bot) Run(ctx context.Context) error {
	offset := 0
	for {
		updates, err := bot.client.Updates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("Telegram polling error: %v", err)
			continue
		}
		for _, update := range updates {
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
			if err := bot.handle(ctx, update); err != nil {
				log.Printf("handle Telegram update %d: %v", update.UpdateID, err)
			}
		}
	}
}

func (bot *Bot) handle(ctx context.Context, update Update) error {
	if update.CallbackQuery != nil {
		return bot.handleCallback(ctx, update.CallbackQuery)
	}
	if update.Message == nil || update.Message.Text == "" {
		return nil
	}
	chatID, text := update.Message.Chat.ID, strings.TrimSpace(update.Message.Text)
	if strings.HasPrefix(text, "/start") {
		bot.awaitingWords[chatID] = false
		if err := bot.db.EnsureUser(ctx, chatID); err != nil {
			return err
		}
		return bot.client.SendMessage(ctx, chatID,
			"Hola. Configura filtros por carreras, por palabras o ambos. Puedes guardar hasta 4 de cada tipo.", mainMenu())
	}
	if text == "/cancel" {
		bot.awaitingWords[chatID] = false
		return bot.client.SendMessage(ctx, chatID, "Configuración cancelada.", mainMenu())
	}
	if !bot.awaitingWords[chatID] {
		return nil
	}
	words := parseWords(text)
	if len(words) == 0 {
		return bot.client.SendMessage(ctx, chatID, "Escribe una o más palabras separadas por comas.", nil)
	}
	if len(words) > 4 {
		return bot.client.SendMessage(ctx, chatID, "Puedes guardar como máximo 4 palabras o frases. Inténtalo otra vez.", nil)
	}
	if err := bot.db.SaveKeywords(ctx, chatID, words); err != nil {
		return err
	}
	bot.awaitingWords[chatID] = false
	return bot.client.SendMessage(ctx, chatID, "Palabras guardadas.", mainMenu())
}

func (bot *Bot) handleCallback(ctx context.Context, callback *CallbackQuery) error {
	if callback.Message == nil {
		return bot.client.AnswerCallback(ctx, callback.ID, "", false)
	}
	chatID, data := callback.Message.Chat.ID, callback.Data
	answer, alert := "", false
	var renderErr error
	switch {
	case data == "menu:careers":
		bot.awaitingWords[chatID] = false
		renderErr = bot.showCareers(ctx, callback.Message, 0)
	case strings.HasPrefix(data, "career:page:"):
		page, _ := strconv.Atoi(strings.TrimPrefix(data, "career:page:"))
		renderErr = bot.showCareers(ctx, callback.Message, page)
	case strings.HasPrefix(data, "career:toggle:"):
		parts := strings.Split(data, ":")
		if len(parts) != 4 {
			answer, alert = "Selección inválida", true
			break
		}
		index, err1 := strconv.Atoi(parts[2])
		page, err2 := strconv.Atoi(parts[3])
		careers, err := bot.db.Careers(ctx)
		if err != nil {
			renderErr = err
			break
		}
		if err1 != nil || err2 != nil || index < 0 || index >= len(careers) {
			answer, alert = "Selección inválida", true
			break
		}
		if err := bot.db.ToggleCareer(ctx, chatID, careers[index]); err != nil {
			answer, alert = err.Error(), true
		}
		renderErr = bot.showCareers(ctx, callback.Message, page)
	case data == "menu:keywords":
		bot.awaitingWords[chatID] = true
		renderErr = bot.client.EditMessage(ctx, chatID, callback.Message.MessageID,
			"Escribe hasta 4 palabras o frases separadas por comas. Esto reemplaza tus palabras anteriores. Usa /cancel para cancelar.", nil)
	case data == "menu:show":
		bot.awaitingWords[chatID] = false
		renderErr = bot.showFilters(ctx, callback.Message)
	case data == "menu:home":
		bot.awaitingWords[chatID] = false
		renderErr = bot.client.EditMessage(ctx, chatID, callback.Message.MessageID, "¿Qué filtros quieres configurar?", mainMenu())
	case data == "career:noop":
	default:
		answer = "Opción desconocida"
	}
	answerErr := bot.client.AnswerCallback(ctx, callback.ID, answer, alert)
	if renderErr != nil {
		return renderErr
	}
	return answerErr
}

func (bot *Bot) showCareers(ctx context.Context, message *Message, page int) error {
	careers, err := bot.db.Careers(ctx)
	if err != nil {
		return err
	}
	selected, err := bot.db.SelectedCareers(ctx, message.Chat.ID)
	if err != nil {
		return err
	}
	selectedIDs := make(map[string]bool, len(selected))
	for _, career := range selected {
		selectedIDs[career.ID] = true
	}
	pageCount := (len(careers) + careersPerPage - 1) / careersPerPage
	if pageCount == 0 {
		pageCount = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= pageCount {
		page = pageCount - 1
	}
	rows := make([][]Button, 0, careersPerPage+2)
	start, end := page*careersPerPage, (page+1)*careersPerPage
	if end > len(careers) {
		end = len(careers)
	}
	for index := start; index < end; index++ {
		name := careers[index].Name
		if len([]rune(name)) > 48 {
			name = string([]rune(name)[:48])
		}
		if selectedIDs[careers[index].ID] {
			name = "✅ " + name
		}
		rows = append(rows, []Button{{Text: name, CallbackData: fmt.Sprintf("career:toggle:%d:%d", index, page)}})
	}
	navigation := make([]Button, 0, 3)
	if page > 0 {
		navigation = append(navigation, Button{Text: "⬅️", CallbackData: fmt.Sprintf("career:page:%d", page-1)})
	}
	navigation = append(navigation, Button{Text: fmt.Sprintf("%d/%d", page+1, pageCount), CallbackData: "career:noop"})
	if page+1 < pageCount {
		navigation = append(navigation, Button{Text: "➡️", CallbackData: fmt.Sprintf("career:page:%d", page+1)})
	}
	rows = append(rows, navigation, []Button{{Text: "Listo", CallbackData: "menu:home"}})
	text := fmt.Sprintf("Elige hasta 4 carreras (%d/4). Toca para agregar o quitar:", len(selected))
	return bot.client.EditMessage(ctx, message.Chat.ID, message.MessageID, text, Keyboard{InlineKeyboard: rows})
}

func (bot *Bot) showFilters(ctx context.Context, message *Message) error {
	careers, err := bot.db.SelectedCareers(ctx, message.Chat.ID)
	if err != nil {
		return err
	}
	keywords, err := bot.db.Keywords(ctx, message.Chat.ID)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(careers))
	for _, career := range careers {
		names = append(names, career.Name)
	}
	if len(names) == 0 {
		names = []string{"ninguna"}
	}
	if len(keywords) == 0 {
		keywords = []string{"ninguna"}
	}
	text := "Tus filtros actuales:\nCarreras: " + strings.Join(names, ", ") + "\nPalabras: " + strings.Join(keywords, ", ")
	return bot.client.EditMessage(ctx, message.Chat.ID, message.MessageID, text, mainMenu())
}

func mainMenu() Keyboard {
	return Keyboard{InlineKeyboard: [][]Button{
		{{Text: "Elegir carreras", CallbackData: "menu:careers"}},
		{{Text: "Configurar palabras", CallbackData: "menu:keywords"}},
		{{Text: "Ver mis filtros", CallbackData: "menu:show"}},
	}}
}

func parseWords(text string) []string {
	seen := make(map[string]bool)
	var words []string
	for _, raw := range strings.Split(text, ",") {
		word := strings.TrimSpace(raw)
		key := strings.ToLower(word)
		if word != "" && !seen[key] {
			seen[key] = true
			words = append(words, word)
		}
	}
	return words
}
