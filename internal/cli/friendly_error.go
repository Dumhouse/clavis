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
	var hostname string
	if u, parseErr := url.Parse(urlErr.URL); parseErr == nil && u.Host != "" {
		host = u.Scheme + "://" + u.Host
		hostname = u.Hostname()
	}
	head := fmt.Sprintf("Can't reach the Clavis server at %s.", host)

	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.As(err, &dnsErr):
		return head + "\nThe address could not be resolved. Check for typos and connect to your team's network or VPN if needed. If you're unsure of the address, ask your administrator for the Clavis sign-in URL."
	case connectionRefused(err):
		if strings.EqualFold(hostname, "localhost") || net.ParseIP(hostname).IsLoopback() {
			return head + "\nTo start a local server, open another terminal and run:\n\n  clavis server\n\n" +
				"Leave that terminal open. If it prints a setup link, open it and create the owner account.\n" +
				"If you already have a Clavis server, connect using its URL with `--server <url>`."
		}
		return head + "\nThe machine answered but nothing is listening on that port. Open your team's Clavis sign-in page in a browser to confirm the URL, including the port. If the page is also down, contact your administrator."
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

func connectionRefused(err error) bool {
	const wsaeconnrefused = syscall.Errno(10061)
	return errors.Is(err, syscall.ECONNREFUSED) ||
		(runtime.GOOS == "windows" && errors.Is(err, wsaeconnrefused))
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

// printError explains network and sign-in failures and preserves their details in debug mode.
func printError(err error, opts *Options, write func(format string, args ...any)) {
	if msg := friendlyNetworkError(err); msg != "" {
		write("%s\n", msg)
		if opts.Debug {
			write("\nDetails: %s\n", strings.TrimSpace(err.Error()))
		} else {
			write("\nRun `clavis doctor` for a full check.\n")
		}
		return
	}
	if msg := friendlyAPIError(err, opts); msg != "" {
		write("Error: %s\n\nDetails: %s\n", msg, strings.TrimSpace(err.Error()))
		return
	}
	write("Error: %v\n", err)
}
