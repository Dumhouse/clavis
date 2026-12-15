package server_test

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLocalReadMemory reports process RSS under a repeatable SQLite read load.
func TestLocalReadMemory(t *testing.T) {
	if os.Getenv("CLAVIS_TEST_READ_MEMORY") != "1" {
		t.Skip("set CLAVIS_TEST_READ_MEMORY=1 to measure server test-process RSS")
	}
	f := newRateLimitedFixture(t, 10000)
	owner, _ := f.setup(t)
	path := "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets"
	for i := range 100 {
		rec := owner.request(http.MethodPost, path, map[string]string{
			"key": fmt.Sprintf("LOAD_%03d", i), "value": "fixture",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("seed secret: %d %s", rec.Code, rec.Body)
		}
	}
	rss := func() (int, error) {
		out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output() //nolint:gosec // Fixed executable and numeric PID.
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(strings.TrimSpace(string(out)))
	}
	runtime.GC()
	idle, err := rss()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	var workers sync.WaitGroup
	const concurrency, requestsPerWorker = 8, 100
	for range concurrency {
		workers.Go(func() {
			reader := *owner
			reader.cookies = append([]*http.Cookie(nil), owner.cookies...)
			for range requestsPerWorker {
				if rec := reader.request(http.MethodGet, path, nil); rec.Code != http.StatusOK {
					t.Errorf("GET secrets = %d", rec.Code)
					return
				}
			}
		})
	}
	done := make(chan struct{})
	go func() {
		workers.Wait()
		close(done)
	}()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	peak := idle
	for {
		select {
		case <-ticker.C:
			value, err := rss()
			if err != nil {
				<-done
				t.Fatal(err)
			}
			peak = max(peak, value)
		case <-done:
			t.Logf("%d reads, %d concurrent, 100 keys, %s. Idle RSS %d KiB, peak sampled RSS %d KiB",
				concurrency*requestsPerWorker, concurrency, time.Since(started).Round(time.Millisecond), idle, peak)
			return
		}
	}
}
