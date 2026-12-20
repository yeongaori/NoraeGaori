package vote_test

import (
	"testing"

	"noraegaori/internal/vote"
)

func newTestVoteSession() *vote.Session {
	return vote.HookCreateSession("g1", vote.KindSkip, "Skip", "⏭", "voice1", 3)
}

func presentVoter(userID string) vote.HookVoter {
	return *vote.HookCreateVoter(vote.HookVoterFields{UserID: userID, CountsFor: true})
}

func adderVoter(userID string, present bool) vote.HookVoter {
	return *vote.HookCreateVoter(vote.HookVoterFields{UserID: userID, CountsFor: present, IsAdder: true})
}

func TestCastVoteCountsPresent(t *testing.T) {
	vs := newTestVoteSession()

	if vs.HookCastVote(presentVoter("u1")) == false {
		t.Error("the first vote from u1 changed nothing")
	}
	if vs.HookCastVote(presentVoter("u1")) == true {
		t.Error("a repeated vote from u1 reported a change")
	}
	if vs.HookCastVote(presentVoter("u2")) == false {
		t.Error("the vote from u2 changed nothing")
	}

	if len(*vs.HookVotes()) != 2 {
		t.Errorf("counted %d votes, want 2", len(*vs.HookVotes()))
	}
	if len(*vs.HookAdderVotes()) != 0 {
		t.Errorf("counted %d adder votes, want 0", len(*vs.HookAdderVotes()))
	}
}

func TestCastVoteAbsentAdders(t *testing.T) {
	vs := newTestVoteSession()

	if vs.HookCastVote(adderVoter("absent", false)) == false {
		t.Fatal("the absent adder's vote changed nothing")
	}

	if len(*vs.HookVotes()) != 0 {
		t.Errorf("the absent adder raised the vote count to %d, want 0", len(*vs.HookVotes()))
	}
	if len(*vs.HookAdderVotes()) != 1 {
		t.Errorf("counted %d adder votes, want 1", len(*vs.HookAdderVotes()))
	}
}

func TestCastVotePresentAdders(t *testing.T) {
	vs := newTestVoteSession()

	vs.HookCastVote(adderVoter("present", true))

	if len(*vs.HookVotes()) != 1 || len(*vs.HookAdderVotes()) != 1 {
		t.Errorf("votes=%d adderVotes=%d, want 1 and 1", len(*vs.HookVotes()), len(*vs.HookAdderVotes()))
	}
}

func TestWithdrawVoteClearsBothSets(t *testing.T) {
	vs := newTestVoteSession()
	vs.HookCastVote(adderVoter("u1", true))
	vs.HookCastVote(presentVoter("u2"))

	if vs.HookWithdrawVote(*vote.HookCreateVoter(vote.HookVoterFields{UserID: "u3"})) == true {
		t.Error("withdrawing a vote that was never cast reported a change")
	}
	if vs.HookWithdrawVote(*vote.HookCreateVoter(vote.HookVoterFields{UserID: "u1"})) == false {
		t.Error("withdrawing u1 reported no change")
	}

	if len(*vs.HookVotes()) != 1 || len(*vs.HookAdderVotes()) != 0 {
		t.Errorf("votes=%d adderVotes=%d after withdrawal, want 1 and 0", len(*vs.HookVotes()), len(*vs.HookAdderVotes()))
	}
	if vs.HookWithdrawVote(*vote.HookCreateVoter(vote.HookVoterFields{UserID: "u1"})) == true {
		t.Error("withdrawing u1 twice reported a change")
	}
}

func TestProgressPassesOnVotes(t *testing.T) {
	vs := newTestVoteSession()
	vs.HookCastVote(presentVoter("u1"))
	vs.HookCastVote(presentVoter("u2"))

	progress := vs.HookProgress(*vote.HookCreateRequirement(vote.HookRequirementFields{Required: 2}))
	if *progress.HookPassed() == false {
		t.Error("two of two votes did not pass")
	}
	if *progress.HookByAdderConsent() == true {
		t.Error("a pass by votes was attributed to adder consent")
	}
}

func TestProgressPassesOnConsent(t *testing.T) {
	vs := newTestVoteSession()
	vs.HookCastVote(adderVoter("owner", true))

	progress := vs.HookProgress(*vote.HookCreateRequirement(vote.HookRequirementFields{Required: 3, Adders: []string{"owner"}}))

	if *progress.HookPassed() == false {
		t.Error("the only requester agreeing did not pass the vote")
	}
	if *progress.HookByAdderConsent() == false {
		t.Error("the pass was not attributed to adder consent")
	}
	if *progress.HookAdderVotes() != 1 || *progress.HookAdderTotal() != 1 {
		t.Errorf("adder counter = %d/%d, want 1/1", *progress.HookAdderVotes(), *progress.HookAdderTotal())
	}
}

func TestProgressWaitsForEveryAdder(t *testing.T) {
	vs := newTestVoteSession()
	vs.HookCastVote(adderVoter("ownerA", true))

	progress := vs.HookProgress(*vote.HookCreateRequirement(vote.HookRequirementFields{Required: 4, Adders: []string{"ownerA", "ownerB"}}))

	if *progress.HookPassed() == true {
		t.Error("the vote passed with only one of two requesters agreeing")
	}
	if *progress.HookAdderVotes() != 1 || *progress.HookAdderTotal() != 2 {
		t.Errorf("adder counter = %d/%d, want 1/2", *progress.HookAdderVotes(), *progress.HookAdderTotal())
	}
}

func TestProgressEmptyAdderSet(t *testing.T) {
	vs := newTestVoteSession()
	vs.HookCastVote(presentVoter("u1"))

	progress := vs.HookProgress(*vote.HookCreateRequirement(vote.HookRequirementFields{Required: 3}))

	if *progress.HookPassed() == true {
		t.Error("an empty adder set passed the vote vacuously")
	}
}

func TestProgressCurrentAdders(t *testing.T) {
	vs := newTestVoteSession()
	vs.HookCastVote(adderVoter("formerOwner", true))

	progress := vs.HookProgress(*vote.HookCreateRequirement(vote.HookRequirementFields{Required: 3, Adders: []string{"newOwner"}}))

	if *progress.HookAdderVotes() != 0 {
		t.Errorf("adder votes = %d, want 0 for a requester no longer affected", *progress.HookAdderVotes())
	}
	if *progress.HookPassed() == true {
		t.Error("a stale adder vote passed the vote")
	}
}

func TestEndWithKeepsFirstReason(t *testing.T) {
	vs := newTestVoteSession()

	vs.HookEndWith(vote.HookEndSuperseded)
	vs.HookEndWith(vote.HookEndExpired)

	if reason := <-*vs.HookDone(); reason != vote.HookEndSuperseded {
		t.Errorf("done delivered %v, want the first reason %v", reason, vote.HookEndSuperseded)
	}

	select {
	case reason := <-*vs.HookDone():
		t.Errorf("done delivered a second reason %v, want nothing", reason)
	default:
	}
}

func TestMessageURL(t *testing.T) {
	want := "https://discord.com/channels/g1/c1/m1"
	if got := vote.HookMessageURL("g1", "c1", "m1"); got != want {
		t.Errorf("messageURL = %q, want %q", got, want)
	}
}
