package sendspin

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
)

type groupLog struct {
	mu     sync.Mutex
	states []string
}

func (g *groupLog) note(state string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.states = append(g.states, state)
}

func (g *groupLog) got() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.states)
}

func offering(commands ...string) serverState {
	b, err := json.Marshal(controllerState{SupportedCommands: commands})
	if err != nil {
		panic(err)
	}
	return serverState{Controller: b}
}

func nextCommand(t *testing.T, peer *wsPeer, server *serverSide) controllerCommand {
	t.Helper()
	for {
		kind, payload := nextJSON(t, peer, server)
		if kind != typeClientCommand {
			continue
		}
		var cmd clientCommand
		if err := json.Unmarshal(payload, &cmd); err != nil {
			t.Fatalf("decoding client/command: %v", err)
		}
		if cmd.Controller == nil {
			t.Fatalf("client/command carried no controller object: %s", payload)
		}
		return *cmd.Controller
	}
}

func TestAControllerAsksTheServerToPauseAndPlay(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	serveOn(t, c, ln)
	peer, server, _ := bringUpAs(t, c, ln, rolePlayerV1, roleControllerV1)
	peer.writeBinary(server.sealJSON(t, typeServerState, offering(ControlPlay, ControlPause)))

	waitFor(t, "the controller state to arrive", func() bool { return c.Control(ControlPause) == nil })
	if got := nextCommand(t, peer, server); got.Command != ControlPause {
		t.Errorf("sent %q, want %q", got.Command, ControlPause)
	}
	if err := c.Control(ControlPlay); err != nil {
		t.Fatalf("play: %v", err)
	}
	if got := nextCommand(t, peer, server); got.Command != ControlPlay {
		t.Errorf("sent %q, want %q", got.Command, ControlPlay)
	}
}

func TestACommandTheServerDoesNotOfferIsNotSent(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	serveOn(t, c, ln)
	peer, server, _ := bringUpAs(t, c, ln, rolePlayerV1, roleControllerV1)
	peer.writeBinary(server.sealJSON(t, typeServerState, offering(ControlPause)))

	waitFor(t, "the controller state to arrive", func() bool { return c.Control(ControlPause) == nil })
	if err := c.Control(ControlPlay); err == nil {
		t.Error("play went out though the server offers only pause; the spec has the server" +
			" ignore it, so the dot would report success for nothing")
	}
}

func TestWithoutTheControllerRoleNoCommandGoesOut(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	serveOn(t, c, ln)
	peer, server, _ := bringUp(t, c, ln)
	peer.writeBinary(server.sealJSON(t, typeServerState, offering(ControlPlay, ControlPause)))
	handled(t, peer, server)

	if err := c.Control(ControlPause); err == nil {
		t.Error("a command went out for a controller role the server never activated")
	}
}

func TestALostControllerRoleTakesItsCommandsWithIt(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	serveOn(t, c, ln)
	peer, server, _ := bringUpAs(t, c, ln, rolePlayerV1, roleControllerV1)
	peer.writeBinary(server.sealJSON(t, typeServerState, offering(ControlPause)))
	waitFor(t, "the controller state to arrive", func() bool { return c.Control(ControlPause) == nil })

	peer.writeBinary(server.sealJSON(t, typeServerActivate, serverActivate{
		Activities:  []string{activityPlayback},
		ActiveRoles: roles(rolePlayerV1),
	}))
	waitFor(t, "the role to go", func() bool { return c.Control(ControlPause) != nil })
}

func TestWithNoServerAControlSaysSo(t *testing.T) {
	c := testClient(t)
	if err := c.Control(ControlPause); !errors.Is(err, errNoController) {
		t.Errorf("got %v, want %v", err, errNoController)
	}
}

func TestTheGroupsPlaybackIsPassedOnAndEndsWithTheConnection(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	var groups groupLog
	c.Config.Group = groups.note
	serveOn(t, c, ln)
	peer, server, _ := bringUp(t, c, ln)

	for _, state := range []string{GroupPlaying, GroupPlaying, GroupStopped, "paused"} {
		peer.writeBinary(server.sealJSON(t, typeGroupUpdate, groupUpdate{
			PlaybackState: state, GroupID: "g", GroupName: "office",
		}))
	}
	want := []string{GroupPlaying, GroupStopped}
	waitFor(t, "the group's states", func() bool { return len(groups.got()) == len(want) })
	peer.conn.Close()
	want = append(want, "")
	waitFor(t, "the connection's end", func() bool { return len(groups.got()) == len(want) })
	if got := groups.got(); !slices.Equal(got, want) {
		t.Errorf("passed on %q, want %q: a repeat is not news, anything but playing is"+
			" stopped, and a gone server leaves no group", got, want)
	}
}

func TestAGroupIsPassedOnOnlyWhileThePlayerRoleIsHeld(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	var groups groupLog
	c.Config.Group = groups.note
	serveOn(t, c, ln)
	peer, server, _ := bringUp(t, c, ln)
	peer.writeBinary(server.sealJSON(t, typeGroupUpdate, groupUpdate{
		PlaybackState: GroupPlaying, GroupID: "g", GroupName: "office",
	}))
	waitFor(t, "the group to play", func() bool { return len(groups.got()) == 1 })

	peer.writeBinary(server.sealJSON(t, typeServerActivate, serverActivate{
		Activities:  []string{activityPlayback},
		ActiveRoles: roles(roleControllerV1),
	}))
	waitFor(t, "the group to go with the role", func() bool { return len(groups.got()) == 2 })
	peer.writeBinary(server.sealJSON(t, typeGroupUpdate, groupUpdate{
		PlaybackState: GroupPlaying, GroupID: "g", GroupName: "office",
	}))
	handled(t, peer, server)
	if got := groups.got(); !slices.Equal(got, []string{GroupPlaying, ""}) {
		t.Errorf("passed on %q, want playing then nothing: a group this dot does not play"+
			" in is not this dot playing", got)
	}
}

func TestAnInactiveControllerObjectIsIgnoredUnread(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	serveOn(t, c, ln)
	peer, server, _ := bringUp(t, c, ln)
	peer.writeBinary(server.sealJSON(t, typeServerState,
		serverState{Controller: json.RawMessage(`{"supported_commands":"pause"}`)}))
	handled(t, peer, server)
}

func TestAMalformedControllerObjectClosesTheConnection(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	serveOn(t, c, ln)
	peer, server, _ := bringUpAs(t, c, ln, rolePlayerV1, roleControllerV1)
	peer.writeBinary(server.sealJSON(t, typeServerState,
		serverState{Controller: json.RawMessage(`{"supported_commands":"pause"}`)}))
	waitFor(t, "the connection to close", func() bool { return c.conns() == 0 })
}

func TestAGroupSeenBeforeThePlayerRoleIsPassedOnWhenItArrives(t *testing.T) {
	ln := listenLocal(t)
	c := testClient(t)
	var groups groupLog
	c.Config.Group = groups.note
	serveOn(t, c, ln)
	peer, server, _ := bringUp(t, c, ln)
	peer.writeBinary(server.sealJSON(t, typeServerActivate, serverActivate{
		Activities:  []string{activityPlayback},
		ActiveRoles: roles(roleControllerV1),
	}))
	peer.writeBinary(server.sealJSON(t, typeGroupUpdate, groupUpdate{
		PlaybackState: GroupPlaying, GroupID: "g", GroupName: "office",
	}))
	handled(t, peer, server)
	if got := groups.got(); len(got) != 0 {
		t.Fatalf("passed on %q with no player role", got)
	}
	peer.writeBinary(server.sealJSON(t, typeServerActivate, serverActivate{
		Activities:  []string{activityPlayback},
		ActiveRoles: roles(rolePlayerV1, roleControllerV1),
	}))
	waitFor(t, "the kept group", func() bool { return len(groups.got()) == 1 })
	if got := groups.got(); got[0] != GroupPlaying {
		t.Errorf("passed on %q, want %q: the server sends no new group/update for a role"+
			" given back, so the one it sent before is the only news", got, GroupPlaying)
	}
}

func TestAnOldConnectionEndingDoesNotClearTheNewOnesGroup(t *testing.T) {
	c := testClient(t)
	var groups groupLog
	c.Config.Group = groups.note
	old, current := &Session{}, &Session{}
	c.noteGroup(old, GroupPlaying)
	c.noteGroup(current, GroupPlaying)
	c.noteGroup(old, "")
	if got := groups.got(); !slices.Equal(got, []string{GroupPlaying, GroupPlaying}) {
		t.Errorf("passed on %q: the connection that took over still plays", got)
	}
	c.noteGroup(current, "")
	if got := groups.got(); len(got) != 3 || got[2] != "" {
		t.Errorf("passed on %q, want the current connection's end to clear it", got)
	}
}
