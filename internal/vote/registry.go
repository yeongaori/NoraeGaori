package vote

import "sync"

type guildVotes struct {
	mu       sync.RWMutex
	sessions map[Kind]*Session
}

type registry struct {
	mu     sync.RWMutex
	guilds map[string]*guildVotes

	messageMu sync.RWMutex
	byMessage map[string]*Session
}

func createRegistry() *registry {
	return &registry{
		guilds:    make(map[string]*guildVotes),
		byMessage: make(map[string]*Session),
	}
}

var activeVotes = createRegistry()

func (r *registry) guildEntry(guildID string) *guildVotes {
	r.mu.RLock()
	entry := r.guilds[guildID]
	r.mu.RUnlock()

	if entry != nil {
		return entry
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if entry = r.guilds[guildID]; entry != nil {
		return entry
	}

	entry = &guildVotes{sessions: make(map[Kind]*Session)}
	r.guilds[guildID] = entry
	return entry
}

func (r *registry) snapshotOf(guildID string, kind Kind) (snapshot, bool) {
	entry := r.guildEntry(guildID)

	entry.mu.RLock()
	defer entry.mu.RUnlock()

	session := entry.sessions[kind]
	if session == nil {
		return snapshot{}, false
	}
	return session.snapshot(), true
}

func (r *registry) claim(session *Session) (snapshot, bool) {
	entry := r.guildEntry(session.guildID)

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if existing := entry.sessions[session.kind]; existing != nil {
		return existing.snapshot(), false
	}

	entry.sessions[session.kind] = session
	return snapshot{}, true
}

func (r *registry) attachMessage(session *Session, messageID, channelID string) bool {
	entry := r.guildEntry(session.guildID)

	entry.mu.Lock()
	if entry.sessions[session.kind] != session {
		entry.mu.Unlock()
		return false
	}
	session.messageID = messageID
	session.channelID = channelID
	entry.mu.Unlock()

	r.messageMu.Lock()
	r.byMessage[messageID] = session
	r.messageMu.Unlock()
	return true
}

func (r *registry) unindexMessage(messageID string, session *Session) {
	if messageID == "" {
		return
	}

	r.messageMu.Lock()
	defer r.messageMu.Unlock()

	if r.byMessage[messageID] == session {
		delete(r.byMessage, messageID)
	}
}

func (r *registry) sessionForMessage(messageID string) *Session {
	r.messageMu.RLock()
	defer r.messageMu.RUnlock()

	return r.byMessage[messageID]
}

func (r *registry) release(session *Session) {
	entry := r.guildEntry(session.guildID)

	entry.mu.Lock()
	owned := entry.sessions[session.kind] == session
	if owned == true {
		delete(entry.sessions, session.kind)
	}
	messageID := session.messageID
	entry.mu.Unlock()

	if owned == true {
		r.unindexMessage(messageID, session)
	}
}

func (r *registry) resolve(session *Session) bool {
	entry := r.guildEntry(session.guildID)

	entry.mu.Lock()
	if entry.sessions[session.kind] != session {
		entry.mu.Unlock()
		return false
	}
	session.resolved = true
	delete(entry.sessions, session.kind)
	messageID := session.messageID
	entry.mu.Unlock()

	r.unindexMessage(messageID, session)
	return true
}

func (r *registry) cancel(guildID string, reason endReason, kinds ...Kind) {
	if len(kinds) == 0 {
		kinds = allVoteKinds
	}

	type endedVote struct {
		session   *Session
		messageID string
	}

	entry := r.guildEntry(guildID)
	ended := make([]endedVote, 0, len(kinds))

	entry.mu.Lock()
	for _, kind := range kinds {
		session := entry.sessions[kind]
		if session == nil {
			continue
		}
		delete(entry.sessions, kind)
		ended = append(ended, endedVote{session: session, messageID: session.messageID})
	}
	entry.mu.Unlock()

	for i := range ended {
		vote := &ended[i]
		r.unindexMessage(vote.messageID, vote.session)
		vote.session.endWith(reason)
	}
}

func (r *registry) cancelOverlapping(guildID string, reason endReason, kind Kind, target *Target) {
	entry := r.guildEntry(guildID)

	entry.mu.Lock()
	session := entry.sessions[kind]
	if session == nil || targetsOverlap(&session.target, target) == false {
		entry.mu.Unlock()
		return
	}
	delete(entry.sessions, kind)
	messageID := session.messageID
	entry.mu.Unlock()

	r.unindexMessage(messageID, session)
	session.endWith(reason)
}

func (r *registry) cancelPlayingSongVotes(guildID string, reason endReason) {
	entry := r.guildEntry(guildID)

	entry.mu.Lock()
	ended := make([]*Session, 0, len(entry.sessions))
	messageIDs := make([]string, 0, len(entry.sessions))
	for kind, session := range entry.sessions {
		if session.includesPlayingSong == false {
			continue
		}
		delete(entry.sessions, kind)
		ended = append(ended, session)
		messageIDs = append(messageIDs, session.messageID)
	}
	entry.mu.Unlock()

	for i, session := range ended {
		r.unindexMessage(messageIDs[i], session)
		session.endWith(reason)
	}
}

func (r *registry) recordVote(session *Session, voter voter, threshold requirement) (Progress, bool) {
	entry := r.guildEntry(session.guildID)

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.sessions[session.kind] != session {
		return Progress{}, false
	}

	if session.castVote(voter) == false {
		return Progress{}, false
	}

	return session.progress(threshold), true
}

func (r *registry) retractVote(session *Session, voter voter, threshold requirement) (Progress, bool) {
	entry := r.guildEntry(session.guildID)

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.sessions[session.kind] != session {
		return Progress{}, false
	}

	if session.withdrawVote(voter) == false {
		return Progress{}, false
	}

	progress := session.progress(threshold)
	progress.passed = false
	progress.byAdderConsent = false
	return progress, true
}

func (r *registry) recount(session *Session, threshold requirement) (Progress, bool) {
	entry := r.guildEntry(session.guildID)

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.sessions[session.kind] != session {
		return Progress{}, false
	}
	return session.progress(threshold), true
}

func (r *registry) sessionsInChannel(guildID, channelID string) []*Session {
	entry := r.guildEntry(guildID)

	entry.mu.RLock()
	defer entry.mu.RUnlock()

	sessions := make([]*Session, 0, len(entry.sessions))
	for _, session := range entry.sessions {
		if session.voiceChannelID == channelID && session.messageID != "" {
			sessions = append(sessions, session)
		}
	}
	return sessions
}
