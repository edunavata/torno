package backoff

import "testing"

func TestDelay(t *testing.T) {
	for attempt := range 10 {
		for range 50 {
			if d := Delay(attempt); d <= 0 || d > Max {
				t.Fatalf("attempt %d: %v out of range", attempt, d)
			}
		}
	}
	if d := Delay(0); d < Base/2 || d > Base {
		t.Errorf("attempt 0: %v", d)
	}
}
