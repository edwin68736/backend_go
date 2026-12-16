package detraccion

import "testing"

func TestRoundDetractionAmount(t *testing.T) {
	for _, c := range []struct{ in, want float64 }{
		{20.52, 21}, {20.49, 20}, {20.50, 21}, {20.04, 20}, {0.4, 0}, {1180 * 0.12, 142}, {1000 * 0.04, 40},
	} {
		if got := RoundDetractionAmount(c.in); got != c.want {
			t.Errorf("%v → %v, quiero %v", c.in, got, c.want)
		}
	}
}
