package rpc

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/messages"

	"github.com/bwmarrin/discordgo"
)

var ActivityTypeMap = map[string]discordgo.ActivityType{
	"Playing":   discordgo.ActivityTypeGame,
	"Streaming": discordgo.ActivityTypeStreaming,
	"Listening": discordgo.ActivityTypeListening,
	"Watching":  discordgo.ActivityTypeWatching,
	"Custom":    discordgo.ActivityTypeCustom,
	"Competing": discordgo.ActivityTypeCompeting,
}

type Activity struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type Config struct {
	Enabled         bool       `json:"RPC_ENABLED"`
	IntervalSeconds int        `json:"RPC_INTERVAL_SECONDS"`
	LogRPCChanges   bool       `json:"LOG_RPC_CHANGES"`
	RandomizeRPC    bool       `json:"RANDOMIZE_RPC"`
	Activities      []Activity `json:"activities"`
}

func DefaultConfig() *Config {
	return &Config{
		Enabled:         true,
		IntervalSeconds: 30,
		LogRPCChanges:   false,
		RandomizeRPC:    true,
		Activities: []Activity{
			{Name: "lang.activity_default_1", Type: "Playing"},
			{Name: "lang.activity_default_2", Type: "Listening"},
			{Name: "lang.activity_default_3", Type: "Watching"},
			{Name: "lang.activity_default_4", Type: "Watching"},
		},
	}
}

func resolveActivityName(name string) string {
	if strings.HasPrefix(name, "lang.") == false {
		return name
	}
	key := strings.TrimPrefix(name, "lang.")
	rpc := &messages.T().RPC
	switch key {
	case "activity_default_1":
		return rpc.ActivityDefault1
	case "activity_default_2":
		return rpc.ActivityDefault2
	case "activity_default_3":
		return rpc.ActivityDefault3
	case "activity_default_4":
		return rpc.ActivityDefault4
	default:
		return name
	}
}

func LoadConfig() (*Config, error) {
	configPath := filepath.Join("config", "rpcConfig.json")

	configDir := filepath.Dir(configPath)
	if err := os.MkdirAll(configDir, 0750); err != nil {
		return nil, fmt.Errorf("failed to create config directory: %w", err)
	}

	if _, err := os.Stat(configPath); os.IsNotExist(err) == true {
		logger.Debug("rpcConfig.json not found. Creating default RPC config file.")

		defaultCfg := DefaultConfig()
		data, err := json.MarshalIndent(defaultCfg, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("failed to marshal default config: %w", err)
		}

		if err := os.WriteFile(configPath, data, 0600); err != nil {
			return nil, fmt.Errorf("failed to write default config: %w", err)
		}

		logger.Info("Created default rpcConfig.json file.")
		return defaultCfg, nil
	}

	data, err := os.ReadFile(configPath) // #nosec G304
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	if cfg.IntervalSeconds <= 0 {
		fallback := DefaultConfig().IntervalSeconds
		logger.Warnf("Invalid RPC_INTERVAL_SECONDS=%d, falling back to %d", cfg.IntervalSeconds, fallback)
		cfg.IntervalSeconds = fallback
	}

	return &cfg, nil
}

var (
	stopChan  chan bool
	stopOnce  *sync.Once
	running   bool
	runningMu sync.Mutex
)

func LoadIdentifyPresence() (discordgo.GatewayStatusUpdate, bool) {
	cfg, err := LoadConfig()
	if err != nil || cfg.Enabled == false || len(cfg.Activities) == 0 {
		return discordgo.GatewayStatusUpdate{}, false
	}

	activity := (&updater{cfg: cfg}).pickActivity()

	activityType, ok := ActivityTypeMap[activity.Type]
	if ok == false {
		return discordgo.GatewayStatusUpdate{}, false
	}

	return discordgo.GatewayStatusUpdate{
		Game: discordgo.Activity{
			Name: resolveActivityName(activity.Name),
			Type: activityType,
		},
		Status: "online",
	}, true
}

func UpdateRPC(session *discordgo.Session) {
	runningMu.Lock()
	if running == true {
		runningMu.Unlock()
		logger.Debug("RPC update loop is already running")
		return
	}
	running = true
	stopChan = make(chan bool, 1)
	stopOnce = &sync.Once{}
	runningMu.Unlock()

	cfg, err := LoadConfig()
	if err != nil {
		logger.Warnf("Failed to load rpcConfig.json: %v", err)
		logger.Warn("RPC functionality will be disabled.")
		runningMu.Lock()
		running = false
		runningMu.Unlock()
		return
	}

	if cfg.Enabled == false {
		logger.Debug("RPC is disabled in the config.")
		runningMu.Lock()
		running = false
		runningMu.Unlock()
		return
	}

	if len(cfg.Activities) == 0 {
		logger.Error("No activities found in rpcConfig.json")
		runningMu.Lock()
		running = false
		runningMu.Unlock()
		return
	}

	activities := &updater{session: session, cfg: cfg}
	ticker := time.NewTicker(time.Duration(cfg.IntervalSeconds) * time.Second)
	defer ticker.Stop()

	activities.updateActivity()

	for {
		select {
		case <-ticker.C:
			activities.updateActivity()
		case <-stopChan:
			logger.Debug("RPC update loop stopped")
			runningMu.Lock()
			running = false
			runningMu.Unlock()
			return
		}
	}
}

func Stop() {
	runningMu.Lock()
	once, ch := stopOnce, stopChan
	runningMu.Unlock()

	if once == nil || ch == nil {
		return
	}

	once.Do(func() { close(ch) })
}

type statusUpdater interface {
	UpdateStatusComplex(discordgo.UpdateStatusData) error
}

type updater struct {
	session      statusUpdater
	cfg          *Config
	currentIndex int
	isFailing    bool
}

func (u *updater) pickActivity() Activity {
	if u.cfg.RandomizeRPC == true {
		return u.cfg.Activities[rand.Intn(len(u.cfg.Activities))] // #nosec G404
	}

	return u.cfg.Activities[u.currentIndex]
}

func (u *updater) advanceActivity() {
	if u.cfg.RandomizeRPC == true {
		return
	}

	u.currentIndex = (u.currentIndex + 1) % len(u.cfg.Activities)
}

func (u *updater) updateActivity() {
	activity := u.pickActivity()

	activityType, ok := ActivityTypeMap[activity.Type]
	if ok == false {
		logger.Warnf("Invalid activity type: %s", activity.Type)
		u.advanceActivity()
		return
	}

	name := resolveActivityName(activity.Name)

	err := u.session.UpdateStatusComplex(discordgo.UpdateStatusData{
		Activities: []*discordgo.Activity{
			{
				Name: name,
				Type: activityType,
			},
		},
		Status: "online",
	})

	if err != nil {
		if u.isFailing == false {
			u.isFailing = true
			if errors.Is(err, discordgo.ErrWSNotFound) == true {
				logger.Debugf("Skipped an RPC update while reconnecting: %v", err)
			} else {
				logger.Warnf("Failed to update RPC: %v", err)
			}
		}
		return
	}

	u.advanceActivity()

	if u.isFailing == true {
		u.isFailing = false
		logger.Debug("RPC updates resumed")
	}

	if u.cfg.LogRPCChanges == true {
		logger.Debugf("RPC updated to: %s %s", activity.Type, name)
	}
}
