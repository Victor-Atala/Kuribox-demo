package netclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type SaveMeta struct {
	GameID    string `json:"gameId"`
	FileName  string `json:"fileName"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"sizeBytes"`
	FileCount int    `json:"fileCount"`
	UpdatedAt string `json:"updatedAt"`
	UpdatedBy string `json:"updatedBy,omitempty"`
}

type PublicUser struct {
	ID            string              `json:"id"`
	Username      string              `json:"username"`
	DisplayName   string              `json:"displayName"`
	Email         string              `json:"email,omitempty"`
	AvatarURL     string              `json:"avatarUrl,omitempty"`
	AvatarVersion int64               `json:"avatarVersion,omitempty"`
	Online        bool                `json:"online"`
	Status        string              `json:"status"`
	GameID        string              `json:"gameId,omitempty"`
	JoinIP        string              `json:"joinIp,omitempty"`
	RoomCode      string              `json:"roomCode,omitempty"`
	Note          string              `json:"note,omitempty"`
	Saves         map[string]SaveMeta `json:"saves,omitempty"`
}

type Invite struct {
	ID        string `json:"id"`
	FromID    string `json:"fromId"`
	FromName  string `json:"fromName"`
	FromUser  string `json:"fromUser"`
	FromAv    string `json:"fromAvatarUrl,omitempty"`
	ToID      string `json:"toId"`
	GameID    string `json:"gameId"`
	JoinIP    string `json:"joinIp,omitempty"`
	RoomCode  string `json:"roomCode,omitempty"`
	Note      string `json:"note,omitempty"`
	CreatedAt string `json:"createdAt"`
}

type SocialSnapshot struct {
	Me               PublicUser   `json:"me"`
	Friends          []PublicUser `json:"friends"`
	IncomingRequests []PublicUser `json:"incomingRequests"`
	OutgoingRequests []PublicUser `json:"outgoingRequests"`
	Invites          []Invite     `json:"invites"`
}

func doAuthJSON(method, fullURL, token string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, fullURL, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func AuthRegister(serverURL, username, email, password, displayName string) (PublicUser, string, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return PublicUser{}, "", errors.New("falta la URL del servidor")
	}
	var out struct {
		User  PublicUser `json:"user"`
		Token string     `json:"token"`
	}
	err := doAuthJSON(http.MethodPost, base+"/api/auth/register", "", map[string]string{
		"username":    username,
		"email":       email,
		"password":    password,
		"displayName": displayName,
	}, &out)
	return out.User, out.Token, err
}

func AuthLogin(serverURL, identifier, password string) (PublicUser, string, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return PublicUser{}, "", errors.New("falta la URL del servidor")
	}
	var out struct {
		User  PublicUser `json:"user"`
		Token string     `json:"token"`
	}
	err := doAuthJSON(http.MethodPost, base+"/api/auth/login", "", map[string]string{
		"identifier": identifier,
		"password":   password,
	}, &out)
	return out.User, out.Token, err
}

func AuthLogout(serverURL, token string) {
	base := NormalizeServerURL(serverURL)
	if base == "" || strings.TrimSpace(token) == "" {
		return
	}
	_ = doAuthJSON(http.MethodPost, base+"/api/auth/logout", token, nil, nil)
}

func GetMe(serverURL, token string) (PublicUser, error) {
	base := NormalizeServerURL(serverURL)
	var out struct {
		User PublicUser `json:"user"`
	}
	err := doAuthJSON(http.MethodGet, base+"/api/me", token, nil, &out)
	return out.User, err
}

func UpdateDisplayName(serverURL, token, displayName string) (PublicUser, error) {
	base := NormalizeServerURL(serverURL)
	var out struct {
		User PublicUser `json:"user"`
	}
	err := doAuthJSON(http.MethodPut, base+"/api/me/profile", token, map[string]string{
		"displayName": displayName,
	}, &out)
	return out.User, err
}

func UploadAvatar(serverURL, token string, imgBytes []byte) (PublicUser, error) {
	base := NormalizeServerURL(serverURL)
	req, err := http.NewRequest(http.MethodPut, base+"/api/me/avatar", bytes.NewReader(imgBytes))
	if err != nil {
		return PublicUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("Content-Type", http.DetectContentType(imgBytes))
	resp, err := httpClient.Do(req)
	if err != nil {
		return PublicUser{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return PublicUser{}, decodeAPIError(resp)
	}
	var out struct {
		User PublicUser `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return PublicUser{}, err
	}
	return out.User, nil
}

func GetSaveMeta(serverURL, token, gameID string) (bool, *SaveMeta, error) {
	base := NormalizeServerURL(serverURL)
	var out struct {
		Exists bool      `json:"exists"`
		Save   *SaveMeta `json:"save"`
	}
	err := doAuthJSON(http.MethodGet, base+"/api/saves/"+url.PathEscape(gameID)+"/meta", token, nil, &out)
	return out.Exists, out.Save, err
}

func DownloadSave(serverURL, token, gameID string) ([]byte, error) {
	base := NormalizeServerURL(serverURL)
	req, err := http.NewRequest(http.MethodGet, base+"/api/saves/"+url.PathEscape(gameID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, decodeAPIError(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024+1024))
}

func UploadSave(serverURL, token, gameID string, zipBytes []byte) (SaveMeta, error) {
	base := NormalizeServerURL(serverURL)
	req, err := http.NewRequest(http.MethodPut, base+"/api/saves/"+url.PathEscape(gameID), bytes.NewReader(zipBytes))
	if err != nil {
		return SaveMeta{}, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("Content-Type", "application/zip")
	resp, err := httpClient.Do(req)
	if err != nil {
		return SaveMeta{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return SaveMeta{}, decodeAPIError(resp)
	}
	var out struct {
		Save SaveMeta `json:"save"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return SaveMeta{}, err
	}
	return out.Save, nil
}

func GetSocial(serverURL, token string) (SocialSnapshot, error) {
	base := NormalizeServerURL(serverURL)
	var out SocialSnapshot
	err := doAuthJSON(http.MethodGet, base+"/api/social", token, nil, &out)
	return out, err
}

func SetPresence(serverURL, token, status, gameID, joinIP, note string) error {
	base := NormalizeServerURL(serverURL)
	return doAuthJSON(http.MethodPost, base+"/api/social/presence", token, map[string]string{
		"status": status,
		"gameId": gameID,
		"joinIp": joinIP,
		"note":   note,
	}, nil)
}

func SendFriendRequest(serverURL, token, target string) (string, error) {
	base := NormalizeServerURL(serverURL)
	var out struct {
		State string `json:"state"`
	}
	err := doAuthJSON(http.MethodPost, base+"/api/social/friends/request", token, map[string]string{
		"target": target,
	}, &out)
	return out.State, err
}

func RespondFriendRequest(serverURL, token, fromID string, accept bool) error {
	base := NormalizeServerURL(serverURL)
	return doAuthJSON(http.MethodPost, base+"/api/social/friends/respond", token, map[string]any{
		"fromId": fromID,
		"accept": accept,
	}, nil)
}

func RemoveFriend(serverURL, token, friendID string) error {
	base := NormalizeServerURL(serverURL)
	return doAuthJSON(http.MethodDelete, base+"/api/social/friends/"+url.PathEscape(friendID), token, nil, nil)
}

func SendInvite(serverURL, token, toID, gameID, joinIP, note string) (Invite, error) {
	base := NormalizeServerURL(serverURL)
	var out struct {
		Invite Invite `json:"invite"`
	}
	err := doAuthJSON(http.MethodPost, base+"/api/social/invites", token, map[string]string{
		"toId":   toID,
		"gameId": gameID,
		"joinIp": joinIP,
		"note":   note,
	}, &out)
	return out.Invite, err
}

func AckInvite(serverURL, token, inviteID string) error {
	base := NormalizeServerURL(serverURL)
	return doAuthJSON(http.MethodPost, base+"/api/social/invites/"+url.PathEscape(inviteID)+"/ack", token, nil, nil)
}

func AcceptInvite(serverURL, token, inviteID string) (Invite, error) {
	base := NormalizeServerURL(serverURL)
	var out struct {
		Invite Invite `json:"invite"`
	}
	err := doAuthJSON(http.MethodPost, base+"/api/social/invites/"+url.PathEscape(inviteID)+"/accept", token, nil, &out)
	return out.Invite, err
}

func JoinGears3Friend(serverURL, token, friendID, roomCode string) (string, error) {
	base := NormalizeServerURL(serverURL)
	var out struct {
		RoomCode string `json:"roomCode"`
	}
	err := doAuthJSON(http.MethodPost, base+"/api/social/join-gears3", token, map[string]string{
		"friendId": friendID,
		"roomCode": roomCode,
	}, &out)
	return out.RoomCode, err
}
