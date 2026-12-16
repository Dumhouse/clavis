package crypto

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsRootKeyRejectsUnsafeGrantAndCanBeSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "root.key")
	p := NewFileProvider(path, true)
	first, err := p.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;GR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Load(t.Context()); err == nil || !strings.Contains(err.Error(), "unsafe Windows access grant") {
		t.Fatalf("expected a Windows ACL error, got %v", err)
	}
	if err := p.Save(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	got, err := p.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got != first {
		t.Fatal("reloading the protected key returned a different key")
	}
}
