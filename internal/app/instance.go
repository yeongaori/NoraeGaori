package app

import (
	"errors"
	"os"
	"path/filepath"

	"noraegaori/internal/logger"
)

var errAlreadyRunning = errors.New("another bot is already running in this folder")

func lockInstance() (*os.File, error) {
	path := filepath.Join("data", "noraegaori.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		logger.Warnf("Failed to lock %s: %v", path, err)
		return nil, nil
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600) // #nosec G304
	if err != nil {
		logger.Warnf("Failed to lock %s: %v", path, err)
		return nil, nil
	}

	err = lockFile(file)
	if errors.Is(err, errAlreadyRunning) == true {
		_ = file.Close()
		return nil, err
	}
	if err != nil {
		logger.Warnf("Failed to lock %s: %v", path, err)
	}
	return file, nil
}
