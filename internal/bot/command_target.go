/*
 * TgMusicBot - Telegram Music Bot
 * Copyright (c) 2025-2026 Ashok Shau
 * Licensed under GNU GPL v3
 */

package bot

import (
	"strings"

	td "github.com/AshokShau/gotdbot"
)

// commandTargetsThisBot lets ordinary commands work as before, while ensuring
// an explicitly addressed command (for example /skip@MyBot) is only handled
// by the matching bot deployment.
func commandTargetsThisBot(c *td.Client, m *td.Message) bool {
	if c == nil || m == nil {
		return false
	}

	fields := strings.Fields(m.GetText())
	if len(fields) == 0 {
		return true
	}

	command := fields[0]
	at := strings.IndexByte(command, '@')
	if at < 0 {
		return true
	}

	target := strings.TrimPrefix(command[at+1:], "@")
	if target == "" {
		return true
	}

	username := strings.TrimPrefix(c.Me().Username, "@")
	if username == "" {
		return false
	}

	return strings.EqualFold(target, username)
}
