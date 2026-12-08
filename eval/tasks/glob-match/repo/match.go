package glob

// matchWildcard reports whether name matches a pattern whose only special
// character is '*', which matches any sequence of bytes. The separator, the
// leading dot of a segment and the classes of a real pattern are ignored.
func matchWildcard(pattern, name string) bool {
	for len(pattern) > 0 && pattern[0] == '*' {
		pattern = pattern[1:]
		if len(pattern) == 0 {
			return true
		}
		for i := 0; i <= len(name); i++ {
			if matchWildcard(pattern, name[i:]) {
				return true
			}
		}
		return false
	}
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if len(name) == 0 || name[0] != pattern[0] {
		return false
	}
	return matchWildcard(pattern[1:], name[1:])
}
