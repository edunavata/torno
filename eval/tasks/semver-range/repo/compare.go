package semver

// Compare compares a and b by precedence and returns -1, 0 or 1.
func Compare(a, b Version) int {
	// TODO(T211): the pre-release identifiers are not compared yet.
	switch {
	case a.Major != b.Major:
		return compareUint(a.Major, b.Major)
	case a.Minor != b.Minor:
		return compareUint(a.Minor, b.Minor)
	case a.Patch != b.Patch:
		return compareUint(a.Patch, b.Patch)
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
