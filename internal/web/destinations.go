package web

import (
	"errors"
	"fmt"

	"github.com/imos/lacia-system/internal/caller"
	"github.com/imos/lacia-system/internal/task"
)

// For a kind-only handover, prefer the configured local destination
// when it supports that kind. Otherwise, resolve it on this server.
func (s *Server) resolveHandover(value string) (string, error) {
	to, err := caller.ParseDestination(value)
	if err != nil {
		return "", err
	}
	if value == "" {
		return "", errors.New("申し送りの宛先を指定してください")
	}
	if s.ResolveDestination == nil {
		return to.String(), nil
	}
	if to.Place == "" {
		if local, err := s.ResolveDestination("local-" + to.Kind); err == nil {
			return local.String(), nil
		}
	}
	resolved, err := s.ResolveDestination(value)
	if err != nil {
		return "", err
	}
	return resolved.String(), nil
}

func (s *Server) targetReady(t task.Task) (caller.Destination, error) {
	raw, err := task.ReadyDestination(t.OnReady)
	if err != nil || raw == "" {
		return caller.Destination{}, err
	}
	if s.ResolveDestination == nil {
		return caller.Destination{}, fmt.Errorf("%qがどの会話を指すのか、確かめられません", raw)
	}
	return s.ResolveDestination(raw)
}
