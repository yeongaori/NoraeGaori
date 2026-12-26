package youtube

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/recovery"
	"noraegaori/internal/ytdlp"
)

const cookieRefreshInterval = 10 * time.Minute

var (
	cookieRefreshOrigins    = []string{"https://accounts.google.com", "https://accounts.youtube.com"}
	cookieRefreshHTTPClient = &http.Client{Timeout: 20 * time.Second}
)

func StartCookieRefresh(ctx context.Context) {
	recovery.Go("cookie refresh", func() {
		ticker := time.NewTicker(cookieRefreshInterval)
		defer ticker.Stop()

		for {
			refreshYouTubeCookies(ctx)

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
}

func refreshYouTubeCookies(ctx context.Context) {
	for _, origin := range cookieRefreshOrigins {
		contents, err := ytdlp.ReadYouTubeCookies()
		if err != nil {
			logger.Debugf("Failed to read the YouTube cookies: %v", err)
			return
		}

		domain := strings.TrimPrefix(origin, "https://accounts.")
		cookies := parseYouTubeCookies(contents, domain, time.Now())
		isSignedIn := slices.ContainsFunc(cookies, func(cookie *http.Cookie) bool {
			return cookie.Name == "__Secure-1PSID"
		})
		if isSignedIn == false {
			continue
		}

		freshCookies, err := fetchFreshCookies(ctx, origin, cookies)
		if err != nil {
			logger.Debugf("Failed to refresh the YouTube cookies at %s: %v", origin, err)
			continue
		}
		if err := ytdlp.SaveYouTubeCookies(contents, replaceCookieValues(contents, domain, freshCookies)); err != nil {
			logger.Warnf("Failed to save the YouTube cookies: %v", err)
			continue
		}
		logger.Debugf("Refreshed the YouTube cookies at %s", origin)
	}
}

func fetchFreshCookies(ctx context.Context, origin string, cookies []*http.Cookie) ([]*http.Cookie, error) {
	body := strings.NewReader(`[000,"-0000000000000000000"]`)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/RotateCookies", body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", origin)
	request.Header.Set("User-Agent", webUserAgent)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}

	response, err := cookieRefreshHTTPClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cookie refresh request failed with status %d", response.StatusCode)
	}
	return slices.DeleteFunc(response.Cookies(), func(cookie *http.Cookie) bool {
		isExpired := cookie.Expires.IsZero() == false && cookie.Expires.Before(time.Now()) == true
		return cookie.Value == "" || cookie.MaxAge < 0 || isExpired == true
	}), nil
}

func replaceCookieValues(contents []byte, domain string, freshCookies []*http.Cookie) []byte {
	lines := strings.Split(string(contents), "\n")
	for i, line := range lines {
		fields := strings.Split(line, "\t")
		host := strings.TrimPrefix(fields[0], "#HttpOnly_")
		if len(fields) != 7 || strings.HasPrefix(host, "#") == true || strings.HasSuffix(host, domain) == false {
			continue
		}
		for _, cookie := range freshCookies {
			if cookie.Name != fields[5] {
				continue
			}
			fields[6] = cookie.Value
			if cookie.Expires.IsZero() == false {
				fields[4] = strconv.FormatInt(cookie.Expires.Unix(), 10)
			}
		}
		lines[i] = strings.Join(fields, "\t")
	}
	return []byte(strings.Join(lines, "\n"))
}
