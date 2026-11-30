package sicoes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"sicoes-telegram-bot/internal/database"
)

type API struct {
	baseURL string
	careers string
	notices string
	client  *http.Client
}

func New(baseURL, careersPath, noticesPath string, timeout time.Duration) *API {
	return &API{
		baseURL: strings.TrimRight(baseURL, "/"),
		careers: careersPath,
		notices: noticesPath,
		client:  &http.Client{Timeout: timeout},
	}
}

func (api *API) get(ctx context.Context, endpoint string) (any, error) {
	base, err := url.Parse(api.baseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid SICOES base URL: %w", err)
	}
	path, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid SICOES endpoint: %w", err)
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(path.Path, "/")
	base.RawQuery = path.RawQuery
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := api.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("SICOES API returned HTTP %d", response.StatusCode)
	}
	var payload any
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode SICOES response: %w", err)
	}
	return payload, nil
}

func (api *API) Careers(ctx context.Context) ([]database.Career, error) {
	payload, err := api.get(ctx, api.careers)
	if err != nil {
		return nil, err
	}
	items, err := unwrapList(payload, "data", "items", "careers", "results")
	if err != nil {
		return nil, err
	}
	careers := make([]database.Career, 0, len(items))
	for i, item := range items {
		var career database.Career
		switch value := item.(type) {
		case string:
			career = database.Career{ID: strings.TrimSpace(value), Name: strings.TrimSpace(value)}
		case map[string]any:
			career.Name = firstString(value, "name", "nombre", "career", "carrera", "title")
			career.ID = firstString(value, "id", "career_id", "codigo", "code")
			if career.ID == "" {
				career.ID = career.Name
			}
			if career.ID == "" {
				career.ID = fmt.Sprint(i)
			}
		default:
			continue
		}
		if career.Name != "" {
			careers = append(careers, career)
		}
	}
	if len(careers) == 0 {
		return nil, fmt.Errorf("careers API returned no usable career names")
	}
	return careers, nil
}

func (api *API) Opportunities(ctx context.Context) ([]map[string]any, error) {
	payload, err := api.get(ctx, api.notices)
	if err != nil {
		return nil, err
	}
	items, err := unwrapList(payload, "data", "items", "sicoes", "opportunities", "convocatorias", "ads", "results")
	if err != nil {
		return nil, err
	}
	notices := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if notice, ok := item.(map[string]any); ok {
			notices = append(notices, notice)
		}
	}
	return notices, nil
}

func unwrapList(value any, keys ...string) ([]any, error) {
	if items, ok := value.([]any); ok {
		return items, nil
	}
	if object, ok := value.(map[string]any); ok {
		for _, key := range keys {
			if items, ok := object[key].([]any); ok {
				return items, nil
			}
		}
	}
	return nil, fmt.Errorf("API response must be a list or contain a list in a known data field")
}

func firstString(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := object[key]; ok && value != nil {
			text := strings.TrimSpace(fmt.Sprint(value))
			if text != "" {
				return text
			}
		}
	}
	return ""
}
