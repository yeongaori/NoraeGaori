package vote_test

import (
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/messages"
	"noraegaori/internal/vote"
	"noraegaori/tests/testutil/discordtest"
)

const originalReplyPath = "/webhooks/app/token/messages/@original"

func startInteraction(guildID string) *discordgo.InteractionCreate {
	return &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:      discordtest.InteractionID,
			AppID:   discordtest.InteractionAppID,
			Token:   discordtest.InteractionToken,
			Type:    discordgo.InteractionApplicationCommand,
			GuildID: guildID,
			Member:  &discordgo.Member{User: &discordgo.User{ID: "voter"}},
		},
	}
}

func startRequest() *vote.Request {
	return &vote.Request{Kind: vote.KindSkip, Title: "Skip vote", Description: "Skip the song?", Emoji: "⏭", VoiceChannelID: "voice1", RequiredVotes: 2}
}

func waitUntil(t *testing.T, condition func() bool, failure string) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for condition() == false {
		if time.Now().After(deadline) == true {
			t.Fatal(failure)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (v *voteStubs) addedMessages() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.added...)
}

func requestPaths(sent []discordtest.Request) []string {
	paths := make([]string, 0, len(sent))
	for index := range sent {
		paths = append(paths, sent[index].Method+" "+sent[index].Path)
	}
	return paths
}

func TestStartPostsVote(t *testing.T) {
	const guildID = "start-guild"
	stubs := stubVoteEffects(t)
	session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

	if err := vote.Start(session, startInteraction(guildID), startRequest()); err != nil {
		t.Fatalf("Start returned %v", err)
	}

	sent := requests()
	want := []string{http.MethodPatch + " " + originalReplyPath, http.MethodGet + " " + originalReplyPath}
	if got := requestPaths(sent); slices.Equal(got, want) == false {
		t.Fatalf("sent %v, want %v", got, want)
	}
	if body := string(sent[0].RawBody); strings.Contains(body, `"value":"1/2"`) == false || strings.Contains(body, "Skip the song?") == false {
		t.Errorf("the progress embed %s does not show the requester's vote as 1/2", body)
	}
	if snapshot, isLive := (*vote.HookActiveVotes).HookSnapshotOf(guildID, vote.KindSkip); isLive == false || *snapshot.HookMessageID() != "333" {
		t.Errorf("vote snapshot = (%+v, %v), want a live vote on message 333", snapshot, isLive)
	}
	waitUntil(t, func() bool { return slices.Contains(stubs.addedMessages(), "333") }, "the vote prompt reaction was never added")

	(*vote.HookActiveVotes).HookCancel(guildID, vote.HookEndCancelled, vote.KindSkip)
	waitUntil(t, func() bool { return slices.Contains(stubs.clearedMessages(), "333") }, "the vote did not finish after being cancelled")
}

func TestStartCountsListeners(t *testing.T) {
	const guildID = "start-listeners"
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"voter", "absentOwner"})
	session, _ := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
	discordtest.AddGuild(t, session, guildID,
		discordtest.VoiceState(guildID, "voter", "voice1", false),
		discordtest.VoiceState(guildID, "u2", "voice1", false),
		discordtest.VoiceState(guildID, "u3", "voice1", false),
	)

	var passes atomic.Int32
	request := startRequest()
	request.OnPassed = func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) }

	if err := vote.Start(session, startInteraction(guildID), request); err != nil {
		t.Fatalf("Start returned %v", err)
	}

	if passes.Load() != 1 {
		t.Errorf("onPassed ran %d times, want 1 once the only requester in the channel started the vote", passes.Load())
	}
	waitUntil(t, func() bool { return slices.Contains(stubs.clearedMessages(), "333") }, "the vote did not finish after passing")
}

func TestStartRefusesSecondVote(t *testing.T) {
	const guildID = "start-busy-guild"
	stubVoteEffects(t)
	liveVote(t, guildID, vote.KindSkip)
	session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

	if err := vote.Start(session, startInteraction(guildID), startRequest()); err != nil {
		t.Fatalf("Start returned %v", err)
	}

	sent := requests()
	if len(sent) != 1 || sent[0].Method != http.MethodPatch || sent[0].Path != originalReplyPath {
		t.Fatalf("sent %v, want one edit of the original reply", requestPaths(sent))
	}
	body := string(sent[0].RawBody)
	for _, want := range []string{messages.T(guildID).Votes.InProgress, vote.HookMessageURL(guildID, "chan-"+guildID, "msg-"+guildID)} {
		if strings.Contains(body, want) == false {
			t.Errorf("the in-progress reply %s does not contain %q", body, want)
		}
	}
	if snapshot, isLive := (*vote.HookActiveVotes).HookSnapshotOf(guildID, vote.KindSkip); isLive == false || *snapshot.HookMessageID() != "msg-"+guildID {
		t.Errorf("the running vote was replaced: %+v", snapshot)
	}
}

func TestStartReleasesLostVote(t *testing.T) {
	const guildID = "start-lost-guild"
	stubVoteEffects(t)
	session, requests := discordtest.StubAPI(t, func(r *http.Request) int {
		if r.Method == http.MethodGet {
			return http.StatusNotFound
		}
		return http.StatusOK
	})

	if err := vote.Start(session, startInteraction(guildID), startRequest()); err != nil {
		t.Fatalf("Start returned %v", err)
	}

	sent := requests()
	if len(sent) != 3 || strings.Contains(string(sent[2].RawBody), messages.T(guildID).Errors.CommandExecutionError) == false {
		t.Errorf("sent %v, want the progress, the failed lookup and an error reply", requestPaths(sent))
	}
	if _, isLive := (*vote.HookActiveVotes).HookSnapshotOf(guildID, vote.KindSkip); isLive == true {
		t.Error("the vote stayed claimed after its message could not be found")
	}
}

func TestStartFetchesMissingMembers(t *testing.T) {
	const guildID = "fetch-guild"
	session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
	session.State.User = &discordgo.User{ID: "bot"}
	discordtest.AddGuild(t, session, guildID,
		&discordgo.VoiceState{GuildID: guildID, UserID: "uncached1", ChannelID: "voice1"},
		&discordgo.VoiceState{GuildID: guildID, UserID: "uncached2", ChannelID: "voice1"},
		&discordgo.VoiceState{GuildID: guildID, UserID: "uncached3", ChannelID: "voice1"},
	)

	required, err := vote.RequiredInChannel(session, guildID, "voice1", vote.ResolveWithFetch)
	if err != nil || required != 2 {
		t.Fatalf("RequiredInChannel = (%d, %v), want 2 votes from 3 fetched listeners", required, err)
	}

	sent := requests()
	paths := make([]string, 0, len(sent))
	for index := range sent {
		paths = append(paths, sent[index].Path)
	}
	slices.Sort(paths)
	want := []string{"/guilds/" + guildID + "/members/uncached1", "/guilds/" + guildID + "/members/uncached2", "/guilds/" + guildID + "/members/uncached3"}
	if slices.Equal(paths, want) == false {
		t.Errorf("sent %v, want one member lookup per listener", paths)
	}
	if _, err := session.State.Member(guildID, "fetched"); err != nil {
		t.Errorf("the fetched member was not cached: %v", err)
	}
}
