package sendspin

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

const (
	roleControllerV1 = "controller@v1"
	familyController = "controller"

	typeClientCommand = "client/command"

	ControlPlay  = "play"
	ControlPause = "pause"

	GroupPlaying = "playing"
	GroupStopped = "stopped"
)

var errNoController = errors.New("no server holds this player")

type serverState struct {
	Controller json.RawMessage `json:"controller,omitempty"`
}

type controllerState struct {
	SupportedCommands []string `json:"supported_commands"`
}

type clientCommand struct {
	Controller *controllerCommand `json:"controller"`
}

type controllerCommand struct {
	Command string `json:"command"`
}

func holdsController(roles []string) bool {
	for _, r := range roles {
		if family(r) == familyController {
			return true
		}
	}
	return false
}

func (s *Session) takeState(payload json.RawMessage) ([]string, bool, error) {
	var st serverState
	if err := json.Unmarshal(payload, &st); err != nil {
		return nil, false, fmt.Errorf("server/state: %w", err)
	}
	if st.Controller == nil || !holdsController(s.roles) {
		return nil, false, nil
	}
	var controller controllerState
	if err := json.Unmarshal(st.Controller, &controller); err != nil {
		return nil, false, fmt.Errorf("server/state: controller: %w", err)
	}
	s.controlling.Lock()
	s.controls = slices.Clone(controller.SupportedCommands)
	s.controlling.Unlock()
	return controller.SupportedCommands, true, nil
}

func (s *Session) dropControls() {
	s.controlling.Lock()
	s.controls = nil
	s.controlling.Unlock()
}

func (s *Session) Control(command string) error {
	s.controlling.Lock()
	offered := slices.Contains(s.controls, command)
	s.controlling.Unlock()
	if !offered {
		return fmt.Errorf("the server does not offer %s now", command)
	}
	return s.WriteJSON(typeClientCommand, clientCommand{
		Controller: &controllerCommand{Command: command},
	})
}

func (c *Client) Control(command string) error {
	session, _ := c.reporting()
	if session == nil {
		return errNoController
	}
	return session.Control(command)
}

func (c *Client) noteGroup(s *Session, state string) {
	if c.Config.Group == nil {
		return
	}
	c.grouping.Lock()
	defer c.grouping.Unlock()
	if state == "" && c.groupFrom != s {
		return
	}
	c.groupFrom = s
	if state == "" {
		c.groupFrom = nil
	}
	c.Config.Group(state)
}
