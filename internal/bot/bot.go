package bot

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"secret-santa/internal/game"
	"secret-santa/internal/models"
)

type telegramAPI interface {
	Send(tgbotapi.Chattable) (tgbotapi.Message, error)
	GetUpdatesChan(tgbotapi.UpdateConfig) tgbotapi.UpdatesChannel
}

type retryState struct {
	delay time.Duration
	next  time.Time
}

// Bot wires Telegram updates to game logic. Its event loop serializes delivery attempts.
type Bot struct {
	api               telegramAPI
	game              *game.Game
	adminUsername     string
	adminUserID       int64
	retries           map[uint64]retryState
	now               func() time.Time
	deliveryNotBefore time.Time
	inputs            map[int64]pendingInput
}

// New constructs a Bot instance.
func New(api telegramAPI, g *game.Game, adminUsername string) *Bot {
	return &Bot{
		api:           api,
		game:          g,
		adminUsername: strings.TrimPrefix(adminUsername, "@"),
		retries:       make(map[uint64]retryState),
		now:           time.Now,
		inputs:        make(map[int64]pendingInput),
	}
}

// Run starts receiving updates and handling commands.
func (b *Bot) Run() error {
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	updates := b.api.GetUpdatesChan(u)

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	b.deliverPending()
	for {
		select {
		case update, ok := <-updates:
			if !ok {
				return nil
			}
			if update.Message != nil {
				b.handleMessage(update.Message)
			}
		case <-ticker.C:
			b.deliverPending()
		}
	}
}

func (b *Bot) handleCommand(msg *tgbotapi.Message) {
	user := msg.From
	if user == nil {
		return
	}

	command := msg.Command()
	args := strings.TrimSpace(msg.CommandArguments())

	switch command {
	case "join":
		b.handleJoin(msg)
	case "leave":
		b.handleLeave(msg)
	case "wishlist":
		b.handleWishlist(msg, args)
	case "editwishlist":
		b.handleWishlist(msg, args)
	case "mywishlist":
		b.handleMyWishlist(msg)
	case "mygiftee":
		b.handleMyGiftee(msg)
	case "thankyou":
		b.handleThankYou(msg, args)
	case "startgame":
		b.handleStartGame(msg)
	case "admin":
		b.handleAdmin(msg)
	case "budget":
		b.handleBudget(msg, args)
	case "help":
		b.handleHelp(msg)
	case "start":
		b.handleHome(msg)
	case "cancel":
		b.cancelInput(msg)
	default:
		b.reply(msg.Chat.ID, msg.MessageID, "Не знаю такую команду, но я за любую движуху! Попробуй /help 😜")
	}
}

func (b *Bot) handleHelp(msg *tgbotapi.Message) {
	text := "Привет, Synapse-команда! Я ваш Тайный Санта-бот, заряженный весельем. Вот что умею:\n" +
		"/join — влетаешь в игру\n" +
		"/leave — тихо уходишь (пока не начали)\n" +
		"/wishlist текст — делишься желаниями\n" +
		"/editwishlist текст — обновляешь хотелки\n" +
		"/mywishlist — показываю твой список\n" +
		"/mygiftee — расскажу, кому даришь (после старта)\n" +
		"/thankyou текст — отправлю спасибо твоему Санте\n" +
		"Ждём тебя в нашей синэпсовой новогодней игре! 🎄"
	text += "\n\nМожно пользоваться кнопками ниже. После /wishlist или /thankyou без текста я попрошу следующее сообщение. При редактировании вишлиста можно заменить текст или добавить пожелания. Благодарность отправляется только после предпросмотра и подтверждения.\n/cancel — отменить ввод\n/start — посмотреть статус игры"
	text += "\n\n" + formatSettings(b.game.Settings())
	text += fmt.Sprintf("\nОрганизатор — @%s.", b.adminUsername)
	if b.isAdmin(msg) {
		text += "\n/admin — экран организатора\n/budget — настроить бюджет\n/startgame — провести жеребьёвку или проверить рассылку"
	}
	b.reply(msg.Chat.ID, msg.MessageID, text)
}

func (b *Bot) handleJoin(msg *tgbotapi.Message) {
	p := models.Participant{
		UserID:    msg.From.ID,
		Username:  msg.From.UserName,
		FirstName: msg.From.FirstName,
	}

	err := b.game.Join(p)
	switch err {
	case nil:
		text := "Ура! Ты в игре 🎄✨ Добро пожаловать в синэпсовую тусовку тайных волшебников!"
		if wishlist, _ := b.game.GetWishlist(msg.From.ID); strings.TrimSpace(wishlist) == "" {
			text += "\n\nТеперь добавь вишлист, чтобы твоему Санте было проще выбрать подарок. Нажми «✏️ Написать вишлист» и расскажи о своих пожеланиях 🎁"
		} else {
			text += "\n\nТвой вишлист уже сохранён. Если пожелания изменились, нажми «✏️ Изменить вишлист» 🎁"
		}
		b.reply(msg.Chat.ID, msg.MessageID, text)
	case game.ErrAlreadyJoined:
		b.reply(msg.Chat.ID, msg.MessageID, "Ты и так уже участвуешь — расслабься, Synapse тебя помнит 😎")
	case game.ErrGameStarted:
		b.reply(msg.Chat.ID, msg.MessageID, "Чуть поздно: игра уже стартанула, набор закрыт 😜")
	default:
		b.reply(msg.Chat.ID, msg.MessageID, "Ой, что-то пошло не так. Позови хэндмейда 🤖")
	}
}

func (b *Bot) handleLeave(msg *tgbotapi.Message) {
	if b.game.IsStarted() || !b.game.IsParticipant(msg.From.ID) {
		b.confirmLeave(msg)
		return
	}
	b.beginInput(msg, "leave", "Выйти из игры? До жеребьёвки можно будет вернуться. Пока ничего не меняю — подтверди выход кнопкой ниже или нажми «↩️ Отмена».")
}

func (b *Bot) confirmLeave(msg *tgbotapi.Message) {
	err := b.game.Leave(msg.From.ID)
	switch err {
	case nil:
		b.reply(msg.Chat.ID, msg.MessageID, "Окей, удаляю… но мы будем скучать всей Synapse-бандой 🥺")
	case game.ErrNotParticipant:
		b.reply(msg.Chat.ID, msg.MessageID, "Тебя и так нет в списке, присоединяйся через /join, если передумаешь 😉")
	case game.ErrGameStarted:
		b.reply(msg.Chat.ID, msg.MessageID, "Уже поздно сбежать — мешок с подарками запечатан 🎁🔒")
	default:
		b.reply(msg.Chat.ID, msg.MessageID, "Не могу удалить, магия барахлит 🤔")
	}
}

func (b *Bot) handleWishlist(msg *tgbotapi.Message, text string) {
	if !b.game.IsParticipant(msg.From.ID) {
		b.reply(msg.Chat.ID, msg.MessageID, "Сначала залетай в игру через /join, а потом делись мечтами 🎁")
		return
	}

	if strings.TrimSpace(text) == "" {
		current, _ := b.game.GetWishlist(msg.From.ID)
		if strings.TrimSpace(current) != "" {
			b.beginInput(msg, "wishlist_mode", "Твой текущий вишлист:\n\n"+current+"\n\nХочешь заменить его целиком или добавить пожелания? Выбери действие ниже.")
		} else {
			b.beginInput(msg, "wishlist", "Напиши свои хотелки следующим сообщением, например: носки с оленями 🧦\n\nМожно добавить ссылки, размеры и то, что не стоит дарить. Для отмены — /cancel. Жду текст 15 минут.")
		}
		return
	}
	b.saveWishlist(msg, text, false)
}

func (b *Bot) saveWishlist(msg *tgbotapi.Message, text string, appendText bool) {
	if strings.TrimSpace(text) == "" {
		b.reply(msg.Chat.ID, msg.MessageID, "Пришли пожелания текстом или нажми «↩️ Отмена».")
		return
	}
	var err error
	if appendText {
		_, err = b.game.AppendWishlist(msg.From.ID, text)
	} else {
		_, err = b.game.UpdateWishlist(msg.From.ID, text)
	}

	if err != nil {
		b.reply(msg.Chat.ID, msg.MessageID, "Не смог сохранить вишлист, что-то сломалось 😢")
		return
	}

	delete(b.inputs, msg.From.ID)

	if b.game.IsStarted() {
		b.deliverPending()
		for _, n := range b.game.PendingNotifications() {
			if n.Kind == models.NotificationWishlist && n.GifteeID == msg.From.ID {
				b.reply(msg.Chat.ID, msg.MessageID, "Вишлист сохранён ✅ Уведомление Санте пока не подтверждено — повторю отправку автоматически. Тебе ничего повторять не нужно.")
				return
			}
		}
		b.reply(msg.Chat.ID, msg.MessageID, "Твой вишлист обновлён! Твой Санта теперь в курсе и уже потирает ручки 🎁🧑‍🎄")
		return
	}

	b.reply(msg.Chat.ID, msg.MessageID, "Записал твой вишлист! Пусть синэпсовые мечты сбудутся ✨")
}

func (b *Bot) handleMyWishlist(msg *tgbotapi.Message) {
	if !b.game.IsParticipant(msg.From.ID) {
		b.handleHome(msg)
		return
	}
	text, ok := b.game.GetWishlist(msg.From.ID)
	if !ok || strings.TrimSpace(text) == "" {
		b.reply(msg.Chat.ID, msg.MessageID, "У тебя пока пусто. Добавь желания через /wishlist 🎁")
		return
	}
	b.reply(msg.Chat.ID, msg.MessageID, fmt.Sprintf("Твой вишлист:\n%s", text))
}

func (b *Bot) handleMyGiftee(msg *tgbotapi.Message) {
	if !b.game.IsParticipant(msg.From.ID) {
		b.handleHome(msg)
		return
	}
	giftee, err := b.game.GetGiftee(msg.From.ID)
	if err != nil {
		if errors.Is(err, game.ErrGameNotStarted) {
			b.reply(msg.Chat.ID, msg.MessageID, "Игра ещё не началась, Synapse ждёт магического старта 🧙‍♂️")
			return
		}
		b.reply(msg.Chat.ID, msg.MessageID, "Не могу найти твою цель, похоже, гремлины шалят 🤷‍♂️")
		return
	}

	name := displayName(giftee)
	wishlist, ok := b.game.GetWishlist(giftee.UserID)
	if !ok || strings.TrimSpace(wishlist) == "" {
		b.reply(msg.Chat.ID, msg.MessageID, fmt.Sprintf("Кому даришь подарок: %s 🎁\nВишлиста пока нет, пора подключить фантазию!", name))
		return
	}

	b.reply(msg.Chat.ID, msg.MessageID, fmt.Sprintf("Кому даришь подарок: %s 🎁\nВишлист:\n%s", name, wishlist))
}

// deliverPending retries persisted notifications, including those loaded on startup.
// A send followed by a crash before acknowledgement may be delivered twice.
func (b *Bot) deliverPending() {
	if b.now().Before(b.deliveryNotBefore) {
		return
	}
	pending := b.game.PendingNotifications()
	active := make(map[uint64]bool, len(pending))
	participants := b.game.Participants()
	for _, n := range pending {
		active[n.ID] = true
	}
	for _, n := range pending {
		if b.now().Before(b.retries[n.ID].next) {
			continue
		}
		giftee := participants[n.GifteeID]
		wishlist, _ := b.game.GetWishlist(n.GifteeID)
		var text string
		switch n.Kind {
		case models.NotificationAssignment:
			text = fmt.Sprintf("Кому даришь подарок: %s 🎁\n", displayName(giftee))
			if strings.TrimSpace(wishlist) == "" {
				text += "Вишлиста нет, пора проявить фантазию! 🧠🎁\n"
			} else {
				text += fmt.Sprintf("Вот вишлист:\n%s\n", wishlist)
			}
			text += "Тсс, это секрет! 🤫"
		case models.NotificationWishlist:
			text = fmt.Sprintf("Эй! Вишлист обновился 🎁\nКому даришь подарок: %s\nПожелания:\n%s", displayName(giftee), wishlist)
		}
		err := b.sendChunks(n.RecipientID, 0, text, true)
		if err == nil {
			err = b.game.AcknowledgeNotification(n)
		}
		if err != nil {
			log.Printf("notification %d (%s) is still pending: %v", n.ID, n.Kind, err)
			retry := b.retries[n.ID]
			if retry.delay == 0 {
				retry.delay = time.Minute
			} else {
				retry.delay *= 2
			}
			if retry.delay > time.Hour {
				retry.delay = time.Hour
			}
			retry.next = b.now().Add(retry.delay)
			var apiErr *tgbotapi.Error
			rateLimited := errors.As(err, &apiErr) && (apiErr.Code == 429 || apiErr.RetryAfter > 0)
			if rateLimited {
				retry.next = b.now().Add(max(retry.delay, time.Duration(apiErr.RetryAfter)*time.Second))
				b.deliveryNotBefore = retry.next
			}
			b.retries[n.ID] = retry
			if rateLimited {
				break
			}
			continue
		}
		delete(b.retries, n.ID)
	}
	for id := range b.retries {
		if !active[id] {
			delete(b.retries, id)
		}
	}
}

// Small Unicode-safe chunks also handle long wishlists plus the notification header.
func (b *Bot) sendText(chatID int64, text string) error {
	return b.sendChunks(chatID, 0, text, false)
}

func (b *Bot) sendChunks(chatID int64, replyTo int, text string, withKeyboard bool) error {
	runes := []rune(text)
	const chunkSize = 1800
	for len(runes) > 0 {
		end := min(len(runes), chunkSize)
		msg := tgbotapi.NewMessage(chatID, string(runes[:end]))
		msg.ReplyToMessageID = replyTo
		msg.AllowSendingWithoutReply = true
		msg.DisableWebPagePreview = true
		if withKeyboard && end == len(runes) {
			msg.ReplyMarkup = b.keyboard(chatID)
		}
		if _, err := b.api.Send(msg); err != nil {
			return err
		}
		runes = runes[end:]
	}
	return nil
}

func (b *Bot) reply(chatID int64, replyTo int, text string) error {
	err := b.sendChunks(chatID, replyTo, text, true)
	if err != nil {
		log.Printf("cannot send command reply: %v", err)
	}
	return err
}

func displayName(p models.Participant) string {
	if p.Username != "" {
		return "@" + p.Username
	}
	if p.FirstName != "" {
		return p.FirstName
	}
	return "кто-то из Synapse"
}
