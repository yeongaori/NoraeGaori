package queue_test

import (
	"fmt"
	"sync"
	"testing"

	"noraegaori/internal/queue"
)

func seedSongs(t *testing.T, guildID string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		song := queue.CreateSong(&queue.SongFields{
			URL:            fmt.Sprintf("https://youtube.com/watch?v=seed%d", i),
			Title:          fmt.Sprintf("Seed Song %d", i),
			Duration:       "3:00",
			RequestedByID:  "user1",
			RequestedByTag: "User#1234",
		})
		if err := queue.AddSong(guildID, song, -1); err != nil {
			t.Fatalf("Failed to seed song %d: %v", i, err)
		}
	}
}

func TestSpamRemoveFirstSong(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 2)

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := queue.RemoveFirstSong(guildID); err != nil {
				t.Errorf("RemoveFirstSong returned error during spam: %v", err)
			}
		}()
	}
	wg.Wait()

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("Failed to get queue: %v", err)
	}
	if q == nil {
		t.Fatal("Queue should still exist after spam removes")
	}
	if q.SongCount() != 0 {
		t.Errorf("Expected empty queue after 5 removes on 2 songs, got %d", q.SongCount())
	}
}

func TestConcurrentAddAndRemoveFirst(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 3)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			song := queue.CreateSong(&queue.SongFields{
				URL:            fmt.Sprintf("https://youtube.com/watch?v=add%d", idx),
				Title:          fmt.Sprintf("Added %d", idx),
				Duration:       "3:00",
				RequestedByID:  "user1",
				RequestedByTag: "User#1234",
			})
			queue.AddSong(guildID, song, -1)
		}(i)
	}
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			queue.RemoveFirstSong(guildID)
		}()
	}
	wg.Wait()

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("Failed to get queue: %v", err)
	}
	if q == nil {
		t.Fatal("Queue should still exist")
	}
	for i, s := range q.Songs() {
		if s.Position() != i {
			t.Errorf("Position corruption: song at index %d has Position %d", i, s.Position())
		}
	}
}

func TestConcurrentSwapAndMove(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 5)
	seeded, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("Failed to get queue: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				queue.SwapSongsByIDs(guildID, seeded.SongAt(idx%5).ID(), seeded.SongAt((idx+2)%5).ID())
			} else {
				queue.MoveSong(guildID, idx%5, (idx+3)%5)
			}
		}(i)
	}
	wg.Wait()

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("Failed to get queue: %v", err)
	}
	if q.SongCount() != 5 {
		t.Errorf("Swap/Move should not change count, expected 5 got %d", q.SongCount())
	}
	seen := make(map[int]bool)
	for i, s := range q.Songs() {
		if s.Position() != i {
			t.Errorf("Position corruption at index %d: Position %d", i, s.Position())
		}
		if seen[s.ID()] == true {
			t.Errorf("Duplicate song ID %d after concurrent swap/move", s.ID())
		}
		seen[s.ID()] = true
	}
}

func TestConcurrentSettings(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"

	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			switch idx % 3 {
			case 0:
				queue.SetVolume(guildID, float64((idx%10)*10))
			case 1:
				queue.SetRepeatMode(guildID, idx%3)
			case 2:
				queue.SetSponsorBlock(guildID, idx%2 == 0)
			}
		}(i)
	}
	wg.Wait()

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("Failed to get queue: %v", err)
	}
	if q == nil {
		t.Fatal("Queue should still exist after concurrent settings writes")
	}
}

func TestConcurrentInvalidation(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 3)

	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			switch idx % 3 {
			case 0:
				queue.InvalidateCache(guildID)
			case 1:
				queue.GetQueue(guildID, false)
			case 2:
				queue.GetQueue(guildID, true)
			}
		}(i)
	}
	wg.Wait()

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("Failed to get queue: %v", err)
	}
	if q.SongCount() != 3 {
		t.Errorf("Expected 3 songs intact, got %d", q.SongCount())
	}
}
