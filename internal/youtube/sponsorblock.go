package youtube

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"
)

const (
	skipSegmentsEndpoint        = "https://sponsor.ajay.app/api/skipSegments/"
	skipSegmentsCategories      = `["sponsor","selfpromo","interaction","intro","outro","music_offtopic"]`
	skipSegmentsMaxResponseSize = 1 << 20
)

var skipSegmentsHTTPClient = &http.Client{Timeout: 3 * time.Second}

type SkipSegment struct {
	Start float64
	End   float64
}

func GetSkipSegments(ctx context.Context, url string) ([]SkipSegment, error) {
	videoID := extractVideoID(url)
	if videoID == "" {
		return nil, nil
	}

	body, err := fetchSkipSegments(ctx, videoID)
	if err != nil || body == nil {
		return nil, err
	}

	segments, err := parseSkipSegments(body, videoID)
	if err != nil {
		return nil, err
	}
	return mergeSkipSegments(segments), nil
}

func fetchSkipSegments(ctx context.Context, videoID string) ([]byte, error) {
	hash := sha256.Sum256([]byte(videoID))
	values := url.Values{}
	values.Set("categories", skipSegmentsCategories)
	requestURL := fmt.Sprintf("%s%x?%s", skipSegmentsEndpoint, hash[:2], values.Encode())

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create skip segments request: %w", err)
	}

	response, err := skipSegmentsHTTPClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("skip segments request failed: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("skip segments request failed with status %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, skipSegmentsMaxResponseSize))
	if err != nil {
		return nil, fmt.Errorf("failed to read skip segments response: %w", err)
	}
	return body, nil
}

func parseSkipSegments(body []byte, videoID string) ([]SkipSegment, error) {
	var videos []struct {
		VideoID  string `json:"videoID"`
		Segments []struct {
			Segment [2]float64 `json:"segment"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(body, &videos); err != nil {
		return nil, fmt.Errorf("failed to decode skip segments response: %w", err)
	}

	var segments []SkipSegment
	for i := range videos {
		if videos[i].VideoID != videoID {
			continue
		}
		for _, entry := range videos[i].Segments {
			segments = append(segments, SkipSegment{Start: entry.Segment[0], End: entry.Segment[1]})
		}
	}
	return segments, nil
}

func mergeSkipSegments(segments []SkipSegment) []SkipSegment {
	sorted := slices.SortedFunc(slices.Values(segments), func(a, b SkipSegment) int {
		return cmp.Compare(a.Start, b.Start)
	})

	var merged []SkipSegment
	for _, segment := range sorted {
		if last := len(merged) - 1; last >= 0 && segment.Start <= merged[last].End {
			merged[last].End = max(merged[last].End, segment.End)
			continue
		}
		merged = append(merged, segment)
	}
	return merged
}
