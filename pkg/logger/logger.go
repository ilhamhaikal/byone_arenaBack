package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// Options mengatur tujuan output logger.
type Options struct {
	// FilePath jika diisi, log juga ditulis ke file ini (dengan rotasi).
	FilePath string
	// Console mengaktifkan output ke stdout. Untuk Windows Service,
	// stdout tidak terlihat sehingga sebaiknya dimatikan.
	Console bool
}

// New membuat logger baru berdasarkan environment (console saja).
func New(env, level string) (*zap.Logger, error) {
	return NewWithOptions(env, level, Options{Console: true})
}

// NewWithOptions membuat logger dengan output console dan/atau file.
func NewWithOptions(env, level string, opts Options) (*zap.Logger, error) {
	var logLevel zapcore.Level
	if err := logLevel.UnmarshalText([]byte(level)); err != nil {
		logLevel = zapcore.InfoLevel
	}

	encoderCfg := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}

	var encoder zapcore.Encoder
	if env == "production" {
		encoder = zapcore.NewJSONEncoder(encoderCfg)
	} else {
		encoderCfg.EncodeLevel = zapcore.CapitalColorLevelEncoder
		encoder = zapcore.NewConsoleEncoder(encoderCfg)
	}

	writers := make([]zapcore.WriteSyncer, 0, 2)
	if opts.Console {
		writers = append(writers, zapcore.AddSync(os.Stdout))
	}
	if opts.FilePath != "" {
		fileWriter, err := newRotatingWriter(opts.FilePath, 10<<20, 5)
		if err != nil {
			return nil, fmt.Errorf("membuka file log %s: %w", opts.FilePath, err)
		}
		writers = append(writers, zapcore.AddSync(fileWriter))
	}
	if len(writers) == 0 {
		return nil, fmt.Errorf("tidak ada tujuan log yang aktif")
	}

	core := zapcore.NewCore(
		encoder,
		zapcore.NewMultiWriteSyncer(writers...),
		logLevel,
	)

	return zap.New(core, zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel)), nil
}

// rotatingWriter menulis log ke file dan memutar file bila melewati batas
// ukuran. Tidak memakai dependency eksternal agar binary Windows tetap kecil.
type rotatingWriter struct {
	mu         sync.Mutex
	path       string
	maxSize    int64
	maxBackups int
	file       *os.File
	size       int64
}

func newRotatingWriter(path string, maxSize int64, maxBackups int) (*rotatingWriter, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	return &rotatingWriter{
		path:       path,
		maxSize:    maxSize,
		maxBackups: maxBackups,
		file:       file,
		size:       info.Size(),
	}, nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.maxSize > 0 && w.size+int64(len(p)) > w.maxSize {
		w.rotate()
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingWriter) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Sync()
}

// rotate menutup file aktif lalu menggeser file lama: .1, .2, dst.
// Error diabaikan karena logging tidak boleh menghentikan server.
func (w *rotatingWriter) rotate() {
	_ = w.file.Close()

	for i := w.maxBackups - 1; i >= 1; i-- {
		_ = os.Rename(
			fmt.Sprintf("%s.%d", w.path, i),
			fmt.Sprintf("%s.%d", w.path, i+1),
		)
	}
	_ = os.Rename(w.path, w.path+".1")

	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		// Bila gagal membuka ulang, buat writer tetap hidup dengan file
		// sementara agar proses tidak panic.
		file, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0o600)
	}
	w.file = file
	w.size = 0
}
