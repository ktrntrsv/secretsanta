package bot

import (
	"fmt"
	"log"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"secret-santa/internal/models"
)

func (b *Bot) handleThankYou(msg *tgbotapi.Message, text string) {
	if !b.game.IsParticipant(msg.From.ID) {
		b.handleHome(msg)
		return
	}
	if !b.game.IsStarted() {
		b.reply(msg.Chat.ID, msg.MessageID, "Сначала сыграем, потом благодарим 😉")
		return
	}
	if strings.TrimSpace(text) == "" {
		b.beginInput(msg, "thankyou", "Напиши, за что хочешь поблагодарить, например: «Спасибо за свитер с оленями, он мне очень идёт!» 🙏\n\nСначала покажу предпросмотр. Текст отправится Санте от твоего имени только после подтверждения. Для отмены — /cancel. Жду текст 15 минут.")
		return
	}
	from := displayName(models.Participant{Username: msg.From.UserName, FirstName: msg.From.FirstName})
	payload := fmt.Sprintf("Тебе привет! %s пишет:\n\"%s\"", from, text)
	b.setInput(msg, pendingInput{action: "thankyou_confirm", draft: text, payload: payload},
		"Такое сообщение получит твой Санта:\n\n"+payload+"\n\nПока ничего не отправлено. Выбери «Отправить благодарность», «Изменить текст» или «↩️ Отмена».")
}

func (b *Bot) confirmThankYou(msg *tgbotapi.Message, input pendingInput) {
	santaID, err := b.game.GetSanta(msg.From.ID)
	if err != nil || santaID == 0 || !b.game.IsParticipant(msg.From.ID) {
		delete(b.inputs, msg.From.ID)
		b.reply(msg.Chat.ID, msg.MessageID, "Не могу найти твоего Санту, что-то пошло не так 🤔")
		return
	}
	if err := b.sendText(santaID, input.payload); err != nil {
		log.Printf("cannot forward thankyou: %v", err)
		b.reply(msg.Chat.ID, msg.MessageID, "Не смог доставить благодарность полностью, попробуй позже 🙈\nЧерновик сохранён до истечения времени ввода. Можно повторить отправку кнопкой или отменить. Если часть текста уже дошла, она может прийти снова.")
		return
	}
	delete(b.inputs, msg.From.ID)
	b.reply(msg.Chat.ID, msg.MessageID, "Передал! Твой Санта теперь улыбается до ушей 😁")
}
