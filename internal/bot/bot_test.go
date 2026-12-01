package bot

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"secret-santa/internal/game"
	"secret-santa/internal/models"
	"secret-santa/internal/storage"
)

type fakeAPI struct {
	sent []tgbotapi.MessageConfig
	fail func(tgbotapi.MessageConfig) error
}

func (f *fakeAPI) Send(c tgbotapi.Chattable) (tgbotapi.Message, error) {
	msg := c.(tgbotapi.MessageConfig)
	f.sent = append(f.sent, msg)
	if f.fail != nil {
		if err := f.fail(msg); err != nil {
			return tgbotapi.Message{}, err
		}
	}
	return tgbotapi.Message{}, nil
}
func (f *fakeAPI) GetUpdatesChan(tgbotapi.UpdateConfig) tgbotapi.UpdatesChannel {
	ch := make(chan tgbotapi.Update)
	close(ch)
	return ch
}
func setupBot(t *testing.T) (*Bot, *fakeAPI, *storage.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := game.NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		if err := g.Join(models.Participant{UserID: id, FirstName: "Участник"}); err != nil {
			t.Fatal(err)
		}
	}
	api := &fakeAPI{}
	return New(api, g, "admin"), api, store, dir
}
func message(id int64, name string) *tgbotapi.Message {
	return &tgbotapi.Message{MessageID: 1, From: &tgbotapi.User{ID: id, UserName: name}, Chat: &tgbotapi.Chat{ID: id, Type: "private"}}
}
func TestDeliveryRecoversAfterRestart(t *testing.T) {
	b, api, store, _ := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	api.fail = func(msg tgbotapi.MessageConfig) error {
		if msg.ChatID == 1 {
			return errors.New("temporary network failure")
		}
		return nil
	}
	b.deliverPending()
	pending := b.game.PendingNotifications()
	if len(pending) != 1 || pending[0].RecipientID != 1 {
		t.Fatalf("wrong pending delivery: %v", pending)
	}
	restarted, err := game.NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	recoveredAPI := &fakeAPI{}
	recovered := New(recoveredAPI, restarted, "admin")
	// Run retries pending deliveries before processing even the first update.
	if err := recovered.Run(); err != nil {
		t.Fatal(err)
	}
	if len(recoveredAPI.sent) != 1 || recoveredAPI.sent[0].ChatID != 1 {
		t.Fatal("wrong restart delivery")
	}
	again, err := game.NewGame(store)
	if err != nil || len(again.PendingNotifications()) != 0 {
		t.Fatalf("receipt not persisted: %v", err)
	}
}
func TestDeliveryBackoffAndRetryAfter(t *testing.T) {
	b, api, _, _ := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	b.now = func() time.Time { return now }
	api.fail = func(tgbotapi.MessageConfig) error {
		return &tgbotapi.Error{Code: 429, Message: "retry later", ResponseParameters: tgbotapi.ResponseParameters{RetryAfter: 120}}
	}
	b.deliverPending()
	if len(api.sent) != 1 {
		t.Fatal("rate limit should pause the entire batch")
	}
	now = now.Add(time.Minute)
	b.deliverPending()
	if len(api.sent) != 1 {
		t.Fatal("retried before RetryAfter")
	}
	now = now.Add(time.Minute)
	api.fail = nil
	b.deliverPending()
	if len(b.game.PendingNotifications()) != 0 || len(api.sent) != 3 {
		t.Fatal("pending deliveries were not retried")
	}
}
func TestOrdinaryFailureBackoff(t *testing.T) {
	b, api, _, _ := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	b.now = func() time.Time { return now }
	api.fail = func(tgbotapi.MessageConfig) error { return errors.New("offline") }
	b.deliverPending()
	b.deliverPending()
	if len(api.sent) != 2 {
		t.Fatal("immediate retry ignored backoff")
	}
	now = now.Add(time.Minute)
	b.deliverPending()
	if len(api.sent) != 4 {
		t.Fatal("first retry missing")
	}
	now = now.Add(time.Minute)
	b.deliverPending()
	if len(api.sent) != 4 {
		t.Fatal("second retry was too early")
	}
	now = now.Add(time.Minute)
	api.fail = nil
	b.deliverPending()
	if len(b.game.PendingNotifications()) != 0 {
		t.Fatal("queue was not drained")
	}
}
func TestWishlistReplyReflectsDeliveryFailure(t *testing.T) {
	b, api, store, _ := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	b.deliverPending()
	api.sent = nil
	api.fail = func(msg tgbotapi.MessageConfig) error {
		if msg.ChatID == 2 {
			return errors.New("unavailable recipient")
		}
		return nil
	}
	b.handleWishlist(message(1, "user"), "новые желания")
	last := api.sent[len(api.sent)-1]
	if last.ChatID != 1 || !strings.Contains(last.Text, "пока не подтверждено") {
		t.Fatalf("misleading reply: %s", last.Text)
	}
	restarted, err := game.NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := restarted.GetWishlist(1); text != "новые желания" {
		t.Fatal("wishlist not saved")
	}
	if len(restarted.PendingNotifications()) != 1 {
		t.Fatal("failed update not queued")
	}
	b.retries = make(map[uint64]retryState)
	api.fail = nil
	b.deliverPending()
	if len(b.game.PendingNotifications()) != 0 {
		t.Fatal("wishlist notification was not retried")
	}
}
func TestRepeatedStartDoesNotRedrawPairs(t *testing.T) {
	b, api, store, _ := setupBot(t)
	b.handleStartGame(message(99, "admin"))
	if b.game.IsStarted() {
		t.Fatal("start must wait for confirmation")
	}
	confirm := chatMessage(99, buttonConfirmStart)
	confirm.From.UserName = "admin"
	b.handleMessage(confirm)
	if !b.game.IsStarted() {
		t.Fatal("confirmed start did not start the game")
	}
	before, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	api.sent = nil
	b.handleStartGame(message(99, "admin"))
	after, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Assignments, after.Assignments) {
		t.Fatal("pairs changed")
	}
	for _, msg := range api.sent {
		if msg.ChatID != 99 {
			t.Fatal("acknowledged assignment sent twice")
		}
	}
}
func TestFailedReceiptKeepsNotificationPending(t *testing.T) {
	b, api, store, dir := setupBot(t)
	if _, err := b.game.Start(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "game.json")
	backup := filepath.Join(dir, "saved.json")
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	b.deliverPending()
	if len(api.sent) != 2 || len(b.game.PendingNotifications()) != 2 {
		t.Fatal("failed receipt dropped delivery")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	restarted, err := game.NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(restarted.PendingNotifications()) != 2 {
		t.Fatal("pending receipts lost on restart")
	}
}
func TestLongNotificationIsChunkedWithoutLosingUnicode(t *testing.T) {
	b, api, _, _ := setupBot(t)
	text := strings.Repeat("🎁ё", 2500)
	if err := b.sendText(1, text); err != nil {
		t.Fatal(err)
	}
	var joined strings.Builder
	for _, msg := range api.sent {
		if !utf8.ValidString(msg.Text) || len([]rune(msg.Text)) > 1800 {
			t.Fatal("invalid chunk")
		}
		joined.WriteString(msg.Text)
	}
	if joined.String() != text {
		t.Fatal("text changed during splitting")
	}
}
