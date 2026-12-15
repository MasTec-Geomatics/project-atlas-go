package main

import "testing"

func TestLoadLimits(t *testing.T) {
	for _, key := range []string{"ATLAS_WORKER_CONCURRENCY", "ATLAS_MAX_HEAVY_LOADS", "ATLAS_LOADS_PER_HOST", "ATLAS_HOST_LOAD_LIMITS"} {
		t.Setenv(key, "")
	}
	limits, err := loadLimits()
	if err != nil || limits.Total != 4 || limits.Heavy != 1 || limits.PerHost != 3 || len(limits.HostLimits) != 0 {
		t.Fatalf("unexpected defaults %+v: %v", limits, err)
	}
	t.Setenv("ATLAS_WORKER_CONCURRENCY", "6")
	t.Setenv("ATLAS_MAX_HEAVY_LOADS", "2")
	t.Setenv("ATLAS_LOADS_PER_HOST", "4")
	t.Setenv("ATLAS_HOST_LOAD_LIMITS", `{"files.example.org":1}`)
	limits, err = loadLimits()
	if err != nil || limits.Total != 6 || limits.Heavy != 2 || limits.PerHost != 4 || limits.HostLimits["files.example.org"] != 1 {
		t.Fatalf("unexpected configured limits %+v: %v", limits, err)
	}
	for _, tc := range []struct{ key, value string }{
		{"ATLAS_WORKER_CONCURRENCY", "17"},
		{"ATLAS_MAX_HEAVY_LOADS", "0"},
		{"ATLAS_LOADS_PER_HOST", "-1"},
		{"ATLAS_HOST_LOAD_LIMITS", "null"},
		{"ATLAS_HOST_LOAD_LIMITS", "[]"},
		{"ATLAS_HOST_LOAD_LIMITS", `{"host.example.org":0}`},
		{"ATLAS_HOST_LOAD_LIMITS", `{"host.example.org/path":2}`},
	} {
		t.Run(tc.key+"-"+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := loadLimits(); err == nil {
				t.Fatal("accepted invalid limit")
			}
		})
	}
}
