package ytdlp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os/exec"
	"time"

	"noraegaori/internal/dependency"
	"noraegaori/internal/logger"
	"noraegaori/internal/priority"
)

const canaryAudioFormat = "bestaudio/best"

var fixedCanaryIDs = []string{
	"jNQXAC9IVRw",
	"BaW_jenozKc",
}

func isFixedCanaryID(candidate string) bool {
	for _, fixed := range fixedCanaryIDs {
		if fixed == candidate {
			return true
		}
	}
	return false
}

func isVideoID(candidate string) bool {
	if len(candidate) != videoIDLength {
		return false
	}
	for _, r := range candidate {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func (versionmanager *VersionManager) addRecentCanaryID(videoID string) {

	for _, id := range versionmanager.state.RecentCanaryIDs {
		if id == videoID {
			return
		}
	}
	versionmanager.state.RecentCanaryIDs = append(versionmanager.state.RecentCanaryIDs, videoID)
	if len(versionmanager.state.RecentCanaryIDs) > recentCanaryLimit {
		versionmanager.state.RecentCanaryIDs = versionmanager.state.RecentCanaryIDs[len(versionmanager.state.RecentCanaryIDs)-recentCanaryLimit:]
	}
}

func (versionmanager *VersionManager) getCanaryIDs() []string {
	versionmanager.mu.RLock()
	defer versionmanager.mu.RUnlock()

	ids := make([]string, 0, len(fixedCanaryIDs)+canaryTestCount)

	if len(versionmanager.state.RecentCanaryIDs) > 0 {
		recentIDs := make([]string, len(versionmanager.state.RecentCanaryIDs))
		copy(recentIDs, versionmanager.state.RecentCanaryIDs)
		rand.Shuffle(len(recentIDs), func(i, j int) { recentIDs[i], recentIDs[j] = recentIDs[j], recentIDs[i] }) // #nosec G404

		count := canaryTestCount
		if count > len(recentIDs) {
			count = len(recentIDs)
		}
		ids = append(ids, recentIDs[:count]...)
	}

	return append(ids, fixedCanaryIDs...)
}

type canaryResult struct {
	videoID      string
	success      bool
	network      bool
	inconclusive bool
	errMsg       string
}

func (versionmanager *VersionManager) RunCanary(version string) (passed bool, networkError bool) {
	versionmanager.mu.RLock()
	entry, ok := versionmanager.state.Versions[version]
	if ok == false {
		versionmanager.mu.RUnlock()
		return false, false
	}
	binaryPath := entry.Path
	versionmanager.mu.RUnlock()

	ids := versionmanager.getCanaryIDs()
	logger.Debugf("Running canary for %s with %d video(s)", version, len(ids))

	var (
		networkCount          int
		inconclusiveCount     int
		hardFailCount         int
		recentCanaryFailCount int
		lastFailure           string
	)

	for _, id := range ids {
		result := versionmanager.testExtraction(binaryPath, id)
		switch {
		case result.success == true:
			logger.Debugf("Canary PASSED for %s", version)
			return true, false
		case result.network == true:
			logger.Debugf("Canary network error for %s: %s", version, result.errMsg)
			networkCount++
		case result.inconclusive == true:
			logger.Debugf("Canary inconclusive for %s (not a binary problem): %s", version, result.errMsg)
			inconclusiveCount++
		default:
			logger.Debugf("Canary video %s failed for %s: %s", id, version, result.errMsg)
			hardFailCount++
			lastFailure = result.errMsg
			if isFixedCanaryID(id) == false {
				recentCanaryFailCount++
				if recentCanaryFailCount >= recentCanaryFailureLimit {
					logger.Debugf("Canary FAILED for %s: %d recently played videos failed: %s", version, recentCanaryFailCount, lastFailure)
					return false, false
				}
			}
		}
	}

	if hardFailCount > 0 {
		logger.Debugf("Canary FAILED for %s (%d/%d videos): %s", version, hardFailCount, len(ids), lastFailure)
		return false, false
	}

	if networkCount > 0 && inconclusiveCount == 0 {

		logger.Debugf("All canary tests for %s hit network errors; version stays pending", version)
		return false, true
	}

	logger.Debugf("Canary inconclusive for %s — no testable videos but no evidence of binary breakage", version)
	return true, false
}

func (versionmanager *VersionManager) testExtraction(binaryPath, videoID string) canaryResult {
	if isVideoID(videoID) == false {
		return canaryResult{videoID: videoID, inconclusive: true, errMsg: "not a video ID"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	url := fmt.Sprintf("https://www.youtube.com/watch?v=%s", videoID)
	args := []string{"-f", canaryAudioFormat, "--dump-json", "--no-playlist", "--no-warnings", url}

	if rt := dependency.JsRuntimeArg(); rt != "" {
		args = append([]string{"--js-runtimes", rt}, args...)
	}

	args, removeCookies := AddYouTubeCookies(args)
	defer removeCookies()

	output, errMsg, err := runCanaryCommand(ctx, binaryPath, args)
	if err != nil {
		if IsNetworkError(errMsg) == true || IsBotCheckError(errMsg) == true || ctx.Err() != nil {
			return canaryResult{videoID: videoID, network: true, errMsg: errMsg}
		}
		if IsDefinitiveUnavailable(errMsg) == true {
			return canaryResult{videoID: videoID, inconclusive: true, errMsg: errMsg}
		}
		return canaryResult{videoID: videoID, errMsg: errMsg}
	}

	var info struct {
		ID      string `json:"id"`
		URL     string `json:"url"`
		Formats []struct {
			URL string `json:"url"`
		} `json:"formats"`
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return canaryResult{videoID: videoID, errMsg: "invalid JSON output"}
	}
	streamURL := info.URL
	if streamURL == "" && len(info.Formats) > 0 {
		streamURL = info.Formats[len(info.Formats)-1].URL
	}
	if streamURL == "" {
		return canaryResult{videoID: videoID, errMsg: "extractor returned no id, formats, or url"}
	}

	if probeErr := probeStreamReachable(ctx, streamURL); probeErr != nil {
		if IsNetworkError(probeErr.Error()) == true || ctx.Err() != nil {
			return canaryResult{videoID: videoID, network: true, errMsg: probeErr.Error()}
		}
		return canaryResult{videoID: videoID, errMsg: probeErr.Error()}
	}

	return canaryResult{videoID: videoID, success: true}
}

func runCanaryCommand(ctx context.Context, binaryPath string, args []string) ([]byte, string, error) {
	var output, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, binaryPath, args...) // #nosec G204
	cmd.Stdout = &output
	cmd.Stderr = &stderr
	err := cmd.Start()
	if err == nil {
		priority.Lower(cmd.Process)
		err = cmd.Wait()
	}
	if err == nil {
		return output.Bytes(), "", nil
	}

	errMsg := err.Error()
	if _, ok := err.(*exec.ExitError); ok == true {
		errMsg = stderr.String()
	}
	return output.Bytes(), errMsg, err
}

func probeStreamReachable(ctx context.Context, streamURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("stream URL returned HTTP %d", resp.StatusCode)
	}

	buf := make([]byte, 512)
	if _, err := io.ReadFull(resp.Body, buf); err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return fmt.Errorf("stream URL produced no data: %w", err)
	}
	return nil
}
