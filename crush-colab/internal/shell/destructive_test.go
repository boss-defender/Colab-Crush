package shell

import "testing"

func TestDestructiveReason(t *testing.T) {
	t.Parallel()
	tests := []struct {
		command string
		want    bool
	}{
		{"ls -la", false},
		{"rg foo .", false},
		{"go test ./...", false},
		{"rm -rf build", true},
		{"cd /tmp && rm -f x", true},
		{"git clean -fd", true},
		{"git clean -n", false},
		{"git reset --hard HEAD~1", true},
		{"git status", false},
		{"mv a b", true},
		{"chmod 600 secrets", true},
		{"dd if=/dev/zero of=/dev/sda", true},
		{"echo hi > out.txt", false}, // redirection is the write tool's job
		{"kill -9 1234", true},
	}
	for _, tt := range tests {
		got := DestructiveReason(tt.command) != ""
		if got != tt.want {
			t.Errorf("DestructiveReason(%q) = %q, want non-empty=%v", tt.command, DestructiveReason(tt.command), tt.want)
		}
	}
}
