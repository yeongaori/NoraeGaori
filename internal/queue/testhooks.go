//go:build testhooks

package queue

import "database/sql"

var HookCache = &cache
var HookCacheMux = &cacheMux
var HookDefaultSettingsRow = defaultSettingsRow
var HookLoadQueueFromDB = loadQueueFromDB
var HookSettingsCache = &settingsCache
var HookSettingsGeneration = settingsGeneration
var HookStoreGuildSettings = storeGuildSettings

type HookQueueFields struct {
	GuildID          string
	TextChannelID    string
	VoiceChannelID   string
	Songs            []*Song
	Settings         Settings
	Paused           bool
	Playing          bool
	Loading          bool
	AutoMixOverrides Overrides
}

func HookCreateQueue(fields *HookQueueFields) *Queue {
	return &Queue{
		guildID:          fields.GuildID,
		textChannelID:    fields.TextChannelID,
		voiceChannelID:   fields.VoiceChannelID,
		songs:            fields.Songs,
		settings:         fields.Settings,
		paused:           fields.Paused,
		playing:          fields.Playing,
		loading:          fields.Loading,
		autoMixOverrides: fields.AutoMixOverrides,
	}
}

func (s *Song) HookIsLive() *bool {
	return &s.isLive
}

func (s *Song) HookDuration() *string {
	return &s.duration
}

func (s *Song) HookAutoMixOverrides() *Overrides {
	return &s.autoMixOverrides
}

func (s *Song) HookRequestedByID() *string {
	return &s.requestedByID
}

func (s *Song) HookRequestedByTag() *string {
	return &s.requestedByTag
}

func (g *guildSettingsRow) HookAutoMix() *bool {
	return &g.autoMix
}

func (g *guildSettingsRow) HookAutoMixBeats() *int {
	return &g.autoMixBeats
}

func (g *guildSettingsRow) HookCrossfade() *bool {
	return &g.crossfade
}

func (g *guildSettingsRow) HookCrossfadeDuration() *float64 {
	return &g.crossfadeDuration
}

func (g *guildSettingsRow) HookFadeIn() *bool {
	return &g.fadeIn
}

func (g *guildSettingsRow) HookFadeInDuration() *float64 {
	return &g.fadeInDuration
}

func (g *guildSettingsRow) HookFadeOnStop() *bool {
	return &g.fadeOnStop
}

func (g *guildSettingsRow) HookFadeOut() *bool {
	return &g.fadeOut
}

func (g *guildSettingsRow) HookFadeOutDuration() *float64 {
	return &g.fadeOutDuration
}

func (g *guildSettingsRow) HookNormalization() *bool {
	return &g.normalization
}

func (g *guildSettingsRow) HookRepeat() *int {
	return &g.repeat
}

func (g *guildSettingsRow) HookShowStartedTrack() *bool {
	return &g.showStartedTrack
}

func (g *guildSettingsRow) HookSponsorBlock() *bool {
	return &g.sponsorBlock
}

func (g *guildSettingsRow) HookTrimSilence() *bool {
	return &g.trimSilence
}

func (g *guildSettingsRow) HookVolume() *float64 {
	return &g.volume
}

func (q *cacheEntry) HookDb() **sql.DB {
	return &q.db
}

func (s *settingsCacheEntry) HookDb() **sql.DB {
	return &s.db
}
