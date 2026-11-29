//go:build windows

package launchpad

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ensureManifestDirectory(dir string, system bool) error {
	if !system {
		return os.MkdirAll(dir, 0o700)
	}
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	for _, path := range []string{filepath.Dir(dir), dir} {
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		if err = windows.CreateDirectory(p, &attrs); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return err
		}
		flags, err := windows.GetFileAttributes(p)
		if err != nil || flags&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || flags&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return errors.New("session state directory is missing or is a reparse point")
		}
		desc, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		owner, _, ownerErr := desc.Owner()
		if ownerErr != nil || owner == nil || (owner.String() != "S-1-5-32-544" && owner.String() != "S-1-5-18") {
			return errors.New("session state directory must be owned by SYSTEM or Administrators")
		}
		text := desc.String()
		_, entries, ok := strings.Cut(text, "D:")
		if !ok || strings.Contains(entries, "NO_ACCESS_CONTROL") {
			return errors.New("session state directory has no private DACL")
		}
		for {
			_, next, found := strings.Cut(entries, "(")
			if !found {
				break
			}
			ace, rest, found := strings.Cut(next, ")")
			fields := strings.Split(ace, ";")
			if !found || len(fields) != 6 || fields[0] != "A" ||
				(fields[5] != "SY" && fields[5] != "BA" && fields[5] != "S-1-5-18" && fields[5] != "S-1-5-32-544") {
				return errors.New("session state directory has a non-administrative DACL entry")
			}
			entries = rest
		}
	}
	return nil
}
