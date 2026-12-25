package postgres

import "testing"

func TestFreshnessBoundary(t *testing.T) {
	period := 120
	var at int64 = 1000
	if observation("operational", &at, &period, 211000) != "fresh" || observation("operational", &at, &period, 211001) != "stale" || observation("down", &at, &period, 600000) != "stale" || observation("paused", &at, &period, 600000) != "paused" || observation("pending", nil, &period, 600000) != "pending" || observation("operational", nil, nil, 600000) != "manual" {
		t.Fatal("invalid freshness")
	}
}
