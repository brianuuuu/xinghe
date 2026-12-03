//go:build windows

package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	advapi32DLL = syscall.NewLazyDLL("advapi32.dll")
	procCredRdW = advapi32DLL.NewProc("CredReadW")
	procCredFr  = advapi32DLL.NewProc("CredFree")
)

const credTypeGeneric = 1

type windowsCredential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        syscall.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

// readWindowsCodexCredential mirrors CodexPulse's read-only Windows Credential Manager lookup
// for keyring-rs direct store entries ("cli|<sha256(path)[:16]>.Codex Auth").
func readWindowsCodexCredential(codexHome string) ([]byte, bool) {
	candidates := make([]string, 0, 3)
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			candidates = append(candidates, p)
		}
	}
	canonical := codexHome
	if resolved, err := filepath.EvalSymlinks(codexHome); err == nil && resolved != "" {
		canonical = resolved
	}
	if abs, err := filepath.Abs(canonical); err == nil {
		canonical = abs
	}
	add(canonical)
	add(codexHome)
	if !strings.HasPrefix(canonical, `\\?\`) {
		add(`\\?\` + canonical)
	}

	for _, p := range candidates {
		sum := sha256.Sum256([]byte(p))
		target := "cli|" + hex.EncodeToString(sum[:])[:16] + ".Codex Auth"
		targetPtr, err := syscall.UTF16PtrFromString(target)
		if err != nil {
			continue
		}
		var cred *windowsCredential
		r1, _, _ := procCredRdW.Call(
			uintptr(unsafe.Pointer(targetPtr)),
			uintptr(credTypeGeneric),
			0,
			uintptr(unsafe.Pointer(&cred)),
		)
		if r1 == 0 || cred == nil {
			continue
		}
		var decoded []byte
		if cred.CredentialBlob != nil && cred.CredentialBlobSize > 0 && cred.CredentialBlobSize <= 1<<20 {
			raw := unsafe.Slice(cred.CredentialBlob, cred.CredentialBlobSize)
			buf := make([]byte, len(raw))
			copy(buf, raw)
			if isJSONObject(buf) {
				decoded = buf
			} else if len(buf)%2 == 0 {
				u16 := make([]uint16, len(buf)/2)
				for i := range u16 {
					u16[i] = uint16(buf[2*i]) | uint16(buf[2*i+1])<<8
				}
				utf8Bytes := []byte(string(utf16.Decode(u16)))
				clearBytes(buf)
				if isJSONObject(utf8Bytes) {
					decoded = utf8Bytes
				} else {
					clearBytes(utf8Bytes)
				}
			} else {
				clearBytes(buf)
			}
		}
		procCredFr.Call(uintptr(unsafe.Pointer(cred)))
		if len(decoded) > 0 {
			return decoded, true
		}
	}
	return nil, false
}

func isJSONObject(b []byte) bool {
	var m map[string]json.RawMessage
	return json.Unmarshal(b, &m) == nil && m != nil
}

// systemProxyFunc checks HTTP_PROXY/HTTPS_PROXY first, then falls back to Windows
// Internet Settings (same system proxy semantics as CodexPulse's WinHTTP).
func systemProxyFunc(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil, nil
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return nil, nil
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(server) == "" {
		return nil, nil
	}
	override, _, _ := key.GetStringValue("ProxyOverride")
	if req != nil && req.URL != nil && proxyBypassed(req.URL.Hostname(), override) {
		return nil, nil
	}
	return parseWindowsProxyServer(server, req.URL.Scheme), nil
}

func parseWindowsProxyServer(server, scheme string) *url.URL {
	server = strings.TrimSpace(server)
	if server == "" {
		return nil
	}
	selected := server
	if strings.Contains(server, "=") {
		selected = ""
		var fallback string
		for _, part := range strings.Split(server, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			k = strings.ToLower(strings.TrimSpace(k))
			v = strings.TrimSpace(v)
			if k == strings.ToLower(scheme) {
				selected = v
				break
			}
			if k == "http" && fallback == "" {
				fallback = v
			}
		}
		if selected == "" {
			selected = fallback
		}
	}
	if selected == "" {
		return nil
	}
	if !strings.Contains(selected, "://") {
		selected = "http://" + selected
	}
	u, err := url.Parse(selected)
	if err != nil {
		return nil
	}
	return u
}

func proxyBypassed(host, override string) bool {
	if host == "" || strings.TrimSpace(override) == "" {
		return false
	}
	lowerHost := strings.ToLower(host)
	for _, entry := range strings.Split(override, ";") {
		rule := strings.ToLower(strings.TrimSpace(entry))
		if rule == "" {
			continue
		}
		if rule == "<local>" {
			if !strings.Contains(lowerHost, ".") || lowerHost == "127.0.0.1" || lowerHost == "localhost" {
				return true
			}
			continue
		}
		if rule == lowerHost {
			return true
		}
		if strings.HasPrefix(rule, "*.") && strings.HasSuffix(lowerHost, rule[1:]) {
			return true
		}
	}
	return false
}
