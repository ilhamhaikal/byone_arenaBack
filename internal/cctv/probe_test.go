package cctv

import (
	"strings"
	"testing"
)

func TestSanitizeStreamErrorRemovesCredentials(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "Error opening input file rtsp://admin:rahasia@192.168.100.64:554/onvif1.",
			want: "Error opening input file rtsp://***@192.168.100.64:554/onvif1.",
		},
		{
			in:   "rtsp://admin:rahasia@host/stream?x=1",
			want: "rtsp://***@host/stream?x=1",
		},
		{
			in:   "koneksi gagal tanpa URL",
			want: "koneksi gagal tanpa URL",
		},
	}
	for _, tc := range cases {
		got := sanitizeStreamError(tc.in)
		if got != tc.want {
			t.Fatalf("sanitizeStreamError(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if strings.Contains(got, "rahasia") {
			t.Fatalf("password masih terlihat pada %q", got)
		}
	}
}
