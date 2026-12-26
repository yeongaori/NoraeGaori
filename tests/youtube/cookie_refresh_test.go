package youtube_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"noraegaori/internal/config"
	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

const sessionCookies = "# Netscape HTTP Cookie File\n" +
	"# .google.com\tTRUE\t/\tTRUE\t1900000000\t__Secure-1PSIDTS\tcommented\n" +
	"#HttpOnly_.google.com\tTRUE\t/\tTRUE\t1900000000\t__Secure-1PSID\tgoogle-session\n" +
	"#HttpOnly_.google.com\tTRUE\t/\tTRUE\t%s\n" +
	".youtube.com\tTRUE\t/\tTRUE\t1900000000\t__Secure-1PSID\tyoutube-session\n" +
	".youtube.com\tTRUE\t/\tTRUE\t%s\n" +
	".example.invalid\tTRUE\t/\tTRUE\t1900000000\t__Secure-1PSIDTS\tunrelated\n"

func stubCookieRefresh(t *testing.T, replies map[string]http.Response) *[]*http.Request {
	t.Helper()

	var requests []*http.Request
	testutil.Swap(t, youtube.HookCookieRefreshHTTPClient, &http.Client{Transport: testutil.InnertubeTransport(func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request)
		response := replies[request.URL.Host]
		body, err := io.ReadAll(request.Body)
		if err != nil || request.Method != http.MethodPost || request.URL.Path != "/RotateCookies" || string(body) != `[000,"-0000000000000000000"]` {
			response.StatusCode = http.StatusBadRequest
		}
		response.Body = http.NoBody
		return &response, nil
	})})
	return &requests
}

func TestStartCookieRefresh(t *testing.T) {
	path := testutil.UseYouTubeCookies(t)
	if err := os.WriteFile(path, fmt.Appendf(nil, sessionCookies, "0\tFIRST\tvalue", "0\tSECOND\tvalue"), 0600); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	testutil.Swap(t, youtube.HookCookieRefreshHTTPClient, &http.Client{Transport: testutil.InnertubeTransport(func(*http.Request) (*http.Response, error) {
		count.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})})

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		wantRequests := func(want int32) {
			t.Helper()
			synctest.Wait()
			if got := count.Load(); got != want {
				t.Errorf("sent %d requests, want %d", got, want)
			}
		}

		youtube.StartCookieRefresh(ctx)
		wantRequests(2)
		time.Sleep(10*time.Minute - time.Second)
		wantRequests(2)
		time.Sleep(time.Second)
		wantRequests(4)

		cancel()
		time.Sleep(time.Hour)
		wantRequests(4)
	})
}

func TestRefreshYouTubeCookies(t *testing.T) {
	const (
		googleOld  = "1900000000\t__Secure-1PSIDTS\tgoogle-old"
		youtubeOld = "1900000000\t__Secure-1PSIDTS\tyoutube-old"
	)
	googleReply := http.Response{StatusCode: http.StatusOK, Header: http.Header{"Set-Cookie": {
		"__Secure-1PSIDTS=google-new; Domain=.google.com; Path=/; Expires=Fri, 01 Jan 2100 00:00:00 GMT; Secure",
		"UNKNOWN=added; Domain=.google.com; Path=/",
	}}}
	youtubeReply := http.Response{StatusCode: http.StatusOK, Header: http.Header{"Set-Cookie": {
		"__Secure-1PSIDTS=youtube-new; Domain=.youtube.com; Path=/; Secure",
	}}}
	cases := []struct {
		name        string
		google      http.Response
		youtube     http.Response
		wantGoogle  string
		wantYouTube string
	}{
		{"both refreshed", googleReply, youtubeReply, "4102444800\t__Secure-1PSIDTS\tgoogle-new", "1900000000\t__Secure-1PSIDTS\tyoutube-new"},
		{"google refuses", http.Response{StatusCode: http.StatusTooManyRequests, Header: googleReply.Header}, youtubeReply, googleOld, "1900000000\t__Secure-1PSIDTS\tyoutube-new"},
		{"youtube refuses", googleReply, http.Response{StatusCode: http.StatusTooManyRequests, Header: youtubeReply.Header}, "4102444800\t__Secure-1PSIDTS\tgoogle-new", youtubeOld},
		{"deleted cookies", http.Response{StatusCode: http.StatusOK, Header: http.Header{"Set-Cookie": {
			"__Secure-1PSIDTS=; Domain=.google.com",
			"__Secure-1PSIDTS=EXPIRED; Domain=.google.com; Max-Age=0",
		}}}, http.Response{StatusCode: http.StatusOK, Header: http.Header{"Set-Cookie": {
			"__Secure-1PSIDTS=EXPIRED; Domain=.youtube.com; Expires=Thu, 01 Jan 1970 00:00:00 GMT",
		}}}, googleOld, youtubeOld},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			path := testutil.UseYouTubeCookies(t)
			if err := os.WriteFile(path, fmt.Appendf(nil, sessionCookies, googleOld, youtubeOld), 0600); err != nil {
				t.Fatal(err)
			}
			requests := stubCookieRefresh(t, map[string]http.Response{"accounts.google.com": tc.google, "accounts.youtube.com": tc.youtube})

			youtube.HookRefreshYouTubeCookies(context.Background())

			want := fmt.Sprintf(sessionCookies, tc.wantGoogle, tc.wantYouTube)
			if saved, _ := os.ReadFile(path); string(saved) != want {
				t.Errorf("cookies file = %q, want %q", saved, want)
			}
			wantCookies := []string{
				"__Secure-1PSID=google-session; __Secure-1PSIDTS=google-old",
				"__Secure-1PSID=youtube-session; __Secure-1PSIDTS=youtube-old",
			}
			if len(*requests) != len(wantCookies) {
				t.Fatalf("sent %d requests, want %d", len(*requests), len(wantCookies))
			}
			for i, request := range *requests {
				if got := request.Header.Get("Cookie"); got != wantCookies[i] {
					t.Errorf("Cookie header = %q, want %q", got, wantCookies[i])
				}
				if got, want := request.Header.Get("Origin"), "https://"+request.URL.Host; got != want {
					t.Errorf("%s header = %q, want %q", "Origin", got, want)
				}
			}
		})
	}
}

func TestRefreshYouTubeCookiesSkips(t *testing.T) {
	cases := []struct {
		name      string
		cookies   string
		wantHosts []string
	}{
		{"only youtube.com cookies", ".youtube.com\tTRUE\t/\tTRUE\t1900000000\t__Secure-1PSID\tyoutube-session\n", []string{"accounts.youtube.com"}},
		{"signed-out cookies", testutil.Cookies, nil},
		{"no cookies file configured", "", nil},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			path := testutil.UseYouTubeCookies(t)
			if tc.cookies == "" {
				config.HookConfig.Load().YouTubeCookiesFile = ""
			}
			if err := os.WriteFile(path, []byte(tc.cookies), 0600); err != nil {
				t.Fatal(err)
			}
			requests := stubCookieRefresh(t, nil)

			youtube.HookRefreshYouTubeCookies(context.Background())

			hosts := make([]string, 0, len(*requests))
			for _, request := range *requests {
				hosts = append(hosts, request.URL.Host)
			}
			if slices.Equal(hosts, tc.wantHosts) == false {
				t.Errorf("requested hosts = %v, want %v", hosts, tc.wantHosts)
			}
		})
	}
}
