package netclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
)

var (
	driveFileIDRe   = regexp.MustCompile(`(?i)drive\.google\.com/(?:file/d/|open\?id=|uc\?(?:[^#]*&)?id=)([a-zA-Z0-9_-]{10,})`)
	driveFormAttrRe = regexp.MustCompile(`(?is)<form[^>]*\bid=["']?download-form["']?[^>]*\baction=["']([^"']+)["'][^>]*>(.*?)</form>`)
	hiddenInputRe   = regexp.MustCompile(`(?is)<input\b([^>]+)>`)
	attrNameRe      = regexp.MustCompile(`(?i)\bname=["']([^"']+)["']`)
	attrValueRe     = regexp.MustCompile(`(?i)\bvalue=["']([^"']*)["']`)
	titleTagRe      = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
)

// DownloadProbe captures remote archive metadata without fetching the full multi-GB payload.
type DownloadProbe struct {
	ResolvedURL string `json:"resolvedUrl"`
	FileName    string `json:"fileName,omitempty"`
	SizeBytes   int64  `json:"sizeBytes"`
	IsZip       bool   `json:"isZip"`
}

// ResolveDownloadURL combines serverURL with a relative API path, or preserves an absolute URL directly.
func ResolveDownloadURL(serverURL, pathOrURL string) string {
	trimmed := strings.TrimSpace(pathOrURL)
	low := strings.ToLower(trimmed)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return trimmed
	}
	base := NormalizeServerURL(serverURL)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	return base + trimmed
}

// NormalizeExternalDownloadURL turns common Google Drive sharing links into direct usercontent download URLs.
func NormalizeExternalDownloadURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := driveFileIDRe.FindStringSubmatch(s); len(m) == 2 {
		return "https://drive.usercontent.google.com/download?id=" + url.QueryEscape(m[1]) + "&export=download"
	}
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasSuffix(host, "drive.usercontent.google.com") {
		q := u.Query()
		q.Del("authuser")
		if q.Get("id") != "" && q.Get("export") == "" {
			q.Set("export", "download")
		}
		u.RawQuery = q.Encode()
		return u.String()
	}
	return s
}

func isGoogleDriveHost(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return strings.HasSuffix(host, "drive.google.com") || strings.HasSuffix(host, "drive.usercontent.google.com")
}

func buildConfirmedDriveURL(fallbackURL, htmlBody string) string {
	if m := driveFormAttrRe.FindStringSubmatch(htmlBody); len(m) == 3 {
		action := html.UnescapeString(strings.TrimSpace(m[1]))
		formBody := m[2]
		params := url.Values{}
		for _, inp := range hiddenInputRe.FindAllStringSubmatch(formBody, -1) {
			attrs := inp[1]
			nm := attrNameRe.FindStringSubmatch(attrs)
			if len(nm) != 2 {
				continue
			}
			val := ""
			if vm := attrValueRe.FindStringSubmatch(attrs); len(vm) == 2 {
				val = html.UnescapeString(vm[1])
			}
			key := strings.TrimSpace(nm[1])
			if strings.EqualFold(key, "authuser") {
				continue
			}
			params.Set(key, val)
		}
		if action != "" && len(params) > 0 {
			u, err := url.Parse(action)
			if err == nil {
				q := u.Query()
				for k, vs := range params {
					if len(vs) > 0 {
						q.Set(k, vs[0])
					}
				}
				if q.Get("confirm") == "" {
					q.Set("confirm", "t")
				}
				u.RawQuery = q.Encode()
				return u.String()
			}
		}
	}

	u, err := url.Parse(fallbackURL)
	if err != nil {
		return ""
	}
	q := u.Query()
	if q.Get("confirm") == "" {
		q.Set("confirm", "t")
	}
	q.Del("authuser")
	u.RawQuery = q.Encode()
	return u.String()
}

func classifyHTMLDownloadError(htmlBody string) error {
	low := strings.ToLower(htmlBody)
	if strings.Contains(low, "quota exceeded") || strings.Contains(low, "too many users have viewed or downloaded") || strings.Contains(low, "demasiados usuarios") {
		return errors.New("Google Drive alcanzó su límite temporal de descargas para este archivo (intenta más tarde o usa otro enlace)")
	}
	if strings.Contains(low, "accounts.google.com") || strings.Contains(low, "you need access") || strings.Contains(low, "solicitar acceso") {
		return errors.New("el enlace de Google Drive es privado; cámbialo a 'Cualquier persona con el enlace (Lector)'")
	}
	title := ""
	if m := titleTagRe.FindStringSubmatch(htmlBody); len(m) == 2 {
		title = strings.TrimSpace(html.UnescapeString(m[1]))
	}
	if title != "" {
		return fmt.Errorf("el servidor devolvió HTML en lugar de un archivo .zip (%s)", title)
	}
	return errors.New("el enlace devolvió una página web en lugar de un archivo .zip directo")
}

func newDownloadClientWithJar() *http.Client {
	jar, _ := cookiejar.New(nil)
	transport := &http.Transport{}
	if baseT, ok := downloadClient.Transport.(*http.Transport); ok && baseT != nil {
		transport = baseT.Clone()
	}
	return &http.Client{
		Timeout:   0,
		Jar:       jar,
		Transport: transport,
	}
}

func openDownloadStream(rawURL, rangeHeader string) (*http.Response, string, error) {
	return openDownloadStreamWithClient(newDownloadClientWithJar(), rawURL, rangeHeader)
}

func openDownloadStreamWithClient(client *http.Client, rawURL, rangeHeader string) (*http.Response, string, error) {
	if client == nil {
		client = newDownloadClientWithJar()
	}
	target := NormalizeExternalDownloadURL(rawURL)

	doReq := func(u string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "GameHub-Downloader/1.0")
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		return client.Do(req)
	}

	resp, err := doReq(target)
	if err != nil {
		return nil, target, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, target, decodeAPIError(resp)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/html") {
		rawHTML, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		_ = resp.Body.Close()
		htmlStr := string(rawHTML)

		if isGoogleDriveHost(target) || (resp.Request != nil && isGoogleDriveHost(resp.Request.URL.String())) || driveFormAttrRe.MatchString(htmlStr) {
			confirmed := buildConfirmedDriveURL(target, htmlStr)
			if confirmed == "" || confirmed == target {
				return nil, target, classifyHTMLDownloadError(htmlStr)
			}
			resp2, err2 := doReq(confirmed)
			if err2 != nil {
				return nil, confirmed, err2
			}
			if resp2.StatusCode >= 300 {
				defer resp2.Body.Close()
				return nil, confirmed, decodeAPIError(resp2)
			}
			ct2 := strings.ToLower(resp2.Header.Get("Content-Type"))
			if strings.Contains(ct2, "text/html") {
				rawHTML2, _ := io.ReadAll(io.LimitReader(resp2.Body, 256*1024))
				_ = resp2.Body.Close()
				return nil, confirmed, classifyHTMLDownloadError(string(rawHTML2))
			}
			return resp2, confirmed, nil
		}
		return nil, target, classifyHTMLDownloadError(htmlStr)
	}
	return resp, target, nil
}

func parseContentRangeTotal(hdr string) int64 {
	// Format: bytes 0-2047/4693004787
	slash := strings.LastIndex(hdr, "/")
	if slash < 0 {
		return 0
	}
	totalStr := strings.TrimSpace(hdr[slash+1:])
	if totalStr == "" || totalStr == "*" {
		return 0
	}
	var total int64
	_, _ = fmt.Sscanf(totalStr, "%d", &total)
	return total
}

func parseDispositionFilename(hdr string) string {
	idx := strings.Index(strings.ToLower(hdr), "filename=")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(hdr[idx+len("filename="):])
	if semi := strings.Index(rest, ";"); semi >= 0 {
		rest = rest[:semi]
	}
	return strings.Trim(strings.TrimSpace(rest), `"'`)
}

// ProbeDownload resolves Google Drive warning interstitials and verifies the remote stream is a ZIP archive.
func ProbeDownload(rawURL string) (DownloadProbe, error) {
	resp, resolved, err := openDownloadStream(rawURL, "bytes=0-2047")
	if err != nil {
		return DownloadProbe{}, err
	}
	defer resp.Body.Close()

	head, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return DownloadProbe{}, err
	}
	total := parseContentRangeTotal(resp.Header.Get("Content-Range"))
	if total <= 0 && resp.ContentLength > 0 && resp.StatusCode == http.StatusOK {
		total = resp.ContentLength
	}
	isZip := len(head) >= 4 && head[0] == 'P' && head[1] == 'K' && head[2] == 3 && head[3] == 4
	return DownloadProbe{
		ResolvedURL: resolved,
		FileName:    parseDispositionFilename(resp.Header.Get("Content-Disposition")),
		SizeBytes:   total,
		IsZip:       isZip,
	}, nil
}

// PublishExternalRelease registers an external (Google Drive / direct HTTPS) base or patch URL on miniserver.
func PublishExternalRelease(serverURL, adminPass, kind, gameID, version, notes, externalURL, shaHex string, sizeBytes int64) (ReleaseInfo, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return ReleaseInfo{}, errors.New("falta URL del servidor")
	}
	payload, _ := json.Marshal(map[string]any{
		"kind":        kind,
		"game":        gameID,
		"version":     version,
		"notes":       notes,
		"externalUrl": externalURL,
		"sha256":      shaHex,
		"sizeBytes":   sizeBytes,
	})
	req, err := http.NewRequest(http.MethodPost, base+"/api/admin/set-external", bytes.NewReader(payload))
	if err != nil {
		return ReleaseInfo{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(adminPass) != "" {
		req.Header.Set("X-Admin-Password", strings.TrimSpace(adminPass))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return ReleaseInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return ReleaseInfo{}, decodeAPIError(resp)
	}
	var out struct {
		Release ReleaseInfo `json:"release"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return ReleaseInfo{}, err
	}
	return out.Release, nil
}
