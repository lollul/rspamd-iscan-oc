package rspamc

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fho/rspamd-iscan/internal/testutils/assert"
)

func TestSendRequest_ErrorReturn(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Point to an invalid address that rejects connections
	clt := New(logger, "http://127.0.0.1:59124", "secret")
	err := clt.sendRequest(context.Background(), clt.checkURL, bytes.NewReader([]byte("test")), nil)
	assert.Error(t, err)
}

func TestSendRequest_Success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "secret", r.Header.Get("password"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"action":"no action","score":0.5,"is_skipped":false,"symbols":{}}`))
	}))
	defer ts.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clt := New(logger, ts.URL, "secret")

	result, err := clt.Check(context.Background(), bytes.NewReader([]byte("email body")))
	assert.NoError(t, err)
	assert.Equal(t, float32(0.5), result.Score)
}

func TestSendRequest_ContextCancellation(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
	}))
	defer ts.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clt := New(logger, ts.URL, "secret")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err := clt.Check(ctx, bytes.NewReader([]byte("email body")))
	assert.Error(t, err)
}
