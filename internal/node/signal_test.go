package node

import (
	"testing"
	"time"
)

func TestSignalReleasesAllWaiters(t *testing.T) {
	s := NewSignal()
	a, b := s.Wait(), s.Wait()
	select {
	case <-a:
		t.Fatal("fired before Trigger")
	default:
	}
	s.Trigger()
	for _, ch := range []<-chan struct{}{a, b} {
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("waiter was not released")
		}
	}
	select {
	case <-s.Wait():
		t.Fatal("a new waiter fired without a new Trigger")
	default:
	}
}

func TestNilSignalIsSafe(t *testing.T) {
	var s *Signal
	s.Trigger()
	if s.Wait() != nil {
		t.Fatal("nil signal must return a nil channel")
	}
}
