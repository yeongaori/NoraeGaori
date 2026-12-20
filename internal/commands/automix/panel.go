package automix

import (
	"fmt"
	"noraegaori/internal/audio/analysis"
	"noraegaori/internal/audio/dsp"
	"noraegaori/internal/audio/transition"
	"noraegaori/internal/discord"
	"noraegaori/internal/youtube"
	"slices"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
)

const (
	transitionsPerPage = 5
	discordLabelLimit  = 100
	discordSelectLimit = 25
	tabOutgoing        = "outgoing"
	tabIncoming        = "incoming"
	tabSettings        = "settings"
	sourceAuto         = "auto"
	sourceSong         = "song"
)

type editorTab struct {
	key        string
	categories []transition.Category
}

var editorTabs = []editorTab{
	{tabOutgoing, []transition.Category{
		transition.CategoryVolumeOut, transition.CategoryEQOut, transition.CategoryFilterOut, transition.CategoryFXOut,
	}},
	{tabIncoming, []transition.Category{
		transition.CategoryVolumeIn, transition.CategoryEQIn, transition.CategoryFilterIn, transition.CategoryFXIn,
	}},
	{tabSettings, []transition.Category{
		transition.CategoryPreset, transition.CategoryLength, transition.CategoryBeatmatch, transition.CategoryLoop,
	}},
}

var outroSettingsCategories = []transition.Category{transition.CategoryLoop}

func findTab(key string) *editorTab {
	for index := range editorTabs {
		if editorTabs[index].key == key {
			return &editorTabs[index]
		}
	}
	return nil
}

func tabOfCategory(category transition.Category) *editorTab {
	for index := range editorTabs {
		if slices.Contains(editorTabs[index].categories, category) == true {
			return &editorTabs[index]
		}
	}
	return nil
}

type transitionPair struct {
	fromIndex int
	toIndex   int
	fromSong  *queue.Song
	toSong    *queue.Song
}

type transitionRow struct {
	*transitionPair
	overlap       *transition.Overlap
	auto          *transition.Recipe
	resolved      *transition.Resolved
	fromAnalysis  *analysis.TrackAnalysis
	toAnalysis    *analysis.TrackAnalysis
	fromAnalyzing bool
	toAnalyzing   bool
}

type panelState struct {
	pairs          []transitionPair
	guildOverrides queue.Overrides
	autoSelect     bool
	crossfade      bool
	beats          int
	crossfadeSec   float64
	repeatSingle   bool
	pending        map[int]int
}

func voiceChannelBitrate(s *discordgo.Session, guildID string) int {
	q, err := queue.GetQueue(guildID, false)
	if err != nil || q == nil || q.VoiceChannelID() == "" {
		return 0
	}
	channel, err := s.Channel(q.VoiceChannelID())
	if err != nil || channel == nil {
		return 0
	}
	return channel.Bitrate
}

func transitionPairs(songs []*queue.Song) []transitionPair {
	pairs := make([]transitionPair, 0, len(songs))
	for index := 0; index+1 < len(songs); index++ {
		from := songs[index]
		to := songs[index+1]
		if from.IsLive() == true || to.IsLive() == true {
			continue
		}
		pairs = append(pairs, transitionPair{
			fromIndex: index,
			toIndex:   index + 1,
			fromSong:  from,
			toSong:    to,
		})
	}

	if last := len(songs) - 1; last >= 0 && songs[last].IsLive() == false {
		pairs = append(pairs, transitionPair{
			fromIndex: last,
			toIndex:   -1,
			fromSong:  songs[last],
		})
	}

	return pairs
}

func (pair *transitionPair) isOutro() bool {
	return pair.toSong == nil
}

func analysisPeriod(track *analysis.TrackAnalysis) float64 {
	if track == nil {
		return 0
	}
	return track.PeriodSec
}

func hydrateTransitionRow(guildID string, state *panelState, pair *transitionPair) *transitionRow {
	row := &transitionRow{
		transitionPair: pair,
		auto:           transition.PresetRecipe(transition.NoPreset),
		fromAnalysis:   player.LookupDisplayAnalysis(guildID, pair.fromSong, analysis.SegmentTail),
		fromAnalyzing:  state.pending[pair.fromSong.ID()] > 0,
	}
	frames, _ := transition.CrossfadeFrames(state.autoSelect, state.beats, state.crossfadeSec, row.fromAnalysis)

	if pair.isOutro() == true {
		if state.autoSelect == true {
			row.auto = transition.OutroRecipe()
		}
	} else {
		row.toAnalysis = player.LookupDisplayAnalysis(guildID, pair.toSong, analysis.SegmentHead)
		row.toAnalyzing = state.pending[pair.toSong.ID()] > 0
		if state.autoSelect == true {
			row.overlap = previewOverlap(pair, row.fromAnalysis, row.toAnalysis, state.beats)
		}
		if row.overlap != nil {
			row.auto = transition.PresetRecipe(row.overlap.Preset)
			frames = int(row.overlap.Length * dsp.FramesPerSecond)
		}
	}

	row.resolved = transition.ResolveStyles(row.auto, state.guildOverrides, pair.fromSong.AutoMixOverrides())
	row.resolved.ClampRolls(analysisPeriod(row.fromAnalysis), frames)
	return row
}

func hydrateRows(guildID string, state *panelState, pairs []transitionPair) []*transitionRow {
	rows := make([]*transitionRow, 0, len(pairs))
	for index := range pairs {
		rows = append(rows, hydrateTransitionRow(guildID, state, &pairs[index]))
	}
	return rows
}

func transitionPageSlice(pairs []transitionPair, page int) []transitionPair {
	start, end := discord.PageBounds(page, transitionsPerPage, len(pairs))
	if start == end {
		return nil
	}
	return pairs[start:end]
}

func findTransitionPair(pairs []transitionPair, songID int) *transitionPair {
	for index := range pairs {
		if pairs[index].fromSong.ID() == songID {
			return &pairs[index]
		}
	}
	return nil
}

func loadPanelState(guildID string) (*panelState, bool) {
	q, err := queue.GetQueue(guildID, false)
	if err != nil || q == nil {
		return nil, false
	}
	return &panelState{
		pairs:          transitionPairs(q.Songs()),
		guildOverrides: q.AutoMixOverrides(),
		autoSelect:     q.Settings().AutoMix,
		crossfade:      q.Settings().Crossfade,
		beats:          q.Settings().AutoMixBeats,
		crossfadeSec:   q.Settings().CrossfadeDuration,
		repeatSingle:   q.Settings().RepeatMode == queue.RepeatSingle,
		pending:        player.PendingAnalyses(guildID),
	}, true
}

func transitionPageCount(pairs []transitionPair) int {
	return discord.PageCount(len(pairs), transitionsPerPage)
}

func previewOverlap(pair *transitionPair, from, to *analysis.TrackAnalysis, maxBeats int) *transition.Overlap {
	overlap, ok := transition.SelectOverlap(&transition.Pair{
		From:     previewTrack(pair.fromSong, from),
		To:       previewTrack(pair.toSong, to),
		MaxBeats: maxBeats,
		Settings: transition.ResolveSettings(pair.fromSong.AutoMixOverrides()),
	})
	if ok == false {
		return nil
	}
	return &overlap
}

func previewTrack(song *queue.Song, trackAnalysis *analysis.TrackAnalysis) transition.Track {
	return transition.Track{
		URL:      song.URL(),
		Duration: float64(youtube.ParseDuration(song.Duration())),
		Analysis: trackAnalysis,
	}
}

func (row *transitionRow) source(category transition.Category) string {
	if category.IsStyle() == true {
		return row.resolved.Sources[category]
	}
	if row.override(category) != transition.StyleAuto {
		return sourceSong
	}
	return sourceAuto
}

func (row *transitionRow) override(category transition.Category) string {
	if value, ok := row.fromSong.AutoMixOverrides().Lookup(string(category)); ok == true && transition.ValidStyle(category, value) == true {
		return value
	}
	return transition.StyleAuto
}

func (row *transitionRow) tabCategories(tab *editorTab) []transition.Category {
	if row.isOutro() == true && tab.key == tabSettings {
		return outroSettingsCategories
	}
	return tab.categories
}

func describeOverlap(guildID string, row *transitionRow) []string {
	panel := &messages.T(guildID).AutoMixPanel
	if row.isOutro() == true {
		if row.resolved.Recipe.IsOutroDefault() == true {
			return []string{panel.EndsNaturally}
		}
		return nil
	}
	if row.overlap == nil {
		return nil
	}
	match := panel.NotBeatmatched
	if row.overlap.Beatmatched == true {
		match = fmt.Sprintf(panel.Beatmatched, row.overlap.SpeedB*100)
	}
	return []string{
		styleLabel(guildID, transition.CategoryPreset, strconv.Itoa(row.overlap.Preset)),
		lengthLabel(guildID, row.overlap),
		match,
	}
}

func describeTrack(guildID string, track *analysis.TrackAnalysis, analyzing bool) string {
	panel := &messages.T(guildID).AutoMixPanel
	if track == nil {
		if analyzing == true {
			return panel.Analyzing
		}
		return panel.Unknown
	}

	bpm, key, code, hasKey := analysis.Summarize(track)
	if bpm <= 0 {
		if analyzing == true {
			return panel.Analyzing
		}
		return panel.Unknown
	}
	if hasKey == false {
		return fmt.Sprintf("%.1f BPM · %s", bpm, panel.Unknown)
	}
	return fmt.Sprintf("%.1f BPM · %s (%s)", bpm, key, code)
}

func describeRecipe(guildID string, row *transitionRow, marked bool) string {
	panel := &messages.T(guildID).AutoMixPanel
	parts := describeOverlap(guildID, row)
	for index := range editorTabs {
		for _, category := range row.tabCategories(&editorTabs[index]) {
			if row.source(category) == sourceAuto {
				continue
			}
			label := categoryLabel(guildID, category) + ": " + effectiveValueLabel(guildID, row, category)
			if marked == true {
				label += " " + panel.OverrideMarker
			}
			parts = append(parts, label)
		}
	}
	if len(parts) == 0 {
		return panel.AutoOption
	}
	return strings.Join(parts, " · ")
}

func transitionLabel(guildID string, pair *transitionPair) string {
	if pair.isOutro() == true {
		return fmt.Sprintf("%d → %s", pair.fromIndex+1, messages.T(guildID).AutoMixPanel.OutroLabel)
	}
	return fmt.Sprintf("%d → %d", pair.fromIndex+1, pair.toIndex+1)
}

func describeSongLine(guildID string, index int, song *queue.Song, analysis *analysis.TrackAnalysis, analyzing bool) string {
	return fmt.Sprintf("**%d.** %s · %s\n\n",
		index+1,
		messages.EscapeMarkdown(discord.TruncateRunes(song.Title(), 50)),
		describeTrack(guildID, analysis, analyzing))
}

func createPanelEmbed(guildID string, state *panelState, rows []*transitionRow, page, totalPages int) *discordgo.MessageEmbed {
	panel := &messages.T(guildID).AutoMixPanel

	if len(rows) == 0 {
		return messages.CreateErrorEmbed(panel.EmptyTitle, panel.EmptyDesc)
	}

	var description strings.Builder
	description.WriteString(panel.Description)
	description.WriteString("\n")
	if state.autoSelect == false && state.crossfade == false {
		description.WriteString(panel.TransitionsOffNotice)
		description.WriteString("\n")
	} else if state.autoSelect == false {
		description.WriteString(panel.AutoMixOffNotice)
		description.WriteString("\n")
	}
	if state.repeatSingle == true {
		description.WriteString(panel.RepeatSingleNotice)
		description.WriteString("\n")
	}
	description.WriteString("\n")

	previousIndex := -1
	for _, row := range rows {
		if row.fromIndex != previousIndex {
			if previousIndex >= 0 {
				description.WriteString("\n")
			}
			description.WriteString(describeSongLine(guildID, row.fromIndex, row.fromSong, row.fromAnalysis, row.fromAnalyzing))
		}

		marker := "　"
		if row.fromIndex == 0 {
			marker = panel.NowMarker
		}
		description.WriteString(fmt.Sprintf("%s **%s** · %s\n\n",
			marker, transitionLabel(guildID, row.transitionPair), describeRecipe(guildID, row, true)))

		if row.isOutro() == true {
			previousIndex = -1
			continue
		}

		description.WriteString(describeSongLine(guildID, row.toIndex, row.toSong, row.toAnalysis, row.toAnalyzing))
		previousIndex = row.toIndex
	}

	return &discordgo.MessageEmbed{
		Color:       messages.ColorInfo,
		Title:       panel.Title,
		Description: description.String(),
		Footer: &discordgo.MessageEmbedFooter{
			Text: fmt.Sprintf("%s | %d/%d", panel.Legend, page, totalPages),
		},
	}
}

func createPanelControls(guildID string, rows []*transitionRow, page, totalPages int) []discordgo.MessageComponent {
	t := messages.T(guildID)
	pageArgument := strconv.Itoa(page)

	options := make([]discordgo.SelectMenuOption, 0, min(len(rows), discordSelectLimit))
	for _, row := range rows {
		if len(options) == discordSelectLimit {
			break
		}
		options = append(options, discordgo.SelectMenuOption{
			Label:       discord.TruncateRunes(transitionLabel(guildID, row.transitionPair), discordLabelLimit),
			Description: discord.TruncateRunes(describeRecipe(guildID, row, false), discordLabelLimit),
			Value:       strconv.Itoa(row.fromSong.ID()),
		})
	}

	refreshButton := discordgo.Button{
		Label:    t.AutoMixPanel.RefreshButton,
		Style:    discordgo.SecondaryButton,
		CustomID: discord.ComponentID(transitionPageRoute, pageArgument),
	}
	mixingButton := discordgo.Button{
		Label:    t.AutoMixPanel.MixingButton,
		Style:    discordgo.SecondaryButton,
		CustomID: mixingSettingsRoute,
	}
	pageRow := discord.PageButtonRow(transitionPageRoute, page, totalPages, t.Buttons.Previous, t.Buttons.Next, nil, refreshButton, mixingButton)
	if len(options) == 0 {
		return []discordgo.MessageComponent{pageRow}
	}

	return []discordgo.MessageComponent{
		discordgo.ActionsRow{
			Components: []discordgo.MessageComponent{
				discordgo.SelectMenu{
					CustomID:    discord.ComponentID(transitionPickRoute, pageArgument),
					Placeholder: t.AutoMixPanel.SelectPlaceholder,
					Options:     options,
				},
			},
		},
		pageRow,
	}
}
