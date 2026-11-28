package main

import "testing"

func TestHubRejectsUnintendedListenerExposure(t *testing.T) {
	for _, pair := range [][2]string{
		{"0.0.0.0:18765", "127.0.0.1:18766"},
		{"127.0.0.1:18765", "[::]:18766"},
		{"127.0.0.1:18765", "127.0.0.1:18765"},
		{"localhost:18765", "127.0.0.1:18766"},
	} {
		if err := listenAddresses(pair[0], pair[1], false); err == nil {
			t.Fatalf("unexpected listener configuration allowed: %v", pair)
		}
	}
	if err := listenAddresses("127.0.0.1:18765", "127.0.0.1:18766", false); err != nil {
		t.Fatal(err)
	}
	if err := listenAddresses("0.0.0.0:18765", "0.0.0.0:18766", true); err != nil {
		t.Fatal(err)
	}
}
