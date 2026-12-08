// Package quota knows how many API requests a plan may make per month.
package quota

// Tier is a plan of the service.
type Tier string

// The plans.
const (
	Free Tier = "free"
	Pro  Tier = "pro"
)

// monthlyRequests is the request quota of every plan per month.
var monthlyRequests = map[Tier]int{
	Free: 1_000,
	Pro:  100_000,
}

// Limit returns the monthly request quota of the tier, and false for a tier
// the service does not know.
func Limit(t Tier) (int, bool) {
	n, ok := monthlyRequests[t]
	return n, ok
}
