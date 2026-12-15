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

	"github.com/dumhouse/clavis/pkg/problem"
)

// friendlyNetworkError turns a raw transport failure ("dial tcp …: connect: no
// route to host") into a short explanation with a next step. It returns "" for
// errors that are not network failures, so the caller prints them unchanged.
func friendlyNetworkError(err error) string {
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		return ""
	}
	host := urlErr.URL
	if u, parseErr := url.Parse(urlErr.URL); parseErr == nil && u.Host != "" {
		host = u.Scheme + "://" + u.Host
	}
	head := fmt.Sprintf("Can't reach the Clavis server at %s.", host)

	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.As(err, &dnsErr):
		return head + "\nThe address could not be resolved. Check it for typos: clavis login --server <address>"
	case errors.Is(err, syscall.ECONNREFUSED):
		return head + "\nThe machine answered but nothing is listening on that port. Is the server running? (on the server: docker logs clavis)"
	case errors.Is(err, syscall.EHOSTUNREACH):
		msg := head + "\nThere is no network route to it. Check that you are on the same network or VPN."
		if runtime.GOOS == "darwin" {
			msg += "\nIf ping works but this does not, macOS may be blocking your terminal from the local network:" +
				"\nSystem Settings → Privacy & Security → Local Network → turn on your terminal app, then retry."
		}
		return msg
	case errors.As(err, &netErr) && netErr.Timeout():
		return head + "\nThe connection timed out. A firewall may be dropping it, or the server is down."
	}
	return ""
}

// friendlyAPIError rewrites the server's "Unauthorized" answer into what the
// person should do next. It returns "" for every other error.
func friendlyAPIError(err error, opts *Options) string {
	var p *problem.Problem
	if !errors.As(err, &p) || p.Status != 401 {
		return ""
	}
	server := ""
	if resolved, resolveErr := opts.resolveContext(false); resolveErr == nil {
		server = resolved.Server
	}
	if os.Getenv("CLAVIS_TOKEN") != "" {
		return "The token in CLAVIS_TOKEN was rejected by " + server + ". It may be expired, revoked or for another server.\n" +
			"Create a new one, or unset CLAVIS_TOKEN and run `clavis login`."
	}
	return fmt.Sprintf("Your sign-in to %s has expired or was revoked.\nSign in again with: clavis login", server)
}

// printError writes err to stderr, in plain words for network and sign-in
// failures, with the technical detail on a second line.
func printError(err error, opts *Options, write func(format string, args ...any)) {
	if msg := friendlyNetworkError(err); msg != "" {
		write("Error: %s\n\nDetails: %s\nRun `clavis doctor` for a full check.\n", msg, strings.TrimSpace(err.Error()))
		return
	}
	if msg := friendlyAPIError(err, opts); msg != "" {
		write("Error: %s\n\nDetails: %s\n", msg, strings.TrimSpace(err.Error()))
		return
	}
	write("Error: %v\n", err)
}
