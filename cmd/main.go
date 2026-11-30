package main

import (
	"context"
	"fmt"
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
	if len(os.Args) != 2 || (os.Args[1] != "bot" && os.Args[1] != "process") {
		fmt.Fprintln(os.Stderr, "usage: sicoes <bot|process>")
		os.Exit(2)
	}

	settings, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	db, err := database.Open(settings.DatabasePath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	api := sicoes.New(
		settings.SicoesBaseURL,
		settings.CareersPath,
		settings.OpportunitiesPath,
		time.Duration(settings.HTTPTimeoutSec)*time.Second,
	)
	client := telegram.NewClient(settings.TelegramToken)
	service := notifier.New(
		db,
		api,
		client,
		settings.ShareURLBase,
		time.Duration(settings.TelegramGlobalDelayMs)*time.Millisecond,
		time.Duration(settings.TelegramChatDelayMs)*time.Millisecond,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	switch os.Args[1] {
	case "bot":
		if err := service.CacheCareersIfNeeded(ctx, api.Careers); err != nil {
			log.Fatalf("initialize career cache: %v", err)
		}
		log.Print("Telegram bot started")
		if err := telegram.NewBot(client, db, service).Run(ctx); err != nil && ctx.Err() == nil {
			log.Fatal(err)
		}
	case "process":
		sent, err := service.SendMatches(ctx)
		if err != nil {
			log.Fatalf("process SICOES opportunities: %v", err)
		}
		log.Printf("processing complete; sent %d notices", sent)
	}
}
