package licensekey

import "testing"

func TestValidateHardware(t *testing.T) {
	tests := []struct {
		name     string
		expected string
		actual   string
		wantErr  bool
	}{
		{name: "legacy tanpa hardware", expected: "", actual: "hw-abc"},
		{name: "cocok", expected: "hw-abc", actual: "hw-abc"},
		{name: "cocok case-insensitive", expected: "HW-ABC", actual: "hw-abc"},
		{name: "beda perangkat", expected: "hw-abc", actual: "hw-def", wantErr: true},
		{name: "hardware kosong", expected: "hw-abc", actual: "", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p := &Payload{HardwareID: test.expected}
			err := ValidateHardware(p, test.actual)
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateHardware() error = %v, wantErr = %v", err, test.wantErr)
			}
		})
	}
	if err := ValidateHardware(nil, "hw-abc"); err == nil {
		t.Fatal("payload nil harus ditolak")
	}
}
