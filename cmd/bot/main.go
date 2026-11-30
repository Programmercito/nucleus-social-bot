package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"time"

	"sicoes-telegram-bot/internal/config"
	"sicoes-telegram-bot/internal/database"
	"sicoes-telegram-bot/internal/notifier"
	"sicoes-telegram-bot/internal/sicoes"
	"sicoes-telegram-bot/internal/telegram"
)

func main() {
	settings, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	db, err := database.Open(settings.DatabasePath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	api := sicoes.New(settings.SicoesBaseURL, settings.CareersPath, settings.OpportunitiesPath, time.Duration(settings.HTTPTimeoutSec)*time.Second)
	client := telegram.NewClient(settings.TelegramToken)
	service := notifier.New(db, api, client, settings.NoticeBaseURL)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := service.CacheCareersIfNeeded(ctx, api.Careers); err != nil {
		log.Fatalf("initialize career cache: %v", err)
	}
	log.Print("Telegram bot is running; start cmd/daily separately for the midnight scan")
	if err := telegram.NewBot(client, db, service).Run(ctx); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
