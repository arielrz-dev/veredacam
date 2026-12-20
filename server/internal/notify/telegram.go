package notify

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type TelegramNotifier struct {
	token  string
	chatID string
	client *http.Client
	log    *slog.Logger
}

func NewTelegram(token, chatID string, logger *slog.Logger) *TelegramNotifier {
	if token == "" || chatID == "" {
		return nil
	}
	return &TelegramNotifier{
		token:  token,
		chatID: chatID,
		client: &http.Client{Timeout: 15 * time.Second},
		log:    logger,
	}
}

func (t *TelegramNotifier) Enabled() bool {
	return t != nil && t.token != "" && t.chatID != ""
}

func (t *TelegramNotifier) SendPhotoAsync(photoPath, caption string, onSent func()) {
	if !t.Enabled() {
		return
	}
	go func() {
		delays := []time.Duration{0, 3 * time.Second, 10 * time.Second}
		for _, d := range delays {
			if d > 0 {
				time.Sleep(d)
			}
			if err := t.sendPhotoOnce(photoPath, caption); err == nil {
				if onSent != nil {
					onSent()
				}
				return
			} else {
				t.log.Warn("telegram sendPhoto attempt failed", "err", err)
			}
		}
	}()
}

func (t *TelegramNotifier) sendPhotoOnce(photoPath, caption string) error {
	f, err := os.Open(photoPath)
	if err != nil {
		return err
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("chat_id", t.chatID)
	_ = mw.WriteField("caption", caption)
	part, err := mw.CreateFormFile("photo", filepath.Base(photoPath))
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, f); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}

	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendPhoto", t.token)
	req, err := http.NewRequest(http.MethodPost, url, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("telegram HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
