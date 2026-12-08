#!/usr/bin/env bash
# Hidden checks for the exercism-two-bucket scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > two_bucket_hidden_test.go <<'EOF'
package twobucket

import "testing"

func TestHiddenSolve(t *testing.T) {
	for _, tc := range testCases {
		t.Run(tc.description, func(t *testing.T) {
			goalBucket, numSteps, otherBucketLevel, err := Solve(tc.bucketOne, tc.bucketTwo, tc.goal, tc.startBucket)
			checkResult(t, tc, goalBucket, numSteps, otherBucketLevel, err)
		})
	}
}

func TestHiddenErrors(t *testing.T) {
	for _, tc := range errorTestCases {
		t.Run(tc.description, func(t *testing.T) {
			goalBucket, numSteps, otherBucketLevel, err := Solve(tc.bucketOne, tc.bucketTwo, tc.goal, tc.startBucket)
			checkResult(t, tc, goalBucket, numSteps, otherBucketLevel, err)
		})
	}
}

func checkResult(t *testing.T, tc bucketTestCase, goalBucket string, numSteps, otherBucketLevel int, err error) {
	switch {
	case tc.expectedError != "":
		if err == nil {
			t.Fatalf("Solve(%d,%d,%d,%q) expected error, got: %q,%d,%d", tc.bucketOne, tc.bucketTwo, tc.goal, tc.startBucket, goalBucket, numSteps, otherBucketLevel)
		}
	case err != nil:
		t.Fatalf("Solve(%d,%d,%d,%q) returned error: %q, want: %q,%d,%d", tc.bucketOne, tc.bucketTwo, tc.goal, tc.startBucket, err, tc.goalBucket, tc.moves, tc.otherBucket)
	case goalBucket != tc.goalBucket || numSteps != tc.moves || otherBucketLevel != tc.otherBucket:
		t.Fatalf("Solve(%d,%d,%d,%q) = %q,%d,%d, want: %q,%d,%d", tc.bucketOne, tc.bucketTwo, tc.goal, tc.startBucket, goalBucket, numSteps, otherBucketLevel, tc.goalBucket, tc.moves, tc.otherBucket)
	}
}

var errorTestCases = []bucketTestCase{
	{
		description:   "Invalid first bucket size",
		bucketOne:     0,
		bucketTwo:     5,
		goal:          5,
		startBucket:   "one",
		goalBucket:    "one",
		moves:         1,
		otherBucket:   0,
		expectedError: "invalid first bucket size",
	},
	{
		description:   "Invalid second bucket size",
		bucketOne:     3,
		bucketTwo:     0,
		goal:          3,
		startBucket:   "one",
		goalBucket:    "one",
		moves:         1,
		otherBucket:   0,
		expectedError: "invalid second bucket size",
	},
	{
		description:   "Invalid goal amount",
		bucketOne:     1,
		bucketTwo:     1,
		goal:          0,
		startBucket:   "one",
		goalBucket:    "one",
		moves:         0,
		otherBucket:   1,
		expectedError: "invalid goal amount",
	},
	{
		description:   "Invalid start bucket name",
		bucketOne:     3,
		bucketTwo:     5,
		goal:          1,
		startBucket:   "three",
		goalBucket:    "one",
		moves:         4,
		otherBucket:   5,
		expectedError: "invalid start bucket name",
	},
}
EOF

cat > cases_hidden_test.go <<'EOF'
package twobucket

// This is an auto-generated file. Do not change it manually. Run the generator to update the file.
// See https://github.com/exercism/go#synchronizing-tests-and-instructions
// Source: exercism/problem-specifications
// Commit: 25c2ae5 build(deps): bump fast-uri from 3.1.0 to 3.1.2 (#2653)

type bucketTestCase struct {
	description   string
	bucketOne     int
	bucketTwo     int
	goal          int
	startBucket   string
	goalBucket    string
	moves         int
	otherBucket   int
	expectedError string
}

var testCases = []bucketTestCase{
	{
		description:   "Measure using bucket one of size 3 and bucket two of size 5 - start with bucket one",
		bucketOne:     3,
		bucketTwo:     5,
		goal:          1,
		startBucket:   "one",
		goalBucket:    "one",
		moves:         4,
		otherBucket:   5,
		expectedError: "",
	},
	{
		description:   "Measure using bucket one of size 3 and bucket two of size 5 - start with bucket two",
		bucketOne:     3,
		bucketTwo:     5,
		goal:          1,
		startBucket:   "two",
		goalBucket:    "two",
		moves:         8,
		otherBucket:   3,
		expectedError: "",
	},
	{
		description:   "Measure using bucket one of size 7 and bucket two of size 11 - start with bucket one",
		bucketOne:     7,
		bucketTwo:     11,
		goal:          2,
		startBucket:   "one",
		goalBucket:    "one",
		moves:         14,
		otherBucket:   11,
		expectedError: "",
	},
	{
		description:   "Measure using bucket one of size 7 and bucket two of size 11 - start with bucket two",
		bucketOne:     7,
		bucketTwo:     11,
		goal:          2,
		startBucket:   "two",
		goalBucket:    "two",
		moves:         18,
		otherBucket:   7,
		expectedError: "",
	},
	{
		description:   "Measure one step using bucket one of size 1 and bucket two of size 3 - start with bucket two",
		bucketOne:     1,
		bucketTwo:     3,
		goal:          3,
		startBucket:   "two",
		goalBucket:    "two",
		moves:         1,
		otherBucket:   0,
		expectedError: "",
	},
	{
		description:   "Measure using bucket one of size 2 and bucket two of size 3 - start with bucket one and end with bucket two",
		bucketOne:     2,
		bucketTwo:     3,
		goal:          3,
		startBucket:   "one",
		goalBucket:    "two",
		moves:         2,
		otherBucket:   2,
		expectedError: "",
	},
	{
		description:   "Measure using bucket one much bigger than bucket two",
		bucketOne:     5,
		bucketTwo:     1,
		goal:          2,
		startBucket:   "one",
		goalBucket:    "one",
		moves:         6,
		otherBucket:   1,
		expectedError: "",
	},
	{
		description:   "Measure using bucket one much smaller than bucket two",
		bucketOne:     3,
		bucketTwo:     15,
		goal:          9,
		startBucket:   "one",
		goalBucket:    "two",
		moves:         6,
		otherBucket:   0,
		expectedError: "",
	},
	{
		description:   "Not possible to reach the goal",
		bucketOne:     6,
		bucketTwo:     15,
		goal:          5,
		startBucket:   "one",
		goalBucket:    "",
		moves:         0,
		otherBucket:   0,
		expectedError: "impossible",
	},
	{
		description:   "With the same buckets but a different goal, then it is possible",
		bucketOne:     6,
		bucketTwo:     15,
		goal:          9,
		startBucket:   "one",
		goalBucket:    "two",
		moves:         10,
		otherBucket:   0,
		expectedError: "",
	},
	{
		description:   "Goal larger than both buckets is impossible",
		bucketOne:     5,
		bucketTwo:     7,
		goal:          8,
		startBucket:   "one",
		goalBucket:    "",
		moves:         0,
		otherBucket:   0,
		expectedError: "impossible",
	},
}
EOF

go test ./...
