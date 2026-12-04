package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"sicoes-telegram-bot/internal/database"
	"sicoes-telegram-bot/internal/notifier"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

type matchingNoticeSource struct{}

func (matchingNoticeSource) Opportunities(context.Context) ([]map[string]any, error) {
	return []map[string]any{{"id": "42", "title": "architect"}}, nil
}

func TestMatchingNoticeIsSentWithoutNotification(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.EnsureUser(ctx, 123); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveKeywords(ctx, 123, []string{"architect"}); err != nil {
		t.Fatal(err)
	}

	var payload struct {
		ChatID              int64  `json:"chat_id"`
		Text                string `json:"text"`
		DisableNotification bool   `json:"disable_notification"`
	}
	client := NewClient("test-token")
	client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/bottest-token/sendMessage" {
			t.Errorf("request path = %q; want sendMessage", request.URL.Path)
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
		}, nil
	})}
	service := notifier.New(db, matchingNoticeSource{}, client, "https://sicoes.example", 0, 0)
	sent, err := service.SendMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sent != 1 || payload.ChatID != 123 || !strings.Contains(payload.Text, "architect") {
		t.Fatalf("sent=%d, payload=%+v; want matching notice to chat 123", sent, payload)
	}
	if !payload.DisableNotification {
		t.Error("matching notice should disable Telegram notifications")
	}
}

func TestHandleUnknownInputPromptsForStartWithoutBreakingKeywordSetup(t *testing.T) {
	tests := []struct {
		name           string
		text           string
		awaitingWords  bool
		wantReply      string
		wantAwaiting   bool
		wantSavedWords []string
	}{
		{
			name:      "ordinary text outside setup",
			text:      "hola",
			wantReply: "🤔 No entendí tu mensaje.\n\nPara configurar tus alertas de convocatorias, envía /start.",
		},
		{
			name:      "unknown command outside setup",
			text:      "/help",
			wantReply: "🤔 No reconozco ese comando.\n\nPara configurar tus alertas, envía /start o /config.",
		},
		{
			name:      "command that only starts with start",
			text:      "/starting",
			wantReply: "🤔 No reconozco ese comando.\n\nPara configurar tus alertas, envía /start o /config.",
		},
		{
			name:          "unknown command during keyword setup",
			text:          "/help",
			awaitingWords: true,
			wantReply:     "🤔 No reconozco ese comando.\n\nPara configurar tus alertas, envía /start o /config.",
			wantAwaiting:  true,
		},
		{
			name:           "keyword text during setup",
			text:           "obras, ingeniero civil",
			awaitingWords:  true,
			wantReply:      "🎉 ¡Listo! Guardé tus filtros.\n\n🕚 HORARIO DE AVISOS\nTodos los días a las 11:00 p. m. (hora de Bolivia).\n\n📩 A esa hora te enviaré las convocatorias del SICOES que coincidan con tus carreras o palabras clave.\n\n📬 Puedes cambiar tus filtros cuando quieras desde este menú. 💛",
			wantSavedWords: []string{"ingeniero civil", "obras"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, err := database.Open(t.TempDir() + "/test.sqlite")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			var sent struct {
				Text string `json:"text"`
			}
			client := NewClient("test-token")
			client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(request.Body).Decode(&sent); err != nil {
					return nil, err
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
				}, nil
			})}
			bot := NewBot(client, db, nil)
			const chatID = int64(123)
			if test.awaitingWords {
				if err := db.EnsureUser(context.Background(), chatID); err != nil {
					t.Fatal(err)
				}
			}
			bot.awaitingWords[chatID] = test.awaitingWords
			update := Update{Message: &Message{
				Text: test.text,
				Chat: struct {
					ID int64 `json:"id"`
				}{ID: chatID},
			}}

			if err := bot.handle(context.Background(), update); err != nil {
				t.Fatal(err)
			}
			if sent.Text != test.wantReply {
				t.Errorf("reply = %q, want %q", sent.Text, test.wantReply)
			}
			if got := bot.awaitingWords[chatID]; got != test.wantAwaiting {
				t.Errorf("awaitingWords = %t, want %t", got, test.wantAwaiting)
			}
			if test.wantSavedWords != nil {
				got, err := db.Keywords(context.Background(), chatID)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Join(got, ",") != strings.Join(test.wantSavedWords, ",") {
					t.Errorf("saved keywords = %q, want %q", got, test.wantSavedWords)
				}
			}
		})
	}
}

func TestAboutCommandRepliesSilentlyWithDeveloperLink(t *testing.T) {
	var payload struct {
		Text                string `json:"text"`
		DisableNotification bool   `json:"disable_notification"`
	}
	client := NewClient("test-token")
	client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
		}, nil
	})}
	bot := NewBot(client, nil, nil)
	update := Update{Message: &Message{Text: "/about", Chat: struct {
		ID int64 `json:"id"`
	}{ID: 123}}}
	if err := bot.handle(context.Background(), update); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload.Text, "https://adcitos.com") || !strings.Contains(payload.Text, "Saludos y besos") {
		t.Errorf("/about reply = %q; want developer link and greeting", payload.Text)
	}
	if !payload.DisableNotification {
		t.Error("/about reply should disable notifications")
	}
}

func TestReadyMessageAcceptsEitherFilterOrBoth(t *testing.T) {
	tests := []struct {
		name      string
		careers   bool
		keywords  bool
		wantReady bool
	}{
		{name: "career only", careers: true, wantReady: true},
		{name: "keyword only", keywords: true, wantReady: true},
		{name: "both", careers: true, keywords: true, wantReady: true},
		{name: "no filters", wantReady: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, err := database.Open(t.TempDir() + "/test.sqlite")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx := context.Background()
			const chatID = int64(123)
			if err := db.EnsureUser(ctx, chatID); err != nil {
				t.Fatal(err)
			}
			if test.careers {
				if err := db.ToggleCareer(ctx, chatID, database.Career{ID: "career-1", Name: "Engineering"}); err != nil {
					t.Fatal(err)
				}
			}
			if test.keywords {
				if err := db.SaveKeywords(ctx, chatID, []string{"roads"}); err != nil {
					t.Fatal(err)
				}
			}
			message, err := readyMessage(ctx, db, chatID)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(message, "🎉 ¡Listo!"); got != test.wantReady {
				t.Errorf("ready message = %q; ready = %t, want %t", message, got, test.wantReady)
			}
			if test.wantReady && !strings.Contains(message, "11:00 p. m.") {
				t.Errorf("ready message = %q; want daily 11 p. m. schedule", message)
			}
		})
	}
}

func TestFinishingCareerSelectionShowsDailyElevenPMSchedule(t *testing.T) {
	db, err := database.Open(t.TempDir() + "/test.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	const chatID = int64(123)
	if err := db.EnsureUser(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if err := db.ToggleCareer(ctx, chatID, database.Career{ID: "career-1", Name: "Engineering"}); err != nil {
		t.Fatal(err)
	}

	var editText string
	client := NewClient("test-token")
	client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var payload map[string]json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			return nil, err
		}
		if request.URL.Path == "/bottest-token/editMessageText" {
			if err := json.Unmarshal(payload["text"], &editText); err != nil {
				return nil, err
			}
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
		}, nil
	})}
	bot := NewBot(client, db, nil)
	update := Update{CallbackQuery: &CallbackQuery{
		ID:   "callback-1",
		Data: "menu:home",
		Message: &Message{MessageID: 7, Chat: struct {
			ID int64 `json:"id"`
		}{ID: chatID}},
	}}
	if err := bot.handle(ctx, update); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(editText, "Todos los días a las 11:00 p. m. (hora de Bolivia)") || !strings.Contains(editText, "SICOES") {
		t.Errorf("career setup confirmation = %q; want daily SICOES schedule at 11 p. m.", editText)
	}
}

func TestDisableNotificationsKeepsFiltersAndExplainsHowToReturn(t *testing.T) {
	db, err := database.Open(t.TempDir() + "/test.sqlite")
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

	var methods []string
	var editText string
	client := NewClient("test-token")
	client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		methods = append(methods, request.URL.Path)
		var payload map[string]json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			return nil, err
		}
		if request.URL.Path == "/bottest-token/editMessageText" {
			if err := json.Unmarshal(payload["text"], &editText); err != nil {
				return nil, err
			}
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
		}, nil
	})}
	bot := NewBot(client, db, nil)
	update := Update{CallbackQuery: &CallbackQuery{
		ID:   "callback-1",
		Data: "menu:disable",
		Message: &Message{MessageID: 7, Chat: struct {
			ID int64 `json:"id"`
		}{ID: chatID}},
	}}
	if err := bot.handle(ctx, update); err != nil {
		t.Fatal(err)
	}

	if enabled, err := db.NotificationsEnabled(ctx, chatID); err != nil || enabled {
		t.Fatalf("notifications enabled = %t, %v; want false", enabled, err)
	}
	keywords, err := db.Keywords(ctx, chatID)
	if err != nil || len(keywords) != 1 || keywords[0] != "obras" {
		t.Fatalf("saved filters = %v, %v; want [obras]", keywords, err)
	}
	if !strings.Contains(editText, "🔕") || !strings.Contains(editText, "/start") || !strings.Contains(editText, "/config") {
		t.Errorf("disable confirmation = %q; want emoji and both reactivation commands", editText)
	}
	if len(methods) != 2 || !strings.HasSuffix(methods[0], "/editMessageText") || !strings.HasSuffix(methods[1], "/answerCallbackQuery") {
		t.Errorf("Telegram API methods = %v; want confirmation edit and callback answer", methods)
	}
}

func TestStartAndConfigReenableNotifications(t *testing.T) {
	for _, command := range []string{"/start", "/config"} {
		t.Run(command, func(t *testing.T) {
			db, err := database.Open(t.TempDir() + "/test.sqlite")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			ctx := context.Background()
			const chatID = int64(123)
			if err := db.EnsureUser(ctx, chatID); err != nil {
				t.Fatal(err)
			}
			if err := db.SetNotificationsEnabled(ctx, chatID, false); err != nil {
				t.Fatal(err)
			}

			var reply string
			client := NewClient("test-token")
			client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				var payload struct {
					Text string `json:"text"`
				}
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
					return nil, err
				}
				reply = payload.Text
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
				}, nil
			})}
			bot := NewBot(client, db, nil)
			update := Update{Message: &Message{Text: command, Chat: struct {
				ID int64 `json:"id"`
			}{ID: chatID}}}
			if err := bot.handle(ctx, update); err != nil {
				t.Fatal(err)
			}

			if enabled, err := db.NotificationsEnabled(ctx, chatID); err != nil || !enabled {
				t.Fatalf("notifications enabled = %t, %v; want true", enabled, err)
			}
			if !strings.Contains(reply, "🔔 ¡Avisos activados nuevamente!") {
				t.Errorf("reactivation reply = %q; want confirmation", reply)
			}
		})
	}
}

func TestStopCommandClearsFiltersPausesAlertsAndRepliesWarmly(t *testing.T) {
	db, err := database.Open(t.TempDir() + "/test.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	const chatID = int64(123)
	if err := db.EnsureUser(ctx, chatID); err != nil {
		t.Fatal(err)
	}
	if err := db.ToggleCareer(ctx, chatID, database.Career{ID: "career-1", Name: "Engineering"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveKeywords(ctx, chatID, []string{"roads"}); err != nil {
		t.Fatal(err)
	}

	var reply string
	client := NewClient("test-token")
	client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			return nil, err
		}
		reply = payload.Text
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
		}, nil
	})}
	bot := NewBot(client, db, nil)
	bot.awaitingWords[chatID] = true
	update := Update{Message: &Message{Text: "/stop", Chat: struct {
		ID int64 `json:"id"`
	}{ID: chatID}}}
	if err := bot.handle(ctx, update); err != nil {
		t.Fatal(err)
	}

	if got := bot.awaitingWords[chatID]; got {
		t.Error("awaitingWords remains true after /stop")
	}
	if !strings.Contains(reply, "🧹") || !strings.Contains(reply, "💛") || !strings.Contains(reply, "/start") || !strings.Contains(reply, "/config") {
		t.Errorf("/stop reply = %q; want friendly emoji confirmation and restart commands", reply)
	}
	careers, err := db.SelectedCareers(ctx, chatID)
	if err != nil || len(careers) != 0 {
		t.Errorf("selected careers after /stop = %v, %v; want none", careers, err)
	}
	keywords, err := db.Keywords(ctx, chatID)
	if err != nil || len(keywords) != 0 {
		t.Errorf("keywords after /stop = %v, %v; want none", keywords, err)
	}
	if enabled, err := db.NotificationsEnabled(ctx, chatID); err != nil || enabled {
		t.Errorf("notifications enabled after /stop = %t, %v; want false", enabled, err)
	}
}

func TestKeywordSetupRejectsShortEntriesWithoutReplacingSavedFilters(t *testing.T) {
	db, err := database.Open(t.TempDir() + "/test.sqlite")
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

	var reply string
	client := NewClient("test-token")
	client.client = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			return nil, err
		}
		reply = payload.Text
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`)),
		}, nil
	})}
	bot := NewBot(client, db, nil)
	bot.awaitingWords[chatID] = true
	update := Update{Message: &Message{Text: "sol, ingeniero civil", Chat: struct {
		ID int64 `json:"id"`
	}{ID: chatID}}}
	if err := bot.handle(ctx, update); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(reply, "al menos 4 letras") {
		t.Errorf("short-keyword reply = %q; want minimum-length guidance", reply)
	}
	if !bot.awaitingWords[chatID] {
		t.Error("keyword setup ended after rejecting a short entry")
	}
	keywords, err := db.Keywords(ctx, chatID)
	if err != nil || len(keywords) != 1 || keywords[0] != "obras" {
		t.Errorf("saved keywords after rejection = %v, %v; want original [obras]", keywords, err)
	}
}
