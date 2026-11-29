//go:build windows

package tailscaleapi

import (
	"errors"

	"golang.org/x/sys/windows"
)

func checkWindowsPrivateFile(path string) error {
	// A Windows ACL is the equivalent of mode 0600, with SYSTEM and local
	// administrators allowed for recovery and normal filesystem ownership.
	security, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return errors.New("cannot read credentials file ACL")
	}
	dacl, _, err := security.DACL()
	owner, _, ownerErr := security.Owner()
	user, userErr := windows.GetCurrentProcessToken().GetTokenUser()
	system, systemErr := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	admins, adminsErr := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil || ownerErr != nil || userErr != nil || systemErr != nil || adminsErr != nil || dacl == nil || owner == nil ||
		(!owner.Equals(user.User.Sid) && !owner.Equals(system) && !owner.Equals(admins)) {
		return errors.New("credentials file does not have private Windows ownership")
	}
	// Use the file security descriptor's SDDL rather than parsing native ACE
	// pointers. Reject every other trustee on an allow entry.
	sddl := security.String()
	allowed := map[string]bool{user.User.Sid.String(): true, "SY": true, "BA": true, system.String(): true, admins.String(): true}
	if !privateSDDL(sddl, allowed) {
		return errors.New("credentials file ACL grants access outside the user, SYSTEM and Administrators")
	}
	return nil
}
