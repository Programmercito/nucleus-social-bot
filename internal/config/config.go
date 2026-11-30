package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Settings struct {
	TelegramToken     string
	SicoesBaseURL     string
	NoticeBaseURL     string
	CareersPath       string
	OpportunitiesPath string
	DatabasePath      string
	Timezone          string
	HTTPTimeoutSec    int
}

func Load() (Settings, error) {
	// A missing .env is fine when values are provided by the process environment.
	_ = godotenv.Load()

	settings := Settings{
		TelegramToken:     strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		SicoesBaseURL:     strings.TrimRight(strings.TrimSpace(os.Getenv("SICOES_API_BASE_URL")), "/"),
		CareersPath:       envOr("SICOES_CAREERS_ENDPOINT", "/api/careers"),
		OpportunitiesPath: envOr("SICOES_OPPORTUNITIES_ENDPOINT", "/api/sicoes"),
		DatabasePath:      envOr("DATABASE_PATH", "data/sicoes_bot.sqlite3"),
		Timezone:          envOr("TIMEZONE", "America/La_Paz"),
		HTTPTimeoutSec:    30,
	}
	settings.NoticeBaseURL = envOr("SICOES_NOTICE_BASE_URL", settings.SicoesBaseURL)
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

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
