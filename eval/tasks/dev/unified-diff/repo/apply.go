package diff

import "errors"

// Apply applies the unified diff patch to original and returns the result.
// It returns an error when the patch is not a unified diff, and ErrMismatch
// wrapped in an error that names the hunk when a hunk does not apply to
// original. The result is empty whenever it returns an error.
//
// TODO(T219): not written yet, it always fails.
func Apply(original, patch string) (string, error) {
	return "", errors.New("diff: Apply is not implemented")
}
