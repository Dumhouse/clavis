package cli

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestFriendlyNetworkError(t *testing.T) {
	wrap := func(target string, errno error) error {
		return fmt.Errorf("client: GET x: %w", &url.Error{Op: "Get", URL: target,
			Err: &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", errno)}})
	}
	remote := "https://10.0.0.1/api/v1/auth/me"
	if got := friendlyNetworkError(wrap(remote, syscall.ECONNREFUSED)); !strings.Contains(got, "nothing is listening") || !strings.Contains(got, "https://10.0.0.1") {
		t.Fatalf("refused: %q", got)
	}
	if got := friendlyNetworkError(wrap(remote, syscall.EHOSTUNREACH)); !strings.Contains(got, "no network route") {
		t.Fatalf("unreachable: %q", got)
	}
	refused := syscall.ECONNREFUSED
	if runtime.GOOS == "windows" {
		refused = syscall.Errno(10061) // WSAECONNREFUSED from connectex
	}
	for _, host := range []string{"localhost", "127.0.0.1", "[::1]"} {
		target := "http://" + host + ":8080/api/v1/auth/device/code"
		got := friendlyNetworkError(wrap(target, refused))
		if !strings.Contains(got, "clavis server") || !strings.Contains(got, "setup link") || !strings.Contains(got, "--server") {
			t.Errorf("local refusal at %s: %q", host, got)
		}
	}
	if got := friendlyNetworkError(errors.New("boom")); got != "" {
		t.Fatalf("non-network error rewritten: %q", got)
	}
}
