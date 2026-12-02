package bot

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"secret-santa/internal/game"
	"secret-santa/internal/models"
)

func adminMessage(text string) *tgbotapi.Message {
	msg := chatMessage(99, text)
	msg.From.UserName = "admin"
	return msg
}
func lastText(api *fakeAPI) string { return api.sent[len(api.sent)-1].Text }

func TestAdminSettingsAndHomeAfterRestart(t *testing.T) {
	b, api, store, _ := setupBot(t)
	b.handleMessage(adminMessage("/admin"))
	if !hasButton(b.keyboard(99), buttonBudget) {
		t.Fatal("no settings controls")
	}
	b.handleMessage(adminMessage(buttonBudget))
	b.handleMessage(adminMessage("до 2000 ₽"))
	restarted, err := game.NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	recovered := New(api, restarted, "admin")
	recovered.handleMessage(chatMessage(1, "/start"))
	text := lastText(api)
	if !strings.Contains(text, "до 2000 ₽") || !strings.Contains(text, "в любое удобное время, желательно до нового года") || strings.Contains(text, "Дата обмена") || strings.Contains(text, "Привет") {
		t.Fatalf("home did not show compact persisted status: %s", text)
	}
	recovered.handleMessage(adminMessage("/budget -"))
	if recovered.game.Settings().Budget != "" {
		t.Fatal("budget was not cleared")
	}
}

func TestAdminSettingsRejectInvalidAndUnauthorizedInput(t *testing.T) {
	b, _, _, _ := setupBot(t)
	for _, text := range []string{"/budget 1000 ₽", "/admin", buttonBudget, buttonStartGame, buttonConfirmStart} {
		b.handleMessage(chatMessage(1, text))
	}
	if b.game.Settings() != (models.GameSettings{}) || b.game.IsStarted() {
		t.Fatal("nonadmin changed game")
	}
	b.handleMessage(adminMessage("/budget 1000 ₽"))
	before := b.game.Settings()
	b.handleMessage(adminMessage("/budget " + strings.Repeat("я", 101)))
	if b.game.Settings() != before {
		t.Fatal("invalid input changed settings")
	}
	// A cached admin ID or stale keyboard is never sufficient for authorization.
	b.handleMessage(adminMessage("/budget"))
	b.handleMessage(chatMessage(99, "9999 ₽"))
	if b.game.Settings() != before || b.adminUserID != 0 {
		t.Fatal("admin session survived loss of username")
	}
	b.handleMessage(adminMessage("/budget"))
	b.handleMessage(adminMessage(buttonCancel))
	b.handleMessage(adminMessage("до 2500 ₽"))
	if b.game.Settings() != before {
		t.Fatal("cancelled budget input was saved")
	}
}

func TestAdminPanelShowsCountsWithoutPairs(t *testing.T) {
	b, api, _, _ := setupBot(t)
	if _, err := b.game.UpdateWishlist(1, "SECRET_WISHES"); err != nil {
		t.Fatal(err)
	}
	b.handleMessage(adminMessage("/admin"))
	text := lastText(api)
	for _, want := range []string{"Участников: 2", "Вишлистов заполнено: 1", "Без вишлиста: 1", "Ожидают подтверждения доставки: 0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.handleMessage(adminMessage("/admin"))
	text = lastText(api)
	if !strings.Contains(text, "Ожидают подтверждения доставки: 2") || strings.Contains(text, "SECRET_WISHES") || strings.Contains(text, "Кому даришь") {
		t.Fatalf("panel leaked content or lost pending count: %s", text)
	}
}

func TestStartConfirmationRefreshesChangedRoster(t *testing.T) {
	b, api, _, _ := setupBot(t)
	b.handleMessage(adminMessage("/startgame"))
	if b.game.IsStarted() {
		t.Fatal("started without approval")
	}
	for _, msg := range api.sent {
		if msg.ChatID != 99 {
			t.Fatal("preview notified players")
		}
	}
	if err := b.game.Join(models.Participant{UserID: 3}); err != nil {
		t.Fatal(err)
	}
	b.handleMessage(adminMessage(buttonConfirmStart))
	if b.game.IsStarted() || !strings.Contains(lastText(api), "Участников: 3") {
		t.Fatal("outdated confirmation was accepted")
	}
	b.handleMessage(adminMessage(buttonConfirmStart))
	if !b.game.IsStarted() {
		t.Fatal("fresh confirmation failed")
	}
	pairs := b.game.Participants()
	b.handleMessage(adminMessage(buttonConfirmStart))
	if !reflect.DeepEqual(pairs, b.game.Participants()) {
		t.Fatal("duplicate confirm changed membership")
	}
}

func TestExpiredCancelledAndUnauthorizedStartDoNothing(t *testing.T) {
	for _, scenario := range []string{"expired", "cancelled", "unauthorized"} {
		t.Run(scenario, func(t *testing.T) {
			b, _, _, _ := setupBot(t)
			now := time.Unix(1000, 0)
			b.now = func() time.Time { return now }
			b.handleMessage(adminMessage("/startgame"))
			switch scenario {
			case "expired":
				now = now.Add(inputTTL)
			case "cancelled":
				b.handleMessage(adminMessage(buttonCancel))
			case "unauthorized":
				b.handleMessage(chatMessage(99, buttonConfirmStart))
				assertNotStarted(t, b)
				return
			}
			b.handleMessage(adminMessage(buttonConfirmStart))
			assertNotStarted(t, b)
		})
	}
}
func assertNotStarted(t *testing.T, b *Bot) {
	t.Helper()
	if b.game.IsStarted() || len(b.game.PendingNotifications()) != 0 {
		t.Fatal("invalid confirmation started the game")
	}
}

func TestWishlistChooseAppendOrReplace(t *testing.T) {
	b, api, _, _ := setupBot(t)
	b.handleMessage(chatMessage(1, "/wishlist Чай"))
	b.handleMessage(chatMessage(1, buttonEditWishlist))
	if !strings.Contains(lastText(api), "Чай") || !hasButton(b.keyboard(1), buttonAppendWishlist) {
		t.Fatal("current wishes or choices missing")
	}
	b.handleMessage(chatMessage(1, "Пока не выбрано действие"))
	if text, _ := b.game.GetWishlist(1); text != "Чай" {
		t.Fatal("mode selector overwrote wishes")
	}
	b.handleMessage(chatMessage(1, buttonAppendWishlist))
	b.handleMessage(chatMessage(1, "Книга"))
	if text, _ := b.game.GetWishlist(1); text != "Чай\nКнига" {
		t.Fatalf("append failed: %s", text)
	}
	b.handleMessage(chatMessage(1, buttonEditWishlist))
	b.handleMessage(chatMessage(1, buttonReplaceWishlist))
	b.handleMessage(chatMessage(1, "Носки"))
	if text, _ := b.game.GetWishlist(1); text != "Носки" {
		t.Fatalf("replace failed: %s", text)
	}
}

func TestThankYouPreviewEditConfirmAndDuplicate(t *testing.T) {
	b, api, _, _ := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.deliverPending()
	api.sent = nil
	b.handleMessage(chatMessage(1, "/thankyou Первый текст"))
	if !hasButton(b.keyboard(1), buttonSendThankYou) {
		t.Fatal("no confirmation controls")
	}
	b.handleMessage(chatMessage(1, buttonEditThankYou))
	b.handleMessage(chatMessage(1, "Исправленный текст"))
	preview := b.inputs[1].payload
	for _, msg := range api.sent {
		if msg.ChatID == 2 {
			t.Fatal("draft sent before confirmation")
		}
	}
	b.handleMessage(chatMessage(1, buttonSendThankYou))
	b.handleMessage(chatMessage(1, buttonSendThankYou))
	delivered := 0
	for _, msg := range api.sent {
		if msg.ChatID == 2 {
			delivered++
			if msg.Text != preview || strings.Contains(msg.Text, "Первый текст") {
				t.Fatal("sent content differed from preview")
			}
		}
	}
	if delivered != 1 {
		t.Fatalf("unexpected delivery count: %d", delivered)
	}
}

func TestThankYouDraftNotSentAfterCancellationExpiryOrRestart(t *testing.T) {
	for _, mode := range []string{"cancel", "expiry", "restart", "another user"} {
		t.Run(mode, func(t *testing.T) {
			b, api, store, _ := setupBot(t)
			if _, err := b.game.Start(); err != nil {
				t.Fatal(err)
			}
			b.deliverPending()
			now := time.Unix(1000, 0)
			b.now = func() time.Time { return now }
			b.handleMessage(chatMessage(1, "/thankyou Черновик"))
			api.sent = nil
			switch mode {
			case "cancel":
				b.handleMessage(chatMessage(1, buttonCancel))
			case "expiry":
				now = now.Add(inputTTL)
			case "restart":
				g, err := game.NewGame(store)
				if err != nil {
					t.Fatal(err)
				}
				b = New(api, g, "admin")
			case "another user":
				b.handleMessage(chatMessage(2, buttonSendThankYou))
				for _, msg := range api.sent {
					if strings.Contains(msg.Text, "Черновик") {
						t.Fatal("another user sent draft")
					}
				}
				return
			}
			b.handleMessage(chatMessage(1, buttonSendThankYou))
			for _, msg := range api.sent {
				if msg.ChatID == 2 {
					t.Fatal("abandoned draft was sent")
				}
			}
		})
	}
}

func TestThankYouFailureKeepsPreviewForExplicitRetry(t *testing.T) {
	b, api, _, _ := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.deliverPending()
	b.handleMessage(chatMessage(1, "/thankyou Спасибо"))
	preview := b.inputs[1].payload
	api.fail = func(msg tgbotapi.MessageConfig) error {
		if msg.ChatID == 2 {
			return errors.New("offline")
		}
		return nil
	}
	b.handleMessage(chatMessage(1, buttonSendThankYou))
	if b.inputs[1].action != "thankyou_confirm" || b.inputs[1].payload != preview {
		t.Fatal("failed send lost the draft")
	}
	api.fail = nil
	b.handleMessage(chatMessage(1, buttonSendThankYou))
	if _, ok := b.inputs[1]; ok {
		t.Fatal("successful send retained confirmation")
	}
}
