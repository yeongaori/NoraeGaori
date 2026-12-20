package admin_test

import (
	"errors"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	"noraegaori/internal/commands/admin"
	"noraegaori/internal/messages"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/commandtest"
	"noraegaori/tests/testutil/discordtest"
)

var rssPattern = regexp.MustCompile(`RSS: ([0-9.]+) MB`)

func readVmRSS(t *testing.T) float64 {
	t.Helper()

	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skipf("/proc/self/status is not available: %v", err)
	}
	for _, line := range strings.Split(string(status), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "VmRSS:" {
			kilobytes, err := strconv.ParseFloat(fields[1], 64)
			if err != nil {
				t.Fatalf("failed to parse %q: %v", line, err)
			}
			return kilobytes / 1024
		}
	}
	t.Skip("/proc/self/status has no VmRSS")
	return 0
}

func releaseHeap() {
	buffer := make([]byte, 64<<20)
	for i := range buffer {
		buffer[i] = 1
	}
	runtime.KeepAlive(buffer)
	runtime.GC()
	debug.FreeOSMemory()
}

func runStatus(t *testing.T) string {
	t.Helper()

	fixture := commandtest.NewFixture(t, nil)
	if err := admin.HandleStatus(fixture.Session, discordtest.SlashInteraction(commandtest.GuildID, "status", discordtest.Member(commandtest.GuildID, commandtest.CallerID))); err != nil {
		t.Fatalf("HandleStatus returned %v, want nil", err)
	}
	return discordtest.EmbedText(commandtest.LastReply(t, fixture.Requests()))
}

func TestStatusShowsProcessRSS(t *testing.T) {
	releaseHeap()
	text := runStatus(t)
	want := readVmRSS(t)

	match := rssPattern.FindStringSubmatch(text)
	if match == nil {
		t.Fatal("the status embed has no RSS value")
	}
	got, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		t.Fatalf("failed to parse %q: %v", match[1], err)
	}
	if got < want-16 || got > want+16 {
		t.Errorf("bot RSS = %.2f MB, want about %.2f MB", got, want)
	}
}

func TestStatusShowsUnknownRSS(t *testing.T) {
	testutil.Swap(t, admin.HookReadBotRSS, func() (uint64, error) {
		return 0, errors.New("no process info")
	})

	text := runStatus(t)

	want := messages.T(commandtest.GuildID).Status.BotMemoryUnknownRSSValue
	want = want[strings.Index(want, "RSS:"):]
	if strings.Contains(text, want) == false {
		t.Errorf("bot memory = %q, want %q", text, want)
	}
}
