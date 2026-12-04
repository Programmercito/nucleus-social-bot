package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Settings struct {
	TelegramToken         string
	SicoesBaseURL         string
	ShareURLBase          string
	CareersPath           string
	OpportunitiesPath     string
	DatabasePath          string
	HTTPTimeoutSec        int
	TelegramGlobalDelayMs int
	TelegramChatDelayMs   int
}

func Load() (Settings, error) {
	// A missing .env is fine when values are provided by the process environment.
	_ = godotenv.Load()

	settings := Settings{
		TelegramToken:         strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		SicoesBaseURL:         strings.TrimRight(strings.TrimSpace(os.Getenv("SICOES_API_BASE_URL")), "/"),
		CareersPath:           envOr("SICOES_CAREERS_ENDPOINT", "/api/careers"),
		OpportunitiesPath:     envOr("SICOES_OPPORTUNITIES_ENDPOINT", "/api/sicoes"),
		DatabasePath:          envOr("DATABASE_PATH", "data/sicoes_bot.sqlite3"),
		HTTPTimeoutSec:        30,
		TelegramGlobalDelayMs: 100,
		TelegramChatDelayMs:   1100,
	}
	settings.ShareURLBase = envOr("SICOES_SHARE_URL_BASE", "https://adcitos.com/api/ads")
	globalDelay, err := positiveEnvInt("TELEGRAM_GLOBAL_DELAY_MS", settings.TelegramGlobalDelayMs)
	if err != nil {
		return Settings{}, err
	}
	settings.TelegramGlobalDelayMs = globalDelay
	chatDelay, err := positiveEnvInt("TELEGRAM_CHAT_DELAY_MS", settings.TelegramChatDelayMs)
	if err != nil {
		return Settings{}, err
	}
	settings.TelegramChatDelayMs = chatDelay
	if value := strings.TrimSpace(os.Getenv("HTTP_TIMEOUT_SECONDS")); value != "" {
		timeout, err := strconv.Atoi(value)
		if err != nil || timeout < 1 {
			return Settings{}, fmt.Errorf("HTTP_TIMEOUT_SECONDS must be a positive integer")
		}
		settings.HTTPTimeoutSec = timeout
	}
	if settings.TelegramToken == "" {
		return Settings{}, fmt.Errorf("TELEGRAM_BOT_TOKEN is required in .env")
	}
	if settings.SicoesBaseURL == "" {
		return Settings{}, fmt.Errorf("SICOES_API_BASE_URL is required in .env")
	}
	return settings, nil
}

func positiveEnvInt(key string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return parsed, nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
