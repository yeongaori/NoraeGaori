package youtube_test

import (
	"crypto/sha1" // #nosec G505
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

const signedInCookies = "# Netscape HTTP Cookie File\n" +
	".youtube.com\tTRUE\t/\tTRUE\t1900000000\tSAPISID\tsapisid-value\n" +
	"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1900000000\tSID\tsid-value\n"

type innertubeCall struct {
	header             http.Header
	clientName         string
	signatureTimestamp int
}

func sendInnertubeRequest(t *testing.T, cookies string) innertubeCall {
	t.Helper()

	if cookies != "" {
		path := testutil.UseYouTubeCookies(t)
		if err := os.WriteFile(path, []byte(cookies), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var call innertubeCall
	var mu sync.Mutex
	client := &http.Client{Transport: testutil.InnertubeTransport(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Context struct {
				Client struct {
					ClientName string `json:"clientName"`
				} `json:"client"`
			} `json:"context"`
			PlaybackContext struct {
				ContentPlaybackContext struct {
					SignatureTimestamp int `json:"signatureTimestamp"`
				} `json:"contentPlaybackContext"`
			} `json:"playbackContext"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("failed to read the innertube request: %v", err)
		}
		mu.Lock()
		call = innertubeCall{
			header:             req.Header.Clone(),
			clientName:         body.Context.Client.ClientName,
			signatureTimestamp: body.PlaybackContext.ContentPlaybackContext.SignatureTimestamp,
		}
		mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"playabilityStatus":{"status":"OK"}}`)),
		}, nil
	})}

	innertube := youtube.HookCreateInnertubeClient(&youtube.HookInnertubeClientFields{ClientName: "TEST", HTTPClient: client})
	if _, _, err := innertube.CheckAvailability("https://www.youtube.com/watch?v=dQw4w9WgXcQ"); err != nil {
		t.Fatalf("CheckAvailability returned %v, want nil", err)
	}

	mu.Lock()
	defer mu.Unlock()
	return call
}

func wantSAPISIDHash(t *testing.T, authorization, sapisid string) {
	t.Helper()

	var timestamp int64
	if _, err := fmt.Sscanf(authorization, "SAPISIDHASH %d_", &timestamp); err != nil {
		t.Fatalf("Authorization = %q, want a SAPISIDHASH", authorization)
	}
	digest := sha1.Sum(fmt.Appendf(nil, "%d %s https://www.youtube.com", timestamp, sapisid)) // #nosec G401
	want := fmt.Sprintf("SAPISIDHASH %d_%s", timestamp, hex.EncodeToString(digest[:]))
	if authorization != want {
		t.Errorf("Authorization = %q, want %q", authorization, want)
	}
}

func wantSignedInHeaders(t *testing.T, header http.Header) {
	t.Helper()

	wants := []struct{ name, value string }{
		{"Origin", "https://www.youtube.com"},
		{"X-Origin", "https://www.youtube.com"},
		{"User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"},
		{"X-Goog-AuthUser", "0"},
		{"X-YouTube-Client-Name", "1"},
	}
	for _, want := range wants {
		if got := header.Get(want.name); got != want.value {
			t.Errorf("%s header = %q, want %q", want.name, got, want.value)
		}
	}
}

func TestInnertubeSendsYouTubeCookies(t *testing.T) {
	cases := []struct {
		name          string
		cookies       string
		wantClient    string
		wantCookie    string
		wantTimestamp int
		isSignedIn    bool
	}{
		{name: "signed-in cookies", cookies: signedInCookies, wantClient: "WEB", wantCookie: "SAPISID=sapisid-value; SID=sid-value", wantTimestamp: 20802001, isSignedIn: true},
		{name: "no cookies file", wantClient: "TEST"},
		{name: "cookies without SAPISID", cookies: testutil.Cookies, wantClient: "TEST"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			call := sendInnertubeRequest(t, tc.cookies)

			if call.clientName != tc.wantClient {
				t.Errorf("clientName = %q, want %q", call.clientName, tc.wantClient)
			}
			if got := call.header.Get("Cookie"); got != tc.wantCookie {
				t.Errorf("Cookie header = %q, want %q", got, tc.wantCookie)
			}
			if call.signatureTimestamp != tc.wantTimestamp {
				t.Errorf("signatureTimestamp = %d, want %d", call.signatureTimestamp, tc.wantTimestamp)
			}
			if tc.isSignedIn == false {
				if got := call.header.Get("Authorization"); got != "" {
					t.Errorf("Authorization = %q, want %q", got, "")
				}
				return
			}
			wantSAPISIDHash(t, call.header.Get("Authorization"), "sapisid-value")
			wantSignedInHeaders(t, call.header)
		})
	}
}

func TestInnertubeSkipsOtherCookies(t *testing.T) {
	cookies := signedInCookies +
		"# .youtube.com\tTRUE\t/\tTRUE\t1900000000\tCOMMENTED\tvalue\n" +
		".youtube.com\tTRUE\t/\tTRUE\t1000000000\tEXPIRED\tvalue\n" +
		".google.com\tTRUE\t/\tTRUE\t1900000000\tGOOGLE\tvalue\n" +
		".youtube.com\tTRUE\t/\tTRUE\tMALFORMED\tvalue\n" +
		"\n"

	call := sendInnertubeRequest(t, cookies)

	want := "SAPISID=sapisid-value; SID=sid-value"
	if got := call.header.Get("Cookie"); got != want {
		t.Errorf("Cookie header = %q, want %q", got, want)
	}
}
