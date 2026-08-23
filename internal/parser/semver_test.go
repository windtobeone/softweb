package parser

import (
	"testing"
)

func TestIsStableVersion(t *testing.T) {
	tests := []struct {
		ver      string
		expected bool
	}{
		{"1.87.0", true},
		{"24.07", true},
		{"v2.44.0", true},
		{"1.88.0-insider", false},
		{"1.0.0-beta.1", false},
		{"2.0.0-alpha", false},
		{"3.0.0-rc2", false},
		{"1.2.3-preview", false},
		{"1.2.3-nightly", false},
		{"", false},
	}

	for _, tt := range tests {
		if got := IsStableVersion(tt.ver); got != tt.expected {
			t.Errorf("IsStableVersion(%q) = %v, want %v", tt.ver, got, tt.expected)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		v1       string
		v2       string
		expected int
	}{
		{"1.87.0", "1.86.0", 1},
		{"1.86.0", "1.87.0", -1},
		{"1.87.0", "1.87.0", 0},
		{"v1.87.0", "1.87.0", 0},
		{"24.07", "24.06", 1},
		{"2.44.0", "2.44.0.1", -1},
		{"2.44.0.1", "2.44.0", 1},
		{"1.10.0", "1.9.5", 1},
		{"2.0", "2.0.0", 0},
	}

	for _, tt := range tests {
		if got := CompareVersions(tt.v1, tt.v2); got != tt.expected {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.v1, tt.v2, got, tt.expected)
		}
	}
}
