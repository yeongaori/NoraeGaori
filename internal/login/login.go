package login

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"noraegaori/internal/config"
	"noraegaori/internal/logger"
)

const (
	cookiesPath    = "config/youtube_cookies.txt"
	newCookiesPath = "config/new_youtube_cookies.txt"
	signInURL      = "https://accounts.google.com/ServiceLogin?service=youtube&continue=https%3A%2F%2Fwww.youtube.com%2Fsignin%3Faction_handle_signin%3Dtrue%26next%3D%252F"
)

var (
	errNoBrowser   = errors.New("no supported browser could be opened")
	errNotSignedIn = errors.New("no YouTube login was found")
)

func Run(ctx context.Context) error {
	err := saveLogin(ctx)
	switch {
	case err == nil:
		logger.Infof("Saved the YouTube login to %s.", cookiesPath)
	case errors.Is(err, errNoBrowser) == true:
		logger.Error("No supported browser could be opened.")
		logger.Info("Export your YouTube cookies to a cookies.txt file in Netscape format and set its path as youtube_cookies_file in config/config.json.")
	case errors.Is(err, errNotSignedIn) == true:
		logger.Error("No YouTube login was found. Run the command again and sign in before closing the window.")
	default:
		logger.Errorf("Failed to save the YouTube login: %v", err)
	}
	return err
}

func saveLogin(ctx context.Context) error {
	path := findBrowser()
	if path == "" {
		return errNoBrowser
	}

	profile, err := os.MkdirTemp("", "noraegaori-login-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(profile); err != nil {
			logger.Warnf("Failed to delete %s, which holds the YouTube login: %v", profile, err)
		}
	}()

	if err := openLoginWindow(ctx, path, profile); err != nil {
		return err
	}
	cookies, err := readBrowserCookies(ctx, path, profile)
	if err != nil {
		return err
	}
	isSignedIn := slices.ContainsFunc(cookies, func(cookie *browserCookie) bool {
		return cookie.Name == "__Secure-1PSID" && cookie.Domain == ".youtube.com"
	})
	if isSignedIn == false {
		return errNotSignedIn
	}

	if err := os.MkdirAll("config", 0750); err != nil {
		return err
	}
	if err := os.WriteFile(newCookiesPath, formatCookies(cookies), 0600); err != nil {
		return err
	}
	if err := os.Rename(newCookiesPath, cookiesPath); err != nil {
		return err
	}
	return config.SetYouTubeCookiesFile(cookiesPath)
}

func openLoginWindow(ctx context.Context, path, profile string) error {
	logger.Info("Sign in to YouTube in the browser window, then close it.")

	err := createBrowserCommand(ctx, path, profile, signInURL).Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errNoBrowser
	}
	return nil
}

func formatCookies(cookies []*browserCookie) []byte {
	var file bytes.Buffer
	file.WriteString("# Netscape HTTP Cookie File\n")
	for _, cookie := range cookies {
		host := "." + strings.TrimPrefix(cookie.Domain, ".")
		if strings.HasSuffix(host, ".google.com") == false && strings.HasSuffix(host, ".youtube.com") == false {
			continue
		}

		if cookie.IsHTTPOnly == true {
			file.WriteString("#HttpOnly_")
		}
		hasSubdomains := strings.ToUpper(fmt.Sprint(strings.HasPrefix(cookie.Domain, ".")))
		isSecure := strings.ToUpper(fmt.Sprint(cookie.IsSecure))
		expires := max(int64(cookie.Expires), 0)
		fmt.Fprintf(&file, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", cookie.Domain, hasSubdomains, cookie.Path, isSecure, expires, cookie.Name, cookie.Value)
	}
	return file.Bytes()
}
