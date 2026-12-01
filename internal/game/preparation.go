package game

import (
	"errors"
	"slices"
	"strings"

	"secret-santa/internal/models"
)

var ErrPreparationChanged = errors.New("game preparation changed after preview")

// Preparation contains no secret pairs or wishlist contents. IDs detect roster changes
// even if the total count stays the same. Callers display only aggregate counts.
type Preparation struct {
	ParticipantIDs       []int64
	WithWishlistIDs      []int64
	Started              bool
	Settings             models.GameSettings
	PendingNotifications int
}

func (g *Game) Preparation() Preparation {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.preparationLocked()
}

func (g *Game) preparationLocked() Preparation {
	p := Preparation{Started: g.data.Started, Settings: g.data.Settings, PendingNotifications: len(g.data.Notifications)}
	for id := range g.data.Participants {
		p.ParticipantIDs = append(p.ParticipantIDs, id)
		if strings.TrimSpace(g.data.Wishlists[id]) != "" {
			p.WithWishlistIDs = append(p.WithWishlistIDs, id)
		}
	}
	slices.Sort(p.ParticipantIDs)
	slices.Sort(p.WithWishlistIDs)
	return p
}

// StartWithPreview verifies the exact roster, wishlist completeness and settings
// under the write lock before drawing pairs. An outdated confirmation does nothing.
func (g *Game) StartWithPreview(expected Preparation) (map[int64]int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.data.Started {
		return nil, ErrAlreadyStarted
	}
	current := g.preparationLocked()
	if current.Started != expected.Started || current.Settings != expected.Settings ||
		!slices.Equal(current.ParticipantIDs, expected.ParticipantIDs) ||
		!slices.Equal(current.WithWishlistIDs, expected.WithWishlistIDs) {
		return nil, ErrPreparationChanged
	}
	return g.startLocked()
}

func (g *Game) Settings() models.GameSettings {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.data.Settings
}

func (g *Game) SetBudget(budget string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	data := g.clone()
	data.Settings.Budget = strings.TrimSpace(budget)
	return g.commit(data)
}
