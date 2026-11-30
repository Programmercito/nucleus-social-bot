package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"time"
	_ "time/tzdata"

	"sicoes-telegram-bot/internal/config"
	"sicoes-telegram-bot/internal/database"
	"sicoes-telegram-bot/internal/notifier"
	"sicoes-telegram-bot/internal/sicoes"
	"sicoes-telegram-bot/internal/telegram"
)

func main() {
	once := flag.Bool("once", false, "run one scan immediately and exit")
	flag.Parse()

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
	if *once {
		sent, err := service.SendMatches(context.Background())
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("one-time scan complete; sent %d notices", sent)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	location, err := time.LoadLocation(settings.Timezone)
	if err != nil {
		log.Fatalf("load timezone %q: %v", settings.Timezone, err)
	}
	if err := service.InitializeOpportunityBaseline(ctx); err != nil {
		log.Fatalf("initialize SICOES opportunity baseline: %v", err)
	}
	log.Printf("daily SICOES worker is running; scans at midnight (%s)", settings.Timezone)
	runAtMidnight(ctx, location, service)
}

func runAtMidnight(ctx context.Context, location *time.Location, service *notifier.Service) {
	for {
		now := time.Now().In(location)
		next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, location)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			sent, err := service.SendMatches(ctx)
			if err != nil {
				log.Printf("daily SICOES scan failed: %v", err)
			} else {
				log.Printf("daily SICOES scan complete; sent %d notices", sent)
			}
		}
	}
}
