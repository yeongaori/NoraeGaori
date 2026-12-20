package ytdlp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noraegaori/internal/config"
	"noraegaori/internal/logger"
)

type VersionState string

const (
	StatePending     VersionState = "pending"
	StateVerified    VersionState = "verified"
	StateActive      VersionState = "active"
	StateProvisional VersionState = "provisional"
	StateBlacklisted VersionState = "blacklisted"

	rollbackThreshold        = 3
	rollbackWindow           = 30 * time.Minute
	stableSuccessCount       = 10
	stalePendingTimeout      = 48 * time.Hour
	blacklistRetention       = 7 * 24 * time.Hour
	recentCanaryLimit        = 10
	canaryTestCount          = 3
	recentCanaryFailureLimit = 2
	videoIDLength            = 11
	versionDataFile          = "data/ytdlp_versions.json"
)

type ErrorRecord struct {
	VideoID string    `json:"video_id"`
	Time    time.Time `json:"time"`
}

type VersionEntry struct {
	Path          string        `json:"path"`
	State         VersionState  `json:"state"`
	Successes     int           `json:"successes"`
	LastSuccess   time.Time     `json:"last_success,omitempty"`
	Errors        []ErrorRecord `json:"errors,omitempty"`
	BlacklistedAt time.Time     `json:"blacklisted_at,omitempty"`
	RegisteredAt  time.Time     `json:"registered_at"`
}

type persistedState struct {
	ActiveVersion   string                   `json:"active_version"`
	LastGitHubCheck time.Time                `json:"last_github_check"`
	Versions        map[string]*VersionEntry `json:"versions"`
	RecentCanaryIDs []string                 `json:"canary_ring"`
}

type VersionManager struct {
	state        persistedState
	mu           sync.RWMutex
	pendingState atomic.Pointer[[]byte]
	writeMu      sync.Mutex
}

var versionMgr *VersionManager

func InitVersionManager() error {
	versionmanager := &VersionManager{
		state: persistedState{
			Versions:        make(map[string]*VersionEntry),
			RecentCanaryIDs: []string{},
		},
	}

	if err := versionmanager.load(); err != nil {
		logger.Debugf("No existing state, starting fresh: %v", err)
	}

	versionMgr = versionmanager
	return nil
}

func GetVersionManager() *VersionManager {
	return versionMgr
}

func (versionmanager *VersionManager) load() error {
	data, err := os.ReadFile(versionDataFile)
	if err != nil {
		return err
	}

	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}

	if state.Versions == nil {
		state.Versions = make(map[string]*VersionEntry)
	}
	if state.RecentCanaryIDs == nil {
		state.RecentCanaryIDs = []string{}
	}

	versionmanager.state = state
	logger.Debugf("Loaded state: active=%s, %d versions tracked", state.ActiveVersion, len(state.Versions))
	return nil
}

func (versionmanager *VersionManager) snapshotState() {
	data, err := json.MarshalIndent(versionmanager.state, "", "  ")
	if err != nil {
		logger.Errorf("Failed to marshal state: %v", err)
		return
	}
	versionmanager.pendingState.Store(&data)
}

func (versionmanager *VersionManager) writePendingState() {
	versionmanager.writeMu.Lock()
	defer versionmanager.writeMu.Unlock()

	pending := versionmanager.pendingState.Swap(nil)
	if pending == nil {
		return
	}
	data := *pending

	if err := os.MkdirAll(filepath.Dir(versionDataFile), 0750); err != nil {
		logger.Errorf("Failed to create data dir: %v", err)
		return
	}

	tmpFile := versionDataFile + ".tmp"
	if err := os.WriteFile(tmpFile, data, 0600); err != nil {
		logger.Errorf("Failed to write temp state: %v", err)
		return
	}
	if err := os.Rename(tmpFile, versionDataFile); err != nil {
		logger.Errorf("Failed to rename state file: %v", err)
	}
}

func (versionmanager *VersionManager) RegisterVersion(version, path string) {
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()

	if _, exists := versionmanager.state.Versions[version]; exists == true {
		logger.Debugf("Version %s already registered, skipping", version)
		return
	}

	versionmanager.state.Versions[version] = &VersionEntry{
		Path:         path,
		State:        StatePending,
		RegisteredAt: time.Now(),
	}
	versionmanager.snapshotState()
	logger.Debugf("Registered version %s at %s", version, path)
}

func (versionmanager *VersionManager) SetVersionState(version string, state VersionState) {
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()

	entry, ok := versionmanager.state.Versions[version]
	if ok == false {
		return
	}

	entry.State = state
	if state == StateBlacklisted {
		entry.BlacklistedAt = time.Now()
	}
	versionmanager.snapshotState()
	logger.Debugf("Version %s -> %s", version, state)
}

func (versionmanager *VersionManager) GetActiveVersion() string {
	versionmanager.mu.RLock()
	defer versionmanager.mu.RUnlock()
	return versionmanager.state.ActiveVersion
}

func (versionmanager *VersionManager) hasActiveBinary() bool {
	versionmanager.mu.RLock()
	entry, ok := versionmanager.state.Versions[versionmanager.state.ActiveVersion]
	versionmanager.mu.RUnlock()

	if ok == false {
		return false
	}
	_, err := os.Stat(entry.Path)
	return err == nil
}

func (versionmanager *VersionManager) SetActiveVersion(version string) {
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()

	if old, ok := versionmanager.state.Versions[versionmanager.state.ActiveVersion]; ok == true && versionmanager.state.ActiveVersion != version {
		if old.State == StateActive {
			old.State = StateVerified
		}
	}

	if entry, ok := versionmanager.state.Versions[version]; ok == true {
		entry.State = StateActive
	}
	versionmanager.state.ActiveVersion = version
	versionmanager.snapshotState()
}

func (versionmanager *VersionManager) GetVersionState(version string) (VersionState, bool) {
	versionmanager.mu.RLock()
	defer versionmanager.mu.RUnlock()
	entry, ok := versionmanager.state.Versions[version]
	if ok == false {
		return "", false
	}
	return entry.State, true
}

func (versionmanager *VersionManager) HasUsableBinary() bool {
	versionmanager.mu.RLock()
	candidates := make([]string, 0, len(versionmanager.state.Versions))
	for _, entry := range versionmanager.state.Versions {
		switch entry.State {
		case StateVerified, StateActive, StateProvisional:
			if _, err := os.Stat(entry.Path); err == nil {
				candidates = append(candidates, entry.Path)
			}
		}
	}
	versionmanager.mu.RUnlock()

	for _, path := range candidates {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := exec.CommandContext(ctx, path, "--version").Run() // #nosec G204
		cancel()
		if err == nil {
			return true
		}
		logger.Warnf("Binary at %s failed --version check: %v", path, err)
	}
	return false
}

func (versionmanager *VersionManager) ActivateProvisional(version, path string) {
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()

	entry, ok := versionmanager.state.Versions[version]
	if ok == false {
		entry = &VersionEntry{
			Path:         path,
			RegisteredAt: time.Now(),
		}
		versionmanager.state.Versions[version] = entry
	} else if entry.Path == "" {
		entry.Path = path
	}

	entry.State = StateProvisional
	entry.BlacklistedAt = time.Time{}

	versionmanager.state.ActiveVersion = version
	versionmanager.snapshotState()
	logger.Warnf("Provisionally activated %s — canary did not pass; trusting based on real traffic", version)
}

func (versionmanager *VersionManager) GetLastGitHubCheck() time.Time {
	versionmanager.mu.RLock()
	defer versionmanager.mu.RUnlock()
	return versionmanager.state.LastGitHubCheck
}

func (versionmanager *VersionManager) SetLastGitHubCheck(t time.Time) {
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()
	versionmanager.state.LastGitHubCheck = t
	versionmanager.snapshotState()
}

func (versionmanager *VersionManager) SaveSuccess(version, videoID string) {
	var dirs []string
	defer func() {
		removeDirectories(dirs)
	}()
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()

	entry, ok := versionmanager.state.Versions[version]
	if ok == false {
		return
	}

	entry.Successes++
	entry.LastSuccess = time.Now()

	if videoID != "" {
		versionmanager.addRecentCanaryID(videoID)
	}

	if entry.State == StateProvisional && version == versionmanager.state.ActiveVersion && entry.Successes >= stableSuccessCount {
		entry.State = StateActive
		logger.Infof("Provisional version %s promoted to Active after %d real successes", version, entry.Successes)
	}

	if version == versionmanager.state.ActiveVersion && entry.Successes == stableSuccessCount {
		logger.Debugf("Active version %s reached %d successes, running cleanup", version, stableSuccessCount)
		dirs = versionmanager.cleanupOldVersions()
	}

	versionmanager.snapshotState()
}

func (versionmanager *VersionManager) SaveError(version, videoID string, errMsg string) {

	if IsDefinitiveUnavailable(errMsg) == true || IsNetworkError(errMsg) == true || IsRateLimitError(errMsg) == true || IsBotCheckError(errMsg) == true {
		return
	}

	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()

	entry, ok := versionmanager.state.Versions[version]
	if ok == false {
		return
	}

	now := time.Now()
	cutoff := now.Add(-rollbackWindow)

	fresh := make([]ErrorRecord, 0, len(entry.Errors))
	for _, e := range entry.Errors {
		if e.Time.After(cutoff) == true {
			fresh = append(fresh, e)
		}
	}
	entry.Errors = fresh

	if videoID != "" {
		for _, e := range entry.Errors {
			if e.VideoID == videoID {
				return
			}
		}
	}

	entry.Errors = append(entry.Errors, ErrorRecord{
		VideoID: videoID,
		Time:    now,
	})

	logger.Debugf("Saved error for version %s (video: %s), %d errors in window", version, videoID, len(entry.Errors))
	versionmanager.snapshotState()
}

func (versionmanager *VersionManager) IsActiveFailing() bool {
	versionmanager.mu.RLock()
	defer versionmanager.mu.RUnlock()

	return versionmanager.shouldRollback()
}

func (versionmanager *VersionManager) shouldRollback() bool {
	entry, ok := versionmanager.state.Versions[versionmanager.state.ActiveVersion]
	if ok == false {
		return false
	}

	cutoff := time.Now().Add(-rollbackWindow)
	recentErrors := 0
	for _, e := range entry.Errors {
		if e.Time.After(cutoff) == true {
			recentErrors++
		}
	}

	return recentErrors >= rollbackThreshold
}

func ChannelOf(version string) string {
	if strings.Count(version, ".") >= 3 {
		return config.YtDlpChannelNightly
	}
	return config.YtDlpChannelStable
}

var configuredChannelFn = resolveChannel

func ConfiguredChannel() string {
	return configuredChannelFn()
}

func resolveChannel() string {
	cfg := config.GetConfig()
	if cfg == nil || cfg.YtDlpChannel == "" {
		return config.YtDlpChannelAuto
	}
	return cfg.YtDlpChannel
}

func (versionmanager *VersionManager) selectBestVersion() string {
	channel := ConfiguredChannel()

	var preferred, fallback []string
	for ver, entry := range versionmanager.state.Versions {
		if entry.State == StateBlacklisted || entry.Successes == 0 || ver == versionmanager.state.ActiveVersion {
			continue
		}
		if channel == config.YtDlpChannelAuto || ChannelOf(ver) == channel {
			preferred = append(preferred, ver)
		} else {
			fallback = append(fallback, ver)
		}
	}

	candidates := preferred
	if len(candidates) == 0 {
		candidates = fallback
	}
	if len(candidates) == 0 {
		return versionmanager.state.ActiveVersion
	}

	sort.Sort(sort.Reverse(sort.StringSlice(candidates)))
	return candidates[0]
}

func (versionmanager *VersionManager) ActiveBinaryPath() string {
	versionmanager.mu.RLock()
	shouldUpdate := versionmanager.shouldUpdateActiveVersion()
	versionmanager.mu.RUnlock()
	if shouldUpdate == true {
		versionmanager.updateActiveVersion()
	}

	versionmanager.mu.RLock()
	entry, ok := versionmanager.state.Versions[versionmanager.state.ActiveVersion]
	path := ""
	if ok == true {
		path = entry.Path
	}
	versionmanager.mu.RUnlock()

	if ok == true {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		logger.Errorf("Active binary %s missing on disk; falling back to legacy path", path)
	}

	return GetLegacyBinaryPath()
}

func (versionmanager *VersionManager) shouldUpdateActiveVersion() bool {
	if bestVerified := versionmanager.findBestVerified(); bestVerified > versionmanager.state.ActiveVersion {
		return true
	}
	return versionmanager.shouldRollback() == true && versionmanager.selectBestVersion() != versionmanager.state.ActiveVersion
}

func (versionmanager *VersionManager) updateActiveVersion() {
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()

	versionmanager.tryPromoteVerified()

	if versionmanager.shouldRollback() == true {
		best := versionmanager.selectBestVersion()
		if best != versionmanager.state.ActiveVersion {
			logger.Warnf("Rolling back from %s to %s", versionmanager.state.ActiveVersion, best)

			if entry, ok := versionmanager.state.Versions[versionmanager.state.ActiveVersion]; ok == true {
				entry.State = StateBlacklisted
				entry.BlacklistedAt = time.Now()
			}

			if entry, ok := versionmanager.state.Versions[best]; ok == true {
				entry.State = StateActive
			}
			versionmanager.state.ActiveVersion = best
			versionmanager.snapshotState()
		}
	}
}

func (versionmanager *VersionManager) findBestVerified() string {
	var bestVerified string
	for ver, entry := range versionmanager.state.Versions {
		if entry.State == StateVerified {
			if bestVerified == "" || ver > bestVerified {
				bestVerified = ver
			}
		}
	}
	return bestVerified
}

func (versionmanager *VersionManager) tryPromoteVerified() {
	bestVerified := versionmanager.findBestVerified()
	if bestVerified == "" || bestVerified <= versionmanager.state.ActiveVersion {
		return
	}

	logger.Infof("Promoting verified version %s to active (was %s)", bestVerified, versionmanager.state.ActiveVersion)

	if old, ok := versionmanager.state.Versions[versionmanager.state.ActiveVersion]; ok == true {
		if old.State == StateActive {
			old.State = StateVerified
		}
	}

	versionmanager.state.Versions[bestVerified].State = StateActive
	versionmanager.state.ActiveVersion = bestVerified
	versionmanager.snapshotState()
}

func (versionmanager *VersionManager) Cleanup() {
	var dirs []string
	defer func() {
		removeDirectories(dirs)
	}()
	defer versionmanager.writePendingState()
	versionmanager.mu.Lock()
	defer versionmanager.mu.Unlock()
	dirs = versionmanager.cleanupOldVersions()
}

func (versionmanager *VersionManager) cleanupOldVersions() []string {
	active := versionmanager.state.ActiveVersion
	fallback := versionmanager.selectBestVersion()

	var toDelete []string
	keptRecords := make(map[string]bool)
	for ver, entry := range versionmanager.state.Versions {

		if ver == active || ver == fallback {
			continue
		}

		shouldDelete := false
		reason := ""

		switch entry.State {
		case StateBlacklisted:
			_, statErr := os.Stat(entry.Path)
			isExpired := time.Since(entry.BlacklistedAt) > blacklistRetention
			keptRecords[ver] = isExpired == false
			shouldDelete = statErr == nil || isExpired == true
			reason = "blacklisted"
		case StateVerified:

			if ver < active {
				shouldDelete = true
				reason = "superseded verified"
			}
		case StatePending:

			if time.Since(entry.RegisteredAt) > stalePendingTimeout {
				shouldDelete = true
				reason = "stale pending"
			}
		default:

			if entry.Successes > 0 && ver < fallback {
				shouldDelete = true
				reason = "old working below fallback"
			}
		}

		if shouldDelete == true {
			toDelete = append(toDelete, ver)
			logger.Debugf("Marking %s for cleanup: %s", ver, reason)
		}
	}

	return versionmanager.removeVersions(toDelete, keptRecords)
}

func (versionmanager *VersionManager) removeVersions(toDelete []string, keptRecords map[string]bool) []string {
	dirs := make([]string, 0, len(toDelete))
	for _, ver := range toDelete {
		dirs = append(dirs, filepath.Dir(versionmanager.state.Versions[ver].Path))
		if keptRecords[ver] == false {
			delete(versionmanager.state.Versions, ver)
		}
	}

	if len(toDelete) > 0 {
		versionmanager.snapshotState()
		logger.Debugf("Cleanup complete: removed %d version(s), %d remaining", len(toDelete), len(versionmanager.state.Versions))
	}
	return dirs
}

func removeDirectories(dirs []string) {
	for _, dir := range dirs {
		if err := os.RemoveAll(dir); err != nil {
			logger.Debugf("Failed to remove directory %s: %v", dir, err)
		} else {
			logger.Debugf("Removed version directory: %s", dir)
		}
	}
}
