package game

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"secret-santa/internal/models"
)

func TestSettingsPersistAndValidate(t *testing.T) {
	g, store, _ := newTestGame(t)
	if err := g.SetBudget(" до 2000 ₽ "); err != nil {
		t.Fatal(err)
	}
	expected := models.GameSettings{Budget: "до 2000 ₽"}
	restarted, err := NewGame(store)
	if err != nil || restarted.Settings() != expected {
		t.Fatalf("settings lost: %v", err)
	}
	for _, value := range []string{strings.Repeat("я", 101), "1000\n2000", "1000\x00"} {
		if err := g.SetBudget(value); !errors.Is(err, models.ErrInvalidBudget) {
			t.Fatalf("invalid budget accepted: %q, %v", value, err)
		}
	}
	if g.Settings() != expected {
		t.Fatal("failed validation changed settings")
	}
	if _, err := g.Start(); err != nil {
		t.Fatal(err)
	}
	pairs := g.data.Assignments
	pending := g.PendingNotifications()
	if err := g.SetBudget("1500–2500 ₽"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pairs, g.data.Assignments) || !reflect.DeepEqual(pending, g.PendingNotifications()) {
		t.Fatal("settings updates changed pairs or scheduled extra notifications")
	}
	if err := g.SetBudget(""); err != nil {
		t.Fatal(err)
	}
	restarted, err = NewGame(store)
	if err != nil || restarted.Settings() != (models.GameSettings{}) {
		t.Fatal("cleared settings were not persisted")
	}
}

func TestPreparationCountsOnlyCurrentParticipants(t *testing.T) {
	g, _, _ := newTestGame(t)
	if _, err := g.UpdateWishlist(1, "tea"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.UpdateWishlist(2, "   "); err != nil {
		t.Fatal(err)
	}
	if err := g.Leave(1); err != nil {
		t.Fatal(err)
	}
	p := g.Preparation()
	if len(p.ParticipantIDs) != 2 || len(p.WithWishlistIDs) != 0 {
		t.Fatalf("stale wishlist counted: %+v", p)
	}
	p.ParticipantIDs[0] = 99
	if g.IsParticipant(99) {
		t.Fatal("preparation exposes mutable state")
	}
}

func TestStartRejectsChangedPreparation(t *testing.T) {
	changes := map[string]func(*Game) error{
		"same count, different people": func(g *Game) error {
			if err := g.Leave(3); err != nil {
				return err
			}
			return g.Join(models.Participant{UserID: 4})
		},
		"wishlist completed": func(g *Game) error { _, err := g.UpdateWishlist(1, "tea"); return err },
		"budget":             func(g *Game) error { return g.SetBudget("1000 ₽") },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			g, _, _ := newTestGame(t)
			preview := g.Preparation()
			if err := change(g); err != nil {
				t.Fatal(err)
			}
			if _, err := g.StartWithPreview(preview); !errors.Is(err, ErrPreparationChanged) {
				t.Fatalf("stale confirmation: %v", err)
			}
			if g.IsStarted() || len(g.PendingNotifications()) != 0 {
				t.Fatal("stale confirmation had effects")
			}
			if _, err := g.StartWithPreview(g.Preparation()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConcurrentAppendsKeepAllWishes(t *testing.T) {
	g, store, _ := newTestGame(t)
	if _, err := g.UpdateWishlist(1, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Start(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, text := range []string{"tea", "book", "socks", "coffee"} {
		wg.Add(1)
		go func(text string) {
			defer wg.Done()
			if _, err := g.AppendWishlist(1, text); err != nil {
				t.Error(err)
			}
		}(text)
	}
	wg.Wait()
	restarted, err := NewGame(store)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := restarted.GetWishlist(1)
	lines := strings.Split(text, "\n")
	if len(lines) != 5 || lines[0] != "first" {
		t.Fatalf("lost appended text: %q", text)
	}
	for _, wish := range []string{"tea", "book", "socks", "coffee"} {
		if !strings.Contains(text, wish) {
			t.Fatalf("lost %s", wish)
		}
	}
	updates := 0
	for _, n := range restarted.PendingNotifications() {
		if n.Kind == models.NotificationWishlist {
			updates++
		}
	}
	if updates != 1 {
		t.Fatal("appended updates must be coalesced")
	}
}
