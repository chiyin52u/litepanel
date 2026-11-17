package dockerx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

type pullMessage struct {
	Status   string `json:"status"`
	ID       string `json:"id"`
	Progress string `json:"progress"`
	Error    string `json:"error"`
}

func (s *Service) Pull(ctx context.Context, ref string, report func(string)) error {
	rc, err := s.PullImage(ctx, ref)
	if err != nil {
		return err
	}
	defer rc.Close()
	dec := json.NewDecoder(rc)
	var pending string
	var last time.Time
	flush := func(force bool) {
		if pending == "" {
			return
		}
		if !force && time.Since(last) < 700*time.Millisecond {
			return
		}
		if report != nil {
			report(pending)
		}
		pending = ""
		last = time.Now()
	}
	for {
		var msg pullMessage
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			flush(true)
			return s.wrap(err)
		}
		text, fatal := formatPull(msg)
		if fatal {
			flush(true)
			return errors.New(text)
		}
		if text == "" {
			continue
		}
		if pullBusy(msg.Status) {
			pending = text
			flush(false)
			continue
		}
		flush(true)
		if report != nil {
			report(text)
		}
		last = time.Now()
	}
	flush(true)
	return nil
}

func pullBusy(status string) bool {
	switch status {
	case "Downloading", "Extracting", "Verifying Checksum":
		return true
	default:
		return false
	}
}

func formatPull(msg pullMessage) (string, bool) {
	if strings.TrimSpace(msg.Error) != "" {
		return strings.TrimSpace(msg.Error), true
	}
	text := strings.TrimSpace(msg.Status)
	if msg.ID != "" && text != "" {
		text = msg.ID + " " + text
	}
	if msg.Progress != "" {
		text = strings.TrimSpace(text + " " + msg.Progress)
	}
	return text, false
}
