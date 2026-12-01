package main

import (
	"io"
	"log"
	"net/url"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Install before the first Telegram request, including the startup getMe call.
func configureLogging(token string) {
	if token != "" {
		log.SetOutput(&tokenRedactor{
			writer: log.Writer(),
			replacer: strings.NewReplacer(
				token, "[REDACTED]",
				url.QueryEscape(token), "[REDACTED]",
				url.PathEscape(token), "[REDACTED]",
			),
		})
	}
	// The library otherwise uses a separate logger for polling errors.
	if err := tgbotapi.SetLogger(log.Default()); err != nil {
		log.Fatalf("не удалось настроить журнал Telegram: %v", err)
	}
}

type tokenRedactor struct {
	writer   io.Writer
	replacer *strings.Replacer
}

func (w *tokenRedactor) Write(p []byte) (int, error) {
	clean := w.replacer.Replace(string(p))
	n, err := io.WriteString(w.writer, clean)
	if err != nil {
		return 0, err
	}
	if n != len(clean) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}
