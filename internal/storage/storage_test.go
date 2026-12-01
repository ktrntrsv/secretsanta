package storage

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"secret-santa/internal/models"
)

func fixture(t *testing.T, files map[string]string) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func TestLegacyMigrationKeepsPairsAndQueuesDelivery(t *testing.T) {
	files := map[string]string{
		"participants.json": `{"1":{"user_id":1},"2":{"user_id":2}}`,
		"wishlists.json":    `{"1":"книга"}`,
		"assignments.json":  `{"1":2,"2":1}`,
		// An interrupted legacy start may have assignments but no started flag.
		"state.json": `{"started":false}`,
	}
	store, dir := fixture(t, files)
	data, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if !data.Started || data.Assignments[1] != 2 || data.Assignments[2] != 1 || len(data.Notifications) != 2 {
		t.Fatalf("migration lost assignments or delivery queue: %+v", data)
	}
	if data.Wishlists[1] != "книга" {
		t.Fatal("wishlist lost")
	}
	for name, original := range files {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(content) != original {
			t.Fatalf("legacy backup changed: %s", name)
		}
	}
	data.Notifications = map[string]models.Notification{}
	if err := store.SaveAll(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assignments.json"), []byte("broken legacy file"), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(data, reloaded) {
		t.Fatal("canonical state was not authoritative")
	}
}

func TestEmptyAndNullMapsBecomeWritable(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"new game":           {},
		"legacy null maps":   {"participants.json": "null", "wishlists.json": "null", "assignments.json": "null"},
		"snapshot null maps": {"game.json": `{"version":1,"participants":null,"wishlists":null,"assignments":null,"notifications":null}`},
	} {
		t.Run(name, func(t *testing.T) {
			store, _ := fixture(t, files)
			data, err := store.LoadAll()
			if err != nil {
				t.Fatal(err)
			}
			data.Participants[1] = models.Participant{UserID: 1}
			data.Wishlists[1] = "wishes"
			if err := store.SaveAll(data); err != nil {
				t.Fatal(err)
			}
			reloaded, err := store.LoadAll()
			if err != nil || !reflect.DeepEqual(data, reloaded) {
				t.Fatalf("roundtrip: %v", err)
			}
		})
	}
}

func TestRejectCorruptSnapshotsWithoutFallback(t *testing.T) {
	for name, content := range map[string]string{
		"syntax":                  `{`,
		"null":                    `null`,
		"unknown version":         `{"version":99}`,
		"invalid settings budget": `{"version":1,"settings":{"budget":"1000\n2000"}}`,
		"missing version":         `{}`,
		"participant identity":    `{"version":1,"participants":{"1":{"user_id":2}}}`,
		"started without pairs":   `{"version":1,"started":true}`,
		"pairs before start":      `{"version":1,"assignments":{"1":2}}`,
		"self assignment":         `{"version":1,"started":true,"participants":{"1":{"user_id":1},"2":{"user_id":2}},"assignments":{"1":1,"2":2}}`,
		"duplicate receiver":      `{"version":1,"started":true,"participants":{"1":{"user_id":1},"2":{"user_id":2},"3":{"user_id":3}},"assignments":{"1":2,"2":1,"3":1}}`,
		"missing receiver":        `{"version":1,"started":true,"participants":{"1":{"user_id":1},"2":{"user_id":2}},"assignments":{"1":3,"2":1}}`,
		"bad queue":               `{"version":1,"notifications":{"assignment:1":{"id":1,"kind":"assignment","recipient_id":1,"giftee_id":2}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			store, dir := fixture(t, map[string]string{"game.json": content, "participants.json": `{}`})
			if _, err := store.LoadAll(); err == nil {
				t.Fatal("corruption accepted")
			}
			raw, err := os.ReadFile(filepath.Join(dir, "game.json"))
			if err != nil || string(raw) != content {
				t.Fatal("corrupt snapshot overwritten")
			}
		})
	}
}

func TestRejectBrokenLegacyData(t *testing.T) {
	for _, files := range []map[string]string{
		{"participants.json": "{"},
		{"state.json": `{"started":true}`},
		{"assignments.json": `{"1":2}`},
	} {
		store, dir := fixture(t, files)
		if _, err := store.LoadAll(); err == nil {
			t.Fatal("invalid legacy data accepted")
		}
		if _, err := os.Stat(filepath.Join(dir, "game.json")); !os.IsNotExist(err) {
			t.Fatal("invalid data migrated")
		}
	}
}

func TestLegacyExchangeDateIsIgnoredWithoutLosingGame(t *testing.T) {
	store, dir := fixture(t, map[string]string{"game.json": `{
        "version":1,"settings":{"budget":"до 2000 ₽","exchange_date":"2026-12-31"},
        "participants":{"1":{"user_id":1},"2":{"user_id":2}},
        "wishlists":{"1":"чай"},"assignments":{"1":2,"2":1},"started":true
    }`})
	data, err := store.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	if data.Settings.Budget != "до 2000 ₽" || !data.Started || len(data.Participants) != 2 || data.Assignments[1] != 2 || data.Assignments[2] != 1 || data.Wishlists[1] != "чай" {
		t.Fatal("removing the old date changed game data")
	}
	if err := store.SaveAll(data); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "game.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "exchange_date") {
		t.Fatal("obsolete date was persisted again")
	}
}
