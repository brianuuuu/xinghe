//go:build !windows

package runtime

import "os"

func directoryIdentity(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	device, id, _, err := handleIdentity(f)
	return device + ":" + id, err
}
