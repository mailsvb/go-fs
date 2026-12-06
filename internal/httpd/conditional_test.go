package httpd

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb/go-fs/internal/config"
)

// conditionalServer is newServer with a staging folder of its own, which it
// returns so a test can see that nothing is left behind there.
func conditionalServer(t *testing.T, tune func(*httpConfig)) (*testServer, string) {
	t.Helper()
	staging := t.TempDir()
	server := newServer(t, func(cfg *httpConfig) {
		cfg.UploadStagingFolder = staging
		if tune != nil {
			tune(cfg)
		}
	})
	return server, staging
}

// conditionalRequest is a PUT of body as john/doe with the headers given.
func conditionalRequest(server *testServer, path, body string, headers map[string]string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodPut, server.url(path), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("john", "doe")
	req.Header.Set("Content-Type", "application/octet-stream")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	return req, nil
}

func putIf(t *testing.T, server *testServer, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := conditionalRequest(server, path, body, headers)
	if err != nil {
		t.Fatal(err)
	}
	return do(t, req)
}

// etagOfPath is the ETag a GET of path as john/doe is answered with.
func etagOfPath(t *testing.T, server *testServer, path string) string {
	t.Helper()
	res := basic(t, server, http.MethodGet, path, "john", "doe", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status %d", path, res.StatusCode)
	}
	etag := res.Header.Get("ETag")
	if etag == "" {
		t.Fatalf("GET %s has no ETag", path)
	}
	return etag
}

func assertStagingEmpty(t *testing.T, staging string) {
	t.Helper()
	entries, err := os.ReadDir(staging)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Errorf("left in the staging folder: %s", entry.Name())
	}
}

// A GET names the version it serves, and answers a request that already has
// that version with 304.
func TestGetSendsAnETagAndHonoursIfNoneMatch(t *testing.T) {
	server := newServer(t, nil)
	server.write(t, "private/a.txt", "hello")
	etag := etagOfPath(t, server, "/private/a.txt")
	if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Errorf("the ETag %s is not a quoted strong one", etag)
	}

	req, err := http.NewRequest(http.MethodGet, server.url("/private/a.txt"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("john", "doe")
	req.Header.Set("If-None-Match", etag)
	res := do(t, req)
	if res.StatusCode != http.StatusNotModified {
		t.Errorf("GET with its own ETag was answered %d, want 304", res.StatusCode)
	}
	if got := res.Header.Get("ETag"); got != etag {
		t.Errorf("the 304 names %s, want %s", got, etag)
	}

	head := basic(t, server, http.MethodHead, "/private/a.txt", "john", "doe", nil)
	if got := head.Header.Get("ETag"); got != etag {
		t.Errorf("HEAD names %s, want %s", got, etag)
	}

	// a change is a new version
	server.write(t, "private/a.txt", "hello, world")
	if got := etagOfPath(t, server, "/private/a.txt"); got == etag {
		t.Error("the ETag did not change with the file")
	}
}

// A PUT without conditions behaves as it did, and names the version it left.
func TestUnconditionalPutSendsTheETag(t *testing.T) {
	server := newServer(t, nil)
	server.write(t, "private/a.txt", "one")
	res := basic(t, server, http.MethodPut, "/private/a.txt", "john", "doe", strings.NewReader("two"))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", res.StatusCode)
	}
	if got, want := res.Header.Get("ETag"), etagOfPath(t, server, "/private/a.txt"); got == "" || got != want {
		t.Errorf("the PUT named %q, a GET names %q", got, want)
	}
	if res.Header.Get("Last-Modified") == "" {
		t.Error("the PUT has no Last-Modified")
	}
}

func TestConditionalPutIfMatch(t *testing.T) {
	server, staging := conditionalServer(t, nil)
	server.write(t, "private/a.txt", "one")
	touch(t, server, "private/a.txt", time.Now().Add(-time.Hour))
	old := etagOfPath(t, server, "/private/a.txt")
	original, err := os.Stat(server.base + "/private/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	originalMode := original.Mode().Perm()

	res := putIf(t, server, "/private/a.txt", "two!", map[string]string{"If-Match": old})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("a matching If-Match was answered %d, want 200", res.StatusCode)
	}
	if got := server.read(t, "private/a.txt"); got != "two!" {
		t.Errorf("the file holds %q", got)
	}
	current := etagOfPath(t, server, "/private/a.txt")
	if got := res.Header.Get("ETag"); got != current || got == old {
		t.Errorf("the PUT named %q, a GET names %q, the old one was %q", got, current, old)
	}
	if res.Header.Get("Last-Modified") == "" {
		t.Error("the PUT has no Last-Modified")
	}
	// the replaced file keeps the mode of the one it replaced, not that of
	// the private staging file; compared with the original rather than with
	// 0644, since Windows reports every writable file as 0666
	if info, err := os.Stat(server.base + "/private/a.txt"); err != nil {
		t.Error(err)
	} else if info.Mode().Perm() != originalMode {
		t.Errorf("the replaced file has mode %v, the original had %v", info.Mode().Perm(), originalMode)
	}

	// the version it was changed from is no longer there to match
	res = putIf(t, server, "/private/a.txt", "three", map[string]string{"If-Match": old})
	if res.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("a stale If-Match was answered %d, want 412", res.StatusCode)
	}
	if got := server.read(t, "private/a.txt"); got != "two!" {
		t.Errorf("a refused PUT changed the file to %q", got)
	}

	// a list matches when one of it does, a weak ETag never does
	res = putIf(t, server, "/private/a.txt", "four", map[string]string{"If-Match": "W/" + current})
	if res.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("a weak If-Match was answered %d, want 412", res.StatusCode)
	}
	res = putIf(t, server, "/private/a.txt", "four", map[string]string{"If-Match": old + ", " + current})
	if res.StatusCode != http.StatusOK {
		t.Errorf("a list naming the ETag was answered %d, want 200", res.StatusCode)
	}

	// If-Match on a name with no file is a precondition that fails, and
	// creates nothing
	res = putIf(t, server, "/private/missing.txt", "x", map[string]string{"If-Match": old})
	if res.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("If-Match on a missing file was answered %d, want 412", res.StatusCode)
	}
	res = putIf(t, server, "/private/missing.txt", "x", map[string]string{"If-Match": "*"})
	if res.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("If-Match: * on a missing file was answered %d, want 412", res.StatusCode)
	}
	if _, err := os.Stat(server.base + "/private/missing.txt"); !os.IsNotExist(err) {
		t.Errorf("a refused If-Match created the file: %v", err)
	}
	assertStagingEmpty(t, staging)
}

func TestConditionalPutIfNoneMatchStar(t *testing.T) {
	server, staging := conditionalServer(t, nil)

	res := putIf(t, server, "/private/sync/new.txt", "first", map[string]string{"If-None-Match": "*"})
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("If-None-Match: * on a new name was answered %d, want 201", res.StatusCode)
	}
	if got := server.read(t, "private/sync/new.txt"); got != "first" {
		t.Errorf("the file holds %q", got)
	}
	if got, want := res.Header.Get("ETag"), etagOfPath(t, server, "/private/sync/new.txt"); got == "" || got != want {
		t.Errorf("the PUT named %q, a GET names %q", got, want)
	}

	res = putIf(t, server, "/private/sync/new.txt", "second", map[string]string{"If-None-Match": "*"})
	if res.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("If-None-Match: * on a taken name was answered %d, want 412", res.StatusCode)
	}
	if got := server.read(t, "private/sync/new.txt"); got != "first" {
		t.Errorf("a refused PUT changed the file to %q", got)
	}
	assertStagingEmpty(t, staging)
}

// Two writers that read the same version and both write on the condition
// that it is still there: exactly one of them gets to.
func TestConcurrentConditionalPutsOnlyOneWins(t *testing.T) {
	server, staging := conditionalServer(t, nil)
	server.write(t, "private/state.bin", "the original")
	touch(t, server, "private/state.bin", time.Now().Add(-time.Hour))
	etag := etagOfPath(t, server, "/private/state.bin")

	const writers = 8
	var (
		wg       sync.WaitGroup
		start    = make(chan struct{})
		statuses = make([]int, writers)
		errs     = make([]error, writers)
	)
	for i := range writers {
		wg.Go(func() {
			req, err := conditionalRequest(server, "/private/state.bin",
				fmt.Sprintf("writer %d", i), map[string]string{"If-Match": etag})
			if err != nil {
				errs[i] = err
				return
			}
			<-start
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				errs[i] = err
				return
			}
			_ = res.Body.Close()
			statuses[i] = res.StatusCode
		})
	}
	close(start)
	wg.Wait()

	winner := -1
	for i := range writers {
		if errs[i] != nil {
			t.Fatalf("writer %d: %v", i, errs[i])
		}
		switch statuses[i] {
		case http.StatusOK:
			if winner >= 0 {
				t.Errorf("writers %d and %d both won", winner, i)
			}
			winner = i
		case http.StatusPreconditionFailed:
		default:
			t.Errorf("writer %d was answered %d", i, statuses[i])
		}
	}
	if winner < 0 {
		t.Fatal("no writer won")
	}
	if got, want := server.read(t, "private/state.bin"), fmt.Sprintf("writer %d", winner); got != want {
		t.Errorf("the file holds %q, the winner wrote %q", got, want)
	}
	assertStagingEmpty(t, staging)
}

// The conditions are on top of the rights, never instead of them.
func TestConditionalPutKeepsTheRights(t *testing.T) {
	t.Run("token without overwrite", func(t *testing.T) {
		token, plain := fullToken(t, "sync")
		token.AllowUserFileOverwrite = nil
		server := newServer(t, func(cfg *httpConfig) { cfg.Tokens = []config.Token{token} })
		server.write(t, "private/a.txt", "one")
		etag := etagOfPath(t, server, "/private/a.txt")

		req, err := http.NewRequest(http.MethodPut, server.url("/private/a.txt"), strings.NewReader("two"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("If-Match", etag)
		if res := do(t, req); res.StatusCode != http.StatusForbidden {
			t.Errorf("status %d, want 403", res.StatusCode)
		}
		if got := server.read(t, "private/a.txt"); got != "one" {
			t.Errorf("the file was changed to %q", got)
		}

		// creating is still allowed, on the condition too
		req, err = http.NewRequest(http.MethodPut, server.url("/private/b.txt"), strings.NewReader("b"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("If-None-Match", "*")
		if res := do(t, req); res.StatusCode != http.StatusCreated {
			t.Errorf("a create was answered %d, want 201", res.StatusCode)
		}
	})

	t.Run("token outside its folder", func(t *testing.T) {
		server, plain := tokenServer(t, func(token *config.Token) {
			token.Paths = []string{"^/private/sync/.*"}
		})
		req, err := http.NewRequest(http.MethodPut, server.url("/private/other.txt"), strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("If-None-Match", "*")
		if res := do(t, req); res.StatusCode != http.StatusForbidden {
			t.Errorf("status %d, want 403", res.StatusCode)
		}
		if _, err := os.Stat(server.base + "/private/other.txt"); !os.IsNotExist(err) {
			t.Errorf("the file was created: %v", err)
		}
	})

	t.Run("account without overwrite", func(t *testing.T) {
		server := newServer(t, func(cfg *httpConfig) {
			user := fullUser("john", "doe")
			user.AllowUserFileOverwrite = new(false)
			cfg.Users = []config.User{user}
		})
		server.write(t, "private/a.txt", "one")
		etag := etagOfPath(t, server, "/private/a.txt")
		if res := putIf(t, server, "/private/a.txt", "two", map[string]string{"If-Match": etag}); res.StatusCode != http.StatusForbidden {
			t.Errorf("status %d, want 403", res.StatusCode)
		}
		if got := server.read(t, "private/a.txt"); got != "one" {
			t.Errorf("the file was changed to %q", got)
		}
	})
}

// A conditional PUT is held to maxUploadSize, and one that passes it leaves
// both the file and the staging folder as they were.
func TestConditionalPutIsHeldToTheSizeLimit(t *testing.T) {
	server, staging := conditionalServer(t, func(cfg *httpConfig) { cfg.MaxUploadSize = 5 })
	server.write(t, "private/a.txt", "one")
	etag := etagOfPath(t, server, "/private/a.txt")

	// chunked, so that the limit is found while the body is read
	req, err := conditionalRequest(server, "/private/a.txt", "", map[string]string{"If-Match": etag})
	if err != nil {
		t.Fatal(err)
	}
	req.Body = io.NopCloser(strings.NewReader("far too long"))
	req.ContentLength = -1
	if res := do(t, req); res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", res.StatusCode)
	}
	if got := server.read(t, "private/a.txt"); got != "one" {
		t.Errorf("the file was changed to %q", got)
	}
	assertStagingEmpty(t, staging)
}

// A conditional PUT takes the file from a multipart body as a plain one does.
func TestConditionalPutMultipart(t *testing.T) {
	server, _ := conditionalServer(t, nil)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("from a form"))
	_ = form.Close()

	req, err := http.NewRequest(http.MethodPut, server.url("/private/a.txt"), &body)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("john", "doe")
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("If-None-Match", "*")
	if res := do(t, req); res.StatusCode != http.StatusCreated {
		t.Fatalf("status %d, want 201", res.StatusCode)
	}
	if got := server.read(t, "private/a.txt"); got != "from a form" {
		t.Errorf("the file holds %q", got)
	}
}
