package main

import "testing"

func TestAggregateStreamMbps(t *testing.T) {
	if got := aggregateStreamMbps(2.5, 4); got != 10 {
		t.Fatalf("aggregateStreamMbps(2.5, 4) = %v, want 10", got)
	}
	if got := aggregateStreamMbps(0, 4); got != 0 {
		t.Fatalf("aggregateStreamMbps(0, 4) = %v, want 0", got)
	}
	if got := aggregateStreamMbps(3, 0); got != 3 {
		t.Fatalf("aggregateStreamMbps(3, 0) = %v, want 3", got)
	}
}
