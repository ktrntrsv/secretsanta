package game

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"secret-santa/internal/models"
	"secret-santa/internal/storage"
)

func newTestGame(t *testing.T) (*Game, *storage.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2, 3} {
		if err := g.Join(models.Participant{UserID: id}); err != nil {
			t.Fatal(err)
		}
	}
	return g, store, dir
}

// Block the rename commit, even when tests run as root, without mocking storage.
func blockCommit(t *testing.T, dir string) func() {
	t.Helper()
	path := filepath.Join(dir, "game.json")
	backup := filepath.Join(dir, "saved.json")
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(backup, path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFailedChangesKeepMemoryAndDiskUnchanged(t *testing.T) {
	for _, operation := range []string{"join", "leave", "wishlist", "start", "started wishlist", "acknowledge", "budget", "append", "confirmed start"} {
		t.Run(operation, func(t *testing.T) {
			g, store, dir := newTestGame(t)
			if _, err := g.UpdateWishlist(1, "old wishes"); err != nil {
				t.Fatal(err)
			}
			if operation == "acknowledge" || operation == "started wishlist" {
				if _, err := g.Start(); err != nil {
					t.Fatal(err)
				}
			}
			before := g.clone()
			change := func() error {
				switch operation {
				case "join":
					return g.Join(models.Participant{UserID: 4})
				case "leave":
					return g.Leave(1)
				case "wishlist", "started wishlist":
					_, err := g.UpdateWishlist(1, "new wishes")
					return err
				case "budget":
					return g.SetBudget("до 1500 ₽")
				case "append":
					_, err := g.AppendWishlist(1, "extra wishes")
					return err
				case "confirmed start":
					_, err := g.StartWithPreview(g.Preparation())
					return err
				case "start":
					_, err := g.Start()
					return err
				default:
					return g.AcknowledgeNotification(g.PendingNotifications()[0])
				}
			}
			restore := blockCommit(t, dir)
			if err := change(); err == nil {
				t.Fatal("expected persistence failure")
			}
			if !reflect.DeepEqual(g.data, before) {
				t.Fatalf("failed %s changed memory", operation)
			}
			if files, err := filepath.Glob(filepath.Join(dir, "tmp-*.json")); err != nil || len(files) != 0 {
				t.Fatalf("temporary files not cleaned up: %v, %v", files, err)
			}
			restore()
			restarted, err := NewGame(store)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(restarted.data, before) {
				t.Fatal("restart changed previous state")
			}
			if err := change(); err != nil {
				t.Fatalf("retry failed: %v", err)
			}
		})
	}
}

func TestAssignmentsAndNotificationsSurviveRestart(t *testing.T) {
	g, store, _ := newTestGame(t)
	pairs, err := g.Start()
	if err != nil {
		t.Fatal(err)
	}
	receivers := make(map[int64]bool)
	for santa, giftee := range pairs {
		if santa == giftee || receivers[giftee] {
			t.Fatalf("invalid pairs: %v", pairs)
		}
		receivers[giftee] = true
		actual, err := g.GetSanta(giftee)
		if err != nil || actual != santa {
			t.Fatalf("incorrect reverse assignment: %d, %v", actual, err)
		}
	}
	// The return value must not grant access to the committed internal map.
	delete(pairs, 1)
	if len(g.data.Assignments) != 3 {
		t.Fatal("caller mutated internal assignments")
	}
	restarted, err := NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.data, restarted.data) {
		t.Fatal("state did not survive restart")
	}
	if len(restarted.PendingNotifications()) != 3 {
		t.Fatal("assignments must be queued atomically")
	}
	if _, err := restarted.Start(); !errors.Is(err, ErrAlreadyStarted) {
		t.Fatal(err)
	}
	if err := restarted.Join(models.Participant{UserID: 4}); !errors.Is(err, ErrGameStarted) {
		t.Fatal(err)
	}
	if err := restarted.Leave(1); !errors.Is(err, ErrGameStarted) {
		t.Fatal(err)
	}
}

func TestWishlistQueueSupersedesOldUpdate(t *testing.T) {
	g, store, _ := newTestGame(t)
	if _, err := g.Start(); err != nil {
		t.Fatal(err)
	}
	for _, n := range g.PendingNotifications() {
		if err := g.AcknowledgeNotification(n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.UpdateWishlist(1, "first"); err != nil {
		t.Fatal(err)
	}
	old := g.PendingNotifications()[0]
	if _, err := g.UpdateWishlist(1, "latest"); err != nil {
		t.Fatal(err)
	}
	if err := g.AcknowledgeNotification(old); err != nil {
		t.Fatal(err)
	}
	pending := g.PendingNotifications()
	if len(pending) != 1 || pending[0].ID == old.ID {
		t.Fatal("old receipt removed the latest update")
	}
	restarted, err := NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := restarted.GetWishlist(1); text != "latest" {
		t.Fatal("latest text was lost")
	}
	if !reflect.DeepEqual(pending, restarted.PendingNotifications()) {
		t.Fatal("queue was lost")
	}
	if err := restarted.AcknowledgeNotification(pending[0]); err != nil {
		t.Fatal(err)
	}
	restarted, err = NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(restarted.PendingNotifications()) != 0 {
		t.Fatal("acknowledged update reappeared")
	}
}

func TestGameGuards(t *testing.T) {
	store, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g, err := NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if _, err := g.Start(); !errors.Is(err, ErrTooFewPlayers) {
			t.Fatal(err)
		}
		if err := g.Join(models.Participant{UserID: int64(n + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.Join(models.Participant{UserID: 1}); !errors.Is(err, ErrAlreadyJoined) {
		t.Fatal(err)
	}
	if _, err := g.UpdateWishlist(99, "no membership"); !errors.Is(err, ErrNotParticipant) {
		t.Fatal(err)
	}
	if _, err := g.Start(); err != nil {
		t.Fatal(err)
	}
}
