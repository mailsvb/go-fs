package httpd

import (
	"context"
	"testing"
	"time"
)

// the servers of the tests search for speakers only when a test asks them to
func init() { sonosInBackground = false }

// TestSonosSpeakersAreKeptBetweenSearches has a request take the speakers
// the last search found, without searching, and a speaker that stops
// answering forgotten after sonosMissLimit searches.
func TestSonosSpeakersAreKeptBetweenSearches(t *testing.T) {
	sp := newSpeaker(t)
	server := sonosServer(t, sp, nil)
	set := server.settings()
	ctx := context.Background()

	groups, err := server.sonosGroups(ctx, set, false)
	if err != nil || len(groups) != 1 || groups[0].Coordinator.Room != "Kitchen" {
		t.Fatalf("the first request found %+v, %v", groups, err)
	}
	if _, _, searched, _ := server.sonos.kept(set.cfg.SonosSpeakers); !searched {
		t.Fatal("the search that the first request ran is not kept")
	}

	// a request now takes what was found, which a search would no longer
	// find
	sp.server.Close()
	groups, err = server.sonosGroups(ctx, set, false)
	if err != nil || len(groups) != 1 {
		t.Fatalf("a request searched rather than taking what was found: %+v, %v", groups, err)
	}

	for i := 1; i < sonosMissLimit; i++ {
		if _, err := server.sonosSearch(ctx, set, time.Now()); err != nil {
			t.Fatal(err)
		}
		list := server.sonos.speakerList()
		if len(list) != 1 || list[0].Online {
			t.Fatalf("after %d searches that missed it, the speaker is %+v", i, list)
		}
	}
	if _, err := server.sonosSearch(ctx, set, time.Now()); err != nil {
		t.Fatal(err)
	}
	if list := server.sonos.speakerList(); len(list) != 0 {
		t.Fatalf("a speaker that missed %d searches is still known: %+v", sonosMissLimit, list)
	}
	if groups, _ := server.sonosGroups(ctx, set, false); len(groups) != 0 {
		t.Fatalf("the groups still have the speaker that is gone: %+v", groups)
	}
}

// TestSonosSearchInTheBackground has the background search find the speakers
// before any request asks for them, and stop with the server.
func TestSonosSearchInTheBackground(t *testing.T) {
	sp := newSpeaker(t)
	server := sonosServer(t, sp, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.runSonosDiscovery(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, players, searched, _ := server.sonos.kept(server.settings().cfg.SonosSpeakers); searched && len(players) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the background search found no speaker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the background search did not stop")
	}
}

// TestSonosSearchByHandPutsOffTheBackground has the background search wait a
// whole interval after a search asked for by hand, rather than search again
// at its start.
func TestSonosSearchByHandPutsOffTheBackground(t *testing.T) {
	sp := newSpeaker(t)
	server := sonosServer(t, sp, nil)
	set := server.settings()
	if _, err := server.sonosSearch(context.Background(), set, time.Now()); err != nil {
		t.Fatal(err)
	}
	byHand := server.sonos.lastSearch(set.cfg.SonosSpeakers)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.runSonosDiscovery(ctx)
	}()
	time.Sleep(300 * time.Millisecond)
	cancel()
	<-done
	if last := server.sonos.lastSearch(set.cfg.SonosSpeakers); !last.Equal(byHand) {
		t.Errorf("the background searched %v after the search by hand at %v", last.Sub(byHand), byHand)
	}
}
