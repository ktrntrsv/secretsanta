package bot

import (
	"errors"
	"fmt"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"secret-santa/internal/game"
	"secret-santa/internal/models"
)

func (b *Bot) isAdmin(msg *tgbotapi.Message) bool {
	return msg != nil && msg.From != nil && strings.TrimPrefix(msg.From.UserName, "@") == b.adminUsername
}

func (b *Bot) requireAdmin(msg *tgbotapi.Message) bool {
	if msg == nil || msg.Chat == nil || msg.From == nil || msg.Chat.Type != "private" {
		return false
	}
	if !b.isAdmin(msg) {
		delete(b.inputs, msg.From.ID)
		if b.adminUserID == msg.From.ID {
			b.adminUserID = 0
		}
		b.reply(msg.Chat.ID, msg.MessageID, fmt.Sprintf("Эта настройка доступна только организатору @%s.", b.adminUsername))
		return false
	}
	b.adminUserID = msg.From.ID
	return true
}

func formatSettings(settings models.GameSettings) string {
	budget := settings.Budget
	if budget == "" {
		budget = "пока не указан"
	}
	return "💰 Бюджет: " + budget + "\n🎁 Подарить подарок можно будет в любое удобное время, желательно до нового года. Пожалуйста, обратите внимание на то, что некоторые коллеги уходят в отпуск в середине-конце декабря 💝"
}

func (b *Bot) handleAdmin(msg *tgbotapi.Message) {
	if !b.requireAdmin(msg) {
		return
	}
	b.showAdmin(msg, "")
}

func (b *Bot) showAdmin(msg *tgbotapi.Message, notice string) {
	p := b.game.Preparation()
	stage := "ждём жеребьёвку"
	if p.Started {
		stage = "игра началась"
	}
	text := notice + fmt.Sprintf("⚙️ Организатор\n\nСтатус: %s\nУчастников: %d\nВишлистов заполнено: %d\nБез вишлиста: %d\nОжидают подтверждения доставки: %d\n\n%s\n\nСекретные пары здесь не показываются.",
		stage, len(p.ParticipantIDs), len(p.WithWishlistIDs), len(p.ParticipantIDs)-len(p.WithWishlistIDs), p.PendingNotifications, formatSettings(p.Settings))
	b.beginInput(msg, "admin", text)
}

func (b *Bot) handleBudget(msg *tgbotapi.Message, text string) {
	if !b.requireAdmin(msg) {
		return
	}
	text = strings.TrimSpace(text)
	if text == "-" {
		b.clearBudget(msg)
		return
	}
	if text == "" {
		b.beginInput(msg, "budget", formatSettings(b.game.Settings())+"\n\nПришли бюджет одной строкой с валютой, например «до 2000 ₽» или «1000–2000 ₽». До 100 символов. Для отмены — /cancel; для удаления — «Убрать значение».")
		return
	}
	if err := b.game.SetBudget(text); err != nil {
		if errors.Is(err, models.ErrInvalidBudget) {
			b.beginInput(msg, "budget", "Бюджет не изменён. Пришли одну строку до 100 символов, например «до 2000 ₽». Для отмены — /cancel.")
		} else {
			b.reply(msg.Chat.ID, msg.MessageID, "Не удалось сохранить бюджет. Прежнее значение не изменилось. Попробуй ещё раз через /budget.")
		}
		return
	}
	b.showAdmin(msg, "Бюджет сохранён ✅\n\n")
}

func (b *Bot) clearBudget(msg *tgbotapi.Message) {
	if !b.requireAdmin(msg) {
		return
	}
	err := b.game.SetBudget("")
	if err != nil {
		b.reply(msg.Chat.ID, msg.MessageID, "Не удалось убрать значение. Прежняя настройка сохранена. Попробуй ещё раз позже.")
		return
	}
	b.showAdmin(msg, "Значение убрано ✅\n\n")
}

func (b *Bot) handleStartGame(msg *tgbotapi.Message) {
	if !b.requireAdmin(msg) {
		return
	}
	p := b.game.Preparation()
	if p.Started {
		delete(b.inputs, msg.From.ID)
		b.reply(msg.Chat.ID, msg.MessageID, "Уже запустились, назад пути нет ✨")
		b.reportDelivery(msg)
		return
	}
	if len(p.ParticipantIDs) < 2 {
		b.reply(msg.Chat.ID, msg.MessageID, "Нужно хотя бы двое игроков, чтобы обменяться магией 🎅🤶")
		return
	}
	prompt := fmt.Sprintf("Провести жеребьёвку?\n\nУчастников: %d\nВишлистов заполнено: %d\nБез вишлиста: %d\n\n%s\n\nПосле подтверждения список участников закроется, и я отправлю каждому, кому дарить подарок. Поменять пары через бота будет нельзя.\n\nНажми «Да, начать игру» или «↩️ Отмена».",
		len(p.ParticipantIDs), len(p.WithWishlistIDs), len(p.ParticipantIDs)-len(p.WithWishlistIDs), formatSettings(p.Settings))
	b.setInput(msg, pendingInput{action: "startgame_confirm", preparation: p}, prompt)
}

func (b *Bot) confirmStartGame(msg *tgbotapi.Message, input pendingInput) {
	if !b.requireAdmin(msg) {
		return
	}
	_, err := b.game.StartWithPreview(input.preparation)
	switch {
	case errors.Is(err, game.ErrPreparationChanged):
		delete(b.inputs, msg.From.ID)
		b.reply(msg.Chat.ID, msg.MessageID, "Состав игры, готовность вишлистов или настройки изменились. Проверь обновлённые данные и подтверди старт ещё раз.")
		b.handleStartGame(msg)
		return
	case errors.Is(err, game.ErrAlreadyStarted):
		delete(b.inputs, msg.From.ID)
		b.reply(msg.Chat.ID, msg.MessageID, "Игра уже началась. Пары остаются прежними.")
		return
	case err != nil:
		b.reply(msg.Chat.ID, msg.MessageID, "Не получилось сохранить жеребьёвку. Игра ещё не началась. Можно повторить подтверждение или отменить.")
		return
	}
	delete(b.inputs, msg.From.ID)
	b.reply(msg.Chat.ID, msg.MessageID, "Поехали, Synapse! Рассылаю, кто кому дарит 🎄")
	b.reportDelivery(msg)
}

func (b *Bot) reportDelivery(msg *tgbotapi.Message) {
	b.deliverPending()
	if count := len(b.game.PendingNotifications()); count > 0 {
		b.reply(msg.Chat.ID, msg.MessageID, fmt.Sprintf("Осталось доставить или подтвердить уведомлений: %d. Повторю автоматически; запускать игру заново не нужно.", count))
	} else {
		b.reply(msg.Chat.ID, msg.MessageID, "Все уведомления отправлены ✅")
	}
}
