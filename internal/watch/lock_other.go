//go:build !unix

package watch

// sessionActive cannot tell on a platform without flock: the viewer shows "?"
// instead of ACTIVE or done.
func sessionActive(string) (active, known bool, err error) {
	return false, false, nil
}
