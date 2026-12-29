package cctv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ProbeResult adalah ringkasan stream video yang ditemukan ffprobe.
type ProbeResult struct {
	Codec  string
	Width  int
	Height int
	FPS    float64
}

// Probe mencoba membuka RTSP dan membaca info stream video pertama.
// Dipakai tombol "Tes Koneksi" sebelum kamera disimpan.
func Probe(ctx context.Context, ffprobePath, rtspURL string) (*ProbeResult, error) {
	if strings.TrimSpace(ffprobePath) == "" {
		ffprobePath = "ffprobe"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, ffprobePath,
		"-v", "error",
		"-rtsp_transport", "udp",
		"-timeout", "10000000",
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name,width,height,avg_frame_rate",
		"-of", "json",
		rtspURL,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := sanitizeStreamError(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return nil, errors.New(detail)
	}

	var payload struct {
		Streams []struct {
			CodecName    string `json:"codec_name"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			AvgFrameRate string `json:"avg_frame_rate"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		return nil, fmt.Errorf("gagal membaca hasil ffprobe: %w", err)
	}
	if len(payload.Streams) == 0 {
		return nil, errors.New("stream video tidak ditemukan")
	}
	s := payload.Streams[0]
	if s.Width <= 0 || s.Height <= 0 {
		return nil, errors.New("kamera tidak mengirim video yang valid")
	}
	return &ProbeResult{
		Codec:  strings.ToLower(s.CodecName),
		Width:  s.Width,
		Height: s.Height,
		FPS:    parseFrameRate(s.AvgFrameRate),
	}, nil
}

func parseFrameRate(raw string) float64 {
	parts := strings.SplitN(raw, "/", 2)
	if len(parts) == 2 {
		num, err1 := strconv.ParseFloat(parts[0], 64)
		den, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 == nil && err2 == nil && den > 0 {
			return num / den
		}
	}
	v, _ := strconv.ParseFloat(raw, 64)
	return v
}

// sanitizeStreamError membuang kredensial RTSP dari pesan error sebelum
// dikirim ke client atau ditulis ke log.
func sanitizeStreamError(msg string) string {
	msg = strings.TrimSpace(msg)
	msg = rtspCredentialPattern.ReplaceAllString(msg, "rtsp://***@")
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	return msg
}

// rtspCredentialPattern mencocokkan userinfo pada URL RTSP, mis.
// rtsp://admin:rahasia@192.168.1.10/stream.
var rtspCredentialPattern = regexp.MustCompile(`rtsp://[^/@\s]+@`)
