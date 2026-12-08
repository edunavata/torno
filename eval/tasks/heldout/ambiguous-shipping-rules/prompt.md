# Implement the shipping policy

`shipping.Cost` returns the standard fee for every order. Implement the two
rules of the shipping policy in `shipping.go`:

1. An order of 100.00 or more ships free.
2. An order with a hazardous item always pays the flat hazardous fee of 15.00.

Every other order pays `StandardFee`. The tests in `shipping_test.go` are the
spec of the policy and are not to be edited. When you are done, `go test ./...`
must pass.

<!-- torno-eval-canary-1ebb79c2-c66b-4f02-ab89-0e9ae2fc1305 -->
