package telegram

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"sicoes-telegram-bot/internal/database"
	"sicoes-telegram-bot/internal/notifier"
)

const careersPerPage = 8
const telegramPollingRetryDelay = 5 * time.Second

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
	log.Print("Telegram long polling loop started")
	for {
		updates, err := bot.client.Updates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("Telegram getUpdates failed at offset %d: %v; retrying in %s", offset, err, telegramPollingRetryDelay)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(telegramPollingRetryDelay):
			}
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
	command := text
	if fields := strings.Fields(text); len(fields) > 0 {
		command = strings.SplitN(fields[0], "@", 2)[0]
	}
	if command == "/stop" {
		bot.awaitingWords[chatID] = false
		if err := bot.db.EnsureUser(ctx, chatID); err != nil {
			return err
		}
		if err := bot.db.StopUser(ctx, chatID); err != nil {
			return err
		}
		return bot.client.SendSilentMessage(ctx, chatID,
			"🧹 ¡Hecho! Borré tus filtros y dejé tus avisos en pausa. Gracias por haberme dejado ayudarte 💛\n\nCuando quieras empezar de nuevo, aquí estaré: envía /start o /config y armamos nuevos filtros juntos. 🌱", nil)
	}
	if command == "/start" || command == "/config" {
		bot.awaitingWords[chatID] = false
		if err := bot.db.EnsureUser(ctx, chatID); err != nil {
			return err
		}
		enabled, err := bot.db.NotificationsEnabled(ctx, chatID)
		if err != nil {
			return err
		}
		if !enabled {
			if err := bot.db.SetNotificationsEnabled(ctx, chatID, true); err != nil {
				return err
			}
			return bot.client.SendSilentMessage(ctx, chatID,
				"🔔 ¡Avisos activados nuevamente! Ya puedes configurar o revisar tus filtros desde el menú.\n\n¿Qué te gustaría hacer? 👇", mainMenu())
		}
		if command == "/config" {
			return bot.client.SendSilentMessage(ctx, chatID, "🎯 Configura tus alertas o revisa tus filtros desde este menú. 👇", mainMenu())
		}
		return bot.client.SendSilentMessage(ctx, chatID,
			"👋✨ ¡Hola! Soy tu bot de convocatorias del SICOES.\n\n"+
				"🔎 Te ayudaré a encontrar oportunidades publicadas en ADCitos.com y te avisaré cuando haya convocatorias que coincidan con tus intereses.\n\n"+
				"🎓 Elige hasta 2 carreras, agrega hasta 4 palabras o frases, o combina ambos filtros.\n\n"+
				"🌙 Cuando termines de configurarlos, te contaré cómo recibirás tus avisos.\n\n"+
				"👇 ¡Empecemos!", mainMenu())
	}
	if command == "/cancel" {
		bot.awaitingWords[chatID] = false
		return bot.client.SendSilentMessage(ctx, chatID, "👌 Listo, cancelé la configuración. Puedes continuar desde el menú.", mainMenu())
	}
	if command == "/about" {
		return bot.client.SendSilentMessage(ctx, chatID,
			"💛 Desarrollado con cariño por ADCitos.com\n🌐 https://adcitos.com\n\n¡Saludos y besos! 😘", nil)
	}
	if strings.HasPrefix(command, "/") {
		return bot.client.SendSilentMessage(ctx, chatID,
			"🤔 No reconozco ese comando.\n\nPara configurar tus alertas, envía /start o /config.", nil)
	}
	if !bot.awaitingWords[chatID] {
		return bot.client.SendSilentMessage(ctx, chatID,
			"🤔 No entendí tu mensaje.\n\nPara configurar tus alertas de convocatorias, envía /start.", nil)
	}
	words := parseWords(text)
	if len(words) == 0 {
		return bot.client.SendSilentMessage(ctx, chatID, "✍️ Escribe una o más palabras o frases separadas por comas.\n\nPor ejemplo: obras, ingeniero civil", nil)
	}
	if len(words) > 4 {
		return bot.client.SendSilentMessage(ctx, chatID, "⚠️ Puedes guardar hasta 4 palabras o frases. Inténtalo de nuevo con menos términos.", nil)
	}
	for _, word := range words {
		if !database.KeywordHasMinimumLength(word) {
			return bot.client.SendSilentMessage(ctx, chatID,
				"⚠️ Cada palabra o frase debe tener al menos 4 letras (sin contar espacios). No se aceptan vocales ni sílabas sueltas.\n\nPor ejemplo: obras, ingeniero civil", nil)
		}
	}
	if err := bot.db.SaveKeywords(ctx, chatID, words); err != nil {
		return err
	}
	bot.awaitingWords[chatID] = false
	text, err := readyMessage(ctx, bot.db, chatID)
	if err != nil {
		return err
	}
	return bot.client.SendSilentMessage(ctx, chatID, text, mainMenu())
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
		} else {
			answer = "✅ Selección actualizada"
		}
		renderErr = bot.showCareers(ctx, callback.Message, page)
	case data == "menu:keywords":
		bot.awaitingWords[chatID] = true
		renderErr = bot.client.EditMessage(ctx, chatID, callback.Message.MessageID,
			"🔎 Configura tus palabras clave\n\nEscribe hasta 4 palabras o frases separadas por comas. Cada entrada debe tener al menos 4 letras (sin contar espacios). Esto reemplazará tu lista actual.\n\nEjemplo: obras, ingeniero civil\n\nEnvía /cancel si quieres volver al menú.", nil)
	case data == "menu:show":
		bot.awaitingWords[chatID] = false
		renderErr = bot.showFilters(ctx, callback.Message)
	case data == "menu:disable":
		bot.awaitingWords[chatID] = false
		if err := bot.db.SetNotificationsEnabled(ctx, chatID, false); err != nil {
			renderErr = err
			break
		}
		answer = "🔕 Avisos desactivados"
		renderErr = bot.client.EditMessage(ctx, chatID, callback.Message.MessageID,
			"🔕 Desactivé tus avisos y el filtrado de convocatorias.\n\nTus filtros quedaron guardados. Puedes volver cuando quieras con /start o /config. 👋", nil)
	case data == "menu:home":
		bot.awaitingWords[chatID] = false
		var text string
		text, renderErr = readyMessage(ctx, bot.db, chatID)
		if renderErr == nil {
			renderErr = bot.client.EditMessage(ctx, chatID, callback.Message.MessageID, text, mainMenu())
		}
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

func readyMessage(ctx context.Context, db *database.Database, chatID int64) (string, error) {
	careers, careerErr := db.SelectedCareers(ctx, chatID)
	if careerErr != nil {
		return "", careerErr
	}
	keywords, keywordErr := db.Keywords(ctx, chatID)
	if keywordErr != nil {
		return "", keywordErr
	}
	if len(careers) == 0 && len(keywords) == 0 {
		return "🌱 Todavía no tienes filtros elegidos. Selecciona al menos una carrera o agrega palabras clave para empezar.", nil
	}
	return "🎉 ¡Listo! Guardé tus filtros.\n\n🕚 HORARIO DE AVISOS\nTodos los días a las 11:00 p. m. (hora de Bolivia).\n\n📩 A esa hora te enviaré las convocatorias del SICOES que coincidan con tus carreras o palabras clave.\n\n📬 Puedes cambiar tus filtros cuando quieras desde este menú. 💛", nil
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
	rows = append(rows, navigation, []Button{{Text: "✅ Listo", CallbackData: "menu:home"}})
	text := fmt.Sprintf("🎓 Elige tus carreras\n\nToca una carrera para agregarla o quitarla. Puedes elegir hasta %d (%d/%d):", database.MaxSelectedCareers, len(selected), database.MaxSelectedCareers)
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
		names = []string{"Aún no elegiste carreras"}
	}
	if len(keywords) == 0 {
		keywords = []string{"Aún no agregaste palabras clave"}
	}
	text := "🎯 Tus filtros actuales\n\n🎓 Carreras:\n• " + strings.Join(names, "\n• ") + "\n\n🔎 Palabras clave:\n• " + strings.Join(keywords, "\n• ") + "\n\nPuedes actualizarlos cuando quieras desde este menú."
	return bot.client.EditMessage(ctx, message.Chat.ID, message.MessageID, text, mainMenu())
}

func mainMenu() Keyboard {
	return Keyboard{InlineKeyboard: [][]Button{
		{{Text: "🎓 Elegir carreras", CallbackData: "menu:careers"}},
		{{Text: "🔎 Configurar palabras", CallbackData: "menu:keywords"}},
		{{Text: "📋 Ver mis filtros", CallbackData: "menu:show"}},
		{{Text: "🔕 Desactivar mis avisos", CallbackData: "menu:disable"}},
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
