/*
 * TgMusicBot - Telegram Music Bot
 *  Copyright (c) 2025-2026 Ashok Shau
 *
 *  Licensed under GNU GPL v3
 *  See https://github.com/AshokShau/TgMusicBot
 */

package main

/*
#cgo linux LDFLAGS: -L . -lntgcalls -lm -lz -lresolv
#cgo darwin LDFLAGS: -L . -lntgcalls -lc++ -lz -lbz2 -liconv -framework AVFoundation -framework AudioToolbox -framework CoreAudio -framework QuartzCore -framework CoreMedia -framework VideoToolbox -framework AppKit -framework Metal -framework MetalKit -framework OpenGL -framework IOSurface -framework ScreenCaptureKit

// Currently is supported only dynamically linked library on Windows due to
// https://github.com/golang/go/issues/63903
#cgo windows LDFLAGS: -L. -lntgcalls
#include "ntgcalls/ntgcalls.h"
#include "glibc_compatibility.h"
*/
import "C"
import (
	"ashokshau/tgmusic/internal/bot"
	"ashokshau/tgmusic/internal/calls"
	"ashokshau/tgmusic/internal/cleanup"
	"ashokshau/tgmusic/internal/config"
	"ashokshau/tgmusic/internal/db"
	"ashokshau/tgmusic/internal/disk"
	"ashokshau/tgmusic/internal/downloader"
	"ashokshau/tgmusic/ntgcalls"
	"context"
	"fmt"
	_ "net/http/pprof"
	"os"
	"path/filepath"
	"time"

	"github.com/AshokShau/gotdbot"
)

//go:generate go run github.com/AshokShau/gotdbot/scripts/tools

func main() {
	if err := config.LoadEnv(); err != nil {
		panic(err)
	}

	downloadsDir, err := filepath.Abs(config.DownloadsDir)
	if err != nil {
		panic(err)
	}
	diskContext, stopDisk := context.WithCancel(context.Background())
	defer stopDisk()
	disk.Start(diskContext, downloadsDir)

	tdDir := "td"
	_ = os.Remove(tdDir)
	manager := gotdbot.NewClientManager("")
	clientConfig := gotdbot.DefaultClientConfig()
	clientConfig.AutoRetry = &gotdbot.AutoRetry{
		ChatNotFound:    true,
		MessageNotFound: true,
		MaxFloodWait:    5 * time.Second,
	}
	clientConfig.UpdateWorkers = 32
	clientConfig.UpdateQueueSize = 5000

	clientConfig.DatabaseDirectory = tdDir
	clientConfig.ParseMode = gotdbot.ParseModeHTML
	clientConfig.FilesDirectory = filepath.Join(downloadsDir, "main")
	client, err := manager.RegisterClient(config.ApiId, config.ApiHash, config.Token, clientConfig)
	if err != nil {
		panic("failed to register client: " + err.Error())
	}

	// Scope MongoDB collections to this primary bot's Telegram ID so multiple
	// deployments sharing one MongoDB database do not share user/chat records.
	if err := db.InitDatabase(client.Me().Id); err != nil {
		panic("failed to connect database: " + err.Error())
	}

	if config.DlBotToken != "" {
		dlClientConfig := gotdbot.DefaultClientConfig()
		dlClientConfig.AutoRetry = &gotdbot.AutoRetry{
			ChatNotFound:    true,
			MessageNotFound: true,
		}
		dlClientConfig.UpdateWorkers = 16
		dlClientConfig.UpdateQueueSize = 2000

		dlClientConfig.DatabaseDirectory = tdDir + "_dl"
		dlClientConfig.FilesDirectory = filepath.Join(downloadsDir, "dl")
		_ = os.Remove(dlClientConfig.DatabaseDirectory)

		dlClient, err := manager.RegisterClient(config.ApiId, config.ApiHash, config.DlBotToken, dlClientConfig)
		if err != nil {
			client.Logger.Warnf("failed to register dl client: %s", err.Error())
			downloader.DlBot = client
		} else {
			downloader.DlBot = dlClient
			dlClient.Logger.Infof("dl client registered")
		}
	}

	for i, session := range config.SessionStrings {
		err = calls.Calls.StartClient(config.ApiId, config.ApiHash, session, fmt.Sprintf("_%d", i))
		if err != nil {
			panic("failed to start client: " + err.Error())
		}
	}

	calls.Calls.RegisterHandlers(client)
	cleanupScheduler, stopCleanup := cleanup.Start(client)
	defer stopCleanup()
	bot.LoadModules(client, cleanupScheduler.CancelChat)
	bot.StartJoinRequestDM(client)
	msg := fmt.Sprintf("Bot started\nNtgCalls %s", ntgcalls.Version())
	client.Logger.Info(msg)
	_, _ = client.SendMessage(config.LoggerId, msg, nil)
	manager.Idle()
	client.Logger.Info("The bot is shutting down...")
	calls.Calls.StopAllClients()
	_ = os.Remove(config.DownloadsDir)
}
