package tailscaleapi

import "strings"

func privateSDDL(sddl string, allowed map[string]bool) bool {
	_, dacl, ok := strings.Cut(sddl, "D:")
	if !ok || strings.Contains(dacl, "NO_ACCESS_CONTROL") {
		return false
	}
	for {
		_, acl, found := strings.Cut(dacl, "(")
		if !found {
			return true
		}
		ace, remaining, closed := strings.Cut(acl, ")")
		fields := strings.Split(ace, ";")
		if !closed || len(fields) != 6 || (fields[0] != "D" && (fields[0] != "A" || !allowed[fields[5]])) {
			return false
		}
		dacl = remaining
	}
}
