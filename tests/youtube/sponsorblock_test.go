package youtube_test

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

const skipSegmentsURL = "https://www.youtube.com/watch?v=kJQP7kiw5Fk"

func stubSkipSegments(t *testing.T, status int, body string) *[]*http.Request {
	t.Helper()

	var requests []*http.Request
	testutil.Swap(t, youtube.HookSkipSegmentsHTTPClient, &http.Client{Transport: testutil.InnertubeTransport(func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	return &requests
}

func TestGetSkipSegmentsRequest(t *testing.T) {
	requests := stubSkipSegments(t, http.StatusOK, `[]`)

	if _, err := youtube.GetSkipSegments(context.Background(), skipSegmentsURL); err != nil {
		t.Fatalf("GetSkipSegments returned %v, want %v", err, nil)
	}
	if _, err := youtube.GetSkipSegments(context.Background(), "https://example.invalid/watch"); err != nil {
		t.Errorf("GetSkipSegments returned %v, want %v", err, nil)
	}

	if len(*requests) != 1 {
		t.Fatalf("sent %d requests, want %d", len(*requests), 1)
	}
	sent := (*requests)[0].URL
	if want := "/api/skipSegments/f1d9"; sent.Path != want {
		t.Errorf("request path = %q, want %q", sent.Path, want)
	}
	want := `["sponsor","selfpromo","interaction","intro","outro","music_offtopic"]`
	if got := sent.Query().Get("categories"); got != want {
		t.Errorf("categories = %q, want %q", got, want)
	}
}

func TestGetSkipSegmentsPicksVideo(t *testing.T) {
	const reply = `[
		{"videoID":"otherVideo1","segments":[{"category":"intro","actionType":"skip","segment":[50,60]}]},
		{"videoID":"kJQP7kiw5Fk","segments":[
			{"category":"music_offtopic","actionType":"skip","segment":[249.38,281.521]},
			{"category":"music_offtopic","actionType":"skip","segment":[0,21.808434]}
		]}
	]`
	cases := []struct {
		name    string
		status  int
		body    string
		want    []youtube.SkipSegment
		wantErr string
	}{
		{"segments of two videos", http.StatusOK, reply, []youtube.SkipSegment{{Start: 0, End: 21.808434}, {Start: 249.38, End: 281.521}}, ""},
		{"only another video", http.StatusOK, `[{"videoID":"otherVideo1","segments":[{"segment":[50,60]}]}]`, nil, ""},
		{"no segments", http.StatusNotFound, "Not Found", nil, ""},
		{"a server error", http.StatusInternalServerError, reply, nil, "skip segments request failed with status 500"},
		{"a malformed reply", http.StatusOK, `[{"videoID":`, nil, "failed to decode skip segments response: unexpected end of JSON input"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubSkipSegments(t, tc.status, tc.body)

			segments, err := youtube.GetSkipSegments(context.Background(), skipSegmentsURL)

			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != tc.wantErr {
				t.Errorf("GetSkipSegments returned %v, want %v", gotErr, tc.wantErr)
			}
			if slices.Equal(segments, tc.want) == false {
				t.Errorf("skip segments = %v, want %v", segments, tc.want)
			}
		})
	}
}

func TestMergeSkipSegments(t *testing.T) {
	cases := []struct {
		name     string
		segments []youtube.SkipSegment
		want     []youtube.SkipSegment
	}{
		{"none", nil, nil},
		{"apart", []youtube.SkipSegment{{Start: 30, End: 40}, {Start: 10, End: 20}}, []youtube.SkipSegment{{Start: 10, End: 20}, {Start: 30, End: 40}}},
		{"overlapping", []youtube.SkipSegment{{Start: 10, End: 20}, {Start: 15, End: 30}}, []youtube.SkipSegment{{Start: 10, End: 30}}},
		{"touching", []youtube.SkipSegment{{Start: 10, End: 20}, {Start: 20, End: 30}}, []youtube.SkipSegment{{Start: 10, End: 30}}},
		{"one inside another", []youtube.SkipSegment{{Start: 10, End: 40}, {Start: 15, End: 20}}, []youtube.SkipSegment{{Start: 10, End: 40}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := youtube.HookMergeSkipSegments(tc.segments); slices.Equal(got, tc.want) == false {
				t.Errorf("skip segments = %v, want %v", got, tc.want)
			}
		})
	}
}
