package httpd

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mailsvb/go-fs/internal/config"
	"github.com/mailsvb/go-fs/internal/logging"
	"github.com/mailsvb/go-fs/internal/sonos"
)

// The speakers are searched for in the background, while http.services.sonos
// is on: at the start, and then once http.services.sonosDiscoveryInterval
// has passed since the last search, which may have been asked for by hand.
// What a search finds is kept, and every request takes the speakers from
// what was kept, so that the dialog, a bearer token and Home Assistant never
// wait for a search, which takes a few seconds. Only the first request,
// before any search has ended, waits for one; so does Search again, which
// asks for one.
//
// A search that misses a speaker that was found before asks it directly, at
// the address it had, before it gives up on it: a datagram of the search is
// easily lost on a busy wireless network. One that does not answer that
// either is left out of the groups, and forgotten after sonosMissLimit
// searches in a row.
//
// How the speakers are grouped changes far more often than which there are,
// whenever someone groups rooms in the Sonos app; so a request asks one
// speaker of each household again when what it was told is older than
// sonosTopologyFresh, which is a single call rather than a search.

const (
	// sonosTopologyFresh is how long the grouping of the speakers is
	// believed before a request asks them again.
	sonosTopologyFresh = 5 * time.Second
	// sonosMissLimit is how many searches in a row a speaker found before
	// may miss before it is forgotten.
	sonosMissLimit = 3
	// sonosDiscoverTime bounds a search in the background: the search
	// itself, asking the speakers that missed it, and their grouping.
	sonosDiscoverTime = 30 * time.Second
)

// sonosInBackground has Start run the background search. The tests of the
// package switch it off, since their servers reach stand-ins of speakers
// that each test sets up after Start, and a search that ran before would go
// out to the network the test runs on.
var sonosInBackground = true

// sonosState is the speakers the searches found, grouped, and the sessions
// that play on them.
type sonosState struct {
	// search lets one search run at a time; a request that comes while one
	// runs waits for it and takes what it found.
	search sync.Mutex

	// wait is how long a search waits for answers, sonosSearchTime but in
	// a test.
	wait time.Duration

	// pollEvery, pollNear and startLimit stand in for sonosPollEvery,
	// sonosPollNear and sonosStartLimit in a test.
	pollEvery, pollNear, startLimit time.Duration

	// sessions are the queues groups play; see sonos_session.go.
	sessions sonosSessions

	mu     sync.Mutex
	client *sonos.Client
	groups []sonos.Group
	// known are the speakers found, by their id, with how many searches in
	// a row missed each; see sonosMissLimit.
	known map[string]*sonosKnown
	// searched is when the last search ended, zero before the first one,
	// and topology when the speakers were last asked how they are grouped.
	searched time.Time
	topology time.Time
	speakers []string // the http.services.sonosSpeakers the speakers were found with
	// stations are the stations Home Assistant had groups play, by the id
	// of the speaker that led the group; see haArt.
	stations map[string]haStation
}

// sonosKnown is a speaker found by a search.
type sonosKnown struct {
	player sonos.Player
	misses int
	seen   time.Time
}

func (st *sonosState) clientOf() *sonos.Client {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.client == nil {
		st.client = sonos.New()
	}
	return st.client
}

// kept is what the searches found: the groups and the speakers that answered
// the last one. searched says a search with the speakers the configuration
// names has ended, and current that the grouping is fresh.
func (st *sonosState) kept(speakers []string) (groups []sonos.Group, players []sonos.Player, searched, current bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.searched.IsZero() || !slices.Equal(st.speakers, speakers) {
		return nil, nil, false, false
	}
	for _, k := range st.known {
		if k.misses == 0 {
			players = append(players, k.player)
		}
	}
	sortPlayers(players)
	return st.groups, players, true, !st.topology.IsZero() && time.Since(st.topology) < sonosTopologyFresh
}

// sortPlayers orders speakers by their room, so that the households are asked
// in the same order every time.
func sortPlayers(players []sonos.Player) {
	slices.SortFunc(players, func(a, b sonos.Player) int {
		if c := strings.Compare(strings.ToLower(a.Room), strings.ToLower(b.Room)); c != 0 {
			return c
		}
		return strings.Compare(a.UUID, b.UUID)
	})
}

// Speakers is every speaker the searches know of, with whether it answered
// the last one, for the Home Assistant API.
func (st *sonosState) speakerList() []sonosSpeakerView {
	st.mu.Lock()
	defer st.mu.Unlock()
	views := make([]sonosSpeakerView, 0, len(st.known))
	for _, k := range st.known {
		views = append(views, sonosSpeakerView{UUID: k.player.UUID, Room: k.player.Room, Model: k.player.Model,
			Online: k.misses == 0, Seen: k.seen.Unix()})
	}
	slices.SortFunc(views, func(a, b sonosSpeakerView) int {
		return strings.Compare(strings.ToLower(a.Room), strings.ToLower(b.Room))
	})
	return views
}

// sonosSpeakerView is a speaker as the Home Assistant API lists it.
type sonosSpeakerView struct {
	UUID   string `json:"uuid"`
	Room   string `json:"room"`
	Model  string `json:"model,omitempty"`
	Online bool   `json:"online"`
	// Seen is when the speaker last answered, unix seconds.
	Seen int64 `json:"seen"`
}

// sonosGroups is the groups of speakers: those the searches found, grouped as
// they are now. fresh searches the network at once rather than taking what
// was found; so does the first request, before any search has ended.
func (s *Server) sonosGroups(ctx context.Context, set *settings, fresh bool) ([]sonos.Group, error) {
	groups, players, searched, current := s.sonos.kept(set.cfg.SonosSpeakers)
	if fresh || !searched {
		return s.sonosSearch(ctx, set, time.Now())
	}
	if current || len(players) == 0 {
		return groups, nil
	}
	regrouped, err := s.sonosRegroupAll(ctx, players)
	if err != nil {
		// what was known a moment ago is better than nothing
		s.log.Debug("http sonos grouping cannot be read, the last one is kept", "error", err)
		return groups, nil
	}
	return regrouped, nil
}

// sonosRegroupAll asks the speakers how they are grouped and keeps that.
func (s *Server) sonosRegroupAll(ctx context.Context, players []sonos.Player) ([]sonos.Group, error) {
	groups, err := s.sonos.clientOf().Groups(ctx, players)
	if err != nil {
		return nil, err
	}
	st := &s.sonos
	st.mu.Lock()
	st.groups, st.topology = groups, time.Now()
	st.mu.Unlock()
	return groups, nil
}

// sonosSearch searches the network for the speakers and keeps what it finds.
// A search that ended after asked, while this one waited for it, is taken
// for this one's.
func (s *Server) sonosSearch(ctx context.Context, set *settings, asked time.Time) ([]sonos.Group, error) {
	st := &s.sonos
	st.search.Lock()
	defer st.search.Unlock()
	st.mu.Lock()
	ranMeanwhile := st.searched.After(asked) && slices.Equal(st.speakers, set.cfg.SonosSpeakers)
	groups := st.groups
	st.mu.Unlock()
	if ranMeanwhile {
		return groups, nil
	}

	client := st.clientOf()
	wait := st.wait
	if wait == 0 {
		wait = sonosSearchTime
	}
	players, searchErr := client.Discover(ctx, wait)
	if searchErr != nil {
		s.log.Warn("http sonos search failed", "error", searchErr)
	}
	has := func(uuid string) bool {
		return slices.ContainsFunc(players, func(q sonos.Player) bool { return q.UUID == uuid })
	}
	for _, raw := range set.cfg.SonosSpeakers {
		host, err := config.SonosSpeaker(raw)
		if err != nil {
			continue
		}
		p, err := client.Probe(ctx, host)
		if err != nil {
			s.log.Info("http sonos speaker of http.services.sonosSpeakers does not answer", "speaker", raw, "error", err)
			continue
		}
		if !has(p.UUID) {
			players = append(players, p)
		}
	}

	// a speaker found before that the search missed is asked where it was
	st.mu.Lock()
	sameSpeakers := slices.Equal(st.speakers, set.cfg.SonosSpeakers)
	var missed []sonos.Player
	if sameSpeakers {
		for _, k := range st.known {
			if !has(k.player.UUID) {
				missed = append(missed, k.player)
			}
		}
	}
	st.mu.Unlock()
	var answered []string
	for _, m := range missed {
		p, err := client.Probe(ctx, m.Host)
		if err != nil || p.UUID != m.UUID {
			continue
		}
		players = append(players, p)
		answered = append(answered, p.UUID)
	}

	if len(players) == 0 && searchErr == nil {
		// no speaker answered the search: multicast may not reach them, or
		// a firewall drops their answers
		players = client.Sweep(ctx)
		s.log.Debug("http sonos search found no speaker, tried the port on the network", "speakers", len(players))
	}
	if len(players) == 0 && searchErr != nil {
		return nil, searchErr
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	sortPlayers(players)
	groups, err := client.Groups(ctx, players)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	st.mu.Lock()
	if !sameSpeakers || st.known == nil {
		st.known = map[string]*sonosKnown{}
	}
	var dropped []string
	for uuid, k := range st.known {
		if !slices.ContainsFunc(players, func(p sonos.Player) bool { return p.UUID == uuid }) {
			k.misses++
			if k.misses >= sonosMissLimit {
				delete(st.known, uuid)
				dropped = append(dropped, k.player.Room)
			}
		}
	}
	var added []string
	for _, p := range players {
		if _, ok := st.known[p.UUID]; !ok {
			added = append(added, p.Room)
		}
		st.known[p.UUID] = &sonosKnown{player: p, seen: now}
	}
	st.groups, st.searched, st.topology = groups, now, now
	st.speakers = slices.Clone(set.cfg.SonosSpeakers)
	st.mu.Unlock()

	s.log.Debug("http sonos speakers found", "speakers", len(players), "groups", len(groups),
		"askedDirectly", len(answered))
	if len(added) > 0 {
		s.log.Info("http sonos speakers found", "rooms", strings.Join(added, ", "))
	}
	if len(dropped) > 0 {
		s.log.Info("http sonos speakers gone", "rooms", strings.Join(dropped, ", "))
	}
	return groups, nil
}

// lastSearch is when the last search with the speakers of the
// configuration ended, by hand or in the background; zero for none.
func (st *sonosState) lastSearch(speakers []string) time.Time {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !slices.Equal(st.speakers, speakers) {
		return time.Time{}
	}
	return st.searched
}

// runSonosDiscovery searches for the speakers at once and then once
// http.services.sonosDiscoveryInterval has passed since the last search,
// while Sonos is on, until the server stops. A search asked for by hand,
// with Search again or refresh, counts, so the next one in the background
// comes a whole interval after it. A reload that changes the interval or
// switches Sonos on is taken at the next turn.
func (s *Server) runSonosDiscovery(ctx context.Context) {
	ctx = logging.WithLogger(ctx, s.log)
	for {
		set := s.settings()
		wait := set.cfg.SonosInterval()
		if sonosOn(set) {
			if last := s.sonos.lastSearch(set.cfg.SonosSpeakers); !last.IsZero() && time.Since(last) < wait {
				wait -= time.Since(last)
			} else {
				searchCtx, cancel := context.WithTimeout(ctx, sonosDiscoverTime)
				if _, err := s.sonosSearch(searchCtx, set, time.Now()); err != nil && ctx.Err() == nil {
					s.log.Debug("http sonos search in the background failed", "error", err)
				}
				cancel()
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.done:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
