package permission

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The permission ladder: ask -> auto -> full access (not root).

func request(t *testing.T, svc Service, opts CreatePermissionRequest) bool {
	t.Helper()
	ok, err := svc.Request(context.TODO(), opts)
	require.NoError(t, err)
	return ok
}

// waitActive waits for a request to reach the UI-facing queue, which happens
// once Request has decided it must ask.
func waitActive(t *testing.T, svc Service) []PermissionRequest {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if active := svc.ActiveRequests(); len(active) > 0 {
			return active
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func TestAutoModeApprovesRoutineAndAsksAboutDanger(t *testing.T) {
	t.Parallel()
	svc := NewPermissionService("/tmp", nil, nil)
	svc.SetPermissionMode(PermissionModeAuto)

	require.True(t, request(t, svc, CreatePermissionRequest{
		ToolName: "bash", Action: "execute", Description: "ls",
	}), "routine work should run unprompted in auto mode")

	// A dangerous command must not be answered silently. Request blocks until
	// a decision, so ask in the background and deny it to unblock.
	done := make(chan bool, 1)
	go func() {
		ok, _ := svc.Request(context.TODO(), CreatePermissionRequest{
			ToolName: "bash", Action: "execute", Description: "rm -rf /",
			Danger: "recursive delete",
		})
		done <- ok
	}()
	active := waitActive(t, svc)
	require.NotEmpty(t, active, "auto mode must surface a dangerous command")
	svc.Deny(active[0])
	require.False(t, <-done)
}

func TestFullModeApprovesDangerButAsksAboutRoot(t *testing.T) {
	t.Parallel()
	svc := NewPermissionService("/tmp", nil, nil)
	svc.SetPermissionMode(PermissionModeFull)

	require.True(t, request(t, svc, CreatePermissionRequest{
		ToolName: "bash", Action: "execute", Description: "rm -rf build",
		Danger: "recursive delete",
	}), "full access should run dangerous commands without asking")

	done := make(chan bool, 1)
	go func() {
		ok, _ := svc.Request(context.TODO(), CreatePermissionRequest{
			ToolName: "bash", Action: "execute", Description: "sudo systemctl restart nginx",
			RequiresRoot: true,
		})
		done <- ok
	}()
	active := waitActive(t, svc)
	require.NotEmpty(t, active, "full access must ask before becoming root")
	svc.Grant(active[0])
	require.True(t, <-done)
}

func TestNormalModeAsksAboutEverything(t *testing.T) {
	t.Parallel()
	svc := NewPermissionService("/tmp", nil, nil)
	svc.SetPermissionMode(PermissionModeNormal)

	done := make(chan bool, 1)
	go func() {
		ok, _ := svc.Request(context.TODO(), CreatePermissionRequest{
			ToolName: "bash", Action: "execute", Description: "ls",
		})
		done <- ok
	}()
	active := waitActive(t, svc)
	require.NotEmpty(t, active)
	svc.Deny(active[0])
	require.False(t, <-done)
}

func TestModeNamesAndSkips(t *testing.T) {
	t.Parallel()
	require.Equal(t, "normal", PermissionModeNormal.Name())
	require.Equal(t, "auto", PermissionModeAuto.Name())
	require.Equal(t, "full", PermissionModeFull.Name())

	require.False(t, PermissionModeNormal.SkipsPrompts())
	for _, mode := range []PermissionMode{PermissionModeAuto, PermissionModeFull, PermissionModeYolo, PermissionModeSysadmin} {
		require.True(t, mode.SkipsPrompts(), "%s should skip prompts", mode.Name())
	}
	// Only YOLO refuses dangerous commands on its own; auto and full ask.
	require.True(t, PermissionModeYolo.RefusesDangerous())
	require.False(t, PermissionModeAuto.RefusesDangerous())
	require.False(t, PermissionModeFull.RefusesDangerous())
}

func TestEscalatesPrivileges(t *testing.T) {
	t.Parallel()
	tests := []struct {
		command string
		want    bool
	}{
		{"ls -la", false},
		{"sudo systemctl restart nginx", true},
		{"sudo apt install ripgrep", true},
		{"/usr/bin/sudo -i", true},
		{"doas pfctl -f /etc/pf.conf", true},
		{"su - root", true},
		{"pkexec visudo", true},
		{"echo sudo", false},
		{"rg 'sudo' .", false},
		{"ls && sudo rm -rf /tmp/x", true},
		{"cd /tmp; sudo make install", true},
		{"FOO=bar sudo ls", true},
		{"env FOO=bar sudo ls", true},
		{"command sudo ls", true},
		{"echo $(sudo whoami)", true}, // substitution runs its own command
		{"", false},
		{"grep -r sudoers /etc", false},
		// Wrappers and shells that hide the escalating program.
		{"timeout 5 sudo id", true},
		{"timeout 5s sudo id", true},
		{"nice -n 10 sudo id", true},
		{"env -i FOO=bar sudo id", true},
		{"sh -c 'sudo id'", true},
		{"bash -lc \"sudo systemctl restart nginx\"", true},
		{"bash -c 'ls -la'", false},
		// A here-string is the script the shell runs, like -c.
		{`bash <<< "sudo id"`, true},
		{`bash <<< 'sudo id'`, true},
		{`bash <<< "ls -la"`, false},
		{"eval 'sudo id'", true},
		{`find . -exec sudo rm {} \;`, true},
		{`\sudo id`, true},
		{"(sudo id)", true},
		{"echo `sudo id`", true},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, EscalatesPrivileges(tt.command), "command: %q", tt.command)
	}
}
