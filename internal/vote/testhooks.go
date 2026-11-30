//go:build testhooks

package vote

import "github.com/bwmarrin/discordgo"

const HookResolveFromCache = resolveFromCache
const HookEndCancelled = endCancelled
const HookEndExpired = endExpired
const HookEndPassed = endPassed
const HookEndQueueEnded = endQueueEnded
const HookEndSuperseded = endSuperseded

type HookMemberResolution = memberResolution
type HookVoter = voter
type HookEndReason = endReason
type HookRequirement = requirement

type HookProgressFields struct {
	Current        int
	Required       int
	AdderVotes     int
	AdderTotal     int
	Passed         bool
	ByAdderConsent bool
}

type HookVoterFields struct {
	UserID    string
	CountsFor bool
	IsAdder   bool
}

type HookRequirementFields struct {
	Required int
	Adders   []string
}

var HookActiveVotes = &activeVotes
var HookAddersFor = &addersFor
var HookAwaitVoteOutcome = awaitVoteOutcome
var HookClassifyVoter = classifyVoter
var HookCurrentThreshold = currentThreshold
var HookEditVoteMessage = &editVoteMessage
var HookEndedBeforeAttach = endedBeforeAttach
var HookEveryAdderVoted = everyAdderVoted
var HookIsAdder = isAdder
var HookCreateRegistry = createRegistry
var HookCreateSession = createSession
var HookOnVoteReactionAdd = onVoteReactionAdd
var HookOnVoteVoiceStateUpdate = onVoteVoiceStateUpdate
var HookOnVoteReactionRemove = onVoteReactionRemove
var HookRenderVoteEnded = renderVoteEnded
var HookEndDescription = endDescription
var HookExpirationTime = &expirationTime
var HookSessionForReaction = sessionForReaction
var HookMessageURL = messageURL
var HookProgressEmbed = progressEmbed

func HookCreateProgress(fields HookProgressFields) *Progress {
	return &Progress{
		current:        fields.Current,
		required:       fields.Required,
		adderVotes:     fields.AdderVotes,
		adderTotal:     fields.AdderTotal,
		passed:         fields.Passed,
		byAdderConsent: fields.ByAdderConsent,
	}
}

func HookCreateVoter(fields HookVoterFields) *voter {
	return &voter{userID: fields.UserID, countsFor: fields.CountsFor, isAdder: fields.IsAdder}
}

func HookCreateRequirement(fields HookRequirementFields) *requirement {
	return &requirement{required: fields.Required, adders: fields.Adders}
}

func (vs *Session) HookAdderVotes() *map[string]struct{} {
	return &vs.adderVotes
}

func (vs *Session) HookChannelID() *string {
	return &vs.channelID
}

func (vs *Session) HookDone() *chan endReason {
	return &vs.done
}

func (vs *Session) HookKind() *Kind {
	return &vs.kind
}

func (vs *Session) HookMessageID() *string {
	return &vs.messageID
}

func (vs *Session) HookOnPassed() *func(s *discordgo.Session, session *Session, progress Progress) {
	return &vs.onPassed
}

func (vs *Session) HookResolved() *bool {
	return &vs.resolved
}

func (vs *Session) HookTarget() *Target {
	return &vs.target
}

func (vs *Session) HookVotes() *map[string]struct{} {
	return &vs.votes
}

func (vs *Session) HookCastVote(voter voter) bool {
	return vs.castVote(voter)
}

func (vs *Session) HookEndWith(reason endReason) {
	vs.endWith(reason)
}

func (vs *Session) HookProgress(threshold requirement) Progress {
	return vs.progress(threshold)
}

func (vs *Session) HookWithdrawVote(voter voter) bool {
	return vs.withdrawVote(voter)
}

func (t *Progress) HookAdderTotal() *int {
	return &t.adderTotal
}

func (t *Progress) HookAdderVotes() *int {
	return &t.adderVotes
}

func (t *Progress) HookByAdderConsent() *bool {
	return &t.byAdderConsent
}

func (t *Progress) HookCurrent() *int {
	return &t.current
}

func (t *Progress) HookPassed() *bool {
	return &t.passed
}

func (t *Progress) HookRequired() *int {
	return &t.required
}

func (v *voter) HookCountsFor() *bool {
	return &v.countsFor
}

func (v *voter) HookIsAdder() *bool {
	return &v.isAdder
}

func (v *snapshot) HookChannelID() *string {
	return &v.channelID
}

func (v *snapshot) HookMessageID() *string {
	return &v.messageID
}

func (v *requirement) HookRequired() *int {
	return &v.required
}

func (r *registry) HookAttachMessage(session *Session, messageID string, channelID string) bool {
	return r.attachMessage(session, messageID, channelID)
}

func (r *registry) HookCancel(guildID string, reason endReason, kinds ...Kind) {
	r.cancel(guildID, reason, kinds...)
}

func (r *registry) HookClaim(session *Session) (snapshot, bool) {
	return r.claim(session)
}

func (r *registry) HookRecordVote(session *Session, voter voter, threshold requirement) (Progress, bool) {
	return r.recordVote(session, voter, threshold)
}

func (r *registry) HookRelease(session *Session) {
	r.release(session)
}

func (r *registry) HookResolve(session *Session) bool {
	return r.resolve(session)
}

func (r *registry) HookRetractVote(session *Session, voter voter, threshold requirement) (Progress, bool) {
	return r.retractVote(session, voter, threshold)
}

func (r *registry) HookSessionForMessage(messageID string) *Session {
	return r.sessionForMessage(messageID)
}

func (r *registry) HookSnapshotOf(guildID string, kind Kind) (snapshot, bool) {
	return r.snapshotOf(guildID, kind)
}
