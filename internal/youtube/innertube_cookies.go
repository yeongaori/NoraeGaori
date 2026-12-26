package youtube

import (
	"bufio"
	"bytes"
	"crypto/sha1" // #nosec G505
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/ytdlp"
)

const (
	webClientName         = "WEB"
	webClientVersion      = "2.20251216.01.00"
	webSignatureTimestamp = 20802001
	webUserAgent          = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	youtubeOrigin         = "https://www.youtube.com"
)

func loadYouTubeCookies() []*http.Cookie {
	contents, err := ytdlp.ReadYouTubeCookies()
	if err != nil {
		logger.Warnf("Failed to read the YouTube cookies: %v", err)
		return nil
	}

	cookies := parseYouTubeCookies(contents, "youtube.com", time.Now())
	for _, cookie := range cookies {
		if cookie.Name == "SAPISID" {
			return cookies
		}
	}
	return nil
}

func parseYouTubeCookies(contents []byte, domain string, now time.Time) []*http.Cookie {
	var cookies []*http.Cookie
	scanner := bufio.NewScanner(bytes.NewReader(contents))
	for scanner.Scan() == true {
		line := strings.TrimPrefix(strings.TrimSpace(scanner.Text()), "#HttpOnly_")
		if line == "" || strings.HasPrefix(line, "#") == true {
			continue
		}

		fields := strings.Split(line, "\t")
		if len(fields) != 7 || strings.HasSuffix(fields[0], domain) == false {
			continue
		}

		expires, err := strconv.ParseInt(fields[4], 10, 64)
		if err != nil || (expires != 0 && time.Unix(expires, 0).Before(now) == true) {
			continue
		}
		cookies = append(cookies, &http.Cookie{Name: fields[5], Value: fields[6]}) // #nosec G124
	}
	return cookies
}

func createSAPISIDHash(sapisid string, now time.Time) string {
	timestamp := now.Unix()
	digest := sha1.Sum(fmt.Appendf(nil, "%d %s %s", timestamp, sapisid, youtubeOrigin)) // #nosec G401
	return fmt.Sprintf("SAPISIDHASH %d_%s", timestamp, hex.EncodeToString(digest[:]))
}

func addYouTubeCookies(req *http.Request, cookies []*http.Cookie) {
	for _, cookie := range cookies {
		req.AddCookie(cookie)
		if cookie.Name == "SAPISID" {
			req.Header.Set("Authorization", createSAPISIDHash(cookie.Value, time.Now()))
		}
	}
	req.Header.Set("Origin", youtubeOrigin)
	req.Header.Set("X-Origin", youtubeOrigin)
	req.Header.Set("X-Goog-AuthUser", "0")
	req.Header.Set("X-YouTube-Client-Name", "1")
	req.Header.Set("X-YouTube-Client-Version", webClientVersion)
}
