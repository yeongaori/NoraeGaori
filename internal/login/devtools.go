package login

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const browserTimeout = 30 * time.Second

type browserCookie struct {
	Name       string  `json:"name"`
	Value      string  `json:"value"`
	Domain     string  `json:"domain"`
	Path       string  `json:"path"`
	Expires    float64 `json:"expires"`
	IsHTTPOnly bool    `json:"httpOnly"`
	IsSecure   bool    `json:"secure"`
}

func createBrowserCommand(ctx context.Context, path, profile string, args ...string) *exec.Cmd {
	args = append([]string{
		"--user-data-dir=" + profile,
		"--password-store=basic",
		"--no-first-run",
		"--no-default-browser-check",
	}, args...)
	return exec.CommandContext(ctx, path, args...) // #nosec G204
}

func readBrowserCookies(ctx context.Context, path, profile string) ([]*browserCookie, error) {
	ctx, cancel := context.WithTimeout(ctx, browserTimeout)
	defer cancel()

	command := createBrowserCommand(ctx, path, profile, "--headless=new", "--remote-debugging-port=0", "about:blank")
	if err := command.Start(); err != nil {
		return nil, err
	}

	cookies, err := fetchBrowserCookies(ctx, profile)
	if err != nil {
		cancel()
	}
	_ = command.Wait()
	return cookies, err
}

func fetchBrowserCookies(ctx context.Context, profile string) ([]*browserCookie, error) {
	url, err := awaitDevToolsURL(ctx, profile)
	if err != nil {
		return nil, err
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, url, nil)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer func() {
		stop()
		_ = conn.Close()
	}()

	if err := conn.WriteJSON(map[string]any{"id": 1, "method": "Storage.getCookies"}); err != nil {
		return nil, err
	}
	var reply struct {
		Result struct {
			Cookies []*browserCookie `json:"cookies"`
		} `json:"result"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := conn.ReadJSON(&reply); err != nil {
		return nil, err
	}
	if reply.Error.Message != "" {
		return nil, fmt.Errorf("the browser refused to list its cookies: %s", reply.Error.Message)
	}

	if err := conn.WriteJSON(map[string]any{"id": 2, "method": "Browser.close"}); err != nil {
		return nil, err
	}
	_, _, _ = conn.ReadMessage()
	return reply.Result.Cookies, nil
}

func awaitDevToolsURL(ctx context.Context, profile string) (string, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		contents, _ := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")) // #nosec G304
		port, path, _ := strings.Cut(string(contents), "\n")
		if path != "" {
			return "ws://127.0.0.1:" + port + strings.TrimSpace(path), nil
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}
