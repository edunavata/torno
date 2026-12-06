// Package config holds the options shared by the clients of this module.
package config

// ClientOptions configures the clients that talk to the backend. It is passed
// by value to every constructor.
type ClientOptions struct {
	// Addr is the backend address.
	Addr string
	// Timeout is the per-request timeout in seconds.
	Timeout int
	// Retries is the number of retries after the first attempt.
	Retries int
}

// Default returns the options a client uses when none are given.
func Default() ClientOptions {
	return ClientOptions{Addr: "localhost:8080", Timeout: 5, Retries: 2}
}
