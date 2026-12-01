package game

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"

	"secret-santa/internal/models"
	"secret-santa/internal/storage"
)

var (
	ErrAlreadyJoined  = errors.New("already joined")
	ErrGameStarted    = errors.New("game already started")
	ErrNotParticipant = errors.New("not participant")
	ErrTooFewPlayers  = errors.New("not enough players")
	ErrGameNotStarted = errors.New("game not started")
	ErrAlreadyStarted = errors.New("already started")
)

// Game publishes new in-memory state only after its entire snapshot is saved.
type Game struct {
	mu     sync.RWMutex
	store  *storage.Store
	data   *models.GameData
	santas map[int64]int64
}

func NewGame(store *storage.Store) (*Game, error) {
	data, err := store.LoadAll()
	if err != nil {
		return nil, err
	}
	g := &Game{store: store, data: data}
	g.buildSantaMap()
	return g, nil
}

// clone and commit must be called while holding the write lock.
func (g *Game) clone() *models.GameData {
	data := *g.data
	data.Participants = maps.Clone(g.data.Participants)
	data.Wishlists = maps.Clone(g.data.Wishlists)
	data.Assignments = maps.Clone(g.data.Assignments)
	data.Notifications = maps.Clone(g.data.Notifications)
	return &data
}

func (g *Game) commit(data *models.GameData) error {
	if err := g.store.SaveAll(data); err != nil {
		return err
	}
	g.data = data
	g.buildSantaMap()
	return nil
}

func (g *Game) Join(p models.Participant) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.data.Started {
		return ErrGameStarted
	}
	if _, ok := g.data.Participants[p.UserID]; ok {
		return ErrAlreadyJoined
	}
	data := g.clone()
	data.Participants[p.UserID] = p
	return g.commit(data)
}

func (g *Game) Leave(userID int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.data.Started {
		return ErrGameStarted
	}
	if _, ok := g.data.Participants[userID]; !ok {
		return ErrNotParticipant
	}
	data := g.clone()
	delete(data.Participants, userID)
	return g.commit(data)
}

// UpdateWishlist saves the text and any notification together before publishing either.
func (g *Game) UpdateWishlist(userID int64, text string) (int64, error) {
	return g.updateWishlist(userID, text, false)
}

// AppendWishlist appends to the latest saved text under the same lock as persistence.
func (g *Game) AppendWishlist(userID int64, text string) (int64, error) {
	return g.updateWishlist(userID, text, true)
}

func (g *Game) updateWishlist(userID int64, text string, appendText bool) (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.data.Participants[userID]; !ok {
		return 0, ErrNotParticipant
	}
	data := g.clone()
	if appendText && strings.TrimSpace(data.Wishlists[userID]) != "" {
		text = data.Wishlists[userID] + "\n" + text
	}
	data.Wishlists[userID] = text
	santaID := g.santas[userID]
	if data.Started {
		enqueue(data, models.NotificationWishlist, santaID, userID)
	}
	if err := g.commit(data); err != nil {
		return 0, err
	}
	return santaID, nil
}

func (g *Game) Start() (map[int64]int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.startLocked()
}

func (g *Game) startLocked() (map[int64]int64, error) {
	if g.data.Started {
		return nil, ErrAlreadyStarted
	}
	if len(g.data.Participants) < 2 {
		return nil, ErrTooFewPlayers
	}
	ids := make([]int64, 0, len(g.data.Participants))
	for id := range g.data.Participants {
		ids = append(ids, id)
	}
	rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	data := g.clone()
	for i, santa := range ids {
		giftee := ids[(i+1)%len(ids)]
		data.Assignments[santa] = giftee
		enqueue(data, models.NotificationAssignment, santa, giftee)
	}
	data.Started = true
	if err := g.commit(data); err != nil {
		return nil, err
	}
	return maps.Clone(data.Assignments), nil
}

func enqueue(data *models.GameData, kind string, recipient, giftee int64) {
	data.NextNotificationID++
	n := models.Notification{ID: data.NextNotificationID, Kind: kind, RecipientID: recipient, GifteeID: giftee}
	data.Notifications[storage.NotificationKey(n)] = n
}

// PendingNotifications returns a stable snapshot; later wishlist changes supersede
// queued wishlist updates for the same Santa.
func (g *Game) PendingNotifications() []models.Notification {
	g.mu.RLock()
	defer g.mu.RUnlock()
	pending := make([]models.Notification, 0, len(g.data.Notifications))
	for _, n := range g.data.Notifications {
		pending = append(pending, n)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
	return pending
}

// AcknowledgeNotification removes only the exact notification that was delivered.
// Failed persistence leaves it pending, allowing at-least-once delivery after restart.
func (g *Game) AcknowledgeNotification(n models.Notification) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := storage.NotificationKey(n)
	if current, ok := g.data.Notifications[key]; !ok || current != n {
		return nil
	}
	data := g.clone()
	delete(data.Notifications, key)
	return g.commit(data)
}

// GetGiftee returns the participant this user should gift to.
func (g *Game) GetGiftee(userID int64) (models.Participant, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if !g.data.Started {
		return models.Participant{}, ErrGameNotStarted
	}

	gifteeID, ok := g.data.Assignments[userID]
	if !ok {
		return models.Participant{}, fmt.Errorf("assignment not found")
	}

	p, ok := g.data.Participants[gifteeID]
	if !ok {
		return models.Participant{}, fmt.Errorf("participant missing")
	}
	return p, nil
}

// GetSanta returns the santa for a giftee.
func (g *Game) GetSanta(gifteeID int64) (int64, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if !g.data.Started {
		return 0, ErrGameNotStarted
	}

	if santa, ok := g.santas[gifteeID]; ok {
		return santa, nil
	}
	return 0, fmt.Errorf("santa not found")
}

// GetWishlist returns a wishlist text.
func (g *Game) GetWishlist(userID int64) (string, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	text, ok := g.data.Wishlists[userID]
	return text, ok
}

// IsStarted tells if the game is locked.
func (g *Game) IsStarted() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.data.Started
}

// IsParticipant checks membership.
func (g *Game) IsParticipant(userID int64) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	_, ok := g.data.Participants[userID]
	return ok
}

// Participants returns a snapshot of current participants.
func (g *Game) Participants() map[int64]models.Participant {
	g.mu.RLock()
	defer g.mu.RUnlock()

	copyMap := make(map[int64]models.Participant, len(g.data.Participants))
	for id, p := range g.data.Participants {
		copyMap[id] = p
	}
	return copyMap
}

func (g *Game) buildSantaMap() {
	g.santas = make(map[int64]int64, len(g.data.Assignments))
	for santa, giftee := range g.data.Assignments {
		g.santas[giftee] = santa
	}
}
