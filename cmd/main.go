package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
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
	log.Printf("starting SICOES application in %q mode", os.Args[1])

	log.Print("loading configuration")
	settings, err := config.Load()
	if err != nil {
		log.Fatalf("load configuration: %v", err)
	}
	log.Print("configuration loaded")
	log.Print("opening SQLite database")
	db, err := database.Open(settings.DatabasePath)
	if err != nil {
		log.Fatalf("open SQLite database: %v", err)
	}
	defer db.Close()
	log.Print("SQLite database ready")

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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch os.Args[1] {
	case "bot":
		log.Print("initializing Telegram bot career cache")
		if err := service.CacheCareersIfNeeded(ctx, api.Careers); err != nil {
			log.Fatalf("bot startup failed while initializing career cache: %v", err)
		}
		log.Print("career cache ready; starting Telegram bot polling")
		if err := telegram.NewBot(client, db, service).Run(ctx); err != nil {
			if ctx.Err() != nil {
				log.Printf("Telegram bot shut down after receiving a termination signal: %v", ctx.Err())
				return
			}
			log.Fatalf("Telegram bot stopped unexpectedly: %v", err)
		}
		log.Print("Telegram bot stopped")
	case "process":
		log.Print("processing SICOES opportunities")
		sent, err := service.SendMatches(ctx)
		if err != nil {
			log.Fatalf("process SICOES opportunities: %v", err)
		}
		log.Printf("processing complete; sent %d notices", sent)
	}
}
