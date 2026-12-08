package semver

import "strings"

// Compare compares a and b by precedence and returns -1, 0 or 1.
func Compare(a, b Version) int {
	switch {
	case a.Major != b.Major:
		return compareUint(a.Major, b.Major)
	case a.Minor != b.Minor:
		return compareUint(a.Minor, b.Minor)
	case a.Patch != b.Patch:
		return compareUint(a.Patch, b.Patch)
	}
	return comparePre(a.Pre, b.Pre)
}

// comparePre compares two pre-release identifier lists. An empty list is the
// release itself, which has the highest precedence.
func comparePre(a, b []string) int {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	if len(a) == 0 {
		return 1
	}
	if len(b) == 0 {
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := compareIdentifier(a[i], b[i]); c != 0 {
			return c
		}
	}
	return compareInt(len(a), len(b))
}

// compareIdentifier compares two pre-release identifiers: numeric identifiers
// compare by value and are lower than alphanumeric ones, which compare by
// ASCII order.
func compareIdentifier(a, b string) int {
	aNumeric, bNumeric := isNumeric(a), isNumeric(b)
	switch {
	case aNumeric && bNumeric:
		return compareNumericIdentifiers(a, b)
	case aNumeric:
		return -1
	case bNumeric:
		return 1
	}
	return strings.Compare(a, b)
}

// compareNumericIdentifiers compares two numeric identifiers. They have no
// leading zero, so the longer one is the larger one.
func compareNumericIdentifiers(a, b string) int {
	if len(a) != len(b) {
		return compareInt(len(a), len(b))
	}
	return strings.Compare(a, b)
}

// isNumeric reports whether s is a non-empty sequence of digits.
func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// compareInt returns -1, 0 or 1 for a against b.
func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// compareUint returns -1, 0 or 1 for a against b.
func compareUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
