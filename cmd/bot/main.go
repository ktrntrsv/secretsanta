package main

import (
	"log"
	"net/http"
	"os"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"secret-santa/internal/bot"
	"secret-santa/internal/game"
	"secret-santa/internal/storage"
)

func main() {
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN не задан")
	}
	configureLogging(token)

	// Leave headroom above the 60-second Telegram long-poll timeout.
	api, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, &http.Client{Timeout: 75 * time.Second})
	if err != nil {
		log.Fatalf("не удалось создать бота: %v", err)
	}

	dataDir := "data"
	store, err := storage.NewStore(dataDir)
	if err != nil {
		log.Fatalf("не удалось создать хранилище: %v", err)
	}

	gameState, err := game.NewGame(store)
	if err != nil {
		log.Fatalf("не удалось загрузить состояние: %v", err)
	}

	b := bot.New(api, gameState, "ktrntrsv")

	_, err = api.Request(tgbotapi.NewSetMyCommands(
		tgbotapi.BotCommand{Command: "start", Description: "Моя игра и следующий шаг"},
		tgbotapi.BotCommand{Command: "join", Description: "Вступить в игру"},
		tgbotapi.BotCommand{Command: "leave", Description: "Выйти до старта (с подтверждением)"},
		tgbotapi.BotCommand{Command: "wishlist", Description: "Написать пожелания для Санты"},
		tgbotapi.BotCommand{Command: "editwishlist", Description: "Дополнить или заменить пожелания"},
		tgbotapi.BotCommand{Command: "mywishlist", Description: "Посмотреть свой вишлист"},
		tgbotapi.BotCommand{Command: "mygiftee", Description: "Узнать, кому даришь"},
		tgbotapi.BotCommand{Command: "thankyou", Description: "Подготовить благодарность Санте"},
		tgbotapi.BotCommand{Command: "cancel", Description: "Отменить текущий ввод"},
		tgbotapi.BotCommand{Command: "help", Description: "Правила и контакт организатора"},
	))
	if err != nil {
		log.Printf("не удалось установить команды: %v", err)
	}

	log.Printf("Бот запущен как %s", api.Self.UserName)
	if err := b.Run(); err != nil {
		log.Fatalf("бот остановился: %v", err)
	}
}
