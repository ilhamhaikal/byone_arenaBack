package cctv

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	// frameMaxAge: frame dianggap masih live bila umurnya di bawah ini.
	frameMaxAge = 3 * time.Second
	// frameWait: berapa lama request snapshot menunggu frame pertama/baru.
	frameWait = 6 * time.Second
	// idleTimeout: stream dimatikan bila tidak ada request selama ini.
	idleTimeout = 45 * time.Second
	// staleTimeout: stream dianggap macet bila tidak ada frame selama ini.
	staleTimeout = 10 * time.Second
	// restartDelay mencegah ffmpeg dijalankan ulang terlalu cepat saat offline.
	restartDelay = 4 * time.Second

	maxJPEGBytes     = 16 << 20
	initialJPEGBytes = 1 << 20
)

// ErrFrameTimeout dikembalikan bila kamera belum mengirim gambar.
var ErrFrameTimeout = errors.New("kamera belum mengirim gambar")

var (
	jpegSOI = []byte{0xFF, 0xD8}
	jpegEOI = []byte{0xFF, 0xD9}
)

// Source adalah satu stream kamera yang akan ditarik ffmpeg.
//
// Satu kamera sengaja hanya memakai satu sesi RTSP. Banyak kamera IP (termasuk
// Yoosee) membatasi jumlah koneksi; grid dan fullscreen cukup membaca frame
// terakhir yang sama dengan frekuensi polling berbeda.
type Source struct {
	ID       string
	URL      string
	FPS      int
	MaxWidth int
}

// Manager mengelola satu proses ffmpeg per kamera dan menyimpan frame JPEG
// terakhir di memori. Semua client membaca frame yang sama, sehingga kamera
// tidak dibuka berkali-kali untuk setiap penonton.
type Manager struct {
	ffmpeg string
	log    *zap.Logger
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	sessions map[string]*session
}

// NewManager membuat manager stream. ffmpegPath boleh kosong (default: ffmpeg).
func NewManager(ffmpegPath string, log *zap.Logger) *Manager {
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		ffmpeg:   ffmpegPath,
		log:      log,
		ctx:      ctx,
		cancel:   cancel,
		sessions: make(map[string]*session),
	}
}

// Start menjalankan janitor yang mematikan stream idle/macet.
func (m *Manager) Start() {
	go m.janitor()
}

// Stop menghentikan semua proses ffmpeg. Dipanggil saat server shutdown.
func (m *Manager) Stop() {
	m.cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		s.stop()
	}
	m.sessions = make(map[string]*session)
}

// StopCamera menghentikan stream milik satu kamera (dipakai setelah
// konfigurasi kamera diubah/dihapus).
func (m *Manager) StopCamera(cameraID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[cameraID]; ok {
		s.stop()
		delete(m.sessions, cameraID)
	}
}

// GetFrame mengembalikan JPEG terbaru untuk satu kamera. Bila belum ada
// stream, ffmpeg dijalankan otomatis; bila frame sudah basi, request menunggu
// sebentar sampai frame baru tersedia.
func (m *Manager) GetFrame(ctx context.Context, src Source) ([]byte, error) {
	s, err := m.acquire(src)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(frameWait)
	for {
		frame, at, done, errMsg := s.state()
		if len(frame) > 0 && time.Since(at) <= frameMaxAge {
			return frame, nil
		}
		if done {
			if errMsg == "" {
				errMsg = "stream kamera berhenti"
			}
			return nil, errors.New(errMsg)
		}
		if time.Now().After(deadline) {
			return nil, ErrFrameTimeout
		}
		select {
		case <-s.notify:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (m *Manager) acquire(src Source) (*session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.ctx.Err() != nil {
		return nil, errors.New("server sedang berhenti")
	}
	if s, ok := m.sessions[src.ID]; ok {
		if s.url == src.URL && s.fps == normalizedFPS(src.FPS) && s.maxWidth == src.MaxWidth {
			s.touch()
			// Stream yang mati dibiarkan sebentar agar request yang sedang
			// menunggu mendapat pesan error, bukan restart tanpa henti.
			if !s.isDone() || time.Since(s.startedAt) < restartDelay {
				return s, nil
			}
		}
		s.stop()
		delete(m.sessions, src.ID)
	}

	s := newSession(src, m.ffmpeg, m.log)
	if err := s.start(m.ctx); err != nil {
		return nil, err
	}
	m.sessions[src.ID] = s
	return s, nil
}

func (m *Manager) janitor() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
		}

		now := time.Now()
		m.mu.Lock()
		for key, s := range m.sessions {
			if now.Sub(s.lastAccessTime()) > idleTimeout || s.frameAge(now) > staleTimeout {
				s.stop()
				delete(m.sessions, key)
				m.log.Debug("Stream CCTV dihentikan karena idle/macet",
					zap.String("camera", key))
			}
		}
		m.mu.Unlock()
	}
}

type session struct {
	key      string
	url      string
	fps      int
	maxWidth int
	ffmpeg   string
	log      *zap.Logger

	startedAt time.Time
	cancel    context.CancelFunc
	stopOnce  sync.Once
	stopping  bool

	mu         sync.RWMutex
	frame      []byte
	frameAt    time.Time
	done       bool
	errMsg     string
	lastAccess time.Time
	notify     chan struct{}

	stderr limitedBuffer
}

func normalizedFPS(fps int) int {
	if fps <= 0 {
		return 8
	}
	return fps
}

func newSession(src Source, ffmpeg string, log *zap.Logger) *session {
	return &session{
		key:        src.ID,
		url:        src.URL,
		fps:        normalizedFPS(src.FPS),
		maxWidth:   src.MaxWidth,
		ffmpeg:     ffmpeg,
		log:        log,
		lastAccess: time.Now(),
		notify:     make(chan struct{}, 1),
	}
}

func (s *session) start(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel

	args := buildFFmpegArgs(s.url, s.fps, s.maxWidth)
	cmd := exec.CommandContext(ctx, s.ffmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return fmt.Errorf("gagal menyiapkan output ffmpeg: %w", err)
	}
	cmd.Stderr = &s.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("ffmpeg tidak dapat dijalankan: %w", err)
	}
	s.startedAt = time.Now()

	go s.readLoop(stdout)
	go func() {
		err := cmd.Wait()
		s.finish(err)
	}()
	return nil
}

func (s *session) readLoop(stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, initialJPEGBytes), maxJPEGBytes)
	scanner.Split(splitJPEG)
	for scanner.Scan() {
		token := scanner.Bytes()
		if len(token) < 4 {
			continue
		}
		frame := make([]byte, len(token))
		copy(frame, token)

		s.mu.Lock()
		s.frame = frame
		s.frameAt = time.Now()
		s.mu.Unlock()
		s.signal()
	}
	if err := scanner.Err(); err != nil {
		s.mu.Lock()
		if s.errMsg == "" {
			s.errMsg = "gagal membaca stream kamera: " + err.Error()
		}
		s.mu.Unlock()
	}
	// stdout tertutup berarti ffmpeg berhenti/macet; pastikan proses berakhir.
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *session) finish(err error) {
	s.mu.Lock()
	s.done = true
	stopping := s.stopping
	if s.errMsg == "" && err != nil &&
		!errors.Is(err, context.Canceled) &&
		!strings.Contains(err.Error(), "signal: killed") &&
		!stopping {
		msg := strings.TrimSpace(s.stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		s.errMsg = sanitizeStreamError(msg)
	}
	errMsg := s.errMsg
	hasFrame := len(s.frame) > 0
	s.mu.Unlock()
	s.signal()

	if errMsg != "" {
		s.log.Warn("Stream CCTV berhenti",
			zap.String("camera", s.key),
			zap.String("detail", errMsg))
	} else if !hasFrame {
		s.log.Warn("Stream CCTV berhenti tanpa frame", zap.String("camera", s.key))
	}
}

func (s *session) state() ([]byte, time.Time, bool, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.frame, s.frameAt, s.done, s.errMsg
}

func (s *session) isDone() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.done
}

func (s *session) touch() {
	s.mu.Lock()
	s.lastAccess = time.Now()
	s.mu.Unlock()
}

func (s *session) lastAccessTime() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastAccess
}

func (s *session) frameAge(now time.Time) time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.frameAt.IsZero() {
		return now.Sub(s.startedAt)
	}
	return now.Sub(s.frameAt)
}

func (s *session) signal() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *session) stop() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.stopping = true
		s.mu.Unlock()
		if s.cancel != nil {
			s.cancel()
		}
	})
}

func buildFFmpegArgs(rtspURL string, fps, maxWidth int) []string {
	fps = normalizedFPS(fps)
	vf := fmt.Sprintf("fps=%d", fps)
	if maxWidth > 0 {
		vf += fmt.Sprintf(",scale=%d:-2", maxWidth)
	}
	return []string{
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin",
		"-rtsp_transport", "udp",
		"-timeout", "10000000",
		"-i", rtspURL,
		"-an",
		"-vf", vf,
		"-q:v", "7",
		"-threads", "3",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"-",
	}
}

// splitJPEG memisahkan frame JPEG yang ditulis berurutan oleh ffmpeg
// (image2pipe). JPEG di dalam stream tidak boleh mengandung 0xFFD9 sebelum
// EOI karena byte 0xFF di entropy data selalu di-stuff dengan 0x00.
func splitJPEG(data []byte, atEOF bool) (advance int, token []byte, err error) {
	start := bytes.Index(data, jpegSOI)
	if start < 0 {
		if atEOF && len(data) > 0 {
			return len(data), nil, nil
		}
		return 0, nil, nil
	}
	rel := bytes.Index(data[start+len(jpegSOI):], jpegEOI)
	if rel < 0 {
		if atEOF {
			return len(data), nil, nil
		}
		if start > 0 {
			// Buang sampah sebelum SOI agar buffer tidak tumbuh terus.
			return start, nil, nil
		}
		return 0, nil, nil
	}
	end := start + len(jpegSOI) + rel + len(jpegEOI)
	return end, data[start:end], nil
}

// limitedBuffer menyimpan hanya bagian akhir stderr untuk diagnosa.
type limitedBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b = append(l.b, p...)
	const max = 8192
	if len(l.b) > max {
		l.b = append([]byte(nil), l.b[len(l.b)-max:]...)
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.TrimSpace(string(l.b))
}
