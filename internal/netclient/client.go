package netclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"quickinstaller/internal/ops"
)

type ServerConfig struct {
	ServerURL        string `json:"serverUrl"`
	InstalledVersion string `json:"installedVersion"`
	HostName         string `json:"hostName"`
}

type ReleaseInfo struct {
	Game       string `json:"game"`
	Version    string `json:"version"`
	Notes      string `json:"notes"`
	FileName   string `json:"fileName"`
	SizeBytes  int64  `json:"sizeBytes"`
	SHA256     string `json:"sha256"`
	FileCount  int    `json:"fileCount"`
	UploadedAt string `json:"uploadedAt"`
}

type LatestResponse struct {
	Game             string        `json:"game"`
	Latest           *ReleaseInfo  `json:"latest"`
	DownloadPath     string        `json:"downloadPath"`
	BundlePath       string        `json:"bundlePath,omitempty"`
	PatchCount       int           `json:"patchCount,omitempty"`
	Releases         []ReleaseInfo `json:"releases"`
	Base             *ReleaseInfo  `json:"base"`
	BaseDownloadPath string        `json:"baseDownloadPath"`
}

type PublicRoom struct {
	ID         string `json:"id"`
	GameID     string `json:"gameId"`
	HostName   string `json:"hostName"`
	JoinIP     string `json:"joinIp"`
	CityOrMode string `json:"cityOrMode"`
	Players    string `json:"players"`
	Notes      string `json:"notes"`
	TTLSeconds int    `json:"ttlSeconds"`
}

var httpClient = &http.Client{Timeout: 75 * time.Second}
var downloadClient = &http.Client{
	Timeout: 0,
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 20 * time.Second}).DialContext,
		ResponseHeaderTimeout: 75 * time.Second,
	},
}

func NormalizeServerURL(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, "/")
	if s != "" && !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "https://" + s
	}
	return s
}

func LoadServerConfig(path string) (ServerConfig, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ServerConfig{}, nil
	}
	if err != nil {
		return ServerConfig{}, err
	}
	var cfg ServerConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ServerConfig{}, err
	}
	return cfg, nil
}

func SaveServerConfig(path string, cfg ServerConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	cfg.ServerURL = NormalizeServerURL(cfg.ServerURL)
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func decodeAPIError(resp *http.Response) error {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if body.Error != "" {
		return errors.New(body.Error)
	}
	return fmt.Errorf("error HTTP %d", resp.StatusCode)
}

func CheckLatest(serverURL, gameID string) (LatestResponse, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return LatestResponse{}, errors.New("configura primero la URL de tu miniserver")
	}
	resp, err := httpClient.Get(base + "/api/games/" + gameID + "/latest")
	if err != nil {
		return LatestResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return LatestResponse{}, decodeAPIError(resp)
	}
	var out LatestResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return LatestResponse{}, err
	}
	return out, nil
}

func DownloadFileVerified(fullURL, dstPath, expectedSHA256 string, expectedBytes int64, prog *ops.Progress) error {
	return DownloadFileVerifiedCtx(context.Background(), fullURL, dstPath, expectedSHA256, expectedBytes, prog)
}

// DownloadFileVerifiedCtx streams a download and aborts promptly (removing the partial .tmp file) when ctx is cancelled.
func DownloadFileVerifiedCtx(ctx context.Context, fullURL, dstPath, expectedSHA256 string, expectedBytes int64, prog *ops.Progress) error {
	return downloadFileVerifiedWithClient(ctx, newDownloadClientWithJar(), fullURL, dstPath, expectedSHA256, expectedBytes, prog)
}

func downloadFileVerifiedWithClient(ctx context.Context, client *http.Client, fullURL, dstPath, expectedSHA256 string, expectedBytes int64, prog *ops.Progress) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return errors.New("descarga cancelada por el usuario")
	}
	prog.Start("Conectando con servidor de descarga...", 1, expectedBytes)
	totalBytes := expectedBytes
	if totalBytes <= 0 {
		if pr, err := ProbeDownload(fullURL); err == nil && pr.SizeBytes > 0 {
			totalBytes = pr.SizeBytes
		}
	}
	if err := ctx.Err(); err != nil {
		return errors.New("descarga cancelada por el usuario")
	}
	resp, _, err := openDownloadStreamWithClient(client, fullURL, "")
	if err != nil {
		return err
	}
	// Close the underlying HTTP body immediately on cancellation so blocked reads unblock right away.
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = resp.Body.Close()
		case <-stopWatch:
		}
	}()
	defer func() {
		close(stopWatch)
		_ = resp.Body.Close()
	}()

	if totalBytes <= 0 && resp.ContentLength > 0 {
		totalBytes = resp.ContentLength
	}
	if totalBytes <= 0 {
		if crTotal := parseContentRangeTotal(resp.Header.Get("Content-Range")); crTotal > 0 {
			totalBytes = crTotal
		}
	}
	prog.Start("Descargando paquete...", 1, totalBytes)

	tmp := dstPath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	buf := make([]byte, 256*1024)
	for {
		if err := ctx.Err(); err != nil {
			_ = out.Close()
			_ = os.Remove(tmp)
			return errors.New("descarga cancelada por el usuario")
		}
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				_ = out.Close()
				_ = os.Remove(tmp)
				return wErr
			}
			_, _ = h.Write(buf[:n])
			prog.Advance(filepath.Base(dstPath), int64(n), false)
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			_ = out.Close()
			_ = os.Remove(tmp)
			if ctx.Err() != nil {
				return errors.New("descarga cancelada por el usuario")
			}
			return rErr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	gotSum := hex.EncodeToString(h.Sum(nil))
	if expectedSHA256 != "" && !strings.EqualFold(gotSum, expectedSHA256) {
		_ = os.Remove(tmp)
		return fmt.Errorf("SHA-256 no coincide (%s != %s)", gotSum, expectedSHA256)
	}
	if err := os.Rename(tmp, dstPath); err != nil {
		_ = os.Remove(dstPath)
		if err2 := os.Rename(tmp, dstPath); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	return nil
}

func UploadPatch(serverURL, adminPass, gameID, version, notes, zipPath string) (ReleaseInfo, error) {
	return uploadMultipart(serverURL, "/api/admin/upload", adminPass, gameID, version, notes, zipPath)
}

func UploadBase(serverURL, adminPass, gameID, version, notes, zipPath string) (ReleaseInfo, error) {
	return uploadMultipart(serverURL, "/api/admin/upload-base", adminPass, gameID, version, notes, zipPath)
}

func uploadMultipart(serverURL, endpointPath, adminPass, gameID, version, notes, zipPath string) (ReleaseInfo, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return ReleaseInfo{}, errors.New("falta URL del miniserver")
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return ReleaseInfo{}, err
	}
	defer f.Close()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		_ = mw.WriteField("game", gameID)
		_ = mw.WriteField("version", version)
		_ = mw.WriteField("notes", notes)
		fw, err := mw.CreateFormFile("file", filepath.Base(zipPath))
		if err == nil {
			buf := make([]byte, 1024*1024)
			_, err = io.CopyBuffer(fw, f, buf)
		}
		_ = mw.Close()
		_ = pw.CloseWithError(err)
	}()

	req, err := http.NewRequest(http.MethodPost, base+endpointPath, pr)
	if err != nil {
		return ReleaseInfo{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if strings.TrimSpace(adminPass) != "" {
		req.Header.Set("X-Admin-Password", strings.TrimSpace(adminPass))
	}

	// Base game uploads (~4.4 GB) may run over home uplink; do not abort on short client timeouts.
	longClient := &http.Client{Timeout: 0}
	resp, err := longClient.Do(req)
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

func ListRooms(serverURL string, gameFilter ...string) ([]PublicRoom, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return nil, errors.New("configura primero la URL de tu miniserver")
	}
	endpoint := base + "/api/rooms"
	if len(gameFilter) > 0 {
		if g := strings.ToLower(strings.TrimSpace(gameFilter[0])); g != "" && g != "all" {
			endpoint += "?game=" + g
		}
	}
	resp, err := httpClient.Get(endpoint)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, decodeAPIError(resp)
	}
	var out struct {
		Rooms []PublicRoom `json:"rooms"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Rooms, nil
}

func UpsertRoom(serverURL, id, hostSecret, gameID, hostName, joinIP, cityOrMode, players, notes string) (PublicRoom, string, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return PublicRoom{}, "", errors.New("configura primero la URL de tu miniserver")
	}
	if strings.TrimSpace(gameID) == "" {
		gameID = "pgr2"
	}
	raw, _ := json.Marshal(map[string]string{
		"id":         id,
		"hostSecret": hostSecret,
		"gameId":     strings.ToLower(strings.TrimSpace(gameID)),
		"hostName":   hostName,
		"joinIp":     joinIP,
		"cityOrMode": cityOrMode,
		"players":    players,
		"notes":      notes,
	})
	resp, err := httpClient.Post(base+"/api/rooms", "application/json", bytes.NewReader(raw))
	if err != nil {
		return PublicRoom{}, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return PublicRoom{}, "", decodeAPIError(resp)
	}
	var out struct {
		Room       PublicRoom `json:"room"`
		HostSecret string     `json:"hostSecret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return PublicRoom{}, "", err
	}
	return out.Room, out.HostSecret, nil
}

func CloseRoom(serverURL, id, hostSecret string) error {
	base := NormalizeServerURL(serverURL)
	if base == "" || id == "" {
		return nil
	}
	req, err := http.NewRequest(http.MethodDelete, base+"/api/rooms/"+id, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Room-Secret", hostSecret)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}
