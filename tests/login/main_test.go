package login_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

const signedInReply = `{"id":1,"result":{"cookies":[
	{"name":"__Secure-1PSID","value":"youtube-session","domain":".youtube.com","path":"/","expires":1900000000.5,"httpOnly":true,"secure":true},
	{"name":"SID","value":"google-session","domain":".google.com","path":"/","expires":1900000000,"httpOnly":false,"secure":false},
	{"name":"HOST","value":"accounts","domain":"accounts.google.com","path":"/signin","expires":-1,"httpOnly":false,"secure":true},
	{"name":"APEX","value":"host-only","domain":"youtube.com","path":"/","expires":1900000000,"httpOnly":false,"secure":true},
	{"name":"OTHER","value":"unrelated","domain":".notgoogle.com","path":"/","expires":1900000000,"httpOnly":false,"secure":true}
]}}`

func TestMain(m *testing.M) {
	if behavior := os.Getenv("TEST_FAKE_BROWSER"); behavior != "" {
		os.Exit(runFakeBrowser(behavior))
	}
	os.Exit(m.Run())
}

func runFakeBrowser(behavior string) int {
	profile := ""
	for _, arg := range os.Args {
		if folder, isFound := strings.CutPrefix(arg, "--user-data-dir="); isFound == true {
			profile = folder
		}
	}
	visited := filepath.Join(profile, "visited")
	isAutomated := slices.ContainsFunc(os.Args, func(arg string) bool {
		return arg == "--headless=new" || strings.HasPrefix(arg, "--remote-debugging") == true
	})

	if isAutomated == false {
		if behavior == "no window" || os.WriteFile(visited, nil, 0600) != nil {
			return 1
		}
		return 0
	}
	if _, err := os.Stat(visited); err != nil {
		return 1
	}

	replies := map[string]string{
		"signed in":  signedInReply,
		"signed out": `{"id":1,"result":{"cookies":[{"name":"__Secure-1PSID","value":"google-session","domain":".google.com","path":"/","expires":1900000000},{"name":"VISITOR_INFO1_LIVE","value":"visitor","domain":".youtube.com","path":"/","expires":1900000000}]}}`,
		"refused":    `{"id":1,"error":{"message":"not allowed"}}`,
	}
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(writer, request, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var call struct {
				Method string `json:"method"`
			}
			if err := conn.ReadJSON(&call); err != nil {
				return
			}
			if call.Method == "Browser.close" {
				close(closed)
				return
			}
			if call.Method == "Storage.getCookies" && conn.WriteMessage(websocket.TextMessage, []byte(replies[behavior])) != nil {
				return
			}
		}
	}))
	_, port, _ := strings.Cut(strings.TrimPrefix(server.URL, "http://"), ":")
	if err := os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), fmt.Appendf(nil, "%s\n/devtools/browser/fake", port), 0600); err != nil {
		return 1
	}
	<-closed
	return 0
}
