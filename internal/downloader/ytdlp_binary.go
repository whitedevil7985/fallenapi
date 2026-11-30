package downloader

import (
	"fmt"
	"os"
	"os/exec"
)

// ytdlpBinary resolves the yt-dlp executable from configuration or PATH.
// Heroku's Docker image installs yt-dlp at /usr/local/bin/yt-dlp.
func ytdlpBinary() (string, error) {
	if configured := os.Getenv("YTDLP_PATH"); configured != "" {
		path, err := exec.LookPath(configured)
		if err != nil {
			return "", fmt.Errorf("yt-dlp executable configured by YTDLP_PATH was not found: %w", err)
		}
		return path, nil
	}

	path, err := exec.LookPath("yt-dlp")
	if err != nil {
		return "", fmt.Errorf("yt-dlp executable was not found in PATH: %w", err)
	}
	return path, nil
}
