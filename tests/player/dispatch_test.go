package player_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/tests/testutil/queuetest"
)

func newTestPlayer(guildID string, handler func(player.Command) error) *player.GuildPlayer {
	p := player.HookCreateGuildPlayer(&player.HookGuildPlayerFields{
		GuildID:          guildID,
		Volume:           1.0,
		StopChan:         make(chan struct{}),
		PlaybackDone:     make(chan struct{}, 1),
		CommandChan:      make(chan player.Command, 10),
		QuitChan:         make(chan struct{}),
		ProcessorRunning: true,
		Dispatch:         handler,
	})
	go p.HookProcessCommands()
	return p
}

func stopTestProcessor(guildPlayer *player.GuildPlayer) {
	close(guildPlayer.QuitChan)
}

func sendTestCommand(p *player.GuildPlayer, cmdType string) chan error {
	done := make(chan error, 1)
	p.CommandChan <- player.Command{Type: cmdType, GuildID: p.GuildID, Done: done}
	return done
}

func TestDispatchSerialization(t *testing.T) {
	var mu sync.Mutex
	var order []string

	p := newTestPlayer("serialguild", func(cmd player.Command) error {
		time.Sleep(2 * time.Millisecond)
		mu.Lock()
		order = append(order, cmd.Type)
		mu.Unlock()
		return nil
	})
	defer stopTestProcessor(p)

	dones := make([]chan error, 5)
	for i := 0; i < 5; i++ {
		dones[i] = sendTestCommand(p, fmt.Sprintf("cmd%d", i))
	}
	for i, d := range dones {
		select {
		case err := <-d:
			if err != nil {
				t.Errorf("cmd%d returned error: %v", i, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("cmd%d never completed", i)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(order) != 5 {
		t.Fatalf("expected 5 processed, got %d", len(order))
	}
	for i := 0; i < 5; i++ {
		if order[i] != fmt.Sprintf("cmd%d", i) {
			t.Errorf("out of order at %d: got %s", i, order[i])
		}
	}
}

func TestDispatchPanicRecovery(t *testing.T) {
	p := newTestPlayer("panicguild", func(cmd player.Command) error {
		if cmd.Type == "boom" {
			panic("simulated command panic")
		}
		return nil
	})
	defer stopTestProcessor(p)

	okDone := sendTestCommand(p, "ok")
	if err := <-okDone; err != nil {
		t.Errorf("ok command errored: %v", err)
	}

	boomDone := sendTestCommand(p, "boom")
	select {
	case err := <-boomDone:
		if err == nil {
			t.Error("panicking command should report an error via Done")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("boom command never reported")
	}

	afterDone := sendTestCommand(p, "ok")
	select {
	case err := <-afterDone:
		if err != nil {
			t.Errorf("command after panic errored: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("processor died after panic - next command never ran")
	}

	if p.HookProcessorRunning().Load() == false {
		t.Error("processor should still be running after a recovered panic")
	}
}

func TestDispatchErrorPropagation(t *testing.T) {
	wantErr := fmt.Errorf("boom error")
	p := newTestPlayer("errguild", func(cmd player.Command) error {
		return wantErr
	})
	defer stopTestProcessor(p)

	done := sendTestCommand(p, "whatever")
	if err := <-done; err == nil || err.Error() != wantErr.Error() {
		t.Errorf("want %v, got %v", wantErr, err)
	}
}

func TestDispatchUnknownCommand(t *testing.T) {
	p := newTestPlayer("unknownguild", nil)
	defer stopTestProcessor(p)

	done := sendTestCommand(p, "nonsense")
	if err := <-done; err == nil {
		t.Error("unknown command type should error via defaultDispatch")
	}
}

func TestSkipSpam(t *testing.T) {
	guildID := "spamguild"
	setupPlayerDB(t, guildID, 2)

	p := newTestPlayer(guildID, func(cmd player.Command) error {
		if cmd.Type != "skip" {
			return nil
		}
		q, err := queue.GetQueue(cmd.GuildID, true)
		if err != nil || q.SongCount() == 0 {
			return err
		}
		return queue.RemoveSong(cmd.GuildID, q.SongAt(0).ID())
	})
	defer stopTestProcessor(p)

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			done := sendTestCommand(p, "skip")
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("skip errored: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Error("skip never completed")
			}
		}()
	}
	wg.Wait()

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("get queue: %v", err)
	}
	if q == nil || q.SongCount() != 0 {
		t.Errorf("expected empty queue after 5 skips on 2 songs, got %v", q)
	}

	if p.HookProcessorRunning().Load() == false {
		t.Error("processor should survive command spam")
	}
}

func TestCommandChanBufferFull(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	p := newTestPlayer("fullguild", func(cmd player.Command) error {
		if cmd.Type == "block" {
			close(started)
			<-release
		}
		return nil
	})
	defer stopTestProcessor(p)
	defer close(release)

	p.CommandChan <- player.Command{Type: "block", GuildID: p.GuildID}
	<-started

	for i := 0; i < cap(p.CommandChan); i++ {
		p.CommandChan <- player.Command{Type: "x", GuildID: p.GuildID}
	}

	select {
	case p.CommandChan <- player.Command{Type: "overflow", GuildID: p.GuildID}:
		t.Error("send to a full CommandChan should not succeed (production returns 'queue full')")
	default:
	}
}

func registerTestPlayer(t *testing.T, guildID string, handler func(player.Command) error) *player.GuildPlayer {
	t.Helper()

	p := newTestPlayer(guildID, handler)
	player.HookPlayersMu.Lock()
	(*player.HookPlayers)[guildID] = p
	player.HookPlayersMu.Unlock()

	t.Cleanup(func() {
		player.HookPlayersMu.Lock()
		delete(*player.HookPlayers, guildID)
		player.HookPlayersMu.Unlock()
		stopTestProcessor(p)
		player.HookClearAnnounced(guildID)
	})

	return p
}

func TestResumeOrStartResumed(t *testing.T) {
	guildID := "resumeannounce"

	dispatched := make(chan string, 4)
	p := registerTestPlayer(t, guildID, func(cmd player.Command) error {
		dispatched <- cmd.Type
		return nil
	})

	p.HookMu().Lock()
	p.Paused = true
	p.HookMu().Unlock()

	player.HookMarkAnnounced(guildID, 7)

	player.ResumeOrStart(nil, guildID)

	select {
	case cmdType := <-dispatched:
		if cmdType != "resume" {
			t.Errorf("want resume command, got %s", cmdType)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("paused player was never resumed")
	}

	if player.HookMarkAnnounced(guildID, 7) == false {
		t.Error("resumed song is still marked announced, so no now playing message would be sent")
	}
}

func TestResumeOrStartActive(t *testing.T) {
	guildID := "resumeactive"

	dispatched := make(chan string, 4)
	p := registerTestPlayer(t, guildID, func(cmd player.Command) error {
		dispatched <- cmd.Type
		return nil
	})

	p.HookMu().Lock()
	p.Playing = true
	p.HookMu().Unlock()

	player.HookMarkAnnounced(guildID, 7)

	player.ResumeOrStart(nil, guildID)

	select {
	case cmdType := <-dispatched:
		t.Errorf("playing player should not be restarted, got %s command", cmdType)
	case <-time.After(200 * time.Millisecond):
	}

	if player.HookMarkAnnounced(guildID, 7) == true {
		t.Error("announcement state was cleared while the song was still playing")
	}
}

func TestResumeOrStartFirstSong(t *testing.T) {
	guildID := "resumeidle"

	dispatched := make(chan string, 4)
	registerTestPlayer(t, guildID, func(cmd player.Command) error {
		dispatched <- cmd.Type
		return nil
	})

	player.HookMarkAnnounced(guildID, 7)

	player.ResumeOrStart(nil, guildID)

	select {
	case cmdType := <-dispatched:
		if cmdType != "play" {
			t.Errorf("want play command, got %s", cmdType)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle player never started playback")
	}

	if player.HookMarkAnnounced(guildID, 7) == false {
		t.Error("started song is still marked announced, so no now playing message would be sent")
	}
}

func TestGetPlayerSkipsBusyGuild(t *testing.T) {
	busy := player.GetPlayer("busyguild")
	player.GetPlayer("freeguild")
	t.Cleanup(func() {
		player.DeletePlayer("busyguild")
		player.DeletePlayer("freeguild")
	})

	busy.HookMu().Lock()
	defer busy.HookMu().Unlock()
	go player.GetPlayer("busyguild")
	time.Sleep(50 * time.Millisecond)

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		player.GetPlayer("freeguild")
	}()

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Error("GetPlayer waited for another guild's player lock")
	}
}

func TestGetPlayerRestartsProcessor(t *testing.T) {
	guildID := "restartguild"
	guildPlayer := player.GetPlayer(guildID)
	t.Cleanup(func() { player.DeletePlayer(guildID) })

	if guildPlayer.HookProcessorRunning().Load() == false {
		t.Fatal("a new player has no running processor")
	}

	stopTestProcessor(guildPlayer)
	deadline := time.Now().Add(2 * time.Second)
	for guildPlayer.HookProcessorRunning().Load() == true {
		if time.Now().After(deadline) == true {
			t.Fatal("the processor never stopped")
		}
		time.Sleep(time.Millisecond)
	}

	for i := range 10 {
		done := make(chan error, 1)
		if err := player.HookSendCommandToPlayer(guildID, player.Command{Type: inertCommandType, GuildID: guildID, Done: done}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("command %d never ran after the restart", i)
		}
	}
}

func TestDeletePlayerDelivery(t *testing.T) {
	guildID := "deletedguild"

	stale := player.GetPlayer(guildID)
	player.DeletePlayer(guildID)

	t.Cleanup(func() { player.DeletePlayer(guildID) })

	if err := player.HookSendCommandToPlayer(guildID, player.Command{Type: inertCommandType, GuildID: guildID}); err != nil {
		t.Fatalf("send after DeletePlayer returned %v, want delivery to a fresh player", err)
	}

	if live := player.GetPlayer(guildID); live == stale {
		t.Fatal("command was delivered to the deleted player instead of a fresh one")
	}
}

func TestConcurrentSendAndDelete(t *testing.T) {
	guildID := "racyguild"
	t.Cleanup(func() { player.DeletePlayer(guildID) })

	var waitGroup sync.WaitGroup
	for index := 0; index < 40; index++ {
		waitGroup.Add(1)
		go func(shouldDelete bool) {
			defer waitGroup.Done()

			if shouldDelete == true {
				player.DeletePlayer(guildID)
				return
			}

			err := player.HookSendCommandToPlayer(guildID, player.Command{Type: inertCommandType, GuildID: guildID})
			if err != nil && errors.Is(err, player.ErrCommandQueueFull) == false {
				t.Errorf("send returned an undeclared error: %v", err)
			}
		}(index%2 == 0)
	}
	waitGroup.Wait()
}

const inertCommandType = "test-inert"

func TestAdvanceAfterSongKeepsID(t *testing.T) {
	setupPlayerDB(t, "guild1", 3)
	if err := queue.SetRepeatMode("guild1", queue.RepeatAll); err != nil {
		t.Fatalf("Failed to set RepeatAll: %v", err)
	}
	before, err := queue.GetQueue("guild1", true)
	if err != nil || before == nil {
		t.Fatalf("GetQueue: %v", err)
	}

	player.HookAdvanceAfterSong("guild1", before.SongAt(0))

	after, err := queue.GetQueue("guild1", true)
	if err != nil || after == nil {
		t.Fatalf("GetQueue: %v", err)
	}
	got := make([]int, 0, after.SongCount())
	for _, song := range after.Songs() {
		got = append(got, song.ID())
	}
	if want := []int{before.SongAt(1).ID(), before.SongAt(2).ID(), before.SongAt(0).ID()}; slices.Equal(got, want) == false {
		t.Errorf("song IDs = %v, want %v", got, want)
	}
}

func TestAdvanceAfterSongKeepsTarget(t *testing.T) {
	cases := []struct {
		name string
		mode int
	}{
		{"repeat off", queue.RepeatOff},
		{"repeat single", queue.RepeatSingle},
		{"repeat all", queue.RepeatAll},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			setupPlayerDB(t, "guild1", 4)
			if err := queue.SetRepeatMode("guild1", testCase.mode); err != nil {
				t.Fatal(err)
			}
			before, err := queue.GetQueue("guild1", true)
			if err != nil || before == nil {
				t.Fatalf("GetQueue: %v", err)
			}
			if err := queue.SkipToSong("guild1", before.SongAt(2).ID()); err != nil {
				t.Fatal(err)
			}

			player.HookAdvanceAfterSong("guild1", before.SongAt(0))

			want := []int{before.SongAt(2).ID(), before.SongAt(3).ID()}
			if got := queuetest.SongIDs(t, "guild1"); slices.Equal(got, want) == false {
				t.Errorf("song IDs = %v, want %v", got, want)
			}
		})
	}
}

func TestAdvanceAfterSongDropsLive(t *testing.T) {
	setupPlayerDB(t, "guild1", 3)
	if err := queue.SetRepeatMode("guild1", queue.RepeatAll); err != nil {
		t.Fatalf("Failed to set RepeatAll: %v", err)
	}
	before, err := queue.GetQueue("guild1", true)
	if err != nil || before == nil {
		t.Fatalf("GetQueue: %v", err)
	}
	live := before.SongAt(0)
	*live.HookIsLive() = true

	player.HookAdvanceAfterSong("guild1", live)

	after, err := queue.GetQueue("guild1", true)
	if err != nil || after == nil {
		t.Fatalf("GetQueue: %v", err)
	}
	got := make([]int, 0, after.SongCount())
	for _, song := range after.Songs() {
		got = append(got, song.ID())
	}
	if want := []int{before.SongAt(1).ID(), before.SongAt(2).ID()}; slices.Equal(got, want) == false {
		t.Errorf("song IDs = %v, want %v", got, want)
	}
}
