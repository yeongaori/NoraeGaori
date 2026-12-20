package queue

import (
	"fmt"
	"noraegaori/internal/discord"
	"noraegaori/internal/vote"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/commands/playback"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
)

var (
	digitsRegex      = regexp.MustCompile(`^\d+$`)
	userMentionRegex = regexp.MustCompile(`^<@!?(\d+)>$`)
)

func HandleRemove(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	discord.DeferResponse(s, i)

	options := i.ApplicationCommandData().Options
	if len(options) == 0 {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Queue.EnterPosition)
		return nil
	}
	positionStr := options[0].StringValue()

	q, err := queue.GetQueue(i.GuildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		_ = discord.UpdateResponseEmbed(s, i, emptyQueueEmbed(i.GuildID))
		return nil
	}

	target := strings.TrimSpace(positionStr)
	if matches := userMentionRegex.FindStringSubmatch(target); len(matches) == 2 {
		return handleRemoveUser(s, i, q, matches[1])
	}
	if digitsRegex.MatchString(target) == true && len(target) >= 17 {
		return handleRemoveUser(s, i, q, target)
	}

	if strings.ToUpper(positionStr) == "ALL" {
		return handleRemoveAll(s, i, q)
	}

	if strings.Contains(positionStr, "-") == true {
		return handleRemoveRange(s, i, q, positionStr)
	}

	return handleRemoveSingle(s, i, q, positionStr)
}

func songIDsOf(songs []*queue.Song) []int {
	songIDs := make([]int, 0, len(songs))
	for _, song := range songs {
		songIDs = append(songIDs, song.ID())
	}
	return songIDs
}

func ownedBy(songs []*queue.Song, userID string) bool {
	for _, song := range songs {
		if song.RequestedByID() != userID {
			return false
		}
	}
	return true
}

func removeSongs(s *discordgo.Session, guildID string, songs []*queue.Song) error {
	q, err := queue.GetQueue(guildID, false)
	if err != nil {
		return err
	}

	playingID := -1
	if q != nil && q.SongCount() > 0 && (q.IsPlaying() == true || q.IsLoading() == true) {
		playingID = q.SongAt(0).ID()
	}
	isPlayingTarget := false
	rest := make([]*queue.Song, 0, len(songs))
	for _, song := range songs {
		if song.ID() == playingID {
			isPlayingTarget = true
			continue
		}
		rest = append(rest, song)
	}

	if len(rest) > 0 {
		songIDs := songIDsOf(rest)
		if err := queue.RemoveSongsByIDs(guildID, songIDs); err != nil {
			return err
		}
		player.InvalidatePreCaches(guildID, songIDs)
	}

	if isPlayingTarget == false {
		return nil
	}
	queueEnded, err := playback.SkipPlayingSong(s, guildID)
	if err != nil {
		return err
	}
	if queueEnded == true {
		playback.StopAfterEmptyQueue(guildID)
	}
	return nil
}

func removableFrom(q *queue.Queue, songIDs []int) []*queue.Song {
	if q == nil || q.SongCount() == 0 {
		return nil
	}

	wanted := make(map[int]struct{}, len(songIDs))
	for _, songID := range songIDs {
		wanted[songID] = struct{}{}
	}

	songs := make([]*queue.Song, 0, len(songIDs))
	for _, song := range q.Songs() {
		if _, ok := wanted[song.ID()]; ok == true {
			songs = append(songs, song)
		}
	}
	return songs
}

func removableSongs(guildID string, songIDs []int) ([]*queue.Song, error) {
	q, err := queue.GetQueue(guildID, false)
	if err != nil {
		return nil, err
	}
	return removableFrom(q, songIDs), nil
}

func applyRemoveVote(guildID string, songIDs []int, result func(removed int) *discordgo.MessageEmbed) func(*discordgo.Session, *vote.Session, vote.Progress) {
	return func(s *discordgo.Session, session *vote.Session, progress vote.Progress) {
		songs, err := removableSongs(guildID, songIDs)
		if err != nil {
			vote.RenderFailure(s, session, messages.T(guildID).Titles.Error, fmt.Sprintf(messages.T(guildID).Queue.RemoveFailed, err))
			return
		}

		if len(songs) == 0 {
			vote.RenderFailure(s, session, messages.T(guildID).Queue.NoSongsToRemoveTitle, messages.T(guildID).Queue.RemoveTargetGone)
			return
		}

		if err := removeSongs(s, guildID, songs); err != nil {
			vote.RenderFailure(s, session, messages.T(guildID).Titles.Error, fmt.Sprintf(messages.T(guildID).Queue.RemoveFailed, err))
			return
		}

		vote.RenderResult(s, session, result(len(songs)), &progress)
	}
}

func startRemoveVote(s *discordgo.Session, i *discordgo.InteractionCreate, q *queue.Queue, songs []*queue.Song, description string, result func(removed int) *discordgo.MessageEmbed) error {
	voiceChannelID, ok := discord.CallerVoiceChannel(s, i)
	if ok == false {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Music.EnterVoiceChannel)
		return nil
	}

	requiredVotes, err := vote.ResolveRequiredVotes(s, i, voiceChannelID)
	if err != nil {
		return err
	}

	songIDs := songIDsOf(songs)

	if requiredVotes == 1 || discord.IsAdminMember(s, i.GuildID, i.Member) == true {
		return removeImmediately(s, i, songs, result)
	}

	isPlaying := q.IsPlaying() == true || q.IsLoading() == true
	return vote.Start(s, i, &vote.Request{
		Kind:                vote.KindRemove,
		Title:               messages.T(i.GuildID).Titles.RemoveVote,
		Description:         description,
		Emoji:               "❌",
		VoiceChannelID:      voiceChannelID,
		RequiredVotes:       requiredVotes,
		Target:              vote.Target{Scope: vote.ScopeSongs, SongIDs: songIDs},
		IncludesPlayingSong: isPlaying == true && slices.Contains(songIDs, q.SongAt(0).ID()) == true,
		OnPassed:            applyRemoveVote(i.GuildID, songIDs, result),
	})
}

func removeImmediately(s *discordgo.Session, i *discordgo.InteractionCreate, songs []*queue.Song, result func(removed int) *discordgo.MessageEmbed) error {
	vote.CancelOverlapping(i.GuildID, vote.KindRemove, vote.Target{Scope: vote.ScopeSongs, SongIDs: songIDsOf(songs)})

	if err := removeSongs(s, i.GuildID, songs); err != nil {
		discord.UpdateErrorEmbed(s, i, fmt.Sprintf(messages.T(i.GuildID).Queue.RemoveFailed, err))
		return err
	}

	_ = discord.UpdateResponseEmbed(s, i, result(len(songs)))
	return nil
}

func songsRequestedBy(q *queue.Queue, userID string) []*queue.Song {
	var userSongs []*queue.Song
	for _, song := range q.Songs() {
		if song.RequestedByID() == userID {
			userSongs = append(userSongs, song)
		}
	}
	return userSongs
}

func handleRemoveAll(s *discordgo.Session, i *discordgo.InteractionCreate, q *queue.Queue) error {
	userSongs := songsRequestedBy(q, i.Member.User.ID)
	if len(userSongs) == 0 {
		_ = discord.UpdateResponseEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Queue.NoSongsToRemoveTitle, messages.T(i.GuildID).Queue.NoUserSongs))
		return nil
	}

	return removeImmediately(s, i, userSongs, func(removed int) *discordgo.MessageEmbed {
		return messages.CreateSuccessEmbed(messages.T(i.GuildID).Queue.SongsRemovedTitle,
			fmt.Sprintf(messages.T(i.GuildID).Queue.SongsRemovedAll, i.Member.User.Username, removed))
	})
}

func handleRemoveUser(s *discordgo.Session, i *discordgo.InteractionCreate, q *queue.Queue, userID string) error {
	if userID == i.Member.User.ID {
		return handleRemoveAll(s, i, q)
	}
	if discord.IsAdminMember(s, i.GuildID, i.Member) == false {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Errors.AdminOnly)
		return nil
	}

	targetUser, err := s.User(userID)
	if err != nil {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Admin.UserNotFound)
		return nil
	}

	userSongs := songsRequestedBy(q, userID)
	if len(userSongs) == 0 {
		discord.UpdateErrorEmbed(s, i, fmt.Sprintf(messages.T(i.GuildID).Admin.UserNoSongs, messages.EscapeMarkdown(targetUser.Username)))
		return nil
	}

	return respondRemovedSongs(s, i, targetUser.Username, userSongs)
}

func respondRemovedSongs(s *discordgo.Session, i *discordgo.InteractionCreate, username string, userSongs []*queue.Song) error {
	songLines := make([]string, 0, len(userSongs))
	for _, song := range userSongs {
		titlePart := "**" + messages.EscapeMarkdown(song.Title()) + "**"
		if song.URL() != "" {
			titlePart = messages.FormatBoldMaskedLink(song.Title(), song.URL())
		}
		songLines = append(songLines, "• "+titlePart)
	}
	summary := fmt.Sprintf(messages.T(i.GuildID).Admin.DeleteCompleteDesc, messages.EscapeMarkdown(username), len(userSongs))
	chunks := discord.SplitLinesIntoChunks(songLines, 3900)

	if err := removeImmediately(s, i, userSongs, func(int) *discordgo.MessageEmbed {
		return messages.CreateSuccessEmbed(messages.T(i.GuildID).Admin.DeleteCompleteTitle, summary+"\n\n"+chunks[0])
	}); err != nil {
		return err
	}

	for _, chunk := range chunks[1:] {
		discord.FollowUpEmbed(s, i, &discordgo.MessageEmbed{
			Color:       messages.ColorSuccess,
			Title:       messages.T(i.GuildID).Admin.DeleteCompleteTitle,
			Description: chunk,
		})
	}
	return nil
}

func handleRemoveRange(s *discordgo.Session, i *discordgo.InteractionCreate, q *queue.Queue, rangeStr string) error {
	parts := strings.Split(rangeStr, "-")
	if len(parts) != 2 {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Queue.InvalidRange)
		return nil
	}

	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))

	if err1 != nil || err2 != nil || start < 1 || end < start || start > q.SongCount() {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Queue.InvalidRange)
		return nil
	}

	if end > q.SongCount() {
		end = q.SongCount()
	}

	songsToRemove := q.Songs()[start-1 : end]

	result := func(removed int) *discordgo.MessageEmbed {
		return messages.CreateSuccessEmbed(messages.T(i.GuildID).Queue.SongsRemovedTitle,
			fmt.Sprintf(messages.T(i.GuildID).Queue.RangeRemoved, removed, start, end))
	}

	if ownedBy(songsToRemove, i.Member.User.ID) == true {
		return removeImmediately(s, i, songsToRemove, result)
	}

	description := fmt.Sprintf(messages.T(i.GuildID).Queue.RemoveRangeVoteDesc, len(songsToRemove), start, end)
	return startRemoveVote(s, i, q, songsToRemove, description, result)
}

func handleRemoveSingle(s *discordgo.Session, i *discordgo.InteractionCreate, q *queue.Queue, positionStr string) error {
	position, err := strconv.Atoi(strings.TrimSpace(positionStr))
	if err != nil || position < 1 || position > q.SongCount() {
		discord.UpdateErrorEmbed(s, i, fmt.Sprintf(messages.T(i.GuildID).Queue.EnterValidRange, q.SongCount()))
		return nil
	}

	songToRemove := q.SongAt(position - 1)
	songs := []*queue.Song{songToRemove}

	result := func(removed int) *discordgo.MessageEmbed {
		return messages.CreateSuccessEmbed(messages.T(i.GuildID).Queue.SongsRemovedTitle,
			fmt.Sprintf(messages.T(i.GuildID).Queue.SongRemoved, messages.EscapeMarkdown(songToRemove.Title())))
	}

	if songToRemove.RequestedByID() == i.Member.User.ID {
		return removeImmediately(s, i, songs, result)
	}

	description := fmt.Sprintf(messages.T(i.GuildID).Queue.RemoveVoteDesc, messages.EscapeMarkdown(songToRemove.Title()))
	return startRemoveVote(s, i, q, songs, description, result)
}
