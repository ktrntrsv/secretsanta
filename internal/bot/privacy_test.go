package bot

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"secret-santa/internal/game"
	"secret-santa/internal/models"
	"secret-santa/internal/storage"
)

// More than two players are essential: a two-player test cannot distinguish
// sending to someone's Santa from sending to their giftee.
func privacyGame(t *testing.T) (*Bot, *fakeAPI, *storage.Store) {
	t.Helper()
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g, err := game.NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 5; id++ {
		p := models.Participant{UserID: id, Username: fmt.Sprintf("player_%d_private", id), FirstName: fmt.Sprintf("NAME_%d_PRIVATE", id)}
		if err := g.Join(p); err != nil {
			t.Fatal(err)
		}
		if _, err := g.UpdateWishlist(id, fmt.Sprintf("WISH_%d_PRIVATE", id)); err != nil {
			t.Fatal(err)
		}
	}
	api := &fakeAPI{}
	return New(api, g, "organizer"), api, store
}

func privacyMessage(id int64, text string) *tgbotapi.Message {
	msg := chatMessage(id, text)
	msg.From.UserName = fmt.Sprintf("player_%d_private", id)
	return msg
}

// Check both message content and keyboard content. Participants may see their
// own profile and their giftee's, but no other participants' private information.
func assertPrivateMessages(t *testing.T, b *Bot, messages []tgbotapi.MessageConfig) {
	t.Helper()
	for _, msg := range messages {
		allowed := map[int64]bool{msg.ChatID: true}
		if b.game.IsStarted() {
			if giftee, err := b.game.GetGiftee(msg.ChatID); err == nil {
				allowed[giftee.UserID] = true
			}
		}
		markup, err := json.Marshal(msg.ReplyMarkup)
		if err != nil {
			t.Fatal(err)
		}
		content := msg.Text + string(markup)
		for id, p := range b.game.Participants() {
			if allowed[id] {
				continue
			}
			for _, secret := range []string{p.Username, p.FirstName, fmt.Sprintf("WISH_%d_PRIVATE", id)} {
				if strings.Contains(content, secret) {
					t.Fatalf("chat %d received private information about player %d", msg.ChatID, id)
				}
			}
		}
		if msg.ParseMode != "" || !msg.DisableWebPagePreview {
			t.Fatal("outgoing text unexpectedly enables markup or link previews")
		}
	}
}

func TestPrivacyAcrossCommandsAndThankYouDirections(t *testing.T) {
	b, api, _ := privacyGame(t)
	admin := chatMessage(99, "/startgame")
	admin.From.UserName = "organizer"
	b.handleMessage(admin)
	assertPrivateMessages(t, b, api.sent)
	admin.Text = buttonConfirmStart
	admin.Entities = nil
	b.handleMessage(admin)
	if !b.game.IsStarted() {
		t.Fatal("confirmed game did not start")
	}
	assertPrivateMessages(t, b, api.sent)

	for id := int64(1); id <= 5; id++ {
		for _, command := range []string{"/start", "/help", "/mywishlist", "/mygiftee", "/mygiftee 999", "/admin", "/budget", "/startgame", "/join", "/leave", "/cancel", "/unknown", "/wishlist WISH_" + fmt.Sprint(id) + "_PRIVATE updated"} {
			api.sent = nil
			b.handleMessage(privacyMessage(id, command))
			assertPrivateMessages(t, b, api.sent)
		}
		api.sent = nil
		b.handleMessage(privacyMessage(id, "/thankyou Спасибо за подарок"))
		for _, msg := range api.sent {
			if msg.ChatID != id {
				t.Fatal("thankyou preview left the author's chat")
			}
		}
		assertPrivateMessages(t, b, api.sent)
		api.sent = nil
		b.handleMessage(privacyMessage(id, buttonSendThankYou))
		santa, err := b.game.GetSanta(id)
		if err != nil {
			t.Fatal(err)
		}
		forwarded := 0
		for _, msg := range api.sent {
			if msg.ChatID != id {
				if msg.ChatID != santa || msg.ReplyToMessageID != 0 || !strings.Contains(msg.Text, "@"+privacyMessage(id, "").From.UserName) {
					t.Fatal("thankyou went to the wrong person or retained cross-chat reply metadata")
				}
				forwarded++
			}
		}
		if forwarded != 1 {
			t.Fatal("thankyou did not reach exactly one Santa")
		}
		assertPrivateMessages(t, b, api.sent)
	}
	for _, text := range []string{"/admin", "/startgame", "/mygiftee"} {
		api.sent = nil
		admin := chatMessage(99, text)
		admin.From.UserName = "organizer"
		b.handleMessage(admin)
		assertPrivateMessages(t, b, api.sent)
	}
	for _, text := range []string{"/mygiftee", "/mywishlist", "/thankyou test", "/admin"} {
		api.sent = nil
		b.handleMessage(chatMessage(100, text))
		assertPrivateMessages(t, b, api.sent)
	}
}

func TestPrivacyOfWishlistRetriesAndRestart(t *testing.T) {
	b, api, store := privacyGame(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.deliverPending()
	assertPrivateMessages(t, b, api.sent)
	for id := int64(1); id <= 5; id++ {
		api.sent = nil
		santa, err := b.game.GetSanta(id)
		if err != nil {
			t.Fatal(err)
		}
		api.fail = func(msg tgbotapi.MessageConfig) error {
			if msg.ChatID == santa {
				return errors.New("recipient unavailable")
			}
			return nil
		}
		b.handleMessage(privacyMessage(id, fmt.Sprintf("/wishlist WISH_%d_PRIVATE updated", id)))
		b.handleMessage(privacyMessage(id, "/thankyou Спасибо"))
		b.handleMessage(privacyMessage(id, buttonSendThankYou))
		assertPrivateMessages(t, b, api.sent)
		if len(b.game.PendingNotifications()) != 1 {
			t.Fatal("failed wishlist update was not retained")
		}
		g, err := game.NewGame(store)
		if err != nil {
			t.Fatal(err)
		}
		b = New(api, g, "organizer")
		api.fail = nil
		api.sent = nil
		b.deliverPending()
		if len(api.sent) != 1 || api.sent[0].ChatID != santa || !strings.Contains(api.sent[0].Text, fmt.Sprintf("WISH_%d_PRIVATE", id)) {
			t.Fatal("recovered wishlist update went to the wrong recipient")
		}
		assertPrivateMessages(t, b, api.sent)
	}
	// Expired confirmation cannot expose the recipient or send a stale draft.
	now := time.Unix(1000, 0)
	b.now = func() time.Time { return now }
	b.handleMessage(privacyMessage(1, "/thankyou Спасибо"))
	now = now.Add(inputTTL)
	api.sent = nil
	b.handleMessage(privacyMessage(1, buttonSendThankYou))
	if len(api.sent) != 1 || api.sent[0].ChatID != 1 {
		t.Fatal("expired confirmation sent a message to someone else")
	}
	assertPrivateMessages(t, b, api.sent)
}
