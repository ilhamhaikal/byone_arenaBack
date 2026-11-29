// Package appdir membantu aplikasi menemukan file di samping executable.
//
// Windows Service dijalankan dengan working directory C:\Windows\System32,
// sehingga .env, folder migrations, dan file pendukung lain harus dicari
// relatif terhadap lokasi EXE, bukan current directory.
package appdir

import (
	"os"
	"path/filepath"
)

// ExecutableDir mengembalikan folder tempat binary berada.
func ExecutableDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe)
}

// Prepare memindahkan working directory ke folder EXE bila folder itu berisi
// .env. Pada `go run` folder sementara tidak berisi .env, sehingga working
// directory development tidak berubah.
func Prepare() {
	dir := ExecutableDir()
	if _, err := os.Stat(filepath.Join(dir, ".env")); err != nil {
		return
	}
	cwd, err := os.Getwd()
	if err == nil && samePath(cwd, dir) {
		return
	}
	_ = os.Chdir(dir)
}

// Resolve mencari path relatif di working directory lalu di folder EXE.
// Nilai pertama yang ada dikembalikan sebagai path absolut.
func Resolve(rel string) string {
	if abs, err := filepath.Abs(rel); err == nil {
		if _, statErr := os.Stat(abs); statErr == nil {
			return abs
		}
	}
	candidate := filepath.Join(ExecutableDir(), rel)
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return rel
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}
