package bot

import (
	"fmt"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"secret-santa/internal/game"
)

const (
	buttonJoin            = "🎁 Участвовать"
	buttonWriteWishlist   = "✏️ Написать вишлист"
	buttonEditWishlist    = "✏️ Изменить вишлист"
	buttonMyWishlist      = "📝 Мой вишлист"
	buttonGiftee          = "🎅 Кому дарю?"
	buttonThankYou        = "💌 Спасибо Санте"
	buttonStatus          = "🏠 Статус по игре"
	buttonStatusLegacy    = "🏠 Моя игра"
	buttonHelp            = "❓ Помощь"
	buttonLeave           = "🚪 Выйти из игры"
	buttonConfirmLeave    = "Да, выйти из игры"
	buttonCancel          = "↩️ Отмена"
	buttonReplaceWishlist = "Заменить целиком"
	buttonAppendWishlist  = "Добавить к списку"
	buttonSendThankYou    = "Отправить благодарность"
	buttonEditThankYou    = "Изменить текст"
	buttonAdmin           = "⚙️ Организатор"
	buttonBudget          = "💰 Настроить бюджет"
	buttonStartGame       = "🎲 Провести жеребьёвку"
	buttonConfirmStart    = "Да, начать игру"
	buttonClearSetting    = "Убрать значение"
	inputTTL              = 15 * time.Minute
)

type pendingInput struct {
	action      string
	expires     time.Time
	draft       string
	payload     string
	preparation game.Preparation
}

func (b *Bot) handleMessage(msg *tgbotapi.Message) {
	if msg.From == nil || msg.Chat == nil || msg.Chat.Type != "private" {
		return
	}
	userID := msg.From.ID
	// This cached ID controls only keyboard visibility. Every admin action separately
	// checks the authenticated username on the current Telegram message.
	if b.isAdmin(msg) {
		b.adminUserID = userID
	} else if b.adminUserID == userID {
		b.adminUserID = 0
	}
	input, waiting := b.inputs[userID]
	expired := waiting && !b.now().Before(input.expires)
	if expired {
		delete(b.inputs, userID)
		waiting = false
	}
	if msg.IsCommand() {
		delete(b.inputs, userID)
		b.handleCommand(msg)
		return
	}
	text := strings.TrimSpace(msg.Text)
	switch text {
	case buttonCancel:
		b.cancelInput(msg)
		return
	case buttonJoin, buttonWriteWishlist, buttonEditWishlist, buttonMyWishlist, buttonGiftee,
		buttonThankYou, buttonStatus, buttonStatusLegacy, buttonHelp, buttonLeave, buttonAdmin,
		buttonBudget, buttonStartGame:
		delete(b.inputs, userID)
		switch text {
		case buttonJoin:
			b.handleJoin(msg)
		case buttonWriteWishlist, buttonEditWishlist:
			b.handleWishlist(msg, "")
		case buttonMyWishlist:
			b.handleMyWishlist(msg)
		case buttonGiftee:
			b.handleMyGiftee(msg)
		case buttonThankYou:
			b.handleThankYou(msg, "")
		case buttonStatus, buttonStatusLegacy:
			b.handleHome(msg)
		case buttonHelp:
			b.handleHelp(msg)
		case buttonLeave:
			b.handleLeave(msg)
		case buttonAdmin:
			b.handleAdmin(msg)
		case buttonBudget:
			b.handleBudget(msg, "")
		case buttonStartGame:
			b.handleStartGame(msg)
		}
		return
	}
	if expired {
		b.reply(msg.Chat.ID, msg.MessageID, b.expiredInputMessage(userID, input.action))
		return
	}
	if waiting {
		switch input.action {
		case "wishlist":
			b.saveWishlist(msg, text, false)
		case "wishlist_append":
			b.saveWishlist(msg, text, true)
		case "wishlist_mode":
			switch text {
			case buttonReplaceWishlist:
				b.beginInput(msg, "wishlist", "Пришли новый вишлист целиком. Он заменит предыдущие пожелания. Для отмены — /cancel. Жду текст 15 минут.")
			case buttonAppendWishlist:
				b.beginInput(msg, "wishlist_append", "Пришли только новые пожелания — добавлю их в конец сохранённого списка. Для отмены — /cancel. Жду текст 15 минут.")
			default:
				b.reply(msg.Chat.ID, msg.MessageID, "Выбери «Заменить целиком» или «Добавить к списку». Пока вишлист не изменён.")
			}
		case "thankyou", "thankyou_edit":
			b.handleThankYou(msg, text)
		case "thankyou_confirm":
			switch text {
			case buttonSendThankYou:
				b.confirmThankYou(msg, input)
			case buttonEditThankYou:
				b.beginInput(msg, "thankyou_edit", "Текущий текст:\n\n"+input.draft+"\n\nПришли исправленный текст целиком. Сначала покажу предпросмотр, а отправлю только после подтверждения. Для отмены — /cancel. Жду текст 15 минут.")
			default:
				b.reply(msg.Chat.ID, msg.MessageID, "Благодарность ещё не отправлена. Нажми «Отправить благодарность», «Изменить текст» или «↩️ Отмена».")
			}
		case "leave":
			if text == buttonConfirmLeave {
				delete(b.inputs, userID)
				b.confirmLeave(msg)
			} else {
				b.reply(msg.Chat.ID, msg.MessageID, "Для выхода нажми «Да, выйти из игры». Если передумалось — «↩️ Отмена». Участие пока сохраняется 🎁")
			}
		case "budget":
			if text == buttonClearSetting {
				b.clearBudget(msg)
			} else {
				b.handleBudget(msg, text)
			}
		case "startgame_confirm":
			if text == buttonConfirmStart {
				b.confirmStartGame(msg, input)
			} else {
				b.reply(msg.Chat.ID, msg.MessageID, "Жеребьёвка ещё не проведена. Нажми «Да, начать игру» или «↩️ Отмена».")
			}
		case "admin":
			b.handleAdmin(msg)
		}
		return
	}
	b.reply(msg.Chat.ID, msg.MessageID, "Сообщение не сохранено и никому не отправлено. Выбери действие кнопкой ниже или открой /help 👇\nЕсли ввод прервался, выбери нужное действие ещё раз.")
}

func (b *Bot) expiredInputMessage(userID int64, action string) string {
	prefix := "Прошло 15 минут — время ввода или подтверждения истекло. Это сообщение не сохранено и никому не отправлено.\n\n"
	switch action {
	case "wishlist", "wishlist_append", "wishlist_mode":
		button := buttonWriteWishlist
		if text, _ := b.game.GetWishlist(userID); strings.TrimSpace(text) != "" {
			button = buttonEditWishlist
		}
		return prefix + fmt.Sprintf("Нажми «%s» и отправь пожелания заново. Сохранённый вишлист не изменился.", button)
	case "thankyou", "thankyou_edit", "thankyou_confirm":
		return prefix + "Нажми «💌 Спасибо Санте» и отправь текст заново — сначала покажу предпросмотр."
	case "leave":
		return prefix + "Участие сохраняется. Если хочешь выйти, нажми «🚪 Выйти из игры» заново."
	case "budget":
		return prefix + "Бюджет не изменился. Открой «⚙️ Организатор» → «💰 Настроить бюджет» заново."
	case "startgame_confirm":
		return prefix + "Это подтверждение не запустило жеребьёвку. Открой «⚙️ Организатор» → «🎲 Провести жеребьёвку» для нового предпросмотра."
	default:
		return prefix + "Выбери нужное действие кнопкой ниже."
	}
}

func (b *Bot) beginInput(msg *tgbotapi.Message, action, prompt string) {
	b.setInput(msg, pendingInput{action: action}, prompt)
}

func (b *Bot) setInput(msg *tgbotapi.Message, input pendingInput, prompt string) {
	for id, existing := range b.inputs {
		if !b.now().Before(existing.expires) {
			// Discard expired drafts, retaining only context for the next reply.
			b.inputs[id] = pendingInput{action: existing.action, expires: existing.expires}
		}
	}
	input.expires = b.now().Add(inputTTL)
	b.inputs[msg.From.ID] = input
	if err := b.reply(msg.Chat.ID, msg.MessageID, prompt); err != nil {
		delete(b.inputs, msg.From.ID)
	}
}

func (b *Bot) cancelInput(msg *tgbotapi.Message) {
	delete(b.inputs, msg.From.ID)
	b.reply(msg.Chat.ID, msg.MessageID, "Ввод отменён. Ничего не меняю и не отправляю.")
}

func (b *Bot) keyboard(userID int64) tgbotapi.ReplyKeyboardMarkup {
	row := func(labels ...string) []tgbotapi.KeyboardButton {
		buttons := make([]tgbotapi.KeyboardButton, len(labels))
		for i, label := range labels {
			buttons[i] = tgbotapi.NewKeyboardButton(label)
		}
		return buttons
	}
	if input, ok := b.inputs[userID]; ok && b.now().Before(input.expires) {
		switch input.action {
		case "leave":
			return tgbotapi.NewReplyKeyboard(row(buttonConfirmLeave), row(buttonCancel))
		case "wishlist_mode":
			return tgbotapi.NewReplyKeyboard(row(buttonReplaceWishlist, buttonAppendWishlist), row(buttonCancel))
		case "thankyou_confirm":
			return tgbotapi.NewReplyKeyboard(row(buttonSendThankYou, buttonEditThankYou), row(buttonCancel))
		case "startgame_confirm":
			return tgbotapi.NewReplyKeyboard(row(buttonConfirmStart), row(buttonCancel))
		case "budget":
			return tgbotapi.NewReplyKeyboard(row(buttonClearSetting), row(buttonCancel))
		case "admin":
			rows := [][]tgbotapi.KeyboardButton{row(buttonBudget)}
			if !b.game.IsStarted() {
				rows = append(rows, row(buttonStartGame))
			}
			rows = append(rows, row(buttonAdmin, buttonStatus))
			return tgbotapi.NewReplyKeyboard(rows...)
		default:
			return tgbotapi.NewReplyKeyboard(row(buttonCancel))
		}
	}
	rows := [][]tgbotapi.KeyboardButton{}
	if b.game.IsParticipant(userID) {
		wishlistButton := buttonWriteWishlist
		if text, _ := b.game.GetWishlist(userID); strings.TrimSpace(text) != "" {
			wishlistButton = buttonEditWishlist
		}
		rows = append(rows, row(wishlistButton, buttonMyWishlist))
		if b.game.IsStarted() {
			rows = append(rows, row(buttonGiftee, buttonThankYou))
		} else {
			rows = append(rows, row(buttonLeave))
		}
	} else if !b.game.IsStarted() {
		rows = append(rows, row(buttonJoin))
	}
	if userID == b.adminUserID {
		rows = append(rows, row(buttonAdmin))
	}
	rows = append(rows, row(buttonStatus))
	return tgbotapi.NewReplyKeyboard(rows...)
}

func (b *Bot) handleHome(msg *tgbotapi.Message) {
	participant := b.game.IsParticipant(msg.From.ID)
	started := b.game.IsStarted()
	wishlist, _ := b.game.GetWishlist(msg.From.ID)
	status := "🎄 Твоя игра\n\n"
	if participant {
		status += "Участие: ✅\n"
		if strings.TrimSpace(wishlist) == "" {
			status += "Вишлист: пока не добавлен\n"
		} else {
			status += "Вишлист: ✅\n"
		}
		if started {
			status += "Жеребьёвка: состоялась ✅\n"
		} else {
			status += "Жеребьёвка: ждём\n"
		}
	} else if started {
		status += fmt.Sprintf("Жеребьёвка уже прошла, ты не участвуешь в этой игре. Если это неожиданно, напиши организатору @%s.\n", b.adminUsername)
	} else {
		status = "Привет, Synapse-команда! Я ваш Тайный Санта-бот, заряженный весельем.\n\nНабор открыт! Нажми «🎁 Участвовать», затем добавь вишлист. После жеребьёвки я сообщу, кому ты даришь подарок.\n"
	}
	status += "\n" + formatSettings(b.game.Settings())
	if participant {
		switch {
		case strings.TrimSpace(wishlist) == "":
			status += "\n\nДобавь пожелания кнопкой «✏️ Написать вишлист»."
		case started:
			status += "\n\nНажми «🎅 Кому дарю?», чтобы посмотреть, кому готовить подарок и какие есть пожелания."
		default:
			status += "\n\nВсё готово! После жеребьёвки я пришлю сюда, кому ты даришь подарок."
		}
	}
	b.reply(msg.Chat.ID, msg.MessageID, status)
}
