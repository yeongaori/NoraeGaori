package admin

import (
	"fmt"
	"noraegaori/internal/discord"
	"os"
	"runtime"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/process"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
)

type systemStats struct {
	cpuModel           string
	cpuCores           int
	cpuUsage           float64
	totalMemoryGB      float64
	usedMemoryMB       float64
	memoryUsagePercent float64
	botHeapUsed        float64
	botRSS             float64
	hasBotRSS          bool
	playingGuildsCount int
}

var readBotRSS = func() (uint64, error) {
	botProcess, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		return 0, err
	}
	memory, err := botProcess.MemoryInfo()
	if err != nil {
		return 0, err
	}
	return memory.RSS, nil
}

func gatherSystemStats(s *discordgo.Session) systemStats {
	var stats systemStats

	cpuInfo, err := cpu.Info()
	stats.cpuModel = "Unknown"
	stats.cpuCores = runtime.NumCPU()
	if err == nil && len(cpuInfo) > 0 {
		stats.cpuModel = cpuInfo[0].ModelName
	}
	logger.Debugf("CPU info gathered: %s (%d cores)", stats.cpuModel, stats.cpuCores)

	cpuPercent, err := cpu.Percent(100*time.Millisecond, false)
	if err == nil && len(cpuPercent) > 0 {
		stats.cpuUsage = cpuPercent[0]
	}
	logger.Debugf("CPU usage: %.2f%%", stats.cpuUsage)

	memInfo, err := mem.VirtualMemory()
	if err == nil {
		stats.totalMemoryGB = float64(memInfo.Total) / 1024 / 1024 / 1024
		stats.usedMemoryMB = float64(memInfo.Used) / 1024 / 1024
		stats.memoryUsagePercent = memInfo.UsedPercent
	}
	logger.Debugf("Memory: %.2f GB total, %.0f MB used (%.2f%%)", stats.totalMemoryGB, stats.usedMemoryMB, stats.memoryUsagePercent)

	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	stats.botHeapUsed = float64(m.HeapAlloc) / 1024 / 1024
	rss, err := readBotRSS()
	if err != nil {
		logger.Debugf("Failed to read the bot RSS: %v", err)
	} else {
		stats.botRSS = float64(rss) / 1024 / 1024
		stats.hasBotRSS = true
	}
	logger.Debugf("Bot memory: Heap %.2f MB, RSS %.2f MB", stats.botHeapUsed, stats.botRSS)

	stats.playingGuildsCount = countPlayingGuilds(s)
	logger.Debugf("Playing guilds: %d", stats.playingGuildsCount)
	return stats
}

func statusEmbed(guildID, requester string, stats *systemStats) *discordgo.MessageEmbed {
	t := messages.T(guildID)
	botMemory := fmt.Sprintf(t.Status.BotMemoryUnknownRSSValue, stats.botHeapUsed)
	if stats.hasBotRSS == true {
		botMemory = fmt.Sprintf(t.Status.BotMemoryValue, stats.botHeapUsed, stats.botRSS)
	}
	return &discordgo.MessageEmbed{
		Color:       messages.ColorInfo,
		Title:       t.Status.Title,
		Description: t.Status.Description,
		Fields: []*discordgo.MessageEmbedField{
			{
				Name:   t.Fields.CPUInfo,
				Value:  fmt.Sprintf(t.Status.CPUInfoValue, stats.cpuModel, stats.cpuCores),
				Inline: false,
			},
			{
				Name:   t.Fields.CPUUsage,
				Value:  fmt.Sprintf(t.Status.CPUUsageValue, stats.cpuUsage),
				Inline: true,
			},
			{
				Name:   t.Fields.TotalMemory,
				Value:  fmt.Sprintf(t.Status.TotalMemoryValue, stats.totalMemoryGB),
				Inline: true,
			},
			{
				Name:   t.Fields.MemoryUsage,
				Value:  fmt.Sprintf(t.Status.MemoryUsageValue, stats.usedMemoryMB, stats.totalMemoryGB, stats.memoryUsagePercent),
				Inline: false,
			},
			{
				Name:   t.Fields.BotMemory,
				Value:  botMemory,
				Inline: true,
			},
			{
				Name:   t.Fields.PlayingServers,
				Value:  fmt.Sprintf(t.Status.PlayingServersValue, stats.playingGuildsCount),
				Inline: true,
			},
		},
		Footer: &discordgo.MessageEmbedFooter{
			Text: fmt.Sprintf(t.Footers.RequestedBy, requester),
		},
		Timestamp: time.Now().Format(time.RFC3339),
	}
}

func HandleStatus(s *discordgo.Session, i *discordgo.InteractionCreate) error {

	discord.DeferResponse(s, i)

	loadingEmbed := messages.CreateWarningEmbed(messages.T(i.GuildID).Status.LoadingTitle, messages.T(i.GuildID).Status.LoadingDesc)
	_ = discord.UpdateResponseEmbed(s, i, loadingEmbed)

	logger.Debugf("Starting system info gathering")

	stats := gatherSystemStats(s)
	infoEmbed := statusEmbed(i.GuildID, i.Member.User.Username, &stats)

	logger.Debugf("Updating response with info embed")
	if err := discord.UpdateResponseEmbed(s, i, infoEmbed); err != nil {
		logger.Errorf("Failed to update response: %v", err)
		return err
	}
	logger.Debugf("Successfully updated response")

	return nil
}

func countPlayingGuilds(s *discordgo.Session) int {
	count := 0

	for _, guild := range s.State.Guilds {
		if player.IsPlaybackActive(guild.ID) == true {
			count++
		}
	}

	return count
}
