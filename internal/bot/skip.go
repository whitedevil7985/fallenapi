/*
 * TgMusicBot - Telegram Music Bot
 *  Copyright (c) 2025-2026 Ashok Shau
 *
 *  Licensed under GNU GPL v3
 *  See https://github.com/AshokShau/TgMusicBot
 */

package bot

import (
	"ashokshau/tgmusic/internal/cache"
	"ashokshau/tgmusic/internal/calls"
	"ashokshau/tgmusic/internal/messaging"
	"fmt"

	td "github.com/AshokShau/gotdbot"
)

func skipHandler(c *td.Client, m *td.Message) error {
	if !commandTargetsThisBot(c, m) {
		return td.EndGroups
	}

	if !adminMode(c, m) {
		return td.EndGroups
	}

	chatID := m.ChatId
	if !cache.ChatCache.IsActive(chatID) {
		_, _ = replyOrSend(c, m, "The bot is not streaming in the video chat.", nil)
		return nil
	}

	silent := messaging.SilentCommand(m)
	var status *td.Message
	if !silent {
		var err error
		status, err = replyOrSend(c, m, "⏭ Skipping current track...", nil)
		if err != nil {
			return err
		}
	}

	started := calls.Calls.PlayNextAsync(c, chatID, func(playErr error) {
		if playErr != nil {
			c.Logger.Warn("Failed to skip track", "chat_id", chatID, "error", playErr)
			if status != nil {
				_, _ = status.EditText(c, fmt.Sprintf("Unable to skip the current track: %s", playErr.Error()), nil)
			}
			return
		}

		if status != nil {
			_ = c.DeleteMessages(chatID, []int64{status.Id}, &td.DeleteMessagesOpts{Revoke: true})
		}
	}, silent)

	if !started && status != nil {
		_, _ = status.EditText(c, "A track change is already in progress. Please wait.", nil)
	}

	return nil
}
