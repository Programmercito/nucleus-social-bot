package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	token  string
	client *http.Client
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
}

type Update struct {
	UpdateID      int            `json:"update_id"`
	Message       *Message       `json:"message"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

type Message struct {
	MessageID int    `json:"message_id"`
	Text      string `json:"text"`
	Chat      struct {
		ID int64 `json:"id"`
	} `json:"chat"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	Data    string   `json:"data"`
	Message *Message `json:"message"`
}

type Button struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
	URL          string `json:"url,omitempty"`
}

type Keyboard struct {
	InlineKeyboard [][]Button `json:"inline_keyboard"`
}

func NewClient(token string) *Client {
	return &Client{token: token, client: &http.Client{Timeout: 70 * time.Second}}
}

func (client *Client) endpoint(method string) string {
	return "https://api.telegram.org/bot" + client.token + "/" + method
}

func (client *Client) call(ctx context.Context, method string, payload any, result any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint(method), bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Telegram API HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	var envelope apiResponse
	if err := json.Unmarshal(body, &envelope); err != nil {
		return err
	}
	if !envelope.OK {
		return fmt.Errorf("Telegram API: %s", envelope.Description)
	}
	if result != nil {
		return json.Unmarshal(envelope.Result, result)
	}
	return nil
}

func (client *Client) Updates(ctx context.Context, offset int) ([]Update, error) {
	query := url.Values{}
	query.Set("offset", strconv.Itoa(offset))
	query.Set("timeout", "55")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.endpoint("getUpdates")+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	response, err := client.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Telegram getUpdates HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	var envelope apiResponse
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	if !envelope.OK {
		return nil, fmt.Errorf("Telegram getUpdates: %s", envelope.Description)
	}
	var updates []Update
	if err := json.Unmarshal(envelope.Result, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func (client *Client) SendMessage(ctx context.Context, chatID int64, text string, keyboard any) error {
	return client.sendMessage(ctx, chatID, text, keyboard, false)
}

func (client *Client) SendSilentMessage(ctx context.Context, chatID int64, text string, keyboard any) error {
	return client.sendMessage(ctx, chatID, text, keyboard, true)
}

func (client *Client) sendMessage(ctx context.Context, chatID int64, text string, keyboard any, silent bool) error {
	payload := map[string]any{"chat_id": chatID, "text": text}
	if silent {
		payload["disable_notification"] = true
	}
	if keyboard != nil {
		payload["reply_markup"] = keyboard
	}
	return client.call(ctx, "sendMessage", payload, nil)
}

func (client *Client) AnswerCallback(ctx context.Context, callbackID, text string, alert bool) error {
	payload := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		payload["text"] = text
	}
	if alert {
		payload["show_alert"] = true
	}
	return client.call(ctx, "answerCallbackQuery", payload, nil)
}

func (client *Client) EditMessage(ctx context.Context, chatID int64, messageID int, text string, keyboard any) error {
	payload := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text}
	if keyboard != nil {
		payload["reply_markup"] = keyboard
	}
	return client.call(ctx, "editMessageText", payload, nil)
}
