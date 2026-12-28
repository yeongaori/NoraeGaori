package config

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"noraegaori/internal/logger"

	"github.com/fsnotify/fsnotify"
)

type Config struct {
	Prefix               string  `json:"prefix"`
	Language             string  `json:"language"`
	ShowStartedTrack     bool    `json:"show_started_track"`
	DefaultVolume        float64 `json:"default_volume"`
	MaxDownloadSpeedMbps float64 `json:"max_download_speed_mbps"`
	LogFile              string  `json:"log_file"`
	YtDlpChannel         string  `json:"ytdlp_channel"`
	YouTubeCookiesFile   string  `json:"youtube_cookies_file"`
}

const (
	YtDlpChannelAuto    = "auto"
	YtDlpChannelStable  = "stable"
	YtDlpChannelNightly = "nightly"
)

const (
	defaultLanguage             = "en"
	defaultLogFile              = "latest.log"
	DefaultMaxDownloadSpeedMbps = 10.0
	defaultVolume               = 100
)

type AdminsConfig struct {
	Admins []string `json:"admins"`
}

const reloadDelay = 100 * time.Millisecond

var (
	config     atomic.Pointer[Config]
	adminsConf atomic.Pointer[AdminsConfig]
	watcher    *fsnotify.Watcher
	configPath = "config/config.json"
	adminsPath = "config/admins.json"
	lastHashes = make(map[string][sha256.Size]byte)
	hashesMux  sync.Mutex

	pendingReloads    = make(map[string]*time.Timer)
	pendingReloadsMux sync.Mutex

	onReloadCallbacks []func()
	onReloadMux       sync.Mutex

	newFileWatcher = fsnotify.NewWatcher
)

func OnReload(fn func()) {
	onReloadMux.Lock()
	defer onReloadMux.Unlock()
	onReloadCallbacks = append(onReloadCallbacks, fn)
}

func Initialize() error {

	if err := os.MkdirAll("config", 0750); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	if err := loadConfig(); err != nil {
		return err
	}
	if err := loadAdmins(); err != nil {
		return err
	}

	var err error
	watcher, err = newFileWatcher()
	if err != nil {
		return fmt.Errorf("failed to create file watcher: %w", err)
	}

	for _, dir := range slices.Compact([]string{filepath.Dir(configPath), filepath.Dir(adminsPath)}) {
		if err := watcher.Add(dir); err != nil {
			logger.Warnf("Failed to watch the config directory: %v", err)
		}
	}

	go watchFiles(watcher)

	logger.Debugf("Configuration system initialized")
	return nil
}

func ensureConfigFile() error {
	if _, err := os.Stat(configPath); os.IsNotExist(err) == true {
		defaultConfig := &Config{
			Prefix:               "!",
			Language:             defaultLanguage,
			ShowStartedTrack:     true,
			DefaultVolume:        defaultVolume,
			MaxDownloadSpeedMbps: DefaultMaxDownloadSpeedMbps,
			LogFile:              defaultLogFile,
			YtDlpChannel:         YtDlpChannelAuto,
		}
		if err := saveConfig(defaultConfig); err != nil {
			return fmt.Errorf("failed to create default config: %w", err)
		}
		logger.Info("Created default config.json file")
	}
	return nil
}

func normalizeConfig(cfg *Config) {
	if cfg.MaxDownloadSpeedMbps <= 0 || math.IsNaN(cfg.MaxDownloadSpeedMbps) == true || math.IsInf(cfg.MaxDownloadSpeedMbps, 0) == true {
		logger.Warnf("Invalid max_download_speed_mbps=%.2f, falling back to default (%.1f Mbps)", cfg.MaxDownloadSpeedMbps, DefaultMaxDownloadSpeedMbps)
		cfg.MaxDownloadSpeedMbps = DefaultMaxDownloadSpeedMbps
	}

	if cfg.Language == "" {
		cfg.Language = defaultLanguage
	}

	if cfg.LogFile == "" {
		cfg.LogFile = defaultLogFile
	}

	switch cfg.YtDlpChannel {
	case YtDlpChannelAuto, YtDlpChannelStable, YtDlpChannelNightly:
	case "":
		cfg.YtDlpChannel = YtDlpChannelAuto
	default:
		logger.Warnf("Invalid ytdlp_channel=%q, falling back to %q", cfg.YtDlpChannel, YtDlpChannelAuto)
		cfg.YtDlpChannel = YtDlpChannelAuto
	}
}

func loadConfig() error {
	if err := ensureConfigFile(); err != nil {
		return err
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}

	if len(data) == 0 {
		logger.Warnf("Config file is empty, using defaults")
		return fmt.Errorf("config file is empty")
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {

		logger.Errorf("Failed to parse config file (corrupted JSON): %v", err)
		logger.Warnf("Config file may be corrupted. Please check %s", configPath)
		return fmt.Errorf("failed to parse config file: %w", err)
	}

	normalizeConfig(&cfg)

	config.Store(&cfg)

	logger.Infof("Loaded config: prefix=%s, language=%s, volume=%g, max_download_speed=%.1fMbps, ytdlp_channel=%s",
		cfg.Prefix, cfg.Language, cfg.DefaultVolume, cfg.MaxDownloadSpeedMbps, cfg.YtDlpChannel)
	return nil
}

func loadAdmins() error {

	if _, err := os.Stat(adminsPath); os.IsNotExist(err) == true {
		defaultAdmins := &AdminsConfig{
			Admins: []string{},
		}
		if err := saveAdmins(defaultAdmins); err != nil {
			return fmt.Errorf("failed to create default admins config: %w", err)
		}
		logger.Info("Created default admins.json file")
	}

	data, err := os.ReadFile(adminsPath)
	if err != nil {
		return fmt.Errorf("failed to read admins file: %w", err)
	}

	var admins AdminsConfig
	if err := json.Unmarshal(data, &admins); err != nil {
		return fmt.Errorf("failed to parse admins file: %w", err)
	}

	adminsConf.Store(&admins)

	logger.Debugf("Loaded %d admin users", len(admins.Admins))
	return nil
}

func saveConfig(cfg *Config) error {
	return writeJSON(configPath, cfg)
}

func SetYouTubeCookiesFile(path string) error {
	if err := ensureConfigFile(); err != nil {
		return err
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("failed to parse config file: %w", err)
	}

	cfg.YouTubeCookiesFile = path
	return saveConfig(&cfg)
}

func saveAdmins(admins *AdminsConfig) error {
	return writeJSON(adminsPath, admins)
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())

	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func isDuplicateWrite(absPath string, contents []byte) bool {
	if contents == nil {
		return false
	}

	hash := sha256.Sum256(contents)

	hashesMux.Lock()
	defer hashesMux.Unlock()

	if lastHash, exists := lastHashes[absPath]; exists == true && lastHash == hash {
		return true
	}
	lastHashes[absPath] = hash
	return false
}

func notifyReload() {
	onReloadMux.Lock()
	callbacks := make([]func(), len(onReloadCallbacks))
	copy(callbacks, onReloadCallbacks)
	onReloadMux.Unlock()

	for _, fn := range callbacks {
		fn()
	}
}

func reloadWatchedFile(absPath string) {
	configAbsPath, _ := filepath.Abs(configPath)
	adminsAbsPath, _ := filepath.Abs(adminsPath)

	switch absPath {
	case configAbsPath:
		if err := loadConfig(); err != nil {
			logger.Errorf("Failed to reload config: %v", err)
			return
		}
		logger.Info("Configuration reloaded")
		notifyReload()
	case adminsAbsPath:
		if err := loadAdmins(); err != nil {
			logger.Errorf("Failed to reload admins: %v", err)
			return
		}
		logger.Info("Admins configuration reloaded")
	}
}

func handleWatchEvent(event fsnotify.Event) {
	fileInfo, err := os.Stat(event.Name)
	if err == nil {
		logger.Debugf("Event: %s | Op: %s | File: %s | Size: %d | ModTime: %v",
			event.String(), event.Op.String(), event.Name, fileInfo.Size(), fileInfo.ModTime().UnixNano())
	} else {
		logger.Debugf("Event: %s | Op: %s | File: %s | (stat error: %v)",
			event.String(), event.Op.String(), event.Name, err)
	}

	if event.Has(fsnotify.Write) == false && event.Has(fsnotify.Create) == false {
		return
	}

	absPath, _ := filepath.Abs(event.Name)
	configAbsPath, _ := filepath.Abs(configPath)
	adminsAbsPath, _ := filepath.Abs(adminsPath)
	if absPath != configAbsPath && absPath != adminsAbsPath {
		return
	}

	scheduleReload(absPath)
}

func scheduleReload(absPath string) {
	pendingReloadsMux.Lock()
	defer pendingReloadsMux.Unlock()

	if timer, exists := pendingReloads[absPath]; exists == true {
		timer.Reset(reloadDelay)
		return
	}

	var timer *time.Timer
	timer = time.AfterFunc(reloadDelay, func() {
		pendingReloadsMux.Lock()
		if pendingReloads[absPath] == timer {
			delete(pendingReloads, absPath)
		}
		pendingReloadsMux.Unlock()

		contents, _ := os.ReadFile(absPath) // #nosec G304
		if isDuplicateWrite(absPath, contents) == true {
			logger.Debugf("Skipping duplicate event for %s (same content)", absPath)
			return
		}
		reloadWatchedFile(absPath)
	})
	pendingReloads[absPath] = timer
}

func watchFiles(fileWatcher *fsnotify.Watcher) {
	for {
		select {
		case event, ok := <-fileWatcher.Events:
			if ok == false {
				return
			}
			handleWatchEvent(event)
		case err, ok := <-fileWatcher.Errors:
			if ok == false {
				return
			}
			logger.Errorf("File watcher error: %v", err)
		}
	}
}

func GetConfig() *Config {
	return config.Load()
}

func DefaultVolume() float64 {
	if cfg := GetConfig(); cfg != nil {
		return cfg.DefaultVolume
	}
	return defaultVolume
}

func GetAdmins() []string {
	current := adminsConf.Load()
	if current == nil {
		return []string{}
	}
	return current.Admins
}

func IsAdmin(userID string) bool {
	current := adminsConf.Load()
	if current == nil {
		return false
	}
	for _, adminID := range current.Admins {
		if adminID == userID {
			return true
		}
	}
	return false
}

func Close() error {
	var err error
	if watcher != nil {
		err = watcher.Close()
	}

	pendingReloadsMux.Lock()
	for absPath, timer := range pendingReloads {
		timer.Stop()
		delete(pendingReloads, absPath)
	}
	pendingReloadsMux.Unlock()

	return err
}
