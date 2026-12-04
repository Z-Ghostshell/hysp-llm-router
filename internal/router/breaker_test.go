package router

import (
	"testing"
	"time"
)

func TestBreakerIsOpenAfterTrip(t *testing.T) {
	b := NewBreaker(100*time.Millisecond, "m1", "p1")
	if b.IsOpen() {
		t.Fatal("expected closed initially")
	}
	b.Trip(0)
	if !b.IsOpen() {
		t.Fatal("expected open after trip")
	}
	time.Sleep(150 * time.Millisecond)
	if b.IsOpen() {
		t.Fatal("expected closed after cooldown")
	}
}

func TestBreakerTripRespectsLongerRetryAfter(t *testing.T) {
	b := NewBreaker(10*time.Millisecond, "m1", "p1")
	b.Trip(200 * time.Millisecond)
	if !b.IsOpen() {
		t.Fatal("expected open")
	}
	time.Sleep(100 * time.Millisecond)
	if !b.IsOpen() {
		t.Fatal("expected still open with longer retry-after")
	}
	time.Sleep(120 * time.Millisecond)
	if b.IsOpen() {
		t.Fatal("expected closed")
	}
}

func TestBreakerReset(t *testing.T) {
	b := NewBreaker(time.Hour, "m1", "p1")
	b.Trip(0)
	if !b.IsOpen() {
		t.Fatal("expected open")
	}
	b.Reset()
	if b.IsOpen() {
		t.Fatal("expected closed after reset")
	}
}
