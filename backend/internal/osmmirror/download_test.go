package osmmirror_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/espeleo-katiuskas/katiuskas-intranet/backend/internal/osmmirror"
)

// A download is made only when the file changed, keeps the date of the server, says who calls, and a
// download that breaks leaves the old file alone.
func TestDownload(t *testing.T) {
	modified := time.Date(2026, 11, 16, 21, 22, 36, 0, time.UTC)
	var body = []byte("the extract")
	var requests, broken int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("User-Agent") != osmmirror.UserAgent {
			t.Errorf("unexpected client name %q", r.Header.Get("User-Agent"))
		}
		if since, err := http.ParseTime(r.Header.Get("If-Modified-Since")); err == nil && !modified.After(since) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if broken > 0 {
			broken--
			w.Header().Set("Content-Length", "100") // Says more than it sends.
			_, _ = w.Write(body)
			return
		}
		w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
		_, _ = w.Write(body)
	}))
	defer server.Close()
	dir := t.TempDir()
	ctx := context.Background()

	path, fresh, err := osmmirror.Download(ctx, server.Client(), server.URL, dir, "x.osm.pbf")
	if err != nil || !fresh || path != filepath.Join(dir, "x.osm.pbf") {
		t.Fatalf("first download: %q %v %v", path, fresh, err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.ModTime().Equal(modified) {
		t.Errorf("the file keeps the date of the server: %v %v", info.ModTime(), err)
	}
	if _, fresh, err := osmmirror.Download(ctx, server.Client(), server.URL, dir, "x.osm.pbf"); err != nil || fresh {
		t.Errorf("a file that did not change is not downloaded again: %v %v", fresh, err)
	}

	// A new version that breaks half way: an error, and the old file is still there and whole.
	modified = modified.Add(time.Hour)
	broken = 1
	if _, _, err := osmmirror.Download(ctx, server.Client(), server.URL, dir, "x.osm.pbf"); err == nil {
		t.Error("expected an error for a short download")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "the extract" {
		t.Errorf("the old file must stay: %q %v", data, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("no leftover of the failed download expected, got %d files", len(entries))
	}
	if _, fresh, err := osmmirror.Download(ctx, server.Client(), server.URL, dir, "x.osm.pbf"); err != nil || !fresh {
		t.Errorf("the next try gets it: %v %v", fresh, err)
	}
}

func TestDownloadStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	if _, _, err := osmmirror.Download(context.Background(), server.Client(), server.URL, t.TempDir(), "x"); err == nil {
		t.Error("expected an error for a 500")
	}
}

// A download that fails for what may pass is tried again, with the waits it is given; what will not pass is
// not, and neither is a context that ends.
func TestDownloadWithRetry(t *testing.T) {
	var waits []time.Duration
	retry := osmmirror.Retry{
		Attempts: 4, Delays: []time.Duration{time.Minute, 5 * time.Minute},
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil },
	}
	var status []int // What the server answers, one per request; the last one is kept.
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := status[min(requests, len(status)-1)]
		requests++
		switch code {
		case 200:
			_, _ = w.Write([]byte("the extract"))
		case 1: // A body that stops short.
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("short"))
		default:
			w.WriteHeader(code)
		}
	}))
	defer server.Close()
	try := func(codes ...int) (int, error) {
		status, requests, waits = codes, 0, nil
		var told int
		r := retry
		r.OnRetry = func(int, time.Duration, error) { told++ }
		_, _, err := osmmirror.DownloadWithRetry(context.Background(), server.Client(), server.URL, t.TempDir(), "x.osm.pbf", r)
		if told != len(waits) {
			t.Errorf("each retry is told: %d told, %d waits", told, len(waits))
		}
		return requests, err
	}

	if n, err := try(503, 1, 200); err != nil || n != 3 || len(waits) != 2 || waits[0] != time.Minute || waits[1] != 5*time.Minute {
		t.Errorf("a busy server and a short file, then the file: %v after %d requests, waits %v", err, n, waits)
	}
	if n, err := try(429, 408, 502, 200); err != nil || n != 4 || waits[2] != 5*time.Minute {
		t.Errorf("the last wait is used again: %v after %d requests, waits %v", err, n, waits)
	}
	if n, err := try(500); err == nil || n != 4 {
		t.Errorf("a server that keeps failing is given up on after the attempts: %v after %d requests", err, n)
	}
	for _, code := range []int{404, 403, 400} {
		if n, err := try(code, 200); err == nil || n != 1 || len(waits) != 0 {
			t.Errorf("%d is not tried again: %v after %d requests", code, err, n)
		}
	}
	if n, err := try(200); err != nil || n != 1 || len(waits) != 0 {
		t.Errorf("success first time: %v after %d requests", err, n)
	}

	// A network that is down (nothing listens) is tried again, and so is a connection that breaks.
	server.Close()
	status, requests, waits = []int{200}, 0, nil
	if _, _, err := osmmirror.DownloadWithRetry(context.Background(), server.Client(), server.URL, t.TempDir(), "x.osm.pbf", retry); err == nil || len(waits) != 3 {
		t.Errorf("no network: %v, waits %v", err, waits)
	}

	// A disk that cannot be written is not mended by waiting.
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer live.Close()
	waits = nil
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := osmmirror.DownloadWithRetry(context.Background(), live.Client(), live.URL, filepath.Join(file, "dir"), "x.osm.pbf", retry); err == nil || len(waits) != 0 {
		t.Errorf("a directory that cannot be made: %v, waits %v", err, waits)
	}

	// A context that ends stops the waiting.
	ctx, cancel := context.WithCancel(context.Background())
	stop := retry
	stop.Sleep = func(ctx context.Context, d time.Duration) error { cancel(); return ctx.Err() }
	status, requests = []int{503}, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++; w.WriteHeader(503) }))
	defer srv.Close()
	if _, _, err := osmmirror.DownloadWithRetry(ctx, srv.Client(), srv.URL, t.TempDir(), "x.osm.pbf", stop); err == nil || requests != 1 {
		t.Errorf("a context that ends: %v after %d requests", err, requests)
	}
}
