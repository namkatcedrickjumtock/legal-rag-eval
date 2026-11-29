package indexer

import "testing"

func TestCanIndexDocument(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status string
		want   bool
	}{
		{"published", true},
		{"revision", true},
		{"revisionReview", true},
		{"inProgress", false},
		{"validated", false},
		{"reviewed", false},
		{"archived", false},
		{"backup", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.status, func(t *testing.T) {
			t.Parallel()
			if got := canIndexDocument(tc.status); got != tc.want {
				t.Fatalf("canIndexDocument(%q) = %v, want %v", tc.status, got, tc.want)
			}
		})
	}
}
