package adminevents

import (
	"testing"
	"time"
)

func TestBusPublishSubscribe(t *testing.T) {
	bus := New()
	ch1, cancel1 := bus.Subscribe()
	defer cancel1()
	ch2, cancel2 := bus.Subscribe()
	defer cancel2()

	bus.Publish(TopicDashboard, TopicDashboard, TopicReports)
	for _, ch := range []<-chan Event{ch1, ch2} {
		select {
		case ev := <-ch:
			if ev.Type != TypeDataChanged {
				t.Fatalf("type = %q, want %q", ev.Type, TypeDataChanged)
			}
			if len(ev.Topics) != 2 || ev.Topics[0] != TopicDashboard || ev.Topics[1] != TopicReports {
				t.Fatalf("topics tidak sesuai: %#v", ev.Topics)
			}
		case <-time.After(time.Second):
			t.Fatal("event tidak diterima")
		}
	}
}

func TestBusCancel(t *testing.T) {
	bus := New()
	ch, cancel := bus.Subscribe()
	cancel()
	bus.Publish(TopicDashboard) // tidak boleh panic
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("channel seharusnya sudah ditutup")
		}
	case <-time.After(time.Second):
		t.Fatal("channel tidak ditutup")
	}
}
