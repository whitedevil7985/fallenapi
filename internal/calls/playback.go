/*
 * TgMusicBot - Telegram Music Bot
 *  Copyright (c) 2025-2026 Ashok Shau
 *
 *  Licensed under GNU GPL v3
 *  See https://github.com/AshokShau/TgMusicBot
 */

package calls

import (
	"ashokshau/tgmusic/internal/cache"
	"ashokshau/tgmusic/internal/db"
	"ashokshau/tgmusic/internal/disk"
	"ashokshau/tgmusic/internal/downloader"
	"ashokshau/tgmusic/internal/messaging"
	"ashokshau/tgmusic/internal/utils"
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"

	td "github.com/AshokShau/gotdbot"
)

// errorKind classifies a Telegram group call error for retry strategy.
type errorKind int

const (
	errFatal     errorKind = iota // return immediately with a user-facing message
	errRetryOnce                  // retry the same assistant once (e.g. participants race)
	errRotate                     // try a different assistant (flood/frozen/channels)
	errUnknown                    // log and return as-is
)

func classifyError(err error) errorKind {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "is closed"),
		strings.Contains(msg, "GROUPCALL_FORBIDDEN"):
		return errFatal
	case strings.Contains(msg, "GROUPCALL_INVALID"):
		return errFatal
	case strings.Contains(msg, "GROUPCALL_ADD_PARTICIPANTS_FAILED"),
		strings.Contains(msg, "Timeout while fetching data"),
		strings.Contains(msg, "INTERDC_X_CALL_ERROR"):
		return errRetryOnce
	case strings.Contains(msg, "CHANNELS_TOO_MUCH"),
		strings.Contains(msg, "FROZEN_METHOD_INVALID"),
		strings.Contains(msg, "FLOOD_WAIT_X"),
		strings.Contains(msg, "limiting join attempts"),
		strings.Contains(msg, "USER_DEACTIVATED"):
		return errRotate
	default:
		return errUnknown
	}
}

func fatalMessage(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "is closed") || strings.Contains(msg, "GROUPCALL_FORBIDDEN") {
		return errors.New("<b>No active video chat found.</b>\n\nPlease start one and <b>try again</b>")
	}

	if strings.Contains(msg, "GROUPCALL_INVALID") {
		return errors.New("<b>GROUPCALL_INVALID:</b> start a video chat and try again.\n\nIf the problem persists, please report it to the developer.")
	}
	return err
}

func (c *TelegramCalls) playMediaWithAssistant(bot *td.Client, chatID int64, filePath string, video bool, ffmpegParameters string, call *AssistantAccount, index int) error {
	if chatID > 0 {
		return errors.New("private calls are not supported for media playback")
	}

	if err := c.ensureAssistantMember(bot, chatID, call, index); err != nil {
		cache.ChatCache.ClearChat(chatID)
		return err
	}

	logger.Debug("Playing media in chat", "id", chatID, "path", filePath, "index", index)

	if ffmpegParameters == "" {
		c.clearPlayedTimeOffset(chatID)
	}

	mediaDesc := getMediaDescription(filePath, video, chatID, ffmpegParameters)
	if err := c.startCallStream(context.Background(), call, chatID, mediaDesc); err != nil {
		cache.ChatCache.ClearChat(chatID)
		return err
	}

	if db.Instance.GetLoggerStatus() {
		go sendLogger(bot, chatID, cache.ChatCache.GetPlayingTrack(chatID))
	}

	return nil
}

func (c *TelegramCalls) PlayMedia(bot *td.Client, chatID int64, filePath string, video bool, ffmpegParameters ...string) (err error) {
	release := disk.Hold(filePath)
	defer func() {
		if err == nil {
			disk.SetPlaying(chatID, filePath)
		}
		release()
	}()

	ffParam := ""
	if len(ffmpegParameters) > 0 {
		ffParam = ffmpegParameters[0]
	}

	call, index, err := c.GetAccount(chatID)
	if err != nil {
		return err
	}

	err = c.playMediaWithAssistant(bot, chatID, filePath, video, ffParam, call, index)
	if err == nil {
		_ = db.Instance.SetAssistant(chatID, index)
		return nil
	}

	switch classifyError(err) {
	case errFatal:
		return fatalMessage(err)

	case errUnknown:
		logger.Error("Failed to play the media", "error", err, "index", index, "chatID", chatID)
		return fmt.Errorf("playback failed: %w", err)

	case errRetryOnce:
		err = c.playMediaWithAssistant(bot, chatID, filePath, video, ffParam, call, index)
		if err == nil {
			_ = db.Instance.SetAssistant(chatID, index)
			return nil
		}
		if classifyError(err) != errRotate {
			return fmt.Errorf("playback failed: %w", err)
		}
		fallthrough // GROUPCALL_ADD_PARTICIPANTS_FAILED can escalate to rotation

	case errRotate:
		c.evictAssistant(chatID, index, err)
	}

	return c.rotateAndPlay(bot, chatID, filePath, video, ffParam, map[int]bool{index: true}, err)
}

func (c *TelegramCalls) evictAssistant(chatID int64, index int, err error) {
	_ = db.Instance.RemoveAssistant(chatID)
	if strings.Contains(err.Error(), "CHANNELS_TOO_MUCH") {
		go func() { _, _ = c.LeaveAllForAccount(index) }()
	}
}

func (c *TelegramCalls) rotateAndPlay(bot *td.Client, chatID int64, filePath string, video bool, ffmpegParameters string, tried map[int]bool, lastErr error) error {
	for {
		call, nextIndex, err := c.nextUntried(tried)
		if err != nil {
			logger.Error("Playback failed after full rotation", "error", lastErr, "chatID", chatID)
			return fmt.Errorf("playback failed after trying all assistants: %w", lastErr)
		}
		tried[nextIndex] = true

		err = c.playMediaWithAssistant(bot, chatID, filePath, video, ffmpegParameters, call, nextIndex)
		if err == nil {
			_ = db.Instance.SetAssistant(chatID, nextIndex)
			return nil
		}
		lastErr = err

		switch classifyError(err) {
		case errRetryOnce:
			err = c.playMediaWithAssistant(bot, chatID, filePath, video, ffmpegParameters, call, nextIndex)
			if err == nil {
				_ = db.Instance.SetAssistant(chatID, nextIndex)
				return nil
			}
			lastErr = err
			if classifyError(err) == errRotate {
				c.evictAssistant(chatID, nextIndex, err)
				continue
			}
			return fmt.Errorf("playback failed: %w", lastErr)

		case errRotate:
			c.evictAssistant(chatID, nextIndex, err)
			continue

		default:
			// errFatal or errUnknown — stop rotating.
			return fmt.Errorf("playback failed: %w", lastErr)
		}
	}
}

func (c *TelegramCalls) prepareTrackDownload(bot *td.Client, song *utils.PlayerCache, reply *td.Message) error {
	if song.FilePath != "" {
		return nil
	}

	dlPath, err := downloader.DlCachedTrack(song, bot, nil)
	song.FilePath = dlPath
	if err == nil && song.FilePath == "" {
		err = errors.New("download returned no file")
	}
	if err != nil {
		_, _ = reply.EditText(bot, "⚠️ Download failed. Skipping track...", nil)
		return err
	}

	return nil
}

// beginAdvance ensures only one queue transition runs per chat at a time.
// This prevents a manual skip and a stream-end callback from advancing twice.
func (c *TelegramCalls) beginAdvance(chatID int64) bool {
	c.advanceMu.Lock()
	defer c.advanceMu.Unlock()

	if c.advancing[chatID] {
		return false
	}
	c.advancing[chatID] = true
	return true
}

func (c *TelegramCalls) endAdvance(chatID int64) {
	c.advanceMu.Lock()
	delete(c.advancing, chatID)
	c.advanceMu.Unlock()
}

// PlayNext advances playback synchronously. User-facing handlers should use
// PlayNextAsync so song downloads and voice-chat joins do not block updates.
func (c *TelegramCalls) PlayNext(bot *td.Client, chatID int64, quiet ...bool) error {
	if !c.beginAdvance(chatID) {
		return nil
	}
	defer c.endAdvance(chatID)

	return c.playNext(bot, chatID, quiet...)
}

// PlayNextAsync performs the track transition in the background.
// It returns false if another transition is already running for this chat.
func (c *TelegramCalls) PlayNextAsync(bot *td.Client, chatID int64, done func(error), quiet ...bool) bool {
	if !c.beginAdvance(chatID) {
		return false
	}

	go func() {
		err := c.playNext(bot, chatID, quiet...)
		c.endAdvance(chatID)
		if done != nil {
			done(err)
		}
	}()
	return true
}

func (c *TelegramCalls) playNext(bot *td.Client, chatID int64, quiet ...bool) error {
	loop := cache.ChatCache.GetLoopCount(chatID)
	if loop > 0 {
		cache.ChatCache.SetLoopCount(chatID, loop-1)
		if currentsSong := cache.ChatCache.GetPlayingTrack(chatID); currentsSong != nil {
			return c.playTrack(bot, chatID, currentsSong, quiet...)
		}
	}

	finishedTrack := cache.ChatCache.RemoveCurrentSong(chatID)
	if nextSong := cache.ChatCache.GetPlayingTrack(chatID); nextSong != nil {
		return c.playTrack(bot, chatID, nextSong, quiet...)
	}

	lastTrack := cache.ChatCache.GetLastAutoplayTrackID(chatID)
	silent := len(quiet) > 0 && quiet[0]
	if finishedTrack != nil {
		silent = silent || finishedTrack.Silent
		if finishedTrack.Platform == utils.Telegram || finishedTrack.Platform == utils.DirectLink {
			lastTrack = strings.TrimSpace(finishedTrack.Name + " " + finishedTrack.Channel)
		}
	}
	if lastTrack != "" && cache.ChatCache.GetAutoplay(chatID) {
		return c.handleAutoplay(bot, chatID, lastTrack, silent)
	}

	return c.handleNoSong(bot, chatID, silent)
}

func prefetchTrackKey(song *utils.PlayerCache) string {
	if song == nil {
		return ""
	}
	if song.TrackID != "" {
		return song.TrackID
	}
	return song.URL
}

// PrefetchNext downloads only the next queued track in the background.
// At most three groups prefetch simultaneously, keeping Heroku resource use bounded.
func (c *TelegramCalls) PrefetchNext(bot *td.Client, chatID int64) {
	song := cache.ChatCache.GetUpcomingTrack(chatID)
	if song == nil || song.FilePath != "" || song.Platform == utils.DirectLink {
		return
	}

	key := prefetchTrackKey(song)
	if key == "" {
		return
	}

	c.prefetchMu.Lock()
	if cached, ok := c.prefetched[chatID]; ok {
		if cached.trackKey == key {
			c.prefetchMu.Unlock()
			return
		}
		delete(c.prefetched, chatID)
	}
	if job := c.prefetching[chatID]; job != nil {
		c.prefetchMu.Unlock()
		return
	}

	job := &prefetchJob{trackKey: key, done: make(chan struct{})}
	c.prefetching[chatID] = job
	c.prefetchMu.Unlock()

	go func() {
		// Prefetch opportunistically; never queue behind other groups' downloads.
		// If all slots are busy, playback falls back to its normal on-demand path.
		select {
		case c.prefetchSlots <- struct{}{}:
			defer func() { <-c.prefetchSlots }()
		default:
			c.prefetchMu.Lock()
			job.err = errors.New("prefetch capacity is busy")
			if c.prefetching[chatID] == job {
				delete(c.prefetching, chatID)
			}
			close(job.done)
			c.prefetchMu.Unlock()
			return
		}

		path, err := downloader.DlCachedTrack(song, bot, nil)
		nextKey := prefetchTrackKey(cache.ChatCache.GetUpcomingTrack(chatID))

		c.prefetchMu.Lock()
		job.path = path
		job.err = err
		if c.prefetching[chatID] == job {
			delete(c.prefetching, chatID)
			if err == nil && path != "" && nextKey == key {
				c.prefetched[chatID] = prefetchedFile{trackKey: key, path: path}
			}
		}
		close(job.done)
		c.prefetchMu.Unlock()

		if err != nil {
			slog.Debug("[Prefetch] Next track download failed; it will download on demand",
				"chat_id", chatID, "track_id", key, "error", err)
		}
		if nextKey != "" && nextKey != key {
			c.PrefetchNext(bot, chatID)
		}
	}()
}

func (c *TelegramCalls) takePrefetchedPath(chatID int64, song *utils.PlayerCache) string {
	key := prefetchTrackKey(song)
	if key == "" {
		return ""
	}

	c.prefetchMu.Lock()
	if cached, ok := c.prefetched[chatID]; ok {
		if cached.trackKey == key {
			delete(c.prefetched, chatID)
			c.prefetchMu.Unlock()
			return cached.path
		}
		delete(c.prefetched, chatID)
	}
	job := c.prefetching[chatID]
	c.prefetchMu.Unlock()

	if job != nil && job.trackKey == key {
		<-job.done
		if job.err == nil {
			return job.path
		}
	}
	return ""
}

func (c *TelegramCalls) clearPrefetch(chatID int64) {
	c.prefetchMu.Lock()
	delete(c.prefetched, chatID)
	delete(c.prefetching, chatID)
	c.prefetchMu.Unlock()
}

func (c *TelegramCalls) handleNoSong(bot *td.Client, chatID int64, quiet ...bool) error {
	_ = c.Stop(chatID, false)
	return nil
}

func (c *TelegramCalls) playTrack(bot *td.Client, chatID int64, song *utils.PlayerCache, quiet ...bool) error {
	reply, err := bot.SendMessage(chatID, fmt.Sprintf("Downloading %s...", song.Name), nil)
	if err != nil {
		slog.Info("[playTrack] Failed to send message", "error", err)
		return err
	}

	return c.PlayTrackWithMessage(bot, reply, chatID, song, quiet...)
}

// PlayTrackWithMessage starts the queued track using an existing progress message.
func (c *TelegramCalls) PlayTrackWithMessage(bot *td.Client, reply *td.Message, chatID int64, song *utils.PlayerCache, quiet ...bool) error {
	if song.FilePath == "" {
		song.FilePath = c.takePrefetchedPath(chatID, song)
	}
	if err := c.prepareTrackDownload(bot, song, reply); err != nil {
		// Already inside a queue transition; recurse without reacquiring its guard.
		return c.playNext(bot, chatID, quiet...)
	}

	if err := c.PlayMedia(bot, chatID, song.FilePath, song.IsVideo); err != nil {
		_, _ = reply.EditText(bot, err.Error(), &td.EditMessageTextOpts{ParseMode: "HTML", DisableWebPagePreview: true})
		return nil
	}

	// Start preparing the following queue item while this track is streaming.
	c.PrefetchNext(bot, chatID)

	if song.Duration == 0 {
		song.Duration = utils.GetMediaDuration(song.FilePath)
	}

	text := fmt.Sprintf(
		`<u><b>🎵 Started streaming</b></u>

<b>Title:</b> <a href='%s'>%s</a>

<b>Duration:</b> %s min
<b>Requested by:</b> %s`,
		html.EscapeString(song.URL),
		html.EscapeString(song.Name),
		utils.SecToMin(song.Duration),
		html.EscapeString(song.User),
	)

	_, err := messaging.FinishProgress(bot, reply, text, &td.EditMessageTextOpts{
		ReplyMarkup:           utils.ControlButtonsWithAutoplay("play", cache.ChatCache.GetAutoplay(chatID)),
		ParseMode:             "HTML",
		DisableWebPagePreview: true,
	}, song.Silent || (len(quiet) > 0 && quiet[0]))

	if err != nil {
		slog.Info("[playTrack] Failed to edit message", "error", err)
		return nil
	}

	return nil
}
