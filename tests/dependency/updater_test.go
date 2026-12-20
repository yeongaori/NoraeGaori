package dependency_test

import (
	"path/filepath"
	"strings"
	"testing"

	"noraegaori/internal/dependency"
	"noraegaori/internal/dependency/mirror"
	"noraegaori/tests/testutil/logtest"
)

func installableFFmpeg(t *testing.T, version string) *stubMirror {
	t.Helper()

	payload := createZip(t, map[string]string{
		"bundle/bin/ffmpeg":  script("ffmpeg version N-121234"),
		"bundle/bin/ffprobe": script("ffprobe version N-121234"),
	})
	served := serveArchive(t, payload, 200)
	return &stubMirror{label: "ffmpeg-mirror", found: &mirror.Candidate{
		Version: version,
		URL:     served.server.URL,
		SHA256:  sha256Hex(payload),
		Archive: mirror.ZipArchive,
		Members: []string{"bundle/bin/ffmpeg", "bundle/bin/ffprobe"},
	}}
}

func TestPrepareFFmpegNoBuild(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	usePath(t)
	useFFmpegTool(t, noBuildMirror("ffmpeg-github"))
	deno := installableRuntime(t, "deno", "2.9.7")
	useJsRuntimes(t, stubTool("deno", deno))

	err := dependency.HookPrepareFFmpeg(&mirror.Platform{GOOS: "linux", GOARCH: "386"})
	if err == nil || strings.Contains(err.Error(), "no download exists for linux/386; install it with the system package manager") == false {
		t.Errorf("got %v, want the no-build error with an install hint", err)
	}

	if err := dependency.Prepare(); err == nil {
		t.Error("Prepare returned nil without ffmpeg, want the bot stopped")
	}
	if deno.calls.Load() != 0 {
		t.Error("the JS runtime was resolved after the fatal ffmpeg error")
	}
}

func TestPrepareFFmpegDownloadFails(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	usePath(t)
	useFFmpegTool(t, unreachableMirror("ffmpeg-github"), unreachableMirror("btbn"))

	err := dependency.HookPrepareFFmpeg(linuxAmd64)
	if err == nil || strings.Contains(err.Error(), "the download failed: ffmpeg-github is unreachable; install it with the system package manager or check the network") == false {
		t.Errorf("got %v, want the download failure reported", err)
	}
}

func TestPrepareFFmpegOffline(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	usePath(t)
	path := writeExecutable(t, filepath.Join(dependency.HookLibDirectory, "ffmpeg-2026.09.25.1845", "ffmpeg"), script("ffmpeg version N-121234"))
	unreachable := unreachableMirror("ffmpeg-github")
	useFFmpegTool(t, unreachable)

	if err := dependency.HookPrepareFFmpeg(linuxAmd64); err != nil {
		t.Fatalf("prepareFFmpeg returned %v, want the installed build used", err)
	}
	if got := dependency.HookFfmpegSlot.HookCurrent(); got == nil || strings.HasSuffix(got.Path, path) == false {
		t.Errorf("got %+v, want the installed build", got)
	}
	if unreachable.calls.Load() != 0 {
		t.Error("the mirrors were checked although a build is installed")
	}
}

func filterList(lines ...string) string {
	return "ffmpeg version 7.1.1\nFilters:\n  | = Source or sink filter\n .. other A->A Unlike dynaudnorm, asendcmd and atempo.\n" + strings.Join(lines, "\n")
}

func TestPrepareSystemFFmpeg(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
	}{
		{"three flag columns", []string{" ... asendcmd A->A Send commands to filters.", " ..C atempo A->A Adjust audio tempo.", " TSC dynaudnorm A->A Dynamic Audio Normalizer."}},
		{"two flag columns", []string{" .. asendcmd A->A Send commands to filters.", " .. atempo A->A Adjust audio tempo.", " TS dynaudnorm A->A Dynamic Audio Normalizer."}},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			useWorkingDirectory(t)
			resetState(t)
			read := logtest.Capture(t)
			usePath(t, fakeRuntimes(t, map[string]string{"ffmpeg": filterList(tc.lines...)}))
			useFFmpegTool(t, installableFFmpeg(t, "2026.09.27.1323"))
			useJsRuntimes(t, stubTool("deno", noBuildMirror("deno-github")))

			if err := dependency.Prepare(); err != nil {
				t.Fatalf("Prepare returned %v, want nil because a missing JS runtime is only a warning", err)
			}
			if got := dependency.HookFfmpegSlot.HookCurrent(); got == nil || *got.HookIsSystem() == false {
				t.Errorf("got %+v, want the system ffmpeg", got)
			}
			if strings.Contains(read(), "No JavaScript runtime is available") == false {
				t.Errorf("got log %q, want the JS runtime warning", read())
			}
		})
	}
}

func TestPrepareFFmpegMissingFilter(t *testing.T) {
	cases := []struct {
		missing string
		lines   []string
	}{
		{"dynaudnorm", []string{" ... asendcmd A->A", " ..C atempo A->A"}},
		{"asendcmd", []string{" ..C atempo A->A", " TSC dynaudnorm A->A"}},
		{"atempo", []string{" ... asendcmd A->A", " TSC dynaudnorm A->A"}},
		{"dynaudnorm, asendcmd, atempo", nil},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.missing, func(t *testing.T) {
			useWorkingDirectory(t)
			resetState(t)
			read := logtest.Capture(t)
			usePath(t, fakeRuntimes(t, map[string]string{"ffmpeg": filterList(tc.lines...)}))
			useFFmpegTool(t, installableFFmpeg(t, "2026.09.27.1323"))

			if err := dependency.HookPrepareFFmpeg(linuxAmd64); err != nil {
				t.Fatalf("prepareFFmpeg returned %v, want nil", err)
			}
			if got := dependency.HookFfmpegSlot.HookCurrent(); got == nil || got.Version != "2026.09.27.1323" || *got.HookIsSystem() == true {
				t.Errorf("got %+v, want the downloaded build", got)
			}
			if want := "The system ffmpeg lacks " + tc.missing + ", looking for another build"; strings.Contains(read(), want) == false {
				t.Errorf("got log %q, want %q", read(), want)
			}
		})
	}
}

func TestPrepareFFmpegKeepsSystem(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	read := logtest.Capture(t)
	usePath(t, fakeRuntimes(t, map[string]string{"ffmpeg": filterList(" ... asendcmd A->A")}))
	useFFmpegTool(t, unreachableMirror("ffmpeg-github"))

	if err := dependency.HookPrepareFFmpeg(linuxAmd64); err != nil {
		t.Fatalf("prepareFFmpeg returned %v, want nil", err)
	}
	if got := dependency.HookFfmpegSlot.HookCurrent(); got == nil || *got.HookIsSystem() == false {
		t.Errorf("got %+v, want the system ffmpeg", got)
	}
	if want := "Using the system ffmpeg without dynaudnorm, atempo"; strings.Contains(read(), want) == false {
		t.Errorf("got log %q, want %q", read(), want)
	}
}

func TestPrepareFFmpegDownloads(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	usePath(t)
	useFFmpegTool(t, noBuildMirror("ffmpeg-github"), installableFFmpeg(t, "2026.09.27.1323"))

	if err := dependency.HookPrepareFFmpeg(linuxAmd64); err != nil {
		t.Fatalf("prepareFFmpeg returned %v, want the second mirror's build", err)
	}
	got := dependency.HookFfmpegSlot.HookCurrent()
	if got == nil || got.Version != "2026.09.27.1323" || *got.HookIsSystem() == true {
		t.Fatalf("got %+v, want the downloaded build", got)
	}
	if exists(filepath.Join(filepath.Dir(got.Path), "ffprobe")) == false {
		t.Error("ffprobe was not installed next to ffmpeg")
	}
}

func TestIsFFmpegUpdateDue(t *testing.T) {
	cases := map[string]bool{
		"2026.09.18.1845": false,
		"2026.09.25.1745": false,
		"2026.09.25.1844": false,
		"2026.09.25.1845": true,
		"2026.09.25.1945": true,
	}

	for latest, want := range cases {
		if got := dependency.HookIsFFmpegUpdateDue("2026.09.18.1845", latest); got != want {
			t.Errorf("isFFmpegUpdateDue(2026.09.18.1845, %s) = %v, want %v", latest, got, want)
		}
	}
	if dependency.HookIsFFmpegUpdateDue("custom", "2026.09.25.1845") == false || dependency.HookIsFFmpegUpdateDue("custom", "custom") == true {
		t.Error("an unparsable version must update only when it differs")
	}
}

func activateDownloaded(t *testing.T, s *dependency.HookSlot, toolName, version string) *dependency.Binary {
	t.Helper()

	path := writeExecutable(t, filepath.Join(dependency.HookLibDirectory, toolName+"-"+version, toolName), script(toolName+" "+version))
	absolute, _ := filepath.Abs(path)
	binary := &dependency.Binary{Tool: toolName, Version: version, Path: absolute}
	s.HookReplace(binary)
	return binary
}

func TestCheckUpdatesWeeklyFFmpeg(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	old := activateDownloaded(t, dependency.HookFfmpegSlot, "ffmpeg", "2026.09.18.1845")
	useJsRuntimes(t)

	useFFmpegTool(t, installableFFmpeg(t, "2026.09.25.1844"))
	dependency.CheckUpdates()
	if dependency.HookFfmpegSlot.HookCurrent() != old {
		t.Fatalf("got %+v, want the build kept before a week has passed", dependency.HookFfmpegSlot.HookCurrent())
	}

	useFFmpegTool(t, installableFFmpeg(t, "2026.09.25.1845"))
	dependency.CheckUpdates()
	if got := dependency.HookFfmpegSlot.HookCurrent(); got.Version != "2026.09.25.1845" {
		t.Fatalf("got %+v, want the week-newer build", got)
	}
	if exists(old.Path) == true {
		t.Error("the unheld old build was not removed")
	}
}

func TestCheckUpdatesSkipsSystem(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	ffmpeg := dependency.HookCreateBinary(&dependency.HookBinaryFields{Tool: "ffmpeg", Path: "/usr/bin/ffmpeg", IsSystem: true})
	node := dependency.HookCreateBinary(&dependency.HookBinaryFields{Tool: "node", Path: "/usr/bin/node", IsSystem: true})
	dependency.HookFfmpegSlot.HookReplace(ffmpeg)
	dependency.HookJsRuntimeSlot.HookReplace(node)
	ffmpegMirror := installableFFmpeg(t, "2026.09.25.1845")
	denoMirror := installableRuntime(t, "deno", "2.9.7")
	useFFmpegTool(t, ffmpegMirror)
	useJsRuntimes(t, stubTool("deno", denoMirror))

	dependency.CheckUpdates()

	if dependency.HookFfmpegSlot.HookCurrent() != ffmpeg || dependency.HookJsRuntimeSlot.HookCurrent() != node {
		t.Error("a system binary was replaced")
	}
	if ffmpegMirror.calls.Load() != 0 || denoMirror.calls.Load() != 0 {
		t.Error("the mirrors were checked for system binaries")
	}
}

func TestCheckUpdatesMovesToDeno(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	read := logtest.Capture(t)
	node := activateDownloaded(t, dependency.HookJsRuntimeSlot, "node", "22.23.3")
	useJsRuntimes(t, stubTool("deno", installableRuntime(t, "deno", "2.9.7")), stubTool("node", installableRuntime(t, "node", "22.23.3")))

	dependency.HookUpdateJsRuntime(linuxAmd64)
	dependency.HookRemoveRetired()

	if got := dependency.JsRuntimeArg(); strings.HasPrefix(got, "deno:") == false {
		t.Errorf("got %q, want the newly available deno", got)
	}
	if exists(node.Path) == true {
		t.Error("the replaced node was not removed")
	}
	if strings.Contains(read(), "Using the downloaded deno 2.9.7") == false {
		t.Errorf("got log %q, want the switch announced", read())
	}
}

func TestCheckUpdatesKeepsPriority(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	deno := activateDownloaded(t, dependency.HookJsRuntimeSlot, "deno", "2.9.7")
	node := installableRuntime(t, "node", "24.14.1")
	useJsRuntimes(t, stubTool("deno", unreachableMirror("deno-github")), stubTool("node", node))

	dependency.HookUpdateJsRuntime(linuxAmd64)

	if dependency.HookJsRuntimeSlot.HookCurrent() != deno {
		t.Errorf("got %+v, want deno kept while its mirrors are unreachable", dependency.HookJsRuntimeSlot.HookCurrent())
	}
	if node.calls.Load() != 0 {
		t.Error("a lower-priority runtime was checked")
	}
}

func TestCheckUpdatesUpgradesRuntime(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	activateDownloaded(t, dependency.HookJsRuntimeSlot, "deno", "2.9.6")
	useJsRuntimes(t, stubTool("deno", installableRuntime(t, "deno", "2.9.7")))

	dependency.HookUpdateJsRuntime(linuxAmd64)
	if got := dependency.HookJsRuntimeSlot.HookCurrent(); got.Version != "2.9.7" {
		t.Errorf("got %+v, want deno 2.9.7", got)
	}

	current := dependency.HookJsRuntimeSlot.HookCurrent()
	dependency.HookUpdateJsRuntime(linuxAmd64)
	if dependency.HookJsRuntimeSlot.HookCurrent() != current {
		t.Error("an up-to-date runtime was replaced")
	}
}

func TestCheckUpdatesUnknownRuntime(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	activateDownloaded(t, dependency.HookJsRuntimeSlot, "quickjs", "0.10.0")
	useJsRuntimes(t, stubTool("deno", noBuildMirror("deno-github")), stubTool("node", installableRuntime(t, "node", "22.23.3")))

	dependency.HookUpdateJsRuntime(linuxAmd64)

	if got := dependency.JsRuntimeArg(); strings.HasPrefix(got, "node:") == false {
		t.Errorf("got %q, want the whole priority list checked", got)
	}
}

func TestCheckUpdatesFindsRuntime(t *testing.T) {
	useWorkingDirectory(t)
	resetState(t)
	useJsRuntimes(t, stubTool("deno", installableRuntime(t, "deno", "2.9.7")))

	dependency.HookUpdateJsRuntime(linuxAmd64)

	if got := dependency.JsRuntimeArg(); strings.HasPrefix(got, "deno:") == false {
		t.Errorf("got %q, want deno found on a later check", got)
	}
}
