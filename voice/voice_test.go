package voice

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

// Mutation: dropping the deadline branch turns the deadline row RED.
func TestExitStatus(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	expiredCtx, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want string
	}{
		{
			name: "canceled ctx",
			ctx:  canceledCtx,
			err:  errors.New("signal: killed"),
			want: "canceled",
		},
		{
			name: "expired deadline",
			ctx:  expiredCtx,
			err:  errors.New("signal: killed"),
			want: "deadline_exceeded",
		},
		{
			// Zero value: a real *exec.ExitError whose process never exited
			// normally, so ExitCode reports -1. Built by hand; no command runs.
			name: "exit error with live ctx",
			ctx:  context.Background(),
			err:  &exec.ExitError{},
			want: "-1",
		},
		{
			name: "other error with live ctx",
			ctx:  context.Background(),
			err:  errors.New("exec: not found"),
			want: "start_failed",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := exitStatus(c.ctx, c.err); got != c.want {
				t.Errorf("exitStatus() = %q, want %q", got, c.want)
			}
		})
	}
}
