//go:build !windows

package runtime

import (
	"net/http"
	"net/url"
)

func readWindowsCodexCredential(string) ([]byte, bool) {
	return nil, false
}

func systemProxyFunc(req *http.Request) (*url.URL, error) {
	return http.ProxyFromEnvironment(req)
}
