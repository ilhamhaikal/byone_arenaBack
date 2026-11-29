package license

import "testing"

func TestUnitAvailability(t *testing.T) {
	tests := []struct {
		name     string
		maxUnits int
		used     int
		wantAdd  bool
		wantBind bool
	}{
		{name: "unlimited", maxUnits: 0, used: 100, wantAdd: true, wantBind: true},
		{name: "empty", maxUnits: 4, used: 0, wantAdd: true, wantBind: true},
		{name: "three of four", maxUnits: 4, used: 3, wantAdd: true, wantBind: true},
		{name: "exact limit", maxUnits: 4, used: 4, wantAdd: false, wantBind: true},
		{name: "over limit legacy", maxUnits: 4, used: 5, wantAdd: false, wantBind: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := unitsAvailable(test.maxUnits, test.used); got != test.wantAdd {
				t.Errorf("unitsAvailable(%d, %d) = %v, want %v", test.maxUnits, test.used, got, test.wantAdd)
			}
			if got := unitsBindable(test.maxUnits, test.used); got != test.wantBind {
				t.Errorf("unitsBindable(%d, %d) = %v, want %v", test.maxUnits, test.used, got, test.wantBind)
			}
		})
	}
}
