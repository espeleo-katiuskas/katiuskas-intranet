package osmmirror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// UserAgent is what the downloads say: who calls and nothing more (no person, no project).
const UserAgent = "intranet-osm-mirror/1.0"

// Download brings the file at url into dir, as name, unless the one already there is as new: it asks with
// If-Modified-Since, so a file that did not change costs one request and no bytes. It says whether there is
// a new file. The new one is written beside the old and swapped in when whole, so a download that fails
// leaves the old one alone, and it carries the server's date as its modification time.
func Download(ctx context.Context, client *http.Client, url, dir, name string) (path string, fresh bool, err error) {
	path = filepath.Join(dir, name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("User-Agent", UserAgent)
	if info, statErr := os.Stat(path); statErr == nil {
		req.Header.Set("If-Modified-Since", info.ModTime().UTC().Format(http.TimeFormat))
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		return path, false, nil
	case http.StatusOK:
	default:
		err := fmt.Errorf("download %s: status %d", url, resp.StatusCode)
		// A server that is busy or failing may be better later; one that says no, or that there is
		// nothing, will say it again.
		if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			return "", false, err
		}
		return "", false, permanent(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, permanent(err)
	}
	tmp, err := os.CreateTemp(dir, name+".part-")
	if err != nil {
		return "", false, permanent(err)
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, resp.Body)
	if err == nil && resp.ContentLength >= 0 && n != resp.ContentLength {
		err = fmt.Errorf("download %s: got %d bytes of %d", url, n, resp.ContentLength)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", false, err
	}
	if modified, parseErr := http.ParseTime(resp.Header.Get("Last-Modified")); parseErr == nil {
		_ = os.Chtimes(tmp.Name(), time.Now(), modified)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", false, permanent(err)
	}
	return path, true, nil
}

// permanentError is a failure that trying again will not mend: the server refused, or this machine cannot
// write the file.
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func permanent(err error) error { return &permanentError{err} }

// Retry says how a download that fails is tried again.
type Retry struct {
	// Attempts is how many times it is tried in all (1 is no retry).
	Attempts int
	// Delays are the waits between one attempt and the next; the last one is used again if there are more
	// attempts than delays.
	Delays []time.Duration
	// Sleep waits for a delay (or for the context to end, which it answers); nil is the real wait.
	Sleep func(ctx context.Context, d time.Duration) error
	// OnRetry is told of each failure that is going to be tried again, with the wait that follows.
	OnRetry func(attempt int, wait time.Duration, err error)
}

// DefaultRetry is what the weekly load does: four attempts, a minute, five and fifteen minutes apart, which
// covers a network that goes down for a while without holding the run up for much more than half an hour.
var DefaultRetry = Retry{Attempts: 4, Delays: []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// DownloadWithRetry is Download, tried again when it fails for what may pass: the network (a connection that
// does not open or breaks half way, a file that arrives short) and a server that is busy (408, 429 and 5xx).
// What will not mend by waiting (a refusal, a name that is not there, a disk that cannot be written) fails at
// once, and so does a context that ends. The last error is the one that is answered.
func DownloadWithRetry(ctx context.Context, client *http.Client, url, dir, name string, r Retry) (path string, fresh bool, err error) {
	attempts := max(r.Attempts, 1)
	wait := r.Sleep
	if wait == nil {
		wait = sleep
	}
	for attempt := 1; ; attempt++ {
		path, fresh, err = Download(ctx, client, url, dir, name)
		var perm *permanentError
		if err == nil || attempt >= attempts || errors.As(err, &perm) || ctx.Err() != nil {
			return path, fresh, err
		}
		delay := time.Duration(0)
		if len(r.Delays) > 0 {
			delay = r.Delays[min(attempt-1, len(r.Delays)-1)]
		}
		if r.OnRetry != nil {
			r.OnRetry(attempt, delay, err)
		}
		if err := wait(ctx, delay); err != nil {
			return "", false, err
		}
	}
}
