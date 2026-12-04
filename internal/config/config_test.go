package config

import "testing"

func TestLoadTelegramGlobalDelay(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int
	}{
		{name: "default", want: 100},
		{name: "configured override", value: "250", want: 250},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("TELEGRAM_BOT_TOKEN", "test-token")
			t.Setenv("SICOES_API_BASE_URL", "https://sicoes.example")
			t.Setenv("TELEGRAM_GLOBAL_DELAY_MS", test.value)
			t.Setenv("TELEGRAM_CHAT_DELAY_MS", "")

			settings, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if settings.TelegramGlobalDelayMs != test.want {
				t.Errorf("global delay = %d ms; want %d ms", settings.TelegramGlobalDelayMs, test.want)
			}
		})
	}
}
