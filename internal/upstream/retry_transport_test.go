package upstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestIsRetryableTransportError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "canceled", err: context.Canceled, want: false},
		{name: "deadline", err: context.DeadlineExceeded, want: false},
		{name: "wrapped canceled", err: fmt.Errorf("forward: %w", context.Canceled), want: false},
		{name: "eof", err: io.EOF, want: true},
		{name: "unexpected eof", err: io.ErrUnexpectedEOF, want: true},
		{name: "net err closed", err: net.ErrClosed, want: true},
		{name: "econnreset", err: syscall.ECONNRESET, want: true},
		{name: "econnrefused", err: syscall.ECONNREFUSED, want: true},
		{name: "epipe", err: syscall.EPIPE, want: true},
		{
			name: "op error",
			err:  &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET},
			want: true,
		},
		{
			name: "syscall error",
			err:  &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET},
			want: true,
		},
		{
			name: "dns error",
			err:  &net.DNSError{Err: "no such host", Name: "example.invalid", IsNotFound: true},
			want: true,
		},
		{name: "http2 goaway text", err: errors.New("http2: server sent GOAWAY"), want: true},
		{name: "stream error text", err: errors.New("stream error: stream ID 1"), want: true},
		{name: "idle connection text", err: errors.New("http: server closed idle connection"), want: true},
		{name: "closed network text", err: errors.New("read: use of closed network connection"), want: true},
		{name: "tls handshake timeout text", err: errors.New("net/http: TLS handshake timeout"), want: true},
		{name: "generic application error", err: errors.New("invalid api key"), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsRetryableTransportError(tc.err); got != tc.want {
				t.Fatalf("IsRetryableTransportError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
