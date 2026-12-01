package models

// Participant describes a player in the Secret Santa game.
type Participant struct {
	UserID    int64  `json:"user_id"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
}

const (
	NotificationAssignment = "assignment"
	NotificationWishlist   = "wishlist"
)

// Notification identifies a durable delivery. Content is rendered from current game data.
// ID changes when a pending notification is replaced, so an old acknowledgement cannot
// remove a newer update.
type Notification struct {
	ID          uint64 `json:"id"`
	Kind        string `json:"kind"`
	RecipientID int64  `json:"recipient_id"`
	GifteeID    int64  `json:"giftee_id"`
}

// GameData is one atomic, versioned snapshot of the game and its delivery queue.
type GameData struct {
	Settings           GameSettings            `json:"settings"`
	Version            int                     `json:"version"`
	Participants       map[int64]Participant   `json:"participants"`
	Wishlists          map[int64]string        `json:"wishlists"`
	Assignments        map[int64]int64         `json:"assignments"`
	Started            bool                    `json:"started"`
	Notifications      map[string]Notification `json:"notifications"`
	NextNotificationID uint64                  `json:"next_notification_id"`
}
