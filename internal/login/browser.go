package login

import "strings"

type browser struct {
	keyword     string
	commands    []string
	windowsPath string
}

var supportedBrowsers = []*browser{
	{keyword: "chrome", commands: []string{"google-chrome-stable", "google-chrome"}, windowsPath: `Google\Chrome\Application\chrome.exe`},
	{keyword: "chromium", commands: []string{"chromium", "chromium-browser"}, windowsPath: `Chromium\Application\chrome.exe`},
	{keyword: "edge", commands: []string{"microsoft-edge-stable", "microsoft-edge"}, windowsPath: `Microsoft\Edge\Application\msedge.exe`},
	{keyword: "brave", commands: []string{"brave-browser-stable", "brave-browser", "brave"}, windowsPath: `BraveSoftware\Brave-Browser\Application\brave.exe`},
	{keyword: "vivaldi", commands: []string{"vivaldi-stable", "vivaldi"}, windowsPath: `Vivaldi\Application\vivaldi.exe`},
	{keyword: "helium", commands: []string{"helium"}, windowsPath: `imput\Helium\Application\chrome.exe`},
}

func findBrowser() string {
	identifier, executable := readDefaultBrowser()
	for _, candidate := range supportedBrowsers {
		if strings.Contains(strings.ToLower(identifier), candidate.keyword) == false {
			continue
		}
		if executable != "" {
			return executable
		}
		if path := findExecutable(candidate); path != "" {
			return path
		}
	}

	for _, candidate := range supportedBrowsers {
		if path := findExecutable(candidate); path != "" {
			return path
		}
	}
	return ""
}
