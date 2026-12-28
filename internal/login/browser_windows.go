//go:build windows

package login

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	associationIsProtocol = 0x1000
	associationExecutable = 2
	associationProgramID  = 20
)

var assocQueryString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")

func queryAssociation(kind uintptr) string {
	scheme, err := windows.UTF16PtrFromString("https")
	if err != nil {
		return ""
	}
	buffer := make([]uint16, 1024)
	size := uint32(len(buffer)) // #nosec G115

	result, _, _ := assocQueryString.Call(
		associationIsProtocol,
		kind,
		uintptr(unsafe.Pointer(scheme)), // #nosec G103
		0,
		uintptr(unsafe.Pointer(&buffer[0])), // #nosec G103
		uintptr(unsafe.Pointer(&size)),      // #nosec G103
	)
	if result != 0 {
		return ""
	}
	return windows.UTF16ToString(buffer)
}

func readDefaultBrowser() (identifier, executable string) {
	return queryAssociation(associationProgramID), queryAssociation(associationExecutable)
}

func findExecutable(candidate *browser) string {
	for _, variable := range []string{"LOCALAPPDATA", "ProgramFiles", "ProgramFiles(x86)"} {
		folder := os.Getenv(variable)
		if folder == "" {
			continue
		}
		path := filepath.Join(folder, candidate.windowsPath)
		if _, err := os.Stat(path); err == nil { // #nosec G703
			return path
		}
	}
	return ""
}
