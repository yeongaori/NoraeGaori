//go:build !windows

package login

import "os/exec"

func readDefaultBrowser() (identifier, executable string) {
	output, err := exec.Command("xdg-mime", "query", "default", "x-scheme-handler/https").Output()
	if err != nil {
		return "", ""
	}
	return string(output), ""
}

func findExecutable(candidate *browser) string {
	for _, command := range candidate.commands {
		if path, err := exec.LookPath(command); err == nil {
			return path
		}
	}
	return ""
}
