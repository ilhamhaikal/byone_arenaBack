package middleware

import (
	"testing"

	"byone-arena/internal/adminevents"
)

func TestAdminEventTopics(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{"/api/v1/deposits/123/confirm", []string{adminevents.TopicDeposits, adminevents.TopicDashboard, adminevents.TopicReports}},
		{"/api/v1/payments/1", []string{adminevents.TopicDashboard, adminevents.TopicReports, adminevents.TopicDeposits}},
		{"/api/v1/sessions/start", []string{adminevents.TopicDashboard, adminevents.TopicReports, adminevents.TopicConsoles}},
		{"/api/v1/users/123", []string{adminevents.TopicUsers}},
		{"/api/v1/menus/1", []string{adminevents.TopicReports}},
		{"/api/v1/cctv/cameras", []string{adminevents.TopicCCTV}},
		{"/api/v1/auth/login", nil},
	}
	for _, tc := range cases {
		got := adminEventTopics(tc.path)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.path, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: got %v, want %v", tc.path, got, tc.want)
			}
		}
	}
}
