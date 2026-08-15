package storage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sharedstorage "github.com/fv-fer/emptio/internal/pkg/storage"
)

func TestNewInvalidEndpoint(t *testing.T) {
	_, err := sharedstorage.New("://bad", "ak", "sk", false)
	if err == nil {
		t.Fatal("want error for invalid endpoint")
	}
	if !strings.Contains(err.Error(), "minio client") {
		t.Fatalf("err = %v, want wrapped 'minio client' error", err)
	}
}

func TestPresignedURLSignsWithoutNetwork(t *testing.T) {
	// PresignedGetObject fetches the bucket region first (GET /bucket/?location=),
	// then signs purely locally. The mock serves the region discovery; the
	// signing itself never dials out beyond that.
	srv, _ := s3Server(t, http.StatusNotFound, http.StatusOK)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	u, err := c.PresignedURL(context.Background(), "bucket", "chat/1/x.webp", time.Hour)
	if err != nil {
		t.Fatalf("PresignedURL: %v", err)
	}
	if !strings.Contains(u, "/bucket/chat/1/x.webp") {
		t.Errorf("url = %q, want bucket/key in it", u)
	}
	if !strings.Contains(u, "X-Amz-Expires=3600") {
		t.Errorf("url = %q, want X-Amz-Expires=3600", u)
	}
	if !strings.Contains(u, "X-Amz-Signature=") {
		t.Errorf("url = %q, want X-Amz-Signature", u)
	}
}

// s3Server fakes the S3 HTTP surface minio-go touches: HEAD (bucket exists),
// GET (region discovery), PUT (bucket/object create).
func s3Server(t *testing.T, headStatus, putStatus int) (*httptest.Server, *int) {
	t.Helper()
	putCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(headStatus)
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></LocationConstraint>`)
		case http.MethodPut:
			putCount++
			w.WriteHeader(putStatus)
		default:
			http.Error(w, "nope", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &putCount
}

// hostOnly strips the scheme from an httptest URL: minio.New takes a bare
// host:port endpoint and derives the scheme from useSSL.
func hostOnly(u string) string {
	return strings.TrimPrefix(u, "http://")
}

func TestEnsureBucketAlreadyExists(t *testing.T) {
	srv, putCount := s3Server(t, http.StatusOK, http.StatusOK)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := c.EnsureBucket(context.Background(), "bucket"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	if *putCount != 0 {
		t.Fatalf("MakeBucket called %d times, want 0", *putCount)
	}
}

func TestEnsureBucketCreates(t *testing.T) {
	srv, putCount := s3Server(t, http.StatusNotFound, http.StatusOK)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := c.EnsureBucket(context.Background(), "bucket"); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	if *putCount != 1 {
		t.Fatalf("MakeBucket called %d times, want 1", *putCount)
	}
}

func TestEnsureBucketError(t *testing.T) {
	srv, _ := s3Server(t, http.StatusNotFound, http.StatusForbidden)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	err = c.EnsureBucket(context.Background(), "bucket")
	if err == nil {
		t.Fatal("want error when MakeBucket fails")
	}
	if !strings.Contains(err.Error(), "make bucket") {
		t.Fatalf("err = %v, want wrapped 'make bucket' error", err)
	}
}

func TestPutSuccess(t *testing.T) {
	srv, _ := s3Server(t, http.StatusNotFound, http.StatusOK)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if err := c.Put(context.Background(), "bucket", "k.webp", strings.NewReader("x"), 1, "image/webp"); err != nil {
		t.Fatalf("Put: %v", err)
	}
}

func TestPutError(t *testing.T) {
	srv, _ := s3Server(t, http.StatusNotFound, http.StatusForbidden)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	err = c.Put(context.Background(), "bucket", "k.webp", strings.NewReader("x"), 1, "image/webp")
	if err == nil {
		t.Fatal("want error when PutObject fails")
	}
	if !strings.Contains(err.Error(), "put bucket/k.webp") {
		t.Fatalf("err = %v, want wrapped 'put bucket/k.webp' error", err)
	}
}

// getServer serves object downloads: GET /bucket/key returns the body,
// anything else answers region discovery / not found.
func getServer(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/bucket/k.webp" {
			if status == http.StatusOK {
				w.Header().Set("Last-Modified", "Mon, 2 Jan 2006 15:04:05 GMT")
			}
			w.WriteHeader(status)
			if status == http.StatusOK {
				_, _ = io.WriteString(w, body)
			}
			return
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></LocationConstraint>`)
			return
		}
		http.Error(w, "nope", http.StatusMethodNotAllowed)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGetSuccess(t *testing.T) {
	srv := getServer(t, "webp-bytes", http.StatusOK)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	data, err := c.Get(context.Background(), "bucket", "k.webp")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(data) != "webp-bytes" {
		t.Fatalf("data = %q, want %q", data, "webp-bytes")
	}
}

func TestGetMissingObject(t *testing.T) {
	srv := getServer(t, "", http.StatusNotFound)
	c, err := sharedstorage.New(hostOnly(srv.URL), "ak", "sk", false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = c.Get(context.Background(), "bucket", "k.webp")
	if err == nil {
		t.Fatal("want error for missing object")
	}
	// minio-go defers the object request to the first read, so the wrapped
	// error surfaces on the read path.
	if !strings.Contains(err.Error(), "bucket/k.webp") {
		t.Fatalf("err = %v, want wrapped 'bucket/k.webp' error", err)
	}
}
