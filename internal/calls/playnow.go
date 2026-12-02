package calls

import (
	"ashokshau/tgmusic/internal/cache"
	"errors"

	td "github.com/AshokShau/gotdbot"
)

// PlayNowAsync moves the selected queued track to the front and advances to it.
// The queue transition lock covers both operations so a stream-end callback
// cannot race between reordering and playback advancement.
func (c *TelegramCalls) PlayNowAsync(bot *td.Client, chatID int64, trackID string, done func(error)) bool {
	if !c.beginAdvance(chatID) {
		return false
	}

	go func() {
		var err error
		if !cache.ChatCache.MoveTrackToFront(chatID, trackID) {
			err = errors.New("track not found in queue")
		} else {
			err = c.playNext(bot, chatID)
		}

		c.endAdvance(chatID)
		if done != nil {
			done(err)
		}
	}()

	return true
}
