package bot

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func chatMessage(id int64, text string) *tgbotapi.Message {
	msg := message(id, "colleague")
	msg.Text = text
	if strings.HasPrefix(text, "/") {
		command := strings.SplitN(text, " ", 2)[0]
		msg.Entities = []tgbotapi.MessageEntity{{Type: "bot_command", Offset: 0, Length: len(command)}}
	}
	return msg
}

func hasButton(markup tgbotapi.ReplyKeyboardMarkup, label string) bool {
	for _, row := range markup.Keyboard {
		for _, button := range row {
			if button.Text == label {
				return true
			}
		}
	}
	return false
}

func TestKeyboardMatchesGameStage(t *testing.T) {
	b, _, _, _ := setupBot(t)
	if !hasButton(b.keyboard(99), buttonJoin) || hasButton(b.keyboard(99), buttonWriteWishlist) {
		t.Fatal("new user menu must offer joining before editing")
	}
	menu := b.keyboard(1)
	if hasButton(menu, "🚪 Выйти из игры") || !hasButton(menu, buttonWriteWishlist) || hasButton(menu, buttonThankYou) {
		t.Fatal("wrong menu before start")
	}
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	menu = b.keyboard(1)
	if hasButton(menu, "🚪 Выйти из игры") || !hasButton(menu, buttonGiftee) || !hasButton(menu, buttonThankYou) {
		t.Fatal("wrong menu after start")
	}
	if hasButton(b.keyboard(99), buttonJoin) {
		t.Fatal("joining offered after start")
	}
}

func TestWishlistInputCancellationAndNavigation(t *testing.T) {
	b, _, _, _ := setupBot(t)
	b.handleMessage(chatMessage(1, buttonWriteWishlist))
	if b.inputs[1].action != "wishlist" || !hasButton(b.keyboard(1), buttonCancel) {
		t.Fatal("input not started")
	}
	b.handleMessage(chatMessage(1, "Чай и книга 🎁"))
	if text, _ := b.game.GetWishlist(1); text != "Чай и книга 🎁" {
		t.Fatal("plain text not saved")
	}
	if _, waiting := b.inputs[1]; waiting {
		t.Fatal("input mode not cleared")
	}
	for _, cancel := range []string{buttonCancel, "/cancel", buttonStatus, "/help"} {
		b.handleMessage(chatMessage(1, "/editwishlist"))
		b.handleMessage(chatMessage(1, cancel))
		b.handleMessage(chatMessage(1, "Это уже не вишлист"))
		if text, _ := b.game.GetWishlist(1); text != "Чай и книга 🎁" {
			t.Fatalf("%s did not stop input", cancel)
		}
	}
	b.handleMessage(chatMessage(1, "/wishlist Новая книга"))
	if text, _ := b.game.GetWishlist(1); text != "Новая книга" {
		t.Fatal("inline command no longer works")
	}
}

func TestInputIsIsolatedAndExpires(t *testing.T) {
	b, _, _, _ := setupBot(t)
	now := time.Unix(1000, 0)
	b.now = func() time.Time { return now }
	b.handleMessage(chatMessage(1, buttonWriteWishlist))
	b.handleMessage(chatMessage(2, "Чужое сообщение"))
	if _, exists := b.game.GetWishlist(2); exists {
		t.Fatal("another user inherited input mode")
	}
	now = now.Add(inputTTL)
	b.handleMessage(chatMessage(1, "Слишком поздно"))
	if _, exists := b.game.GetWishlist(1); exists {
		t.Fatal("expired input saved text")
	}
}

func TestUnsentPromptDoesNotEnterInputMode(t *testing.T) {
	b, api, _, _ := setupBot(t)
	api.fail = func(tgbotapi.MessageConfig) error { return errors.New("offline") }
	b.handleMessage(chatMessage(1, buttonWriteWishlist))
	if _, exists := b.inputs[1]; exists {
		t.Fatal("input armed without delivering prompt")
	}
}

func TestExpiredInputExplainsHowToRestartWithoutApplyingMessage(t *testing.T) {
	for _, tc := range []struct {
		action, text, next string
	}{
		{"wishlist", "Новые пожелания", buttonEditWishlist},
		{"wishlist_append", "Дополнение", buttonEditWishlist},
		{"wishlist_mode", buttonReplaceWishlist, buttonEditWishlist},
		{"thankyou", "Спасибо!", buttonThankYou},
		{"thankyou_edit", "Новый текст", buttonThankYou},
		{"thankyou_confirm", buttonSendThankYou, buttonThankYou},
		{"leave", buttonConfirmLeave, "/leave"},
		{"budget", "5000 ₽", buttonBudget},
		{"startgame_confirm", buttonConfirmStart, buttonStartGame},
	} {
		t.Run(tc.action, func(t *testing.T) {
			b, api, _, _ := setupBot(t)
			now := time.Unix(1000, 0)
			b.now = func() time.Time { return now }
			if _, err := b.game.UpdateWishlist(1, "Книга"); err != nil {
				t.Fatal(err)
			}
			b.setInput(chatMessage(1, ""), pendingInput{action: tc.action, draft: "Секретный черновик", payload: "Черновик"}, "Подсказка")
			now = now.Add(inputTTL)
			// Another person's activity must not erase the reason input was stopped.
			b.handleMessage(chatMessage(2, buttonWriteWishlist))
			if b.inputs[1].draft != "" || b.inputs[1].payload != "" {
				t.Fatal("expired draft was retained")
			}
			api.sent = nil
			b.handleMessage(chatMessage(1, tc.text))
			if len(api.sent) != 1 || api.sent[0].ChatID != 1 {
				t.Fatal("expired message must only get a reply to its author")
			}
			if text := api.sent[0].Text; !strings.Contains(text, "15 минут") || !strings.Contains(text, tc.next) {
				t.Fatalf("missing expiry explanation or next step: %s", text)
			}
			if text, _ := b.game.GetWishlist(1); text != "Книга" || !b.game.IsParticipant(1) || b.game.IsStarted() || b.game.Settings().Budget != "" {
				t.Fatal("expired input changed game state")
			}
			if _, exists := b.inputs[1]; exists {
				t.Fatal("expired context was not cleared after explaining")
			}
		})
	}
}

func TestExpiredInputAllowsNewCommandsAndNavigation(t *testing.T) {
	for _, next := range []string{"/wishlist Новый список", buttonWriteWishlist} {
		t.Run(next, func(t *testing.T) {
			b, api, _, _ := setupBot(t)
			now := time.Unix(1000, 0)
			b.now = func() time.Time { return now }
			b.handleMessage(chatMessage(1, buttonWriteWishlist))
			now = now.Add(inputTTL)
			b.handleMessage(chatMessage(1, next))
			if strings.Contains(api.sent[len(api.sent)-1].Text, "истекло") {
				t.Fatal("expiry blocked a new action")
			}
			if next == buttonWriteWishlist {
				b.handleMessage(chatMessage(1, "Новый список"))
			}
			if text, _ := b.game.GetWishlist(1); text != "Новый список" {
				t.Fatal("new action did not save wishlist")
			}
		})
	}
}

func TestLeaveRequiresConfirmationAndRechecksStartedGame(t *testing.T) {
	b, _, _, _ := setupBot(t)
	b.handleMessage(chatMessage(1, "/leave"))
	if !b.game.IsParticipant(1) || !hasButton(b.keyboard(1), buttonConfirmLeave) {
		t.Fatal("leave did not wait for confirmation")
	}
	b.handleMessage(chatMessage(1, buttonCancel))
	if !b.game.IsParticipant(1) {
		t.Fatal("cancel removed participant")
	}
	b.handleMessage(chatMessage(1, buttonConfirmLeave))
	if !b.game.IsParticipant(1) {
		t.Fatal("stale confirmation removed participant")
	}
	b.handleMessage(chatMessage(1, "/leave"))
	b.handleMessage(chatMessage(1, buttonConfirmLeave))
	if b.game.IsParticipant(1) {
		t.Fatal("confirmed leave did not remove participant")
	}
	b.handleMessage(chatMessage(1, buttonJoin))
	b.handleMessage(chatMessage(1, "/leave"))
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.handleMessage(chatMessage(1, buttonConfirmLeave))
	if !b.game.IsParticipant(1) {
		t.Fatal("confirmation bypassed started game guard")
	}
}

func TestThankYouInputRequiresConfirmationAndCanBeCancelled(t *testing.T) {
	b, api, _, _ := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.deliverPending()
	api.sent = nil
	b.handleMessage(chatMessage(1, buttonThankYou))
	b.handleMessage(chatMessage(1, buttonCancel))
	for _, msg := range api.sent {
		if msg.ChatID == 2 {
			t.Fatal("cancelled thankyou was sent")
		}
	}
	b.handleMessage(chatMessage(1, buttonThankYou))
	b.handleMessage(chatMessage(1, "Спасибо за чай!"))
	for _, msg := range api.sent {
		if msg.ChatID == 2 {
			t.Fatal("thankyou sent before confirmation")
		}
	}
	b.handleMessage(chatMessage(1, buttonSendThankYou))
	delivered := 0
	for _, msg := range api.sent {
		if msg.ChatID == 2 {
			delivered++
			if !strings.Contains(msg.Text, "Спасибо за чай!") || !strings.Contains(msg.Text, "@colleague") {
				t.Fatal("thankyou lost text or attribution")
			}
		}
	}
	if delivered != 1 {
		t.Fatalf("sent %d thankyou messages", delivered)
	}
	if _, waiting := b.inputs[1]; waiting {
		t.Fatal("input mode was not cleared")
	}
}

func TestNonParticipantGetsUsefulInstructions(t *testing.T) {
	b, api, _, _ := setupBot(t)
	for _, command := range []string{"/start", "/mygiftee", "/mywishlist", "/thankyou"} {
		b.handleMessage(chatMessage(99, command))
		last := api.sent[len(api.sent)-1]
		if !strings.Contains(last.Text, "Набор открыт") {
			t.Fatalf("%s did not guide new user", command)
		}
	}
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.handleMessage(chatMessage(99, "/mygiftee"))
	if last := api.sent[len(api.sent)-1]; !strings.Contains(last.Text, "не участвуешь") {
		t.Fatal("late visitor gets a misleading error")
	}
}

func TestLongRepliesKeepContentAndShowMenu(t *testing.T) {
	b, api, _, _ := setupBot(t)
	wishes := strings.Repeat("Книга 🎁 ", 700)
	if _, err := b.game.UpdateWishlist(1, wishes); err != nil {
		t.Fatal(err)
	}
	b.handleMessage(chatMessage(1, "/mywishlist"))
	var combined strings.Builder
	for i, msg := range api.sent {
		if !utf8.ValidString(msg.Text) || len([]rune(msg.Text)) > 1800 {
			t.Fatal("invalid message chunk")
		}
		if msg.ReplyToMessageID != 1 || !msg.AllowSendingWithoutReply {
			t.Fatal("reply context lost")
		}
		if i < len(api.sent)-1 && msg.ReplyMarkup != nil {
			t.Fatal("menu repeated on every chunk")
		}
		combined.WriteString(msg.Text)
	}
	if !strings.Contains(combined.String(), wishes) {
		t.Fatal("wishlist was truncated")
	}
	menu, ok := api.sent[len(api.sent)-1].ReplyMarkup.(tgbotapi.ReplyKeyboardMarkup)
	if !ok || !hasButton(menu, buttonEditWishlist) {
		t.Fatal("no actionable menu after long response")
	}
}

func TestConversationIgnoresNonPrivateMessages(t *testing.T) {
	b, api, _, _ := setupBot(t)
	msg := chatMessage(1, "/wishlist group text")
	msg.Chat.Type = "group"
	b.handleMessage(msg)
	if len(api.sent) != 0 {
		t.Fatal("private flow responded in a group")
	}
	if _, exists := b.game.GetWishlist(1); exists {
		t.Fatal("group text was saved")
	}
}
