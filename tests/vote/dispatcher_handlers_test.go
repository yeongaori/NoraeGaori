package vote_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bwmarrin/discordgo"

	"noraegaori/internal/vote"
	"noraegaori/tests/testutil/discordtest"
)

func votingSession(t *testing.T, guildID string, listeners ...string) *discordgo.Session {
	t.Helper()

	states := make([]*discordgo.VoiceState, 0, len(listeners))
	for _, userID := range listeners {
		states = append(states, discordtest.VoiceState(guildID, userID, "voice1", false))
	}

	return discordtest.SessionWithGuild(t, "bot", guildID, states, nil)
}

func votingVote(t *testing.T, guildID string, requiredVotes int, onPassed func(*discordgo.Session, *vote.Session, vote.Progress)) *vote.Session {
	t.Helper()

	session := vote.HookCreateSession(guildID, vote.KindSkip, "Skip", "⏭", "voice1", requiredVotes)
	*session.HookOnPassed() = onPassed
	if _, claimed := (*vote.HookActiveVotes).HookClaim(session); claimed == false {
		t.Fatalf("failed to seed a vote for guild %s", guildID)
	}
	if (*vote.HookActiveVotes).HookAttachMessage(session, "msg-"+guildID, "chan-"+guildID) == false {
		t.Fatalf("failed to attach a message for guild %s", guildID)
	}
	t.Cleanup(func() { (*vote.HookActiveVotes).HookRelease(session) })
	return session
}

func TestOnVoteReactionAddIneligible(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "dispatch-ineligible", "u1", "u2", "u3")
	voteSession := votingVote(t, "dispatch-ineligible", 2, nil)

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-ineligible", "outsider", *voteSession.HookMessageID(), "⏭"))

	stubs.mu.Lock()
	defer stubs.mu.Unlock()
	if len(stubs.removed) != 1 || stubs.removed[0] != "outsider" {
		t.Errorf("removed reactions = %v, want the outsider's reaction pulled", stubs.removed)
	}
	if len(stubs.edits) != 0 {
		t.Errorf("got %d edits, want none for a rejected reaction", len(stubs.edits))
	}
	if len(*voteSession.HookVotes()) != 0 {
		t.Errorf("progress = %d, want the ineligible vote uncounted", len(*voteSession.HookVotes()))
	}
}

func TestOnVoteReactionAddProgress(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "dispatch-progress", "u1", "u2", "u3")

	passed := false
	voteSession := votingVote(t, "dispatch-progress", 2, func(*discordgo.Session, *vote.Session, vote.Progress) { passed = true })

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-progress", "u1", *voteSession.HookMessageID(), "⏭"))

	if passed == true {
		t.Error("onPassed ran before enough votes were cast")
	}

	edits := stubs.snapshotEdits()
	if len(edits) != 1 {
		t.Fatalf("got %d edits, want one progress render", len(edits))
	}
	if field := edits[0].embed.Fields[0].Value; field != "1/2" {
		t.Errorf("progress field = %q, want 1/2", field)
	}
}

func TestOnVoteReactionAddPasses(t *testing.T) {
	stubVoteEffects(t)
	discord := votingSession(t, "dispatch-pass", "u1", "u2", "u3")

	var passes atomic.Int32
	var seen vote.Progress
	voteSession := votingVote(t, "dispatch-pass", 2, func(_ *discordgo.Session, _ *vote.Session, progress vote.Progress) {
		passes.Add(1)
		seen = progress
	})

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-pass", "u1", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-pass", "u2", *voteSession.HookMessageID(), "⏭"))

	if passes.Load() != 1 {
		t.Fatalf("onPassed ran %d times, want exactly 1", passes.Load())
	}
	if *seen.HookPassed() == false || *seen.HookCurrent() != 2 || *seen.HookRequired() != 2 {
		t.Errorf("passing progress = %+v, want 2 of 2 passed", seen)
	}
	if reason := <-*voteSession.HookDone(); reason != vote.HookEndPassed {
		t.Errorf("done delivered %v, want endPassed", reason)
	}
	if _, live := (*vote.HookActiveVotes).HookSnapshotOf("dispatch-pass", vote.KindSkip); live == true {
		t.Error("the passed vote is still registered")
	}
	if (*vote.HookActiveVotes).HookSessionForMessage(*voteSession.HookMessageID()) != nil {
		t.Error("the passed vote is still indexed by message")
	}
}

func TestOnVoteReactionAddConcurrent(t *testing.T) {
	stubVoteEffects(t)
	discord := votingSession(t, "dispatch-race", "u1", "u2", "u3", "u4")

	var passes atomic.Int32
	voteSession := votingVote(t, "dispatch-race", 2, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })

	var wg sync.WaitGroup
	for _, userID := range []string{"u1", "u2", "u3", "u4"} {
		wg.Add(1)
		go func(userID string) {
			defer wg.Done()
			vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-race", userID, *voteSession.HookMessageID(), "⏭"))
		}(userID)
	}
	wg.Wait()

	if passes.Load() != 1 {
		t.Errorf("onPassed ran %d times under concurrent reactions, want exactly 1", passes.Load())
	}
}

func TestOnVoteReactionAddRepeat(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "dispatch-repeat", "u1", "u2", "u3")
	voteSession := votingVote(t, "dispatch-repeat", 3, nil)

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-repeat", "u1", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-repeat", "u1", *voteSession.HookMessageID(), "⏭"))

	if edits := stubs.snapshotEdits(); len(edits) != 1 {
		t.Errorf("got %d edits, want one because the repeat vote changes nothing", len(edits))
	}
}

func TestOnVoteReactionRemoveRenders(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "dispatch-withdraw", "u1", "u2", "u3", "u4", "u5")
	voteSession := votingVote(t, "dispatch-withdraw", 3, nil)

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-withdraw", "u1", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-withdraw", "u2", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionRemove(discord, discordtest.ReactionRemove("dispatch-withdraw", "u2", *voteSession.HookMessageID(), "⏭"))

	edits := stubs.snapshotEdits()
	if len(edits) != 3 {
		t.Fatalf("got %d edits, want three renders", len(edits))
	}
	if field := edits[2].embed.Fields[0].Value; field != "1/3" {
		t.Errorf("post-withdrawal field = %q, want 1/3", field)
	}
}

func TestOnVoteReactionRemoveIgnores(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "dispatch-nonvoter", "u1", "u2", "u3")
	voteSession := votingVote(t, "dispatch-nonvoter", 2, nil)

	vote.HookOnVoteReactionRemove(discord, discordtest.ReactionRemove("dispatch-nonvoter", "u1", *voteSession.HookMessageID(), "⏭"))

	if edits := stubs.snapshotEdits(); len(edits) != 0 {
		t.Errorf("got %d edits, want none for a withdrawal that changes nothing", len(edits))
	}
}

func TestOnVoteReactionAddEmpties(t *testing.T) {
	stubVoteEffects(t)
	discord := votingSession(t, "dispatch-shrink", "u1")

	var passes atomic.Int32
	var seen vote.Progress
	voteSession := votingVote(t, "dispatch-shrink", 3, func(_ *discordgo.Session, _ *vote.Session, progress vote.Progress) {
		passes.Add(1)
		seen = progress
	})

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-shrink", "u1", *voteSession.HookMessageID(), "⏭"))

	if passes.Load() != 1 {
		t.Fatalf("onPassed ran %d times, want 1 once the recomputed requirement dropped to 1", passes.Load())
	}
	if *seen.HookRequired() != 1 {
		t.Errorf("passing progress required = %d, want the recomputed 1 rather than the seeded 3", *seen.HookRequired())
	}
}

func TestOnVoteReactionAddConsent(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"absentOwner"})

	discord := votingSession(t, "dispatch-consent", "u1", "u2", "u3")

	var passes atomic.Int32
	voteSession := votingVote(t, "dispatch-consent", 2, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-consent", "absentOwner", *voteSession.HookMessageID(), "⏭"))

	if passes.Load() != 0 {
		t.Fatalf("onPassed ran %d times, want 0 while the only requester is outside the channel", passes.Load())
	}
	edits := stubs.snapshotEdits()
	if len(edits) != 1 {
		t.Fatalf("got %d edits, want one progress render", len(edits))
	}
	if fields := len(edits[0].embed.Fields); fields != 1 {
		t.Errorf("progress fields = %d, want only the vote count while no requester is in the channel", fields)
	}
}

func TestOnVoteReactionAddAbsent(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"absentOwner"})

	discord := votingSession(t, "dispatch-outsider", "u1", "u2")
	voteSession := votingVote(t, "dispatch-outsider", 2, nil)

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-outsider", "randomAbsentee", *voteSession.HookMessageID(), "⏭"))

	stubs.mu.Lock()
	defer stubs.mu.Unlock()
	if len(stubs.removed) != 1 || stubs.removed[0] != "randomAbsentee" {
		t.Errorf("removed = %v, want the absent non-requester's reaction pulled", stubs.removed)
	}
}

func TestOnVoteReactionAddAllAdders(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"ownerA", "ownerB"})

	discord := votingSession(t, "dispatch-two-owners", "u1", "u2", "u3", "u4", "u5", "ownerA", "ownerB")

	var passes atomic.Int32
	voteSession := votingVote(t, "dispatch-two-owners", 3, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-two-owners", "ownerA", *voteSession.HookMessageID(), "⏭"))
	if passes.Load() != 0 {
		t.Fatal("the vote passed with only one of two requesters consenting")
	}

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-two-owners", "ownerB", *voteSession.HookMessageID(), "⏭"))
	if passes.Load() != 1 {
		t.Errorf("onPassed ran %d times after both requesters consented, want 1", passes.Load())
	}
}

func TestOnVoteReactionRemoveConsent(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"ownerA", "ownerB"})

	discord := votingSession(t, "dispatch-withdraw-consent", "u1", "u2", "u3", "u4", "u5", "ownerA", "ownerB")

	var passes atomic.Int32
	voteSession := votingVote(t, "dispatch-withdraw-consent", 3, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-withdraw-consent", "ownerA", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionRemove(discord, discordtest.ReactionRemove("dispatch-withdraw-consent", "ownerA", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-withdraw-consent", "ownerB", *voteSession.HookMessageID(), "⏭"))

	if passes.Load() != 0 {
		t.Error("the vote passed even though a requester withdrew their consent")
	}
	if len(*voteSession.HookAdderVotes()) != 1 {
		t.Errorf("adder votes = %d, want only ownerB", len(*voteSession.HookAdderVotes()))
	}
}

func TestOnVoteReactionAddPresent(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"u2"})

	discord := votingSession(t, "dispatch-present-owner", "u1", "u2", "u3", "u4", "u5")

	var seen vote.Progress
	voteSession := votingVote(t, "dispatch-present-owner", 3, func(_ *discordgo.Session, _ *vote.Session, progress vote.Progress) {
		seen = progress
	})

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("dispatch-present-owner", "u2", *voteSession.HookMessageID(), "⏭"))

	if *seen.HookCurrent() != 1 {
		t.Errorf("vote count = %d, want 1 because the requester is in the channel", *seen.HookCurrent())
	}
	if *seen.HookByAdderConsent() == false {
		t.Error("the present requester's consent did not pass the vote")
	}
}

func moveListener(t *testing.T, session *discordgo.Session, guildID, userID, from, to string) {
	t.Helper()

	update := &discordgo.VoiceStateUpdate{
		VoiceState:   discordtest.VoiceState(guildID, userID, to, false),
		BeforeUpdate: discordtest.VoiceState(guildID, userID, from, false),
	}
	session.StateEnabled = true
	if err := session.State.OnInterface(session, update); err != nil {
		t.Fatalf("failed to move %s from %q to %q: %v", userID, from, to, err)
	}
	vote.HookOnVoteVoiceStateUpdate(session, update)
}

func TestOnVoteVoiceStateUpdatePasses(t *testing.T) {
	stubVoteEffects(t)
	discord := votingSession(t, "voice-passes", "u1", "u2", "u3", "u4", "u5")

	var passes atomic.Int32
	voteSession := votingVote(t, "voice-passes", 3, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-passes", "u1", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-passes", "u2", *voteSession.HookMessageID(), "⏭"))
	if passes.Load() != 0 {
		t.Fatal("onPassed ran before enough votes were cast")
	}

	moveListener(t, discord, "voice-passes", "u5", "voice1", "")

	if passes.Load() != 1 {
		t.Errorf("onPassed ran %d times, want exactly 1", passes.Load())
	}
}

func TestOnVoteVoiceStateUpdateVoterLeaves(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "voice-voter-leaves", "u1", "u2", "u3")

	var passes atomic.Int32
	voteSession := votingVote(t, "voice-voter-leaves", 2, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-voter-leaves", "u1", *voteSession.HookMessageID(), "⏭"))
	moveListener(t, discord, "voice-voter-leaves", "u1", "voice1", "")

	if passes.Load() != 0 {
		t.Fatal("onPassed ran before enough votes were cast")
	}
	edits := stubs.snapshotEdits()
	if len(edits) == 0 {
		t.Fatalf("got %d edits, want one progress render", len(edits))
	}
	if got := edits[len(edits)-1].embed.Fields[0].Value; got != "0/1" {
		t.Errorf("progress field = %q, want %q", got, "0/1")
	}
}

func TestOnVoteVoiceStateUpdateRejoin(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "voice-rejoin", "u1", "u2", "u3")
	voteSession := votingVote(t, "voice-rejoin", 2, nil)

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-rejoin", "u1", *voteSession.HookMessageID(), "⏭"))
	moveListener(t, discord, "voice-rejoin", "u1", "voice1", "")
	moveListener(t, discord, "voice-rejoin", "u1", "", "voice1")

	edits := stubs.snapshotEdits()
	if len(edits) == 0 {
		t.Fatalf("got %d edits, want one progress render", len(edits))
	}
	if got := edits[len(edits)-1].embed.Fields[0].Value; got != "1/2" {
		t.Errorf("progress field = %q, want %q", got, "1/2")
	}
}

func TestOnVoteVoiceStateUpdateAdderLeaves(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"ownerA", "ownerB"})
	discord := votingSession(t, "voice-adder-leaves", "u1", "u2", "u3", "ownerA", "ownerB")

	var passes atomic.Int32
	var seen vote.Progress
	voteSession := votingVote(t, "voice-adder-leaves", 3, func(_ *discordgo.Session, _ *vote.Session, progress vote.Progress) {
		passes.Add(1)
		seen = progress
	})

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-adder-leaves", "ownerA", *voteSession.HookMessageID(), "⏭"))
	moveListener(t, discord, "voice-adder-leaves", "ownerB", "voice1", "")

	if passes.Load() != 1 {
		t.Fatalf("onPassed ran %d times, want exactly 1", passes.Load())
	}
	if *seen.HookByAdderConsent() == false {
		t.Error("the pass was not attributed to requester consent")
	}
}

func TestOnVoteVoiceStateUpdateAdderJoins(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"absentOwner"})
	discord := votingSession(t, "voice-adder-joins", "u1", "u2", "u3")

	var passes atomic.Int32
	voteSession := votingVote(t, "voice-adder-joins", 2, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-adder-joins", "absentOwner", *voteSession.HookMessageID(), "⏭"))
	if passes.Load() != 0 {
		t.Fatalf("onPassed ran %d times, want 0 while the only requester is outside the channel", passes.Load())
	}

	moveListener(t, discord, "voice-adder-joins", "absentOwner", "", "voice1")

	if passes.Load() != 1 {
		t.Errorf("onPassed ran %d times, want exactly 1", passes.Load())
	}
}

func TestOnVoteVoiceStateUpdateAdderVotes(t *testing.T) {
	stubs := stubVoteEffects(t)
	stubs.useAdders([]string{"ownerA", "ownerB"})
	discord := votingSession(t, "voice-adder-votes", "u1", "u2", "ownerB")

	var passes atomic.Int32
	var seen vote.Progress
	voteSession := votingVote(t, "voice-adder-votes", 2, func(_ *discordgo.Session, _ *vote.Session, progress vote.Progress) {
		passes.Add(1)
		seen = progress
	})

	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-adder-votes", "ownerA", *voteSession.HookMessageID(), "⏭"))
	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-adder-votes", "u1", *voteSession.HookMessageID(), "⏭"))
	if passes.Load() != 0 {
		t.Fatal("onPassed ran before enough votes were cast")
	}

	moveListener(t, discord, "voice-adder-votes", "ownerA", "", "voice1")

	if passes.Load() != 1 {
		t.Fatalf("onPassed ran %d times, want exactly 1", passes.Load())
	}
	if *seen.HookCurrent() != 2 {
		t.Errorf("vote count = %d, want 2 once the requester joined", *seen.HookCurrent())
	}
}

func TestOnVoteVoiceStateUpdateOtherChannel(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "voice-other-channel", "u1", "u2", "u3")
	votingVote(t, "voice-other-channel", 2, nil)

	moveListener(t, discord, "voice-other-channel", "u4", "", "voice2")
	moveListener(t, discord, "voice-other-channel", "u4", "voice2", "")

	if edits := stubs.snapshotEdits(); len(edits) != 0 {
		t.Errorf("got %d edits, want none for a change in another channel", len(edits))
	}
}

func TestOnVoteVoiceStateUpdateMute(t *testing.T) {
	stubs := stubVoteEffects(t)
	discord := votingSession(t, "voice-mute", "u1", "u2", "u3")
	votingVote(t, "voice-mute", 2, nil)

	moveListener(t, discord, "voice-mute", "u1", "voice1", "voice1")

	if edits := stubs.snapshotEdits(); len(edits) != 0 {
		t.Errorf("got %d edits, want none for a mute in the same channel", len(edits))
	}
}

func TestOnVoteVoiceStateUpdateUnattached(t *testing.T) {
	stubVoteEffects(t)
	discord := votingSession(t, "voice-unattached", "u1", "u2", "u3")

	var passes atomic.Int32
	session := vote.HookCreateSession("voice-unattached", vote.KindSkip, "Skip", "⏭", "voice1", 2)
	*session.HookOnPassed() = func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) }
	session.HookCastVote(presentVoter("u1"))
	if _, claimed := (*vote.HookActiveVotes).HookClaim(session); claimed == false {
		t.Fatalf("failed to seed a vote for guild %s", "voice-unattached")
	}
	t.Cleanup(func() { (*vote.HookActiveVotes).HookRelease(session) })

	moveListener(t, discord, "voice-unattached", "u3", "voice1", "")

	if passes.Load() != 0 {
		t.Errorf("onPassed ran %d times, want 0 before the vote message is attached", passes.Load())
	}
}

func TestOnVoteVoiceStateUpdateConcurrent(t *testing.T) {
	stubVoteEffects(t)
	discord := votingSession(t, "voice-concurrent", "u1", "u2", "u3")

	var passes atomic.Int32
	voteSession := votingVote(t, "voice-concurrent", 2, func(*discordgo.Session, *vote.Session, vote.Progress) { passes.Add(1) })
	vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-concurrent", "u1", *voteSession.HookMessageID(), "⏭"))

	update := &discordgo.VoiceStateUpdate{
		VoiceState:   discordtest.VoiceState("voice-concurrent", "u3", "", false),
		BeforeUpdate: discordtest.VoiceState("voice-concurrent", "u3", "voice1", false),
	}
	discord.StateEnabled = true
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		vote.HookOnVoteReactionAdd(discord, discordtest.ReactionAdd("voice-concurrent", "u2", *voteSession.HookMessageID(), "⏭"))
	}()
	go func() {
		defer wg.Done()
		_ = discord.State.OnInterface(discord, update)
		vote.HookOnVoteVoiceStateUpdate(discord, update)
	}()
	wg.Wait()

	if passes.Load() != 1 {
		t.Errorf("onPassed ran %d times, want exactly 1", passes.Load())
	}
}
