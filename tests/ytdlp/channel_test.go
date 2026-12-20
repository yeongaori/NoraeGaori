package ytdlp_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"noraegaori/tests/testutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noraegaori/internal/config"
	"noraegaori/internal/ytdlp"
)

func useChannel(t *testing.T, channel string) {
	t.Helper()

	testutil.Swap(t, ytdlp.HookConfiguredChannelFn, func() string { return channel })
}

func TestChannelOfTagShape(t *testing.T) {
	cases := map[string]string{
		"2026.07.04":        config.YtDlpChannelStable,
		"2026.06.09":        config.YtDlpChannelStable,
		"2026.08.18.122307": config.YtDlpChannelNightly,
		"2026.01.01.000000": config.YtDlpChannelNightly,
	}

	for version, want := range cases {
		if got := ytdlp.ChannelOf(version); got != want {
			t.Errorf("ChannelOf(%q) = %q, want %q", version, got, want)
		}
	}
}

func TestReleasesURLChannel(t *testing.T) {
	if repo := ytdlp.HookLatestReleaseRepo(config.YtDlpChannelNightly); repo.Repo != ytdlp.HookNightlyRepo || repo.APIURL != ytdlp.HookGithubAPI || repo.WebURL != ytdlp.HookGithubWeb {
		t.Errorf("got %+v, want the nightly repo on api.github.com and github.com", repo)
	}
	if strings.Contains(ytdlp.HookReleasesURL(config.YtDlpChannelNightly), "yt-dlp-nightly-builds") == false {
		t.Errorf("got %q, want the nightly repo", ytdlp.HookReleasesURL(config.YtDlpChannelNightly))
	}

	if repo := ytdlp.HookLatestReleaseRepo(config.YtDlpChannelStable); repo.Repo != ytdlp.HookStableRepo {
		t.Errorf("got %+v, want the stable repo", repo)
	}
	if strings.HasSuffix(ytdlp.HookReleasesURL(config.YtDlpChannelStable), "/repos/yt-dlp/yt-dlp/releases") == false {
		t.Errorf("got %q, want the stable releases endpoint", ytdlp.HookReleasesURL(config.YtDlpChannelStable))
	}

	if strings.HasSuffix(ytdlp.HookReleasesURL(config.YtDlpChannelAuto), "/repos/yt-dlp/yt-dlp/releases") == false {
		t.Errorf("got %q, want auto to start from stable", ytdlp.HookReleasesURL(config.YtDlpChannelAuto))
	}
}

func TestSelectBestVersionChannel(t *testing.T) {
	versionmanager := createVersionManager(t)
	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/a/yt-dlp", State: ytdlp.StateVerified, Successes: 5})
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/b/yt-dlp", State: ytdlp.StateVerified, Successes: 5})

	useChannel(t, config.YtDlpChannelNightly)
	if got := versionmanager.HookSelectBestVersion(); got != "2026.08.18.122307" {
		t.Errorf("got %q on the nightly channel, want the nightly build", got)
	}

	useChannel(t, config.YtDlpChannelStable)
	if got := versionmanager.HookSelectBestVersion(); got != "2026.07.04" {
		t.Errorf("got %q on the stable channel, want the stable build", got)
	}
}

func TestSelectBestVersionAcross(t *testing.T) {
	versionmanager := createVersionManager(t)
	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/a/yt-dlp", State: ytdlp.StateVerified, Successes: 5})

	useChannel(t, config.YtDlpChannelNightly)

	if got := versionmanager.HookSelectBestVersion(); got != "2026.07.04" {
		t.Errorf("got %q, want the stable build: a usable binary beats channel purity when rolling back", got)
	}
}

func TestSelectBestVersionBlacklist(t *testing.T) {
	versionmanager := createVersionManager(t)
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/a/yt-dlp", State: ytdlp.StateBlacklisted, Successes: 5})
	addVersion(versionmanager, "2026.08.17.000000", &ytdlp.VersionEntry{Path: "lib/b/yt-dlp", State: ytdlp.StateVerified, Successes: 2})

	useChannel(t, config.YtDlpChannelNightly)

	if got := versionmanager.HookSelectBestVersion(); got != "2026.08.17.000000" {
		t.Errorf("got %q, want the older nightly that is not blacklisted", got)
	}
}

func captureAttempts(t *testing.T, onAttempt func(channel string)) *[]string {
	t.Helper()

	attempts := []string{}
	testutil.Swap(t, ytdlp.HookUpdateChannelFn, func(channel string, force bool) (ytdlp.HookChannelOutcome, error) {
		attempts = append(attempts, channel)
		if onAttempt != nil {
			onAttempt(channel)
		}
		return ytdlp.HookChannelOutcome{}, nil
	})

	return &attempts
}

func useVersionManager(t *testing.T) *ytdlp.VersionManager {
	t.Helper()

	versionmanager := createVersionManager(t)
	testutil.Swap(t, ytdlp.HookVersionMgr, versionmanager)

	return versionmanager
}

func TestUpdateYtDlpStaysStable(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	versionmanager := useVersionManager(t)

	attempts := captureAttempts(t, func(string) {
		addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/s/yt-dlp", State: ytdlp.StateActive})
		versionmanager.HookState().ActiveVersion = "2026.07.04"
	})

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	if len(*attempts) != 1 || (*attempts)[0] != config.YtDlpChannelStable {
		t.Errorf("got attempts %v, want stable only: nightly must not be touched while stable works", *attempts)
	}
}

func TestUpdateYtDlpBrokenStable(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	versionmanager := useVersionManager(t)
	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/s/yt-dlp", State: ytdlp.StateBlacklisted})

	attempts := captureAttempts(t, func(channel string) {
		if channel == config.YtDlpChannelNightly {
			addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/n/yt-dlp", State: ytdlp.StateActive})
			versionmanager.HookState().ActiveVersion = "2026.08.18.122307"
		}
	})

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	want := []string{config.YtDlpChannelStable, config.YtDlpChannelNightly}
	if len(*attempts) != 2 || (*attempts)[0] != want[0] || (*attempts)[1] != want[1] {
		t.Errorf("got attempts %v, want %v: stable must be tried first, then nightly", *attempts, want)
	}
}

func TestUpdateYtDlpReturnsToStable(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	versionmanager := useVersionManager(t)

	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/s/yt-dlp", State: ytdlp.StateBlacklisted})
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/n/yt-dlp", State: ytdlp.StateActive})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"

	attempts := captureAttempts(t, func(channel string) {
		if channel == config.YtDlpChannelStable {
			addVersion(versionmanager, "2026.09.01", &ytdlp.VersionEntry{Path: "lib/s2/yt-dlp", State: ytdlp.StateActive})
			versionmanager.HookState().ActiveVersion = "2026.09.01"
		}
	})

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	if len(*attempts) != 1 || (*attempts)[0] != config.YtDlpChannelStable {
		t.Errorf("got attempts %v, want stable only once a healthy stable exists", *attempts)
	}
	if got := versionmanager.GetActiveVersion(); got != "2026.09.01" {
		t.Errorf("got active %q, want the bot to move back onto stable", got)
	}
}

func TestUpdateYtDlpProvisionalStable(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	versionmanager := useVersionManager(t)

	attempts := captureAttempts(t, func(channel string) {
		if channel == config.YtDlpChannelStable {
			addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/s/yt-dlp", State: ytdlp.StateProvisional})
			versionmanager.HookState().ActiveVersion = "2026.07.04"
		}
	})

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	if len(*attempts) != 2 {
		t.Errorf("got attempts %v, want nightly tried too: a provisional stable never passed its canary", *attempts)
	}
}

func TestUpdateYtDlpPinnedChannel(t *testing.T) {
	useChannel(t, config.YtDlpChannelNightly)
	useVersionManager(t)

	attempts := captureAttempts(t, nil)

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	if len(*attempts) != 1 || (*attempts)[0] != config.YtDlpChannelNightly {
		t.Errorf("got attempts %v, want the pinned nightly channel only", *attempts)
	}
}

func TestProbeStreamReachableServed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, 4096))
	}))
	defer server.Close()

	if err := ytdlp.HookProbeStreamReachable(context.Background(), server.URL); err != nil {
		t.Errorf("probeStreamReachable returned %v, want nil for a served stream", err)
	}
}

func TestProbeStreamReachable403(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	err := ytdlp.HookProbeStreamReachable(context.Background(), server.URL)
	if err == nil {
		t.Fatal("got nil, want a rejection: a 403 stream URL is exactly the failure playback hits")
	}
	if strings.Contains(err.Error(), "403") == false {
		t.Errorf("error %q does not name the status code", err)
	}
}

func TestProbeStreamReachableNoRange(t *testing.T) {
	var sawRange string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRange = r.Header.Get("Range")
		w.Write(make([]byte, 1024))
	}))
	defer server.Close()

	if err := ytdlp.HookProbeStreamReachable(context.Background(), server.URL); err != nil {
		t.Fatalf("probeStreamReachable returned %v, want nil", err)
	}

	if sawRange != "" {
		t.Errorf("probe sent Range=%q; it must match ffmpeg, which sends none and is what googlevideo rejects", sawRange)
	}
}

func TestGetCanaryIDsPlayedFirst(t *testing.T) {
	versionmanager := createVersionManager(t)
	versionmanager.HookState().RecentCanaryIDs = []string{"playedA", "playedB"}

	ids := versionmanager.HookGetCanaryIDs()
	if len(ids) == 0 {
		t.Fatal("got no canary videos")
	}

	for _, fixed := range *ytdlp.HookFixedCanaryIDs {
		if ids[0] == fixed {
			t.Fatalf("canary starts with the fixed video %q; RunCanary stops at the first success, so an unrepresentative video would mask a broken extractor", fixed)
		}
	}

	found := map[string]bool{}
	for _, id := range ids {
		found[id] = true
	}
	for _, fixed := range *ytdlp.HookFixedCanaryIDs {
		if found[fixed] == false {
			t.Errorf("fixed video %q was dropped; it is the fallback when nothing has played yet", fixed)
		}
	}
}

func TestGetCanaryIDsFreshInstall(t *testing.T) {
	versionmanager := createVersionManager(t)

	ids := versionmanager.HookGetCanaryIDs()
	if len(ids) != len(*ytdlp.HookFixedCanaryIDs) {
		t.Errorf("got %v, want exactly the fixed videos when nothing has played yet", ids)
	}
}

func TestIsActiveHealthyFailures(t *testing.T) {
	versionmanager := useVersionManager(t)
	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/s/yt-dlp", State: ytdlp.StateActive, Successes: 400})
	versionmanager.HookState().ActiveVersion = "2026.07.04"

	if ytdlp.HookIsActiveHealthy() == false {
		t.Fatal("a canary-verified active version should start healthy")
	}

	for _, video := range []string{"vidA", "vidB", "vidC"} {
		versionmanager.SaveError("2026.07.04", video, "ffmpeg produced no audio: exit status 8: 403 Forbidden")
	}

	if ytdlp.HookIsActiveHealthy() == true {
		t.Error("still healthy after repeated playback failures: the auto policy would never leave the broken version")
	}
}

func TestUpdateYtDlpNightlyHealthy(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	versionmanager := useVersionManager(t)
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/n/yt-dlp", State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"

	attempts := captureAttempts(t, nil)

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	if len(*attempts) != 1 || (*attempts)[0] != config.YtDlpChannelStable {
		t.Errorf("got attempts %v, want stable only: a healthy nightly must not re-probe nightly on every check", *attempts)
	}
}

func TestUpdateYtDlpStableCanary(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	versionmanager := useVersionManager(t)
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/n/yt-dlp", State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"

	attempts := []string{}
	testutil.Swap(t, ytdlp.HookUpdateChannelFn, func(channel string, force bool) (ytdlp.HookChannelOutcome, error) {
		attempts = append(attempts, channel)
		return *ytdlp.HookCreateChannelOutcome(&ytdlp.HookChannelOutcomeFields{CanaryFailed: channel == config.YtDlpChannelStable}), nil
	})

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	if len(attempts) != 2 || attempts[1] != config.YtDlpChannelNightly {
		t.Errorf("got attempts %v, want nightly tried after stable failed its canary even though the active version is healthy", attempts)
	}
}

func TestUpdateYtDlpBothFail(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	useVersionManager(t)
	stableErr := errors.New("stable release unreachable")
	nightlyErr := errors.New("nightly release unreachable")
	testutil.Swap(t, ytdlp.HookUpdateChannelFn, func(channel string, force bool) (ytdlp.HookChannelOutcome, error) {
		if channel == config.YtDlpChannelStable {
			return ytdlp.HookChannelOutcome{}, stableErr
		}
		return ytdlp.HookChannelOutcome{}, nightlyErr
	})

	_, err := ytdlp.UpdateYtDlp(false)
	if errors.Is(err, stableErr) == false {
		t.Errorf("got %v, want the stable channel error kept", err)
	}
	if errors.Is(err, nightlyErr) == false {
		t.Errorf("got %v, want the nightly channel error kept", err)
	}
}

func TestUpdateYtDlpDropsStableError(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	useVersionManager(t)
	testutil.Swap(t, ytdlp.HookUpdateChannelFn, func(channel string, force bool) (ytdlp.HookChannelOutcome, error) {
		if channel == config.YtDlpChannelStable {
			return ytdlp.HookChannelOutcome{}, errors.New("stable release unreachable")
		}
		return *ytdlp.HookCreateChannelOutcome(&ytdlp.HookChannelOutcomeFields{Updated: true}), nil
	})

	updated, err := ytdlp.UpdateYtDlp(false)
	if err != nil {
		t.Errorf("got %v, want nil once nightly succeeded", err)
	}
	if updated == false {
		t.Error("got updated=false, want the nightly update reported")
	}
}

func TestUpdateYtDlpPlaybackFailures(t *testing.T) {
	useChannel(t, config.YtDlpChannelAuto)
	versionmanager := useVersionManager(t)
	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/s/yt-dlp", State: ytdlp.StateActive, Successes: 400})
	versionmanager.HookState().ActiveVersion = "2026.07.04"

	for _, video := range []string{"vidA", "vidB", "vidC"} {
		versionmanager.SaveError("2026.07.04", video, "ffmpeg produced no audio: exit status 8: 403 Forbidden")
	}

	attempts := captureAttempts(t, nil)

	if _, err := ytdlp.UpdateYtDlp(false); err != nil {
		t.Fatalf("UpdateYtDlp returned %v, want nil", err)
	}

	if len(*attempts) != 2 || (*attempts)[1] != config.YtDlpChannelNightly {
		t.Errorf("got attempts %v, want stable then nightly once stable is failing playback", *attempts)
	}
}

func TestRequestUpdateCheckAsync(t *testing.T) {
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			ytdlp.RequestUpdateCheck()
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RequestUpdateCheck blocked with no reader draining the channel")
	}
}

func stubLatestRelease(t *testing.T, release *ytdlp.GitHubRelease) {
	t.Helper()

	testutil.Swap(t, ytdlp.HookGetLatestReleaseFn, func(channel string) (*ytdlp.GitHubRelease, error) {
		return release, nil
	})
}

func stubLatestVersion(t *testing.T, version string) {
	t.Helper()

	stubLatestRelease(t, &ytdlp.GitHubRelease{TagName: version})
}

func TestUpdateFromChannelHealthy(t *testing.T) {
	versionmanager := useVersionManager(t)
	stubLatestVersion(t, "2026.07.04")
	stubCanary(t, true, false)

	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: writeFakeBinary(t, filepath.Join("lib", "yt-dlp-2026.07.04"), "echo 2026.07.04"), State: ytdlp.StateVerified})
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/n/yt-dlp", State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"

	outcome, err := ytdlp.HookUpdateFromChannel(config.YtDlpChannelStable, false)
	if err != nil {
		t.Fatalf("updateFromChannel returned %v, want nil", err)
	}
	if *outcome.HookUpdated() == true || *outcome.HookCanaryFailed() == true {
		t.Errorf("got %+v, want a zero outcome: nothing should happen while the active version is healthy", outcome)
	}
	if got := versionmanager.GetActiveVersion(); got != "2026.08.18.122307" {
		t.Errorf("got active %q, want the healthy version kept rather than an older verified release re-adopted", got)
	}
}

func TestUpdateFromChannelFailing(t *testing.T) {
	versionmanager := useVersionManager(t)
	stubLatestVersion(t, "2026.07.04")
	stubCanary(t, true, false)

	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: writeFakeBinary(t, filepath.Join("lib", "yt-dlp-2026.07.04"), "echo 2026.07.04"), State: ytdlp.StateVerified})
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/n/yt-dlp", State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"

	for _, video := range []string{"vidA", "vidB", "vidC"} {
		versionmanager.SaveError("2026.08.18.122307", video, "ffmpeg produced no audio: exit status 8: 403 Forbidden")
	}

	outcome, err := ytdlp.HookUpdateFromChannel(config.YtDlpChannelStable, false)
	if err != nil {
		t.Fatalf("updateFromChannel returned %v, want nil", err)
	}
	if *outcome.HookUpdated() == false {
		t.Error("got updated=false, want the verified stable re-adopted once the active version is failing playback")
	}
	if got := versionmanager.GetActiveVersion(); got != "2026.07.04" {
		t.Errorf("got active %q, want the bot moved back onto the verified stable", got)
	}
}

func TestUpdateFromChannelOnDisk(t *testing.T) {
	versionmanager := useVersionManager(t)
	stubLatestVersion(t, "2026.08.19")
	stubCanary(t, true, false)

	addVersion(versionmanager, "2026.08.19", &ytdlp.VersionEntry{Path: writeFakeBinary(t, filepath.Join("lib", "yt-dlp-2026.08.19"), "echo 2026.08.19"), State: ytdlp.StatePending})
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: "lib/n/yt-dlp", State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"

	outcome, err := ytdlp.HookUpdateFromChannel(config.YtDlpChannelStable, false)
	if err != nil {
		t.Fatalf("updateFromChannel returned %v, want nil", err)
	}
	if *outcome.HookUpdated() == false {
		t.Error("got updated=false, want a pending release whose binary is on disk to be canaried and activated")
	}
	if got := versionmanager.GetActiveVersion(); got != "2026.08.19" {
		t.Errorf("got active %q, want the freshly verified release", got)
	}
}

func TestUpdateFromChannelBlacklisted(t *testing.T) {
	versionmanager := useVersionManager(t)
	stubLatestVersion(t, "2026.08.19")

	addVersion(versionmanager, "2026.08.19", &ytdlp.VersionEntry{Path: "lib/b/yt-dlp", State: ytdlp.StateBlacklisted})
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: writeFakeBinary(t, filepath.Join("lib", "yt-dlp-2026.08.18.122307"), "echo 2026.08.18.122307"), State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"

	testutil.Swap(t, ytdlp.HookGetReleasesFn, func(channel string, perPage int) ([]*ytdlp.GitHubRelease, error) {
		t.Error("the fallback chain ran even though a usable binary is installed")
		return nil, nil
	})

	outcome, err := ytdlp.HookUpdateFromChannel(config.YtDlpChannelStable, false)
	if err != nil {
		t.Fatalf("updateFromChannel returned %v, want nil", err)
	}
	if *outcome.HookCanaryFailed() == false {
		t.Error("got canaryFailed=false, want a blacklisted latest reported so the other channel is tried")
	}
	if *outcome.HookUpdated() == true {
		t.Error("got updated=true, want false")
	}
}

func TestUpdateFromChannelCleanedBlacklist(t *testing.T) {
	versionmanager := useVersionManager(t)
	stubLatestVersion(t, "2026.08.19")

	rejected := writeFakeBinary(t, filepath.Join("lib", "yt-dlp-2026.08.19"), "echo 2026.08.19")
	addVersion(versionmanager, "2026.08.19", &ytdlp.VersionEntry{Path: rejected, State: ytdlp.StateBlacklisted, BlacklistedAt: time.Now()})
	addVersion(versionmanager, "2026.08.18.122307", &ytdlp.VersionEntry{Path: writeFakeBinary(t, filepath.Join("lib", "yt-dlp-2026.08.18.122307"), "echo 2026.08.18.122307"), State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.18.122307"
	versionmanager.Cleanup()

	outcome, err := ytdlp.HookUpdateFromChannel(config.YtDlpChannelStable, false)
	if err != nil {
		t.Fatalf("updateFromChannel returned %v, want nil", err)
	}
	if *outcome.HookCanaryFailed() == false {
		t.Error("got canaryFailed=false, want a blacklisted latest reported so the other channel is tried")
	}
}

func TestUpdateFromChannelInstalls(t *testing.T) {
	versionmanager := useVersionManager(t)
	stubCanary(t, true, false)
	stubLatestRelease(t, serveInstallables(t, "2026.09.01")[0])

	addVersion(versionmanager, "2026.08.19", &ytdlp.VersionEntry{Path: "lib/o/yt-dlp", State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.19"

	outcome, err := ytdlp.HookUpdateFromChannel(config.YtDlpChannelStable, false)
	if err != nil {
		t.Fatalf("updateFromChannel returned %v, want nil", err)
	}
	if *outcome.HookUpdated() == false {
		t.Error("got updated=false, want a brand new release downloaded and activated")
	}

	if got := versionmanager.GetActiveVersion(); got != "2026.09.01" {
		t.Errorf("got active %q, want the newly installed release", got)
	}
	if _, statErr := os.Stat(ytdlp.VersionedBinaryPath("2026.09.01")); statErr != nil {
		t.Errorf("the release was activated but no binary reached disk: %v", statErr)
	}
}

func TestUpdateFromChannelBadDownload(t *testing.T) {
	versionmanager := useVersionManager(t)
	stubCanary(t, true, false)
	stubLatestRelease(t, serveInstallable(t, "2026.09.01", []byte("#!/bin/sh\necho 2026.09.01\n"), true))

	addVersion(versionmanager, "2026.08.19", &ytdlp.VersionEntry{Path: "lib/o/yt-dlp", State: ytdlp.StateActive, Successes: 40})
	versionmanager.HookState().ActiveVersion = "2026.08.19"

	if _, err := ytdlp.HookUpdateFromChannel(config.YtDlpChannelStable, false); err == nil {
		t.Fatal("updateFromChannel returned nil, want an error when the download fails")
	}

	if _, ok := versionmanager.GetVersionState("2026.09.01"); ok == true {
		t.Error("a release that never downloaded was registered anyway")
	}
	if got := versionmanager.GetActiveVersion(); got != "2026.08.19" {
		t.Errorf("got active %q, want the installed version untouched by a failed download", got)
	}
}
