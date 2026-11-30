//Copyright By Akash Dakshwanshi (ZoxxOP)


package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ashokshau/tgmusic/internal/config"
)


func downloadFromAnanyaAPI(videoID string, video bool) (string, error) {
	if videoID == "" {
		return "", errors.New("videoID is empty")
	}

	apiURL := strings.TrimRight(config.ApiUrl, "/")
	if apiURL == "" || config.ApiKey == "" {
		return "", errors.New("ANANYA_API_URL or ANANYA_API_KEY is not set")
	}

	kind, ext, timeout := "audio", "mp3", 5*time.Minute
	if video {
		kind, ext, timeout = "video", "mp4", 10*time.Minute
	}

	if err := os.MkdirAll(config.DownloadsDir, 0o755); err != nil {
		return "", fmt.Errorf("could not create downloads dir: %w", err)
	}

	filePath := filepath.Join(config.DownloadsDir, videoID+"."+ext)
	if info, err := os.Stat(filePath); err == nil && info.Size() > 0 {
		return filePath, nil
	}

	params := url.Values{
		"url":     {videoID},
		"type":    {kind},
		"api_key": {config.ApiKey},
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL+"/download?"+params.Encode(), nil)
	if err != nil {
		return "", errors.New(maskAPIKey(err.Error()))
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download API request failed: %s", maskAPIKey(err.Error()))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return "", fmt.Errorf("download API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	tmp := filePath + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n == 0 {
		_ = os.Remove(tmp)
		if copyErr != nil {
			return "", fmt.Errorf("download API stream failed: %s", maskAPIKey(copyErr.Error()))
		}
		if closeErr != nil {
			return "", closeErr
		}
		return "", errors.New("download API returned an empty file")
	}

	if err := os.Rename(tmp, filePath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return filePath, nil
}

func maskAPIKey(s string) string {
	if config.ApiKey == "" {
		return s
	}
	return strings.ReplaceAll(s, config.ApiKey, "***")
}
