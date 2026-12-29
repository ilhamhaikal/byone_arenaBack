package cctv

import (
	"bufio"
	"bytes"
	"testing"
)

func TestSplitJPEGMultipleFrames(t *testing.T) {
	f1 := []byte{0xFF, 0xD8, 1, 2, 3, 0xFF, 0xD9}
	f2 := []byte{0xFF, 0xD8, 4, 5, 0xFF, 0xD9}
	payload := append([]byte("garbage"), append(f1, f2...)...)

	scanner := bufio.NewScanner(bytes.NewReader(payload))
	scanner.Split(splitJPEG)
	var got [][]byte
	for scanner.Scan() {
		token := append([]byte(nil), scanner.Bytes()...)
		got = append(got, token)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("jumlah frame = %d, want 2", len(got))
	}
	if !bytes.Equal(got[0], f1) || !bytes.Equal(got[1], f2) {
		t.Fatalf("frame tidak sesuai: %v %v", got[0], got[1])
	}
}

func TestBuildFFmpegArgs(t *testing.T) {
	args := buildFFmpegArgs("rtsp://example/stream", 10, 1280)
	joined := ""
	for _, a := range args {
		joined += a + " "
	}
	for _, want := range []string{
		"-rtsp_transport udp",
		"-vf fps=10,scale=1280:-2",
		"-f image2pipe",
		"-vcodec mjpeg",
	} {
		if !bytes.Contains([]byte(joined), []byte(want)) {
			t.Fatalf("argumen tidak memuat %q: %s", want, joined)
		}
	}
}
