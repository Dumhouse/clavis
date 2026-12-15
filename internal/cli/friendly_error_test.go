package cli

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestFriendlyNetworkError(t *testing.T) {
	wrap := func(errno error) error {
		return fmt.Errorf("client: GET x: %w", &url.Error{Op: "Get", URL: "https://10.0.0.1/api/v1/auth/me",
			Err: &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", errno)}})
	}
	if got := friendlyNetworkError(wrap(syscall.ECONNREFUSED)); !strings.Contains(got, "nothing is listening") || !strings.Contains(got, "https://10.0.0.1") {
		t.Fatalf("refused: %q", got)
	}
	if got := friendlyNetworkError(wrap(syscall.EHOSTUNREACH)); !strings.Contains(got, "no network route") {
		t.Fatalf("unreachable: %q", got)
	}
	if got := friendlyNetworkError(errors.New("boom")); got != "" {
		t.Fatalf("non-network error rewritten: %q", got)
	}
}
