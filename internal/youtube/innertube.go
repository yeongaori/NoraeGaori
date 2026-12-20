package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
)

type InnertubeClient struct {
	httpClient    *http.Client
	apiKey        string
	userAgent     string
	clientName    string
	clientVersion string
}

type innertubeRequest struct {
	Context struct {
		Client struct {
			ClientName    string `json:"clientName"`
			ClientVersion string `json:"clientVersion"`
			HL            string `json:"hl"`
			GL            string `json:"gl"`
		} `json:"client"`
	} `json:"context"`
	PlaybackContext struct {
		ContentPlaybackContext struct {
			SignatureTimestamp int `json:"signatureTimestamp"`
		} `json:"contentPlaybackContext"`
	} `json:"playbackContext,omitzero"`
	VideoID string `json:"videoId"`
}

type innertubeResponse struct {
	PlayabilityStatus struct {
		Status          string   `json:"status"`
		Reason          string   `json:"reason"`
		PlayableInEmbed bool     `json:"playableInEmbed"`
		Messages        []string `json:"messages"`
	} `json:"playabilityStatus"`
	VideoDetails struct {
		VideoID       string `json:"videoId"`
		Title         string `json:"title"`
		LengthSeconds string `json:"lengthSeconds"`
		IsLiveContent bool   `json:"isLiveContent"`
		IsLive        bool   `json:"isLive"`
		Author        string `json:"author"`
		ChannelId     string `json:"channelId"`
		Thumbnail     struct {
			Thumbnails []struct {
				URL    string `json:"url"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			} `json:"thumbnails"`
		} `json:"thumbnail"`
	} `json:"videoDetails"`
	StreamingData struct {
		ExpiresInSeconds string `json:"expiresInSeconds"`
		AdaptiveFormats  []struct {
			URL      string `json:"url"`
			Bitrate  int    `json:"bitrate"`
			MimeType string `json:"mimeType"`
		} `json:"adaptiveFormats"`
	} `json:"streamingData"`
}

var (
	apiKeyPatterns = []*regexp.Regexp{
		regexp.MustCompile(`"INNERTUBE_API_KEY":"([^"]+)"`),
		regexp.MustCompile(`"innertubeApiKey":"([^"]+)"`),
	}

	innertubeClient *InnertubeClient
	innertubeOnce   = &sync.Once{}
	innertubeInit   = initInnertubeClient
)

func fetchAPIKey() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", "https://www.youtube.com", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", webUserAgent)

	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	for _, re := range apiKeyPatterns {
		if matches := re.FindSubmatch(body); len(matches) > 1 {
			return string(matches[1]), nil
		}
	}

	return "", fmt.Errorf("API key not found in YouTube page")
}

func initInnertubeClient() {
	apiKey, err := fetchAPIKey()
	if err != nil {
		logger.Debugf("Failed to fetch API key, will try without: %v", err)
	} else {
		logger.Debugf("Fetched API key from YouTube")
	}

	innertubeClient = &InnertubeClient{
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
		apiKey:        apiKey,
		userAgent:     "com.google.ios.youtube/20.03.02 (iPhone16,2; U; CPU iOS 18_2_1 like Mac OS X;)",
		clientName:    "IOS",
		clientVersion: "20.03.02",
	}
	logger.Debugf("Client initialized")
}

func getInnertubeClient() *InnertubeClient {
	innertubeOnce.Do(innertubeInit)
	return innertubeClient
}

func extractVideoID(url string) string {
	parsed, ok := parseYouTubeURL(url)
	if ok == false {
		return ""
	}
	return parsed.VideoID
}

func (c *InnertubeClient) callPlayerEndpoint(ctx context.Context, videoID string) (*innertubeResponse, error) {

	cookies := loadYouTubeCookies()

	reqBody := innertubeRequest{}
	reqBody.Context.Client.ClientName = c.clientName
	reqBody.Context.Client.ClientVersion = c.clientVersion
	if cookies != nil {
		reqBody.Context.Client.ClientName = webClientName
		reqBody.Context.Client.ClientVersion = webClientVersion
		reqBody.PlaybackContext.ContentPlaybackContext.SignatureTimestamp = webSignatureTimestamp
	}
	reqBody.Context.Client.HL = "en"
	reqBody.Context.Client.GL = "US"
	reqBody.VideoID = videoID

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	apiURL := "https://www.youtube.com/youtubei/v1/player"
	if c.apiKey != "" {
		apiURL += "?key=" + c.apiKey
	}
	req, err := http.NewRequestWithContext(ctx, "POST", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if cookies != nil {
		req.Header.Set("User-Agent", webUserAgent)
		addYouTubeCookies(req, cookies)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	var innertubeResp innertubeResponse
	if err := json.NewDecoder(resp.Body).Decode(&innertubeResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if innertubeResp.VideoDetails.VideoID != "" && innertubeResp.VideoDetails.VideoID != videoID {
		return nil, fmt.Errorf("video ID mismatch: requested %s but got %s (possible API tampering)", videoID, innertubeResp.VideoDetails.VideoID)
	}

	if reason := innertubeResp.PlayabilityStatus.Reason; strings.Contains(reason, "page needs to be reloaded") == true {
		return nil, fmt.Errorf("request refused: %s", reason)
	}

	return &innertubeResp, nil
}

func (c *InnertubeClient) CheckAvailability(url string) (bool, bool, error) {
	videoID := extractVideoID(url)
	if videoID == "" {
		return false, false, fmt.Errorf("invalid YouTube URL")
	}

	startTime := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := c.callPlayerEndpoint(ctx, videoID)
	if err != nil {
		return false, false, err
	}

	duration := time.Since(startTime)
	logger.Debugf("CheckAvailability completed in %v for video: %s", duration, videoID)

	status := resp.PlayabilityStatus.Status
	if status == "OK" {

		isLive := resp.VideoDetails.IsLiveContent == true || resp.VideoDetails.IsLive == true
		return true, isLive, nil
	}

	reason := resp.PlayabilityStatus.Reason
	restriction := parseRestriction(status, reason, resp.PlayabilityStatus.Messages)

	logger.Debugf("Video unavailable: %s (status: %s, reason: %s)", videoID, status, reason)
	return false, false, &VideoError{
		Message:     restriction.Message("", reason),
		Reason:      reason,
		Restriction: restriction,
	}
}

func (c *InnertubeClient) GetVideoInfo(guildID, url, requesterName, requesterID string) (*Song, error) {
	videoID := extractVideoID(url)
	if videoID == "" {
		return nil, fmt.Errorf("invalid YouTube URL")
	}

	startTime := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := c.callPlayerEndpoint(ctx, videoID)
	if err != nil {
		return nil, err
	}

	duration := time.Since(startTime)

	status := resp.PlayabilityStatus.Status
	if status != "OK" {
		reason := resp.PlayabilityStatus.Reason
		restriction := parseRestriction(status, reason, resp.PlayabilityStatus.Messages)
		errorMsg := restriction.Message(guildID, reason)
		logger.Debugf("Video unavailable: %s (%v)", errorMsg, duration)
		return nil, &VideoError{Message: errorMsg, Reason: reason, Restriction: restriction}
	}

	vd := &resp.VideoDetails

	var durationStr string
	var isLive bool

	if vd.IsLiveContent == true || vd.IsLive == true {
		durationStr = LiveDuration
		isLive = true
	} else if seconds, parseErr := strconv.Atoi(vd.LengthSeconds); vd.LengthSeconds != "" && parseErr == nil {
		durationStr = messages.FormatDuration(seconds)
	} else {
		durationStr = "Unknown"
	}

	thumbnail := ""
	if len(vd.Thumbnail.Thumbnails) > 0 {
		thumbnail = vd.Thumbnail.Thumbnails[len(vd.Thumbnail.Thumbnails)-1].URL
	}

	song := &Song{
		URL:           url,
		Title:         vd.Title,
		Duration:      durationStr,
		Thumbnail:     thumbnail,
		Uploader:      vd.Author,
		IsLive:        isLive,
		RequestedBy:   requesterName,
		RequestedByID: requesterID,
	}

	logger.Debugf("Retrieved video: %s (%s) in %v", song.Title, song.Duration, duration)
	return song, nil
}

func (c *InnertubeClient) CheckVideoAvailability(guildID, url string) (*AvailabilityResult, error) {
	videoID := extractVideoID(url)
	if videoID == "" {
		return nil, fmt.Errorf("invalid YouTube URL")
	}

	startTime := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := c.callPlayerEndpoint(ctx, videoID)
	if err != nil {
		return nil, err
	}

	duration := time.Since(startTime)

	status := resp.PlayabilityStatus.Status
	if status == "OK" {

		isLive := resp.VideoDetails.IsLiveContent == true || resp.VideoDetails.IsLive == true
		logger.Debugf("\"%s\" is available (%v)", resp.VideoDetails.Title, duration)
		return &AvailabilityResult{
			Available: true,
			IsLive:    isLive,
		}, nil
	}

	reason := resp.PlayabilityStatus.Reason
	restriction := parseRestriction(status, reason, resp.PlayabilityStatus.Messages)
	errorMsg := restriction.Message(guildID, reason)

	logger.Debugf("Video unavailable: %s (%v)", errorMsg, duration)
	if restriction == RestrictionBotCheck {
		return nil, &VideoError{Message: errorMsg, Reason: reason, Restriction: restriction}
	}
	return &AvailabilityResult{
		Available: false,
		Error:     errorMsg,
		IsLive:    false,
	}, nil
}
