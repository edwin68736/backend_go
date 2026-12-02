package config

import "testing"

func TestDisableBackgroundJobs_Env(t *testing.T) {
	cases := map[string]bool{"": false, "false": false, "0": false, "true": true, "1": true, "TRUE": true}
	for val, want := range cases {
		t.Setenv("DISABLE_BACKGROUND_JOBS", val)
		if got := getEnvBool("DISABLE_BACKGROUND_JOBS", false); got != want {
			t.Errorf("DISABLE_BACKGROUND_JOBS=%q: got %v, want %v", val, got, want)
		}
	}
}
