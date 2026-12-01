package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"secret-santa/internal/models"
)

// Store persists a whole game snapshot. Use only one process per data directory.
type Store struct {
	dir string
	mu  sync.Mutex
}

const snapshotFile = "game.json"

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// LoadAll prefers the canonical snapshot. Legacy files are migrated once and left
// untouched for backup; a corrupt canonical snapshot never falls back to stale data.
func (s *Store) LoadAll() (*models.GameData, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var data *models.GameData
	err := readJSON(filepath.Join(s.dir, snapshotFile), &data)
	if err == nil {
		if err := normalizeAndValidate(data); err != nil {
			return nil, err
		}
		return data, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	data = &models.GameData{Version: 1}
	for _, item := range []struct {
		name   string
		target any
	}{
		{"participants.json", &data.Participants},
		{"wishlists.json", &data.Wishlists},
		{"assignments.json", &data.Assignments},
	} {
		if err := readJSON(filepath.Join(s.dir, item.name), item.target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	var state struct {
		Started bool `json:"started"`
	}
	if err := readJSON(filepath.Join(s.dir, "state.json"), &state); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	data.Started = state.Started || len(data.Assignments) > 0
	if err := normalizeAndValidate(data); err != nil {
		return nil, err
	}
	// Legacy data has no delivery receipts. Resend existing pairs once on migration
	// rather than leave an interrupted old start without notifications.
	for santa, giftee := range data.Assignments {
		data.NextNotificationID++
		n := models.Notification{ID: data.NextNotificationID, Kind: models.NotificationAssignment, RecipientID: santa, GifteeID: giftee}
		data.Notifications[NotificationKey(n)] = n
	}
	if err := s.writeSnapshot(data); err != nil {
		return nil, err
	}
	return data, nil
}

// SaveAll commits one complete snapshot. An error leaves the previous file intact.
func (s *Store) SaveAll(data *models.GameData) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := normalizeAndValidate(data); err != nil {
		return err
	}
	return s.writeSnapshot(data)
}

func (s *Store) writeSnapshot(data *models.GameData) error {
	tmp, err := os.CreateTemp(s.dir, "tmp-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	if err := enc.Encode(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(s.dir, snapshotFile))
}

func NotificationKey(n models.Notification) string {
	return fmt.Sprintf("%s:%d", n.Kind, n.RecipientID)
}

func normalizeAndValidate(data *models.GameData) error {
	if data == nil {
		return errors.New("game snapshot is null")
	}
	if data.Version != 1 {
		return fmt.Errorf("unsupported game snapshot version: %d", data.Version)
	}
	if err := data.Settings.Validate(); err != nil {
		return err
	}
	if data.Participants == nil {
		data.Participants = make(map[int64]models.Participant)
	}
	if data.Wishlists == nil {
		data.Wishlists = make(map[int64]string)
	}
	if data.Assignments == nil {
		data.Assignments = make(map[int64]int64)
	}
	if data.Notifications == nil {
		data.Notifications = make(map[string]models.Notification)
	}
	for id, p := range data.Participants {
		if id <= 0 || p.UserID != id {
			return fmt.Errorf("invalid participant ID: %d", id)
		}
	}
	if !data.Started && len(data.Assignments) > 0 {
		return errors.New("assignments exist in a game that has not started")
	}
	if data.Started {
		if len(data.Participants) < 2 || len(data.Assignments) != len(data.Participants) {
			return errors.New("started game must have one assignment per participant")
		}
		receivers := make(map[int64]bool)
		for santa, giftee := range data.Assignments {
			_, giverExists := data.Participants[santa]
			_, receiverExists := data.Participants[giftee]
			if !giverExists || !receiverExists || santa == giftee || receivers[giftee] {
				return errors.New("invalid or duplicate game assignment")
			}
			receivers[giftee] = true
		}
	}
	for key, n := range data.Notifications {
		if !data.Started || n.ID == 0 || n.ID > data.NextNotificationID || key != NotificationKey(n) ||
			(n.Kind != models.NotificationAssignment && n.Kind != models.NotificationWishlist) ||
			n.GifteeID == 0 || data.Assignments[n.RecipientID] != n.GifteeID {
			return errors.New("invalid pending notification")
		}
	}
	return nil
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}
