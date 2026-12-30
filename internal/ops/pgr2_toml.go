package ops

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	joinIPRe  = regexp.MustCompile(`(?m)^([ \t]*join_ip[ \t]*=[ \t]*)(['"][^'"]*['"])[ \t]*\r?$`)
	showFPSRe = regexp.MustCompile(`(?m)^[ \t]*show_fps[ \t]*=[ \t]*(?:true|false)[ \t]*\r?$`)
)

func detectEOL(content string) string {
	if strings.Contains(content, "\n") && !strings.Contains(content, "\r\n") {
		return "\n"
	}
	return "\r\n"
}

func dedupOrReplaceGlobalKey(normContent string, keyRe *regexp.Regexp, line string) (string, bool) {
	lines := strings.Split(normContent, "\n")
	replaced := false
	changed := false
	out := make([]string, 0, len(lines))
	inGlobal := true
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inGlobal = false
		}
		if inGlobal && keyRe.MatchString(l) {
			changed = true
			if !replaced {
				out = append(out, line)
				replaced = true
			}
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n"), changed
}

func upsertGlobalTOMLKey(path string, keyRe *regexp.Regexp, line string) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	orig := string(raw)
	eol := detectEOL(orig)
	content := strings.ReplaceAll(orig, "\r\n", "\n")

	if updated, matched := dedupOrReplaceGlobalKey(content, keyRe, line); matched {
		content = updated
	} else if strings.TrimSpace(content) == "" {
		content = line + "\n"
	} else {
		// Insert before the first [section] header if any so top-level keys stay top-level.
		if idx := strings.Index(content, "\n["); idx >= 0 {
			prefix := strings.TrimRight(content[:idx], "\n")
			suffix := content[idx+1:]
			content = prefix + "\n" + line + "\n\n" + suffix
		} else {
			if !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			content += line + "\n"
		}
	}
	if eol == "\r\n" {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// ReadPGR2JoinIP returns the current join_ip value from game/pgr2.toml.
func ReadPGR2JoinIP(baseDir string) string {
	raw, err := os.ReadFile(filepath.Join(baseDir, "game", "pgr2.toml"))
	if err != nil {
		return ""
	}
	norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
	m := joinIPRe.FindStringSubmatch(norm)
	if len(m) < 3 {
		return ""
	}
	return strings.Trim(m[2], `'"`)
}

// SetPGR2JoinIP updates or inserts join_ip = '<ip>' inside game/pgr2.toml without losing other keys.
func SetPGR2JoinIP(baseDir, ip string) error {
	tomlPath := filepath.Join(baseDir, "game", "pgr2.toml")
	ip = strings.TrimSpace(ip)
	return upsertGlobalTOMLKey(tomlPath, joinIPRe, fmt.Sprintf("join_ip = '%s'", ip))
}

// SetPGR2ShowFPS ensures show_fps = true|false in game/pgr2.toml.
func SetPGR2ShowFPS(baseDir string, enabled bool) error {
	tomlPath := filepath.Join(baseDir, "game", "pgr2.toml")
	return upsertGlobalTOMLKey(tomlPath, showFPSRe, fmt.Sprintf("show_fps = %t", enabled))
}

// EnsureSkylandersShowFPS ensures ["UI"] -> show_fps = true|false inside giantsrecomp.toml.
func EnsureSkylandersShowFPS(baseDir string, enabled bool) error {
	tomlPath := filepath.Join(baseDir, "giantsrecomp.toml")
	raw, err := os.ReadFile(tomlPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	orig := string(raw)
	eol := detectEOL(orig)
	content := strings.ReplaceAll(orig, "\r\n", "\n")
	line := fmt.Sprintf("show_fps = %t", enabled)

	sectionRe := regexp.MustCompile(`(?im)^\[(?:"UI"|UI)\][ \t]*$`)
	loc := sectionRe.FindStringIndex(content)
	if loc == nil {
		if strings.TrimSpace(content) != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		if strings.TrimSpace(content) != "" {
			content += "\n"
		}
		content += `["UI"]` + "\n" + line + "\n"
	} else {
		sectionStart := loc[1]
		rest := content[sectionStart:]
		nextSec := regexp.MustCompile(`(?m)^\[`).FindStringIndex(rest)
		secEnd := len(content)
		if nextSec != nil {
			secEnd = sectionStart + nextSec[0]
		}
		body := content[sectionStart:secEnd]
		if showFPSRe.MatchString(body) {
			lines := strings.Split(body, "\n")
			replaced := false
			kept := make([]string, 0, len(lines))
			for _, l := range lines {
				if showFPSRe.MatchString(l) {
					if !replaced {
						kept = append(kept, line)
						replaced = true
					}
					continue
				}
				kept = append(kept, l)
			}
			body = strings.Join(kept, "\n")
		} else {
			if !strings.HasPrefix(body, "\n") {
				body = "\n" + body
			}
			tailSep := "\n"
			if secEnd < len(content) {
				tailSep = "\n\n"
			}
			body = "\n" + line + strings.TrimRight(body, "\n") + tailSep
			if strings.TrimSpace(body) == line {
				body = "\n" + line + tailSep
			}
		}
		content = content[:sectionStart] + body + content[secEnd:]
	}
	if eol == "\r\n" {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	if err := os.MkdirAll(filepath.Dir(tomlPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(tomlPath, []byte(content), 0o644)
}

// LocalIPv4Hints returns non-loopback local/VPN IPv4 addresses (e.g., Tailscale 100.x, LAN 192.168.x).
func LocalIPv4Hints() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, iface := range ifaces {
		if (iface.Flags&net.FlagUp) == 0 || (iface.Flags&net.FlagLoopback) != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, fmt.Sprintf("%s (%s)", ip4.String(), iface.Name))
		}
	}
	return out
}
