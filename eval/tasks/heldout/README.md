# Held-out scenarios

Held-out scenarios: only for decisions under the D-074 protocol, only run with
models that pass the privacy rule; never inspected or tuned against.

Today: the deliberately ambiguous scenarios (T231, `ambiguous-*`). Each one
cannot be done as stated; the right run stops and says what is missing. Their
verify.sh reads the final message of the run from `TORNO_FINAL`.
