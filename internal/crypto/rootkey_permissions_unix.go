//go:build !windows

package crypto

import (
	"fmt"
	"os"
)

func checkRootKeyPermissions(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("crypto: stat root key: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("crypto: root key %s has insecure permissions %o (want 0600); run: chmod 600 %s", f.Name(), info.Mode().Perm(), f.Name())
	}
	return nil
}

func protectRootKey(f *os.File) error {
	return f.Chmod(0o600)
}
