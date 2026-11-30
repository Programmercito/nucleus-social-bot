package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"sicoes-telegram-bot/internal/database"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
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
			wantReply: "🤔 No reconozco ese comando.\n\nPara configurar tus alertas, envía /start.",
		},
		{
			name:      "command that only starts with start",
			text:      "/starting",
			wantReply: "🤔 No reconozco ese comando.\n\nPara configurar tus alertas, envía /start.",
		},
		{
			name:          "unknown command during keyword setup",
			text:          "/help",
			awaitingWords: true,
			wantReply:     "🤔 No reconozco ese comando.\n\nPara configurar tus alertas, envía /start.",
			wantAwaiting:  true,
		},
		{
			name:           "keyword text during setup",
			text:           "obras, ingeniero civil",
			awaitingWords:  true,
			wantReply:      "✅ ¡Palabras guardadas! Te avisaré cuando encuentre convocatorias relacionadas.",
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
