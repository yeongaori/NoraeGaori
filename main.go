package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"noraegaori/internal/app"
	"noraegaori/internal/logger"
	"noraegaori/internal/login"
)

const (
	exitTokenInvalid = 3
	exitTokenMissing = 4
)

func main() {
	os.Exit(run())
}

func runLogin() int {
	logger.Initialize(os.Getenv("DEBUG_MODE") == "true")
	defer logger.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := login.Run(ctx); err != nil {
		return 1
	}
	return 0
}

func run() int {
	if len(os.Args) > 1 && os.Args[1] == "login" {
		return runLogin()
	}

	debug.SetGCPercent(300)

	err := app.LoadEnv()
	logger.Initialize(os.Getenv("DEBUG_MODE") == "true")
	defer logger.Close()
	if err != nil {
		logger.Warnf("%v", err)
	}

	token := os.Getenv("DISCORD_BOT_TOKEN")
	if token == "" {
		logger.Error("DISCORD_BOT_TOKEN is not set in environment variables")
		return exitTokenMissing
	}

	if err := app.Run(token); err != nil {
		if app.IsTokenInvalid(err) == true {
			logger.Error("DISCORD_BOT_TOKEN is invalid")
			return exitTokenInvalid
		}
		logger.Errorf("%v", err)
		return 1
	}
	return 0
}
