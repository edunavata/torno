// Package tiny is the module the generator tests run on.
package tiny

// Above reports whether v is above the threshold.
func Above(v, threshold int) bool {
	return v > threshold
}

// Name is the second function, kept free of mutation sites on purpose.
func Name() string {
	return "tiny"
}
