package netclient

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"

	"quickinstaller/internal/ops"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

func TestNormalizeAndResolveDownloadURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			"https://drive.google.com/file/d/1VgVSsWSePjp1AZ2Xd8X2dE65YwF3DUUI/view?usp=sharing",
			"https://drive.usercontent.google.com/download?id=1VgVSsWSePjp1AZ2Xd8X2dE65YwF3DUUI&export=download",
		},
		{
			"https://drive.usercontent.google.com/download?id=1VgVSsWSePjp1AZ2Xd8X2dE65YwF3DUUI&export=download&authuser=0",
			"https://drive.usercontent.google.com/download?export=download&id=1VgVSsWSePjp1AZ2Xd8X2dE65YwF3DUUI",
		},
	}
	for _, tc := range cases {
		if got := NormalizeExternalDownloadURL(tc.in); got != tc.want {
			t.Fatalf("NormalizeExternalDownloadURL(%q) = %q want %q", tc.in, got, tc.want)
		}
	}

	if got := ResolveDownloadURL("https://srv.fly.dev", "/api/games/pgr2/latest"); got != "https://srv.fly.dev/api/games/pgr2/latest" {
		t.Fatalf("relative ResolveDownloadURL failed: %q", got)
	}
	if got := ResolveDownloadURL("https://srv.fly.dev", "https://drive.usercontent.google.com/download?id=abc"); !strings.HasPrefix(got, "https://drive.usercontent.google.com/") {
		t.Fatalf("absolute ResolveDownloadURL must not prepend serverURL: %q", got)
	}
}

func TestDownloadFileVerifiedHandlesDriveConfirmationInterstitial(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, _ := zw.Create("readme.txt")
	_, _ = w.Write([]byte("ok"))
	_ = zw.Close()
	payload := zipBuf.Bytes()
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	var calls int
	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar: jar,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Query().Get("confirm") == "t" && r.URL.Query().Get("uuid") == "tok-123" {
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(payload)),
					Header: http.Header{
						"Content-Type":        []string{"application/octet-stream"},
						"Content-Disposition": []string{`attachment; filename="Project_Gotham_Racing_2_Limpio.zip"`},
					},
					Body:    io.NopCloser(bytes.NewReader(payload)),
					Request: r,
				}, nil
			}
			html := `<html><title>Google Drive - Virus scan warning</title><body><form id="download-form" action="https://drive.usercontent.google.com/download" method="get"><input type="hidden" name="id" value="1VgVS"><input type="hidden" name="export" value="download"><input type="hidden" name="authuser" value="0"><input type="hidden" name="confirm" value="t"><input type="hidden" name="uuid" value="tok-123"></form></body></html>`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(html)),
				Request:    r,
			}, nil
		}),
	}

	outZip := filepath.Join(t.TempDir(), "out.zip")
	err := downloadFileVerifiedWithClient(context.Background(), client, "https://drive.google.com/file/d/1VgVS/view?usp=sharing", outZip, wantSHA, 0, ops.NewProgress())
	if err != nil {
		t.Fatalf("downloadFileVerifiedWithClient failed: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 requests (interstitial HTML + confirmed binary stream), got %d", calls)
	}
}
